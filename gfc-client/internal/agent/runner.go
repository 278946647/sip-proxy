package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/278946647/sip-proxy/gfc-client/internal/api"
	"github.com/278946647/sip-proxy/gfc-client/internal/activation"
	"github.com/278946647/sip-proxy/gfc-client/internal/config"
	"github.com/278946647/sip-proxy/gfc-client/internal/controlplane"
	"github.com/278946647/sip-proxy/gfc-client/internal/cpsync"
	"github.com/278946647/sip-proxy/gfc-client/internal/dataplane"
	"github.com/278946647/sip-proxy/gfc-client/internal/envfile"
	"github.com/278946647/sip-proxy/gfc-client/internal/linecode"
	"github.com/278946647/sip-proxy/gfc-client/internal/metrics"
	"github.com/278946647/sip-proxy/gfc-client/internal/objects"
	"github.com/278946647/sip-proxy/gfc-client/internal/policyrouting"
	payloadutil "github.com/278946647/sip-proxy/gfc-client/internal/payload"
	"github.com/278946647/sip-proxy/gfc-client/internal/proxymode"
	"github.com/278946647/sip-proxy/gfc-client/internal/reversessh"
	"github.com/278946647/sip-proxy/gfc-client/internal/stats"
	"github.com/278946647/sip-proxy/gfc-client/internal/store"
	"github.com/278946647/sip-proxy/gfc-client/internal/traffic"
	"github.com/278946647/sip-proxy/gfc-client/internal/tunnels"
	"github.com/278946647/sip-proxy/gfc-client/internal/upgrade"
)

type Runner struct {
	cfg                  *config.Config
	store                *store.Store
	engine               *dataplane.Engine
	activation           *activation.Service
	revSSH               *reversessh.Manager
	pendingReverseSSH    bool
	lastRevSSHMsg        string
	objectsStore         *objects.Store
	lastPlatformSync     time.Time
	platformSyncInterval time.Duration // 兜底全量拉取间隔（默认 5m）
	lastPlatformMeta     time.Time
	platformMetaInterval time.Duration // 订阅指纹轮询间隔（默认 15s）
	platformMetaVersion  string        // 上次已同步的订阅指纹
	platformApplyPending bool // platform 对象已 mirror 到 policyrouting store 但 nft apply 未确认成功
	lastPlatformApplyAttempt time.Time

	// ADR-0004 分流出口：平台下发 secondary_egresses[] → pline-<id> 隧道。
	tunnels             *tunnels.Manager
	egressStates        []tunnels.PlatformEgressState
	egressSpecHash      string
	lastEgressReconcile time.Time
}

func NewRunner(cfg *config.Config, st *store.Store) *Runner {
	engine := dataplane.New(cfg)
	objStore := objects.NewStore(cfg)
	_ = objStore.Ensure()
	metaInterval := envDuration("GFC_PLATFORM_META_INTERVAL", 15*time.Second)
	if v := strings.TrimSpace(os.Getenv("GFC_PLATFORM_META_INTERVAL")); strings.EqualFold(v, "off") {
		metaInterval = 0 // 关闭指纹轮询，退回 5 分钟全量拉取（应急开关）
	}
	return &Runner{
		cfg:                  cfg,
		store:                st,
		engine:               engine,
		activation:           activation.New(cfg, st, engine),
		revSSH:               reversessh.New(cfg),
		objectsStore:         objStore,
		tunnels:              tunnels.New(cfg),
		platformSyncInterval: envDuration("GFC_PLATFORM_SYNC_INTERVAL", 5*time.Minute),
		platformMetaInterval: metaInterval,
	}
}

func (r *Runner) Run() {
	rec := traffic.NewRecorder(r.store)
	go rec.Run(r.engine)

	// 系统指标（CPU/内存/磁盘）历史采集，供 Dashboard 趋势图
	go metrics.NewSystemRecorder(r.store).Run()

	if r.hasNoCredentials() {
		// 退库/解绑后本地仍留着旧 bundle：无 token 且无线路码时绝不能复用，
		// 否则设备会继续按旧线路转发，平台既管不到也不计费。
		r.decommissionDataplane("no_credentials")
	} else {
		if ok, msg := r.engine.ReapplyLocal(true); !ok {
			fmt.Printf("bootstrap dataplane failed: %s\n", msg)
		} else {
			fmt.Printf("bootstrap dataplane: %s\n", msg)
		}
		// C2: 开机时 gfc-routing 常早于 gfctun 就绪，策略路由被推迟到 hotplug；
		// 这里非阻塞补一次 start 兜底，不等待、不调整启动时序。
		r.retryRoutingStart()
	}
	// 启动时若 policyrouting store 已含 platform 条目但 nft 可能未生效
	// （上次 apply 失败 / 二进制升级），标记 pending 让首次 tick 补 apply.
	if r.policyroutingHasPlatformEntries() {
		r.platformApplyPending = true
	}
	ticker := time.NewTicker(time.Duration(r.cfg.PollSeconds) * time.Second)
	defer ticker.Stop()
	for {
		r.tick()
		delay := r.cfg.PollSeconds
		if r.pendingReverseSSH {
			fast := r.cfg.PollSecondsFast
			if fast > 0 && fast < delay {
				delay = fast
			}
		}
		ticker.Reset(time.Duration(delay) * time.Second)
		<-ticker.C
	}
}

