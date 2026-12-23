package network

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
	"github.com/278946647/sip-proxy/gfc-client/internal/platform"
	"github.com/278946647/sip-proxy/gfc-client/internal/reversessh"
)

type Manager struct {
	cfg         *config.Config
	objResolver func(ids []string) (map[string][]string, []string)
}

func New(cfg *config.Config) *Manager {
	return &Manager{cfg: cfg}
}

// SetObjectResolver injects a function that expands policy-routing object IDs
// into CIDRs, used to inline referenced objects into firewall rules (B-3).
// nil means object references are ignored (firewall falls back to raw CIDRs).
func (m *Manager) SetObjectResolver(fn func(ids []string) (map[string][]string, []string)) {
	m.objResolver = fn
}

func (m *Manager) Status() map[string]any {
	wan := m.cfg.WanIface
	lan := m.cfg.LanIface
	lanAddress := m.cfg.LanAddress
	lanNetwork := m.cfg.LanCIDR
	if roles := m.loadRoles(); roles != nil {
		if v, ok := roles["wan"].(string); ok && v != "" {
			wan = v
		}
		if v, ok := roles["lan"].(string); ok && v != "" {
			lan = v
		}
	}
	if platform.IsOpenWrt() {
		info := openWrtLANInfo(m.cfg)
		lanAddress = info.address
		lanNetwork = info.cidr
		if lan == "" {
			lan = info.device
		}
	}
	return map[string]any{
		"wan":        wan,
		"lan":        lan,
		"interfaces": ListInterfaceDetails(),
		"lanAddress": lanAddress,
		"lanNetwork": lanNetwork,
		"gateway":    lanAddress,
		"dhcp":       map[string]any{"enabled": lan != "", "interface": lan},
		"bridge":     m.loadBridge(),
		"wanConfig":  m.LoadWAN(),
		"dhcpConfig": m.LoadDHCP(),
		"routes":     m.LoadRoutes(),
		"vlan":       m.LoadVLAN(),
		"zones":      m.LoadZones().Zones,
	}
}

func (m *Manager) loadRoles() map[string]any {
	path := filepath.Join(m.cfg.Paths.Etc, "network-roles.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var roles map[string]any
	if json.Unmarshal(data, &roles) != nil {
		return nil
	}
	return roles
}

func (m *Manager) LoadBridge() map[string]any {
	return m.loadBridge()
}

func (m *Manager) LoadWAN() map[string]any {
	return m.loadConfig("network-wan.json", defaultWAN(m.cfg))
}

func (m *Manager) LoadDHCP() map[string]any {
	return m.loadConfig("network-dhcp.json", defaultDHCP(m.cfg))
}

func (m *Manager) LoadRoutes() map[string]any {
	cfg := m.loadConfig("network-routes.json", map[string]any{"routes": []any{}})
	defaultRouteSources(cfg) // 读取时为缺失 source 的旧数据回填 manual（不写盘）
	defaultRouteEnabled(cfg) // 缺失 enabled 的旧数据回填 true（不写盘）
	return cfg
}

func (m *Manager) LoadVLAN() map[string]any {
	return m.loadConfig("network-vlan.json", map[string]any{"vlans": []any{}})
}

func (m *Manager) loadBridge() map[string]any {
	path := filepath.Join(m.cfg.Paths.Etc, "network-bridge.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return defaultBridge(m.cfg, m.WANDevice())
	}
	var cfg map[string]any
	if json.Unmarshal(data, &cfg) != nil {
		return defaultBridge(m.cfg, m.WANDevice())
	}
	return cfg
}

func defaultBridge(cfg *config.Config, wanHint string) map[string]any {
	wan := pickDefaultWAN(cfg, wanHint)
	bridgeName := "bridge_lan"
	lanAddress := cfg.LanAddress
	dhcpStart := "192.168.68.100"
	dhcpEnd := "192.168.68.250"
	if platform.IsOpenWrt() {
		info := openWrtLANInfo(cfg)
		bridgeName = info.device
		lanAddress = info.address
		dhcpStart = info.dhcpStart
		dhcpEnd = info.dhcpEnd
	}
	return map[string]any{
		"mode": "bridge", "bridgeName": bridgeName, "wan": wan,
		"lanAddress": lanAddress, "dhcpStart": dhcpStart, "dhcpEnd": dhcpEnd,
	}
}

// pickDefaultWAN 选默认 WAN 网卡：优先角色表/配置里的 WAN，其次第一块真实物理网卡。
// net.Interfaces() 是按下标排序的，dummy0/ifb/gfctun 等虚拟设备可能排在最前，
// 直接取第一个会把 bridge.wan 记成虚拟设备。
func pickDefaultWAN(cfg *config.Config, wanHint string) string {
	ifaces := ListInterfaces()
	exists := func(n string) bool {
		for _, x := range ifaces {
			if x == n {
				return true
			}
		}
		return false
	}
	for _, wan := range []string{strings.TrimSpace(wanHint), strings.TrimSpace(cfg.WanIface)} {
		if wan != "" && exists(wan) {
			return wan
		}
	}
	for _, n := range ifaces {
		switch {
		case strings.HasPrefix(n, "dummy"), strings.HasPrefix(n, "ifb"),
			strings.HasPrefix(n, "gfctun"), strings.HasPrefix(n, "tun"),
			strings.HasPrefix(n, "veth"), strings.HasPrefix(n, "br-"),
			strings.HasPrefix(n, "awg"), strings.HasPrefix(n, "wg"):
			continue
		}
		return n
	}
	if len(ifaces) > 0 {
		return ifaces[0]
	}
	return ""
}

func defaultWAN(cfg *config.Config) map[string]any {
	wan := cfg.WanIface
	if wan == "" {
		ifaces := ListInterfaces()
		if len(ifaces) > 0 {
			wan = ifaces[0]
		}
	}
	return map[string]any{
		"enabled": true, "interface": wan, "mode": "dhcp", "mtu": 1500,
		"address": "", "netmask": "", "gateway": "", "dns1": "", "dns2": "",
	}
}

func defaultDHCP(cfg *config.Config) map[string]any {
	lanAddress := cfg.LanAddress
	start := "192.168.68.100"
	end := "192.168.68.199"
	if platform.IsOpenWrt() {
		info := openWrtLANInfo(cfg)
		lanAddress = info.address
		start = info.dhcpStart
		end = info.dhcpEnd
	}
	return map[string]any{
		"enabled": true, "gateway": lanAddress, "start": start,
		"end": end, "dns": lanAddress, "leaseTime": "12h", "domain": "lan",
	}
}

func (m *Manager) loadConfig(name string, defaults map[string]any) map[string]any {
	path := filepath.Join(m.cfg.Paths.Etc, name)
	data, err := os.ReadFile(path)
	if err != nil {
		return defaults
	}
	var cfg map[string]any
	if json.Unmarshal(data, &cfg) != nil {
		return defaults
	}
	for k, v := range defaults {
		if _, ok := cfg[k]; !ok {
			cfg[k] = v
		}
	}
	return cfg
}

func ListInterfaces() []string {
	return listInterfaces(false)
}

// ListInterfaceDetails 返回接口的完整信息（名称/MAC/状态/MTU/地址/类型），
// 供设备状态页与网络接口页展示。与 ListInterfaces（仅名称）分开，不影响默认网卡选取逻辑。
func ListInterfaceDetails() []map[string]any {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []map[string]any
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		n := iface.Name
		if strings.HasPrefix(n, "docker") || strings.HasPrefix(n, "veth") {
			continue
		}
		up := iface.Flags&net.FlagUp != 0
		state := "DOWN"
		if up {
			state = "UP"
		}
		// 物理以太网口用载波/operstate 判定：net.FlagUp 只反映管理态（IFF_UP），
		// 物理断开（NO-CARRIER）时仍为 UP，会导致拔线后 UI 仍显示绿色 UP。
		if isPhysicalEthernet(n) {
			up = physicalLinkUp(n)
			state = "DOWN"
			if up {
				state = "UP"
			}
		}
		mac := iface.HardwareAddr.String()
		if mac == "" {
			mac = "-"
		}
		var addrs []string
		if as, err := iface.Addrs(); err == nil {
			for _, a := range as {
				addrs = append(addrs, a.String())
			}
		}
		out = append(out, map[string]any{
			"name":          n,
			"ifname":        n,
			"interface":     n,
			"state":         state,
			"operstate":     strings.ToLower(state),
			"status":        strings.ToLower(state),
			"up":            up,
			"mtu":           iface.MTU,
			"mac":           mac,
			"hwaddr":        mac,
			"hardware_addr": mac,
			"type":          ifaceType(n),
			"addresses":     addrs,
			"addrs":         addrs,
		})
	}
	return out
}

