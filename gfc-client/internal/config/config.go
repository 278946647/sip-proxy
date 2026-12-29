package config

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

// Version 由构建时注入（gfc-client/Makefile / pack-runtime.sh 通过
// -ldflags "-X .../internal/config.Version=$(GFC_VERSION)"），权威值在仓库根的
// gfc-client/VERSION 文件。这里的默认值只用于 go run / 单元测试等未注入的场景，
// 发版时随 VERSION 同步更新作为兜底，避免非注入构建路径错报旧版本。
var Version = "2.3.3"

const (
	// Canonical layout (ADR-0001 D6): all GFC-owned files live under /gfc-client.
	//   app  — package-owned assets (deploy/, share/, VERSION), replaced on upgrade
	//   data — device-persistent state (gfc.env, rendered configs, lib/state, sqlite)
	//   log  — symlink to /tmp/gfc-log by default (persistence switch added Phase 3)
	// Backward-compat symlinks (kept 2 major versions):
	//   /usr/lib/gfc-client -> /gfc-client/app ; /etc/gfc-client -> /gfc-client/data
	DefaultRoot = "/gfc-client/app"
	DefaultEtc  = "/gfc-client/data"
	DefaultLib  = "/var/lib/gfc-client"
	// DefaultLibOpenWrt is overlay-persistent. On ImmortalWrt /var → /tmp (tmpfs).
	DefaultLibOpenWrt = "/gfc-client/data/lib"
	DefaultLog        = "/gfc-client/log"
	DefaultAPIPort   = 8787
	DefaultWebPort   = 8080
	DefaultFlashPort = 80
	DefaultDNSPort   = 53
	DefaultUnboundUID = 65353
	TunInterface     = "gfctun"

	BackupGenerations = 5

	ServiceNetwork = "gfc-network.service"
	ServiceAgent   = "gfc-agent.service"
	ServiceWeb     = "gfc-web.service"
	ServiceUnbound = "gfc-unbound.service"
	ServiceSingbox = "gfc-sing-box.service"
	ServiceRouting = "gfc-routing.service"
	ServiceDnsmasq = "dnsmasq.service"

	// Deprecated aliases kept for deploy script compatibility during migration.
	ServiceMosDNS = ServiceUnbound
	DefaultMosDNS = DefaultDNSPort
)

type Paths struct {
	Root            string
	Etc             string
	Lib             string
	Log             string
	EnvFile         string
	ActivationFile  string
	PlatformFile    string
	ConfigBundle    string
	StateFile       string
	StatusFile      string
	DBFile          string
	RulesDir        string
	DNSListsDir     string
	SingboxConfig          string
	UnboundConfig          string
	UnboundDomainsInsecure string
	UnboundConfD           string
	// Deprecated — use Unbound* paths.
	MosdnsConfig  string
	EasyMosdnsDir string
	DataplaneMode   string
	RoutingModeFile string
	PolicySelFile   string
	NFTBoot         string
	NFTDNS          string
	DnsmasqConf     string
	BackupsDir      string
	WebRoot         string
	// Phase 2 — object store + auth
	ObjectsDir      string
	ObjectsFile     string // objects.json (addresses + groups + apps combined)
	AdminFile       string // admin.json (admin password hash)
	JWTSecretFile   string // .jwt-secret (32-byte signing key)
	// 国际出站主备切换（ADR-0002）
	EgressFile       string // egress.json — 期望出站（awg/vless）
	EgressEventsFile string // egress-events.json — 切换审计
	// ADR-0008 CN 规则数据覆盖层：运行期在线更新落盘于此（OTA 后保留），
	// 优先级高于捆绑默认 $Root/share/rules 与 $Root/share/unbound/conf.d。
	RulesOverrideDir string // /gfc-client/data/rules
}

type Config struct {
	Paths       Paths
	DeviceName  string
	ProxyMode   string
	PollSeconds     int
	PollSecondsFast int
	ConnectivityProbeEnabled     bool
	ConnectivityProbeIntervalSec int
	APIPort     int
	WebPort     int
	FlashPort   int
	AdminToken  string
	LanIface    string
	WanIface    string
	LanAddress  string
	LanCIDR     string
	PolicyTable int    // GFC_POLICY_TABLE
	PolicyMark  string // GFC_POLICY_MARK
	TunIface    string // GFC_TUN_INTERFACE（sing-box TUN，承载 vless）
	AwgIface    string // GFC_AWG_INTERFACE（awg 隧道）
}

