package network

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
	"github.com/278946647/sip-proxy/gfc-client/internal/platform"
)

// ifaceGuard 串行化 Apply/Confirm/Rollback 与轮询回滚，避免 pending 文件竞争。
var ifaceGuardMu sync.Mutex

// pendingIface 是待确认配置变更的落盘标记。进程重启后 StartIfaceGuard 仍能据此回滚。
type pendingIface struct {
	Token      string `json:"token"`
	SnapshotID string `json:"snapshot_id"`
	Kind       string `json:"kind,omitempty"`   // iface（默认）/ device
	Target     string `json:"target,omitempty"` // device 段的 UCI 标识，如 @device[0]
	Name       string `json:"name"`
	Summary    string `json:"summary"`
	ExpiresAt  string `json:"expires_at"` // RFC3339 UTC
}

func (m *Manager) ifacePendingPath() string {
	return filepath.Join(m.cfg.Paths.Etc, "network-iface-pending.json")
}

func loadIfacePending(cfg *config.Config) (*pendingIface, error) {
	path := filepath.Join(cfg.Paths.Etc, "network-iface-pending.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var p pendingIface
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, err
	}
	if p.Token == "" {
		return nil, nil
	}
	return &p, nil
}

func saveIfacePending(cfg *config.Config, p *pendingIface) error {
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(cfg.Paths.Etc, "network-iface-pending.json"), raw, 0o600)
}

