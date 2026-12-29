package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/278946647/sip-proxy/gfc-client/internal/activation"
	"github.com/278946647/sip-proxy/gfc-client/internal/auth"
	"github.com/278946647/sip-proxy/gfc-client/internal/config"
	"github.com/278946647/sip-proxy/gfc-client/internal/controlplane"
	"github.com/278946647/sip-proxy/gfc-client/internal/cpsync"
	"github.com/278946647/sip-proxy/gfc-client/internal/dataplane"
	"github.com/278946647/sip-proxy/gfc-client/internal/dnslists"
	"github.com/278946647/sip-proxy/gfc-client/internal/envfile"
	"github.com/278946647/sip-proxy/gfc-client/internal/logtail"
	"github.com/278946647/sip-proxy/gfc-client/internal/metrics"
	"github.com/278946647/sip-proxy/gfc-client/internal/network"
	"github.com/278946647/sip-proxy/gfc-client/internal/objects"
	"github.com/278946647/sip-proxy/gfc-client/internal/payload"
	"github.com/278946647/sip-proxy/gfc-client/internal/policyrouting"
	"github.com/278946647/sip-proxy/gfc-client/internal/proxymode"
	"github.com/278946647/sip-proxy/gfc-client/internal/render/singbox"
	"github.com/278946647/sip-proxy/gfc-client/internal/render/unbound"
	"github.com/278946647/sip-proxy/gfc-client/internal/reversessh"
	"github.com/278946647/sip-proxy/gfc-client/internal/rules"
	"github.com/278946647/sip-proxy/gfc-client/internal/stats"
	"github.com/278946647/sip-proxy/gfc-client/internal/store"
	"github.com/278946647/sip-proxy/gfc-client/internal/traffic"
	"github.com/278946647/sip-proxy/gfc-client/internal/transparent"
	"github.com/278946647/sip-proxy/gfc-client/internal/tunnels"
	"github.com/278946647/sip-proxy/gfc-client/internal/unboundmgr"
	"github.com/278946647/sip-proxy/gfc-client/internal/upgrade"
)

type Server struct {
	cfg        *config.Config
	store      *store.Store
	engine     *dataplane.Engine
	activation *activation.Service
	dns        *dnslists.Manager
	rules      *rules.Manager
	network    *network.Manager
	proxyMode  *proxymode.Controller
	trans      *transparent.Supervisor
	revSSH     *reversessh.Manager
	unboundMgr *unboundmgr.Manager
	mode       string // admin | flash | api
	dpMu       sync.Mutex

	// Phase 2 — object CRUD + JWT auth
	objs    *objects.Manager
	authSvc *auth.Service

	// Stage D — user-defined WireGuard/AmneziaWG/GRE tunnels
	tunnels *tunnels.Manager

	// 客户看板：实时连接速率的采样缓存（sing-box /connections 逐连接计数）
	connMu   sync.Mutex
	connPrev map[string]connSample

	// 客户看板 WAN 显示：WAN 直连国内公网 IP（后台刷新，接口只读缓存）
	wanPubMu  sync.Mutex
	wanPubIP  string
	wanPubSrc string
	wanPubErr string
	wanPubAt  time.Time
}

// SwitchEgress 供非 HTTP 调用方（agent runner 执行平台 switch_egress 指令，ADR-0005 D2）
// 复用出站切换逻辑。仅依赖 cfg（路径/接口/表号），构造一个仅含 cfg 的轻量 Server 以复用
// connectivity_egress.go 中的私有切换方法。返回最终 desired、是否发生切换、错误。
func SwitchEgress(cfg *config.Config, target, actor string) (desired string, switched bool, err error) {
	s := &Server{cfg: cfg}
	desired, switched, err, _ = s.switchEgressCore(target, actor)
	return desired, switched, err
}

func NewServer(cfg *config.Config, st *store.Store, mode string) *Server {
	engine := dataplane.New(cfg)
	_ = st.DefaultPolicyGroups()
	netMgr := network.New(cfg)
	s := &Server{
		cfg:        cfg,
		store:      st,
		engine:     engine,
		activation: activation.New(cfg, st, engine),
		dns:        dnslists.New(cfg),
		rules:      rules.New(cfg),
		network:    netMgr,
		revSSH:     reversessh.New(cfg),
		unboundMgr: unboundmgr.New(cfg),
		mode:       mode,
	}
	// B-3: let firewall rules inline policy-routing address objects by ID.
	// The resolver reads objects lazily at render time so edits to an object
	// are reflected after the next firewall re-apply.
	s.network.SetObjectResolver(func(ids []string) (map[string][]string, []string) {
		objs, _ := s.policyRouting().GetObjects()
		return policyrouting.ExpandObjectCIDRs(objs, ids)
	})
	s.proxyMode = proxymode.NewController(cfg, netMgr.ApplyWANInterface, s.lanCIDR)
	s.proxyMode.SetDataplaneApply(s.applyProxyModeDataplane)
	// ADR-0008: 规则数据更新后的数据面联动（nft 重装 / unbound reload）。
	s.rules.SetApply(s.applyRuleDataset)
	s.proxyMode.SetUCIWANMode(netMgr.UCIWANMode)
	s.proxyMode.Resume()
	s.network.StartIfaceGuard()
	s.startWANPublicIPRefresher()
	s.trans = transparent.NewSupervisor(cfg)
	s.trans.Notify(proxymode.NormalizeMode(cfg.ProxyMode))
	policyrouting.StartDNSSnoop(cfg, s.policyRoutingEnv)
	if proxymode.LiveMode(cfg) == proxymode.ModeTransparent {
		go func() {
			time.Sleep(3 * time.Second)
			if ok, msg := s.engine.ReloadSingbox(); !ok {
				log.Printf("transparent: sing-box rebind failed: %s", msg)
			} else {
				log.Printf("transparent: sing-box rebind: %s", msg)
			}
			if ok, msg := s.engine.ReloadDNS(); !ok {
				log.Printf("transparent: unbound hitch-src apply: %s", msg)
			}
		}()
	}

	// Phase 2 — local objects + JWT auth
	s.objs = objects.NewManager(cfg)
	s.authSvc = auth.New(cfg)
	s.tunnels = tunnels.New(cfg)
	// GRE 链路由 ip 直接创建，netifd 不会在重启后恢复；等待网络就绪后补建。
	go func() {
		time.Sleep(8 * time.Second)
		s.tunnels.RestoreAll()
	}()
	// Inject into engine so ReapplyLocal/ReloadSingbox call objs through the
	// sing-box RenderActive third arg (nil-safe).
	s.engine.SetObjects(s.objs)

	// P3: mirror legacy objects.json into policyrouting groups at startup so
	// the unified object model is populated. objects.json is left untouched
	// (sing-box still consumes it until P6). Failure is non-fatal.
	prStore := policyrouting.NewStore(cfg)
	if oc, gc, err := policyrouting.MigrateLegacyObjects(prStore, s.objs); err != nil {
		log.Printf("policyrouting: legacy import failed: %v", err)
	} else {
		if oc > 0 {
			log.Printf("policyrouting: imported %d legacy objects", oc)
		}
		if gc > 0 {
			log.Printf("policyrouting: imported %d legacy object groups", gc)
		}
	}
	// 收敛内置应用：先清理已弃用的旧内置（海外流量/微软服务/TikTok/海外域名 +
	// Netflix/YouTube 等 24 个应用库内置），再 seed 补缺/刷新。
	// 先 prune 可避免旧内置（如 app_builtin_openai 同名 "OpenAI"）因同名冲突挡住
	// 新内置 app_cust_openai 的首 boot 创建，保证首 boot 即收敛到目标状态，
	// 不依赖下一轮 seed 自愈。被策略引用的跳过并打日志，避免策略悬空。幂等。
	if removed, skipped, err := policyrouting.PruneObsoleteBuiltinApps(prStore, policyrouting.BuiltinAppIDs()); err != nil {
		log.Printf("policyrouting: prune obsolete builtin apps failed: %v", err)
	} else if removed > 0 || skipped > 0 {
		log.Printf("policyrouting: pruned %d obsolete builtin apps (skipped %d in-use)", removed, skipped)
	}
	// 内置应用 seed（v2.2.7 收敛后仅 5 个必备分类）：新盒子开箱即在「应用库」
	// 与客户看板可见；已存在的内置应用会刷新到最新定义，缺失的补建。失败不影响启动。
	if created, refreshed, err := policyrouting.SeedBuiltinApps(prStore, cfg); err != nil {
		log.Printf("policyrouting: seed builtin apps failed: %v", err)
	} else {
		if created > 0 {
			log.Printf("policyrouting: seeded %d builtin apps", created)
		}
		if refreshed > 0 {
			log.Printf("policyrouting: refreshed %d builtin apps to latest definition", refreshed)
		}
	}

	// 线路丢包/延迟后台采集（30s 周期，可开关），写入 24h 健康窗口供丢包观测图消费。
	s.startConnectivityCollector()
	// 域名策略的 nft 集合保活：避免客户端停止解析后 IP 集合过期导致策略漏匹配。
	policyrouting.StartDomainSetKeeper(cfg)
	// 5 秒粒度的内存指标环，供监控页 1 小时内趋势图立即出图。
	metrics.StartRing()

	return s
}

func (s *Server) applyProxyModeDataplane(mode string) error {
	mode = proxymode.NormalizeMode(mode)
	if err := envfile.Set(s.cfg.Paths.EnvFile, "GFC_PROXY_MODE", mode); err != nil {
		return err
	}
	_ = os.Setenv("GFC_PROXY_MODE", mode)
	s.cfg.ProxyMode = mode
	// Return immediately: LuCI XHR is ~15s. Capture stop / leave-trans / nft reload
	// must not sit on the request (Notify used to deadlock holding the supervisor lock).
	go s.finishProxyModeDataplane(mode)
	return nil
}

func (s *Server) finishProxyModeDataplane(mode string) {
	s.dpMu.Lock()
	defer s.dpMu.Unlock()
	if proxymode.NormalizeMode(s.cfg.ProxyMode) != mode {
		return
	}
	if mode != proxymode.ModeTransparent {
		if s.trans != nil {
			s.trans.Notify(mode)
		}
		if err := s.runRoutingAction("leave-trans"); err != nil {
			log.Printf("proxy-mode leave-trans: %v", err)
		}
		if _, err := s.network.ApplyWANInterface(s.network.LoadWAN()); err != nil {
			log.Printf("proxy-mode WAN reload: %v", err)
		}
	}
	s.reloadProxyModeDataplaneLocked(mode)
	// Capture must bind after isp/cpe are enslaved; AF_PACKET opened first dies on nomaster.
	if mode == proxymode.ModeTransparent && s.trans != nil {
		s.trans.Notify(mode)
	}
}

func (s *Server) reloadProxyModeDataplane(mode string) {
	s.dpMu.Lock()
	defer s.dpMu.Unlock()
	s.reloadProxyModeDataplaneLocked(mode)
}

