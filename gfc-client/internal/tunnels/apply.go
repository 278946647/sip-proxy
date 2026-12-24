package tunnels

import (
	"fmt"
	"log"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func ip(args ...string) (string, error) {
	out, err := exec.Command("ip", args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// EnsureRules brings the interface up and programs the fwmark rule + default
// route for this tunnel. Idempotent.
func (m *Manager) EnsureRules(t Tunnel) error {
	return m.ensureRules(t, false)
}

// ensureRules programs a tunnel. force recreates a GRE link so edited
// endpoints/options take effect (WireGuard re-apply rebuilds through UCI).
func (m *Manager) ensureRules(t Tunnel, force bool) error {
	if !t.Enabled {
		return m.RemoveRules(t)
	}
	if t.Source == SourceSystem {
		return nil
	}
	if t.Type == TypeGRE {
		if err := ensureGRELink(t, force); err != nil {
			return err
		}
		return programRules(t)
	}
	// Only trigger ifup when the device is missing: re-ifup on an existing
	// interface makes netifd recreate it asynchronously and races ip route.
	if !linkExists(t.IfName) {
		if out, err := exec.Command("ifup", t.IfName).CombinedOutput(); err != nil {
			return fmt.Errorf("ifup %s: %v (%s)", t.IfName, err, strings.TrimSpace(string(out)))
		}
		if !waitLink(t.IfName, 8*time.Second) {
			return fmt.Errorf("接口 %s 在超时内未就绪", t.IfName)
		}
	}
	return programRules(t)
}

// programRules installs the tunnel's fwmark rule and default route.
func programRules(t Tunnel) error {
	// Replace any rule at our pref so repeated applies stay idempotent.
	_, _ = ip("rule", "del", "pref", strconv.Itoa(t.Pref))
	if out, err := ip("rule", "add", "fwmark", t.Mark, "lookup", t.Table, "pref", strconv.Itoa(t.Pref)); err != nil {
		return fmt.Errorf("ip rule add: %v (%s)", err, out)
	}
	// Source-based routing: locally-generated traffic sourced from this
	// tunnel's inner IP (e.g. the box replying to a ping received on its
	// awgN inner address) must egress via this tunnel. Otherwise the reply
	// follows the main table and leaves via awg0, where the peer's
	// allowed-ips anti-spoof drops it (observed: the relay could not ping the
	// box's awg1 inner IP 10.66.0.17). pref = t.Pref+1000 is unique per
	// tunnel, stays above the endpoint-direct rules (pref 90) so the tunnel
	// outer packet still uses main, and below main (32766) so it wins for
	// this source traffic.
	if inner := firstInnerIPv4(t.Addresses); inner != "" {
		// Idempotent: drop any prior rule matching this (source, table),
		// including manually-added test rules at a different pref.
		_, _ = ip("rule", "del", "from", inner, "lookup", t.Table)
		if out, err := ip("rule", "add", "from", inner, "lookup", t.Table, "pref", strconv.Itoa(t.Pref+1000)); err != nil {
			log.Printf("tunnels: 为 %s 添加源路由 from %s lookup %s 失败: %v (%s); fwmark 主转发路径不受影响", t.IfName, inner, t.Table, err, out)
		}
	}
	var lastOut string
	var lastErr error
	for i := 0; i < 6; i++ {
		out, err := ip("route", "replace", "default", "dev", t.IfName, "table", t.Table)
		if err == nil {
			return nil
		}
		lastOut, lastErr = out, err
		if !linkExists(t.IfName) {
			if t.Type == TypeGRE {
				_ = ensureGRELink(t, false)
			} else {
				_, _ = exec.Command("ifup", t.IfName).CombinedOutput()
				_ = waitLink(t.IfName, 5*time.Second)
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	return fmt.Errorf("ip route table %s: %v (%s)", t.Table, lastErr, lastOut)
}

// firstInnerIPv4 returns the first IPv4 inner address (without the prefix
// length) from a tunnel's address list, or "" if none. IPv6 entries are
// skipped because source routing for v6 is out of scope. It feeds the
// from <ip> ip rule installed by programRules.
func firstInnerIPv4(addrs []string) string {
	for _, a := range addrs {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		if i := strings.IndexByte(a, '/'); i >= 0 {
			a = a[:i]
		}
		if strings.Contains(a, ":") {
			continue
		}
		return a
	}
	return ""
}

// ensureGRELink creates the GRE device when missing and (with force) recreates
// it so edited endpoints/options take effect. Errors carry a firmware hint
// because kmod-gre is not part of the base image.
func ensureGRELink(t Tunnel, force bool) error {
	if force && linkExists(t.IfName) {
		_, _ = exec.Command("ip", "link", "del", "dev", t.IfName).CombinedOutput()
	}
	if linkExists(t.IfName) {
		return nil
	}
	// Ignore modprobe errors: let `ip link add` report the actionable message.
	_, _ = exec.Command("modprobe", "gre").CombinedOutput()
	args := []string{"link", "add", "dev", t.IfName, "type", "gre", "remote", t.GRERemote}
	if t.GRELocal != "" {
		args = append(args, "local", t.GRELocal)
	}
	if t.GRETTL > 0 {
		args = append(args, "ttl", strconv.Itoa(t.GRETTL))
	}
	if t.GREKey > 0 {
		args = append(args, "key", strconv.FormatInt(t.GREKey, 10))
	}
	if out, err := ip(args...); err != nil {
		return fmt.Errorf("创建 GRE 接口 %s 失败（固件需包含 kmod-gre 内核模块）: %v (%s)", t.IfName, err, out)
	}
	if t.GREMTU > 0 {
		if out, err := ip("link", "set", "dev", t.IfName, "mtu", strconv.Itoa(t.GREMTU)); err != nil {
			return fmt.Errorf("设置 %s MTU 失败: %v (%s)", t.IfName, err, out)
		}
	}
	for _, addr := range t.Addresses {
		out, err := ip("addr", "add", addr, "dev", t.IfName)
		if err != nil && !strings.Contains(out, "File exists") {
			return fmt.Errorf("为 %s 配置地址 %s 失败: %v (%s)", t.IfName, addr, err, out)
		}
	}
	if out, err := ip("link", "set", "dev", t.IfName, "up"); err != nil {
		return fmt.Errorf("启用 %s 失败: %v (%s)", t.IfName, err, out)
	}
	return nil
}

// RemoveRules clears the tunnel's routing rule/table. It never touches the
// system tunnel's pref 100 / table 2022.
func (m *Manager) RemoveRules(t Tunnel) error {
	if t.Source == SourceSystem {
		return nil
	}
	_, _ = ip("rule", "del", "pref", strconv.Itoa(t.Pref))
	if inner := firstInnerIPv4(t.Addresses); inner != "" {
		_, _ = ip("rule", "del", "from", inner, "lookup", t.Table)
	}
	_, _ = ip("route", "flush", "table", t.Table)
	return nil
}

// ApplyAll ensures every enabled user tunnel has its rules programmed.
func (m *Manager) ApplyAll() error {
	list, err := m.load()
	if err != nil {
		return err
	}
	for _, t := range list {
		if !t.Enabled {
			continue
		}
		if err := m.EnsureRules(t); err != nil {
			return fmt.Errorf("隧道 %s: %w", t.Name, err)
		}
	}
	return nil
}

// RestoreAll re-creates links and rules for every enabled tunnel at startup.
// Unlike ApplyAll it keeps going on failure: one broken tunnel (for example a
// GRE device on a firmware without kmod-gre) must not block the others.
func (m *Manager) RestoreAll() {
	list, err := m.load()
	if err != nil {
		log.Printf("tunnels: 启动恢复读取失败: %v", err)
		return
	}
	for _, t := range list {
		if !t.Enabled || t.Source == SourceSystem {
			continue
		}
		if err := m.EnsureRules(t); err != nil {
			log.Printf("tunnels: 启动恢复 %s (%s) 失败: %v", t.Name, t.IfName, err)
		}
	}
}

// ReadStatus reads link state and latest handshake for a tunnel.
func ReadStatus(t Tunnel) Status {
	out := Status{}
	if t.IfName == "" {
		return out
	}
	if raw, err := exec.Command("ip", "-br", "link", "show", "dev", t.IfName).Output(); err == nil {
		out.LinkUp = strings.Contains(string(raw), "UP")
	}
	if t.Type == TypeGRE {
		return out
	}
	tool := "wg"
	if t.Type == TypeAmneziaWG || strings.HasPrefix(t.IfName, "awg") {
		tool = "awg"
	}
	raw, err := exec.Command(tool, "show", t.IfName, "latest-handshakes").Output()
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		if ts, err := strconv.ParseInt(fields[1], 10, 64); err == nil && ts > out.LastHandshake {
			out.LastHandshake = ts
		}
	}
	return out
}
