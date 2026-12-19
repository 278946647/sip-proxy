package orchestrator

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
	"github.com/278946647/sip-proxy/gfc-client/internal/dnslists"
	"github.com/278946647/sip-proxy/gfc-client/internal/objects"
	"github.com/278946647/sip-proxy/gfc-client/internal/payload"
	"github.com/278946647/sip-proxy/gfc-client/internal/platform"
	"github.com/278946647/sip-proxy/gfc-client/internal/policyrouting"
	"github.com/278946647/sip-proxy/gfc-client/internal/proxymode"
	"github.com/278946647/sip-proxy/gfc-client/internal/render/unbound"
	"github.com/278946647/sip-proxy/gfc-client/internal/render/singbox"
	"github.com/278946647/sip-proxy/gfc-client/internal/rules"
	"github.com/278946647/sip-proxy/gfc-client/internal/stats"
	"github.com/278946647/sip-proxy/gfc-client/internal/traffic"
)

const BackupGenerations = config.BackupGenerations

type Orchestrator struct {
	cfg      *config.Config
	singbox  *singbox.Renderer
	unbound  *unbound.Renderer
	rules    *rules.Manager
	dnsLists *dnslists.Manager
	// Phase 2 — local user objects (optional, nil until injected by main).
	objs *objects.Manager
}

func New(cfg *config.Config) *Orchestrator {
	return &Orchestrator{
		cfg:      cfg,
		singbox:  singbox.NewRenderer(cfg),
		unbound:  unbound.NewRenderer(cfg),
		rules:    rules.New(cfg),
		dnsLists: dnslists.New(cfg),
	}
}

// SetObjects injects the local object manager. Safe to call before New()
// or after; RenderActive calls guard against nil.
func (o *Orchestrator) SetObjects(m *objects.Manager) {
	o.objs = m
}

func (o *Orchestrator) trackedFiles() map[string]string {
	return map[string]string{
		"sing-box.json":  o.cfg.Paths.SingboxConfig,
		"unbound.conf":  o.cfg.Paths.UnboundConfig,
		"config_bundle":  o.cfg.Paths.ConfigBundle,
	}
}

func (o *Orchestrator) snapshotBefore(version string) error {
	id := version
	if id == "" {
		id = "pre-" + time.Now().UTC().Format("20060102-150405")
	}
	return Save(o.cfg.Paths.BackupsDir, id, o.trackedFiles())
}

func (o *Orchestrator) BootstrapIdle() (bool, string) {
	var msgs []string
	if line := traffic.RemoveShaping(o.cfg.Paths.Root); line != "" {
		msgs = append(msgs, line)
	}
	_ = o.dnsLists.EnsureDefaults()
	ok, rmsgs := o.rules.EnsureLocal(false)
	msgs = append(msgs, rmsgs...)
	if !ok {
		msgs = append(msgs, "rules incomplete (using bundled if present)")
	}
	if err := o.unbound.Render(nil); err != nil {
		return false, "unbound: " + err.Error()
	}
	if err := unbound.CheckConfig(o.cfg.Paths.UnboundConfig); err != nil {
		return false, "unbound check: " + err.Error()
	}
	if !unbound.BinaryInstalled() {
		msgs = append(msgs, "unbound ok (config rendered; install unbound package to start DNS)")
	} else {
		msgs = append(msgs, "unbound ok")
	}

	idle := o.singbox.IdleConfig()
	if err := singbox.WriteConfig(o.cfg.Paths.SingboxConfig, idle); err != nil {
		return false, err.Error()
	}
	if err := singbox.CheckConfig(o.cfg.Paths.SingboxConfig); err != nil {
		return false, "sing-box idle: " + err.Error()
	}
	msgs = append(msgs, "sing-box idle ok")
	o.writeMode("idle", false)
	return true, joinMsgs(msgs)
}