func (r *Runner) tick() {
	if reversessh.ConsumeRestoreRequest() {
		if ok, msg := r.revSSH.RestoreAfterNetwork(); msg != "" {
			fmt.Printf("reverse ssh restore: %s (ok=%v)\n", msg, ok)
		}
		r.pendingReverseSSH = true
	}

	state, stateErr := r.activation.LoadClientState()
	hasToken := stateErr == nil && state != nil && state.ClientToken != ""

	code, payload, actErr := r.activation.ReadActivation()
	hasLineCode := actErr == nil && code != "" && linecode.IsLine(payload)

	// If a new line code has been flashed since the last activation, drop the
	// stale token so we re-activate against the new line. The activation file
	// is the authoritative source of the device's intended line.
	if hasToken && hasLineCode {
		// payload["lineId"] comes from linecode.Decode (JSON → map[string]any), so a
		// numeric line id arrives as float64; tolerate string/int forms too.
		var wantLineID int64
		switch v := payload["lineId"].(type) {
		case float64:
			wantLineID = int64(v)
		case string:
			wantLineID, _ = strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		case int:
			wantLineID = int64(v)
		case int64:
			wantLineID = v
		}
		if wantLineID != 0 && int64(state.LineID) != wantLineID {
			fmt.Printf("new line code detected (want=%d current=%d); dropping stale token to re-activate\n",
				wantLineID, state.LineID)
			_ = os.Remove(r.cfg.Paths.StateFile)
			hasToken = false
			state = nil
		}
	}

	var servers []string
	if hasLineCode {
		servers = r.resolveServers(payload)
	} else {
		servers = r.envServers()
	}

	// Soft factory reset clears line code but keeps token — stay platform-managed.
	// 无 token 无线路码时不能直接 return：要落到下方走 ping 生命线（硬退库后被清码 /
	// 全新未刷码），让平台感知设备在线，已认领则恢复管理通道（ADR-0006 §3 与 ping 重新认领协作）。
	// ping 返回 unknown 时其内部 fallback 仍会写「请刷入线路码」，提示不丢。
	if !hasLineCode {
		if len(servers) == 0 {
			r.writeIdle("缺少控制平台地址")
			return
		}
	} else if len(servers) == 0 {
		r.writeIdle("线路码缺少控制平台地址")
		return
	}

	var client *controlplane.Client
	if !hasToken {
		if !hasLineCode {
			// 无 token 无线路码（硬退库后被清码 / 全新未刷码）：走 ping 生命线，
			// 让平台感知设备在线；已认领则恢复管理通道。
			r.pingAndMaybeRecover(servers, "请刷入线路码")
			return
		}
		var err error
		client, err = controlplane.New(servers, "")
		if err != nil {
			r.writeIdle(err.Error())
			return
		}
		mac := metrics.MACAddress()
		deviceID := metrics.DeviceIDFromMAC(mac)
		st, err := client.Activate(code, r.cfg.DeviceName, mac, deviceID, r.cfg.ProxyMode, upgrade.LocalVersion())
		if err != nil {
			fmt.Printf("activate error: %v\n", err)
			// 激活被拒（如硬退库 403）时仍走 ping 生命线保活，避免设备从平台彻底失联。
			r.pingAndMaybeRecover(servers, "激活失败: "+err.Error())
			return
		}
		state = st
		// Prefer line TID as local display name when hostname is a stock placeholder
		// (e.g. ImmortalWrt "(none)"); platform also maps placeholders → TID.
		deviceName := r.cfg.DeviceName
		if st.TID != "" && isPlaceholderDeviceName(deviceName) {
			deviceName = st.TID
			r.cfg.DeviceName = st.TID
		}
		if err := r.saveState(st); err != nil {
			fmt.Printf("save state: %v\n", err)
		}
		_ = r.store.SaveDevice(store.Device{
			DeviceKey: st.DeviceKey, DeviceName: deviceName, LanMAC: mac,
			DeviceID: deviceID, LineID: st.LineID, TID: st.TID, ClientToken: st.ClientToken,
			ControlPlaneURL: client.ActiveServer(), ProxyMode: r.cfg.ProxyMode, State: "active",
		})
		client, _ = controlplane.New(servers, st.ClientToken)
		fmt.Printf("activated line=%s via %s\n", st.TID, client.ActiveServer())
	} else {
		var err error
		client, err = controlplane.New(servers, state.ClientToken)
		if err != nil {
			return
		}
		if state.TID != "" && isPlaceholderDeviceName(r.cfg.DeviceName) {
			r.cfg.DeviceName = state.TID
		}
	}

	reachable := client.CheckReachable()
	m := metrics.Collect(r.cfg, client.ActiveServer(), reachable)
	sampleIface := config.TunInterface
	if egress, ok := m["egress"].(map[string]any); ok {
		// 按实际出口网卡采样：AWG 出口读 awg0，VLESS 出口读 gfctun。
		if iface, _ := egress["actual_iface"].(string); iface != "" {
			sampleIface = iface
		}
	}
	if r.engine.IsDirectMode() {
		stats.ResetTunnelSampler()
	} else if tunnel := stats.SampleTunnel(sampleIface, r.cfg.PollSeconds); tunnel != nil {
		m["tunnel_traffic"] = tunnel
	}
	m["agent_state"] = "active"
	device := map[string]any{"device_key": state.DeviceKey, "line_id": state.LineID, "tid": state.TID}
	_ = metrics.WriteStatus(r.cfg.Paths.StatusFile, m, device)

	pubKey, _ := r.revSSH.EnsureKeypair()
	hb, err := client.Heartbeat(m, r.cfg.DeviceName, nil, nil, pubKey, nil, proxymode.CommittedMode(r.cfg), upgrade.LocalVersion(), upgrade.BaseVersion(), upgrade.BoardModel(), upgrade.RuntimeArch(), nil, r.heartbeatEgresses())
	r.pendingReverseSSH = false
	if err != nil {
		fmt.Printf("heartbeat: %v\n", err)
		if strings.Contains(err.Error(), "401") || strings.Contains(strings.ToLower(err.Error()), "invalid client token") {
			// Hard-retire invalidates token; clear local state so we do not loop forever.
			// Soft unbind keeps token — do not clear on generic heartbeat errors.
			fmt.Printf("heartbeat auth failed; clearing client state (re-flash or reclaim required)\n")
			// 平台已硬退库：本地旧的 awg/sing-box 数据面必须清掉，否则仍按旧线路转发。
			r.decommissionDataplane("token_revoked")
			_ = os.Remove(r.cfg.Paths.StateFile)
			return
		}
	} else {
		cmd := reversessh.ParseCommand(nil)
		var deviceCmdAck map[string]any
		if hb != nil {
			r.applyServerURLs(hb.ServerURLs)
			cmd = reversessh.ParseCommand(hb.ReverseSSH)
			if err := reversessh.EnsureWebSSHAuthorizedKey(hb.WebSSHAuthorizedKey); err != nil {
				fmt.Printf("webssh authorized key: %v\n", err)
			}
			if hb.DeviceCommand != nil {
				deviceCmdAck = r.applyDeviceCommand(hb.DeviceCommand)
			}
		}
		ok, msg, active := r.syncReverseSSH(cmd)
		if reversessh.ProcessRunning() {
			active = true
		}
		if cmd != nil && cmd.Enabled && !active {
			r.pendingReverseSSH = true
		}
		status := map[string]any{"active": active}
		if !active && ok && msg == "reverse ssh disabled" {
			status["active"] = false
		}
		if active {
			status["active"] = true
		}
		if _, err := client.Heartbeat(m, r.cfg.DeviceName, nil, nil, "", status, proxymode.CommittedMode(r.cfg), upgrade.LocalVersion(), upgrade.BaseVersion(), upgrade.BoardModel(), upgrade.RuntimeArch(), deviceCmdAck, r.heartbeatEgresses()); err != nil {
			fmt.Printf("heartbeat status: %v\n", err)
		}
		// 仅在状态变化时打印，避免默认关闭状态下每 3 秒刷一条日志。
		if msg != "" && msg != r.lastRevSSHMsg {
			fmt.Printf("reverse ssh: %s\n", msg)
		}
		r.lastRevSSHMsg = msg
	}

	bundle, err := client.PullConfig()
	if err != nil {
		fmt.Printf("pull config: %v\n", err)
		return
	}
	payload2 := bundle.Payload

	// C2: 对象目录中心订阅同步 — 每 15s 探测订阅指纹，变化即拉取；
	// 5 分钟兜底全量。拉取后合并进本地 objects store 并触发 reapply.
	if err := r.syncPlatformObjects(client); err != nil {
		fmt.Printf("sync platform objects: %v\n", err)
	}
	// 节流外重试：若 platform 对象已 mirror 到 policyrouting store 但 nft
	// apply 尚未成功（常见于启动时 gfc-routing 表还没就绪），每个 tick 重试.
	if r.platformApplyPending && time.Since(r.lastPlatformApplyAttempt) > 10*time.Second {
		r.tryApplyPlatformDataplane()
	}

	// B: 版本校验。formatVersion / configSchemaVersion 由控制平台下发，
	// 低于盒子支持的版本时拒绝 apply（平台回退了或盒子需要升级）。
	// 新版本字段缺失（老平台）仍然兼容。
	if ok, msg := payloadutil.ValidateVersion(payload2); !ok {
		fmt.Printf("reconcile version check FAILED: %s\n", msg)
		fmt.Printf("  agent min format=%s schema=%d, platform format=%q schema=%d\n",
			payloadutil.MinFormatVersion, payloadutil.MinConfigSchemaVersion,
			payloadutil.FormatVersion(payload2), payloadutil.ConfigSchemaVersion(payload2))
		// 拒绝 apply，不 AckConfig，也不更新 AppliedVersion
		// 但继续后续的 heartbeat 等逻辑，下次 tick 再拉
		return
	}

	r.applyPlatformDeviceName(payload2)
	r.mergePayloadProxyMode(payload2)
	// ADR-0004 阶段 B：平台下发的分流出口 reconcile（与主出口 apply 独立）。
	r.reconcilePlatformEgresses(payload2)
	r.reconcileRoutingScheme(payload2, bundle.Version, state.AppliedVersion)
	if cp := client.ActiveServer(); cp != "" {
		payload2["controlPlaneServers"] = []any{cp}
	}

	needApply := state.AppliedVersion != bundle.Version
	if !needApply {
		needApply = !r.configMatches(payload2)
	}
	if needApply {
		ok, msg := r.engine.ApplyPayload(payload2, bundle.Version, true)
		if ok {
			_ = client.AckConfig(bundle.Version, "applied", msg)
			state.AppliedVersion = bundle.Version
			_ = r.saveState(state)
			r.syncNode(payload2)
			_ = r.store.SaveDevice(store.Device{
				DeviceKey: state.DeviceKey, DeviceName: r.cfg.DeviceName,
				LineID: state.LineID, TID: state.TID, ClientToken: state.ClientToken,
				ControlPlaneURL: client.ActiveServer(), ProxyMode: r.cfg.ProxyMode,
				State: "active", AppliedVersion: bundle.Version,
			})
			fmt.Printf("applied version=%s %s\n", bundle.Version, msg)
			// payload 可能带了新的三档语义（default_action），需要重放策略尾规则。
			r.platformApplyPending = true
			r.tryApplyPlatformDataplane()
			r.retryRoutingStart()
		} else {
			_ = client.AckConfig(bundle.Version, "failed", msg)
			fmt.Printf("apply failed: %s\n", msg)
		}
	}
}

