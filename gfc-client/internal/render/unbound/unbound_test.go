package unbound

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
)

func TestPatchOpenWrtPathsTrustAnchorAndChroot(t *testing.T) {
	text := `server:
    auto-trust-anchor-file: "/var/lib/unbound/root.key"
    tls-cert-bundle: "/etc/ssl/certs/ca-certificates.crt"
`
	out := patchOpenWrtPaths(text)
	if strings.Contains(out, `auto-trust-anchor-file: "/etc/unbound/root.key"`) {
		t.Fatalf("must not patch anchor to /etc/unbound/root.key:\n%s", out)
	}
	if !strings.Contains(out, `auto-trust-anchor-file: "/var/lib/unbound/root.key"`) {
		t.Fatalf("anchor path missing:\n%s", out)
	}
	if !strings.Contains(out, `chroot: ""`) {
		t.Fatalf("chroot disable missing:\n%s", out)
	}
}

func TestPatchOpenWrtDNSListener(t *testing.T) {
	text := "server:\n    interface: 0.0.0.0\n    port: 53\n"
	out := patchOpenWrtDNSListener(text)
	if !strings.Contains(out, "interface: 127.0.0.1") || !strings.Contains(out, "port: 5353") {
		t.Fatalf("OpenWrt listener not patched:\n%s", out)
	}
	if strings.Contains(out, "interface: 0.0.0.0") || strings.Contains(out, "port: 53\n") {
		t.Fatalf("old listener remains:\n%s", out)
	}
}

func TestPatchDefaultForwardZoneTransport(t *testing.T) {
	const tmpl = `server:
    port: 53

forward-zone:
    name: "."
    forward-tls-upstream: no
    forward-first: no
    forward-addr: 1.1.1.1
    forward-addr: 1.0.0.1
`

	awg := patchDefaultForwardZone(tmpl, DNSUpstream{Intl: "1.1.1.1"}, "awg")
	if strings.Contains(awg, "forward-tcp-upstream") {
		t.Fatalf("awg must keep UDP forwarding:\n%s", awg)
	}
	if !strings.Contains(awg, "forward-addr: 1.1.1.1") || !strings.Contains(awg, "forward-addr: 1.0.0.1") {
		t.Fatalf("default upstreams missing:\n%s", awg)
	}

	vless := patchDefaultForwardZone(tmpl, DNSUpstream{Intl: "1.1.1.1"}, "reality")
	if !strings.Contains(vless, "forward-tcp-upstream: yes") {
		t.Fatalf("vless must forward over TCP:\n%s", vless)
	}
	if strings.Contains(vless, "@853") {
		t.Fatalf("must not emit DoT 853:\n%s", vless)
	}

	custom := patchDefaultForwardZone(tmpl, DNSUpstream{Intl: "9.9.9.9"}, "reality")
	if !strings.Contains(custom, "forward-addr: 9.9.9.9") {
		t.Fatalf("custom intl upstream missing:\n%s", custom)
	}
	if strings.Contains(custom, "forward-addr: 1.0.0.1") {
		t.Fatalf("secondary cloudflare upstream should be dropped for custom server:\n%s", custom)
	}

	dual := patchDefaultForwardZone(
		tmpl,
		DNSUpstream{Intl: "203.0.113.1", IntlSecondary: "203.0.113.2"},
		"awg",
	)
	if !strings.Contains(dual, "forward-addr: 203.0.113.1") ||
		!strings.Contains(dual, "forward-addr: 203.0.113.2") {
		t.Fatalf("primary+secondary upstreams missing:\n%s", dual)
	}
	if strings.Contains(dual, "forward-addr: 1.0.0.1") {
		t.Fatalf("explicit secondary must replace the cloudflare default:\n%s", dual)
	}
}

func TestUpstreamFromPayloadPrimarySecondary(t *testing.T) {
	up := upstreamFromPayload(map[string]any{
		"dns": map[string]any{
			"domesticServer":          "180.76.76.76",
			"domesticServerSecondary": "114.114.114.114",
			"intlServer":              "203.0.113.1",
			"intlServerSecondary":     "203.0.113.2",
			"intlMode":                "plain",
		},
	})
	if up.Domestic != "180.76.76.76" || up.DomesticSecondary != "114.114.114.114" {
		t.Fatalf("domestic primary/secondary not parsed: %+v", up)
	}
	if up.Intl != "203.0.113.1" || up.IntlSecondary != "203.0.113.2" || up.Mode != "plain" {
		t.Fatalf("intl primary/secondary/mode not parsed: %+v", up)
	}

	defaults := upstreamFromPayload(nil)
	if defaults.Domestic != "223.5.5.5" || defaults.DomesticSecondary != "119.29.29.29" ||
		defaults.Intl != "1.1.1.1" || defaults.Mode != "doh" {
		t.Fatalf("defaults wrong: %+v", defaults)
	}
}

