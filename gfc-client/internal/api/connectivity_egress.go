package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// ADR-0002：国际出站主备（awg0 ↔ vless/gfctun）纯手动切换。
// 切换仅替换 table <PolicyTable> 的 default 路由设备，不触碰 ip rule / nft / main 表。

const (
	egressTargetAwg   = "awg"
	egressTargetVless = "vless"
	egressEventLimit  = 200
)

var egressMu sync.Mutex

type egressConfig struct {
	Desired   string `json:"desired"`
	UpdatedAt string `json:"updated_at"`
	UpdatedBy string `json:"updated_by"`
	// 出口标识：预留给控制平台下发“当前国际出口”（如 日本出口/美国出口）。
	// 盒子自身不生产这些字段，仅透传展示；缺省时前端回退为 AWG/VLESS 出口。
	ExitID     string `json:"exit_id,omitempty"`
	ExitName   string `json:"exit_name,omitempty"`
	ExitRegion string `json:"exit_region,omitempty"`
}

type egressEvent struct {
	At     string `json:"at"`
	From   string `json:"from"`
	To     string `json:"to"`
	OK     bool   `json:"ok"`
	Actor  string `json:"actor,omitempty"`
	Detail string `json:"detail,omitempty"`
}

type egressEventFile struct {
	Events []egressEvent `json:"events"`
}

type egressStatus struct {
	Desired          string        `json:"desired"`
	DesiredIface     string        `json:"desired_iface"`
	Actual           string        `json:"actual"`
	ActualIface      string        `json:"actual_iface"`
	Drift            bool          `json:"drift"`
	Table            int           `json:"table"`
	AwgIface         string        `json:"awg_iface"`
	TunIface         string        `json:"tun_iface"`
	AwgUp            bool          `json:"awg_up"`
	TunUp            bool          `json:"tun_up"`
	SingboxOK        bool          `json:"singbox_ok"`
	AwgHandshakeAgeS int64         `json:"awg_handshake_age_s"`
	UpdatedAt        string        `json:"updated_at"`
	ExitID           string        `json:"exit_id"`
	ExitName         string        `json:"exit_name"`
	ExitRegion       string        `json:"exit_region"`
	Events           []egressEvent `json:"events"`
}

func runOut(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (s *Server) egressTable() int {
	if s.cfg != nil && s.cfg.PolicyTable > 0 {
		return s.cfg.PolicyTable
	}
	return 2022
}

func (s *Server) awgIface() string {
	if s.cfg != nil && s.cfg.AwgIface != "" {
		return s.cfg.AwgIface
	}
	return "awg0"
}

func (s *Server) tunIface() string {
	if s.cfg != nil && s.cfg.TunIface != "" {
		return s.cfg.TunIface
	}
	return "gfctun"
}

func normalizeEgressTarget(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case egressTargetAwg, "awg0", "amneziawg", "wireguard":
		return egressTargetAwg
	case egressTargetVless, "vless+reality", "reality", "singbox", "sing-box", "tun":
		return egressTargetVless
	}
	return ""
}

func (s *Server) ifaceForTarget(target string) string {
	if target == egressTargetVless {
		return s.tunIface()
	}
	return s.awgIface()
}

func (s *Server) targetForIface(iface string) string {
	switch iface {
	case s.awgIface():
		return egressTargetAwg
	case s.tunIface():
		return egressTargetVless
	}
	return ""
}

func ifaceUp(iface string) bool {
	if iface == "" {
		return false
	}
	_, err := runOut("ip", "link", "show", iface)
	return err == nil
}

// actualEgressIface 解析 table <PolicyTable> 的 default 路由设备。
func (s *Server) actualEgressIface() (string, bool) {
	out, err := runOut("ip", "-4", "route", "show", "table", strconv.Itoa(s.egressTable()))
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) >= 3 && f[0] == "default" && f[1] == "dev" {
			return f[2], true
		}
	}
	return "", false
}

