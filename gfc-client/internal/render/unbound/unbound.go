package unbound

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
	"github.com/278946647/sip-proxy/gfc-client/internal/platform"
	"github.com/278946647/sip-proxy/gfc-client/internal/proxymode"
	"github.com/278946647/sip-proxy/gfc-client/internal/transparent"
)

type Renderer struct {
	cfg *config.Config
}

func NewRenderer(cfg *config.Config) *Renderer {
	return &Renderer{cfg: cfg}
}

type DNSUpstream struct {
	// Domestic/Intl 主备：国内明文 53，国际经隧道到转发节点。
	Domestic          string
	DomesticSecondary string
	Intl              string
	IntlSecondary     string
	Mode              string // doh | plain（仅用于展示/诊断，实际解析在节点）
}

// payloadString 读取 payload 字段：JSON null / 缺失 / 非字符串占位符都视为空串，
// 避免渲染出 "<nil>" 之类非法上游地址。
func payloadString(v any) string {
	if v == nil {
		return ""
	}
	var s string
	if str, ok := v.(string); ok {
		s = strings.TrimSpace(str)
	} else {
		s = strings.TrimSpace(fmt.Sprint(v))
	}
	if s == "<nil>" || s == "null" {
		return ""
	}
	return s
}

// loadLocalDNSOverride 读取本机 DNS 覆盖：国内 DNS 只在盒子本地生效，
// 平台 bundle 刷新后仍需保留，因此渲染时以该文件为准。
func loadLocalDNSOverride(cfg *config.Config) (DNSUpstream, bool) {
	if cfg == nil {
		return DNSUpstream{}, false
	}
	path := filepath.Join(filepath.Dir(cfg.Paths.UnboundConfig), "dns_local.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return DNSUpstream{}, false
	}
	var data map[string]any
	if json.Unmarshal(raw, &data) != nil {
		return DNSUpstream{}, false
	}
	return DNSUpstream{
		Domestic:          payloadString(data["domestic"]),
		DomesticSecondary: payloadString(data["domesticSecondary"]),
	}, true
}

func upstreamFromPayload(payload map[string]any) DNSUpstream {
	up := DNSUpstream{
		Domestic:          "223.5.5.5",
		DomesticSecondary: "119.29.29.29",
		Intl:              "1.1.1.1",
		Mode:              "doh",
	}
	if payload == nil {
		return up
	}
	dns, _ := payload["dns"].(map[string]any)
	if dns == nil {
		return up
	}
	if v := payloadString(dns["domesticServer"]); v != "" {
		up.Domestic = v
	}
	if v := payloadString(dns["domesticServerSecondary"]); v != "" {
		up.DomesticSecondary = v
	}
	if v := payloadString(dns["intlServer"]); v != "" {
		up.Intl = v
	}
	if v := payloadString(dns["intlServerSecondary"]); v != "" {
		up.IntlSecondary = v
	}
	if v := strings.ToLower(payloadString(dns["intlMode"])); v == "plain" || v == "doh" {
		up.Mode = v
	}
	return up
}

func (r *Renderer) bundleDir() string {
	return filepath.Join(r.cfg.Paths.Root, "share", "unbound")
}