// retryRoutingStart 在 apply 成功后补一次 gfc-routing start（后台，不阻塞 tick）：
// 首次 apply 时出口隧道往往还没起来，策略路由会被推迟到 hotplug；hotplug 偶发
// 缺失时这里兜底。已有策略路由/未配置隧道时不动作。
//
// P5: 原实现固定 sleep 20s 才兜底。AWG 线路出口接口是 awg0，而 hotplug
// 99-gfc-tun 只匹配 gfctun、不会触发，因此 AWG 激活后策略路由只能等满 20s，
// 是“刷码→出口生效 ~43s”的主因。改为轮询出口隧道（awg0/gfctun）就绪，就绪后
// 立即起策略路由；20s 仍作为超时兜底，故障场景行为不变。
//
// P7: 轮询期间若已被清场（bundle 变直连）或失去凭据，则跳过，避免与 decommission
// 的 gfc-routing stop + 直连覆盖竞争。
func (r *Runner) retryRoutingStart() {
	if _, err := os.Stat(r.cfg.Paths.SingboxConfig); err != nil {
		return // 未配置隧道（未激活）：没有策略路由可补
	}
	go func() {
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			if policyRouteInstalled() {
				return
			}
			if egressTunnelUp() {
				break
			}
			time.Sleep(1 * time.Second)
		}
		if policyRouteInstalled() {
			return
		}
		if payloadutil.IsDirect(r.engine.LoadBundle()) || r.hasNoCredentials() {
			return
		}
		root := r.cfg.Paths.Root
		script := filepath.Join(root, "deploy", "immortalwrt", "gfc-routing.sh")
		if _, err := os.Stat(script); err != nil {
			script = filepath.Join(root, "deploy", "gfc-routing.sh")
			if _, err := os.Stat(script); err != nil {
				return
			}
		}
		// Debounce against concurrent start callers. A single mode switch can
		// trigger gfc-routing start from the live-apply path, hotplug
		// 99-gfc-tun, the after-sing-box hook, AND here. If a full apply
		// already completed very recently, policyRouteInstalled() was already
		// verified above, so queuing another start only blocks ~30s on the
		// lock and re-flaps the dataplane. Skip the redundant call.
		if gfcRoutingAppliedRecently(8 * time.Second) {
			fmt.Printf("routing retry: gfc-routing applied recently, skipping redundant start\n")
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "sh", script, "start")
		cmd.Env = append(os.Environ(), "GFC_ROUTING_TUN_WAIT=10")
		out, err := cmd.CombinedOutput()
		if err != nil {
			fmt.Printf("routing retry: gfc-routing start failed: %v (%s)\n", err, strings.TrimSpace(string(out)))
			return
		}
		fmt.Printf("routing retry: gfc-routing start ok\n")
	}()
}

