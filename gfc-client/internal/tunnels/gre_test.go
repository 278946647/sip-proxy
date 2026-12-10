package tunnels

import "testing"

func TestNormalizeTunnelGRE(t *testing.T) {
	in := Tunnel{
		Name:      "gre-test",
		Type:      TypeGRE,
		Addresses: []string{"10.10.0.1/30"},
		GRERemote: "203.0.113.5",
		GRELocal:  "192.0.2.10",
		GRETTL:    64,
		GREMTU:    1400,
		GREKey:    42,
		Enabled:   true,
	}
	out, err := normalizeTunnel(in, nil, nil)
	if err != nil {
		t.Fatalf("normalizeTunnel: %v", err)
	}
	if out.IfName == "" || out.Mark == "" || out.Table == "" || out.Pref == 0 {
		t.Fatalf("expected interface/mark/table/pref to be allocated, got %+v", out)
	}
	if len(out.Peers) != 0 || out.PrivateKey != "" || out.PublicKey != "" {
		t.Fatalf("GRE must not carry peers or keys, got %+v", out)
	}
	if out.GRERemote != "203.0.113.5" || out.GREKey != 42 {
		t.Fatalf("GRE options not preserved: %+v", out)
	}
}

func TestNormalizeTunnelGREInvalid(t *testing.T) {
	base := Tunnel{
		Name:      "gre-bad",
		Type:      TypeGRE,
		Addresses: []string{"10.10.0.1/30"},
		GRERemote: "203.0.113.5",
	}
	cases := []struct {
		name   string
		mutate func(*Tunnel)
	}{
		{"empty remote", func(t *Tunnel) { t.GRERemote = "" }},
		{"ipv6 remote", func(t *Tunnel) { t.GRERemote = "2001:db8::1" }},
		{"bad local", func(t *Tunnel) { t.GRELocal = "not-an-ip" }},
		{"ttl range", func(t *Tunnel) { t.GRETTL = 300 }},
		{"mtu range", func(t *Tunnel) { t.GREMTU = 100 }},
		{"key range", func(t *Tunnel) { t.GREKey = 4294967296 }},
	}
	for _, tc := range cases {
		in := base
		tc.mutate(&in)
		if _, err := normalizeTunnel(in, nil, nil); err == nil {
			t.Fatalf("%s: expected error", tc.name)
		}
	}
}

func TestNormalizeTunnelGRETypeSwitchRejected(t *testing.T) {
	prev := Tunnel{
		ID:        "tun_1",
		Name:      "wg-old",
		Type:      TypeWireGuard,
		Addresses: []string{"10.0.0.1/24"},
		Peers: []Peer{{
			PublicKey:  "xray6fT4S3fP3Xk7X9dG9iFk8b9yQ2m8qz1Qk2m8qz1Q=",
			AllowedIPs: []string{"0.0.0.0/0"},
		}},
		Mark:  "0x2024",
		Table: "2023",
		Pref:  150,
	}
	in := Tunnel{
		Name:      "wg-old",
		Type:      TypeGRE,
		Addresses: []string{"10.10.0.1/30"},
		GRERemote: "203.0.113.5",
	}
	if _, err := normalizeTunnel(in, []Tunnel{prev}, &prev); err == nil {
		t.Fatal("wireguard -> gre type switch should fail")
	}
}