func (s *Server) readEgressConfig() egressConfig {
	cfg := egressConfig{Desired: egressTargetAwg}
	if s.cfg == nil || s.cfg.Paths.EgressFile == "" {
		return cfg
	}
	raw, err := os.ReadFile(s.cfg.Paths.EgressFile)
	if err != nil {
		return cfg
	}
	var parsed egressConfig
	if json.Unmarshal(raw, &parsed) != nil {
		return cfg
	}
	if t := normalizeEgressTarget(parsed.Desired); t != "" {
		cfg.Desired = t
	}
	cfg.UpdatedAt = parsed.UpdatedAt
	cfg.UpdatedBy = parsed.UpdatedBy
	cfg.ExitID = parsed.ExitID
	cfg.ExitName = parsed.ExitName
	cfg.ExitRegion = parsed.ExitRegion
	return cfg
}

func (s *Server) writeEgressConfig(cfg egressConfig) error {
	if s.cfg == nil || s.cfg.Paths.EgressFile == "" {
		return fmt.Errorf("egress 配置路径未初始化")
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(s.cfg.Paths.EgressFile, append(raw, '\n'))
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Server) loadEgressEvents() []egressEvent {
	events := make([]egressEvent, 0, egressEventLimit)
	if s.cfg == nil || s.cfg.Paths.EgressEventsFile == "" {
		return events
	}
	raw, err := os.ReadFile(s.cfg.Paths.EgressEventsFile)
	if err != nil {
		return events
	}
	var parsed egressEventFile
	if json.Unmarshal(raw, &parsed) != nil {
		return events
	}
	for _, e := range parsed.Events {
		events = append(events, e)
	}
	return events
}

func (s *Server) appendEgressEvent(ev egressEvent) {
	if s.cfg == nil || s.cfg.Paths.EgressEventsFile == "" {
		return
	}
	events := s.loadEgressEvents()
	events = append(events, ev)
	if len(events) > egressEventLimit {
		events = events[len(events)-egressEventLimit:]
	}
	wrapped := egressEventFile{Events: events}
	raw, err := json.MarshalIndent(wrapped, "", "  ")
	if err != nil {
		return
	}
	_ = writeFileAtomic(s.cfg.Paths.EgressEventsFile, append(raw, '\n'))
}

func (s *Server) singboxRunning() bool {
	if _, err := runOut("pgrep", "-f", "sing-box"); err == nil {
		return true
	}
	if out, err := runOut("pidof", "sing-box"); err == nil && out != "" {
		return true
	}
	return false
}

// awgHandshakeAgeS 返回 awg 隧道最近握手距今秒数；不可用时返回 -1。
func (s *Server) awgHandshakeAgeS() int64 {
	out, err := runOut("awg", "show", s.awgIface(), "latest-handshakes")
	if err != nil {
		return -1
	}
	now := time.Now().Unix()
	var newest int64
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		ts, e := strconv.ParseInt(f[len(f)-1], 10, 64)
		if e == nil && ts > newest {
			newest = ts
		}
	}
	if newest <= 0 {
		return -1
	}
	age := now - newest
	if age < 0 {
		age = 0
	}
	return age
}

