package tunnels

import "testing"

func TestFirstInnerIPv4(t *testing.T) {
	cases := []struct {
		name  string
		addrs []string
		want  string
	}{
		{"empty", nil, ""},
		{"single /32", []string{"10.66.0.17/32"}, "10.66.0.17"},
		{"no prefix", []string{"10.66.0.17"}, "10.66.0.17"},
		{"skip ipv6 first", []string{"fd00::1/64", "10.66.0.17/32"}, "10.66.0.17"},
		{"whitespace", []string{"  10.66.0.19/32  "}, "10.66.0.19"},
		{"only ipv6", []string{"fd00::1/64"}, ""},
		{"empty entries skipped", []string{"", "   ", "10.66.0.20/32"}, "10.66.0.20"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := firstInnerIPv4(c.addrs); got != c.want {
				t.Fatalf("firstInnerIPv4(%v) = %q, want %q", c.addrs, got, c.want)
			}
		})
	}
}