func (s *Server) reloadProxyModeDataplaneLocked(mode string) {
	if proxymode.NormalizeMode(s.cfg.ProxyMode) != mode {
		return
	}
	if ok, msg := s.engine.ReloadRoutingPolicy(); !ok {
		log.Printf("proxy-mode routing apply: %s", msg)
		return
	}
	if ok, msg := s.engine.ReloadSingbox(); !ok {
		log.Printf("proxy-mode sing-box apply: %s", msg)
	}
	if ok, msg := s.engine.ReloadDNS(); !ok {
		log.Printf("proxy-mode dns apply: %s", msg)
	}
}

func (s *Server) runRoutingAction(action string) error {
	return s.runRoutingActionTimeout(action, 8*time.Second)
}

func (s *Server) runRoutingActionTimeout(action string, timeout time.Duration) error {
	root := s.cfg.Paths.Root
	script := filepath.Join(root, "deploy", "immortalwrt", "gfc-routing.sh")
	if _, err := os.Stat(script); err != nil {
		script = filepath.Join(root, "deploy", "gfc-routing.sh")
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", script, action)
	cmd.Env = append(os.Environ(), "GFC_PROXY_MODE="+proxymode.NormalizeMode(s.cfg.ProxyMode))
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w (%s)", action, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (s *Server) Router() *gin.Engine {
	return s.buildRouter(s.mode)
}

// FlashRouter 返回刷码监听专用路由：仅放行刷码与客户看板接口，
// 与 admin 监听共用同一个 Server 实例，避免重复启动采集器/接口守卫。
func (s *Server) FlashRouter() *gin.Engine {
	return s.buildRouter("flash")
}

func (s *Server) buildRouter(mode string) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(s.authMiddleware(mode))

	v1 := r.Group("/api/v1")
	{
		v1.GET("/status", s.getStatus)
		v1.GET("/health", s.getHealth)
		v1.GET("/metrics", s.getMetrics)
		v1.GET("/alerts", s.getAlerts)

		v1.POST("/activation/flash", s.flashActivation)
		v1.GET("/activation", s.getActivation)
		v1.DELETE("/activation", s.clearActivation)
		v1.POST("/activation/notify-rebind", s.notifyRebind)

		v1.GET("/nodes", s.listNodes)
		v1.GET("/connectivity/overview", s.getConnectivityOverview)
		v1.GET("/connectivity/health", s.getConnectivityHealth)
		v1.POST("/connectivity/health/check", s.postConnectivityHealthCheck)
		v1.GET("/connectivity/history", s.getConnectivityHistory)
		v1.GET("/connectivity/collector", s.getCollectorStatus)
		v1.POST("/connectivity/collector", s.postCollectorConfig)
		v1.POST("/connectivity/nodes/test", s.postConnectivityNodeTest)
		v1.GET("/connectivity/egress", s.getConnectivityEgress)
		v1.POST("/connectivity/egress/switch", s.postConnectivityEgressSwitch)
		// 客户看板（:80 刷码页与管理端共用）
		v1.GET("/connectivity/app-split", s.getCustomerAppSplit)
		v1.POST("/connectivity/app-split", s.postCustomerAppSplit)
		v1.GET("/connectivity/connections", s.getCustomerConnections)
		v1.GET("/connectivity/traffic", s.getCustomerTraffic)
		v1.GET("/policy/groups", s.listPolicy)
		v1.PUT("/policy/groups/:id/select", s.selectPolicy)
		v1.POST("/policy/groups/:id/select", s.selectPolicy)

		v1.GET("/dns/stats", s.getDNSStats)
		v1.GET("/singbox/stats", s.getSingboxStats)
		v1.GET("/agent", s.getAgent)

		v1.GET("/upgrade/status", s.getUpgradeStatus)
		v1.GET("/upgrade/artifacts", s.listUpgradeArtifacts)
		v1.GET("/upgrade/plan", s.getUpgradePlan)
		v1.POST("/upgrade/check", s.checkUpgrade)
		v1.POST("/upgrade/apply-remote", s.applyRemoteUpgrade)
		v1.POST("/upgrade/apply-local", s.applyLocalUpgrade)
		v1.POST("/upgrade/apply-file", s.applyUploadedUpgrade)

		v1.GET("/dns/lists", s.dnsLists)
		v1.GET("/dns/lists/:name", s.dnsExport)
		v1.POST("/dns/lists/:name", s.dnsUpdate)
		v1.POST("/dns/lists/:name/import", s.dnsImport)
		v1.POST("/dns/unbound/update", s.easyUpdate)
		v1.POST("/dns/easymosdns/update", s.easyUpdate) // deprecated alias

		v1.GET("/dns/unbound/status", s.unboundStatus)
		v1.POST("/dns/unbound/check", s.unboundCheck)
		v1.POST("/dns/unbound/cn/backup", s.unboundCNBackup)
		v1.POST("/dns/unbound/cn/restore", s.unboundCNRestore)
		v1.POST("/dns/unbound/cn/sync", s.unboundCNSync)
		v1.GET("/dns/unbound/snippets/:kind", s.unboundGetSnippet)
		v1.PUT("/dns/unbound/snippets/:kind", s.unboundPutSnippet)
		v1.POST("/dns/unbound/snippets/:kind", s.unboundPutSnippet)
		v1.POST("/dns/unbound/snippets/:kind/audit", s.unboundAuditSnippet)
		v1.GET("/dns/unbound/lookup", s.unboundLookup)

		v1.GET("/policy/egress-routes", s.policyEgressRoutes)
		v1.GET("/policy/overview", s.getPolicyOverview)
		v1.GET("/policy-routing/tunnels", s.getPolicyRoutingTunnels)
		v1.POST("/policy-routing/tunnels", s.postPolicyRoutingTunnels)
		v1.PUT("/policy-routing/tunnels/:id", s.putPolicyRoutingTunnel)
		v1.DELETE("/policy-routing/tunnels/:id", s.deletePolicyRoutingTunnel)
		v1.POST("/policy-routing/tunnels/:id/apply", s.postPolicyRoutingTunnelApply)
		v1.POST("/policy-routing/tunnel-keypair", s.postPolicyRoutingTunnelKeypair)

		v1.GET("/policy-routing/objects", s.getPolicyRoutingObjects)
		v1.POST("/policy-routing/objects", s.postPolicyRoutingObjects)
		v1.PUT("/policy-routing/objects/:id", s.putPolicyRoutingObject)
		v1.DELETE("/policy-routing/objects/:id", s.deletePolicyRoutingObject)
		v1.GET("/policy-routing/apps", s.getPolicyRoutingApps)
		v1.POST("/policy-routing/apps", s.postPolicyRoutingApp)
		v1.PUT("/policy-routing/apps/:id", s.putPolicyRoutingApp)
		v1.DELETE("/policy-routing/apps/:id", s.deletePolicyRoutingApp)
		v1.GET("/policy-routing/groups", s.getPolicyRoutingGroups)
		v1.PUT("/policy-routing/groups", s.putPolicyRoutingGroups)
		v1.POST("/policy-routing/groups", s.putPolicyRoutingGroups)
		v1.GET("/policy-routing/policies", s.getPolicyRoutingPolicies)
		v1.PUT("/policy-routing/policies", s.putPolicyRoutingPolicies)
		v1.POST("/policy-routing/policies", s.putPolicyRoutingPolicies)
		v1.POST("/policy-routing/apply", s.postPolicyRoutingApply)
		v1.POST("/policy-routing/probe", s.postPolicyRoutingProbe)
		v1.GET("/policy-routing/system-rules", s.getPolicyRoutingSystemRules)
		v1.GET("/policy-routing/dataplane", s.getPolicyRoutingDataplane)
		v1.GET("/policy-routing/settings", s.getPolicyRoutingSettings)
		v1.PUT("/policy-routing/settings", s.putPolicyRoutingSettings)
		v1.POST("/policy-routing/settings", s.putPolicyRoutingSettings)
		v1.GET("/policy-routing/effective", s.getPolicyRoutingEffective)
		v1.GET("/policy-routing/domain-map", s.getPolicyRoutingDomainMap)
		v1.GET("/policy-routing/geoip", s.getPolicyRoutingGeoIP)
		v1.POST("/policy-routing/geoip/sync", s.postPolicyRoutingGeoIPSync)

		v1.GET("/rules", s.listRules)
		v1.POST("/rules/update", s.updateRules)
		// ADR-0008: CN 规则数据在线更新
		v1.GET("/rules/datasets", s.listRuleDatasets)
		v1.POST("/rules/datasets/:kind/update", s.updateRuleDataset)
		v1.POST("/rules/datasets/:kind/rollback", s.rollbackRuleDataset)
		v1.GET("/rules/datasets/:kind/backups", s.listRuleDatasetBackups)
		v1.GET("/routing", s.getRouting) // 只读诊断；分流已由策略路由默认动作接管

		v1.GET("/services", s.getServices)
		v1.POST("/services/:name/restart", s.restartService)
		v1.POST("/dataplane/reload", s.reloadDataplane)
		v1.POST("/dataplane/apply", s.applyDataplane)
		v1.POST("/dataplane/rollback", s.rollbackDataplane)

		v1.GET("/network", s.getNetwork)
		v1.GET("/network/interfaces", s.getInterfaces)
		v1.GET("/network/traffic/history", s.getTrafficHistory)
		v1.GET("/network/traffic/interfaces", s.getTrafficInterfaces)
		v1.GET("/metrics/system-history", s.getSystemMetricsHistory)
		v1.GET("/network/bridge", s.getBridge)
		v1.PUT("/network/bridge", s.putBridge)
		v1.POST("/network/bridge", s.putBridge)
		v1.GET("/network/wan", s.getWAN)
		v1.PUT("/network/wan", s.putWAN)
		v1.POST("/network/wan", s.putWAN)
		v1.GET("/network/dhcp", s.getDHCP)
		v1.PUT("/network/dhcp", s.putDHCP)
		v1.POST("/network/dhcp", s.putDHCP)
		v1.GET("/network/dhcp/iface", s.getIfaceDHCP)
		v1.PUT("/network/dhcp/iface", s.putIfaceDHCP)
		v1.POST("/network/dhcp/iface", s.putIfaceDHCP)
		v1.GET("/network/zones", s.getZones)
		v1.PUT("/network/zones", s.putZones)
		v1.POST("/network/zones", s.putZones)
		v1.GET("/network/firewall/policies", s.getFWPolicies)
		v1.PUT("/network/firewall/policies", s.putFWPolicies)
		v1.POST("/network/firewall/policies", s.putFWPolicies)
		v1.GET("/network/firewall/preview", s.getFWPreview)
		v1.GET("/network/routes", s.getRoutes)
		v1.PUT("/network/routes", s.putRoutes)
		v1.POST("/network/routes", s.putRoutes)
		v1.GET("/network/route-devices", s.getRouteDevices)
		v1.GET("/network/routing-table", s.getRoutingTable)
		v1.GET("/network/uci", s.getNetworkUCI)
		v1.PUT("/network/interface", s.putIface)
		v1.POST("/network/interface/confirm", s.confirmIface)
		v1.POST("/network/interface/rollback", s.rollbackIface)
		v1.PUT("/network/device", s.putDevice)
		v1.POST("/network/device/delete", s.deleteDevice)
		v1.POST("/network/interface/delete", s.deleteIface)
		v1.POST("/network/gateway/apply", s.applyGatewayNet)
		v1.GET("/vpn/services", s.getVpnServices)
		v1.GET("/vpn/local-keys", s.getVpnLocalKeys)
		v1.GET("/network/vlan", s.getVLAN)
		v1.PUT("/network/vlan", s.putVLAN)
		v1.POST("/network/vlan", s.putVLAN)
		v1.GET("/policy/firewall", s.getFirewall)
		v1.POST("/diagnostics/:type", s.runDiagnostic)

		v1.GET("/logs", s.getLogs)
		v1.GET("/settings", s.getSettings)
		v1.PUT("/settings", s.putSettings)
		v1.POST("/settings", s.putSettings)
		v1.GET("/settings/proxy-mode", s.getProxyMode)
		v1.PUT("/settings/proxy-mode", s.putProxyMode)
		v1.POST("/settings/proxy-mode", s.putProxyMode)
		v1.POST("/settings/proxy-mode/confirm", s.confirmProxyMode)
		v1.POST("/settings/proxy-mode/rollback", s.rollbackProxyMode)
		v1.PUT("/settings/singbox/logging", s.putLogging)
		v1.POST("/settings/singbox/logging", s.putLogging)
		v1.GET("/maintenance/config/export", s.exportConfig)
		v1.POST("/maintenance/config/preview", s.previewConfig)
		v1.POST("/maintenance/config/import", s.importConfig)
		v1.GET("/system/time", s.getSystemTime)
		v1.PUT("/system/time", s.putSystemTime)
		v1.POST("/system/time", s.putSystemTime)

		// ---- Phase 2: local object CRUD + policy apply + auth ----
		v1.GET("/objects/addresses", s.listAddresses)
		v1.POST("/objects/addresses", s.createAddress)
		v1.PUT("/objects/addresses/:id", s.updateAddress)
		v1.DELETE("/objects/addresses/:id", s.deleteAddress)
		v1.GET("/objects/groups", s.listAddressGroups)
		v1.POST("/objects/groups", s.createAddressGroup)
		v1.PUT("/objects/groups/:id", s.updateAddressGroup)
		v1.DELETE("/objects/groups/:id", s.deleteAddressGroup)
		v1.GET("/objects/apps", s.listApps)
		v1.POST("/objects/apps", s.createApp)
		v1.PUT("/objects/apps/:id", s.updateApp)
		v1.DELETE("/objects/apps/:id", s.deleteApp)
		// 旧 sing-box 策略预览/应用接口已随 nft-only 收敛下线；
		// 策略生效统一走 /policy-routing/apply。
		v1.POST("/auth/login", s.login)
		v1.GET("/auth/status", s.authStatus)
		v1.POST("/auth/change-password", s.changePassword)
	}

	// legacy /api paths for compatibility
	legacy := r.Group("/api")
	{
		legacy.GET("/status", s.getStatusLegacy)
		legacy.POST("/line-code", s.flashLegacy)
	}

	r.NoRoute(func(c *gin.Context) { s.serveStaticMode(c, mode) })
	return r
}