func (o *Orchestrator) ApplyDirect(directPayload map[string]any, version string, restart bool) (bool, string) {
	var msgs []string
	if line := traffic.RemoveShaping(o.cfg.Paths.Root); line != "" {
		msgs = append(msgs, line)
	}
	_ = o.dnsLists.EnsureDefaults()

	if err := o.unbound.Render(nil); err != nil {
		return false, "unbound: " + err.Error()
	}
	if err := unbound.CheckConfig(o.cfg.Paths.UnboundConfig); err != nil {
		return false, "unbound check: " + err.Error()
	}
	msgs = append(msgs, "unbound direct ok")

	idle := o.singbox.IdleConfig()
	if err := singbox.WriteConfig(o.cfg.Paths.SingboxConfig, idle); err != nil {
		return false, err.Error()
	}
	if err := singbox.CheckConfig(o.cfg.Paths.SingboxConfig); err != nil {
		return false, "sing-box idle: " + err.Error()
	}
	msgs = append(msgs, "sing-box idle ok")

	if err := o.saveBundle(directPayload); err != nil {
		return false, err.Error()
	}
	if err := o.applyRoutingModeFromPayload(directPayload); err != nil {
		return false, "routing mode: " + err.Error()
	}
	o.writeMode("direct", false)
	msgs = append(msgs, o.postDirectRepair()...)
	if restart {
		o.purgeStaleTun()
		msgs = append(msgs, o.restartDirectServices()...)
	}
	return true, joinMsgs(msgs)
}

func (o *Orchestrator) IsDirectMode() bool {
	data, err := os.ReadFile(o.cfg.Paths.DataplaneMode)
	if err != nil {
		return false
	}
	var m map[string]any
	if json.Unmarshal(data, &m) != nil {
		return false
	}
	mode, _ := m["mode"].(string)
	return strings.EqualFold(strings.TrimSpace(mode), "direct")
}

func (o *Orchestrator) ApplyPayload(p map[string]any, version string, restart bool) (bool, string) {
	if payload.IsDirect(p) {
		return o.ApplyDirect(p, version, restart)
	}
	return o.applyPayload(p, version, restart, true)
}

func (o *Orchestrator) applyPayload(p map[string]any, version string, restart, snapshot bool) (bool, string) {
	node, _ := p["node"].(map[string]any)
	addr, _ := node["address"].(string)
	if strings.TrimSpace(addr) == "" {
		return o.ApplyDirect(p, version, restart)
	}

	wasDirect := o.IsDirectMode()

	if snapshot {
		if err := o.snapshotBefore(version); err != nil {
			return false, "snapshot: " + err.Error()
		}
	}

	var msgs []string
	_ = o.dnsLists.EnsureDefaults()
	o.rules.EnsureLocal(true)
	mode := proxymode.LiveMode(o.cfg)
	o.cfg.ProxyMode = mode
	_ = os.Setenv("GFC_PROXY_MODE", mode)
	if p != nil {
		p["proxyMode"] = mode
	}

	if err := o.unbound.Render(p); err != nil {
		o.rollbackQuiet()
		return false, "unbound: " + err.Error()
	}
	if err := unbound.CheckConfig(o.cfg.Paths.UnboundConfig); err != nil {
		o.rollbackQuiet()
		return false, "unbound check: " + err.Error()
	}
	msgs = append(msgs, "unbound ok")

	ruleSets := o.rules.Entries()
	cfg, err := o.singbox.RenderActive(p, ruleSets, o.objs)
	if err != nil {
		o.rollbackQuiet()
		return false, err.Error()
	}
	if err := singbox.WriteConfig(o.cfg.Paths.SingboxConfig, cfg); err != nil {
		o.rollbackQuiet()
		return false, err.Error()
	}
	if err := singbox.CheckConfig(o.cfg.Paths.SingboxConfig); err != nil {
		o.rollbackQuiet()
		return false, "sing-box: " + err.Error()
	}
	if _, err := singbox.AlignBindWithProxyMode(o.cfg.Paths.SingboxConfig, o.cfg); err != nil {
		o.rollbackQuiet()
		return false, "sing-box bind align: " + err.Error()
	}
	msgs = append(msgs, "sing-box active ok")

	if err := o.saveBundle(p); err != nil {
		o.rollbackQuiet()
		return false, err.Error()
	}
	if err := o.applyRoutingModeFromPayload(p); err != nil {
		o.rollbackQuiet()
		return false, "routing mode: " + err.Error()
	}
	o.writeMode("active", true)
	msgs = append(msgs, o.postDataplaneRepair()...)
	if restart {
		msgs = append(msgs, o.restartDataplaneServices()...)
	}
	msgs = append(msgs, o.applyTrafficShaping()...)
	if wasDirect {
		if line := unbound.FlushCache(o.cfg.Paths.UnboundConfig); line != "" {
			msgs = append(msgs, line)
		}
	}
	// ADR-0005 D9：apply 成功后把本次 applied transport 持久化到 egress.json
	// desired，使 desired 与 applied config 一致。收口 Risk 1：①apply 期间
	// actual 瞬态为空时平台回退 desired 不再误判；②盒子重启自愈不回退旧协议。
	// 写失败不阻塞 apply（降级到 msgs 日志）。
	if t := stats.NormalizeEgressTarget(fmt.Sprint(p["transport"])); t != "" {
		if err := stats.WriteEgressDesired(o.cfg, t, "bundle-apply"); err != nil {
			msgs = append(msgs, "egress desired persist: "+err.Error())
		}
	}
	return true, joinMsgs(msgs)
}

