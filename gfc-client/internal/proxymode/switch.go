package proxymode

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
	"github.com/278946647/sip-proxy/gfc-client/internal/transparent"
)

const (
	DataplaneNoteP2     = "旁路数据面按 NFT §9.3 Option B 应用。请从管理 LAN 确认；超时将回滚 WAN、GFC_PROXY_MODE 与 nft。"
	DataplaneNoteTrans  = "透明数据面按 NFT §9.4（netdev gfc_trans）。请从管理 LAN 确认；超时将回滚口角色、GFC_PROXY_MODE 与 nft。已学到客户后盒子不答 CE ARP。"
	DataplaneNoteGW     = "网关模式：客户从管理/业务 LAN 入向。WAN 默认 DHCP；从旁路/透明切回时会清掉旁路手填的静态地址。DNS 劫持开关与旁路/透明共用。"
)

type WANApplyFunc func(body map[string]any) (map[string]any, error)

// ModeApplyFunc persists GFC_PROXY_MODE and reloads nft/policy routing.
type ModeApplyFunc func(mode string) error

type Controller struct {
	cfg      *config.Config
	lanCIDR  func() string
	applyWAN WANApplyFunc
	applyMode ModeApplyFunc
	uciWANMode func() string

	mu    sync.Mutex
	timer *time.Timer
	now   func() time.Time
	after func(d time.Duration, f func()) *time.Timer
}

func NewController(cfg *config.Config, applyWAN WANApplyFunc, lanCIDR func() string) *Controller {
	c := &Controller{
		cfg:      cfg,
		applyWAN: applyWAN,
		lanCIDR:  lanCIDR,
		now:      func() time.Time { return time.Now().UTC() },
		after:    time.AfterFunc,
	}
	if c.lanCIDR == nil {
		c.lanCIDR = func() string { return cfg.LanCIDR }
	}
	return c
}

func (c *Controller) SetDataplaneApply(fn ModeApplyFunc) {
	c.applyMode = fn
}

func (c *Controller) SetUCIWANMode(fn func() string) {
	c.uciWANMode = fn
}

type Status struct {
	Mode            string                 `json:"proxy_mode"`
	DataplaneMode   string                 `json:"dataplane_proxy_mode"`
	CustomerHosts   []string               `json:"customer_hosts"`
	LANCIDR         string                 `json:"lan_cidr"`
	Pending         *PendingView           `json:"pending,omitempty"`
	DataplaneNote   string                 `json:"dataplane_note,omitempty"`
	OperateFromLAN  string                 `json:"operate_from_lan"`
	IspPort         string                 `json:"isp_port,omitempty"`
	CpePort         string                 `json:"cpe_port,omitempty"`
	DNSHijack       bool                   `json:"dns_hijack"`
	DNSHijackExclude []string              `json:"dns_hijack_exclude,omitempty"`
	DNSVIP          string                 `json:"dns_vip,omitempty"`
	TransparentState string                `json:"transparent_state,omitempty"`
	LearnedCE       string                 `json:"learned_ce,omitempty"`
	LearnedGW       string                 `json:"learned_gw,omitempty"`
	LearnedCPEMAC   string                 `json:"learned_cpe_mac,omitempty"`
	LearnedPEMAC    string                 `json:"learned_pe_mac,omitempty"`
	HitchMode       string                 `json:"hitch_mode,omitempty"`
	HitchIP         string                 `json:"hitch_ip,omitempty"`
	SpareIP         string                 `json:"spare_ip,omitempty"`
	SparePrefix     int                    `json:"spare_prefix,omitempty"`
	SpareGateway    string                 `json:"spare_gateway,omitempty"`
	IngressEligibleHint string             `json:"ingress_eligible_hint,omitempty"`
}

type PendingView struct {
	Token       string `json:"token"`
	FromMode    string `json:"from_mode"`
	ToMode      string `json:"to_mode"`
	ExpiresAt   string `json:"expires_at"`
	SecondsLeft int    `json:"seconds_left"`
}

func (c *Controller) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	pending, _ := LoadPending(c.cfg)
	if pending != nil && PendingExpired(pending, now) {
		_ = c.rollbackLocked("timeout")
		pending = nil
	}
	return c.statusLocked()
}

