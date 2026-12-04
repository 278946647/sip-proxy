package network

import (
	"encoding/json"
	"os/exec"
	"strings"
)

type ipRouteEntry struct {
	Dst      string `json:"dst"`
	Type     string `json:"type"` // e.g. "unreachable"
	Gateway  string `json:"gateway"`
	Dev      string `json:"dev"`
	Protocol string `json:"protocol"`
	PrefSrc  string `json:"prefsrc"`
	Metric   int    `json:"metric"`
	Scope    string `json:"scope"`
	Pref     string `json:"pref"`
}

// ListRoutingTable 读取内核实时路由表（IPv4 + IPv6），按来源分组返回：
// default / static / connected(直联) / dhcp / vpn / other。
func ListRoutingTable() map[string]any {
	groups := map[string][]map[string]any{
		"static":    {},
		"connected": {},
		"dhcp":      {},
		"vpn":       {},
		"other":     {},
	}
	defaults := map[string]map[string]any{}
	// routes 是打平后的全量路由（含默认路由），供路由表预览页直接渲染/过滤。
	routes := []map[string]any{}
	total := 0

	for _, family := range []string{"ipv4", "ipv6"} {
		args := []string{"-j", "route"}
		if family == "ipv6" {
			args = []string{"-6", "-j", "route"}
		}
		out, err := exec.Command("ip", args...).Output()
		if err != nil {
			continue
		}
		var raw []ipRouteEntry
		if err := json.Unmarshal(out, &raw); err != nil {
			continue
		}
		for _, r := range raw {
			total++
			entry := map[string]any{
				"family":   family,
				"dst":      r.Dst,
				"type":     r.Type,
				"gateway":  r.Gateway,
				"dev":      r.Dev,
				"protocol": r.Protocol,
				"src":      r.PrefSrc,
				"metric":   r.Metric,
			}
			group := classifyRoute(r)
			if r.Dst == "default" || r.Dst == "::/0" {
				group = "default"
				if _, exists := defaults[family]; !exists {
					defaults[family] = entry
				}
			} else {
				groups[group] = append(groups[group], entry)
			}
			entry["group"] = group
			routes = append(routes, entry)
		}
	}

	return map[string]any{
		"defaults": defaults,
		"groups":   groups,
		"routes":   routes,
		"total":    total,
	}
}

func classifyRoute(r ipRouteEntry) string {
	dev := r.Dev
	if strings.HasPrefix(dev, "gfctun") || strings.HasPrefix(dev, "awg") ||
		strings.HasPrefix(dev, "wg") || strings.HasPrefix(dev, "tun") ||
		strings.HasPrefix(dev, "tap") {
		return "vpn"
	}
	switch r.Protocol {
	case "kernel":
		if r.Scope == "link" {
			return "connected"
		}
		return "other"
	case "static":
		return "static"
	case "dhcp":
		return "dhcp"
	}
	return "other"
}