func (o *Orchestrator) Rollback() (bool, string) {
	mapping := map[string]string{
		"sing-box.json": o.cfg.Paths.SingboxConfig,
		"unbound.conf": o.cfg.Paths.UnboundConfig,
		"config_bundle": o.cfg.Paths.ConfigBundle,
	}
	id, err := Restore(o.cfg.Paths.BackupsDir, mapping)
	if err != nil {
		return false, err.Error()
	}
	msgs := []string{"restored snapshot " + id}

	// Re-render from restored bundle (current templates + WAN patch), not raw JSON only.
	payload := o.LoadBundle()
	if payload != nil {
		if node, _ := payload["node"].(map[string]any); node != nil {
			if addr, _ := node["address"].(string); strings.TrimSpace(addr) != "" {
				ok, sub := o.applyPayload(payload, "rollback", true, false)
				if !ok {
					return false, joinMsgs(append(msgs, sub))
				}
				return true, joinMsgs(append(msgs, sub))
			}
		}
	}
	msgs = append(msgs, o.postDataplaneRepair()...)
	msgs = append(msgs, o.restartDataplaneServices()...)
	msgs = append(msgs, o.applyTrafficShaping()...)
	return true, joinMsgs(msgs)
}

func (o *Orchestrator) rollbackQuiet() {
	_, _ = o.Rollback()
}

func (o *Orchestrator) LoadBundle() map[string]any {
	data, err := os.ReadFile(o.cfg.Paths.ConfigBundle)
	if err != nil {
		return nil
	}
	var payload map[string]any
	if json.Unmarshal(data, &payload) != nil {
		return nil
	}
	return payload
}

func (o *Orchestrator) dataplaneMode() string {
	data, err := os.ReadFile(o.cfg.Paths.DataplaneMode)
	if err != nil {
		return ""
	}
	var doc map[string]any
	if json.Unmarshal(data, &doc) != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(fmt.Sprint(doc["mode"])))
}

func (o *Orchestrator) singboxHasTunInbound() bool {
	data, err := os.ReadFile(o.cfg.Paths.SingboxConfig)
	if err != nil {
		return false
	}
	var cfg map[string]any
	if json.Unmarshal(data, &cfg) != nil {
		return false
	}
	inbounds, ok := cfg["inbounds"].([]any)
	if !ok {
		return false
	}
	for _, item := range inbounds {
		m, _ := item.(map[string]any)
		if fmt.Sprint(m["type"]) == "tun" {
			return true
		}
	}
	return false
}

// hasLastGoodActiveTun is the reboot fuse: missing bundle must not overwrite a
// working TUN config with IdleConfig (empty inbounds → no gfctun).
func (o *Orchestrator) hasLastGoodActiveTun() bool {
	if o.dataplaneMode() != "active" {
		return false
	}
	return o.singboxHasTunInbound()
}

