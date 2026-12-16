package network

import (
	"encoding/json"
	"os/exec"
	"strings"

	"github.com/278946647/sip-proxy/gfc-client/internal/platform"
)

// wanRuntime 是 netifd 侧的 WAN 运行时地址（DHCP/PPPoE 才有）。
type wanRuntime struct {
	address string
	netmask string
	gateway string
	dns1    string
	dns2    string
}

// WANStatus 返回 WAN 配置，并在 DHCP/PPPoE 下补上运行时地址。
// network-wan.json 只存用户配置，动态地址来自 ubus；本方法只读，不写回配置，
// 避免把某次租约写进文件。
func (m *Manager) WANStatus() map[string]any {
	cfg := m.LoadWAN()
	if !platform.IsOpenWrt() || strings.EqualFold(strings.TrimSpace(text(cfg["mode"])), "static") {
		return cfg
	}
	rt, ok := wanRuntimeStatus("wan")
	if !ok {
		return cfg
	}
	cfg["address"] = rt.address
	if rt.netmask != "" {
		cfg["netmask"] = rt.netmask
	}
	if rt.gateway != "" {
		cfg["gateway"] = rt.gateway
	}
	if rt.dns1 != "" && strings.TrimSpace(text(cfg["dns1"])) == "" {
		cfg["dns1"] = rt.dns1
	}
	if rt.dns2 != "" && strings.TrimSpace(text(cfg["dns2"])) == "" {
		cfg["dns2"] = rt.dns2
	}
	cfg["runtime_source"] = "ubus"
	return cfg
}

// wanRuntimeStatus 读取 `ubus call network.interface.<name> status`。
func wanRuntimeStatus(name string) (wanRuntime, bool) {
	if strings.TrimSpace(name) == "" {
		name = "wan"
	}
	if _, err := exec.LookPath("ubus"); err != nil {
		return wanRuntime{}, false
	}
	out, err := exec.Command("ubus", "call", "network.interface."+name, "status").Output()
	if err != nil || len(out) == 0 {
		return wanRuntime{}, false
	}
	var st struct {
		IPv4 []struct {
			Address string `json:"address"`
			Mask    int    `json:"mask"`
		} `json:"ipv4-address"`
		Route []struct {
			Target  string `json:"target"`
			Nexthop string `json:"nexthop"`
		} `json:"route"`
		DNS []string `json:"dns-server"`
	}
	if json.Unmarshal(out, &st) != nil || len(st.IPv4) == 0 {
		return wanRuntime{}, false
	}
	rt := wanRuntime{address: strings.TrimSpace(st.IPv4[0].Address)}
	if st.IPv4[0].Mask > 0 && st.IPv4[0].Mask <= 32 {
		rt.netmask = prefixToNetmask(st.IPv4[0].Mask)
	}
	if rt.address == "" {
		return wanRuntime{}, false
	}
	for _, r := range st.Route {
		if strings.TrimSpace(r.Target) == "0.0.0.0" && strings.TrimSpace(r.Nexthop) != "" {
			rt.gateway = strings.TrimSpace(r.Nexthop)
			break
		}
	}
	if len(st.DNS) > 0 {
		rt.dns1 = strings.TrimSpace(st.DNS[0])
	}
	if len(st.DNS) > 1 {
		rt.dns2 = strings.TrimSpace(st.DNS[1])
	}
	return rt, true
}