func (r *Renderer) EnsureTree() error {
	bundle := r.bundleDir()
	if st, err := os.Stat(bundle); err != nil || !st.IsDir() {
		return fmt.Errorf("bundled unbound config missing at %s", bundle)
	}
	dirs := []string{
		r.cfg.Paths.UnboundConfD,
		filepath.Dir(r.cfg.Paths.UnboundConfig),
		"/var/lib/unbound",
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	if err := EnsureTrustAnchorLayout(); err != nil {
		return err
	}
	// Bundle-managed: safe to re-sync from share on every Render.
	syncAlways := map[string]string{
		filepath.Join(bundle, "domains-insecure.conf"): r.cfg.Paths.UnboundDomainsInsecure,
	}
	// ADR-0008: 运行期在线更新的覆盖层（$GFC_ETC/rules/cn.unbound.conf）优先；
	// 覆盖层不存在才用捆绑默认。否则每次 Render 都会把在线更新打回旧数据。
	cnSrc := filepath.Join(bundle, "conf.d", "cn.unbound.conf")
	if override := filepath.Join(r.cfg.Paths.RulesOverrideDir, "cn.unbound.conf"); r.cfg.Paths.RulesOverrideDir != "" {
		if st, err := os.Stat(override); err == nil && st.Size() > 0 {
			cnSrc = override
		}
	}
	syncAlways[cnSrc] = filepath.Join(r.cfg.Paths.UnboundConfD, "cn.unbound.conf")
	for src, dst := range syncAlways {
		if err := copyIfChanged(src, dst); err != nil {
			return err
		}
	}
	// Operator-managed snippets: create once from bundle; never overwrite on ReloadDNS.
	operatorOnce := map[string]string{
		filepath.Join(bundle, "conf.d", "gfc-domestic-forward.conf"): filepath.Join(
			r.cfg.Paths.UnboundConfD, "gfc-domestic-forward.conf",
		),
		filepath.Join(bundle, "local.d", "gfc-block.conf"): filepath.Join(
			filepath.Dir(r.cfg.Paths.UnboundConfig), "local.d", "gfc-block.conf",
		),
		filepath.Join(bundle, "local.d", "gfc-static.conf"): filepath.Join(
			filepath.Dir(r.cfg.Paths.UnboundConfig), "local.d", "gfc-static.conf",
		),
	}
	for src, dst := range operatorOnce {
		if err := copyIfMissing(src, dst); err != nil {
			return err
		}
	}
	return r.writeBypassACL()
}

func (r *Renderer) Render(payload map[string]any) error {
	if err := r.EnsureTree(); err != nil {
		return err
	}
	up := upstreamFromPayload(payload)
	if ov, ok := loadLocalDNSOverride(r.cfg); ok {
		if ov.Domestic != "" {
			up.Domestic = ov.Domestic
		}
		if ov.DomesticSecondary != "" {
			up.DomesticSecondary = ov.DomesticSecondary
		}
	}
	if err := r.patchDomesticInclude(up); err != nil {
		return err
	}
	transport := payloadTransport(payload)
	tmplPath := filepath.Join(r.bundleDir(), "unbound.conf.template")
	raw, err := os.ReadFile(tmplPath)
	if err != nil {
		return err
	}
	text := string(raw)
	text = strings.NewReplacer(
		"223.5.5.5", up.Domestic,
		"119.29.29.29", up.DomesticSecondary,
	).Replace(text)
	text = patchDefaultForwardZone(text, up, transport)
	if platform.IsOpenWrt() {
		text = patchOpenWrtPaths(text)
		text = patchOpenWrtDNSListener(text)
	}
	text = applyTransparentOutgoing(text, r.cfg)
	if err := os.MkdirAll(filepath.Dir(r.cfg.Paths.UnboundConfig), 0o755); err != nil {
		return err
	}
	return os.WriteFile(r.cfg.Paths.UnboundConfig, []byte(text), 0o644)
}

// payloadTransport returns the box transport mode ("awg" | "reality" | "gre").
// Empty means unknown (direct render) and keeps the plaintext UDP default.
func payloadTransport(payload map[string]any) string {
	if payload == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(fmt.Sprint(payload["transport"])))
}


const bypassACLFile = "gfc-bypass-acl.conf"

func (r *Renderer) writeBypassACL() error {
	if r.cfg == nil {
		return nil
	}
	dest := filepath.Join(r.cfg.Paths.UnboundConfD, bypassACLFile)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	body := RenderExtraACL(extraACLHosts(r.cfg))
	if existing, err := os.ReadFile(dest); err == nil && string(existing) == body {
		return nil
	}
	return os.WriteFile(dest, []byte(body), 0o644)
}