// gfcRoutingAppliedRecently reports whether gfc-routing.sh wrote its apply
// marker (a full start completed) within the given window. Used to debounce
// retryRoutingStart against the other start callers (live-apply path, hotplug
// 99-gfc-tun, after-sing-box hook) so one mode switch doesn't queue several
// concurrent gfc-routing starts that serialize on the lock and flap the
// dataplane for minutes.
func gfcRoutingAppliedRecently(window time.Duration) bool {
	fi, err := os.Stat("/var/run/gfc-routing.applied")
	if err != nil {
		return false
	}
	return time.Since(fi.ModTime()) < window
}

// egressTunnelUp 检查出口隧道接口（awg0/gfctun）是否已存在且 UP，
// 供 retryRoutingStart 判断何时可以起策略路由。
func egressTunnelUp() bool {
	ifaces, err := net.Interfaces()
	if err != nil {
		return false
	}
	for _, iface := range ifaces {
		if (iface.Name == "awg0" || iface.Name == "gfctun") && iface.Flags&net.FlagUp != 0 {
			return true
		}
	}
	return false
}

// hasNoCredentials 判断本地已无 client token，且残留的 bundle 仍是代理配置。
// 纯新盒子（无 bundle / 已是直连）返回 false，避免首启多做一次清场。
func (r *Runner) hasNoCredentials() bool {
	if st, err := r.activation.LoadClientState(); err == nil && st != nil && strings.TrimSpace(st.ClientToken) != "" {
		return false
	}
	return !payloadutil.IsDirect(r.engine.LoadBundle())
}

// decommissionDataplane 解绑/退库后的清场：停隧道（awg0 + sing-box + TUN/nft/策略路由）
// 并切回直连（保留 DNS 劫持与 SNAT，业务不断网）。用于软恢复出厂、token 失效与
// 无凭据启动三种场景，避免设备按旧线路继续转发。
func (r *Runner) decommissionDataplane(reason string) {
	script := filepath.Join(r.cfg.Paths.Root, "deploy", "immortalwrt", "gfc-routing.sh")
	if _, err := os.Stat(script); err != nil {
		script = filepath.Join(r.cfg.Paths.Root, "deploy", "gfc-routing.sh")
	}
	if _, err := os.Stat(script); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		out, err := exec.CommandContext(ctx, "sh", script, "stop").CombinedOutput()
		cancel()
		if err != nil {
			fmt.Printf("decommission(%s): gfc-routing stop: %v (%s)\n", reason, err, strings.TrimSpace(string(out)))
		}
	}
	// ApplyDirect 会写 idle sing-box 配置（清掉 socks/vless 出站）、覆盖 bundle 为直连，
	// 并重跑 gfc-routing direct（DNS 劫持 + SNAT）。
	payload := map[string]any{
		"dataplaneMode": "direct",
		"reason":        reason,
		"node":          map[string]any{"address": ""},
	}
	if ok, msg := r.engine.ApplyDirect(payload, "direct-"+reason, true); !ok {
		fmt.Printf("decommission(%s): apply direct failed: %s\n", reason, msg)
		return
	}
	fmt.Printf("decommission(%s): tunnel stopped, direct egress restored\n", reason)
}

// policyRouteInstalled 判断策略路由表是否已有默认路由。
func policyRouteInstalled() bool {
	table := strings.TrimSpace(os.Getenv("GFC_POLICY_TABLE"))
	if table == "" {
		table = "2022"
	}
	out, err := exec.Command("ip", "-4", "route", "show", "table", table).Output()
	return err == nil && strings.TrimSpace(string(out)) != ""
}