// 国内 DNS 只在盒子本地生效：bundle 被平台刷新后仍以 dns_local.json 为准。
func TestLocalDNSOverrideBeatsPayload(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{Paths: config.Paths{UnboundConfig: filepath.Join(dir, "unbound.conf")}}
	if err := os.WriteFile(
		filepath.Join(dir, "dns_local.json"),
		[]byte(`{"domestic":"180.76.76.76","domesticSecondary":"114.114.114.114"}`),
		0o644,
	); err != nil {
		t.Fatalf("write override: %v", err)
	}
	up, ok := loadLocalDNSOverride(cfg)
	if !ok || up.Domestic != "180.76.76.76" || up.DomesticSecondary != "114.114.114.114" {
		t.Fatalf("override not loaded: %+v ok=%v", up, ok)
	}
	if _, ok := loadLocalDNSOverride(&config.Config{}); ok {
		t.Fatal("empty cfg must not report override")
	}
}

// JSON null 字段（平台未配置备 DNS）必须视为空串，不能渲染出 <nil>。
func TestUpstreamFromPayloadNullFields(t *testing.T) {
	up := upstreamFromPayload(map[string]any{
		"dns": map[string]any{
			"intlServer":              "1.1.1.1",
			"intlServerSecondary":     nil,
			"domesticServerSecondary": nil,
		},
	})
	if up.IntlSecondary != "" {
		t.Fatalf("nil secondary should be empty, got %q", up.IntlSecondary)
	}
	if up.DomesticSecondary != "119.29.29.29" {
		t.Fatalf("nil domestic secondary should keep default, got %q", up.DomesticSecondary)
	}
	out := patchDefaultForwardZone(
		"forward-zone:\n    name: \".\"\n    forward-tls-upstream: no\n",
		up,
		"awg",
	)
	if strings.Contains(out, "<nil>") {
		t.Fatalf("rendered <nil> upstream:\n%s", out)
	}
}

func TestCopyIfMissing(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.conf")
	dst := filepath.Join(dir, "dst.conf")
	if err := os.WriteFile(src, []byte("from-bundle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := copyIfMissing(src, dst); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("operator-edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := copyIfMissing(src, dst); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dst)
	if string(got) != "operator-edit\n" {
		t.Fatalf("operator file overwritten: %q", got)
	}
}

func TestRenderBypassACLPublicHost(t *testing.T) {
	got := RenderBypassACL(true, []string{"103.78.41.18", "10.20.30.0/24"})
	if !strings.Contains(got, "access-control: 103.78.41.18/32 allow") {
		t.Fatalf("missing public host ACL:\n%s", got)
	}
	if !strings.Contains(got, "access-control: 10.20.30.0/24 allow") {
		t.Fatalf("missing cidr ACL:\n%s", got)
	}
	if strings.Contains(got, "access-control: 0.0.0.0/0") {
		t.Fatal("must not allow all")
	}
	inactive := RenderBypassACL(false, []string{"103.78.41.18"})
	if strings.Contains(inactive, "allow") {
		t.Fatalf("gateway ACL must not allow hosts:\n%s", inactive)
	}
}

func TestRenderExtraACLLearnedCE(t *testing.T) {
	got := RenderExtraACL([]string{"203.0.113.10"})
	if !strings.Contains(got, "access-control: 203.0.113.10/32 allow") {
		t.Fatalf("missing CE ACL:\n%s", got)
	}
	if strings.Contains(got, "access-control: 0.0.0.0/0") {
		t.Fatal("must not allow all")
	}
}

func TestRenderExtraACLEmptyPrivateTransparent(t *testing.T) {
	got := RenderExtraACL(nil)
	if strings.Contains(got, "allow") {
		t.Fatalf("private interconnect uses server RFC1918, extra file must stay empty:\n%s", got)
	}
}