func extraACLHosts(cfg *config.Config) []string {
	if cfg == nil {
		return nil
	}
	switch proxymode.LiveMode(cfg) {
	case proxymode.ModeBypass:
		return proxymode.LoadHosts(cfg)
	case proxymode.ModeTransparent:
		l := transparent.LoadLearned(cfg)
		return l.PublicACLHosts()
	default:
		return nil
	}
}

func bypassACLActive(cfg *config.Config) bool {
	return len(extraACLHosts(cfg)) > 0
}

// RenderBypassACL builds gfc-bypass-acl.conf. Hosts may be public IPs; never 0.0.0.0/0.
func RenderBypassACL(active bool, hosts []string) string {
	if !active {
		hosts = nil
	}
	return RenderExtraACL(hosts)
}

// RenderExtraACL is the include body for bypass customer_hosts or transparent
// public cable hosts. RFC1918 is allowed in server:; never 0.0.0.0/0.
func RenderExtraACL(hosts []string) string {
	var b strings.Builder
	b.WriteString("# Generated by GFC — do not edit\n")
	b.WriteString("# Extra ACL: bypass customer_hosts or transparent learned CE. Never 0.0.0.0/0.\n")
	for _, host := range hosts {
		host = strings.TrimSpace(host)
		if host == "" {
			continue
		}
		net := host
		if !strings.Contains(host, "/") {
			net = host + "/32"
		}
		if net == "0.0.0.0/0" {
			continue
		}
		b.WriteString("    access-control: " + net + " allow\n")
	}
	return b.String()
}

func applyTransparentOutgoing(text string, cfg *config.Config) string {
	const marker = "outgoing-interface:"
	const line = "    outgoing-interface: 172.31.253.1"
	// Spec is dummy bind. On veth gfc-ce this SO_BINDTOs the pair and
	// unbound cannot reach CN/DoT upstreams.
	useHitch := proxymode.LiveMode(cfg) == proxymode.ModeTransparent && !transVethPresent()
	if !useHitch {
		if !strings.Contains(text, marker) {
			return text
		}
		lines := strings.Split(text, "\n")
		out := make([]string, 0, len(lines))
		for _, l := range lines {
			if strings.Contains(l, marker) {
				continue
			}
			out = append(out, l)
		}
		return strings.Join(out, "\n")
	}
	if strings.Contains(text, marker) {
		return text
	}
	return strings.Replace(text, "    prefer-ip4: yes", "    prefer-ip4: yes\n"+line, 1)
}

func transVethPresent() bool {
	_, errCE := os.Stat("/sys/class/net/gfc-ce")
	_, errFwd := os.Stat("/sys/class/net/gfc-ce-fwd")
	return errCE == nil && errFwd == nil
}

// patchDomesticInclude rewrites 国内 DNS 主备 in the bundled CN domain list.
// Render 每次都会从 bundle 覆盖 cn.unbound.conf，因此这里同步改写其
// forward-addr（223.5.5.5 / 119.29.29.29 是占位符）。
func (r *Renderer) patchDomesticInclude(up DNSUpstream) error {
	if r.cfg == nil {
		return nil
	}
	dest := filepath.Join(r.cfg.Paths.UnboundConfD, "cn.unbound.conf")
	raw, err := os.ReadFile(dest)
	if err != nil {
		return nil
	}
	patched := strings.NewReplacer(
		"223.5.5.5", up.Domestic,
		"119.29.29.29", up.DomesticSecondary,
	).Replace(string(raw))
	if patched == string(raw) {
		return nil
	}
	return os.WriteFile(dest, []byte(patched), 0o644)
}