func (o *Orchestrator) keepLastGoodTun(restart bool) (bool, string) {
	msgs := []string{"bundle missing; kept last-good tun"}
	if !restart {
		return true, joinMsgs(msgs)
	}
	msgs = append(msgs, o.postDataplaneRepair()...)
	msgs = append(msgs, o.restartDataplaneServices()...)
	return true, joinMsgs(msgs)
}

func (o *Orchestrator) ReapplyLocal(restart bool) (bool, string) {
	p := o.LoadBundle()
	if p == nil {
		if o.hasLastGoodActiveTun() {
			fmt.Printf("reapply local: bundle missing; keeping last-good tun config\n")
			return o.keepLastGoodTun(restart)
		}
		return o.BootstrapIdle()
	}
	if payload.IsDirect(p) {
		return o.ApplyDirect(p, "local", restart)
	}
	node, _ := p["node"].(map[string]any)
	addr, _ := node["address"].(string)
	if strings.TrimSpace(addr) == "" {
		return o.ApplyDirect(p, "local", restart)
	}
	return o.applyPayload(p, "local", restart, false)
}

func (o *Orchestrator) postDirectRepair() []string {
	var msgs []string
	if strings.TrimSpace(os.Getenv("GFC_SKIP_DATAPLANE_REPAIR")) == "1" {
		return append(msgs, "direct repair skipped")
	}
	root := o.cfg.Paths.Root
	shell := "/bin/bash"
	script := filepath.Join(root, "deploy", "gfc-routing.sh")
	if platform.IsOpenWrt() {
		shell = "/bin/sh"
		script = filepath.Join(root, "deploy", "immortalwrt", "gfc-routing.sh")
	}
	if _, err := os.Stat(script); err != nil {
		return msgs
	}
	cmd := exec.Command(shell, script, "direct")
	out, err := cmd.CombinedOutput()
	line := strings.TrimSpace(string(out))
	if err != nil {
		msgs = append(msgs, fmt.Sprintf("gfc-routing-direct: %s", line))
		return msgs
	}
	if line != "" {
		msgs = append(msgs, line)
	} else {
		msgs = append(msgs, "gfc-routing-direct: ok")
	}
	return msgs
}

func (o *Orchestrator) restartDirectServices() []string {
	return []string{
		o.restartUnit(config.ServiceUnbound),
		o.restartUnit(config.ServiceSingbox),
	}
}

func (o *Orchestrator) postDataplaneRepair() []string {
	var msgs []string
	if strings.TrimSpace(os.Getenv("GFC_SKIP_DATAPLANE_REPAIR")) == "1" {
		return append(msgs, "dataplane repair skipped")
	}
	root := o.cfg.Paths.Root
	shell := "/bin/bash"
	routingScript := filepath.Join(root, "deploy", "gfc-routing.sh")
	specs := []struct {
		label string
		args  []string
	}{
		{"patch-singbox-wan", []string{filepath.Join(root, "deploy", "patch-singbox-wan.sh")}},
		{"gfc-routing", []string{routingScript, "start"}},
	}
	if platform.IsOpenWrt() {
		shell = "/bin/sh"
		routingScript = filepath.Join(root, "deploy", "immortalwrt", "gfc-routing.sh")
		// The Go renderer already writes WAN binding for active configs. Keep
		// ImmortalWrt post-apply free of bash/python helper dependencies.
		specs = []struct {
			label string
			args  []string
		}{
			{"gfc-routing", []string{routingScript, "start"}},
		}
	}
	for _, spec := range specs {
		script := spec.args[0]
		if _, err := os.Stat(script); err != nil {
			continue
		}
		cmd := exec.Command(shell, spec.args...)
		out, err := cmd.CombinedOutput()
		line := strings.TrimSpace(string(out))
		if err != nil {
			msgs = append(msgs, fmt.Sprintf("%s: %s", spec.label, line))
			continue
		}
		if line != "" {
			msgs = append(msgs, line)
		} else {
			msgs = append(msgs, spec.label+": ok")
		}
	}
	return msgs
}

func (o *Orchestrator) restartDataplaneServices() []string {
	o.purgeStaleTun()
	return o.RestartServices()
}

func (o *Orchestrator) purgeStaleTun() {
	if _, err := exec.LookPath("ip"); err != nil {
		return
	}
	_ = exec.Command("ip", "link", "delete", config.TunInterface).Run()
}