func clearIfacePending(cfg *config.Config) error {
	path := filepath.Join(cfg.Paths.Etc, "network-iface-pending.json")
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func pendingExpired(p *pendingIface, now time.Time) bool {
	exp, err := time.Parse(time.RFC3339, p.ExpiresAt)
	if err != nil {
		return true
	}
	return now.After(exp)
}

func (m *Manager) pendingView(p *pendingIface) map[string]any {
	exp, _ := time.Parse(time.RFC3339, p.ExpiresAt)
	left := int(time.Until(exp).Seconds())
	if left < 0 {
		left = 0
	}
	return map[string]any{
		"token":       p.Token,
		"name":        p.Name,
		"summary":     p.Summary,
		"snapshot_id": p.SnapshotID,
		"expires_at":  p.ExpiresAt,
		"seconds_left": left,
	}
}

// IfacePendingView 返回当前待确认变更（供 /network/uci 合并展示）；无则返回 false。
func (m *Manager) IfacePendingView() (map[string]any, bool) {
	ifaceGuardMu.Lock()
	defer ifaceGuardMu.Unlock()
	p, _ := loadIfacePending(m.cfg)
	if p == nil {
		return nil, false
	}
	return m.pendingView(p), true
}

// ApplyIface 在防回滚守护下修改一个 UCI 逻辑接口：
// 快照 → 写 UCI → commit → 落盘 pending → 延后 ifup 重载。
// 超时未确认会由 StartIfaceGuard 自动回滚到快照。
func (m *Manager) ApplyIface(body map[string]any) (map[string]any, error) {
	ifaceGuardMu.Lock()
	defer ifaceGuardMu.Unlock()

	if !platform.IsOpenWrt() {
		return nil, fmt.Errorf("interface apply is only supported on ImmortalWrt/OpenWrt")
	}
	name := strings.TrimSpace(text(body["name"]))
	if name == "" {
		return nil, fmt.Errorf("缺少接口名 name")
	}
	if name == "loopback" {
		return nil, fmt.Errorf("不允许编辑 loopback 接口")
	}
	create := boolValue(body["create"], false)
	// 默认只允许编辑已存在的逻辑接口段，防止误造新段破坏网络；
	// 显式 create=true 时走新建流程（段名需合法且未被占用）。
	cur := ListNetworkUCI()
	found := false
	for _, it := range objectList(cur["interfaces"]) {
		if text(it["name"]) == name {
			found = true
			break
		}
	}
	if create {
		if found {
			return nil, fmt.Errorf("接口 %s 已存在", name)
		}
		if !validUciIdent(name) || strings.Contains(name, "-") {
			return nil, fmt.Errorf("接口名只能包含字母、数字、下划线，长度 1-15")
		}
	} else if !found {
		return nil, fmt.Errorf("接口 %s 不存在", name)
	}

	if existing, _ := loadIfacePending(m.cfg); existing != nil {
		if pendingExpired(existing, time.Now().UTC()) {
			_, _ = m.rollbackIfaceLocked("timeout")
		} else {
			return nil, fmt.Errorf("已有未确认的接口变更（%s），请先确认或等待回滚", existing.Name)
		}
	}

	// 多 LAN：role=lan 且未指定设备时，自动规划独立网桥与网段（必须在校验 ipaddr 之前）。
	if err := m.planLanIface(body); err != nil {
		return nil, err
	}

	proto := strings.ToLower(strings.TrimSpace(text(body["proto"])))
	allowed := map[string]bool{"dhcp": true, "static": true, "pppoe": true, "dhcpv6": true, "none": true, "": true}
	if !allowed[proto] {
		return nil, fmt.Errorf("不支持的协议: %s", proto)
	}
	if create && proto == "" {
		return nil, fmt.Errorf("新建接口必须选择协议 proto")
	}
	if proto == "static" && strings.TrimSpace(text(body["ipaddr"])) == "" {
		return nil, fmt.Errorf("static 协议必须填写 ipaddr")
	}

	snapID, err := m.snapshotOpenWrtNetwork()
	if err != nil {
		return nil, fmt.Errorf("备份网络配置失败: %w", err)
	}

	// 新建/升级 LAN 的独立网桥设备（在快照之后写入，回滚可一并撤销）。
	if err := m.ensureLanBridge(body); err != nil {
		_, _ = m.restoreSnapshot(snapID)
		return nil, err
	}

	section := "network." + name
	if create {
		if _, err := uci("set", section+"=interface"); err != nil {
			_, _ = m.restoreSnapshot(snapID)
			return nil, fmt.Errorf("创建接口段失败: %w", err)
		}
	}
	set := func(k, v string) {
		if v = strings.TrimSpace(v); v == "" {
			return
		}
		_, _ = uci("set", section+"."+k+"="+v)
	}
	if proto != "" {
		set("proto", proto)
	}
	if dev := text(body["device"]); dev != "" {
		set("device", dev)
	}
	set("ipaddr", text(body["ipaddr"]))
	set("netmask", text(body["netmask"]))
	set("gateway", text(body["gateway"]))
	if v, ok := body["metric"]; ok && v != nil {
		set("metric", fmt.Sprint(v))
	}
	if v, ok := body["mtu"]; ok && v != nil {
		set("mtu", fmt.Sprint(v))
	}
	if v, ok := body["peerdns"]; ok && v != nil {
		set("peerdns", fmt.Sprint(v))
	}
	// DNS：显式传 dns 数组时整体替换（空数组=清空），避免残留旧服务器。
	if _, ok := body["dns"]; ok {
		_, _ = uci("-q", "delete", section+".dns")
		for _, d := range stringList(body["dns"]) {
			if d = strings.TrimSpace(d); d != "" {
				_, _ = uci("add_list", section+".dns="+d)
			}
		}
	}
	set("pppoe_username", text(body["pppoe_username"]))
	// 密码留空表示不修改，避免每次编辑都把已存密码覆盖成空。
	if pw := strings.TrimSpace(text(body["pppoe_password"])); pw != "" {
		_, _ = uci("set", section+".pppoe_password="+pw)
	}
	if _, err := uci("commit", "network"); err != nil {
		_, _ = m.restoreSnapshot(snapID)
		return nil, fmt.Errorf("uci commit 失败: %w", err)
	}

	timeout := clampSec(intValue(body["confirm_timeout_sec"], 90), 30, 300)
	p := &pendingIface{
		Token:      newIfaceToken(),
		SnapshotID: snapID,
		Kind:       "iface",
		Name:       name,
		Summary:    fmt.Sprintf("%s proto=%s ip=%s gw=%s", name, proto, text(body["ipaddr"]), text(body["gateway"])),
		ExpiresAt:  time.Now().UTC().Add(time.Duration(timeout) * time.Second).Format(time.RFC3339),
	}
	if err := saveIfacePending(m.cfg, p); err != nil {
		_, _ = m.restoreSnapshot(snapID)
		return nil, err
	}

	// 提交已落盘；延后重载，避免网络闪断导致 HTTP 响应发不回去。
	go m.reloadIfaceAfterCommit(name)
	return m.pendingView(p), nil
}

func (m *Manager) reloadIfaceAfterCommit(name string) {
	time.Sleep(400 * time.Millisecond)
	out, err := exec.Command("ifup", name).CombinedOutput()
	// 新网桥设备不会被 ifup 单独创建，需要整体重载 netifd。
	dev := ""
	for _, r := range objectList(ListNetworkUCI()["interfaces"]) {
		if text(r["name"]) == name {
			dev = text(r["device"])
			break
		}
	}
	devMissing := dev != "" && exec.Command("ip", "link", "show", "dev", dev).Run() != nil
	if err != nil || devMissing {
		if err != nil {
			log.Printf("iface-guard: ifup %s 失败 (%v): %s；回退到 network restart", name, err, strings.TrimSpace(string(out)))
		} else {
			log.Printf("iface-guard: 设备 %s 尚未创建，重载 network", dev)
		}
		m.reloadNetworkAndRouting()
		return
	}
	// 增量生效：只需刷新 zone env 与防火墙策略，避免整网重启。
	if e := m.writeZonesEnv(m.LoadZones().Zones); e != nil {
		log.Printf("iface-guard: 写 zones env 失败: %v", e)
	}
	if _, e := m.ApplyFirewallPolicies(); e != nil {
		log.Printf("iface-guard: 重新应用防火墙策略失败: %v", e)
	}
}

// reloadNetworkAndRouting 重启 OpenWrt 网络后，紧接着重跑 gfc-routing 重新下发数据面。
// 原因：裸 `network restart` 会清掉 gfc-routing 运行态下发的策略路由 ip rule / nft mark /
// 隧道路由（这些不在 UCI 里，network restart 后不会重建），导致透明代理断开、业务中断，
// 且不会自动恢复。因此凡是触发 network restart 的地方都必须同时重跑 gfc-routing。
func (m *Manager) reloadNetworkAndRouting() {
	// 先把 UCI 现场推导出的 zone 列表写成 env，供 gfc-routing 生成多 LAN 集合。
	if err := m.writeZonesEnv(m.LoadZones().Zones); err != nil {
		log.Printf("iface-guard: 写 zones env 失败: %v", err)
	}
	if _, err := initd("network", "restart"); err != nil {
		log.Printf("iface-guard: network restart 失败: %v", err)
	}
	if _, err := initd("gfc-routing", "restart"); err != nil {
		log.Printf("iface-guard: gfc-routing restart 失败: %v", err)
	}
	if msgs, _ := m.ApplyDeviceRoutes(); len(msgs) > 0 {
		log.Printf("iface-guard: 恢复设备路由: %v", msgs)
	}
	if _, err := m.ApplyFirewallPolicies(); err != nil {
		log.Printf("iface-guard: 重新应用防火墙策略失败: %v", err)
	}
}

// ApplyDevice 在防回滚守护下新建/修改 UCI 设备段：
// 网桥端口 ports、MTU、MAC、TX 队列长度 txqueuelen、IPv6 开关。
// 复用与 ApplyIface 相同的快照 / 待确认 / 超时回滚机制，二者互斥（同时只允许一个待确认变更）。
func (m *Manager) ApplyDevice(body map[string]any) (map[string]any, error) {
	ifaceGuardMu.Lock()
	defer ifaceGuardMu.Unlock()

	if !platform.IsOpenWrt() {
		return nil, fmt.Errorf("device apply is only supported on ImmortalWrt/OpenWrt")
	}
	name := strings.TrimSpace(text(body["name"]))
	if name == "" {
		return nil, fmt.Errorf("缺少设备名 name")
	}
	create := boolValue(body["create"], false)
	ports := stringList(body["ports"])

	// 按设备名定位 UCI 段（网桥通常是匿名段 @device[N]）。
	section := ""
	devType := ""
	for _, it := range objectList(ListNetworkUCI()["devices"]) {
		if text(it["name"]) == name {
			section = "network." + text(it["section"])
			devType = strings.ToLower(text(it["type"]))
			break
		}
	}
	if create {
		if section != "" {
			return nil, fmt.Errorf("设备 %s 已存在", name)
		}
		if !validUciIdent(name) {
			return nil, fmt.Errorf("设备名只能包含字母、数字、下划线、中划线，长度 1-15")
		}
		devType = strings.ToLower(strings.TrimSpace(text(body["device_type"])))
		if devType == "" {
			devType = "bridge"
		}
		if devType != "bridge" {
			return nil, fmt.Errorf("当前仅支持新建网桥(bridge)设备")
		}
		// UCI 段名不允许中划线，设备名(option name)可以；段名做一层替换。
		section = "network." + strings.ReplaceAll(name, "-", "_")
	} else if section == "" {
		return nil, fmt.Errorf("设备 %s 不存在", name)
	}
	isBridge := devType == "bridge"
	// 网桥端口：显式传 ports 时才校验/写入；编辑其它参数不要求带 ports。
	_, portsGiven := body["ports"]
	if isBridge && portsGiven && len(ports) == 0 {
		return nil, fmt.Errorf("网桥至少需要保留一个端口")
	}
	if create && len(ports) == 0 {
		return nil, fmt.Errorf("新建网桥至少需要一个端口")
	}
	if !isBridge && portsGiven && len(ports) > 0 {
		return nil, fmt.Errorf("%s 不是网桥设备，不支持端口编辑", name)
	}

	if existing, _ := loadIfacePending(m.cfg); existing != nil {
		if pendingExpired(existing, time.Now().UTC()) {
			_, _ = m.rollbackIfaceLocked("timeout")
		} else {
			return nil, fmt.Errorf("已有未确认的网络变更（%s），请先确认或等待回滚", existing.Name)
		}
	}

	snapID, err := m.snapshotOpenWrtNetwork()
	if err != nil {
		return nil, fmt.Errorf("备份网络配置失败: %w", err)
	}

	if create {
		if _, err := uci("set", section+"=device"); err != nil {
			_, _ = m.restoreSnapshot(snapID)
			return nil, fmt.Errorf("创建设备段失败: %w", err)
		}
		_, _ = uci("set", section+".type="+devType)
		_, _ = uci("set", section+".name="+name)
	}

	summaryParts := []string{}
	if isBridge && (portsGiven || create) {
		joined := strings.Join(ports, " ")
		if _, err := uci("set", section+".ports="+joined); err != nil {
			_, _ = m.restoreSnapshot(snapID)
			return nil, fmt.Errorf("写入网桥端口失败: %w", err)
		}
		summaryParts = append(summaryParts, "端口="+joined)
	}
	// 通用链路参数：仅在显式提供时写入，空字符串表示删除该选项（恢复默认）。
	setOpt := func(key string) {
		v, ok := body[key]
		if !ok {
			return
		}
		s := strings.TrimSpace(text(v))
		if s == "" {
			_, _ = uci("-q", "delete", section+"."+key)
			summaryParts = append(summaryParts, key+"=默认")
			return
		}
		_, _ = uci("set", section+"."+key+"="+s)
		summaryParts = append(summaryParts, key+"="+s)
	}
	setOpt("mtu")
	setOpt("macaddr")
	setOpt("txqueuelen")
	setOpt("ipv6")

	if _, err := uci("commit", "network"); err != nil {
		_, _ = m.restoreSnapshot(snapID)
		return nil, fmt.Errorf("uci commit 失败: %w", err)
	}

	timeout := clampSec(intValue(body["confirm_timeout_sec"], 90), 30, 300)
	summary := name
	if create {
		summary += "（新建 " + devType + "）"
	}
	if len(summaryParts) > 0 {
		summary += " " + strings.Join(summaryParts, " ")
	}
	p := &pendingIface{
		Token:      newIfaceToken(),
		SnapshotID: snapID,
		Kind:       "device",
		Target:     section,
		Name:       name,
		Summary:    summary,
		ExpiresAt:  time.Now().UTC().Add(time.Duration(timeout) * time.Second).Format(time.RFC3339),
	}
	if err := saveIfacePending(m.cfg, p); err != nil {
		_, _ = m.restoreSnapshot(snapID)
		return nil, err
	}

	go m.reloadDeviceAfterCommit(name)
	return m.pendingView(p), nil
}

// DeleteIface 删除一个逻辑接口段，同样纳入快照 + 待确认 + 超时回滚守护。
func (m *Manager) DeleteIface(body map[string]any) (map[string]any, error) {
	ifaceGuardMu.Lock()
	defer ifaceGuardMu.Unlock()

	if !platform.IsOpenWrt() {
		return nil, fmt.Errorf("interface delete is only supported on ImmortalWrt/OpenWrt")
	}
	name := strings.TrimSpace(text(body["name"]))
	if name == "" {
		return nil, fmt.Errorf("缺少接口名 name")
	}
	if name == "loopback" || name == "lan" {
		return nil, fmt.Errorf("不允许删除 %s 接口", name)
	}
	found := false
	for _, it := range objectList(ListNetworkUCI()["interfaces"]) {
		if text(it["name"]) == name {
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("接口 %s 不存在", name)
	}
	if existing, _ := loadIfacePending(m.cfg); existing != nil {
		if pendingExpired(existing, time.Now().UTC()) {
			_, _ = m.rollbackIfaceLocked("timeout")
		} else {
			return nil, fmt.Errorf("已有未确认的网络变更（%s），请先确认或等待回滚", existing.Name)
		}
	}

	snapID, err := m.snapshotOpenWrtNetwork()
	if err != nil {
		return nil, fmt.Errorf("备份网络配置失败: %w", err)
	}
	if _, err := uci("delete", "network."+name); err != nil {
		_, _ = m.restoreSnapshot(snapID)
		return nil, fmt.Errorf("删除接口失败: %w", err)
	}
	if _, err := uci("commit", "network"); err != nil {
		_, _ = m.restoreSnapshot(snapID)
		return nil, fmt.Errorf("uci commit 失败: %w", err)
	}

	timeout := clampSec(intValue(body["confirm_timeout_sec"], 90), 30, 300)
	p := &pendingIface{
		Token:      newIfaceToken(),
		SnapshotID: snapID,
		Kind:       "iface-delete",
		Name:       name,
		Summary:    fmt.Sprintf("删除接口 %s", name),
		ExpiresAt:  time.Now().UTC().Add(time.Duration(timeout) * time.Second).Format(time.RFC3339),
	}
	if err := saveIfacePending(m.cfg, p); err != nil {
		_, _ = m.restoreSnapshot(snapID)
		return nil, err
	}
	go func() {
		time.Sleep(400 * time.Millisecond)
		m.reloadNetworkAndRouting()
	}()
	return m.pendingView(p), nil
}

// ApplyGatewayNet 网关模式一次性写入 WAN（dhcp/static/pppoe）+ LAN（ipaddr/netmask）。
// 两者在同一个快照 / 待确认 / 超时回滚事务内提交，避免分两次写被 pending 互斥卡住。
func (m *Manager) ApplyGatewayNet(body map[string]any) (map[string]any, error) {
	ifaceGuardMu.Lock()
	defer ifaceGuardMu.Unlock()

	if !platform.IsOpenWrt() {
		return nil, fmt.Errorf("gateway apply is only supported on ImmortalWrt/OpenWrt")
	}
	wan, _ := body["wan"].(map[string]any)
	lan, _ := body["lan"].(map[string]any)
	if wan == nil && lan == nil {
		return nil, fmt.Errorf("缺少 wan 或 lan 配置")
	}

	wanMode := strings.ToLower(strings.TrimSpace(text(wan["mode"])))
	if wan != nil {
		if wanMode == "" {
			wanMode = "dhcp"
		}
		switch wanMode {
		case "dhcp", "pppoe":
		case "static":
			if strings.TrimSpace(text(wan["address"])) == "" || strings.TrimSpace(text(wan["netmask"])) == "" {
				return nil, fmt.Errorf("静态 WAN 必须填写 IP 与掩码")
			}
		default:
			return nil, fmt.Errorf("不支持的 WAN 模式: %s", wanMode)
		}
	}
	if lan != nil {
		if strings.TrimSpace(text(lan["ipaddr"])) == "" {
			return nil, fmt.Errorf("LAN 必须填写 IP 地址")
		}
	}

	if existing, _ := loadIfacePending(m.cfg); existing != nil {
		if pendingExpired(existing, time.Now().UTC()) {
			_, _ = m.rollbackIfaceLocked("timeout")
		} else {
			return nil, fmt.Errorf("已有未确认的网络变更（%s），请先确认或等待回滚", existing.Name)
		}
	}

	snapID, err := m.snapshotOpenWrtNetwork()
	if err != nil {
		return nil, fmt.Errorf("备份网络配置失败: %w", err)
	}

	summary := []string{}
	if wan != nil {
		sec := "network.wan"
		_, _ = uci("set", sec+".proto="+wanMode)
		if wanMode == "static" {
			_, _ = uci("set", sec+".ipaddr="+strings.TrimSpace(text(wan["address"])))
			_, _ = uci("set", sec+".netmask="+strings.TrimSpace(text(wan["netmask"])))
			if gw := strings.TrimSpace(text(wan["gateway"])); gw != "" {
				_, _ = uci("set", sec+".gateway="+gw)
			} else {
				_, _ = uci("-q", "delete", sec+".gateway")
			}
		} else {
			// DHCP / PPPoE 下清掉静态残留，避免旧地址继续生效。
			_, _ = uci("-q", "delete", sec+".ipaddr")
			_, _ = uci("-q", "delete", sec+".netmask")
			_, _ = uci("-q", "delete", sec+".gateway")
		}
		if wanMode == "pppoe" {
			if u := strings.TrimSpace(text(wan["pppoe_username"])); u != "" {
				_, _ = uci("set", sec+".pppoe_username="+u)
			}
			if p := strings.TrimSpace(text(wan["pppoe_password"])); p != "" {
				_, _ = uci("set", sec+".pppoe_password="+p)
			}
		}
		summary = append(summary, "WAN="+wanMode+" "+text(wan["address"]))
	}
	if lan != nil {
		sec := "network.lan"
		mask := strings.TrimSpace(text(lan["netmask"]))
		if mask == "" {
			mask = "255.255.255.0"
		}
		_, _ = uci("set", sec+".proto=static")
		_, _ = uci("set", sec+".ipaddr="+strings.TrimSpace(text(lan["ipaddr"])))
		_, _ = uci("set", sec+".netmask="+mask)
		summary = append(summary, "LAN="+text(lan["ipaddr"])+"/"+mask)
	}

	if _, err := uci("commit", "network"); err != nil {
		_, _ = m.restoreSnapshot(snapID)
		return nil, fmt.Errorf("uci commit 失败: %w", err)
	}

	timeout := clampSec(intValue(body["confirm_timeout_sec"], 120), 30, 300)
	p := &pendingIface{
		Token:      newIfaceToken(),
		SnapshotID: snapID,
		Kind:       "gateway",
		Name:       "gateway",
		Summary:    "网关模式 " + strings.Join(summary, " "),
		ExpiresAt:  time.Now().UTC().Add(time.Duration(timeout) * time.Second).Format(time.RFC3339),
	}
	if err := saveIfacePending(m.cfg, p); err != nil {
		_, _ = m.restoreSnapshot(snapID)
		return nil, err
	}

	// 延后重载，避免网络闪断导致 HTTP 响应发不回去。
	go func() {
		time.Sleep(400 * time.Millisecond)
		m.reloadNetworkAndRouting()
	}()
	return m.pendingView(p), nil
}

// validUciIdent 限制新建段/设备名，避免注入非法 UCI 标识或异常长名字。
func validUciIdent(s string) bool {
	if len(s) == 0 || len(s) > 15 {
		return false
	}
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}

// reloadDeviceAfterCommit 重新拉起持有该网桥的逻辑接口（br-lan → lan），失败则整体重启网络。
func (m *Manager) reloadDeviceAfterCommit(name string) {
	time.Sleep(400 * time.Millisecond)
	logical := ""
	out, err := uci("get", "network.lan.device")
	if err == nil && strings.TrimSpace(out) == name {
		logical = "lan"
	}
	if logical == "" {
		// 找不到对应逻辑接口时保守处理：整体重启网络并重跑数据面，避免误动无关接口。
		m.reloadNetworkAndRouting()
		return
	}
	if out, err := exec.Command("ifup", logical).CombinedOutput(); err != nil {
		log.Printf("iface-guard: ifup %s(device %s) 失败 (%v): %s；回退到 network restart", logical, name, err, strings.TrimSpace(string(out)))
		m.reloadNetworkAndRouting()
	}
}

// ConfirmIface 确认待确认变更，清除 pending。
func (m *Manager) ConfirmIface(token string) (map[string]any, error) {
	ifaceGuardMu.Lock()
	defer ifaceGuardMu.Unlock()
	p, err := loadIfacePending(m.cfg)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, fmt.Errorf("没有待确认的接口变更")
	}
	if pendingExpired(p, time.Now().UTC()) {
		_, _ = m.rollbackIfaceLocked("timeout")
		return nil, fmt.Errorf("确认已超时，接口配置已回滚")
	}
	if token != "" && token != p.Token {
		return nil, fmt.Errorf("确认令牌不匹配")
	}
	if err := clearIfacePending(m.cfg); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "message": "接口变更已确认"}, nil
}

