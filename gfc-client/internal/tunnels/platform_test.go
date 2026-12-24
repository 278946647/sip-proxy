package tunnels

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParsePlatformEgresses(t *testing.T) {
	raw := `{
      "deviceId": 12,
      "secondary_egresses": [
        {
          "lineId": 9,
          "platformRef": "pline-9",
          "label": "越南出口",
          "transport": "awg",
          "bandwidthMbps": 5,
          "node": {"id": 2, "name": "vn-1", "address": "203.0.113.10", "port": 51820},
          "awg": {
            "innerIp": "10.66.0.17/32",
            "endpoint": "203.0.113.10:51820",
            "privateKey": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
            "serverPublicKey": "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB=",
            "presharedKey": "CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC=",
            "paramsVersion": 1,
            "obfuscation": {"jc": 4, "jmin": 40, "jmax": 70, "s1": 10, "s2": 20, "s3": 0, "s4": 0, "h1": 1, "h2": 2, "h3": 3, "h4": 4},
            "checksum": "abc",
            "mtu": 1280,
            "persistentKeepalive": 25
          }
        }
      ]
    }`
	var payload map[string]any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatalf("payload: %v", err)
	}
	specs := ParsePlatformEgresses(payload)
	if len(specs) != 1 {
		t.Fatalf("want 1 egress, got %d", len(specs))
	}
	s := specs[0]
	if s.LineID != 9 || s.PlatformRef != "pline-9" || s.Label != "越南出口" {
		t.Errorf("unexpected identity: %+v", s)
	}
	if s.Awg.Obfuscation.Jc != 4 || s.Awg.Obfuscation.H1 != 1 {
		t.Errorf("unexpected obfuscation: %+v", s.Awg.Obfuscation)
	}
	if s.Awg.MTU != 1280 || s.Awg.PersistentKeepalive != 25 {
		t.Errorf("unexpected mtu/keepalive: %+v", s.Awg)
	}

	if got := ParsePlatformEgresses(map[string]any{}); got != nil {
		t.Errorf("missing field should yield nil, got %+v", got)
	}
}

func TestPlatformEgressNormalize(t *testing.T) {
	s := PlatformEgress{
		LineID:    9,
		Transport: "AWG",
		Node:      PlatformEgressNode{Address: "203.0.113.10", Port: 51820},
		Awg: PlatformEgressAwg{
			InnerIP:         "10.66.0.17",
			PrivateKey:      "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
			ServerPublicKey: "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB=",
		},
	}
	if err := s.normalize(); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if s.PlatformRef != "pline-9" {
		t.Errorf("platformRef = %q", s.PlatformRef)
	}
	if s.Awg.InnerIP != "10.66.0.17/32" {
		t.Errorf("innerIp = %q", s.Awg.InnerIP)
	}
	if s.Awg.Endpoint != "203.0.113.10:51820" {
		t.Errorf("endpoint = %q", s.Awg.Endpoint)
	}
	if s.Awg.MTU != 1280 || s.Awg.PersistentKeepalive != 25 {
		t.Errorf("defaults not applied: %+v", s.Awg)
	}
	if s.Label != "pline-9" {
		t.Errorf("label fallback = %q", s.Label)
	}

	bad := s
	bad.Transport = "reality"
	if err := bad.normalize(); err == nil {
		t.Error("non-awg transport should be rejected")
	}

	// MTU 全程统一 1280：平台下发的历史大值必须收敛。
	legacyMtu := s
	legacyMtu.Awg.MTU = 1408
	if err := legacyMtu.normalize(); err != nil {
		t.Fatalf("normalize legacy mtu: %v", err)
	}
	if legacyMtu.Awg.MTU != 1280 {
		t.Errorf("legacy mtu should converge to 1280, got %d", legacyMtu.Awg.MTU)
	}

	badKey := s
	badKey.Awg.ServerPublicKey = "short"
	if err := badKey.normalize(); err == nil {
		t.Error("short server key should be rejected")
	}
}

func TestPlatformEgressHashAndFingerprint(t *testing.T) {
	s := PlatformEgress{
		LineID: 9,
		Awg: PlatformEgressAwg{
			InnerIP:  "10.66.0.17/32",
			Endpoint: "203.0.113.10:51820", PrivateKey: "priv", ServerPublicKey: "pub",
			MTU: 1280, PersistentKeepalive: 25,
		},
	}
	h1 := s.hash()
	if h1 == "" || h1 != s.hash() {
		t.Fatalf("hash not stable: %q", h1)
	}
	changed := s
	changed.Awg.MTU = 1300
	if changed.hash() == h1 {
		t.Error("hash should change when params change")
	}
	s.PlatformRef = "pline-9"

	fp := PlatformSpecFingerprint([]PlatformEgress{s})
	if fp == PlatformSpecFingerprint(nil) {
		t.Error("fingerprint should differ between empty and non-empty sets")
	}
}

// TestAwgParamsFlexIntDecode locks in that H1–H4 accept both the platform's
// numeric contract ({"h1":1}) and the web UI's string/empty inputs, while a
// genuinely non-numeric value still fails instead of silently corrupting state.
func TestAwgParamsFlexIntDecode(t *testing.T) {
	raw := `{"jc":4,"h1":1,"h2":"2","h3":"","h4":null}`
	var a AwgParams
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		t.Fatalf("decode mixed number/string/empty obfuscation: %v", err)
	}
	if a.H1 != 1 || a.H2 != 2 || a.H3 != 0 || a.H4 != 0 {
		t.Errorf("unexpected: h1=%d h2=%d h3=%d h4=%d", a.H1, a.H2, a.H3, a.H4)
	}
	if err := json.Unmarshal([]byte(`{"h1":"not-a-number"}`), &AwgParams{}); err == nil {
		t.Error("non-numeric h1 should fail decode")
	}
	// Marshal must keep emitting a string so the web UI edit flow (.trim())
	// and existing persisted tunnels.json stay compatible.
	out, err := json.Marshal(a)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(out), `"h1":"1"`) || !strings.Contains(string(out), `"h2":"2"`) {
		t.Errorf("marshal should emit h1/h2 as strings, got %s", out)
	}
}
