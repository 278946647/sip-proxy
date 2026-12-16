package metrics

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
	"github.com/278946647/sip-proxy/gfc-client/internal/stats"
)

func Collect(cfg *config.Config, controlPlaneURL string, reachable bool) map[string]any {
	return stats.CollectExtended(cfg, controlPlaneURL, reachable)
}

func WriteStatus(path string, metrics map[string]any, device map[string]any) error {
	data := map[string]any{"metrics": metrics, "device": device, "updated_at": time.Now().UTC().Format(time.RFC3339)}
	raw, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}

func MACAddress() string {
	// P1: 设备身份必须稳定。优先取物理网卡 eth0 的 MAC。
	// net.Interfaces() 按 ifindex 排序，dummy0/br-lan/ifb 等虚拟设备常排在物理网卡前，
	// 且其 MAC 会随启动/桥成员状态漂移，导致同一台盒子在平台上分裂成多条记录
	// （实测 dummy0 的随机 MAC 被当成设备 key）。
	if iface, err := net.InterfaceByName("eth0"); err == nil && len(iface.HardwareAddr) == 6 {
		if mac := strings.ToLower(strings.TrimSpace(iface.HardwareAddr.String())); mac != "" && mac != "00:00:00:00:00:00" {
			return mac
		}
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		if len(iface.HardwareAddr) != 6 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		mac := strings.ToLower(strings.TrimSpace(iface.HardwareAddr.String()))
		if mac == "" || mac == "00:00:00:00:00:00" || isVirtualIface(iface.Name) {
			continue
		}
		return mac
	}
	return ""
}

// isVirtualIface 判断是否为非物理网卡（dummy/bridge/tun/ifb/veth/gre 等）。
// 这类设备的 MAC 不稳定，不能用于设备身份。
func isVirtualIface(name string) bool {
	for _, p := range []string{
		"dummy", "br-", "ifb", "veth", "tun", "tap",
		"gre", "gretap", "erspan", "teql", "wg", "awg", "pline-", "gfctun",
	} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func DeviceIDFromMAC(mac string) string {
	if mac == "" {
		return ""
	}
	out := ""
	for _, c := range mac {
		if c != ':' && c != '-' {
			if c >= 'a' && c <= 'f' {
				out += string(c - 32)
			} else {
				out += string(c)
			}
		}
	}
	return out
}