func Load() *Config {
	envFile := env("GFC_ENV_FILE", filepath.Join(env("GFC_ETC", DefaultEtc), "gfc.env"))
	loadEnvFile(envFile)
	applyTimezone()

	etc := env("GFC_ETC", DefaultEtc)
	root := env("GFC_ROOT", DefaultRoot)
	lib := ResolveLib()
	logDir := env("GFC_LOG_DIR", DefaultLog)
	envFile = env("GFC_ENV_FILE", filepath.Join(etc, "gfc.env"))

	paths := Paths{
		Root:            root,
		Etc:             etc,
		Lib:             lib,
		Log:             logDir,
		EnvFile:         envFile,
		ActivationFile:  filepath.Join(etc, "activation.b32"),
		PlatformFile:    filepath.Join(etc, "platform.b32"),
		ConfigBundle:    filepath.Join(lib, "state", "config_bundle.json"),
		StateFile:       filepath.Join(lib, "state", "client_state.json"),
		StatusFile:      filepath.Join(lib, "status.json"),
		DBFile:          filepath.Join(lib, "gfc-client.db"),
		RulesDir:        filepath.Join(lib, "rules"),
		DNSListsDir:     filepath.Join(lib, "dns-lists"),
		SingboxConfig:          filepath.Join(etc, "sing-box.json"),
		UnboundConfig:          "/etc/unbound/unbound.conf",
		UnboundDomainsInsecure: "/etc/unbound/domains-insecure.conf",
		UnboundConfD:           "/etc/unbound/conf.d",
		MosdnsConfig:           "/etc/unbound/unbound.conf",
		EasyMosdnsDir:          "/etc/unbound",
		DataplaneMode:   filepath.Join(etc, "dataplane-mode.json"),
		RoutingModeFile: filepath.Join(etc, "routing-mode.json"),
		PolicySelFile:   filepath.Join(etc, "policy", "selector.json"),
		NFTBoot:         filepath.Join(etc, "nftables.conf"),
		NFTDNS:          filepath.Join(etc, "nftables-dns.conf"),
		DnsmasqConf:     filepath.Join(etc, "dnsmasq.conf"),
		BackupsDir:      filepath.Join(lib, "backups"),
		WebRoot:         filepath.Join(root, "web"),
		ObjectsDir:      filepath.Join(etc, "objects"),
		ObjectsFile:     filepath.Join(etc, "objects", "objects.json"),
		AdminFile:       filepath.Join(etc, "admin.json"),
		JWTSecretFile:   filepath.Join(etc, ".jwt-secret"),
		EgressFile:       filepath.Join(etc, "egress.json"),
		EgressEventsFile: filepath.Join(etc, "egress-events.json"),
		RulesOverrideDir: filepath.Join(etc, "rules"),
	}

	return &Config{
		Paths:       paths,
		DeviceName:  env("DEVICE_NAME", hostname()),
		ProxyMode:   env("GFC_PROXY_MODE", "gateway"),
		PollSeconds:     envInt("POLL_SECONDS", 3),
		PollSecondsFast: envInt("POLL_SECONDS_FAST", 2),
		ConnectivityProbeEnabled:     envBool("CONNECTIVITY_PROBE_ENABLE", true),
		ConnectivityProbeIntervalSec: envInt("CONNECTIVITY_PROBE_INTERVAL", 30),
		APIPort:     envInt("GFC_API_PORT", DefaultAPIPort),
		WebPort:     envInt("GFC_CLIENT_WEB_PORT", DefaultWebPort),
		FlashPort:   envInt("GFC_CLIENT_FLASH_PORT", DefaultFlashPort),
		AdminToken:  env("GFC_ADMIN_TOKEN", ""),
		LanIface:    env("GFC_LAN_IFACE", ""),
		WanIface:    env("GFC_WAN_IFACE", ""),
		LanAddress:  env("GFC_LAN_ADDRESS", "192.168.68.1"),
		LanCIDR:     env("GFC_LAN_CIDR", "192.168.68.0/24"),
		PolicyTable: envInt("GFC_POLICY_TABLE", 2022),
		PolicyMark:  env("GFC_POLICY_MARK", "0x2023"),
		TunIface:    env("GFC_TUN_INTERFACE", "gfctun"),
		AwgIface:    env("GFC_AWG_INTERFACE", "awg0"),
	}
}

// ResolveLib returns the state directory. On OpenWrt/ImmortalWrt, /var is tmpfs
// (/var → /tmp), so bundle + client_state must live under /gfc-client/data/lib
// (overlay-persistent). Explicit GFC_LIB wins unless it is a known volatile/legacy
// default, in which case the canonical path is returned.
func ResolveLib() string {
	lib := strings.TrimSpace(os.Getenv("GFC_LIB"))
	if isOpenWrtHost() {
		if lib == "" || isLegacyVolatileLib(lib) {
			return DefaultLibOpenWrt
		}
		return lib
	}
	if lib == "" {
		return DefaultLib
	}
	return lib
}