func (r *Runner) syncNode(payload map[string]any) {
	node, _ := payload["node"].(map[string]any)
	vless, _ := payload["vless"].(map[string]any)
	if node == nil {
		return
	}
	id := fmt.Sprint(node["id"])
	name, _ := node["name"].(string)
	addr, _ := node["address"].(string)
	port := 443
	if p, ok := node["port"].(float64); ok {
		port = int(p)
	}
	uuid, _ := vless["uuid"].(string)
	cfg := map[string]any{"node": node, "vless": vless}
	_ = r.store.UpsertNode(id, name, addr, port, uuid, cfg)
}

func (r *Runner) configMatches(p map[string]any) bool {
	if payloadutil.IsDirect(p) {
		return r.engine.IsDirectMode()
	}
	if r.engine.IsDirectMode() {
		return false
	}
	old := r.engine.LoadBundle()
	if old == nil {
		return false
	}
	if fmt.Sprint(old["proxyMode"]) != fmt.Sprint(p["proxyMode"]) {
		return false
	}
	if payloadutil.RoutingMode(old) != payloadutil.RoutingMode(p) {
		return false
	}
	// 直连与规则分流共用 split 数据面，但 default_action 不同，必须按三档比较。
	if payloadutil.Scheme(old) != payloadutil.Scheme(p) {
		return false
	}
	return r.currentSingboxMatches(p)
}

func (r *Runner) mergePayloadProxyMode(payload map[string]any) {
	// Device Web is authoritative. Ignore control-plane proxyMode writes.
	payload["proxyMode"] = r.cfg.ProxyMode
}

func (r *Runner) reconcileRoutingScheme(cpPayload map[string]any, cpVersion, appliedVersion string) {
	local := r.engine.LoadBundle()
	if local == nil {
		return
	}
	localMode := payloadutil.Scheme(local)
	cpMode := payloadutil.Scheme(cpPayload)
	if localMode == cpMode {
		return
	}
	// New bundle version from control plane — platform change wins.
	if cpVersion != appliedVersion {
		return
	}
	// 盒子本地改动（含直连）优先回传，避免 direct 被折叠成 split。
	if err := cpsync.SyncRuntime(r.cfg, r.store, cpsync.Runtime{RoutingScheme: localMode}); err != nil {
		fmt.Printf("sync routing to control plane: %v\n", err)
	}
	cpPayload["routingScheme"] = localMode
}

func (r *Runner) currentSingboxMatches(payload map[string]any) bool {
	node, _ := payload["node"].(map[string]any)
	if node == nil {
		return false
	}
	wantServer := strings.TrimSpace(fmt.Sprint(node["address"]))
	if wantServer == "" {
		return false
	}
	data, err := os.ReadFile(r.cfg.Paths.SingboxConfig)
	if err != nil {
		return false
	}
	var cfg map[string]any
	if json.Unmarshal(data, &cfg) != nil {
		return false
	}
	hasTun := false
	if inbounds, ok := cfg["inbounds"].([]any); ok {
		for _, item := range inbounds {
			m, _ := item.(map[string]any)
			if fmt.Sprint(m["type"]) == "tun" {
				hasTun = true
				break
			}
		}
	}
	hasNode := false
	if outbounds, ok := cfg["outbounds"].([]any); ok {
		for _, item := range outbounds {
			m, _ := item.(map[string]any)
			if fmt.Sprint(m["type"]) == "vless" && strings.TrimSpace(fmt.Sprint(m["server"])) == wantServer {
				hasNode = true
				break
			}
		}
	}
	return hasTun && hasNode
}

func (r *Runner) saveState(st *controlplane.ClientState) error {
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.cfg.Paths.StateFile), 0o755); err != nil {
		return err
	}
	return os.WriteFile(r.cfg.Paths.StateFile, raw, 0o600)
}

func (r *Runner) writeIdle(msg string) {
	servers := r.envServers()
	cp := ""
	if len(servers) > 0 {
		cp = servers[0]
	}
	m := metrics.Collect(r.cfg, cp, false)
	m["agent_state"] = "waiting_line_code"
	m["agent_message"] = msg
	_ = metrics.WriteStatus(r.cfg.Paths.StatusFile, m, map[string]any{})
}

// pingAndMaybeRecover 是盒子无 token 时的生命线（硬退库后 / 认领前）。
// 向平台发免鉴权保活探针 /clients/ping：
//   - retired：平台有未认领墓碑，仅刷新在线状态，提示等待认领（平台已退库列表可见在线）；
//   - claimed：管理员已认领，平台下发新 token，写入 state 后下一轮 tick 恢复管理通道
//     （心跳 / 拉配置 / reverse SSH），但因无线路仍拉取 line_unbound 配置，数据面保持 idle；
//   - unknown / 网络错误：写 fallback 提示，下一轮 tick 重试。
func (r *Runner) pingAndMaybeRecover(servers []string, fallback string) {
	client, err := controlplane.New(servers, "")
	if err != nil {
		r.writeIdle(fallback)
		return
	}
	mac := metrics.MACAddress()
	deviceID := metrics.DeviceIDFromMAC(mac)
	res, err := client.Ping(mac, deviceID, upgrade.LocalVersion())
	if err != nil {
		// 网络不可达：保留原提示，下一轮 tick 重试，不刷屏。
		r.writeIdle(fallback)
		return
	}
	switch res.Status {
	case "claimed":
		if res.ClientToken != "" {
			// ClientState 仅承载凭据：token/device_key/device_id。ControlPlaneURL/State
			// 属于 store.Device（见下），不要写进 ClientState 字面量，否则编译不过。
			st := &controlplane.ClientState{
				DeviceID:    res.DeviceID,
				DeviceKey:   res.DeviceKey,
				ClientToken: res.ClientToken,
			}
			if err := r.saveState(st); err != nil {
				fmt.Printf("ping recover: save state: %v\n", err)
			}
			_ = r.store.SaveDevice(store.Device{
				DeviceKey: res.DeviceKey, DeviceName: r.cfg.DeviceName, LanMAC: mac,
				DeviceID: deviceID, ClientToken: res.ClientToken,
				ControlPlaneURL: client.ActiveServer(), ProxyMode: r.cfg.ProxyMode, State: "active",
			})
			fmt.Printf("ping: device reclaimed, token issued (device_id=%d); restoring management channel\n", res.DeviceID)
			r.writeIdle("已认领，正在恢复管理通道…")
			return
		}
		r.writeIdle("已认领，等待平台下发凭据…")
	case "retired":
		r.writeIdle("设备已退库，等待管理员认领")
	default:
		r.writeIdle(fallback)
	}
}