// RollbackIface 手动回滚到快照。
func (m *Manager) RollbackIface() (map[string]any, error) {
	ifaceGuardMu.Lock()
	defer ifaceGuardMu.Unlock()
	return m.rollbackIfaceLocked("manual")
}

func (m *Manager) rollbackIfaceLocked(reason string) (map[string]any, error) {
	p, err := loadIfacePending(m.cfg)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return map[string]any{"ok": true, "message": "无待回滚变更"}, nil
	}
	res, rerr := m.restoreSnapshot(p.SnapshotID)
	_ = clearIfacePending(m.cfg)
	if rerr != nil {
		return nil, fmt.Errorf("回滚失败(%s): %w", reason, rerr)
	}
	res["ok"] = true
	return res, nil
}

// restoreSnapshot 用指定备份 id 恢复 /etc/config/network 并重载。
func (m *Manager) restoreSnapshot(id string) (map[string]any, error) {
	path := filepath.Join(m.cfg.Paths.BackupsDir, "network-"+id, "network")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取备份 %s 失败: %w", id, err)
	}
	if err := os.WriteFile(openWrtNetworkConfig, data, 0o600); err != nil {
		return nil, err
	}
	if _, err := uci("commit", "network"); err != nil {
		return nil, err
	}
	out, err := initd("network", "restart")
	// network restart 会清掉 gfc-routing 下发的策略路由，必须紧接着重跑，
	// 否则回滚后透明代理仍处于断开状态。
	if err == nil {
		if r, e := initd("gfc-routing", "restart"); e != nil {
			log.Printf("iface-guard: gfc-routing restart 失败: %v", e)
			err = e
		} else {
			out += "\n" + r
		}
	}
	return map[string]any{"reload": strings.TrimSpace(out), "backup": id}, err
}