func (c *Controller) Apply(req SwitchRequest) (Status, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if req.LANCIDR == "" {
		req.LANCIDR = firstNonEmpty(c.lanCIDR(), c.cfg.LanCIDR)
	}
	if req.LANIface == "" {
		req.LANIface = strings.TrimSpace(c.cfg.LanIface)
		if req.LANIface == "" {
			req.LANIface = "br-lan"
		}
	}
	req.Mode = NormalizeMode(req.Mode)
	req.ConfirmTimeoutSec = ClampConfirmTimeout(req.ConfirmTimeoutSec)
	if err := ValidateSwitch(req); err != nil {
		return Status{}, err
	}
	expired, _ := LoadPending(c.cfg)
	if expired != nil && PendingExpired(expired, c.now()) {
		if err := c.rollbackLocked("timeout"); err != nil {
			return Status{}, err
		}
	}
	fromMode := CommittedMode(c.cfg)
	wanCurrent := c.loadWANFile()
	if req.Mode == ModeGateway && fromMode == ModeGateway && req.DNSHijack == nil {
		pending, _ := LoadPending(c.cfg)
		if pending == nil && !c.shouldRestoreGatewayWAN(fromMode, wanCurrent) {
			return c.statusLocked(), nil
		}
	}

	existing, _ := LoadPending(c.cfg)
	if existing != nil && !PendingExpired(existing, c.now()) {
		return Status{}, fmt.Errorf("已有未确认的模式切换（剩余 %d 秒），请先确认或等待回滚", SecondsLeft(existing, c.now()))
	}

	hosts := []string{}
	if req.Mode == ModeBypass {
		var err error
		hosts, err = NormalizeHosts(req.CustomerHosts)
		if err != nil {
			return Status{}, err
		}
	} else {
		hosts = LoadHosts(c.cfg)
	}

	dnsBefore := transparent.LoadDNS(c.cfg)
	dnsAfter := dnsBefore
	if req.DNSHijack != nil {
		dnsAfter.Enabled = *req.DNSHijack
	}
	if req.DNSHijackExclude != nil {
		dnsAfter.Exclude = req.DNSHijackExclude
	}
	if strings.TrimSpace(req.DNSVIP) != "" {
		dnsAfter.VIP = strings.TrimSpace(req.DNSVIP)
	}
	if req.Mode == ModeTransparent {
		learned := transparent.LoadLearned(c.cfg)
		vip, err := transparent.ResolveVIP(dnsAfter.VIP, req.LANCIDR, learned, nil, LoadHosts(c.cfg))
		if err != nil {
			return Status{}, err
		}
		dnsAfter.VIP = vip
	}

	portsBefore := transparent.LoadPorts(c.cfg)
	portsAfter := portsBefore
	if req.Mode == ModeTransparent {
		portsAfter = transparent.Ports{ISP: req.IspPort, CPE: req.CpePort}.Normalized()
	}

	spareBefore := transparent.LoadSpare(c.cfg)
	spareAfter := spareBefore
	if req.Mode == ModeTransparent && req.SpareSpecified {
		spareAfter = transparent.SpareConfig{IP: req.SpareIP, Prefix: req.SparePrefix, Gateway: req.SpareGateway}.Normalized()
	}

	wanAfter := cloneMap(wanCurrent)
	applyWANNow := false
	if req.Mode == ModeBypass {
		wanAfter["enabled"] = true
		wanAfter["mode"] = "static"
		wanAfter["address"] = strings.TrimSpace(req.WAN.Address)
		wanAfter["netmask"] = strings.TrimSpace(req.WAN.Netmask)
		wanAfter["gateway"] = strings.TrimSpace(req.WAN.Gateway)
		if iface := strings.TrimSpace(req.WAN.Interface); iface != "" {
			wanAfter["interface"] = iface
		}
		applyWANNow = true
	} else if req.Mode == ModeGateway && c.shouldRestoreGatewayWAN(fromMode, wanCurrent) {
		// Gateway default WAN is DHCP. Bypass writes static into network-wan.json + UCI;
		// leaving that mode (or leftover static while already in gateway) must clear it.
		wanAfter = gatewayWANConfig(wanAfter)
		applyWANNow = true
	}

	pending := &PendingSwitch{
		Token:         newToken(),
		FromMode:      CommittedMode(c.cfg),
		ToMode:        req.Mode,
		ExpiresAt:     c.now().Add(time.Duration(req.ConfirmTimeoutSec) * time.Second).Format(time.RFC3339),
		WANBefore:     cloneMap(c.loadWANFile()),
		WANAfter:      wanAfter,
		HostsBefore:   LoadHosts(c.cfg),
		HostsAfter:    hosts,
		PortsBefore:   portsBefore,
		PortsAfter:    portsAfter,
		DNSBefore:     dnsBefore,
		DNSAfter:      dnsAfter,
		SpareBefore:   spareBefore,
		SpareAfter:    spareAfter,
		DataplaneNote: noteForMode(req.Mode),
	}
	if err := SavePending(c.cfg, pending); err != nil {
		return Status{}, err
	}
	if err := SaveHosts(c.cfg, hosts); err != nil {
		_ = c.restoreFiles(pending)
		_ = ClearPending(c.cfg)
		return Status{}, err
	}
	if err := transparent.SaveDNS(c.cfg, dnsAfter); err != nil {
		_ = c.restoreFiles(pending)
		_ = ClearPending(c.cfg)
		return Status{}, err
	}
	if req.Mode == ModeTransparent {
		if err := transparent.SavePorts(c.cfg, portsAfter); err != nil {
			_ = c.restoreFiles(pending)
			_ = ClearPending(c.cfg)
			return Status{}, err
		}
		if err := transparent.SaveSpare(c.cfg, spareAfter); err != nil {
			_ = c.restoreFiles(pending)
			_ = ClearPending(c.cfg)
			return Status{}, err
		}
	}
	if applyWANNow {
		if err := writeJSON(wanPath(c.cfg), wanAfter); err != nil {
			_ = c.restoreFiles(pending)
			_ = ClearPending(c.cfg)
			return Status{}, err
		}
		// Do not apply UCI in this request. ApplyWANInterface restarts nothing, but
		// ifup/ubus still takes seconds; LuCI wget/XHR would abort (exit 8) and hide
		// the error. finishProxyModeDataplane applies WAN after the HTTP response.
	}

	applyFn := c.applyMode
	toMode := req.Mode
	fromMode = pending.FromMode
	c.armTimerLocked(pending)
	c.mu.Unlock()
	var applyErr error
	if applyFn != nil {
		applyErr = applyFn(toMode)
	}
	c.mu.Lock()
	if applyErr != nil {
		_ = c.restoreFiles(pending)
		if pending.WANBefore != nil && c.applyWAN != nil {
			_, _ = c.applyWAN(pending.WANBefore)
		}
		if applyFn != nil {
			_ = applyFn(fromMode)
		}
		_ = ClearPending(c.cfg)
		c.stopTimerLocked()
		return Status{}, fmt.Errorf("数据面应用失败，已回滚: %w", applyErr)
	}

	return c.statusLocked(), nil
}