func (s *Server) authMiddleware(mode string) gin.HandlerFunc {
	// Paths that always pass auth — flash-mode whitelist + login endpoint
	// (login is needed to obtain JWT in the first place).
	alwaysOpen := []string{
		"/api/v1/health",
		"/api/v1/auth/login",
		"/api/v1/auth/status",
	}
	// GFC_AUTH_ENFORCE=true turns the admin/api ports from permissive
	// (Phase 2/3 transition — LuCI sends no credentials) into strict JWT.
	enforceAuth := strings.EqualFold(strings.TrimSpace(os.Getenv("GFC_AUTH_ENFORCE")), "true")
	return func(c *gin.Context) {
		p := c.Request.URL.Path

		// flash-mode whitelist
		if mode == "flash" {
			// 静态页面与前端资源（/flash.html、/assets/* 等）不走 API 鉴权，
			// 否则真机以 flash 模式监听 80 时连页面本身都会被 401 拦掉。
			if !strings.HasPrefix(p, "/api/") {
				c.Next()
				return
			}
			if p == "/api/v1/health" || strings.HasPrefix(p, "/api/v1/activation") || p == "/api/line-code" ||
				p == "/api/v1/auth/login" || p == "/api/v1/auth/status" {
				c.Next()
				return
			}
			// 客户看板：仅放行应用分流（读写）与连接/流量只读查询。
			if p == "/api/v1/connectivity/app-split" ||
				p == "/api/v1/connectivity/connections" ||
				p == "/api/v1/connectivity/traffic" {
				c.Next()
				return
			}
			if strings.HasPrefix(p, "/api/") {
				c.JSON(http.StatusForbidden, gin.H{"ok": false, "error": gin.H{"message": "刷码端口仅支持刷码"}})
				c.Abort()
				return
			}
		}

		// always-open paths
		for _, open := range alwaysOpen {
			if p == open {
				c.Next()
				return
			}
		}
		if strings.HasPrefix(p, "/api/v1/activation") {
			c.Next()
			return
		}

		// --- JWT first (admin console) ---
		if authHeader := c.GetHeader("Authorization"); strings.HasPrefix(authHeader, "Bearer ") {
			tok := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
			if tok != "" && s.authSvc != nil {
				if _, err := s.authSvc.ValidateJWT(tok); err == nil {
					c.Next()
					return
				} else {
					// Log the reason (expired vs bad signature vs malformed) —
					// the HTTP response stays generic. Visible via logread.
					log.Printf("auth: jwt rejected for %s: %v (token len=%d)", p, err, len(tok))
					c.JSON(http.StatusUnauthorized, gin.H{"ok": false, "error": gin.H{"message": "invalid or expired token"}})
					c.Abort()
					return
				}
			}
		}

		// --- Fallback: LuCI X-GFC-Token header (legacy admin API key) ---
		if legacy := c.GetHeader("X-GFC-Token"); legacy != "" {
			if s.cfg.AdminToken != "" && legacy == s.cfg.AdminToken {
				c.Next()
				return
			}
		}

		// --- No admin password set yet? Allow access so SSH setup is not
		// blocked by a login gate we can't enter from the box. ---
		if s.authSvc != nil && !s.authSvc.AdminExists() {
			c.Next()
			return
		}

		// --- Default: no credentials supplied at all. ---
		// Phase 2/3 transition: LuCI still talks to the admin/api port without
		// any Authorization header, so a request carrying NO credentials must
		// stay permissive — otherwise the whole web UI breaks the moment an
		// admin password is set. An explicitly supplied but invalid JWT is
		// still rejected above, so the console gets fast feedback.
		// Set GFC_AUTH_ENFORCE=true after the new console is verified to make
		// the admin/api ports require credentials.
		if !enforceAuth && (mode == "admin" || mode == "api") {
			c.Next()
			return
		}
		c.JSON(http.StatusUnauthorized, gin.H{"ok": false, "error": gin.H{"message": "authentication required"}})
		c.Abort()
	}
}

func (s *Server) ok(c *gin.Context, data any) {
	c.JSON(http.StatusOK, gin.H{"ok": true, "data": data})
}

func (s *Server) fail(c *gin.Context, code int, msg string) {
	c.JSON(code, gin.H{"ok": false, "error": gin.H{"message": msg}})
}

func (s *Server) getStatus(c *gin.Context) {
	device, _ := s.store.GetDevice()
	state := "idle"
	if s.activation.IsActivated() {
		state = "active"
	}
	netStatus := s.network.Status()
	netStatus["wanPublicIp"] = s.wanPublicIPStatus()
	data := map[string]any{
		"state":     state,
		"device":    device,
		"dataplane": readJSONFile(s.cfg.Paths.DataplaneMode),
		"network":   netStatus,
		"system":    stats.System(),
		"tun":       stats.TunStatus(config.TunInterface),
		"dns":       stats.DNSProbe("127.0.0.1", config.DefaultDNSPort),
		"agent":     stats.AgentStatus(s.cfg),
	}
	s.ok(c, data)
}

func (s *Server) getStatusLegacy(c *gin.Context) {
	device, _ := s.store.GetDevice()
	status := readJSONFile(s.cfg.Paths.StatusFile)
	s.ok(c, map[string]any{"device": device, "metrics": status, "network": s.network.Status()})
}

func (s *Server) getHealth(c *gin.Context) {
	s.ok(c, dataplane.ServiceStatus())
}

func (s *Server) getMetrics(c *gin.Context) {
	s.ok(c, readJSONFile(s.cfg.Paths.StatusFile))
}

