package policyrouting

import (
	"strings"
	"testing"
)

func TestNormalizeDefaultAction(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", DefaultActionSystem},
		{"system", DefaultActionSystem},
		{"DIRECT", DefaultActionDirect},
		{" proxy ", DefaultActionProxy},
		{"bogus", DefaultActionSystem},
	}
	for _, tc := range cases {
		if got := NormalizeDefaultAction(tc.in); got != tc.want {
			t.Fatalf("NormalizeDefaultAction(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestBuildOverlayChainNFTDefaultAction(t *testing.T) {
	build := func(action string) string {
		text, err := buildOverlayChainNFT(nil, nil, Env{ProxyMode: "gateway", DefaultAction: action}, "br-lan", "eth0", "0x00002023", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return text
	}

	system := build(DefaultActionSystem)
	if strings.Contains(system, "user default") {
		t.Fatalf("system default must not append tail rule:\n%s", system)
	}

	direct := build(DefaultActionDirect)
	for _, want := range []string{
		"add rule inet gfc prerouting_user_overlay accept comment \"user default direct (reverse mode)\"",
		"add rule inet gfc output_user_overlay accept comment \"user default direct (reverse mode)\"",
	} {
		if !strings.Contains(direct, want) {
			t.Fatalf("direct default missing %q:\n%s", want, direct)
		}
	}

	proxy := build(DefaultActionProxy)
	want := "ct mark set 0x00002023 meta mark set ct mark accept comment \"user default proxy all\""
	if strings.Count(proxy, want) != 2 {
		t.Fatalf("proxy default tail rules not found twice:\n%s", proxy)
	}
}

func TestSystemDefaultFollowsDefaultAction(t *testing.T) {
	snap := Snapshot{}
	if hop := systemDefault(nil, snap, Env{DefaultAction: DefaultActionDirect}); hop.Action != ActionDirect {
		t.Fatalf("direct default action = %q, want direct", hop.Action)
	}
	if hop := systemDefault(nil, snap, Env{DefaultAction: DefaultActionProxy}); hop.Action != ActionProxy {
		t.Fatalf("proxy default action = %q, want proxy", hop.Action)
	}
	// system keeps the existing split behaviour for a non-CN destination.
	if hop := systemDefault(parseIPv4("93.184.216.34"), snap, Env{DefaultAction: DefaultActionSystem, RoutingMode: "split"}); hop.Action != ActionProxy {
		t.Fatalf("system split default action = %q, want proxy", hop.Action)
	}
}