// ifaceType 按接口名前缀推断类型，用于前端分类展示。
func ifaceType(n string) string {
	switch {
	case strings.HasPrefix(n, "br"):
		return "bridge"
	case strings.HasPrefix(n, "awg"):
		return "wireguard"
	case strings.HasPrefix(n, "gfctun") || strings.HasPrefix(n, "tun"):
		return "tun"
	case strings.HasPrefix(n, "eth") || strings.HasPrefix(n, "en"):
		return "ethernet"
	case strings.HasPrefix(n, "wlan") || strings.HasPrefix(n, "wl"):
		return "wireless"
	case strings.HasPrefix(n, "ifb"):
		return "ifb"
	case strings.HasPrefix(n, "dummy"):
		return "dummy"
	case strings.HasPrefix(n, "teql"):
		return "teql"
	default:
		return "other"
	}
}

// isPhysicalEthernet 判定是否为物理以太网口（eth/en 前缀）。这类接口的
// net.FlagUp 仅反映管理态，物理断开时仍为 UP，需额外读载波判定真实链路状态。
func isPhysicalEthernet(name string) bool {
	return strings.HasPrefix(name, "eth") || strings.HasPrefix(name, "en")
}

// physicalLinkUp 读取 /sys/class/net/<name>/carrier 与 operstate 判定物理链路是否 up。
// carrier==1 或 operstate ∈ {up, unknown} 视为 up；接口未启用时 carrier 读失败，回退 operstate。
func physicalLinkUp(name string) bool {
	if b, err := os.ReadFile("/sys/class/net/" + name + "/carrier"); err == nil {
		if strings.TrimSpace(string(b)) == "1" {
			return true
		}
	}
	if b, err := os.ReadFile("/sys/class/net/" + name + "/operstate"); err == nil {
		switch strings.ToLower(strings.TrimSpace(string(b))) {
		case "up", "unknown":
			return true
		}
	}
	return false
}

// ListRouteDevices returns interface names usable as static route targets (includes gfctun).
func ListRouteDevices() []string {
	return listInterfaces(true)
}

func listInterfaces(includeTun bool) []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var names []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		n := iface.Name
		if strings.HasPrefix(n, "docker") || strings.HasPrefix(n, "veth") {
			continue
		}
		if !includeTun && strings.HasPrefix(n, "gfctun") {
			continue
		}
		names = append(names, n)
	}
	return names
}

func (m *Manager) ApplyNetwork() (map[string]any, error) {
	var result map[string]any
	var err error
	if platform.IsOpenWrt() {
		result, err = m.applyOpenWrt()
	} else {
		script := filepath.Join(m.cfg.Paths.Root, "deploy", "apply-network.sh")
		if _, statErr := os.Stat(script); statErr != nil {
			return nil, statErr
		}
		cmd := exec.Command("bash", script)
		out, runErr := cmd.CombinedOutput()
		result = map[string]any{"output": string(out), "ok": runErr == nil}
		err = runErr
	}
	if err == nil {
		reversessh.RequestRestoreAfterNetwork()
		if ok, msg := reversessh.New(m.cfg).RestoreAfterNetwork(); msg != "" {
			if result == nil {
				result = map[string]any{}
			}
			result["reverse_ssh_restore"] = map[string]any{"ok": ok, "message": msg}
		}
	}
	return result, err
}

func (m *Manager) ApplyBridge(body map[string]any) (map[string]any, error) {
	cfg := m.loadBridge()
	for k, v := range body {
		cfg[k] = v
	}
	return m.saveNetworkConfig("network-bridge.json", cfg, true)
}

func (m *Manager) ApplyWAN(body map[string]any) (map[string]any, error) {
	cfg := m.LoadWAN()
	for k, v := range body {
		cfg[k] = v
	}
	stripWANRuntimeFields(cfg)
	if iface, ok := cfg["interface"].(string); ok && strings.TrimSpace(iface) != "" {
		_ = m.saveRoles(map[string]any{"wan": strings.TrimSpace(iface)})
	}
	return m.saveNetworkConfig("network-wan.json", cfg, true)
}

// stripWANRuntimeFields 在非 static 模式下丢弃运行时地址字段：
// WAN 页会把 GET 回来的地址原样 POST 回来，若落盘就会把一次 DHCP 租约
// 当成用户配置长期展示（且掩盖后续租约变化）。
func stripWANRuntimeFields(cfg map[string]any) {
	if strings.EqualFold(strings.TrimSpace(text(cfg["mode"])), "static") {
		return
	}
	for _, k := range []string{"address", "netmask", "gateway"} {
		delete(cfg, k)
	}
}