func (s *Server) getTrafficHistory(c *gin.Context) {
	iface := strings.TrimSpace(c.Query("iface"))
	if iface == "" {
		iface = config.TunInterface
	}
	hours := 24
	if raw := strings.TrimSpace(c.Query("hours")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 && v <= 48 {
			hours = v
		}
	}
	since := time.Now().UTC().Add(-time.Duration(hours) * time.Hour)
	samples, err := s.store.ListTrafficSamples(iface, since)
	if err != nil {
		s.fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	totalIn, totalOut, peakIn, peakOut, _ := s.store.TrafficSummary(iface, since)
	rows := make([]map[string]any, 0, len(samples))
	for _, sample := range samples {
		rows = append(rows, map[string]any{
			"ts":           time.Unix(sample.TS, 0).UTC().Format(time.RFC3339),
			"bytes_in":     sample.BytesIn,
			"bytes_out":    sample.BytesOut,
			"rate_in_bps":  sample.BytesIn * 8 / 60,
			"rate_out_bps": sample.BytesOut * 8 / 60,
		})
	}
	s.ok(c, map[string]any{
		"iface":            iface,
		"hours":            hours,
		"interval_seconds": 60,
		"retention_hours":  48,
		"samples":          rows,
		"summary": map[string]any{
			"total_in":     totalIn,
			"total_out":    totalOut,
			"peak_in_bps":  peakIn * 8 / 60,
			"peak_out_bps": peakOut * 8 / 60,
		},
	})
}

// getSystemMetricsHistory 返回 CPU/内存/磁盘的历史趋势（分钟级采样，最长 7 天）。
func (s *Server) getSystemMetricsHistory(c *gin.Context) {
	hours := 24
	if raw := strings.TrimSpace(c.Query("hours")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 && v <= 168 {
			hours = v
		}
	}
	since := time.Now().UTC().Add(-time.Duration(hours) * time.Hour)
	samples, err := s.store.ListSystemMetrics(since)
	if err != nil {
		s.fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	rows := make([]map[string]any, 0, len(samples))
	for _, m := range samples {
		rows = append(rows, map[string]any{
			"ts":           time.Unix(m.TS, 0).UTC().Format(time.RFC3339),
			"cpu_percent":  m.CPUPercent,
			"mem_percent":  m.MemPercent,
			"disk_percent": m.DiskPercent,
		})
	}
	// 1 小时以内优先返回 5 秒内存环，页面首屏即可画满整个窗口；
	// 分钟级落库点保留用于补足内存环启动前的部分。
	if hours <= 1 {
		if ring := metrics.RingSince(since.Unix()); len(ring) > 0 {
			type point struct {
				cpu, mem, disk float64
			}
			merged := make(map[int64]point, len(samples)+len(ring))
			for _, m := range samples {
				merged[m.TS] = point{m.CPUPercent, m.MemPercent, m.DiskPercent}
			}
			for _, p := range ring {
				merged[p.TS] = point{p.CPU, p.Mem, p.Disk}
			}
			keys := make([]int64, 0, len(merged))
			for k := range merged {
				keys = append(keys, k)
			}
			sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
			rows = rows[:0]
			for _, k := range keys {
				p := merged[k]
				rows = append(rows, map[string]any{
					"ts":           time.Unix(k, 0).UTC().Format(time.RFC3339),
					"cpu_percent":  p.cpu,
					"mem_percent":  p.mem,
					"disk_percent": p.disk,
				})
			}
			s.ok(c, map[string]any{
				"hours":            hours,
				"interval_seconds": int(metrics.RingInterval.Seconds()),
				"retention_hours":  168,
				"samples":          rows,
			})
			return
		}
	}
	s.ok(c, map[string]any{
		"hours":            hours,
		"interval_seconds": 60,
		"retention_hours":  168,
		"samples":          rows,
	})
}

func (s *Server) getTrafficInterfaces(c *gin.Context) {
	includeTunnel := true
	if raw := strings.TrimSpace(c.Query("include_tunnel")); raw == "0" || strings.EqualFold(raw, "false") {
		includeTunnel = false
	}
	since := time.Now().UTC().Add(-trafficRetentionHours())
	stored, _ := s.store.ListTrafficInterfaces(since)
	ifaces := traffic.MergeIfaceNames(
		traffic.DiscoverMonitorIfaces(includeTunnel),
		stored,
	)
	defaultIface := config.TunInterface
	if len(ifaces) > 0 {
		has := func(name string) bool {
			for _, n := range ifaces {
				if n == name {
					return true
				}
			}
			return false
		}
		// 默认展示主隧道接口：优先 awg0，其次 gfctun，最后回退第一个可用网卡。
		switch {
		case has(s.cfg.AwgIface):
			defaultIface = s.cfg.AwgIface
		case has(config.TunInterface):
			defaultIface = config.TunInterface
		default:
			defaultIface = ifaces[0]
		}
	}
	s.ok(c, map[string]any{
		"interfaces":       ifaces,
		"default":          defaultIface,
		"retention_hours":  48,
		"interval_seconds": 60,
		"include_tunnel":   includeTunnel,
	})
}

func trafficRetentionHours() time.Duration {
	return 49 * time.Hour
}

func (s *Server) getAlerts(c *gin.Context) {
	var alerts []map[string]any
	health := dataplane.ServiceStatus()
	for name, raw := range health {
		info, _ := raw.(map[string]any)
		// 优先用 state_ok 字段判断（含 expected_state），fallback 到旧逻辑
		if okVal, has := info["state_ok"]; has {
			if ok, _ := okVal.(bool); !ok {
				expected, _ := info["expected_state"].(string)
				alerts = append(alerts, map[string]any{
					"severity": "critical",
					"source":   "service",
					"title":    name + " 服务异常",
					"message":  fmt.Sprintf("期望 %s, 实际 %s", expected, toString(info["active"])),
				})
			}
			continue
		}
		// fallback: 兼容旧版本，active != active 则告警
		active := strings.TrimSpace(toString(info["active"]))
		if active != "" && active != "active" {
			alerts = append(alerts, map[string]any{
				"severity": "critical",
				"source":   "service",
				"title":    name + " 服务异常",
				"message":  "systemd active=" + active,
			})
		}
	}
	dns := stats.DNSProbe("127.0.0.1", config.DefaultDNSPort)
	if ok, _ := dns["ok"].(bool); !ok {
		alerts = append(alerts, map[string]any{
			"severity": "warning",
			"source":   "dns",
			"title":    "DNS 探测失败",
			"message":  toString(dns["error"]),
		})
	}
	s.ok(c, map[string]any{"alerts": alerts, "count": len(alerts)})
}

func toString(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func (s *Server) flashActivation(c *gin.Context) {
	var body struct {
		Code       string `json:"code"`
		ResetState bool   `json:"reset_state"`
	}
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	result, err := s.activation.Flash(body.Code, body.ResetState)
	if err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	s.store.Audit("flash", map[string]any{"kind": result["kind"]}, "ok")
	s.ok(c, result)
}

func (s *Server) flashLegacy(c *gin.Context) {
	s.flashActivation(c)
}

func (s *Server) getActivation(c *gin.Context) {
	code, payload, err := s.activation.ReadActivation()
	if err != nil {
		// 线路码文件缺失（软清除 ClearLineCode 后）≠ 未注册：token 仍保留在
		// client_state.json，IsActivated() 为 true。返回 200 而非 404，让前端
		// 拿到 registered 以启用「换码通知」按钮（ADR-0006 §3）。真实解码错误
		// （文件存在但损坏）仍按 404 处理。
		if !os.IsNotExist(err) {
			s.fail(c, 404, "not activated")
			return
		}
		s.ok(c, map[string]any{
			"code_present": false,
			"registered":   s.activation.IsActivated(),
			"payload":      nil,
		})
		return
	}
	s.ok(c, map[string]any{
		"code_present": code != "",
		"registered":   s.activation.IsActivated(),
		"payload":      payload,
	})
}

func (s *Server) clearActivation(c *gin.Context) {
	// 清除激活 = 软清除：只删线路码，保留 token / 平台地址 / 已下发配置包。
	// 这样 registered 仍为 true，前端「换码通知」按钮立即可用（ADR-0006 §3）；
	// 盒子继续心跳，待用户点换码通知 → 平台 release-for-rebind 清 line_id 后再刷入新码。
	// 若用 Clear() 会删掉 token，导致 registered 变 false、按钮置灰，且无码无 token 时
	// runner 走 ping 生命线重新认领——多此一举且与 ADR-0006 冲突。
	if err := s.activation.ClearLineCode(); err != nil {
		s.fail(c, 500, err.Error())
		return
	}
	s.ok(c, map[string]any{"cleared": true})
}

// notifyRebind 通知当前控制平台释放本设备的线路绑定，以便二次刷码换绑。
// 盒子清除激活后会被 ping 重新认领拿到 token，凭该 token 调用平台 release-for-rebind；
// 若本地尚无 token（尚未被认领）返回 409，前端提示稍候重试。平台侧已吊销则返回 403。
func (s *Server) notifyRebind(c *gin.Context) {
	client, err := s.controlPlaneClient()
	if err != nil {
		s.fail(c, 409, err.Error())
		return
	}
	res, err := client.ReleaseForRebind()
	if err != nil {
		s.fail(c, 502, err.Error())
		return
	}
	s.ok(c, map[string]any{
		"ok":               res.OK,
		"released":         res.Released,
		"previous_line_id": res.PreviousLineID,
	})
}

func (s *Server) listNodes(c *gin.Context) {
	nodes, _ := s.store.ListNodes()
	if len(nodes) == 0 {
		payload := s.engine.LoadBundle()
		if payload != nil {
			if node, ok := payload["node"].(map[string]any); ok {
				nodes = []map[string]any{node}
			}
		}
	}
	s.ok(c, map[string]any{"nodes": nodes})
}

func (s *Server) listPolicy(c *gin.Context) {
	groups, _ := s.store.ListPolicyGroups()
	s.ok(c, map[string]any{"groups": groups})
}

func (s *Server) selectPolicy(c *gin.Context) {
	var body struct {
		Outbound string `json:"outbound"`
	}
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	id := c.Param("id")
	if err := s.store.SelectPolicy(id, body.Outbound); err != nil {
		s.fail(c, 500, err.Error())
		return
	}
	sel := map[string]string{"selected": body.Outbound}
	raw, _ := json.MarshalIndent(sel, "", "  ")
	_ = os.MkdirAll(filepath.Dir(s.cfg.Paths.PolicySelFile), 0o755)
	_ = os.WriteFile(s.cfg.Paths.PolicySelFile, raw, 0o644)
	ok, msg := s.engine.ReapplyLocal(true)
	s.ok(c, map[string]any{"selected": body.Outbound, "apply": ok, "message": msg})
}

func (s *Server) dnsLists(c *gin.Context) {
	_ = s.dns.EnsureDefaults()
	s.ok(c, s.dns.Stats())
}

func (s *Server) dnsExport(c *gin.Context) {
	text, err := s.dns.Export(c.Param("name"))
	if err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	s.ok(c, map[string]any{"content": text})
}

func (s *Server) dnsUpdate(c *gin.Context) {
	var body struct {
		Action  string   `json:"action"`
		Domains []string `json:"domains"`
	}
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	count, err := s.dns.Update(c.Param("name"), body.Domains, body.Action)
	if err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	ok, msg := s.engine.ReloadDNS()
	s.ok(c, map[string]any{"count": count, "reload": ok, "message": msg})
}

func (s *Server) dnsImport(c *gin.Context) {
	var body struct {
		Content string `json:"content"`
		Replace bool   `json:"replace"`
	}
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	count, err := s.dns.Import(c.Param("name"), body.Content, body.Replace)
	if err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	ok, msg := s.engine.ReloadDNS()
	s.ok(c, map[string]any{"count": count, "reload": ok, "message": msg})
}

// easyUpdate 仅重新渲染 unbound 配置并 reload，**不下载任何数据**（历史命名
// 误导，前端文案已改为"重新渲染并重载 DNS"）。CN 域名数据的在线更新走
// POST /rules/datasets/cn_domain/update（ADR-0008）。
func (s *Server) easyUpdate(c *gin.Context) {
	if err := unbound.NewRenderer(s.cfg).Render(s.engine.LoadBundle()); err != nil {
		s.fail(c, 500, err.Error())
		return
	}
	ok, msg := s.engine.ReloadDNS()
	s.ok(c, map[string]any{"ok": ok, "message": msg})
}

func (s *Server) listRules(c *gin.Context) {
	s.ok(c, map[string]any{"rules": s.rules.List()})
}

func (s *Server) updateRules(c *gin.Context) {
	result := s.rules.Update()
	ok, msg := s.engine.ReapplyLocal(true)
	result["apply"] = ok
	result["apply_message"] = msg
	s.ok(c, result)
}

func (s *Server) getRouting(c *gin.Context) {
	sb := singbox.NewRenderer(s.cfg)
	s.ok(c, map[string]any{"mode": sb.RoutingMode(), "rules_available": s.rules.Available()})
}

func (s *Server) getServices(c *gin.Context) {
	s.ok(c, map[string]any{"services": dataplane.ServiceStatus()})
}

func (s *Server) restartService(c *gin.Context) {
	ok, msg := s.engine.RestartUnit(c.Param("name"))
	s.ok(c, map[string]any{"ok": ok, "message": msg})
}

func (s *Server) reloadDataplane(c *gin.Context) {
	ok, msg := s.engine.ReapplyLocal(true)
	s.ok(c, map[string]any{"ok": ok, "message": msg})
}

func (s *Server) rollbackDataplane(c *gin.Context) {
	ok, msg := s.engine.Rollback()
	s.ok(c, map[string]any{"ok": ok, "message": msg})
}

func (s *Server) applyDataplane(c *gin.Context) {
	payload := s.engine.LoadBundle()
	if payload == nil {
		s.fail(c, 400, "no config bundle")
		return
	}
	ok, msg := s.engine.ApplyPayload(payload, "manual", true)
	s.ok(c, map[string]any{"ok": ok, "message": msg})
}

func (s *Server) getNetwork(c *gin.Context) {
	s.ok(c, s.network.Status())
}

func (s *Server) getInterfaces(c *gin.Context) {
	s.ok(c, map[string]any{"interfaces": network.ListInterfaceDetails()})
}

func (s *Server) getBridge(c *gin.Context) {
	s.ok(c, s.network.LoadBridge())
}

func (s *Server) putBridge(c *gin.Context) {
	var body map[string]any
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	result, err := s.network.ApplyBridge(body)
	if err != nil {
		s.fail(c, 500, err.Error())
		return
	}
	s.ok(c, result)
}

func (s *Server) getWAN(c *gin.Context) {
	s.ok(c, s.network.WANStatus())
}

func (s *Server) putWAN(c *gin.Context) {
	var body map[string]any
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	result, err := s.network.ApplyWAN(body)
	if err != nil {
		s.fail(c, 500, err.Error())
		return
	}
	s.ok(c, result)
}

func (s *Server) getDHCP(c *gin.Context) {
	s.ok(c, s.network.LoadDHCP())
}

func (s *Server) getIfaceDHCP(c *gin.Context) {
	name := c.DefaultQuery("name", "lan")
	result, err := s.network.LoadIfaceDHCP(name)
	if err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	s.ok(c, result)
}

func (s *Server) putIfaceDHCP(c *gin.Context) {
	var body map[string]any
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	result, err := s.network.ApplyIfaceDHCP(body)
	if err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	s.ok(c, result)
}

func (s *Server) getZones(c *gin.Context) {
	doc := s.network.LoadZones()
	s.ok(c, map[string]any{"wan": doc.WAN, "lan": doc.LAN, "zones": doc.Zones})
}

func (s *Server) putZones(c *gin.Context) {
	var doc network.ZonesDoc
	if err := c.BindJSON(&doc); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	if err := s.network.SaveZones(doc); err != nil {
		s.fail(c, 500, err.Error())
		return
	}
	reload, err := s.network.ReloadZones()
	result := map[string]any{"zones": s.network.LoadZones().Zones, "reload": reload}
	if err != nil {
		result["error"] = err.Error()
	}
	s.ok(c, result)
}

func (s *Server) getFWPolicies(c *gin.Context) {
	doc := s.network.LoadFW()
	s.ok(c, map[string]any{
		"policies": doc.Policies,
		"zones":    s.network.LoadZones().Zones,
		"counters": s.network.FWCounters(),
	})
}

func (s *Server) putFWPolicies(c *gin.Context) {
	var doc network.FWDoc
	if err := c.BindJSON(&doc); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	result, err := s.network.SaveFW(doc)
	if err != nil {
		if result == nil {
			result = map[string]any{}
		}
		result["error"] = err.Error()
	}
	s.ok(c, result)
}

func (s *Server) getFWPreview(c *gin.Context) {
	text, _, enabled := s.network.RenderFirewall(s.network.LoadZones().Zones)
	s.ok(c, map[string]any{"text": text, "enabled_count": enabled})
}

func (s *Server) putDHCP(c *gin.Context) {
	var body map[string]any
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	result, err := s.network.ApplyDHCP(body)
	if err != nil {
		s.fail(c, 500, err.Error())
		return
	}
	s.ok(c, result)
}

func (s *Server) getRoutes(c *gin.Context) {
	s.ok(c, s.network.LoadRoutes())
}

func (s *Server) putRoutes(c *gin.Context) {
	var body map[string]any
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	result, err := s.network.ApplyRoutes(body)
	if err != nil {
		// 前端只显示 message，这里同步落一条日志，便于现场定位是哪条路由/设备导致 500
		log.Printf("network routes apply failed: %v", err)
		s.fail(c, 500, err.Error())
		return
	}
	s.ok(c, result)
}

func (s *Server) getRoutingTable(c *gin.Context) {
	s.ok(c, network.ListRoutingTable())
}

// getNetworkUCI 返回 UCI network 配置中的 interface / device 段（只读，供网络接口/设备页展示），
// 并合并当前待确认的接口变更（pending_iface），供前端渲染确认横幅。
func (s *Server) getNetworkUCI(c *gin.Context) {
	res := network.ListNetworkUCI()
	if pv, ok := s.network.IfacePendingView(); ok {
		res["pending_iface"] = pv
	}
	s.ok(c, res)
}

// putIface 在防回滚守护下修改一个 UCI 逻辑接口（static/dhcp/pppoe/dhcpv6）。
func (s *Server) putIface(c *gin.Context) {
	var body map[string]any
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	result, err := s.network.ApplyIface(body)
	if err != nil {
		s.fail(c, 500, err.Error())
		return
	}
	s.ok(c, result)
}

func (s *Server) confirmIface(c *gin.Context) {
	var body struct {
		Token string `json:"token"`
	}
	_ = c.BindJSON(&body)
	result, err := s.network.ConfirmIface(body.Token)
	if err != nil {
		s.fail(c, 500, err.Error())
		return
	}
	s.ok(c, result)
}

func (s *Server) rollbackIface(c *gin.Context) {
	result, err := s.network.RollbackIface()
	if err != nil {
		s.fail(c, 500, err.Error())
		return
	}
	s.ok(c, result)
}

// putDevice 修改 UCI 设备段（网桥端口），复用接口守护的确认/回滚流程。
func (s *Server) putDevice(c *gin.Context) {
	var body map[string]any
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	result, err := s.network.ApplyDevice(body)
	if err != nil {
		s.fail(c, 500, err.Error())
		return
	}
	s.ok(c, result)
}

func (s *Server) deleteDevice(c *gin.Context) {
	var body map[string]any
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	result, err := s.network.DeleteDevice(fmt.Sprint(body["name"]))
	if err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	s.ok(c, result)
}

// deleteIface 删除逻辑接口（带快照 + 待确认 + 超时回滚）。
func (s *Server) deleteIface(c *gin.Context) {
	var body map[string]any
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	result, err := s.network.DeleteIface(body)
	if err != nil {
		s.fail(c, 500, err.Error())
		return
	}
	s.ok(c, result)
}

// applyGatewayNet 网关模式 WAN+LAN 一次性应用（带快照 + 待确认 + 超时回滚）。
func (s *Server) applyGatewayNet(c *gin.Context) {
	var body map[string]any
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	result, err := s.network.ApplyGatewayNet(body)
	if err != nil {
		s.fail(c, 500, err.Error())
		return
	}
	s.ok(c, result)
}

// getVpnServices 返回盒子上虚拟专网相关服务（awg0 / sing-box / openvpn）的只读运行态，
// 供「虚拟专网」骨架页展示；不做任何写操作。
func (s *Server) getVpnServices(c *gin.Context) {
	s.ok(c, map[string]any{"services": s.network.ListVpnServices()})
}

func (s *Server) getVLAN(c *gin.Context) {
	s.ok(c, s.network.LoadVLAN())
}

func (s *Server) putVLAN(c *gin.Context) {
	var body map[string]any
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	result, err := s.network.ApplyVLAN(body)
	if err != nil {
		s.fail(c, 500, err.Error())
		return
	}
	s.ok(c, result)
}

func (s *Server) getFirewall(c *gin.Context) {
	boot := map[string]any{"path": s.cfg.Paths.NFTBoot, "exists": fileExists(s.cfg.Paths.NFTBoot)}
	dns := map[string]any{"path": s.cfg.Paths.NFTDNS, "exists": fileExists(s.cfg.Paths.NFTDNS)}
	s.ok(c, map[string]any{"nftables": []map[string]any{boot, dns}})
}

func (s *Server) runDiagnostic(c *gin.Context) {
	kind := c.Param("type")
	var body map[string]any
	_ = c.BindJSON(&body)
	switch kind {
	case "dns":
		host := strings.TrimSpace(toString(body["host"]))
		if host == "" {
			host = "www.google.com"
		}
		ips, err := net.LookupHost(host)
		s.ok(c, map[string]any{"host": host, "ips": ips, "ok": err == nil, "error": errString(err)})
	case "ping":
		host := strings.TrimSpace(toString(body["host"]))
		if host == "" {
			host = "1.1.1.1"
		}
		out, err := exec.Command("ping", "-c", "3", "-W", "2", host).CombinedOutput()
		s.ok(c, map[string]any{"host": host, "output": string(out), "ok": err == nil, "error": errString(err)})
	case "tun":
		s.ok(c, stats.TunStatus(config.TunInterface))
	case "vless", "egress":
		s.ok(c, s.diagnoseVLESS())
	default:
		s.fail(c, 400, "unsupported diagnostic type")
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (s *Server) getLogs(c *gin.Context) {
	opt := logtail.Options{
		Service: c.Query("service"),
		Level:   c.Query("level"),
		Query:   c.Query("q"),
		Lines:   200,
		Compact: c.Query("compact") == "1",
		Events:  c.Query("events") == "1",
	}
	if n, err := parseInt(c.Query("lines")); err == nil {
		opt.Lines = n
	}
	s.ok(c, logtail.Query(s.cfg, opt))
}

func (s *Server) getSettings(c *gin.Context) {
	settings, _ := s.store.GetSettings()
	if settings == nil {
		settings = map[string]any{}
	}
	settings["device_name"] = s.cfg.DeviceName
	pm := s.proxyMode.Status()
	settings["proxy_mode"] = pm.Mode
	settings["dataplane_proxy_mode"] = pm.DataplaneMode
	settings["customer_hosts"] = pm.CustomerHosts
	settings["proxy_mode_pending"] = pm.Pending
	settings["proxy_mode_note"] = pm.DataplaneNote
	settings["operate_from_lan"] = pm.OperateFromLAN
	settings["lan_cidr"] = pm.LANCIDR
	settings["isp_port"] = pm.IspPort
	settings["cpe_port"] = pm.CpePort
	settings["dns_hijack"] = pm.DNSHijack
	settings["dns_hijack_exclude"] = pm.DNSHijackExclude
	settings["dns_vip"] = pm.DNSVIP
	settings["transparent_state"] = pm.TransparentState
	settings["learned_ce"] = pm.LearnedCE
	settings["hitch_mode"] = pm.HitchMode
	settings["hitch_ip"] = pm.HitchIP
	settings["spare_ip"] = pm.SpareIP
	settings["spare_prefix"] = pm.SparePrefix
	settings["spare_gateway"] = pm.SpareGateway
	settings["ingress_eligible_hint"] = pm.IngressEligibleHint
	settings["interfaces"] = network.ListInterfaces()
	lanIf := strings.TrimSpace(s.cfg.LanIface)
	if lanIf == "" {
		lanIf = "br-lan"
	}
	settings["lan_iface"] = lanIf
	settings["lan_bridge_ports"] = transparent.BridgePorts(lanIf)
	settings["routing_mode"] = singbox.NewRenderer(s.cfg).RoutingMode()
	settings["default_action"] = s.policyRouting().GetSettings().DefaultAction
	// 平台线路是国际 DNS 的权威源；本地有未同步变更时（pending_sync）以本地为准。
	if bundle := s.engine.LoadBundle(); bundle != nil {
		if dnsMap, ok := bundle["dns"].(map[string]any); ok {
			pending, _ := settings["dns_pending_sync"].(bool)
			if !pending {
				if v := settingsString(dnsMap["intlServer"]); v != "" {
					settings["dns_intl"] = v
				}
				settings["dns_intl_secondary"] = settingsString(dnsMap["intlServerSecondary"])
				if v := settingsString(dnsMap["intlMode"]); v != "" {
					settings["dns_intl_mode"] = v
				}
				if b, ok := dnsMap["intlFallback"].(bool); ok {
					settings["dns_intl_fallback"] = b
				}
				settings["dns_source"] = "platform"
			} else {
				settings["dns_source"] = "local"
			}
		}
	}
	// 老盒子迁移：确保国内 DNS 覆盖文件存在（渲染器叠加用）。
	if _, err := os.Stat(dnsLocalOverridePath(s.cfg)); err != nil {
		s.writeDNSLocalOverride(settings)
	}
	liveMode := "standard"
	if bundle := s.engine.LoadBundle(); bundle != nil {
		if v := strings.TrimSpace(fmt.Sprint(bundle["liveMode"])); v != "" && v != "<nil>" {
			liveMode = strings.ToLower(v)
		}
	}
	settings["live_mode"] = liveMode
	s.ok(c, settings)
}

func (s *Server) getDNSStats(c *gin.Context) {
	logPath := filepath.Join(s.cfg.Paths.Log, "unbound.log")
	s.ok(c, stats.Unbound(logPath, 800))
}

func (s *Server) getSingboxStats(c *gin.Context) {
	s.ok(c, stats.Singbox("http://127.0.0.1:9090"))
}

func (s *Server) getAgent(c *gin.Context) {
	device, _ := s.store.GetDevice()
	data := stats.AgentStatus(s.cfg)
	data["device"] = device
	data["reverse_ssh"] = s.revSSH.Status()
	if device != nil {
		data["reverse_ssh_port"] = reversessh.Port(device.DeviceKey, 0)
	}
	s.ok(c, data)
}

func (s *Server) getUpgradeStatus(c *gin.Context) {
	upgrade.HydrateProgressFromDisk()
	prog := upgrade.GetProgress()
	latest, avail, checked, _ := upgrade.CachedPlatform()
	out := map[string]any{
		"current":          upgrade.LocalVersion(),
		"base_version":     upgrade.BaseVersion(),
		"board_model":      upgrade.BoardModel(),
		"latest":           latest,
		"platform_latest":  latest,
		"update_available": avail,
		"checked_at":       checked,
		"source":           "platform",
		"arch":             upgrade.RuntimeArch(),
		"progress":         prog,
		"phase":            prog.Phase,
		"percent":          prog.Percent,
		"status_text":      prog.Message,
		"last_result":      prog.LastResult,
		"busy":             prog.Busy,
	}
	if latest == "" {
		out["source"] = "local"
	}
	s.ok(c, out)
}

func (s *Server) listUpgradeArtifacts(c *gin.Context) {
	client, err := s.controlPlaneClient()
	if err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	_, arts, err := upgrade.CheckFromPlatform(client)
	if err != nil {
		s.fail(c, 502, err.Error())
		return
	}
	s.ok(c, map[string]any{
		"arch":      upgrade.RuntimeArch(),
		"current":   upgrade.LocalVersion(),
		"artifacts": arts,
	})
}

func (s *Server) getUpgradePlan(c *gin.Context) {
	client, err := s.controlPlaneClient()
	if err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	plan, err := client.UpgradePlan(c.Query("target_version"))
	if err != nil {
		s.fail(c, 502, err.Error())
		return
	}
	s.ok(c, plan)
}

func (s *Server) checkUpgrade(c *gin.Context) {
	var body struct {
		ManifestURL string `json:"manifest_url"`
	}
	_ = c.BindJSON(&body)
	if strings.TrimSpace(body.ManifestURL) != "" {
		s.ok(c, upgrade.Check(body.ManifestURL))
		return
	}
	client, err := s.controlPlaneClient()
	if err != nil {
		// Fall back to local/manifest env check.
		st := upgrade.Check("")
		st.Error = err.Error()
		s.ok(c, st)
		return
	}
	st, arts, err := upgrade.CheckFromPlatform(client)
	if err != nil {
		s.fail(c, 502, err.Error())
		return
	}
	s.ok(c, map[string]any{
		"current":          st.Current,
		"latest":           st.Latest,
		"update_available": st.UpdateAvail,
		"checked_at":       st.CheckedAt,
		"source":           st.Source,
		"arch":             upgrade.RuntimeArch(),
		"artifacts":        arts,
		"progress":         upgrade.GetProgress(),
	})
}

func (s *Server) applyRemoteUpgrade(c *gin.Context) {
	var body struct {
		ArtifactID int `json:"artifact_id"`
	}
	if err := c.BindJSON(&body); err != nil || body.ArtifactID <= 0 {
		s.fail(c, 400, "artifact_id required")
		return
	}
	client, err := s.controlPlaneClient()
	if err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	if err := upgrade.StartApplyRemote(client, body.ArtifactID); err != nil {
		s.fail(c, 409, err.Error())
		return
	}
	s.ok(c, map[string]any{"started": true, "progress": upgrade.GetProgress()})
}

func (s *Server) applyLocalUpgrade(c *gin.Context) {
	var body struct {
		Path string `json:"path"`
	}
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	if err := upgrade.StartApplyLocal(body.Path, "local"); err != nil {
		s.fail(c, 409, err.Error())
		return
	}
	s.ok(c, map[string]any{"started": true, "progress": upgrade.GetProgress()})
}

func (s *Server) applyUploadedUpgrade(c *gin.Context) {
	fh, err := c.FormFile("file")
	if err != nil {
		s.fail(c, 400, "file required")
		return
	}
	tmp, err := os.CreateTemp("", "gfc-upload-*.tar.gz")
	if err != nil {
		s.fail(c, 500, err.Error())
		return
	}
	path := tmp.Name()
	tmp.Close()
	if err := c.SaveUploadedFile(fh, path); err != nil {
		_ = os.Remove(path)
		s.fail(c, 500, err.Error())
		return
	}
	if err := upgrade.StartApplyLocal(path, "upload"); err != nil {
		_ = os.Remove(path)
		s.fail(c, 409, err.Error())
		return
	}
	// Clean temp after job finishes (best-effort delayed remove).
	go func() {
		for i := 0; i < 600; i++ {
			time.Sleep(time.Second)
			if !upgrade.GetProgress().Busy {
				_ = os.Remove(path)
				return
			}
		}
		_ = os.Remove(path)
	}()
	s.ok(c, map[string]any{"started": true, "progress": upgrade.GetProgress()})
}

func (s *Server) controlPlaneClient() (*controlplane.Client, error) {
	st, err := s.activation.LoadClientState()
	if err != nil || st == nil || strings.TrimSpace(st.ClientToken) == "" {
		return nil, fmt.Errorf("设备未激活或缺少 client token，无法拉取控制平台制品")
	}
	urls := s.controlPlaneURLs()
	if len(urls) == 0 {
		return nil, fmt.Errorf("未配置 SERVER_URL，无法连接控制平台")
	}
	return controlplane.New(urls, st.ClientToken)
}

// controlPlaneURLs resolves the control-plane URLs from the env file first
// (the source of truth, updated at runtime by activation/agent when a line code
// is flashed), falling back to the process environment. Reading the file on
// each call keeps the api in sync after a re-flash writes SERVER_URL without
// requiring an api process restart.
func (s *Server) controlPlaneURLs() []string {
	var out []string
	for _, key := range []string{"SERVER_URL", "SERVER_URL_FALLBACK"} {
		v := strings.TrimSpace(envfile.Get(s.cfg.Paths.EnvFile, key))
		if v == "" {
			v = strings.TrimSpace(os.Getenv(key))
		}
		if v != "" {
			out = append(out, strings.TrimRight(v, "/"))
		}
	}
	return out
}

func (s *Server) putSettings(c *gin.Context) {
	var body map[string]any
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	// 部署形态未变化时不进入切换流程：DNS/日志等保存不应触发网络确认与回滚倒计时。
	if mode, ok := body["proxy_mode"].(string); ok {
		mode = strings.ToLower(strings.TrimSpace(mode))
		if mode == "" || mode == s.proxyMode.Status().Mode {
			delete(body, "proxy_mode")
			delete(body, "confirm_timeout_sec")
		}
	}
	// 分流模式（规则/全局/直连）与 routing_mode 保持单一数据源：
	// system→split、proxy→global、direct→split（直连由策略 overlay 的 tail 实现）。
	defaultAction := ""
	if action, ok := body["default_action"].(string); ok && strings.TrimSpace(action) != "" {
		action = policyrouting.NormalizeDefaultAction(action)
		switch action {
		case policyrouting.DefaultActionSystem, policyrouting.DefaultActionDirect, policyrouting.DefaultActionProxy:
		default:
			s.fail(c, 400, "default_action 需为 system / direct / proxy")
			return
		}
		defaultAction = action
		body["default_action"] = action
		if action == policyrouting.DefaultActionProxy {
			body["routing_mode"] = "global"
		} else {
			body["routing_mode"] = "split"
		}
	}
	before, _ := s.store.GetSettings()
	dnsChanged := sanitizeDNSBody(body) && dnsDiffers(before, body)
	intlChanged := dnsIntlDiffers(before, body)
	_ = s.store.UpdateSettings(body)
	if dnsChanged {
		// 本地改国际 DNS：先落本地并立即重渲染，再上报平台写 Line（last-write-wins）。
		_ = s.store.UpdateSettings(map[string]any{
			"dns_updated_at": time.Now().UTC().Format(time.RFC3339),
			"dns_updated_by": "box:local",
		})
		s.patchBundleDNS()
		if intlChanged {
			s.syncLocalDNS()
		}
	}
	if defaultAction != "" {
		svc := s.policyRouting()
		st := svc.GetSettings()
		st.DefaultAction = defaultAction
		if err := svc.PutSettings(st); err != nil {
			s.fail(c, 500, err.Error())
			return
		}
	}

	result := map[string]any{"saved": true}
	routingChanged := false
	_, hasProxyMode := body["proxy_mode"]

	if mode, ok := body["routing_mode"].(string); ok && strings.TrimSpace(mode) != "" {
		mode = payload.NormalizeRoutingMode(mode)
		if err := s.engine.SetRoutingMode(mode); err != nil {
			s.fail(c, 500, err.Error())
			return
		}
		result["routing_mode"] = mode
		// 回传真实三档语义：直连不能折叠成 split，否则平台会显示成规则分流。
		scheme := payload.SchemeForDefaultAction(defaultAction)
		if defaultAction == "" {
			scheme = mode
		}
		result["routing_scheme"] = scheme
		if syncErr := cpsync.SyncRuntime(s.cfg, s.store, cpsync.Runtime{RoutingScheme: scheme}); syncErr != nil {
			result["synced"] = false
			result["sync_error"] = syncErr.Error()
		} else {
			result["synced"] = true
		}
		if hasProxyMode {
			// Vue 保存设置 always sends routing_mode + proxy_mode. nft reload belongs
			// in finishProxyModeDataplane; doing it here exceeds LuCI wget / axios.
			result["routing_apply"] = map[string]any{"ok": true, "message": "deferred with proxy-mode"}
			routingChanged = true
		} else {
			ok, msg := s.engine.ReloadRoutingPolicy()
			result["routing_apply"] = map[string]any{"ok": ok, "message": msg}
			routingChanged = true
		}
	}

	if _, ok := body["proxy_mode"]; ok {
		req, err := switchRequestFromBody(body, s.lanCIDR())
		if err != nil {
			s.failLuCI(c, err.Error())
			return
		}
		st, err := s.proxyMode.Apply(req)
		if err != nil {
			s.failLuCI(c, err.Error())
			return
		}
		result["proxy_mode"] = st
		result["operate_from_lan"] = st.OperateFromLAN
	}

	// DNS 劫持开关 / 排除列表 / VIP 是设备级配置，与部署形态解耦：未切换 proxy_mode
	// 时单独写 dns-hijack.json 并重载 gfc-routing（三模式共用，关后 unbound 不停）。
	// 切换 proxy_mode 时已由上面的 proxyMode.Apply 统一处理，这里不重复执行。
	if _, hasMode := body["proxy_mode"]; !hasMode {
		_, hasHijack := body["dns_hijack"]
		_, hasExclude := body["dns_hijack_exclude"]
		_, hasExcludeText := body["dns_hijack_exclude_text"]
		_, hasVIP := body["dns_vip"]
		if hasHijack || hasExclude || hasExcludeText || hasVIP {
			dnsReq, err := switchRequestFromBody(body, s.lanCIDR())
			if err != nil {
				s.failLuCI(c, err.Error())
				return
			}
			changed, applyErr := s.proxyMode.ApplyDNS(dnsReq)
			if applyErr != nil {
				s.fail(c, 500, applyErr.Error())
				return
			}
			if changed {
				ok, msg := s.engine.ReloadRoutingPolicy()
				result["dataplane"] = map[string]any{"ok": ok, "message": msg}
			}
		}
	}

	if mode, ok := body["live_mode"].(string); ok && strings.TrimSpace(mode) != "" {
		mode = strings.ToLower(strings.TrimSpace(mode))
		switch mode {
		case "standard", "live_all_hy2", "live_catalog":
		default:
			s.fail(c, 400, "live_mode must be standard|live_all_hy2|live_catalog")
			return
		}
		if syncErr := cpsync.SyncRuntime(s.cfg, s.store, cpsync.Runtime{LiveMode: mode}); syncErr != nil {
			result["synced"] = false
			result["sync_error"] = syncErr.Error()
		} else {
			result["synced"] = true
		}
		result["live_mode"] = mode
		// Pull fresh bundle (liveMode bumps version) and re-apply dataplane.
		if client, err := s.controlPlaneClient(); err == nil {
			if bundle, err := client.PullConfig(); err == nil && bundle != nil {
				ok, msg := s.engine.ApplyPayload(bundle.Payload, bundle.Version, true)
				result["dataplane"] = map[string]any{"ok": ok, "message": msg}
				if !ok {
					result["live_mode_apply_error"] = msg
				}
			} else if err != nil {
				result["live_mode_pull_error"] = err.Error()
			}
		} else {
			result["live_mode_pull_error"] = err.Error()
		}
	}

	if dnsChanged {
		ok, msg := s.engine.ReloadDNS()
		result["dns_reload"] = map[string]any{"ok": ok, "message": msg}
	}
	if !routingChanged {
		// 其他设置仅持久化；DNS 已在上面显式重载。
	}
	s.ok(c, result)
}

// sanitizeDNSBody 归一化 DNS 设置并返回是否有 DNS 变更。
func sanitizeDNSBody(body map[string]any) bool {
	changed := false
	for _, key := range []string{
		"dns_domestic", "dns_domestic_secondary", "dns_intl", "dns_intl_secondary",
	} {
		if v, ok := body[key]; ok {
			body[key] = strings.TrimSpace(toString(v))
			changed = true
		}
	}
	if v, ok := body["dns_intl_mode"]; ok {
		mode := strings.ToLower(strings.TrimSpace(toString(v)))
		if mode != "plain" && mode != "doh" {
			mode = "doh"
		}
		body["dns_intl_mode"] = mode
		changed = true
	}
	if v, ok := body["dns_intl_fallback"]; ok {
		flag := 0
		if b, isBool := v.(bool); (isBool && b) || strings.EqualFold(toString(v), "true") || toString(v) == "1" {
			flag = 1
		}
		body["dns_intl_fallback"] = flag
		changed = true
	}
	return changed
}

// dnsDiffers 判断本次提交的 DNS 字段与已保存值是否不同，避免每次保存都触发重载。
func dnsDiffers(before, body map[string]any) bool {
	for key, val := range body {
		switch key {
		case "dns_domestic", "dns_domestic_secondary", "dns_intl", "dns_intl_secondary", "dns_intl_mode":
			if toString(before[key]) != toString(val) {
				return true
			}
		case "dns_intl_fallback":
			if (before[key] == true) != (toString(val) == "1") {
				return true
			}
		}
	}
	return false
}

// dnsIntlDiffers 判断国际 DNS 是否变化（只有国际侧需要上报平台线路）。
func dnsIntlDiffers(before, body map[string]any) bool {
	for _, key := range []string{"dns_intl", "dns_intl_secondary", "dns_intl_mode"} {
		if v, ok := body[key]; ok && toString(before[key]) != toString(v) {
			return true
		}
	}
	if v, ok := body["dns_intl_fallback"]; ok {
		return (before["dns_intl_fallback"] == true) != (toString(v) == "1")
	}
	return false
}

// settingsString 读取 settings/payload 字段，null 与 "<nil>" 都视为空串。
func settingsString(v any) string {
	if v == nil {
		return ""
	}
	s := strings.TrimSpace(toString(v))
	if s == "<nil>" || s == "null" {
		return ""
	}
	return s
}

// dnsLocalOverridePath 本地 DNS 覆盖文件：国内 DNS 只在本机生效，需在 bundle
// 被平台刷新后仍然保留，因此单独落盘供渲染器叠加。
func dnsLocalOverridePath(cfg *config.Config) string {
	return filepath.Join(filepath.Dir(cfg.Paths.UnboundConfig), "dns_local.json")
}

// patchBundleDNS 用本地设置覆盖 bundle 的 dns 块，保证 ReloadDNS 立即生效。
func (s *Server) patchBundleDNS() {
	st, err := s.store.GetSettings()
	if err != nil {
		return
	}
	dns := map[string]any{
		"intlServer":              toString(st["dns_intl"]),
		"intlServerSecondary":     toString(st["dns_intl_secondary"]),
		"intlMode":                toString(st["dns_intl_mode"]),
		"intlFallback":            st["dns_intl_fallback"] == true,
		"domesticServer":          toString(st["dns_domestic"]),
		"domesticServerSecondary": toString(st["dns_domestic_secondary"]),
	}
	if raw, err := os.ReadFile(s.cfg.Paths.ConfigBundle); err == nil {
		var bundle map[string]any
		if json.Unmarshal(raw, &bundle) == nil {
			bundle["dns"] = dns
			if updated, err := json.MarshalIndent(bundle, "", "  "); err == nil {
				_ = os.WriteFile(s.cfg.Paths.ConfigBundle, updated, 0o644)
			}
		}
	}
	// 国内 DNS 覆盖：平台 bundle 只带默认值，本机修改以此文件为准。
	s.writeDNSLocalOverride(st)
}

// writeDNSLocalOverride 落盘国内 DNS 覆盖（仅本机生效，跨 bundle 刷新保留）。
func (s *Server) writeDNSLocalOverride(st map[string]any) {
	local, _ := json.MarshalIndent(map[string]any{
		"domestic":          toString(st["dns_domestic"]),
		"domesticSecondary": toString(st["dns_domestic_secondary"]),
	}, "", "  ")
	_ = os.WriteFile(dnsLocalOverridePath(s.cfg), local, 0o644)
}

// syncLocalDNS 把本地国际 DNS 上报平台（写 Line + 审计）；失败标记 pending_sync。
func (s *Server) syncLocalDNS() {
	st, err := s.store.GetSettings()
	if err != nil {
		return
	}
	payload := map[string]any{
		"dns_intl_primary":   toString(st["dns_intl"]),
		"dns_intl_secondary": toString(st["dns_intl_secondary"]),
		"dns_intl_mode":      toString(st["dns_intl_mode"]),
		"dns_intl_fallback":  st["dns_intl_fallback"] == true,
	}
	pending := 0
	if client, cerr := s.controlPlaneClient(); cerr == nil {
		if err := client.UpdateDNS(payload); err != nil {
			pending = 1
			log.Printf("dns sync to control plane failed: %v", err)
		}
	} else {
		pending = 1
	}
	_ = s.store.UpdateSettings(map[string]any{"dns_pending_sync": pending})
}

func (s *Server) getProxyMode(c *gin.Context) {
	s.ok(c, s.proxyMode.Status())
}

func (s *Server) putProxyMode(c *gin.Context) {
	var body map[string]any
	if err := c.BindJSON(&body); err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	req, err := switchRequestFromBody(body, s.lanCIDR())
	if err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	st, err := s.proxyMode.Apply(req)
	if err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	s.ok(c, st)
}

func (s *Server) confirmProxyMode(c *gin.Context) {
	var body struct {
		Token string `json:"token"`
	}
	_ = c.BindJSON(&body)
	st, err := s.proxyMode.Confirm(body.Token)
	if err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	if syncErr := cpsync.SyncRuntime(s.cfg, s.store, cpsync.Runtime{ProxyMode: st.Mode}); syncErr != nil {
		s.ok(c, map[string]any{"status": st, "synced": false, "sync_error": syncErr.Error()})
		return
	}
	s.ok(c, map[string]any{"status": st, "synced": true})
}

func (s *Server) rollbackProxyMode(c *gin.Context) {
	st, err := s.proxyMode.Rollback()
	if err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	s.ok(c, st)
}

func (s *Server) putLogging(c *gin.Context) {
	var body struct {
		Level string `json:"level"`
	}
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	_ = os.Setenv("GFC_SINGBOX_LOG_LEVEL", body.Level)
	ok, msg := s.engine.ReapplyLocal(true)
	s.ok(c, map[string]any{"level": body.Level, "apply": ok, "message": msg})
}

func (s *Server) getRouteDevices(c *gin.Context) {
	devs := network.ListRouteDevices()
	s.ok(c, map[string]any{"devices": devs})
}

func (s *Server) unboundStatus(c *gin.Context) {
	_ = s.unboundMgr.EnsureTree()
	s.ok(c, s.unboundMgr.Status())
}

func (s *Server) unboundCheck(c *gin.Context) {
	s.ok(c, s.unboundMgr.CheckConfig())
}

func (s *Server) unboundCNBackup(c *gin.Context) {
	name, err := s.unboundMgr.BackupCN()
	if err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	s.ok(c, map[string]any{"backup": name})
}

func (s *Server) unboundCNRestore(c *gin.Context) {
	var body struct {
		Backup string `json:"backup"`
	}
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	if err := s.unboundMgr.RestoreCN(body.Backup); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	ok, msg := s.engine.ReloadDNS()
	s.ok(c, map[string]any{"restored": body.Backup, "reload": ok, "message": msg})
}

func (s *Server) unboundCNSync(c *gin.Context) {
	if err := s.unboundMgr.SyncCNFromBundle(); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	ok, msg := s.engine.ReloadDNS()
	s.ok(c, map[string]any{"synced": true, "reload": ok, "message": msg})
}

func (s *Server) unboundGetSnippet(c *gin.Context) {
	kind := c.Param("kind")
	text, err := s.unboundMgr.GetSnippet(kind)
	if err != nil {
		s.fail(c, 404, err.Error())
		return
	}
	generated, _ := s.unboundMgr.GetSnippetConf(kind)
	s.ok(c, map[string]any{"kind": kind, "content": text, "format": "dsl", "generated": generated})
}

func (s *Server) unboundPutSnippet(c *gin.Context) {
	kind := c.Param("kind")
	var body struct {
		Content string `json:"content"`
		Force   bool   `json:"force"`
	}
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	result, err := s.unboundMgr.PutSnippet(kind, body.Content, body.Force)
	if err != nil {
		// Use HTTP 200 + ok:false so BusyBox wget still returns the JSON body.
		payload := gin.H{
			"ok":    false,
			"error": gin.H{"message": err.Error()},
		}
		if result != nil {
			payload["data"] = result
		}
		c.JSON(http.StatusOK, payload)
		return
	}
	ok, msg := s.engine.ReloadDNS()
	s.ok(c, map[string]any{
		"kind":      kind,
		"reload":    ok,
		"message":   msg,
		"check":     s.unboundMgr.CheckConfig(),
		"audit":     result.Audit,
		"backup":    result.Backup,
		"generated": result.Generated,
	})
}

func (s *Server) unboundAuditSnippet(c *gin.Context) {
	kind := c.Param("kind")
	var body struct {
		Content string `json:"content"`
	}
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	entries, err := unboundmgr.ParseDSL(kind, body.Content)
	if err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	s.ok(c, s.unboundMgr.AuditWrite(kind, entries))
}

func (s *Server) unboundLookup(c *gin.Context) {
	q := strings.TrimSpace(c.Query("q"))
	if q == "" {
		s.fail(c, 400, "missing q")
		return
	}
	res, err := s.unboundMgr.Lookup(q)
	if err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	s.ok(c, res)
}

func (s *Server) policyEgressRoutes(c *gin.Context) {
	// Legacy placeholder path kept for old LuCI; prefer /policy-routing/*.
	eff, err := s.policyRouting().Effective()
	if err != nil {
		s.ok(c, map[string]any{
			"status":  "ready_store",
			"message": "请使用 /api/v1/policy-routing/（groups/policies/probe/system-rules）",
		})
		return
	}
	s.ok(c, map[string]any{
		"status":         "ready_store",
		"message":        "用户策略路由存盘/试算已开放；nft usr_* overlay 待阶段 B 接线。",
		"dataplane_note": eff.DataplaneNote,
		"policy_count":   len(eff.Policies),
		"group_count":    len(eff.Groups),
		"mark_path":      eff.MarkPath,
	})
}

func (s *Server) serveStaticMode(c *gin.Context, mode string) {
	if mode == "api" {
		c.JSON(http.StatusNotFound, gin.H{
			"ok":    false,
			"error": gin.H{"message": "管理界面请使用 LuCI: /cgi-bin/luci/admin/gfc"},
		})
		return
	}

	webRoot := s.cfg.Paths.WebRoot
	reqPath := c.Request.URL.Path

	if mode == "flash" {
		if reqPath == "/" {
			c.Redirect(http.StatusFound, "/flash.html")
			return
		}
		if reqPath != "/flash.html" && !strings.HasPrefix(reqPath, "/assets/") {
			c.Redirect(http.StatusFound, "/flash.html")
			return
		}
		if reqPath == "/flash.html" {
			c.File(filepath.Join(webRoot, "index.html"))
			return
		}
		fp := filepath.Join(webRoot, filepath.Clean("/"+reqPath))
		if st, err := os.Stat(fp); err == nil && !st.IsDir() {
			c.File(fp)
			return
		}
		c.File(filepath.Join(webRoot, "index.html"))
		return
	}

	path := reqPath
	if path == "/" {
		if mode == "admin" {
			path = "/index.html"
		} else {
			c.JSON(http.StatusNotFound, gin.H{"ok": false, "error": gin.H{"message": "use /api/v1"}})
			return
		}
	}
	fp := filepath.Join(webRoot, filepath.Clean("/"+path))
	if st, err := os.Stat(fp); err != nil || st.IsDir() {
		c.File(filepath.Join(webRoot, "index.html"))
		return
	}
	c.File(fp)
}

func readJSONFile(path string) map[string]any {
	data, err := os.ReadFile(path)
	if err != nil {
		return map[string]any{}
	}
	var m map[string]any
	if json.Unmarshal(data, &m) != nil {
		return map[string]any{}
	}
	return m
}

func parseInt(s string) (int, error) {
	var n int
	err := json.Unmarshal([]byte(s), &n)
	return n, err
}

// ============================================================================
// Phase 2 — Local Object CRUD + Policy Apply + Auth Handlers
// ============================================================================

// --- Auth ---

type loginBody struct {
	Password string `json:"password"`
}

func (s *Server) login(c *gin.Context) {
	var body loginBody
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	if strings.TrimSpace(body.Password) == "" {
		s.fail(c, 400, "password required")
		return
	}
	tok, err := s.authSvc.Login(body.Password)
	if err != nil {
		s.fail(c, 401, err.Error())
		return
	}
	s.ok(c, gin.H{"token": tok})
}

func (s *Server) authStatus(c *gin.Context) {
	exists := s.authSvc.AdminExists()
	s.ok(c, gin.H{
		"admin_exists": exists,
		"admin":        exists,
	})
}

type changePasswordBody struct {
	Current string `json:"current"`
	New     string `json:"new"`
}

func (s *Server) changePassword(c *gin.Context) {
	var body changePasswordBody
	if err := c.BindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	if strings.TrimSpace(body.New) == "" {
		s.fail(c, 400, "new password required")
		return
	}

	// If no admin.json exists, accept "first-time setup" — no current needed.
	if s.authSvc.AdminExists() {
		if err := s.authSvc.VerifyPassword(body.Current); err != nil {
			s.fail(c, 401, "current password incorrect")
			return
		}
	}
	if err := s.authSvc.SetPassword(body.New); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	s.ok(c, gin.H{"ok": true})
}

// --- Address CRUD ---

func (s *Server) listAddresses(c *gin.Context) {
	list, err := s.objs.ListAddresses()
	if err != nil {
		s.fail(c, 500, err.Error())
		return
	}
	s.ok(c, list)
}

func (s *Server) createAddress(c *gin.Context) {
	var a objects.Address
	if err := c.BindJSON(&a); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	created, err := s.objs.CreateAddress(a)
	if err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	s.ok(c, created)
}

func (s *Server) updateAddress(c *gin.Context) {
	id := c.Param("id")
	var a objects.Address
	if err := c.BindJSON(&a); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	if strings.TrimSpace(a.ID) == "" {
		a.ID = id
	}
	updated, err := s.objs.UpdateAddress(id, a)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			s.fail(c, 404, err.Error())
		} else {
			s.fail(c, 400, err.Error())
		}
		return
	}
	s.ok(c, updated)
}

func (s *Server) deleteAddress(c *gin.Context) {
	id := c.Param("id")
	if err := s.objs.DeleteAddress(id); err != nil {
		if strings.Contains(err.Error(), "not found") {
			s.fail(c, 404, err.Error())
		} else {
			s.fail(c, 500, err.Error())
		}
		return
	}
	s.ok(c, gin.H{"ok": true})
}

// --- Group CRUD ---

func (s *Server) listAddressGroups(c *gin.Context) {
	list, err := s.objs.ListGroups()
	if err != nil {
		s.fail(c, 500, err.Error())
		return
	}
	s.ok(c, list)
}

func (s *Server) createAddressGroup(c *gin.Context) {
	var g objects.AddressGroup
	if err := c.BindJSON(&g); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	created, err := s.objs.CreateGroup(g)
	if err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	s.ok(c, created)
}

func (s *Server) updateAddressGroup(c *gin.Context) {
	id := c.Param("id")
	var g objects.AddressGroup
	if err := c.BindJSON(&g); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	if strings.TrimSpace(g.ID) == "" {
		g.ID = id
	}
	updated, err := s.objs.UpdateGroup(id, g)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			s.fail(c, 404, err.Error())
		} else {
			s.fail(c, 400, err.Error())
		}
		return
	}
	s.ok(c, updated)
}

func (s *Server) deleteAddressGroup(c *gin.Context) {
	id := c.Param("id")
	if err := s.objs.DeleteGroup(id); err != nil {
		if strings.Contains(err.Error(), "not found") {
			s.fail(c, 404, err.Error())
		} else {
			s.fail(c, 500, err.Error())
		}
		return
	}
	s.ok(c, gin.H{"ok": true})
}

// --- App CRUD ---

func (s *Server) listApps(c *gin.Context) {
	list, err := s.objs.ListApps()
	if err != nil {
		s.fail(c, 500, err.Error())
		return
	}
	s.ok(c, list)
}

func (s *Server) createApp(c *gin.Context) {
	var a objects.AppEntry
	if err := c.BindJSON(&a); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	created, err := s.objs.CreateApp(a)
	if err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	s.ok(c, created)
}

func (s *Server) updateApp(c *gin.Context) {
	id := c.Param("id")
	var a objects.AppEntry
	if err := c.BindJSON(&a); err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	if strings.TrimSpace(a.ID) == "" {
		a.ID = id
	}
	updated, err := s.objs.UpdateApp(id, a)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			s.fail(c, 404, err.Error())
		} else {
			s.fail(c, 400, err.Error())
		}
		return
	}
	s.ok(c, updated)
}

func (s *Server) deleteApp(c *gin.Context) {
	id := c.Param("id")
	if err := s.objs.DeleteApp(id); err != nil {
		if strings.Contains(err.Error(), "not found") {
			s.fail(c, 404, err.Error())
		} else {
			s.fail(c, 500, err.Error())
		}
		return
	}
	s.ok(c, gin.H{"ok": true})
}

// --- Policy apply / audit（旧 sing-box 链路，已下线） ---