func (r *Runner) resolveServers(payload map[string]any) []string {
	urls := linecode.ServerURLs(payload)
	if len(urls) > 0 {
		return urls
	}
	return r.envServers()
}

// objectGroupsFingerprint 与控制平台 /clients/me/object-groups/meta 使用同一
// 算法：sha256(按 id 升序的 "id:version" 逗号串) 取前 16 位。
func objectGroupsFingerprint(groups []controlplane.ObjectGroup) string {
	sorted := append([]controlplane.ObjectGroup{}, groups...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	parts := make([]string, 0, len(sorted))
	for _, g := range sorted {
		parts = append(parts, fmt.Sprintf("%d:%d", g.ID, g.Version))
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, ",")))
	return hex.EncodeToString(sum[:])[:16]
}

// envDuration 读取环境变量覆盖时长，支持 "30"（秒）或 "30s"/"2m" 形式。
func envDuration(key string, def time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	if n, err := strconv.Atoi(v); err == nil {
		if n > 0 {
			return time.Duration(n) * time.Second
		}
		return def
	}
	if d, err := time.ParseDuration(v); err == nil && d > 0 {
		return d
	}
	return def
}

func (r *Runner) envServers() []string {
	var urls []string
	for _, key := range []string{"SERVER_URL", "SERVER_URL_FALLBACK"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			urls = append(urls, strings.TrimRight(v, "/"))
		}
	}
	return urls
}

func (r *Runner) applyServerURLs(remote []string) {
	if len(remote) == 0 {
		return
	}
	local := r.envServers()
	if len(local) == len(remote) {
		same := true
		for i := range local {
			if local[i] != strings.TrimRight(remote[i], "/") {
				same = false
				break
			}
		}
		if same {
			return
		}
	}
	if err := envfile.Set(r.cfg.Paths.EnvFile, "SERVER_URL", remote[0]); err != nil {
		fmt.Printf("apply server_url: write SERVER_URL failed: %v\n", err)
		return
	}
	_ = os.Setenv("SERVER_URL", remote[0])
	if len(remote) > 1 {
		if err := envfile.Set(r.cfg.Paths.EnvFile, "SERVER_URL_FALLBACK", remote[1]); err != nil {
			fmt.Printf("apply server_url: write SERVER_URL_FALLBACK failed: %v\n", err)
		} else {
			_ = os.Setenv("SERVER_URL_FALLBACK", remote[1])
		}
	} else {
		_ = envfile.Unset(r.cfg.Paths.EnvFile, "SERVER_URL_FALLBACK")
		_ = os.Unsetenv("SERVER_URL_FALLBACK")
	}
	fmt.Printf("control-plane URLs updated from platform: %v\n", remote)
}

func (r *Runner) syncReverseSSH(cmd *reversessh.Command) (bool, string, bool) {
	ok, msg := r.revSSH.SyncCommand(cmd)
	active := r.revSSH.Status()["active"] == "active"
	return ok, msg, active
}

// applyPlatformDeviceName syncs admin-authored device name from config bundle.
func (r *Runner) applyPlatformDeviceName(p map[string]any) {
	raw, _ := p["deviceName"].(string)
	name := strings.TrimSpace(raw)
	if name == "" || name == r.cfg.DeviceName {
		return
	}
	r.cfg.DeviceName = name
	_ = envfile.Set(r.cfg.Paths.EnvFile, "DEVICE_NAME", name)
	_ = os.Setenv("DEVICE_NAME", name)
	fmt.Printf("device name synced from platform: %s\n", name)
}