func (o *Orchestrator) applyTrafficShaping() []string {
	if strings.TrimSpace(os.Getenv("GFC_SKIP_TC_SHAPING")) == "1" {
		return []string{"tc-htb: skipped"}
	}
	if line := traffic.ApplyShaping(o.cfg.Paths.Root); line != "" {
		return []string{line}
	}
	return nil
}

var (
	dnsReloadMu      sync.Mutex
	lastDNSRestartAt time.Time
)

// minDNSRestartGap serializes unbound restarts. Two rapid restarts (e.g. the
// user clicking "save" twice in a row, or two API saves back-to-back) make
// procd's stop/start race on unbound's control socket / pidfile, which can
// crash unbound on startup with a segfault (B-2). Gapping restarts removes the
// race; a readiness probe + single retry ensures we never report success while
// unbound is still crash-looping.
const minDNSRestartGap = 1500 * time.Millisecond

func (o *Orchestrator) ReloadDNS() (bool, string) {
	dnsReloadMu.Lock()
	defer dnsReloadMu.Unlock()

	if o.LoadBundle() == nil {
		if o.hasLastGoodActiveTun() {
			return true, "bundle missing; kept last-good dns"
		}
		return o.BootstrapIdle()
	}
	if err := o.unbound.Render(o.LoadBundle()); err != nil {
		return false, err.Error()
	}
	if err := unbound.CheckConfig(o.cfg.Paths.UnboundConfig); err != nil {
		return false, err.Error()
	}
	// Throttle: ensure a minimum gap since the previous restart so rapid saves
	// cannot pile up overlapping procd stop/start cycles.
	if wait := minDNSRestartGap - time.Since(lastDNSRestartAt); wait > 0 {
		time.Sleep(wait)
	}
	msg := o.restartUnit(config.ServiceUnbound)
	lastDNSRestartAt = time.Now()
	if waitUnboundReady(10 * time.Second) {
		return true, msg
	}
	// unbound failed to come up (the race produced a crash-loop); retry once.
	retryMsg := o.restartUnit(config.ServiceUnbound)
	lastDNSRestartAt = time.Now()
	if waitUnboundReady(10 * time.Second) {
		return true, msg + "; " + retryMsg + " (recovered after retry)"
	}
	return false, msg + "; " + retryMsg + "; unbound 重启后未就绪"
}

