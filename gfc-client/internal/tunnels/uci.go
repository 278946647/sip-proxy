package tunnels

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
)

const networkConfig = "/etc/config/network"

func snapshotNetwork() ([]byte, error) {
	return os.ReadFile(networkConfig)
}

func restoreNetwork(snapshot []byte) {
	if len(snapshot) == 0 {
		return
	}
	_ = os.WriteFile(networkConfig, snapshot, 0o600)
}

// uciQuote wraps a value for a uci batch line. Keys/addresses are base64 or IPs,
// but endpoints can contain user input, so single quotes are escaped properly.
func uciQuote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

func uciBatch(lines []string) error {
	cmd := exec.Command("uci", "-q", "batch")
	cmd.Stdin = strings.NewReader(strings.Join(lines, "\n") + "\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("uci batch: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func uciGet(option string) string {
	out, err := exec.Command("uci", "-q", "get", option).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// peerSections lists existing peer section names for the given interface by
// scanning `uci show network` for `=wireguard_<if>` / `=amneziawg_<if>`.
func peerSections(ifname string) []string {
	out, err := exec.Command("uci", "-q", "show", "network").Output()
	if err != nil {
		return nil
	}
	wantWG := "wireguard_" + ifname
	wantAWG := "amneziawg_" + ifname
	var names []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		eq := strings.Index(line, "=")
		if eq <= 0 || !strings.HasPrefix(line, "network.") {
			continue
		}
		name := strings.TrimPrefix(line[:eq], "network.")
		typ := strings.Trim(line[eq+1:], "'")
		if typ == wantWG || typ == wantAWG {
			names = append(names, name)
		}
	}
	return names
}

// writeUCI creates or replaces the network interface and peers, then ifup.
// It snapshots /etc/config/network and restores it if ifup fails.
// GRE is not written to UCI: it is created directly with ip (see apply.go),
// which only needs the kmod-gre kernel module and not the netifd proto handler.
func writeUCI(cfg *config.Config, t Tunnel, newPrivateKey string) error {
	if t.Type == TypeGRE {
		return nil
	}
	snapshot, _ := snapshotNetwork()
	ifname := t.IfName

	privateKey := strings.TrimSpace(newPrivateKey)
	if privateKey == "" {
		privateKey = uciGet("network." + ifname + ".private_key")
	}
	if privateKey == "" {
		privateKey = "generate"
	}

	proto := TypeWireGuard
	peerType := "wireguard_" + ifname
	if t.Type == TypeAmneziaWG {
		proto = TypeAmneziaWG
		peerType = "amneziawg_" + ifname
	}

	lines := []string{
		"delete network." + ifname,
	}
	for _, s := range peerSections(ifname) {
		lines = append(lines, "delete network."+s)
	}
	lines = append(lines,
		"set network."+ifname+"=interface",
		"set network."+ifname+".proto="+uciQuote(proto),
		"set network."+ifname+".private_key="+uciQuote(privateKey),
		"set network."+ifname+".nohostroute="+uciQuote("1"),
	)
	if t.ListenPort > 0 {
		lines = append(lines, fmt.Sprintf("set network.%s.listen_port=%s", ifname, uciQuote(fmt.Sprintf("%d", t.ListenPort))))
	}
	if t.MTU > 0 {
		lines = append(lines, fmt.Sprintf("set network.%s.mtu=%s", ifname, uciQuote(fmt.Sprintf("%d", t.MTU))))
	}
	for _, addr := range t.Addresses {
		if strings.TrimSpace(addr) == "" {
			continue
		}
		lines = append(lines, "add_list network."+ifname+".addresses="+uciQuote(addr))
	}
	if t.Type == TypeAmneziaWG {
		awg := t.Awg
		for k, v := range map[string]int{"awg_jc": awg.Jc, "awg_jmin": awg.Jmin, "awg_jmax": awg.Jmax, "awg_s1": awg.S1, "awg_s2": awg.S2, "awg_s3": awg.S3, "awg_s4": awg.S4} {
			if v > 0 {
				lines = append(lines, fmt.Sprintf("set network.%s.%s=%s", ifname, k, uciQuote(fmt.Sprintf("%d", v))))
			}
		}
		for k, v := range map[string]flexInt{"awg_h1": awg.H1, "awg_h2": awg.H2, "awg_h3": awg.H3, "awg_h4": awg.H4} {
			if v != 0 {
				lines = append(lines, fmt.Sprintf("set network.%s.%s=%s", ifname, k, uciQuote(fmt.Sprintf("%d", int(v)))))
			}
		}
	}
	for i, p := range t.Peers {
		sec := fmt.Sprintf("%s_peer%d", ifname, i+1)
		lines = append(lines,
			"set network."+sec+"="+peerType,
			"set network."+sec+".public_key="+uciQuote(p.PublicKey),
			"set network."+sec+".route_allowed_ips="+uciQuote("0"),
		)
		if strings.TrimSpace(p.PresharedKey) != "" {
			lines = append(lines, "set network."+sec+".preshared_key="+uciQuote(p.PresharedKey))
		}
		for _, allowed := range p.AllowedIPs {
			if strings.TrimSpace(allowed) == "" {
				continue
			}
			lines = append(lines, "add_list network."+sec+".allowed_ips="+uciQuote(allowed))
		}
		if strings.TrimSpace(p.EndpointHost) != "" {
			lines = append(lines, "set network."+sec+".endpoint_host="+uciQuote(p.EndpointHost))
		}
		if p.EndpointPort > 0 {
			lines = append(lines, fmt.Sprintf("set network.%s.endpoint_port=%s", sec, uciQuote(fmt.Sprintf("%d", p.EndpointPort))))
		}
		if p.PersistentKeepalive > 0 {
			lines = append(lines, fmt.Sprintf("set network.%s.persistent_keepalive=%s", sec, uciQuote(fmt.Sprintf("%d", p.PersistentKeepalive))))
		}
	}
	lines = append(lines, "commit network")

	// Bring the old instance down first so re-applying peers/keys actually
	// takes effect (ifup on an already-up interface is a no-op).
	_, _ = exec.Command("ifdown", ifname).CombinedOutput()
	if err := uciBatch(lines); err != nil {
		restoreNetwork(snapshot)
		_ = uciBatch([]string{"commit network"})
		return err
	}
	if out, err := exec.Command("ifup", ifname).CombinedOutput(); err != nil {
		restoreNetwork(snapshot)
		_ = uciBatch([]string{"commit network"})
		_, _ = exec.Command("ifdown", ifname).CombinedOutput()
		return fmt.Errorf("ifup %s 失败: %v (%s)", ifname, err, strings.TrimSpace(string(out)))
	}
	// ifup returns before netifd has finished creating the link; wait so the
	// caller can program ip rule/route immediately.
	if !waitLink(ifname, 8*time.Second) {
		restoreNetwork(snapshot)
		_ = uciBatch([]string{"commit network"})
		_, _ = exec.Command("ifdown", ifname).CombinedOutput()
		return fmt.Errorf("接口 %s 在超时内未就绪", ifname)
	}
	return nil
}

// waitLink polls until the interface appears (netifd creates it async).
func waitLink(ifname string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if exec.Command("ip", "link", "show", "dev", ifname).Run() == nil {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// deleteLink tears down a tunnel's interface. GRE links are created directly
// with ip, so only WireGuard/AmneziaWG go through UCI cleanup.
func deleteLink(t Tunnel) error {
	if t.Type == TypeGRE {
		_, _ = exec.Command("ip", "link", "del", "dev", t.IfName).CombinedOutput()
		return nil
	}
	return deleteUCI(t)
}

// deleteUCI removes the interface and its peers. It never touches system
// interfaces (the caller rejects the system tunnel first).
func deleteUCI(t Tunnel) error {
	ifname := t.IfName
	_, _ = exec.Command("ifdown", ifname).CombinedOutput()
	lines := []string{"delete network." + ifname}
	for _, s := range peerSections(ifname) {
		lines = append(lines, "delete network."+s)
	}
	lines = append(lines, "commit network")
	if err := uciBatch(lines); err != nil {
		return err
	}
	_, _ = exec.Command("ip", "link", "del", "dev", ifname).CombinedOutput()
	return nil
}
