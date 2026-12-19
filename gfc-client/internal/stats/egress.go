package stats

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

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

	desired := egressTargetVless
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

	// ADR-0005 / AC-8：补报 vless 监控字段。tun_up 为当前出口协议对应隧道
	// 接口的 link 状态（vless→tun，awg→awg）；singbox_ok 优先取
	// connectivity-health 中匹配协议最新样本的 ok，缺失回退进程存活。
	activeTarget := actual
	if activeTarget == "" || activeTarget == "unknown" {
		activeTarget = desired
	}
	activeIface := awgIface
	if activeTarget == egressTargetVless {
		activeIface = tunIface
	}
	tunUp := ifaceLinkUp(activeIface)

	healthPath := ""
	if cfg != nil {
		healthPath = filepath.Join(cfg.Paths.Etc, "connectivity-health.json")
	}
	sbOK, found := singboxHealthSample(healthPath, activeTarget)
	if !found {
		sbOK = singboxProcessAlive()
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
		"tun_up":        tunUp,
		"singbox_ok":    sbOK,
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

// NormalizeEgressTarget 导出归一化，供 orchestrator 等外部包复用（ADR-0005 D9）。
func NormalizeEgressTarget(v string) string { return normalizeEgressTarget(v) }

// WriteEgressDesired 把期望出口协议持久化到 egress.json（ADR-0005 D9）。
// desired 会先归一化为 awg/vless；非法值返回错误。原子写（tmp + rename），
// 写失败不影响调用方已完成的 apply，由调用方降级日志。
//
// read-modify-write：只覆盖 desired/updated_at/updated_by，保留 egress.json
// 中盒子不生产的字段（如 exit_id/exit_name/exit_region，平台下发透传），
// 避免与 api.writeEgressConfig 互相覆盖（两者写同一文件）。
func WriteEgressDesired(cfg *config.Config, desired, actor string) error {
	if cfg == nil || cfg.Paths.EgressFile == "" {
		return fmt.Errorf("egress file path not configured")
	}
	t := normalizeEgressTarget(desired)
	if t == "" {
		return fmt.Errorf("invalid desired egress target: %q", desired)
	}
	var data map[string]any
	if raw, err := os.ReadFile(cfg.Paths.EgressFile); err == nil {
		_ = json.Unmarshal(raw, &data)
	}
	if data == nil {
		data = make(map[string]any)
	}
	data["desired"] = t
	data["updated_at"] = time.Now().UTC().Format(time.RFC3339)
	data["updated_by"] = actor
	raw, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(cfg.Paths.EgressFile, append(raw, '\n'))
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

// ifaceLinkUp 判断网卡 link 是否处于 UP 状态（区别于「接口是否存在」）。
func ifaceLinkUp(iface string) bool {
	if iface == "" {
		return false
	}
	ifaceObj, err := net.InterfaceByName(iface)
	if err != nil {
		return false
	}
	return ifaceObj.Flags&net.FlagUp != 0
}

// singboxHealthSample 从 connectivity-health.json 读取匹配协议的最新样本 ok。
// found=false 表示无可用样本，调用方应回退到进程存活检测。全程容错，不 panic。
func singboxHealthSample(healthPath, protocol string) (ok bool, found bool) {
	if healthPath == "" {
		return false, false
	}
	raw, err := os.ReadFile(healthPath)
	if err != nil {
		return false, false
	}
	var data struct {
		Nodes []struct {
			Protocol string `json:"protocol"`
			Samples  []struct {
				At string `json:"at"`
				OK bool   `json:"ok"`
			} `json:"samples"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return false, false
	}
	want := strings.ToLower(strings.TrimSpace(protocol))
	var newest int64
	for _, n := range data.Nodes {
		if strings.ToLower(strings.TrimSpace(n.Protocol)) != want {
			continue
		}
		for _, s := range n.Samples {
			var ts int64
			if t, e := time.Parse(time.RFC3339, s.At); e == nil {
				ts = t.Unix()
			}
			if !found || ts >= newest {
				found = true
				newest = ts
				ok = s.OK
			}
		}
	}
	return ok, found
}

// singboxProcessAlive 检测 sing-box 进程是否存活（connectivity-health 缺失时的降级信号）。
func singboxProcessAlive() bool {
	if err := exec.Command("pgrep", "-f", "sing-box").Run(); err == nil {
		return true
	}
	if out, err := exec.Command("pidof", "sing-box").Output(); err == nil && strings.TrimSpace(string(out)) != "" {
		return true
	}
	return false
}