// ApplyWANInterface writes WAN JSON and reloads only the WAN interface.
// It must not restart netifd/dnsmasq: that flaps LAN and aborts LuCI XHR (wget exit 8).
func (m *Manager) ApplyWANInterface(body map[string]any) (map[string]any, error) {
	cfg := m.LoadWAN()
	for k, v := range body {
		cfg[k] = v
	}
	if iface, ok := cfg["interface"].(string); ok && strings.TrimSpace(iface) != "" {
		_ = m.saveRoles(map[string]any{"wan": strings.TrimSpace(iface)})
	}
	stripWANRuntimeFields(cfg)
	path := filepath.Join(m.cfg.Paths.Etc, "network-wan.json")
	raw, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return nil, err
	}
	if !platform.IsOpenWrt() {
		return map[string]any{"ok": true, "config": cfg, "message": "saved"}, nil
	}
	if _, err := exec.LookPath("uci"); err != nil {
		return nil, fmt.Errorf("uci not found; not an OpenWrt/ImmortalWrt runtime")
	}
	if err := m.applyOpenWrtWAN(cfg); err != nil {
		return nil, err
	}
	if out, err := uci("commit", "network"); err != nil {
		return nil, fmt.Errorf("uci commit network: %s: %w", out, err)
	}
	if err := reloadOpenWrtWAN(); err != nil {
		return map[string]any{"ok": false, "config": cfg, "message": err.Error()}, err
	}
	return map[string]any{"ok": true, "config": cfg}, nil
}

func (m *Manager) UCIWANMode() string {
	if !platform.IsOpenWrt() {
		return ""
	}
	cfg, err := m.readWANFromUCI()
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(text(cfg["mode"])))
}

func reloadOpenWrtWAN() error {
	if _, err := exec.LookPath("ubus"); err == nil {
		out, err := exec.Command("ubus", "call", "network", "reload").CombinedOutput()
		if err != nil {
			return fmt.Errorf("ubus network reload: %s: %w", strings.TrimSpace(string(out)), err)
		}
		_ = exec.Command("ifup", "wan").Run()
		return nil
	}
	out, err := exec.Command("ifup", "wan").CombinedOutput()
	if err != nil {
		return fmt.Errorf("ifup wan: %s: %w", strings.TrimSpace(string(out)), err)
	}
	return nil
}

func (m *Manager) ApplyDHCP(body map[string]any) (map[string]any, error) {
	cfg := m.LoadDHCP()
	for k, v := range body {
		cfg[k] = v
	}
	return m.saveNetworkConfig("network-dhcp.json", cfg, true)
}

// LoadIfaceDHCP 读取某接口（如 lan）的 dnsmasq DHCP 段，直接取自 UCI 的 dhcp.<name>。
func (m *Manager) LoadIfaceDHCP(name string) (map[string]any, error) {
	if !validUciIdent(name) {
		return nil, fmt.Errorf("非法接口名: %s", name)
	}
	sec := "dhcp." + name
	// 新建的 LAN（如 lan2）可能还没有 dhcp 段：返回默认值，保存时再创建。
	exists := true
	if _, err := uci("-q", "get", sec); err != nil {
		exists = false
	}
	if _, err := uci("-q", "get", "network."+name); err != nil {
		return nil, fmt.Errorf("接口 %s 不存在", name)
	}
	addr := uciGet("network."+name+".ipaddr", "")
	if addr == "" {
		return nil, fmt.Errorf("接口 %s 没有静态 IP，无法作为 DHCP 服务器", name)
	}
	start := uciGetInt(sec+".start", 100)
	limit := uciGetInt(sec+".limit", 150)
	if limit <= 0 {
		limit = 150
	}
	end := start + limit - 1
	if end > 254 {
		end = 254
	}
	dns, gw, domain := "", "", ""
	if out, err := uci("-q", "get", sec+".dhcp_option"); err == nil {
		for _, opt := range strings.Fields(out) {
			parts := strings.SplitN(opt, ",", 2)
			if len(parts) != 2 {
				continue
			}
			switch parts[0] {
			case "6":
				dns = parts[1]
			case "3":
				gw = parts[1]
			case "15":
				domain = parts[1]
			}
		}
	}
	if dns == "" {
		dns = addr
	}
	if gw == "" {
		gw = addr
	}
	return map[string]any{
		"name":      name,
		"enabled":   exists && uciGet(sec+".ignore", "0") != "1",
		"gateway":   gw,
		"start":     ipWithLastOctet(addr, start),
		"end":       ipWithLastOctet(addr, end),
		"leaseTime": uciGet(sec+".leasetime", "12h"),
		"dns":       dns,
		"domain":    domain,
		"section":   sec,
	}, nil
}

// ApplyIfaceDHCP 写入某接口的 dnsmasq DHCP 段并仅重载 dnsmasq。
// 故意不重启 network：裸 network restart 会清掉 gfc-routing 的策略路由，导致业务中断。
func (m *Manager) ApplyIfaceDHCP(body map[string]any) (map[string]any, error) {
	name := strings.TrimSpace(text(body["name"]))
	if !validUciIdent(name) {
		return nil, fmt.Errorf("非法接口名: %s", name)
	}
	if _, err := uci("-q", "get", "network."+name); err != nil {
		return nil, fmt.Errorf("接口 %s 不存在", name)
	}
	sec := "dhcp." + name
	_, _ = uci("set", sec+"=dhcp")
	_, _ = uci("set", sec+".interface="+name)
	if !boolValue(body["enabled"], true) {
		_, _ = uci("set", sec+".ignore=1")
	} else {
		_, _ = uci("-q", "delete", sec+".ignore")
		start, limit := dhcpRange(text(body["start"]), text(body["end"]))
		_, _ = uci("set", sec+".start="+strconv.Itoa(start))
		_, _ = uci("set", sec+".limit="+strconv.Itoa(limit))
		if lease := strings.TrimSpace(text(body["leaseTime"])); lease != "" {
			_, _ = uci("set", sec+".leasetime="+lease)
		}
		addr := uciGet("network."+name+".ipaddr", "")
		gw := strings.TrimSpace(text(body["gateway"]))
		if gw == "" {
			gw = addr
		}
		dns := strings.TrimSpace(text(body["dns"]))
		if dns == "" {
			dns = addr
		}
		setDHCPOptions(sec, gw, dns, strings.TrimSpace(text(body["domain"])))
	}
	if out, err := uci("commit", "dhcp"); err != nil {
		return nil, fmt.Errorf("提交 dhcp 配置失败: %s", out)
	}
	reload := []string{}
	if out, err := initd("dnsmasq", "restart"); err != nil {
		reload = append(reload, "dnsmasq: "+strings.TrimSpace(out))
	} else {
		reload = append(reload, "dnsmasq: restarted")
	}
	return map[string]any{"section": sec, "reload": reload}, nil
}

