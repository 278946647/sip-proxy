package reversessh

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
	"github.com/278946647/sip-proxy/gfc-client/internal/platform"
)

const (
	defaultPortBase   = 6001
	openWrtRunnerPath = "/gfc-client/app/reverse-ssh-run.sh"
	openWrtInitPath   = "/etc/init.d/gfc-reverse-ssh"
)

type Command struct {
	Enabled   bool
	Host      string
	Port      int
	User      string
	ExpiresAt string
	SSHPort   int
	HTTPPort  int
	WebPort   int
	Targets   []string
}

type Manager struct {
	cfg     *config.Config
	lastCmd string
}

func New(cfg *config.Config) *Manager {
	return &Manager{cfg: cfg}
}

func (m *Manager) EnsureKeypair() (string, error) {
	identity := filepath.Join(m.cfg.Paths.Etc, "reverse_ssh_id")
	pub := identity + ".pub"
	if _, err := os.Stat(identity); err == nil {
		data, err := os.ReadFile(pub)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(data)), nil
	}
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		return "", fmt.Errorf("ssh-keygen not installed")
	}
	_ = os.MkdirAll(filepath.Dir(identity), 0o755)
	cmd := exec.Command(
		"ssh-keygen", "-t", "ed25519", "-f", identity, "-N", "", "-C", "gfc-reverse",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("ssh-keygen: %s", strings.TrimSpace(string(out)))
	}
	_ = os.Chmod(identity, 0o600)
	data, err := os.ReadFile(pub)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func ParseCommand(raw map[string]any) *Command {
	if raw == nil {
		return nil
	}
	enabled, _ := raw["enabled"].(bool)
	host, _ := raw["host"].(string)
	user, _ := raw["user"].(string)
	expires, _ := raw["expires_at"].(string)
	port := 212
	if v, ok := raw["port"].(float64); ok {
		port = int(v)
	}
	cmd := &Command{
		Enabled:   enabled,
		Host:      strings.TrimSpace(host),
		User:      strings.TrimSpace(user),
		ExpiresAt: expires,
		Port:      port,
	}
	if ports, ok := raw["ports"].(map[string]any); ok {
		cmd.SSHPort = jsonInt(ports["ssh"])
		cmd.HTTPPort = jsonInt(ports["http"])
		cmd.WebPort = jsonInt(ports["web"])
	}
	if cmd.SSHPort <= 0 {
		cmd.SSHPort = jsonInt(raw["reverse_ssh_port"])
	}
	if cmd.HTTPPort <= 0 {
		cmd.HTTPPort = jsonInt(raw["reverse_http_port"])
	}
	if targets, ok := raw["targets"].([]any); ok {
		for _, t := range targets {
			cmd.Targets = append(cmd.Targets, fmt.Sprint(t))
		}
	}
	return cmd
}

func jsonInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	case string:
		i, _ := strconv.Atoi(strings.TrimSpace(n))
		return i
	default:
		return 0
	}
}

func (m *Manager) SyncCommand(cmd *Command) (bool, string) {
	if cmd == nil || !cmd.Enabled || cmd.Host == "" {
		return m.stopUnit()
	}
	if cmd.SSHPort <= 0 {
		return false, "missing reverse ssh port"
	}
	if _, err := m.EnsureKeypair(); err != nil {
		return false, err.Error()
	}
	user := cmd.User
	if user == "" {
		user = env("GFC_REVERSE_SSH_USER", "gfc-reverse")
	}
	fingerprint, _ := json.Marshal(cmd)
	next := string(fingerprint)
	if next == m.lastCmd {
		if m.isActive() {
			return true, fmt.Sprintf("reverse ssh active :%d", cmd.SSHPort)
		}
	}
	m.lastCmd = next
	if platform.IsOpenWrt() {
		return m.syncOpenWrt(cmd.Host, user, cmd.Port, cmd.SSHPort, cmd.HTTPPort, cmd.WebPort, cmd.Targets)
	}
	return m.syncSystemd(cmd.Host, user, cmd.Port, cmd.SSHPort, cmd.HTTPPort, cmd.WebPort, cmd.Targets)
}

func (m *Manager) isActive() bool {
	if autosshProcessRunning() {
		return true
	}
	if platform.IsOpenWrt() {
		if exec.Command(openWrtInitPath, "running").Run() == nil {
			return true
		}
		out, _ := exec.Command(openWrtInitPath, "status").CombinedOutput()
		return strings.Contains(strings.ToLower(string(out)), "running")
	}
	out, _ := exec.Command("systemctl", "is-active", "gfc-reverse-ssh.service").Output()
	return strings.TrimSpace(string(out)) == "active"
}