func isOpenWrtHost() bool {
	p := strings.ToLower(strings.TrimSpace(os.Getenv("GFC_PLATFORM")))
	if p == "openwrt" || p == "immortalwrt" {
		return true
	}
	if _, err := os.Stat("/etc/openwrt_release"); err == nil {
		return true
	}
	return false
}

func isLegacyVolatileLib(lib string) bool {
	switch strings.TrimRight(filepath.ToSlash(lib), "/") {
	case DefaultLib, "/tmp/lib/gfc-client", "/etc/gfc-client/lib":
		return true
	}
	return false
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return strings.TrimSpace(v)
	}
	return def
}

func envInt(key string, def int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func envBool(key string, def bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	switch v {
	case "":
		return def
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	return def
}

func loadEnvFile(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		val := strings.TrimSpace(parts[1])
		if os.Getenv(key) == "" {
			_ = os.Setenv(key, val)
		}
	}
}

// applyTimezone 让 Go 进程按 GFC_TZ_NAME（IANA 名称，如 Asia/Shanghai）本地化时间。
// TZ 环境变量保留 POSIX 字符串（如 CST-8），供无 zoneinfo 的 busybox/logread 使用。
func applyTimezone() {
	name := strings.TrimSpace(os.Getenv("GFC_TZ_NAME"))
	if name == "" {
		return
	}
	if loc, err := time.LoadLocation(name); err == nil {
		time.Local = loc
	}
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil {
		return "gfc-client"
	}
	return h
}

func (c *Config) EnsureDirs() error {
	dirs := []string{
		c.Paths.Etc,
		c.Paths.Lib,
		filepath.Join(c.Paths.Lib, "state"),
		c.Paths.RulesDir,
		c.Paths.RulesOverrideDir,
		c.Paths.DNSListsDir,
		filepath.Join(c.Paths.Etc, "unbound"),
		filepath.Join(c.Paths.Etc, "policy"),
		filepath.Join(c.Paths.Etc, "policy-routing"),
		c.Paths.Log,
		c.Paths.BackupsDir,
		c.Paths.ObjectsDir,
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	c.migrateVolatileLib()
	return nil
}

func (c *Config) migrateVolatileLib() {
	dest := strings.TrimRight(filepath.ToSlash(c.Paths.Lib), "/")
	if dest == "" || dest == DefaultLib {
		return
	}
	for _, src := range []string{DefaultLib, "/tmp/lib/gfc-client"} {
		if strings.TrimRight(filepath.ToSlash(src), "/") == dest {
			continue
		}
		migrateLibTree(src, c.Paths.Lib)
	}
}

func migrateLibTree(src, dest string) {
	files := []string{
		filepath.Join("state", "config_bundle.json"),
		filepath.Join("state", "client_state.json"),
		filepath.Join("state", "ota-result.json"),
		"gfc-client.db",
		"status.json",
	}
	for _, rel := range files {
		copyFileIfMissing(filepath.Join(src, rel), filepath.Join(dest, rel))
	}
	copyDirIfEmpty(filepath.Join(src, "rules"), filepath.Join(dest, "rules"))
	copyDirIfEmpty(filepath.Join(src, "dns-lists"), filepath.Join(dest, "dns-lists"))
	copyDirIfEmpty(filepath.Join(src, "backups"), filepath.Join(dest, "backups"))
}

func copyFileIfMissing(src, dest string) {
	if _, err := os.Stat(dest); err == nil {
		return
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(dest), 0o755)
	mode := os.FileMode(0o600)
	if info, err := os.Stat(src); err == nil {
		mode = info.Mode()
	}
	_ = os.WriteFile(dest, data, mode)
}

func copyDirIfEmpty(src, dest string) {
	entries, err := os.ReadDir(src)
	if err != nil || len(entries) == 0 {
		return
	}
	if destEntries, err := os.ReadDir(dest); err == nil && len(destEntries) > 0 {
		return
	}
	_ = os.MkdirAll(dest, 0o755)
	for _, e := range entries {
		from := filepath.Join(src, e.Name())
		to := filepath.Join(dest, e.Name())
		if e.IsDir() {
			copyDirIfEmpty(from, to)
			continue
		}
		copyFileIfMissing(from, to)
	}
}

// ResolvedWanIface returns WAN interface from env or network-roles.json.
func (c *Config) ResolvedWanIface() string {
	if w := strings.TrimSpace(c.WanIface); w != "" {
		return w
	}
	path := filepath.Join(c.Paths.Etc, "network-roles.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var roles map[string]any
	if json.Unmarshal(data, &roles) != nil {
		return ""
	}
	if w, ok := roles["wan"].(string); ok {
		return strings.TrimSpace(w)
	}
	return ""
}