// setDHCPOptions 重写 dhcp_option，保留非 3/6/15 的自定义选项，再写入网关/DNS/域名。
func setDHCPOptions(sec, gateway, dns, domain string) {
	keep := make([]string, 0, 4)
	if out, err := uci("-q", "get", sec+".dhcp_option"); err == nil && out != "" {
		for _, opt := range strings.Fields(out) {
			if strings.HasPrefix(opt, "3,") || strings.HasPrefix(opt, "6,") || strings.HasPrefix(opt, "15,") {
				continue
			}
			keep = append(keep, opt)
		}
	}
	_, _ = uci("-q", "delete", sec+".dhcp_option")
	for _, opt := range keep {
		_, _ = uci("add_list", sec+".dhcp_option="+opt)
	}
	if gateway != "" {
		_, _ = uci("add_list", sec+".dhcp_option=3,"+gateway)
	}
	if dns != "" {
		_, _ = uci("add_list", sec+".dhcp_option=6,"+dns)
	}
	if domain != "" {
		_, _ = uci("add_list", sec+".dhcp_option=15,"+domain)
	}
}

func (m *Manager) ApplyRoutes(body map[string]any) (map[string]any, error) {
	cfg := m.LoadRoutes()
	// 保留已有路由的来源：平台下发(platform)的路由不应被本地保存覆盖为 manual。
	existing := map[string]string{}
	for _, r := range objectList(cfg["routes"]) {
		if s := text(r["source"]); validSource(s) {
			existing[routeKey(r)] = s
		}
	}
	for k, v := range body {
		cfg[k] = v
	}
	normalizeRoutes(cfg)
	for _, r := range objectList(cfg["routes"]) {
		if !validSource(text(r["source"])) {
			if s, ok := existing[routeKey(r)]; ok {
				r["source"] = s
			} else {
				r["source"] = "manual"
			}
		}
	}
	// P3: 保存前校验裸设备（kind=dev）存在，避免脏数据入库 + 前端假成功。
	if err := validateRouteDevices(cfg); err != nil {
		return nil, err
	}
	// P4: 仅写 JSON，不触发全量 applyOpenWrt（后者会 restart network/dnsmasq/
	// gfc-routing，约 7s 业务瞬断）。路由变更走增量 apply。
	res, err := m.saveNetworkConfig("network-routes.json", cfg, false)
	if err != nil {
		return res, err
	}
	var applyRes map[string]any
	if platform.IsOpenWrt() {
		applyRes, err = m.applyOpenWrtRoutesIncremental(cfg)
	} else {
		applyRes, err = m.applyNetworkScript()
	}
	if applyRes != nil {
		res = mergeResult(res, applyRes)
	}
	// dev 路由（awg0/gfctun 等裸设备）的失败必须回传给前端。历史上这里只把失败写进
	// messages，接口照样返回成功，页面提示"已保存"，而 `ip route` 里查不到任何条目。
	if res != nil {
		if failed, ok := res["deviceRouteErrors"].([]string); ok && len(failed) > 0 {
			return res, fmt.Errorf("静态路由已保存，但设备路由下发失败：%s", strings.Join(failed, "；"))
		}
	}
	return res, err
}

// validateRouteDevices 校验所有启用的 kind=dev 路由所指向的裸设备当前确实存在。
// 拿不到接口表时不拦截（交由 ApplyDeviceRoutes 运行时报错），避免误伤。
func validateRouteDevices(cfg map[string]any) error {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	exists := make(map[string]bool, len(ifaces))
	for _, iface := range ifaces {
		exists[iface.Name] = true
	}
	for _, r := range objectList(cfg["routes"]) {
		if !strings.EqualFold(strings.TrimSpace(text(r["kind"])), "dev") {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(text(r["enabled"])), "false") {
			continue
		}
		dev := strings.TrimSpace(text(r["device"]))
		if dev == "" {
			dev = strings.TrimSpace(text(r["interface"]))
		}
		if dev == "" {
			continue
		}
		if !exists[dev] {
			return fmt.Errorf("路由下发失败：设备 %q 不存在，请选择接口列表中的设备", dev)
		}
	}
	return nil
}

// applyOpenWrtRoutesIncremental 只把路由变更落到 OpenWrt：写 UCI + commit +
// ubus network reload（增量，不 down/up 接口）+ 裸设备 ip route。不会 restart
// network/dnsmasq/gfc-routing，因此不会清掉 gfc-routing 的策略路由，业务不中断。
func (m *Manager) applyOpenWrtRoutesIncremental(cfg map[string]any) (map[string]any, error) {
	if _, err := exec.LookPath("uci"); err != nil {
		return nil, fmt.Errorf("uci not found; not an OpenWrt/ImmortalWrt runtime")
	}
	var msgs []string
	if err := m.applyOpenWrtRoutes(cfg); err != nil {
		return nil, err
	}
	msgs = append(msgs, "static routes updated (uci)")
	if out, err := uci("commit", "network"); err != nil {
		return map[string]any{"messages": msgs, "output": out}, err
	}
	reload := []string{}
	// 增量重载 netifd：让 UCI 静态路由生效，不重启接口。
	if out, err := exec.Command("ubus", "call", "network", "reload").CombinedOutput(); err != nil {
		reload = append(reload, "network reload: "+strings.TrimSpace(string(out)))
	} else {
		reload = append(reload, "network: reloaded (incremental)")
	}
	// 裸设备路由直接 ip route（无需重启），失败回传给前端。
	dmsgs, dfailed := m.ApplyDeviceRoutes()
	reload = append(reload, dmsgs...)
	return map[string]any{
		"ok":                true,
		"messages":          msgs,
		"reload":            reload,
		"deviceRouteErrors": dfailed,
	}, nil
}

// applyNetworkScript 非 OpenWrt 环境下跑 deploy/apply-network.sh（保持原行为）。
func (m *Manager) applyNetworkScript() (map[string]any, error) {
	script := filepath.Join(m.cfg.Paths.Root, "deploy", "apply-network.sh")
	if _, err := os.Stat(script); err == nil {
		cmd := exec.Command("bash", script)
		out, err := cmd.CombinedOutput()
		return map[string]any{"output": string(out), "ok": err == nil}, err
	}
	return map[string]any{"message": "saved, run deploy/apply-network.sh on device"}, nil
}

