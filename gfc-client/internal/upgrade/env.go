package upgrade

import (
	"os"
	"strings"
)

// BaseVersion 返回底层固件/底包版本，供平台判断是否需要先刷固件。
// 优先读 /etc/gfc-release（OEM 镜像可写入），退回 /etc/openwrt_release。
// 找不到时返回空串，平台侧按「未上报」处理。
func BaseVersion() string {
	if data, err := os.ReadFile("/etc/gfc-release"); err == nil {
		if v := strings.TrimSpace(string(data)); v != "" {
			return firstLine(v)
		}
	}
	data, err := os.ReadFile("/etc/openwrt_release")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "DISTRIB_RELEASE=") {
			continue
		}
		v := strings.Trim(strings.TrimPrefix(line, "DISTRIB_RELEASE="), "'\"")
		return strings.TrimSpace(v)
	}
	return ""
}

// BoardModel 返回硬件型号（OpenWrt: /tmp/sysinfo/model），用于固件兼容判断。
func BoardModel() string {
	for _, path := range []string{
		"/tmp/sysinfo/model",
		"/proc/device-tree/model",
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if v := strings.TrimSpace(string(data)); v != "" {
			return firstLine(v)
		}
	}
	return ""
}

func firstLine(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}
