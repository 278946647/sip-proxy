package policyrouting

import (
	"reflect"
	"testing"
)

// Microsoft 365 故障的核心回归用例：平台下发的 app 子网混有 IPv6 前缀，
// filterValidIPv4Subnets 必须只保留合法 IPv4，丢弃 IPv6 / 非法项，否则
// 会把 nft ipv4_addr 集整批写挂。
func TestFilterValidIPv4Subnets(t *testing.T) {
	in := []string{
		"203.0.113.0/24",
		"198.51.100.7",          // 单 IP → 应补 /32
		"2603:1006:1400::/40",   // IPv6 前缀 → 丢弃
		"2a01:111:f100:a004::bfeb:88cf/128", // IPv6 → 丢弃
		"2001:db8::1",           // IPv6 单 IP → 丢弃
		"not-an-ip",             // 非法 → 丢弃
		"192.168.1.500",         // 非法 → 丢弃
		"203.0.113.0/24",        // 重复 → 去重
		"  ",                    // 空白 → 丢弃
		"",                      // 空 → 丢弃
	}
	got := filterValidIPv4Subnets(in)
	want := []string{"198.51.100.7/32", "203.0.113.0/24"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("filterValidIPv4Subnets got=%v want=%v", got, want)
	}

	// 全部非法 / 全 IPv6 → 空，且不报错
	if got := filterValidIPv4Subnets([]string{"2603:1006::/40", "garbage", "::1"}); len(got) != 0 {
		t.Fatalf("expected empty, got=%v", got)
	}
}

// filterValidDomains 回归：保留合法 FQDN 与 *. 通配，丢弃 IP / 非法项。
func TestFilterValidDomains(t *testing.T) {
	in := []string{
		"*.microsoft.com",
		"Example.COM.",   // 去末尾点 + 小写
		"192.168.1.1",    // IP → 丢弃
		"bad",            // 非 FQDN（无点）→ 丢弃
		"*.microsoft.com", // 重复 → 去重
		"*.aria.microsoft.com",
		"",
	}
	got := filterValidDomains(in)
	want := []string{"*.aria.microsoft.com", "*.microsoft.com", "example.com"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("filterValidDomains got=%v want=%v", got, want)
	}
}
