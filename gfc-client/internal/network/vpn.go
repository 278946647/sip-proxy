package network

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
)

// VpnService 描述盒子上一个虚拟专网相关服务的运行态（只读探针，不做任何写操作）。
type VpnService struct {
	Key        string `json:"key"`
	Name       string `json:"name"`
	Category   string `json:"category"` // server / client / core
	Interface  string `json:"interface"`
	Running    bool   `json:"running"`
	Present    bool   `json:"present"`    // 接口是否存在
	Configured bool   `json:"configured"` // 配置文件是否存在
	Detail     string `json:"detail"`
}

var vpnServiceCatalog = []struct {
	key       string
	name      string
	category  string
	iface     string
	proc      string
	config    string
	configAlt string
}{
	{key: "awg0", name: "AmneziaWG 服务端", category: "server", iface: "awg0", config: "/etc/amnezia/amneziawg/awg0.conf"},
	{key: "singbox", name: "sing-box 出站核心", category: "core", iface: "gfctun", proc: "sing-box", config: "/etc/gfc-client/sing-box.json"},
	{key: "openvpn-server", name: "OpenVPN 服务端", category: "server", iface: "tun0", proc: "openvpn", config: "/etc/openvpn/server.conf"},
	{key: "openvpn-client", name: "OpenVPN 客户端", category: "client", iface: "tun1", proc: "openvpn", config: "/etc/openvpn/client.conf"},
}

// ListVpnServices 探测各 VPN 服务的接口 / 进程 / 配置状态，供「虚拟专网」骨架页展示。
func (n *Manager) ListVpnServices() []VpnService {
	ifaces := readLinkStates()
	out := make([]VpnService, 0, len(vpnServiceCatalog))
	for _, s := range vpnServiceCatalog {
		info, exists := ifaces[s.iface]
		present := exists
		configured := fileExists(s.config) || fileExists(s.configAlt)
		running := false
		if s.proc != "" && procRunning(s.proc) {
			running = true
		}
		// wg/awg 接口的 operstate 常为 UNKNOWN，用 flags 中的 UP 标记判断管理态启用。
		if !running && present && info.up {
			running = true
		}
		detail := buildVpnDetail(s.iface, present, info.oper, running, configured)
		out = append(out, VpnService{
			Key:        s.key,
			Name:       s.name,
			Category:   s.category,
			Interface:  s.iface,
			Running:    running,
			Present:    present,
			Configured: configured,
			Detail:     detail,
		})
	}
	return out
}

func buildVpnDetail(iface string, present bool, oper string, running, configured bool) string {
	if !present {
		return "接口不存在"
	}
	state := oper
	if state == "" {
		state = "unknown"
	}
	var flags []string
	flags = append(flags, "接口 "+iface+" "+state)
	if running {
		flags = append(flags, "运行中")
	}
	if configured {
		flags = append(flags, "已配置")
	} else {
		flags = append(flags, "未配置")
	}
	return strings.Join(flags, " · ")
}

type linkInfo struct {
	oper string
	up   bool
}

// readLinkStates 返回 ifname -> {operstate, flags含UP}，失败返回空 map（不影响调用方）。
func readLinkStates() map[string]linkInfo {
	out := map[string]linkInfo{}
	cmd := exec.Command("ip", "-j", "link")
	data, err := cmd.Output()
	if err != nil || len(data) == 0 {
		return out
	}
	var arr []map[string]any
	if err := json.Unmarshal(data, &arr); err != nil {
		return out
	}
	for _, it := range arr {
		name, _ := it["ifname"].(string)
		oper, _ := it["operstate"].(string)
		up := false
		if fa, ok := it["flags"].([]any); ok {
			for _, f := range fa {
				if fs, ok := f.(string); ok && fs == "UP" {
					up = true
					break
				}
			}
		}
		if name != "" {
			out[name] = linkInfo{oper: oper, up: up}
		}
	}
	return out
}

func procRunning(name string) bool {
	cmd := exec.Command("pidof", name)
	if err := cmd.Run(); err != nil {
		return false
	}
	return true
}

func fileExists(p string) bool {
	if p == "" {
		return false
	}
	if _, err := os.Stat(p); err != nil {
		return false
	}
	return true
}