// StartIfaceGuard 启动轮询：超时未确认的接口变更自动回滚。进程重启后仍生效。
// DeleteDevice 删除未被任何接口引用的 UCI 设备段（如新建的 br-lan2）。
func (m *Manager) DeleteDevice(name string) (map[string]any, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == "lo" {
		return nil, fmt.Errorf("设备名无效")
	}
	cur := ListNetworkUCI()
	for _, it := range objectList(cur["interfaces"]) {
		dev := text(it["device"])
		if dev == "" {
			dev = text(it["ifname"])
		}
		if dev == name {
			return nil, fmt.Errorf("设备 %s 仍被接口 %s 使用，请先删除或改绑该接口", name, text(it["name"]))
		}
	}
	sec := ""
	for _, d := range objectList(cur["devices"]) {
		if text(d["name"]) == name {
			sec = text(d["section"])
			break
		}
	}
	if sec == "" {
		return nil, fmt.Errorf("未找到设备配置 %s", name)
	}
	if _, err := uci("delete", "network."+sec); err != nil {
		return nil, fmt.Errorf("删除设备段失败: %v", err)
	}
	if _, err := uci("commit", "network"); err != nil {
		return nil, fmt.Errorf("提交失败: %v", err)
	}
	// 设备未被接口引用，可安全移除内核网桥/虚拟设备。
	_ = exec.Command("ip", "link", "del", name).Run()
	m.reloadNetworkAndRouting()
	return map[string]any{"deleted": name, "reload": []string{"network: restarted", "gfc-routing: restarted"}}, nil
}