func (s *Server) buildEgressStatus() egressStatus {
	cfg := s.readEgressConfig()
	actualIface, _ := s.actualEgressIface()
	actual := s.targetForIface(actualIface)
	desiredIface := s.ifaceForTarget(cfg.Desired)

	return egressStatus{
		Desired:          cfg.Desired,
		DesiredIface:     desiredIface,
		Actual:           actual,
		ActualIface:      actualIface,
		Drift:            actualIface != desiredIface,
		Table:            s.egressTable(),
		AwgIface:         s.awgIface(),
		TunIface:         s.tunIface(),
		AwgUp:            ifaceUp(s.awgIface()),
		TunUp:            ifaceUp(s.tunIface()),
		SingboxOK:        s.singboxRunning(),
		AwgHandshakeAgeS: s.awgHandshakeAgeS(),
		UpdatedAt:        cfg.UpdatedAt,
		ExitID:           firstNonEmpty(cfg.ExitID, os.Getenv("GFC_EXIT_ID")),
		ExitName:         firstNonEmpty(cfg.ExitName, os.Getenv("GFC_EXIT_NAME")),
		ExitRegion:       firstNonEmpty(cfg.ExitRegion, os.Getenv("GFC_EXIT_REGION")),
		Events:           s.loadEgressEvents(),
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// setEgressRoute 仅替换 default 路由设备，保留 table 内其余路由（端点 /32 例外）。
func (s *Server) setEgressRoute(target string) error {
	iface := s.ifaceForTarget(target)
	if !ifaceUp(iface) {
		return fmt.Errorf("目标接口 %s 未就绪", iface)
	}
	if _, err := runOut("ip", "-4", "route", "replace", "default", "dev", iface, "table", strconv.Itoa(s.egressTable())); err != nil {
		return fmt.Errorf("替换默认路由失败: %v", err)
	}
	return nil
}

func (s *Server) preflightEgress(target string) error {
	switch target {
	case egressTargetAwg:
		if !ifaceUp(s.awgIface()) {
			return fmt.Errorf("awg 隧道 %s 未启用，无法切换", s.awgIface())
		}
		if age := s.awgHandshakeAgeS(); age < 0 {
			return fmt.Errorf("无法读取 awg 握手状态，无法确认隧道健康")
		}
	case egressTargetVless:
		if !ifaceUp(s.tunIface()) {
			return fmt.Errorf("sing-box TUN %s 未就绪，无法切换", s.tunIface())
		}
		if !s.singboxRunning() {
			return fmt.Errorf("sing-box 未运行，无法切换到 vless")
		}
	default:
		return fmt.Errorf("未知出站目标: %s", target)
	}
	return nil
}

func (s *Server) verifyEgress(target string) error {
	expected := s.ifaceForTarget(target)
	actual, ok := s.actualEgressIface()
	if !ok {
		return fmt.Errorf("未能读取 table %d 的默认路由", s.egressTable())
	}
	if actual != expected {
		return fmt.Errorf("校验失败：期望默认路由 dev %s，实际 dev %s", expected, actual)
	}
	return nil
}

// switchEgressCore 执行出站切换的完整流程（ADR-0002），HTTP handler 与平台
// switch_egress 指令（ADR-0005 D2）共用同一套逻辑，保证两条入口行为一致。
// 返回：最终 desired、是否发生切换、错误、建议 HTTP 状态码（0 表示成功）。
func (s *Server) switchEgressCore(target, actor string) (desired string, switched bool, err error, status int) {
	target = normalizeEgressTarget(target)
	if target == "" {
		return "", false, fmt.Errorf("target 必须为 awg 或 vless"), http.StatusBadRequest
	}

	egressMu.Lock()
	defer egressMu.Unlock()

	cfg := s.readEgressConfig()
	prevIface, havePrev := s.actualEgressIface()
	prevTarget := s.targetForIface(prevIface)
	if !havePrev {
		prevTarget = cfg.Desired
	}

	// 幂等：期望与实际均已是目标
	if cfg.Desired == target && havePrev && s.targetForIface(prevIface) == target {
		return target, false, nil, 0
	}

	now := time.Now().UTC().Format(time.RFC3339)
	if e := s.preflightEgress(target); e != nil {
		// ADR-0005 D11：本地（local-ui）切 reality→awg 时，reality 模式会拆除
		// awg0，preflight 必败。仅当本 Server 持有 engine（本地 UI 入口）才退化为
		// 本地拉起：用当前 bundle 强制 transport=awg 触发一次 apply，由数据面拉起
		// awg0 + 切路由，F1 同时持久化 desired=awg。平台 switch_egress 指令走的
		// 是无 engine 的轻量 Server（server.SwitchEgress），由版本 bump 的 bundle
		// apply 负责拉起 awg0，不在此重复 apply。apply 成功后重新 preflight，通过
		// 则继续走原 setEgressRoute/verify 路径；失败则退化为明确提示。
		broughtUp := false
		if target == egressTargetAwg && s.engine != nil && strings.Contains(e.Error(), "未启用") {
			if ok, aMsg := s.bringUpAwgLocal(); ok {
				if e2 := s.preflightEgress(target); e2 == nil {
					broughtUp = true
				} else {
					s.appendEgressEvent(egressEvent{
						At: now, From: prevTarget, To: target, OK: false, Actor: actor,
						Detail: "awg0 本地拉起后仍不可用: " + e2.Error(),
					})
					return cfg.Desired, false, fmt.Errorf("%s；本地拉起未生效，请从平台切换或确认出口配置", e2.Error()), http.StatusBadGateway
				}
			} else {
				s.appendEgressEvent(egressEvent{
					At: now, From: prevTarget, To: target, OK: false, Actor: actor,
					Detail: "preflight: " + e.Error() + "；本地拉起失败: " + aMsg,
				})
				return cfg.Desired, false, fmt.Errorf("%s；本地拉起失败: %s，请从平台切换", e.Error(), aMsg), http.StatusBadGateway
			}
		}
		if !broughtUp {
			s.appendEgressEvent(egressEvent{
				At: now, From: prevTarget, To: target, OK: false, Actor: actor,
				Detail: "preflight: " + e.Error(),
			})
			return cfg.Desired, false, e, http.StatusBadRequest
		}
	}

	if e := s.setEgressRoute(target); e != nil {
		s.appendEgressEvent(egressEvent{
			At: now, From: prevTarget, To: target, OK: false, Actor: actor, Detail: e.Error(),
		})
		return cfg.Desired, false, e, http.StatusInternalServerError
	}

	// 10s 内校验；失败则在本次请求内一次性回滚（ADR-0002 Q1）
	if e := s.verifyEgress(target); e != nil {
		rbDetail := ""
		if havePrev {
			if rbErr := s.setEgressRoute(prevTarget); rbErr != nil {
				rbDetail = "；回滚失败: " + rbErr.Error()
			} else {
				rbDetail = "；已回滚到 " + prevTarget
			}
		}
		s.appendEgressEvent(egressEvent{
			At: now, From: prevTarget, To: target, OK: false, Actor: actor,
			Detail: e.Error() + rbDetail,
		})
		return cfg.Desired, false, fmt.Errorf("%s%s", e.Error(), rbDetail), http.StatusBadGateway
	}

	cfg.Desired = target
	cfg.UpdatedAt = now
	cfg.UpdatedBy = actor
	if e := s.writeEgressConfig(cfg); e != nil {
		s.appendEgressEvent(egressEvent{
			At: now, From: prevTarget, To: target, OK: true, Actor: actor,
			Detail: "路由已切换，但持久化失败: " + e.Error(),
		})
		return target, true, e, http.StatusInternalServerError
	}

	detail := fmt.Sprintf("table %d default dev %s", s.egressTable(), s.ifaceForTarget(target))
	s.appendEgressEvent(egressEvent{
		At: now, From: prevTarget, To: target, OK: true, Actor: actor, Detail: detail,
	})
	return target, true, nil, 0
}

// bringUpAwgLocal 用当前 bundle 强制 transport=awg 触发一次本地 apply，由数据面
// 拉起 awg0 并切换 table 默认路由到 awg0；orchestrator.applyPayload 内的 F1
// 会同时持久化 desired=awg（ADR-0005 D11）。仅在本地 UI 入口（engine 非空）调用。
func (s *Server) bringUpAwgLocal() (bool, string) {
	p := s.engine.LoadBundle()
	if p == nil {
		return false, "无可用配置 bundle"
	}
	// 浅拷贝：仅覆盖 transport，避免改动原 bundle 其余字段（下个 tick 仍以平台为准）。
	cp := make(map[string]any, len(p))
	for k, v := range p {
		cp[k] = v
	}
	cp["transport"] = "awg"
	return s.engine.ApplyPayload(cp, "local-switch-awg", true)
}

func (s *Server) getConnectivityEgress(c *gin.Context) {
	s.ok(c, s.buildEgressStatus())
}

func (s *Server) postConnectivityEgressSwitch(c *gin.Context) {
	var req struct {
		Target string `json:"target"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		s.fail(c, http.StatusBadRequest, "请求体格式错误，需 {\"target\":\"awg\"|\"vless\"}")
		return
	}
	_, switched, err, status := s.switchEgressCore(req.Target, "local-ui")
	if err != nil {
		if status == 0 {
			status = http.StatusInternalServerError
		}
		s.fail(c, status, err.Error())
		return
	}
	s.ok(c, gin.H{"status": s.buildEgressStatus(), "switched": switched})
}