func autosshBin() (string, error) {
	for _, name := range []string{"autossh", "/usr/bin/autossh", "/usr/sbin/autossh"} {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("autossh not installed (opkg install autossh)")
}

func autosshProcessRunning() bool {
	out, err := exec.Command("pidof", "autossh").Output()
	return err == nil && strings.TrimSpace(string(out)) != ""
}

func ProcessRunning() bool {
	return autosshProcessRunning()
}

func (m *Manager) stopUnit() (bool, string) {
	m.lastCmd = ""
	identity := filepath.Join(m.cfg.Paths.Etc, "reverse_ssh_id")
	killTunnelClient(identity)
	if platform.IsOpenWrt() {
		_ = exec.Command(openWrtInitPath, "stop").Run()
		_ = exec.Command(openWrtInitPath, "disable").Run()
		return true, "reverse ssh disabled"
	}
	_ = exec.Command("systemctl", "stop", "gfc-reverse-ssh.service").Run()
	_ = exec.Command("systemctl", "disable", "gfc-reverse-ssh.service").Run()
	return true, "reverse ssh disabled"
}

// killTunnelClient 结束遗留的 ssh 子进程，主动断开对端会话；
// 否则平台侧旧的 sshd 会话会一直占住 127.0.0.1:60xx，导致新隧道 -R 绑定失败。
func killTunnelClient(identity string) {
	if strings.TrimSpace(identity) == "" {
		return
	}
	_ = exec.Command("pkill", "-f", identity).Run()
}

func (m *Manager) Status() map[string]any {
	active := "inactive"
	if m.isActive() {
		active = "active"
	}
	return map[string]any{
		"active": active,
		"host":   os.Getenv("GFC_REVERSE_SSH_HOST"),
	}
}

func (m *Manager) syncSystemd(host, user string, sshdPort, revSSH, revHTTP, revWeb int, targets []string) (bool, string) {
	bin, err := autosshBin()
	if err != nil {
		return false, err.Error()
	}
	unitPath := "/etc/systemd/system/gfc-reverse-ssh.service"
	identity := filepath.Join(m.cfg.Paths.Etc, "reverse_ssh_id")
	script := m.buildScript(bin, host, user, sshdPort, revSSH, revHTTP, revWeb, targets, identity)
	if err := os.WriteFile(unitPath, []byte(script), 0o644); err != nil {
		return false, err.Error()
	}
	_ = exec.Command("systemctl", "daemon-reload").Run()
	_ = exec.Command("systemctl", "enable", "gfc-reverse-ssh.service").Run()
	// 先断开旧 ssh 子进程，释放平台侧可能残留的 127.0.0.1:60xx 监听。
	killTunnelClient(identity)
	out, err := exec.Command("systemctl", "restart", "gfc-reverse-ssh.service").CombinedOutput()
	if err != nil {
		return false, strings.TrimSpace(string(out))
	}
	time.Sleep(2 * time.Second)
	if !m.isActive() {
		return false, "gfc-reverse-ssh service not running after restart"
	}
	return true, fmt.Sprintf("reverse ssh active :%d -> %s:%d", revSSH, host, sshdPort)
}

func sshForwardOpts() string {
	// Dropbear/busybox ssh on ImmortalWrt rejects ServerAliveCountMax.
	return "-o ServerAliveInterval=30 -o StrictHostKeyChecking=accept-new"
}

func (m *Manager) openWrtRunnerContent(
	bin, host, user string,
	sshdPort, revSSH, revHTTP, revWeb int,
	targets []string,
	identity string,
) string {
	localSSH := envInt("GFC_SSH_PORT", 212)
	remote := m.buildRemoteArgs(revSSH, revHTTP, revWeb, targets, localSSH)
	opts := sshForwardOpts()
	return fmt.Sprintf(`#!/bin/sh
set -eu
AUTOSSH_BIN=%q
IDENTITY=%q
[ -x "$AUTOSSH_BIN" ] || { echo "autossh missing: $AUTOSSH_BIN" >&2; exit 127; }
[ -f "$IDENTITY" ] || { echo "identity missing: $IDENTITY" >&2; exit 1; }
export AUTOSSH_GATETIME=0
exec "$AUTOSSH_BIN" -M 0 -N -p %d %s -i "$IDENTITY" %s %s@%s
`, bin, identity, sshdPort, opts, remote, user, host)
}

func (m *Manager) syncOpenWrt(host, user string, sshdPort, revSSH, revHTTP, revWeb int, targets []string) (bool, string) {
	bin, err := autosshBin()
	if err != nil {
		return false, err.Error()
	}
	identity := filepath.Join(m.cfg.Paths.Etc, "reverse_ssh_id")
	runner := m.openWrtRunnerContent(bin, host, user, sshdPort, revSSH, revHTTP, revWeb, targets, identity)
	if cur, err := os.ReadFile(openWrtRunnerPath); err == nil && string(cur) == runner && m.isActive() {
		return true, fmt.Sprintf("reverse ssh active :%d -> %s:%d", revSSH, host, sshdPort)
	}
	if err := m.writeOpenWrtRunner(runner); err != nil {
		return false, err.Error()
	}
	script := m.buildOpenWrtInit()
	if err := os.WriteFile(openWrtInitPath, []byte(script), 0o755); err != nil {
		return false, err.Error()
	}
	if msg := m.probeSSHAuth(bin, host, user, sshdPort, identity); msg != "" {
		return false, msg
	}
	_ = exec.Command(openWrtInitPath, "enable").Run()
	// 先断开旧 ssh 子进程，释放平台侧可能残留的 127.0.0.1:60xx 监听。
	killTunnelClient(identity)
	out, err := exec.Command(openWrtInitPath, "restart").CombinedOutput()
	if err != nil {
		return false, strings.TrimSpace(string(out))
	}
	time.Sleep(2 * time.Second)
	if m.isActive() {
		return true, fmt.Sprintf("reverse ssh active :%d -> %s:%d", revSSH, host, sshdPort)
	}
	diag := strings.TrimSpace(string(out))
	if diag == "" {
		diag = "see logread and /gfc-client/app/reverse-ssh-run.sh"
	}
	return false, fmt.Sprintf("gfc-reverse-ssh not running: %s", diag)
}

func (m *Manager) probeSSHAuth(_ string, host, user string, sshdPort int, identity string) string {
	sshBin, err := exec.LookPath("ssh")
	if err != nil {
		return "ssh client not installed"
	}
	// gfc-reverse uses nologin — "ssh … true" fails even when port-forward auth works.
	// Probe with -N; successful auth keeps the session open until we cancel.
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	test := exec.CommandContext(
		ctx,
		sshBin,
		"-p", strconv.Itoa(sshdPort),
		"-i", identity,
		"-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "ServerAliveInterval=3",
		"-N",
		fmt.Sprintf("%s@%s", user, host),
	)
	err = test.Run()
	if err == nil || ctx.Err() == context.DeadlineExceeded {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	if strings.Contains(msg, "not available") {
		return ""
	}
	return fmt.Sprintf("ssh connect failed: %s", trimLine(msg, 200))
}

func (m *Manager) writeOpenWrtRunner(content string) error {
	if err := os.MkdirAll(filepath.Dir(openWrtRunnerPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(openWrtRunnerPath, []byte(content), 0o755)
}

func (m *Manager) buildRemoteArgs(revSSH, revHTTP, revWeb int, targets []string, localSSH int) string {
	wantHTTP := false
	wantWeb := false
	for _, t := range targets {
		switch t {
		case "web":
			// Web 后台走独立端口（gfc-api admin 模式），刷码页仍走 :80。
			wantHTTP = true
			wantWeb = true
		case "flash":
			wantHTTP = true
		}
	}
	parts := []string{fmt.Sprintf("-R 127.0.0.1:%d:127.0.0.1:%d", revSSH, localSSH)}
	if wantHTTP && revHTTP > 0 {
		parts = append(parts, fmt.Sprintf("-R 127.0.0.1:%d:127.0.0.1:80", revHTTP))
	}
	if wantWeb && revWeb > 0 {
		parts = append(parts, fmt.Sprintf("-R 127.0.0.1:%d:127.0.0.1:%d", revWeb, m.cfg.WebPort))
	}
	return strings.Join(parts, " ")
}

func (m *Manager) buildScript(autosshBin, host, user string, sshdPort, revSSH, revHTTP, revWeb int, targets []string, identity string) string {
	localSSH := envInt("GFC_SSH_PORT", 212)
	remote := m.buildRemoteArgs(revSSH, revHTTP, revWeb, targets, localSSH)
	opts := sshForwardOpts()
	return fmt.Sprintf(`[Unit]
Description=GFC Reverse SSH Tunnel
After=network-online.target
Wants=network-online.target

[Service]
Environment=AUTOSSH_GATETIME=0
ExecStart=%s -M 0 -N -p %d %s -i %s %s %s@%s
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
`, autosshBin, sshdPort, opts, identity, remote, user, host)
}

func (m *Manager) buildOpenWrtInit() string {
	return fmt.Sprintf(`#!/bin/sh /etc/rc.common
START=93
STOP=17
USE_PROCD=1

start_service() {
	[ -x %s ] || {
		echo "gfc-reverse-ssh: missing %s" >&2
		return 1
	}
	procd_open_instance
	procd_set_param command %s
	procd_set_param respawn 3600 5 0
	procd_set_param stdout 1
	procd_set_param stderr 1
	procd_close_instance
}
`, openWrtRunnerPath, openWrtRunnerPath, openWrtRunnerPath)
}

// Port is deprecated; kept for status display compatibility.
func Port(deviceKey string, base int) int {
	if base <= 0 {
		base = defaultPortBase
	}
	offset := 0
	if len(deviceKey) >= 4 {
		if v, err := strconv.ParseInt(deviceKey[:4], 16, 64); err == nil {
			offset = int(v % 1000)
		}
	}
	return base + offset
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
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

func trimLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