// mergeResult 把 extra 的字段合并进 base（extra 覆盖同名字段），返回 base。
func mergeResult(base, extra map[string]any) map[string]any {
	if base == nil {
		return extra
	}
	for k, v := range extra {
		base[k] = v
	}
	return base
}

// validSource 判断路由来源是否合法：platform 为平台下发，manual 为本地手工添加。
func validSource(s string) bool { return s == "platform" || s == "manual" }

// ApplyDeviceRoutes 下发 kind=dev 的路由（如 awg0 / gfctun 等虚拟隧道设备）。
// UCI route 的 interface 只接受逻辑接口，无法表达裸设备，因此这类路由用 ip route 直接维护。
//
// 返回 (msgs, failed)：failed 非空表示有路由没能真正写进内核，调用方必须如实报错，
// 否则前端只会看到"已保存"，而 `ip route` 里什么都没有（历史反复出现的假成功）。
func (m *Manager) ApplyDeviceRoutes() ([]string, []string) {
	cfg := m.LoadRoutes()
	msgs := []string{}
	failed := []string{}
	statePath := filepath.Join(m.cfg.Paths.Etc, "network-device-routes.applied")
	prev := []string{}
	if raw, err := os.ReadFile(statePath); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.TrimSpace(line) != "" {
				prev = append(prev, line)
			}
		}
	}
	applied := []string{}
	inApplied := func(s string) bool {
		for _, a := range applied {
			if a == s {
				return true
			}
		}
		return false
	}
	for _, raw := range objectList(cfg["routes"]) {
		if !strings.EqualFold(strings.TrimSpace(text(raw["kind"])), "dev") {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(text(raw["enabled"])), "false") {
			continue
		}
		dev := strings.TrimSpace(text(raw["device"]))
		if dev == "" {
			dev = strings.TrimSpace(text(raw["interface"]))
		}
		dest := strings.TrimSpace(text(raw["destination"]))
		if dest == "" {
			dest = strings.TrimSpace(text(raw["target"]))
		}
		if dest == "" || dev == "" {
			continue
		}
		cidr := dest
		if !strings.Contains(cidr, "/") {
			cidr = fmt.Sprintf("%s/%d", dest, netmaskPrefix(strings.TrimSpace(text(raw["netmask"])), 32))
		}
		gw := strings.TrimSpace(text(raw["gateway"]))
		mt := strings.TrimSpace(text(raw["metric"]))
		args := []string{"route", "replace", cidr}
		if gw != "" {
			// onlink：隧道设备通常是 /32 地址（awg0=10.66.0.2/32），网关与地址
			// 不在同一 on-link 网段时内核会以 "Nexthop has invalid gateway" 拒绝，
			// 路由便静默缺失。onlink 让内核按设备直连处理该下一跳。
			args = append(args, "via", gw)
		}
		args = append(args, "dev", dev)
		if gw != "" {
			args = append(args, "onlink")
		}
		if mt != "" {
			args = append(args, "metric", mt)
		}
		record := strings.Join([]string{cidr, gw, dev, mt}, "\t")
		if out, err := exec.Command("ip", args...).CombinedOutput(); err != nil {
			msg := fmt.Sprintf("dev route %s 失败: %v (%s)", cidr, err, strings.TrimSpace(string(out)))
			msgs = append(msgs, msg)
			failed = append(failed, msg)
		} else {
			msgs = append(msgs, "dev route "+cidr+" dev "+dev)
			applied = append(applied, record)
		}
	}
	// 清理已从配置中删除的设备路由。
	for _, old := range prev {
		if inApplied(old) {
			continue
		}
		parts := strings.Split(old, "\t")
		if len(parts) < 3 || parts[0] == "" {
			continue
		}
		args := []string{"route", "del", parts[0]}
		if parts[1] != "" {
			args = append(args, "via", parts[1])
		}
		args = append(args, "dev", parts[2])
		if len(parts) > 3 && parts[3] != "" {
			args = append(args, "metric", parts[3])
		}
		_ = exec.Command("ip", args...).Run()
	}
	_ = os.MkdirAll(m.cfg.Paths.Etc, 0o755)
	_ = os.WriteFile(statePath, []byte(strings.Join(applied, "\n")), 0o644)
	return msgs, failed
}