func (r *Runner) applyDeviceCommand(cmd *controlplane.DeviceCommand) map[string]any {
	if cmd == nil || cmd.RequestID == "" {
		return nil
	}
	switch cmd.Action {
	case "factory_reset_soft":
		if err := r.activation.ClearLineCode(); err != nil {
			fmt.Printf("soft factory reset: clear line code: %v\n", err)
			return map[string]any{
				"request_id": cmd.RequestID,
				"status":     "error",
				"action":     cmd.Action,
				"message":    err.Error(),
			}
		}
		fmt.Printf("soft factory reset: line code cleared (platform custody retained)\n")
		// 解绑后必须同时清数据面：否则 awg0 与 socks 出站会继续按旧线路转发。
		r.decommissionDataplane("factory_reset_soft")
		return map[string]any{
			"request_id": cmd.RequestID,
			"status":     "ok",
			"action":     cmd.Action,
		}
	case "runtime_upgrade":
		// Parent may be restarted mid-install; if we already reached the target
		// (or a prior run left an ok marker), acknowledge without re-downloading.
		if upgrade.AlreadyAtVersion(cmd.Version) || upgrade.ResultSatisfies(cmd.Version, cmd.RequestID) {
			msg := "already at " + strings.TrimSpace(cmd.Version)
			if res := upgrade.ReadOTAResult(); res != nil && strings.TrimSpace(res.Message) != "" {
				msg = res.Message
			}
			fmt.Printf("runtime upgrade skip (already applied): %s\n", msg)
			return map[string]any{
				"request_id": cmd.RequestID,
				"status":     "ok",
				"action":     cmd.Action,
				"message":    msg,
			}
		}
		url := strings.TrimSpace(cmd.DownloadURL)
		if url == "" && cmd.DownloadPath != "" {
			base := ""
			if st, err := r.activation.LoadClientState(); err == nil && st != nil {
				_ = st
			}
			servers := r.envServers()
			if len(servers) > 0 {
				base = strings.TrimRight(servers[0], "/")
			}
			url = base + cmd.DownloadPath
		}
		token := ""
		if st, err := r.activation.LoadClientState(); err == nil && st != nil {
			token = st.ClientToken
		}
		fmt.Printf("runtime upgrade: downloading %s version=%s\n", url, cmd.Version)
		msg, err := upgrade.DownloadAndApplyOpts(url, token, cmd.SHA256, cmd.Filename, cmd.Version, cmd.RequestID)
		status := "ok"
		if err != nil {
			status = "failed"
			msg = err.Error() + " " + msg
			fmt.Printf("runtime upgrade failed: %s\n", msg)
		} else {
			fmt.Printf("runtime upgrade ok: %s\n", msg)
		}
		return map[string]any{
			"request_id": cmd.RequestID,
			"status":     status,
			"action":     cmd.Action,
			"message":    msg,
		}
	case "switch_egress":
		// ADR-0005 D2：平台下发的出口协议切换，复用 HTTP 切换同款逻辑（ADR-0002）。
		target := strings.TrimSpace(cmd.Target)
		desired, switched, err := api.SwitchEgress(r.cfg, target, "platform")
		if err != nil {
			fmt.Printf("switch_egress to %q failed: %v\n", target, err)
			return map[string]any{
				"request_id": cmd.RequestID,
				"status":     "failed",
				"action":     cmd.Action,
				"message":    err.Error(),
				"desired":    desired,
			}
		}
		fmt.Printf("switch_egress to %q ok (switched=%v, desired=%s)\n", target, switched, desired)
		return map[string]any{
			"request_id": cmd.RequestID,
			"status":     "ok",
			"action":     cmd.Action,
			"desired":    desired,
			"switched":   switched,
		}
	case "flash_line_code":
		// 平台改线后下发新线路码：写入 activation.b32（权威存储）并重置 token/state，
		// 下一轮 tick 检测到本地码与 state 不一致会自动重激活；此时平台 DB line_id 已先
		// 更新为该线路，激活不会再撞 409（Issue 1）。
		code := strings.TrimSpace(cmd.LineCodeB32)
		if code == "" {
			fmt.Printf("flash_line_code: empty line code, ignored\n")
			return map[string]any{
				"request_id": cmd.RequestID,
				"status":     "ignored",
				"action":     cmd.Action,
				"message":    "empty line code",
			}
		}
		if _, err := r.activation.Flash(code, true); err != nil {
			fmt.Printf("flash_line_code failed: %v\n", err)
			return map[string]any{
				"request_id": cmd.RequestID,
				"status":     "failed",
				"action":     cmd.Action,
				"message":    err.Error(),
			}
		}
		fmt.Printf("flash_line_code applied: line code updated, re-activating next tick\n")
		// 拆掉旧线路数据面，避免按旧线路继续转发；新线路配置待激活后下发。
		r.decommissionDataplane("flash_line_code")
		return map[string]any{
			"request_id": cmd.RequestID,
			"status":     "ok",
			"action":     cmd.Action,
		}
	default:
		fmt.Printf("unknown device command: %s\n", cmd.Action)
		return map[string]any{
			"request_id": cmd.RequestID,
			"status":     "ignored",
			"action":     cmd.Action,
		}
	}
}

func isPlaceholderDeviceName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "(none)", "none", "openwrt", "immortalwrt", "localhost", "gfc-client":
		return true
	default:
		return false
	}
}

// syncPlatformObjects 从控制平台拉取启用的对象组并合并进本地 store.
// 双节流：
//   - 每个 tick 最多每 platformMetaInterval(默认15s) 查一次订阅指纹（极轻量）；
//     指纹变化 → 立即全量拉取，平台改订阅后十几秒内盒子即可感知；
//   - 无论指纹如何，每 platformSyncInterval(默认5m) 兜底全量拉一次，
//     防止指纹接口异常时长期不同步。
//
// changed=true 时返回 err=nil，调用方可考虑 reapply 以让 dataplane 生效.
func (r *Runner) syncPlatformObjects(client *controlplane.Client) error {
	needPull := r.lastPlatformSync.IsZero() || time.Since(r.lastPlatformSync) >= r.platformSyncInterval
	metaVersion := ""
	if r.platformMetaInterval > 0 && !needPull && time.Since(r.lastPlatformMeta) >= r.platformMetaInterval {
		r.lastPlatformMeta = time.Now()
		if v, err := client.ObjectGroupsVersion(); err == nil {
			metaVersion = v
			if v != r.platformMetaVersion {
				needPull = true
			}
		}
	}
	if !needPull {
		return nil // 指纹未变且未到兜底周期，跳过
	}
	groups, err := client.PullObjectGroups()
	if err != nil {
		return fmt.Errorf("PullObjectGroups: %w", err)
	}
	// 转成 store 内部的 PlatformObjectGroup
	plist := make([]objects.PlatformObjectGroup, 0, len(groups))
	for _, g := range groups {
		plist = append(plist, objects.PlatformObjectGroup{
			ID:        g.ID,
			Name:      g.Name,
			GroupType: g.GroupType,
			Items:     g.Items,
			Version:   g.Version,
		})
	}
	changed, err := r.objectsStore.SyncPlatformGroups(plist)
	if err != nil {
		return fmt.Errorf("SyncPlatformGroups: %w", err)
	}
	r.lastPlatformSync = time.Now()
	if metaVersion != "" {
		r.platformMetaVersion = metaVersion
	} else {
		// 兜底拉取时没有指纹，用全量结果本地计算指纹（算法与平台一致）。
		r.platformMetaVersion = objectGroupsFingerprint(groups)
	}
	if changed {
		fmt.Printf("platform objects synced: %d groups → local store changed\n", len(groups))
	} else {
		fmt.Printf("platform objects synced: %d groups (no change)\n", len(groups))
	}

	// Mirror platform objects into the policyrouting store (Source=platform).
	// Cheap (two small JSON reads); run every sync window so the policyrouting
	// copy stays in sync even when the unified store didn't change this round.
	prStore := policyrouting.NewStore(r.cfg)
	prChanged, err := policyrouting.SyncPlatformObjects(prStore, r.objectsStore)
	if err != nil {
		fmt.Printf("sync platform objects to policyrouting: %v\n", err)
	} else if prChanged {
		fmt.Printf("platform objects mirrored to policyrouting store\n")
	}
	if changed || prChanged {
		r.platformApplyPending = true
	}
	return nil
}