// waitUnboundReady polls the unbound listener until it accepts a TCP connection
// or the timeout elapses. On OpenWrt/ImmortalWrt unbound is moved to :5353
// (dnsmasq owns :53); elsewhere it stays on :53.
func waitUnboundReady(timeout time.Duration) bool {
	addr := "127.0.0.1:53"
	if platform.IsOpenWrt() {
		addr = "127.0.0.1:5353"
	}
	deadline := time.Now().Add(timeout)
	for {
		conn, err := net.DialTimeout("tcp", addr, 300*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// ReloadSingbox re-renders then AlignBindWithProxyMode: transparent omits bind
// and sets default_interface=br-trans; gateway/bypass restore WAN bind + WAN
// default_interface. ImmortalWrt never runs patch-singbox-wan.sh.
func (o *Orchestrator) ReloadSingbox() (bool, string) {
	var msgs []string
	restart := false
	p := o.LoadBundle()
	if p != nil {
		p["proxyMode"] = proxymode.LiveMode(o.cfg)
		node, _ := p["node"].(map[string]any)
		addr, _ := node["address"].(string)
		if strings.TrimSpace(addr) != "" {
			ruleSets := o.rules.Entries()
			cfg, err := o.singbox.RenderActive(p, ruleSets, o.objs)
			if err != nil {
				msgs = append(msgs, "sing-box render: "+err.Error())
			} else if err := singbox.WriteConfig(o.cfg.Paths.SingboxConfig, cfg); err != nil {
				return false, err.Error()
			} else if err := singbox.CheckConfig(o.cfg.Paths.SingboxConfig); err != nil {
				return false, "sing-box: " + err.Error()
			} else {
				msgs = append(msgs, "sing-box rerendered")
				restart = true
			}
		}
	}
	changed, err := singbox.AlignBindWithProxyMode(o.cfg.Paths.SingboxConfig, o.cfg)
	if err != nil {
		msgs = append(msgs, "sing-box bind align: "+err.Error())
	} else if changed {
		msgs = append(msgs, "sing-box iface aligned")
		restart = true
	}
	if restart {
		msgs = append(msgs, o.restartUnit(config.ServiceSingbox))
	}
	if len(msgs) == 0 {
		return true, "sing-box bind already aligned"
	}
	return true, joinMsgs(msgs)
}

func (o *Orchestrator) RestartServices() []string {
	return []string{
		o.restartUnit(config.ServiceUnbound),
		o.restartUnit(config.ServiceSingbox),
		o.restartUnit(config.ServiceRouting),
	}
}

func (o *Orchestrator) RestartUnit(name string) (bool, string) {
	return platform.RestartLogical(name)
}

func (o *Orchestrator) restartUnit(unit string) string {
	ok, msg := platform.Restart(unit)
	if !ok {
		return fmt.Sprintf("%s: %s", unit, msg)
	}
	return msg
}

func (o *Orchestrator) saveBundle(payload map[string]any) error {
	path := o.cfg.Paths.ConfigBundle
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(path, raw, 0o600)
}

func (o *Orchestrator) applyRoutingModeFromPayload(p map[string]any) error {
	scheme := payload.Scheme(p)
	if err := o.writeRoutingModeFile(payload.RoutingMode(p)); err != nil {
		return err
	}
	return o.applyDefaultActionForScheme(scheme)
}

// applyDefaultActionForScheme 让平台下发的三档语义落到本地策略尾规则：
// split→system、global→proxy、direct→direct。平台是唯一事实源。
func (o *Orchestrator) applyDefaultActionForScheme(scheme string) error {
	want := payload.DefaultActionForScheme(scheme)
	store := policyrouting.NewStore(o.cfg)
	cur := store.LoadSettings()
	if policyrouting.NormalizeDefaultAction(cur.DefaultAction) == want {
		return nil
	}
	cur.DefaultAction = want
	return store.SaveSettings(cur)
}

func (o *Orchestrator) writeRoutingModeFile(mode string) error {
	mode = payload.NormalizeRoutingMode(mode)
	raw, err := json.MarshalIndent(map[string]string{"mode": mode}, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(o.cfg.Paths.RoutingModeFile, raw, 0o644)
}

// SetRoutingMode persists local proxy policy (split/global) to routing-mode.json
// and keeps config bundle routingScheme aligned so ReapplyLocal does not revert it.
func (o *Orchestrator) SetRoutingMode(mode string) error {
	mode = payload.NormalizeRoutingMode(mode)
	if p := o.LoadBundle(); p != nil {
		p["routingScheme"] = mode
		if err := o.saveBundle(p); err != nil {
			return err
		}
	}
	return o.writeRoutingModeFile(mode)
}

func (o *Orchestrator) SetRoutingModeAndApply(mode string, restart bool) (bool, string) {
	if err := o.SetRoutingMode(mode); err != nil {
		return false, err.Error()
	}
	return o.ReloadRoutingPolicy()
}

// ReloadRoutingPolicy reapplies kernel nft policy from routing-mode.json without
// rerendering sing-box/unbound. Proxy mode (split/global) is enforced in nft.
func (o *Orchestrator) ReloadRoutingPolicy() (bool, string) {
	var msgs []string
	msgs = append(msgs, o.postDataplaneRepair()...)
	if line := o.restartUnit(config.ServiceRouting); line != "" {
		msgs = append(msgs, line)
	}
	return true, joinMsgs(msgs)
}

func (o *Orchestrator) writeMode(mode string, activated bool) {
	data, _ := json.MarshalIndent(map[string]any{"mode": mode, "activated": activated}, "", "  ")
	_ = os.WriteFile(o.cfg.Paths.DataplaneMode, data, 0o644)
}

func joinMsgs(msgs []string) string {
	return strings.Join(msgs, "; ")
}

func ServiceStatus() map[string]any {
	return platform.ServiceStatus()
}