// EnsureDeviceRoutes re-applies configured device routes that disappeared, e.g.
// after the routing script re-creates a tunnel interface (awg0/gfctun).
// Returns nil when everything is already in place.
func (m *Manager) EnsureDeviceRoutes() []string {
	cfg := m.LoadRoutes()
	out, err := exec.Command("ip", "route", "show").Output()
	if err != nil {
		return nil
	}
	lines := strings.Split(string(out), "\n")
	for _, raw := range objectList(cfg["routes"]) {
		if !strings.EqualFold(strings.TrimSpace(text(raw["kind"])), "dev") {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(text(raw["enabled"])), "false") {
			continue
		}
		dev := strings.TrimSpace(text(raw["device"]))
		if dev == "" {
			dev = strings.TrimSpace(text(raw["interface"]))
		}
		dest := strings.TrimSpace(text(raw["destination"]))
		if dest == "" {
			dest = strings.TrimSpace(text(raw["target"]))
		}
		if dest == "" || dev == "" {
			continue
		}
		cidr := dest
		if !strings.Contains(cidr, "/") {
			cidr = fmt.Sprintf("%s/%d", dest, netmaskPrefix(strings.TrimSpace(text(raw["netmask"])), 32))
		}
		needle := strings.TrimSuffix(cidr, "/32")
		found := false
		for _, line := range lines {
			f := strings.Fields(line)
			if len(f) == 0 || f[0] != needle {
				continue
			}
			for i := 1; i < len(f)-1; i++ {
				if f[i] == "dev" && f[i+1] == dev {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			msgs, _ := m.ApplyDeviceRoutes()
			return msgs
		}
	}
	return nil
}

// routeKey 用 出接口|目标 作为路由的稳定匹配键，用于在保存时继承已有来源。
func routeKey(r map[string]any) string {
	dest := strings.TrimSpace(text(r["destination"]))
	if dest == "" {
		dest = strings.TrimSpace(text(r["target"]))
	}
	return strings.TrimSpace(text(r["kind"])) + "|" + strings.TrimSpace(text(r["interface"])) + "|" + dest
}

// defaultRouteSources 为缺失/非法 source 的路由补默认值 manual。
func defaultRouteSources(cfg map[string]any) {
	for _, r := range objectList(cfg["routes"]) {
		if !validSource(text(r["source"])) {
			r["source"] = "manual"
		}
	}
}

// defaultRouteEnabled 为缺失 enabled 的路由补默认值 true（旧数据没有该字段）。
func defaultRouteEnabled(cfg map[string]any) {
	for _, r := range objectList(cfg["routes"]) {
		if _, ok := r["enabled"]; !ok {
			r["enabled"] = true
		}
	}
}

// normalizeRoutes 将前端传入的 destination（CIDR，如 10.10.0.0/16）拆成
// UCI route 段所需的 target / netmask（点分掩码），并保留 destination 供 UI 展示。
// comment 等附加字段原样透传，写入 JSON 后可在下次加载时恢复。
func normalizeRoutes(cfg map[string]any) {
	for _, r := range objectList(cfg["routes"]) {
		// P2: 携带 device（裸设备，如 awg0/gfctun）但未指定 kind 的路由，一律视为
		// kind=dev，由 ApplyDeviceRoutes 用 ip route 直下发。否则会被当成 UCI 路由写到
		// interface=wan，导致流量走错口（实测走 eth0）且非法设备被静默接受（P3）。
		if strings.TrimSpace(text(r["device"])) != "" &&
			strings.TrimSpace(text(r["kind"])) == "" {
			r["kind"] = "dev"
		}
		dest := strings.TrimSpace(text(r["destination"]))
		if dest == "" {
			continue
		}
		if i := strings.IndexByte(dest, '/'); i >= 0 {
			target := dest[:i]
			if prefix, err := strconv.Atoi(dest[i+1:]); err == nil {
				r["target"] = target
				r["netmask"] = prefixToNetmask(prefix)
			} else {
				r["target"] = target
			}
		} else {
			r["target"] = dest
		}
	}
}

func (m *Manager) ApplyVLAN(body map[string]any) (map[string]any, error) {
	cfg := m.LoadVLAN()
	for k, v := range body {
		cfg[k] = v
	}
	return m.saveNetworkConfig("network-vlan.json", cfg, true)
}

func (m *Manager) saveRoles(update map[string]any) error {
	roles := m.loadRoles()
	if roles == nil {
		roles = map[string]any{}
	}
	for k, v := range update {
		roles[k] = v
	}
	path := filepath.Join(m.cfg.Paths.Etc, "network-roles.json")
	raw, _ := json.MarshalIndent(roles, "", "  ")
	return os.WriteFile(path, raw, 0o644)
}

func (m *Manager) saveNetworkConfig(name string, cfg map[string]any, apply bool) (map[string]any, error) {
	path := filepath.Join(m.cfg.Paths.Etc, name)
	raw, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return nil, err
	}
	if !apply {
		return map[string]any{"config": cfg, "message": "saved"}, nil
	}
	if platform.IsOpenWrt() {
		result, err := m.applyOpenWrt()
		if result == nil {
			result = map[string]any{}
		}
		result["config"] = cfg
		return result, err
	}
	script := filepath.Join(m.cfg.Paths.Root, "deploy", "apply-network.sh")
	if _, err := os.Stat(script); err == nil {
		cmd := exec.Command("bash", script)
		out, err := cmd.CombinedOutput()
		return map[string]any{"config": cfg, "output": string(out), "ok": err == nil}, err
	}
	return map[string]any{"config": cfg, "message": "saved, run deploy/apply-network.sh on device"}, nil
}

func (m *Manager) applyOpenWrt() (map[string]any, error) {
	if _, err := exec.LookPath("uci"); err != nil {
		return nil, fmt.Errorf("uci not found; not an OpenWrt/ImmortalWrt runtime")
	}
	var msgs []string
	seeded, seedErr := m.ensureWANConfigFromUCI()
	if seedErr != nil {
		msgs = append(msgs, "network.wan seed warning: "+seedErr.Error())
	} else if seeded {
		msgs = append(msgs, "network.wan seeded from uci to network-wan.json")
	}

	bridge := m.loadBridge()
	wan := m.LoadWAN()
	dhcp := m.LoadDHCP()
	routes := m.LoadRoutes()
	vlan := m.LoadVLAN()

	if manageOpenWrtLAN(bridge) {
		if err := m.applyOpenWrtLAN(bridge); err != nil {
			return nil, err
		}
		msgs = append(msgs, "network.lan updated")
	} else {
		msgs = append(msgs, "network.lan skipped (GFC_MANAGE_LAN not enabled)")
	}

	if m.wanConfigFileExists() {
		backupID, err := m.snapshotOpenWrtNetwork()
		if err != nil {
			return nil, fmt.Errorf("network backup failed: %w", err)
		}
		if backupID != "" {
			msgs = append(msgs, "network backup: "+backupID)
		}
		if err := m.applyOpenWrtWAN(wan); err != nil {
			return nil, err
		}
		msgs = append(msgs, "network.wan updated")
	} else if manageOpenWrtWAN(wan) {
		return nil, fmt.Errorf("GFC_MANAGE_WAN enabled but network-wan.json missing and uci import failed")
	} else {
		msgs = append(msgs, "network.wan skipped (no network-wan.json)")
	}

	if manageOpenWrtLAN(bridge) {
		if err := m.applyOpenWrtDHCP(dhcp); err != nil {
			return nil, err
		}
		msgs = append(msgs, "dhcp.lan updated")
	} else {
		msgs = append(msgs, "dhcp.lan skipped (GFC_MANAGE_LAN not enabled)")
	}
	if err := m.applyOpenWrtRoutes(routes); err != nil {
		return nil, err
	}
	msgs = append(msgs, "static routes updated")
	if err := m.applyOpenWrtVLAN(vlan, bridge); err != nil {
		return nil, err
	}
	msgs = append(msgs, "bridge vlans updated")
	if err := m.applyOpenWrtFirewall(); err != nil {
		msgs = append(msgs, "firewall warning: "+err.Error())
	}

	for _, pkg := range []string{"network", "dhcp"} {
		if out, err := uci("commit", pkg); err != nil {
			return map[string]any{"messages": msgs, "output": out}, err
		}
	}
	reload := []string{}
	devRouteErrors := []string{}
	for _, svc := range []string{"network", "dnsmasq"} {
		out, err := initd(svc, "restart")
		if err != nil {
			reload = append(reload, svc+": "+strings.TrimSpace(out))
			continue
		}
		reload = append(reload, svc+": restarted")
	}
	// network restart 会清掉 gfc-routing 运行态下发的策略路由 ip rule / nft mark /
	// 隧道路由（不在 UCI 里），必须紧接着重跑，否则保存路由/DHCP/VLAN 后透明代理断开、业务中断。
	if out, err := initd("gfc-routing", "restart"); err != nil {
		reload = append(reload, "gfc-routing: "+strings.TrimSpace(out))
	} else {
		reload = append(reload, "gfc-routing: restarted")
	}
	// network restart 会丢失裸设备路由（不在 UCI 中），重新下发 awg0/gfctun 路由。
	dmsgs, dfailed := m.ApplyDeviceRoutes()
	reload = append(reload, dmsgs...)
	if len(dfailed) > 0 {
		// 不能吞掉：调用方（ApplyRoutes）要据此把失败回传给前端。
		devRouteErrors = dfailed
	}
	if err := disableOpenWrtFW4(); err == nil {
		reload = append(reload, "firewall: stopped+disabled (GFC nft)")
	}
	_ = m.saveRoles(map[string]any{
		"wan": wanString(wan, "interface", m.cfg.WanIface),
		"lan": lanName(bridge, m.cfg),
	})
	return map[string]any{
		"ok":                true,
		"platform":          platform.Detect(),
		"messages":          msgs,
		"reload":            reload,
		"deviceRouteErrors": devRouteErrors,
	}, nil
}

func (m *Manager) applyOpenWrtLAN(cfg map[string]any) error {
	if !manageOpenWrtLAN(cfg) {
		return nil
	}
	bridgeName := strings.TrimSpace(text(cfg["bridgeName"]))
	if bridgeName == "" {
		bridgeName = "br-lan"
	}
	lanAddr := strings.TrimSpace(text(cfg["lanAddress"]))
	if lanAddr == "" {
		lanAddr = m.cfg.LanAddress
	}
	netmask := prefixToNetmask(intValue(cfg["lanPrefix"], 24))
	mode := strings.ToLower(strings.TrimSpace(text(cfg["mode"])))
	members := stringList(cfg["members"])
	if len(members) == 0 {
		if lan := strings.TrimSpace(m.cfg.LanIface); lan != "" {
			members = []string{lan}
		}
	}

	if mode == "" || mode == "bridge" {
		if _, err := uci("set", "network.gfc_lan_dev=device"); err != nil {
			return err
		}
		_, _ = uci("set", "network.gfc_lan_dev.name="+bridgeName)
		_, _ = uci("set", "network.gfc_lan_dev.type=bridge")
		if len(members) > 0 {
			_, _ = uci("set", "network.gfc_lan_dev.ports="+strings.Join(members, " "))
		}
		_, _ = uci("set", "network.lan=interface")
		_, _ = uci("set", "network.lan.device="+bridgeName)
	} else {
		lan := strings.TrimSpace(text(cfg["interface"]))
		if lan == "" {
			lan = m.cfg.LanIface
		}
		_, _ = uci("set", "network.lan=interface")
		_, _ = uci("set", "network.lan.device="+lan)
	}
	_, _ = uci("set", "network.lan.proto=static")
	_, _ = uci("set", "network.lan.ipaddr="+lanAddr)
	_, _ = uci("set", "network.lan.netmask="+netmask)
	return nil
}

func (m *Manager) applyOpenWrtDHCP(cfg map[string]any) error {
	if !manageOpenWrtLAN(cfg) {
		return nil
	}
	enabled := boolValue(cfg["enabled"], true)
	_, _ = uci("set", "dhcp.lan=dhcp")
	_, _ = uci("set", "dhcp.lan.interface=lan")
	if !enabled {
		_, _ = uci("set", "dhcp.lan.ignore=1")
		return nil
	}
	_, _ = uci("delete", "dhcp.lan.ignore")
	start, limit := dhcpRange(text(cfg["start"]), text(cfg["end"]))
	_, _ = uci("set", "dhcp.lan.start="+strconv.Itoa(start))
	_, _ = uci("set", "dhcp.lan.limit="+strconv.Itoa(limit))
	if lease := strings.TrimSpace(text(cfg["leaseTime"])); lease != "" {
		_, _ = uci("set", "dhcp.lan.leasetime="+lease)
	}
	// Advertise LAN gateway as DNS (dnsmasq :53 → unbound 127.0.0.1:5353).
	lanAddr := strings.TrimSpace(text(cfg["address"]))
	if lanAddr == "" {
		lanAddr = uciGet("network.lan.ipaddr", "")
	}
	if lanAddr != "" {
		applyOpenWrtDHCPDNSOption(lanAddr)
	}
	return nil
}

// applyOpenWrtDHCPDNSOption sets DHCP option 6 to the LAN gateway IP.
// Keep option 6 explicit so LAN clients always use the dnsmasq/unbound chain.
func applyOpenWrtDHCPDNSOption(lanAddr string) {
	keep := make([]string, 0, 4)
	if out, err := uci("-q", "get", "dhcp.lan.dhcp_option"); err == nil && out != "" {
		for _, opt := range strings.Fields(out) {
			if strings.HasPrefix(opt, "6,") || strings.HasPrefix(opt, "6 ") {
				continue
			}
			keep = append(keep, opt)
		}
	}
	_, _ = uci("-q", "delete", "dhcp.lan.dhcp_option")
	for _, opt := range keep {
		_, _ = uci("add_list", "dhcp.lan.dhcp_option="+opt)
	}
	_, _ = uci("add_list", "dhcp.lan.dhcp_option=6,"+lanAddr)
}

func (m *Manager) applyOpenWrtRoutes(cfg map[string]any) error {
	for i := 0; i < 32; i++ {
		_, _ = uci("delete", fmt.Sprintf("network.gfc_route_%d", i))
	}
	j := 0
	for _, raw := range objectList(cfg["routes"]) {
		// enabled=false 的路由仅保存、不下发到 UCI（前端可临时停用）
		if strings.EqualFold(strings.TrimSpace(text(raw["enabled"])), "false") {
			continue
		}
		// kind=dev 的路由指向裸设备（awg0/gfctun），由 ApplyDeviceRoutes 用 ip route 下发。
		if strings.EqualFold(strings.TrimSpace(text(raw["kind"])), "dev") {
			continue
		}
		name := fmt.Sprintf("network.gfc_route_%d", j)
		_, _ = uci("set", name+"=route")
		_, _ = uci("set", name+".interface="+defaultText(raw["interface"], "wan"))
		for key, uciKey := range map[string]string{"target": "target", "netmask": "netmask", "gateway": "gateway", "metric": "metric"} {
			if val := strings.TrimSpace(text(raw[key])); val != "" {
				_, _ = uci("set", name+"."+uciKey+"="+val)
			}
		}
		j++
	}
	return nil
}

func (m *Manager) applyOpenWrtVLAN(cfg map[string]any, bridge map[string]any) error {
	for i := 0; i < 64; i++ {
		_, _ = uci("delete", fmt.Sprintf("network.gfc_vlan_%d", i))
	}
	device := defaultText(bridge["bridgeName"], "br-lan")
	for i, raw := range objectList(cfg["vlans"]) {
		id := intValue(first(raw, "id", "vlan"), 0)
		if id <= 0 {
			continue
		}
		name := fmt.Sprintf("network.gfc_vlan_%d", i)
		_, _ = uci("set", name+"=bridge-vlan")
		_, _ = uci("set", name+".device="+device)
		_, _ = uci("set", name+".vlan="+strconv.Itoa(id))
		ports := stringList(raw["ports"])
		if len(ports) > 0 {
			_, _ = uci("set", name+".ports="+strings.Join(ports, " "))
		}
	}
	return nil
}

func (m *Manager) applyOpenWrtFirewall() error {
	return disableOpenWrtFW4()
}

func uci(args ...string) (string, error) {
	out, err := exec.Command("uci", args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func initd(service, action string) (string, error) {
	path := filepath.Join("/etc/init.d", service)
	out, err := exec.Command(path, action).CombinedOutput()
	return string(out), err
}

type openWrtLAN struct {
	device    string
	address   string
	netmask   string
	cidr      string
	prefix    int
	dhcpStart string
	dhcpEnd   string
}

func openWrtLANInfo(cfg *config.Config) openWrtLAN {
	address := uciGet("network.lan.ipaddr", "")
	if address == "" {
		address = cfg.LanAddress
	}
	netmask := uciGet("network.lan.netmask", "255.255.255.0")
	prefix := netmaskPrefix(netmask, 24)
	device := uciGet("network.lan.device", "")
	if device == "" {
		device = uciGet("network.lan.ifname", "br-lan")
	}
	if device == "" {
		device = "br-lan"
	}
	startOffset := uciGetInt("dhcp.lan.start", 100)
	limit := uciGetInt("dhcp.lan.limit", 150)
	if limit <= 0 {
		limit = 150
	}
	endOffset := startOffset + limit - 1
	if endOffset > 254 {
		endOffset = 254
	}
	cidr := networkCIDR(address, prefix)
	return openWrtLAN{
		device:    device,
		address:   address,
		netmask:   netmask,
		cidr:      cidr,
		prefix:    prefix,
		dhcpStart: ipWithLastOctet(address, startOffset),
		dhcpEnd:   ipWithLastOctet(address, endOffset),
	}
}

func uciGet(key, def string) string {
	if _, err := exec.LookPath("uci"); err != nil {
		return def
	}
	out, err := exec.Command("uci", "-q", "get", key).Output()
	if err != nil {
		return def
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		return s
	}
	return def
}

func uciGetInt(key string, def int) int {
	v := strings.TrimSpace(uciGet(key, ""))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func manageOpenWrtLAN(cfg map[string]any) bool {
	if boolValue(cfg["manageLan"], false) {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GFC_MANAGE_LAN"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func manageOpenWrtWAN(cfg map[string]any) bool {
	if boolValue(cfg["manageWan"], false) {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GFC_MANAGE_WAN"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func (m *Manager) wanConfigFileExists() bool {
	path := filepath.Join(m.cfg.Paths.Etc, "network-wan.json")
	_, err := os.Stat(path)
	return err == nil
}

func text(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func defaultText(v any, def string) string {
	if s := strings.TrimSpace(text(v)); s != "" {
		return s
	}
	return def
}

func intValue(v any, def int) int {
	switch n := v.(type) {
	case int:
		return n
	case float64:
		return int(n)
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
			return parsed
		}
	}
	return def
}

func boolValue(v any, def bool) bool {
	switch b := v.(type) {
	case bool:
		return b
	case string:
		switch strings.ToLower(strings.TrimSpace(b)) {
		case "1", "true", "yes", "on", "enabled":
			return true
		case "0", "false", "no", "off", "disabled":
			return false
		}
	}
	return def
}

func stringList(v any) []string {
	switch vv := v.(type) {
	case []string:
		return compact(vv)
	case []any:
		out := make([]string, 0, len(vv))
		for _, item := range vv {
			if s := strings.TrimSpace(text(item)); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		return strings.FieldsFunc(vv, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' })
	default:
		return nil
	}
}

func objectList(v any) []map[string]any {
	items, _ := v.([]any)
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func compact(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func prefixToNetmask(prefix int) string {
	if prefix <= 0 || prefix > 32 {
		prefix = 24
	}
	mask := net.CIDRMask(prefix, 32)
	return net.IP(mask).String()
}

func netmaskPrefix(mask string, def int) int {
	ip := net.ParseIP(strings.TrimSpace(mask)).To4()
	if ip == nil {
		return def
	}
	ones, bits := net.IPMask(ip).Size()
	if bits != 32 || ones < 0 {
		return def
	}
	return ones
}

func networkCIDR(address string, prefix int) string {
	ip := net.ParseIP(strings.TrimSpace(address)).To4()
	if ip == nil {
		return address
	}
	mask := net.CIDRMask(prefix, 32)
	network := ip.Mask(mask)
	return fmt.Sprintf("%s/%d", network.String(), prefix)
}

func ipWithLastOctet(address string, octet int) string {
	ip := net.ParseIP(strings.TrimSpace(address)).To4()
	if ip == nil {
		return address
	}
	if octet < 1 {
		octet = 1
	}
	if octet > 254 {
		octet = 254
	}
	ip[3] = byte(octet)
	return ip.String()
}

func dhcpRange(startIP, endIP string) (int, int) {
	start := lastOctet(startIP, 100)
	end := lastOctet(endIP, 199)
	if end < start {
		return start, 100
	}
	return start, end - start + 1
}

func lastOctet(ip string, def int) int {
	parts := strings.Split(strings.TrimSpace(ip), ".")
	if len(parts) == 0 {
		return def
	}
	n, err := strconv.Atoi(parts[len(parts)-1])
	if err != nil || n <= 0 || n > 254 {
		return def
	}
	return n
}

func wanString(m map[string]any, key, def string) string {
	if s := strings.TrimSpace(text(m[key])); s != "" {
		return s
	}
	return def
}

func lanName(m map[string]any, cfg *config.Config) string {
	if s := strings.TrimSpace(text(m["bridgeName"])); s != "" {
		return s
	}
	if s := strings.TrimSpace(cfg.LanIface); s != "" {
		return s
	}
	return "br-lan"
}

func first(m map[string]any, keys ...string) any {
	for _, key := range keys {
		if v, ok := m[key]; ok {
			return v
		}
	}
	return nil
}