// tryApplyPlatformDataplane applies the policyrouting store (which now
// contains Source=platform entries) to the nft dataplane. Called every tick
// while platformApplyPending; clears the flag on success so a startup race
// (gfc-routing table not ready yet) self-heals within a few seconds.
func (r *Runner) tryApplyPlatformDataplane() {
	r.lastPlatformApplyAttempt = time.Now()
	svc := policyrouting.NewService(r.cfg, r.policyRoutingEnv)
	// 必须注入隧道解析器，否则 action=tunnel 的策略会在 resolveTunnel 处
	// 报"隧道解析器未配置"而永久失败（与 api/Server.policyRouting 保持一致）。
	if r.tunnels != nil {
		svc.SetTunnelResolver(r.tunnels.Resolve)
	}
	res, err := svc.Apply(policyrouting.ApplyInput{})
	// Apply 把数据面失败放在 res.DataplaneNote 里并返回 nil error，
	// 所以必须同时检查 err 和 DataplaneApplied；未生效则保持 pending 重试.
	if err != nil || !res.DataplaneApplied {
		fmt.Printf("apply platform objects to nft not applied (retry in 10s): %s err=%v\n", res.DataplaneNote, err)
		return
	}
	r.platformApplyPending = false
	fmt.Printf("platform objects applied to nft: %s\n", res.DataplaneNote)
}

// policyroutingHasPlatformEntries reports whether the policyrouting store
// already contains Source=platform entries (mirrored on a previous run).
func (r *Runner) policyroutingHasPlatformEntries() bool {
	prStore := policyrouting.NewStore(r.cfg)
	if objs, err := prStore.LoadObjects(); err == nil {
		for _, o := range objs {
			if o.Source == policyrouting.SourcePlatform {
				return true
			}
		}
	}
	if apps, err := prStore.LoadApps(); err == nil {
		for _, a := range apps {
			if a.Source == policyrouting.SourcePlatform {
				return true
			}
		}
	}
	return false
}

func (r *Runner) policyRoutingEnv() policyrouting.Env {
	env := policyrouting.DefaultEnv()
	env.ProxyMode = proxymode.LiveMode(r.cfg)
	return env
}

// heartbeatEgresses converts the last reconcile snapshot for the heartbeat.
func (r *Runner) heartbeatEgresses() []controlplane.EgressStatus {
	if len(r.egressStates) == 0 {
		return nil
	}
	out := make([]controlplane.EgressStatus, 0, len(r.egressStates))
	for _, e := range r.egressStates {
		out = append(out, controlplane.EgressStatus{
			PlatformRef:   e.PlatformRef,
			LineID:        e.LineID,
			Iface:         e.Iface,
			Status:        e.Status,
			LastHandshake: e.LastHandshake,
			Orphan:        e.Orphan,
			Mark:          e.Mark,
			Table:         e.Table,
			Pref:          e.Pref,
			RxBytes:       e.RxBytes,
			TxBytes:       e.TxBytes,
			Message:       e.Message,
		})
	}
	return out
}

// reconcilePlatformEgresses applies payload.secondary_egresses[] to the box
// (ADR-0004 阶段 B). Throttled: runs when the desired set changes, and at most
// once a minute otherwise (to refresh link/handshake state for heartbeats).
func (r *Runner) reconcilePlatformEgresses(payload map[string]any) {
	specs := tunnels.ParsePlatformEgresses(payload)
	hash := tunnels.PlatformSpecFingerprint(specs)
	if hash == r.egressSpecHash && !r.lastEgressReconcile.IsZero() &&
		time.Since(r.lastEgressReconcile) < time.Minute {
		return
	}
	r.lastEgressReconcile = time.Now()
	refsFn := func(id string) ([]tunnels.Ref, error) {
		refs, err := policyrouting.NewService(r.cfg, r.policyRoutingEnv).TunnelRefs(id)
		if err != nil {
			return nil, err
		}
		out := make([]tunnels.Ref, 0, len(refs))
		for _, ref := range refs {
			out = append(out, tunnels.Ref{PolicyID: ref.PolicyID, PolicyName: ref.PolicyName})
		}
		return out, nil
	}
	res := r.tunnels.ReconcilePlatformEgresses(specs, refsFn)
	r.egressStates = res.States
	r.egressSpecHash = hash
	for _, msg := range res.Errors {
		fmt.Printf("platform egress: %s\n", msg)
	}
	if res.Changed {
		fmt.Printf("platform egress reconciled: %d egress(es)\n", len(res.States))
	}
}
