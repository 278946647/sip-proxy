package stats

import (
	"encoding/json"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
)

const (
	egressTargetAwg   = "awg"
	egressTargetVless = "vless"
)

type egressFileConfig struct {
	Desired string `json:"desired"`
}

// EgressStatus 返回盒子当前国际出口的期望值/实际值（ADR-0002）。
// desired 来自 egress.json，actual 来自策略路由表的 default 路由设备。
func EgressStatus(cfg *config.Config) map[string]any {
	table := 2022
	awgIface := "awg0"
	tunIface := config.TunInterface
	egressFile := ""
	if cfg != nil {
		if cfg.PolicyTable > 0 {
			table = cfg.PolicyTable
		}
		if cfg.AwgIface != "" {
			awgIface = cfg.AwgIface
		}
		if cfg.TunIface != "" {
			tunIface = cfg.TunIface
		}
		egressFile = cfg.Paths.EgressFile
	}

	desired := egressTargetAwg
	if egressFile != "" {
		if raw, err := os.ReadFile(egressFile); err == nil {
			var parsed egressFileConfig
			if json.Unmarshal(raw, &parsed) == nil {
				if t := normalizeEgressTarget(parsed.Desired); t != "" {
					desired = t
				}
			}
		}
	}

	actualIface := actualEgressIface(table)
	actual := targetForIface(actualIface, awgIface, tunIface)
	if actual == "" && actualIface != "" {
		// 策略路由指向了未知设备（例如自定义出口），保留网卡名供排查。
		actual = "unknown"
	}

	desiredIface := awgIface
	if desired == egressTargetVless {
		desiredIface = tunIface
	}

	return map[string]any{
		"desired":       desired,
		"desired_iface": desiredIface,
		"actual":        actual,
		"actual_iface":  actualIface,
		"drift":         actualIface != desiredIface,
		"table":         table,
		"awg_iface":     awgIface,
		"tun_iface":     tunIface,
	}
}

func actualEgressIface(table int) string {
	out, err := exec.Command("ip", "-4", "route", "show", "table", strconv.Itoa(table)).Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) >= 3 && f[0] == "default" && f[1] == "dev" {
			return f[2]
		}
	}
	return ""
}

func targetForIface(iface, awgIface, tunIface string) string {
	switch iface {
	case awgIface:
		return egressTargetAwg
	case tunIface:
		return egressTargetVless
	}
	return ""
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