// patchDefaultForwardZone rewrites the default "." forward-zone.
//
// 传输模式决定 DNS 走向：
//   - awg / gre：隧道承载 UDP，保持明文 UDP 53；
//   - reality(VLESS)：VLESS 不承载 UDP，改为明文 TCP 53（forward-tcp-upstream）。
//
// 加密只在盒子→节点这一段存在（节点 sing-box hijack-dns 终结），因此这里
// 不再使用 DoT 853，避免 TLS 无法复用隧道且部分网络阻断 853。
func patchDefaultForwardZone(text string, up DNSUpstream, transport string) string {
	intlServer := strings.TrimSpace(up.Intl)
	if intlServer == "" || intlServer == "<nil>" {
		intlServer = "1.1.1.1"
	}
	addrs := []string{intlServer}
	if secondary := strings.TrimSpace(up.IntlSecondary); secondary != "" && secondary != "<nil>" {
		addrs = append(addrs, secondary)
	} else if intlServer == "1.1.1.1" {
		addrs = append(addrs, "1.0.0.1")
	}

	lines := strings.Split(text, "\n")
	start := -1
	for i, line := range lines {
		if strings.TrimSpace(line) != "forward-zone:" {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			trimmed := strings.TrimSpace(lines[j])
			if trimmed == "" {
				continue
			}
			if strings.HasPrefix(trimmed, `name: "."`) {
				start = i
			}
			break
		}
		if start >= 0 {
			break
		}
	}
	if start < 0 {
		return text
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed != "" && !strings.HasPrefix(lines[i], " ") && !strings.HasPrefix(lines[i], "\t") {
			end = i
			break
		}
	}

	block := []string{
		"forward-zone:",
		`    name: "."`,
		"    forward-tls-upstream: no",
	}
	if transport == "reality" || transport == "vless" {
		block = append(block, "    forward-tcp-upstream: yes")
	}
	block = append(block, "    forward-first: no")
	for _, addr := range addrs {
		block = append(block, "    forward-addr: "+addr)
	}
	block = append(block, "")

	out := make([]string, 0, len(lines)-end+start+len(block))
	out = append(out, lines[:start]...)
	out = append(out, block...)
	out = append(out, lines[end:]...)
	return strings.Join(out, "\n")
}

func patchOpenWrtDNSListener(text string) string {
	text = strings.Replace(text, "    interface: 0.0.0.0\n", "    interface: 127.0.0.1\n", 1)
	return strings.Replace(text, "    port: 53\n", "    port: 5353\n", 1)
}

func patchOpenWrtPaths(text string) string {
	caCandidates := []string{
		"/etc/ssl/certs/ca-certificates.crt",
		"/etc/ssl/cert.pem",
		"/etc/ssl/cacert.pem",
	}
	for _, ca := range caCandidates {
		if _, err := os.Stat(ca); err == nil {
			text = strings.ReplaceAll(text,
				`tls-cert-bundle: "/etc/ssl/certs/ca-certificates.crt"`,
				fmt.Sprintf(`tls-cert-bundle: "%s"`, ca),
			)
			break
		}
	}
	// ImmortalWrt unbound-checkconf validates paths inside default chroot
	// (/var/lib/unbound). Never point auto-trust-anchor at /etc/unbound/root.key.
	if !strings.Contains(text, "\n    chroot:") {
		text = strings.Replace(text, "server:\n", "server:\n    chroot: \"\"\n", 1)
	}
	return text
}

const (
	defaultTrustAnchorPath = "/var/lib/unbound/root.key"
	opkgTrustAnchorPath    = "/etc/unbound/root.key"
	chrootAnchorDir        = "/var/lib/unbound/etc/unbound"
)

// EnsureTrustAnchorLayout prepares DNSSEC anchor files for unbound-checkconf on OpenWrt.
func EnsureTrustAnchorLayout() error {
	return ensureTrustAnchorLayoutAt("/var/lib/unbound", defaultTrustAnchorPath, chrootAnchorDir)
}