func (m *Manager) StartIfaceGuard() {
	go func() {
		// 开机后 nft 表不持久，重建一次统一防火墙策略（失败仅记录，不影响主流程）。
		if err := m.writeZonesEnv(m.LoadZones().Zones); err != nil {
			log.Printf("zones: 启动写 env 失败: %v", err)
		}
		if _, err := m.ApplyFirewallPolicies(); err != nil {
			log.Printf("firewall: 启动应用策略失败: %v", err)
		}
		if msgs, _ := m.ApplyDeviceRoutes(); len(msgs) > 0 {
			log.Printf("routes: 启动恢复设备路由: %v", msgs)
		}
		// 启动时先处理一次（覆盖进程重启期间到期的 pending）。
		ifaceGuardMu.Lock()
		if p, _ := loadIfacePending(m.cfg); p != nil && pendingExpired(p, time.Now().UTC()) {
			log.Printf("iface-guard: 启动时发现 %s 变更已过期，自动回滚", p.Name)
			_, _ = m.rollbackIfaceLocked("timeout")
		}
		ifaceGuardMu.Unlock()

		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		tick := 0
		for range t.C {
			tick++
			// 隧道接口被 gfc-routing 重建后，内核会丢掉挂在设备上的静态路由；
			// 每 30s 检查一次并自动恢复。
			if tick%6 == 0 {
				if msgs := m.EnsureDeviceRoutes(); len(msgs) > 0 {
					log.Printf("routes: 检测到设备路由缺失，已恢复: %v", msgs)
				}
			}
			ifaceGuardMu.Lock()
			if p, _ := loadIfacePending(m.cfg); p != nil && pendingExpired(p, time.Now().UTC()) {
				log.Printf("iface-guard: %s 变更超时未确认，自动回滚", p.Name)
				_, _ = m.rollbackIfaceLocked("timeout")
			}
			ifaceGuardMu.Unlock()
		}
	}()
}

func clampSec(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func newIfaceToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}