// ApplyDNS 仅更新设备级 DNS 劫持配置（写 dns-hijack.json），不进入模式切换的
// pending/确认/回滚流程。用于仅切换劫持开关 / 排除列表 / VIP 而 proxy_mode 不变的场景，
// 三种模式共用；返回是否发生变更，调用方应在变更后重载数据面（ReloadRoutingPolicy）
// 使 nft gfc_dns_hijack 表生效（关后 unbound 不停）。
func (c *Controller) ApplyDNS(req SwitchRequest) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	dns := transparent.LoadDNS(c.cfg)
	changed := false
	if req.DNSHijack != nil && dns.Enabled != *req.DNSHijack {
		dns.Enabled = *req.DNSHijack
		changed = true
	}
	if req.DNSHijackExclude != nil {
		dns.Exclude = req.DNSHijackExclude
		changed = true
	}
	if v := strings.TrimSpace(req.DNSVIP); v != "" && dns.VIP != v {
		dns.VIP = v
		changed = true
	}
	if !changed {
		return false, nil
	}
	if err := transparent.SaveDNS(c.cfg, dns); err != nil {
		return false, err
	}
	return true, nil
}

func (c *Controller) Confirm(token string) (Status, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	pending, err := LoadPending(c.cfg)
	if err != nil {
		return Status{}, err
	}
	if pending == nil {
		return Status{}, fmt.Errorf("没有待确认的模式切换")
	}
	if PendingExpired(pending, c.now()) {
		_ = c.rollbackLocked("timeout")
		return Status{}, fmt.Errorf("确认已超时，WAN 与模式已回滚")
	}
	if token != "" && token != pending.Token {
		return Status{}, fmt.Errorf("确认令牌不匹配")
	}
	if err := SaveCommitted(c.cfg, pending.ToMode); err != nil {
		return Status{}, err
	}
	toMode := NormalizeMode(pending.ToMode)
	c.stopTimerLocked()
	_ = ClearPending(c.cfg)
	applyFn := c.applyMode
	c.mu.Unlock()
	var applyErr error
	if applyFn != nil {
		applyErr = applyFn(toMode)
	}
	c.mu.Lock()
	if applyErr != nil {
		return c.statusLocked(), fmt.Errorf("已确认模式，但数据面刷新失败: %w", applyErr)
	}
	return c.statusLocked(), nil
}