func ensureTrustAnchorLayoutAt(baseDir, anchorPath, chrootEtcDir string) error {
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(chrootEtcDir, 0o755); err != nil {
		return err
	}
	chrootAnchor := filepath.Join(chrootEtcDir, "root.key")
	if st, err := os.Stat(anchorPath); err != nil || st.Size() == 0 {
		if data, readErr := os.ReadFile(opkgTrustAnchorPath); readErr == nil && len(data) > 0 {
			if writeErr := os.WriteFile(anchorPath, data, 0o644); writeErr != nil {
				return writeErr
			}
		} else if f, createErr := os.OpenFile(anchorPath, os.O_CREATE|os.O_WRONLY, 0o644); createErr == nil {
			_ = f.Close()
		} else if createErr != nil {
			return createErr
		}
	}
	anchorData, err := os.ReadFile(anchorPath)
	if err != nil {
		return err
	}
	if len(anchorData) == 0 {
		if f, createErr := os.OpenFile(anchorPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644); createErr == nil {
			_ = f.Close()
		}
	}
	if existing, readErr := os.ReadFile(chrootAnchor); readErr != nil || len(existing) == 0 {
		data, _ := os.ReadFile(anchorPath)
		if len(data) == 0 {
			data = []byte{}
		}
		if writeErr := os.WriteFile(chrootAnchor, data, 0o644); writeErr != nil {
			return writeErr
		}
	}
	return nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func copyIfChanged(src, dst string) error {
	in, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if existing, err := os.ReadFile(dst); err == nil && string(existing) == string(in) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, in, 0o644)
}

// copyIfMissing installs a bundle default only when the destination does not exist.
// Used for operator-edited unbound snippets so ReloadDNS cannot wipe them.
func copyIfMissing(src, dst string) error {
	if _, err := os.Stat(dst); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	in, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, in, 0o644)
}

func BinaryInstalled() bool {
	return findBinary("unbound-checkconf") != "" || findBinary("unbound") != ""
}

func CheckConfig(path string) error {
	if platform.IsOpenWrt() {
		if err := EnsureTrustAnchorLayout(); err != nil {
			return fmt.Errorf("trust anchor layout: %w", err)
		}
	}
	bin := findBinary("unbound-checkconf")
	if bin == "" {
		bin = findBinary("unbound")
	}
	if bin == "" {
		// ImmortalWrt install may render configs before opkg installs unbound.
		if platform.IsOpenWrt() || os.Getenv("GFC_SKIP_UNBOUND_CHECK") == "1" {
			return nil
		}
		return fmt.Errorf("unbound-checkconf binary not found (install unbound package)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if strings.HasSuffix(filepath.Base(bin), "unbound-checkconf") {
		cmd = exec.CommandContext(ctx, bin, path)
	} else {
		cmd = exec.CommandContext(ctx, bin, "-c", path, "-d")
	}
	out, err := cmd.CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err == nil {
		return nil
	}
	if s != "" {
		return fmt.Errorf("%s", s)
	}
	return fmt.Errorf("unbound config check failed (%v)", err)
}

func findBinary(name string) string {
	for _, p := range []string{
		"/usr/sbin/" + name,
		"/usr/bin/" + name,
		"/sbin/" + name,
		"/bin/" + name,
		"/usr/local/sbin/" + name,
	} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	p, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return p
}

// FlushCache clears resolver message/RRset caches after proxy re-enable.
func FlushCache(confPath string) string {
	if confPath == "" {
		confPath = "/etc/unbound/unbound.conf"
	}
	bin := findBinary("unbound-control")
	if bin == "" {
		return ""
	}
	specs := [][]string{
		{bin, "-c", confPath, "flush"},
		{bin, "flush"},
	}
	for _, args := range specs {
		cmd := exec.Command(args[0], args[1:]...)
		if out, err := cmd.CombinedOutput(); err == nil {
			line := strings.TrimSpace(string(out))
			if line == "" {
				return "unbound cache flushed"
			}
			return line
		}
	}
	return ""
}
