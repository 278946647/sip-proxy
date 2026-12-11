package payload

import (
	"fmt"
	"strconv"
	"strings"
)

// 盒子侧 payload 版本常量，与控制平台对齐（client_config.py）。
// 控制平台必须下发 >= 这些版本；低于时盒子拒绝 apply。
const (
	// 盒子支持的最小 formatVersion
	MinFormatVersion = "1.0"
	// 盒子支持的最小 configSchemaVersion
	MinConfigSchemaVersion = 3
)

// FormatVersion 从 bundle payload 读取 formatVersion 顶层字段。
// 缺失时返回空字符串（视为 unknown，用老盒子语义）。
func FormatVersion(payload map[string]any) string {
	if payload == nil {
		return ""
	}
	v, _ := payload["formatVersion"].(string)
	return strings.TrimSpace(v)
}

// ConfigSchemaVersion 从 bundle payload 读取 configSchemaVersion 顶层字段。
// 缺失时返回 0（老平台未下发该字段）。
func ConfigSchemaVersion(payload map[string]any) int {
	if payload == nil {
		return 0
	}
	switch v := payload["configSchemaVersion"].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(v))
		return n
	}
	return 0
}

// ValidateVersion 检查 payload 的 formatVersion / configSchemaVersion
// 是否在盒子支持范围内。返回 ok=false 时应拒绝 apply 并记录告警。
func ValidateVersion(payload map[string]any) (ok bool, msg string) {
	fv := FormatVersion(payload)
	csv := ConfigSchemaVersion(payload)

	// 缺失 → 老平台（兼容）
	if fv == "" && csv == 0 {
		return true, ""
	}

	// formatVersion 低于支持的版本 → 拒绝
	if fv != "" && compareFormat(fv, MinFormatVersion) < 0 {
		return false, fmt.Sprintf(
			"platform formatVersion=%s < min supported %s (agent needs upgrade)",
			fv, MinFormatVersion,
		)
	}
	// configSchemaVersion 低于支持的版本 → 拒绝
	if csv > 0 && csv < MinConfigSchemaVersion {
		return false, fmt.Sprintf(
			"platform configSchemaVersion=%d < min supported %d (agent needs upgrade)",
			csv, MinConfigSchemaVersion,
		)
	}
	return true, ""
}

// compareFormat 简单版本号比较（支持 "1.0" vs "1.2"）。
// 返回 -1 代表 a < b，0 代表相等，+1 代表 a > b。
func compareFormat(a, b string) int {
	pa := strings.Split(strings.TrimSpace(a), ".")
	pb := strings.Split(strings.TrimSpace(b), ".")
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var ai, bi int
		if i < len(pa) {
			ai, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			bi, _ = strconv.Atoi(pb[i])
		}
		if ai < bi {
			return -1
		}
		if ai > bi {
			return 1
		}
	}
	return 0
}

func IsDirect(payload map[string]any) bool {
	if payload == nil {
		return true
	}
	if mode, ok := payload["dataplaneMode"].(string); ok {
		return strings.EqualFold(strings.TrimSpace(mode), "direct")
	}
	node, _ := payload["node"].(map[string]any)
	if node == nil {
		return true
	}
	addr, _ := node["address"].(string)
	return strings.TrimSpace(addr) == ""
}

// RoutingMode reads control-plane routingScheme from bundle payload.
// Local file /etc/gfc-client/routing-mode.json uses the same values: split | global.
func RoutingMode(payload map[string]any) string {
	if Scheme(payload) == "global" {
		return "global"
	}
	return "split"
}

// Scheme reads the three-state proxy policy used by both UIs:
// split（规则分流）| global（全局代理）| direct（直连）。
// routingScheme 缺失或未知值时回退 split（老平台语义）。
func Scheme(payload map[string]any) string {
	if payload == nil {
		return "split"
	}
	for _, key := range []string{"routingScheme", "routing_scheme"} {
		raw, ok := payload[key].(string)
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "global", "proxy":
			return "global"
		case "direct":
			return "direct"
		default:
			return "split"
		}
	}
	return "split"
}

// SchemeForDefaultAction maps the box policy-routing default action to the
// three-state scheme exchanged with the control plane.
func SchemeForDefaultAction(action string) string {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "direct":
		return "direct"
	case "proxy":
		return "global"
	default:
		return "split"
	}
}

// DefaultActionForScheme maps a platform scheme to the local default action.
func DefaultActionForScheme(scheme string) string {
	switch strings.ToLower(strings.TrimSpace(scheme)) {
	case "direct":
		return "direct"
	case "global":
		return "proxy"
	default:
		return "system"
	}
}

// NormalizeScheme maps arbitrary input to the three-state scheme without folding direct.
func NormalizeScheme(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "global", "proxy":
		return "global"
	case "direct":
		return "direct"
	default:
		return "split"
	}
}

// NormalizeRoutingMode maps UI / API values to supported proxy policy modes.
func NormalizeRoutingMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "global":
		return "global"
	default:
		return "split"
	}
}