func (c *Controller) Rollback() (Status, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.rollbackLocked("manual"); err != nil {
		return Status{}, err
	}
	return c.statusLocked(), nil
}

func (c *Controller) Resume() {
	c.mu.Lock()
	defer c.mu.Unlock()
	pending, _ := LoadPending(c.cfg)
	if pending == nil {
		return
	}
	if PendingExpired(pending, c.now()) {
		_ = c.rollbackLocked("timeout")
		return
	}
	_ = c.applyModeLocked(pending.ToMode)
	c.armTimerLocked(pending)
}

func (c *Controller) rollbackLocked(reason string) error {
	pending, err := LoadPending(c.cfg)
	if err != nil {
		return err
	}
	if pending == nil {
		return nil
	}
	c.stopTimerLocked()
	var problems []string
	if err := c.restoreFiles(pending); err != nil {
		problems = append(problems, fmt.Sprintf("恢复配置文件: %v", err))
	}
	if pending.WANBefore != nil && c.applyWAN != nil {
		if _, err := c.applyWAN(pending.WANBefore); err != nil {
			problems = append(problems, fmt.Sprintf("恢复 WAN: %v", err))
		}
	}
	if err := c.applyModeLocked(pending.FromMode); err != nil {
		problems = append(problems, fmt.Sprintf("恢复数据面: %v", err))
	}
	if len(problems) > 0 {
		// Keep pending for a later retry, but never let one failed rollback
		// step prevent the mode from being restored.
		return fmt.Errorf("回滚未完整 (%s): %s", reason, strings.Join(problems, "; "))
	}
	return ClearPending(c.cfg)
}

func (c *Controller) restoreFiles(pending *PendingSwitch) error {
	if pending == nil {
		return nil
	}
	if pending.HostsBefore != nil {
		if err := SaveHosts(c.cfg, pending.HostsBefore); err != nil {
			return err
		}
	}
	if pending.WANBefore != nil {
		if err := writeJSON(wanPath(c.cfg), pending.WANBefore); err != nil {
			return err
		}
	}
	_ = transparent.SavePorts(c.cfg, pending.PortsBefore)
	_ = transparent.SaveDNS(c.cfg, pending.DNSBefore)
	_ = transparent.SaveSpare(c.cfg, pending.SpareBefore)
	return nil
}

func (c *Controller) armTimerLocked(pending *PendingSwitch) {
	c.stopTimerLocked()
	if pending == nil {
		return
	}
	exp, err := time.Parse(time.RFC3339, pending.ExpiresAt)
	if err != nil {
		return
	}
	d := exp.Sub(c.now())
	if d < 0 {
		d = 0
	}
	c.timer = c.after(d, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		_ = c.rollbackLocked("timeout")
	})
}

func (c *Controller) stopTimerLocked() {
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
}

func (c *Controller) statusLocked() Status {
	pending, _ := LoadPending(c.cfg)
	mode := CommittedMode(c.cfg)
	if pending != nil {
		mode = NormalizeMode(pending.ToMode)
	}
	dns := transparent.LoadDNS(c.cfg)
	ports := transparent.LoadPorts(c.cfg)
	learned := transparent.LoadLearned(c.cfg)
	spare := transparent.LoadSpare(c.cfg)
	hitch := transparent.LoadHitch(c.cfg)
	st := Status{
		Mode:              mode,
		DataplaneMode:     NormalizeMode(c.cfg.ProxyMode),
		CustomerHosts:     LoadHosts(c.cfg),
		LANCIDR:           firstNonEmpty(c.lanCIDR(), c.cfg.LanCIDR),
		DataplaneNote:     noteForMode(mode),
		OperateFromLAN:    operateHint(mode),
		IspPort:           ports.ISP,
		CpePort:           ports.CPE,
		DNSHijack:         dns.Enabled,
		DNSHijackExclude:  dns.Exclude,
		DNSVIP:            dns.Normalized().VIP,
		TransparentState:  learned.State,
		LearnedCE:         learned.CEIP,
		LearnedGW:         learned.GWIP,
		LearnedCPEMAC:     learned.CPEMAC,
		LearnedPEMAC:      learned.PEMAC,
		HitchMode:         hitch.Mode,
		HitchIP:           hitch.IP,
		SpareIP:           spare.IP,
		SparePrefix:       spare.Prefix,
		SpareGateway:      spare.Gateway,
	}
	if mode == ModeTransparent {
		if learned.Dual() {
			st.IngressEligibleHint = "dual：已 punt 的国际 TCP 可入向分类"
		} else {
			st.IngressEligibleHint = "尚未 dual，电缆 L2 直通，策略入向不可用"
		}
	}
	if pending != nil {
		st.Pending = &PendingView{
			Token:       pending.Token,
			FromMode:    pending.FromMode,
			ToMode:      pending.ToMode,
			ExpiresAt:   pending.ExpiresAt,
			SecondsLeft: SecondsLeft(pending, c.now()),
		}
	}
	return st
}

func noteForMode(mode string) string {
	switch NormalizeMode(mode) {
	case ModeBypass:
		return DataplaneNoteP2
	case ModeTransparent:
		return DataplaneNoteTrans
	default:
		return DataplaneNoteGW
	}
}

func operateHint(mode string) string {
	switch NormalizeMode(mode) {
	case ModeBypass:
		return "请从管理 LAN 口操作本页。旁路切换会改 WAN 静态地址；超时未确认将自动回滚 WAN 与模式。"
	case ModeTransparent:
		return "请从管理 LAN 口操作本页。透明切换会把 isp/cpe 编入 br-trans（无互联 IP）；超时未确认将自动回滚口角色与模式。管理 LAN 永不进透明桥。"
	default:
		return "请从管理 LAN 口操作本页。切回网关会把 WAN 恢复为 DHCP（旁路手填的静态地址不会保留）；超时未确认将自动回滚。"
	}
}

func gatewayWANConfig(existing map[string]any) map[string]any {
	out := cloneMap(existing)
	out["enabled"] = true
	out["mode"] = "dhcp"
	for _, k := range []string{
		"address", "netmask", "gateway", "dns1", "dns2",
		"username", "password", "pppoeUsername", "pppoe_username", "pppoePassword", "pppoe_password",
	} {
		out[k] = ""
	}
	return out
}

func (c *Controller) shouldRestoreGatewayWAN(fromMode string, current map[string]any) bool {
	if NormalizeMode(fromMode) != ModeGateway {
		return true
	}
	if wanModeOf(current) == "static" {
		return true
	}
	if c.uciWANMode != nil && c.uciWANMode() == "static" {
		return true
	}
	return false
}

func wanModeOf(cfg map[string]any) string {
	mode := strings.ToLower(strings.TrimSpace(mapText(cfg, "mode")))
	if mode == "" {
		return "dhcp"
	}
	return mode
}

func mapText(cfg map[string]any, key string) string {
	if cfg == nil {
		return ""
	}
	v, ok := cfg[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func (c *Controller) loadWANFile() map[string]any {
	data, err := os.ReadFile(wanPath(c.cfg))
	if err != nil {
		return map[string]any{"enabled": true, "mode": "dhcp"}
	}
	var cfg map[string]any
	if json.Unmarshal(data, &cfg) != nil || cfg == nil {
		return map[string]any{"enabled": true, "mode": "dhcp"}
	}
	return cfg
}

func newToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

func cloneMap(in map[string]any) map[string]any {
	if in == nil {
		return map[string]any{}
	}
	raw, err := json.Marshal(in)
	if err != nil {
		out := make(map[string]any, len(in))
		for k, v := range in {
			out[k] = v
		}
		return out
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		return map[string]any{}
	}
	return out
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return strings.TrimSpace(a)
	}
	return strings.TrimSpace(b)
}

func (c *Controller) applyModeLocked(mode string) error {
	if c.applyMode == nil {
		return nil
	}
	return c.applyMode(NormalizeMode(mode))
}
