package stats

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
	"github.com/278946647/sip-proxy/gfc-client/internal/upgrade"
)

func System() map[string]any {
	return map[string]any{
		"cpu_percent": cpuPercent(),
		"memory":      memoryStats(),
		"disk":        diskStats("/"),
		"go_routines": runtime.NumGoroutine(),
		"uptime_sec":  uptimeSeconds(),
	}
}

func TunStatus(iface string) map[string]any {
	if iface == "" {
		iface = config.TunInterface
	}
	ifaceObj, err := net.InterfaceByName(iface)
	if err != nil {
		return map[string]any{"name": iface, "up": false, "error": err.Error()}
	}
	addrs, _ := ifaceObj.Addrs()
	var ips []string
	for _, a := range addrs {
		ips = append(ips, a.String())
	}
	return map[string]any{
		"name":  iface,
		"up":    ifaceObj.Flags&net.FlagUp != 0,
		"mtu":   ifaceObj.MTU,
		"addrs": ips,
	}
}

func DNSProbe(host string, port int) map[string]any {
	if host == "" {
		host = "127.0.0.1"
	}
	if port == 0 {
		port = config.DefaultMosDNS
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	// 真实 A 查询（多域名 OR），而不是只看 UDP 端口是否可拨通。
	names := dnsProbeNames()
	domains := make(map[string]bool, len(names))
	out := map[string]any{"addr": addr, "ok": false, "domains": domains}
	var lastErr error
	for _, name := range names {
		err := queryDNS(addr, name, 2*time.Second)
		domains[name] = err == nil
		if err == nil {
			out["ok"] = true
			return out
		}
		lastErr = err
	}
	if lastErr != nil {
		out["error"] = lastErr.Error()
	}
	return out
}

// dnsProbeNames 默认多域名：任一解析成功即视为盒子 DNS 链路可用。
func dnsProbeNames() []string {
	if raw := strings.TrimSpace(os.Getenv("GFC_DNS_PROBE_NAMES")); raw != "" {
		var names []string
		for _, part := range strings.Split(raw, ",") {
			if v := strings.TrimSpace(part); v != "" {
				names = append(names, v)
			}
		}
		if len(names) > 0 {
			return names
		}
	}
	return []string{"example.com", "www.google.com", "cloudflare.com"}
}

func buildDNSQuery(name string, txid uint16) ([]byte, error) {
	buf := make([]byte, 12)
	binary.BigEndian.PutUint16(buf[0:], txid)
	binary.BigEndian.PutUint16(buf[2:], 0x0100) // standard query, recursion desired
	binary.BigEndian.PutUint16(buf[4:], 1)      // QDCOUNT
	var q []byte
	for _, label := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		if label == "" {
			continue
		}
		if len(label) > 63 {
			return nil, fmt.Errorf("dns label too long: %s", label)
		}
		q = append(q, byte(len(label)))
		q = append(q, label...)
	}
	q = append(q, 0, 0, 1, 0, 1) // root label, QTYPE A, QCLASS IN
	return append(buf, q...), nil
}

func queryDNS(addr, name string, timeout time.Duration) error {
	const txid = uint16(0x4242)
	packet, err := buildDNSQuery(name, txid)
	if err != nil {
		return err
	}
	conn, err := net.DialTimeout("udp", addr, timeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return err
	}
	if _, err := conn.Write(packet); err != nil {
		return err
	}
	resp := make([]byte, 1500)
	n, err := conn.Read(resp)
	if err != nil {
		return err
	}
	if n < 12 {
		return fmt.Errorf("short dns response (%d bytes)", n)
	}
	if binary.BigEndian.Uint16(resp[0:]) != txid {
		return fmt.Errorf("dns txid mismatch")
	}
	flags := binary.BigEndian.Uint16(resp[2:])
	if rcode := flags & 0x000F; rcode != 0 {
		return fmt.Errorf("dns rcode=%d", rcode)
	}
	if binary.BigEndian.Uint16(resp[6:]) == 0 {
		return fmt.Errorf("dns response has no answer")
	}
	return nil
}

func Singbox(clashURL string) map[string]any {
	if clashURL == "" {
		clashURL = "http://127.0.0.1:9090"
	}
	client := &http.Client{Timeout: 2 * time.Second}
	out := map[string]any{"controller": clashURL, "ok": false}

	resp, err := client.Get(clashURL + "/")
	if err != nil {
		out["error"] = err.Error()
		return out
	}
	defer resp.Body.Close()
	out["ok"] = resp.StatusCode == 200

	// 只查一次性返回的端点。/traffic 是 SSE 长连接（永不结束）、/memory 在部分版本
	// 不返回，二者都会把调用方拖到客户端超时（overview 页曾因此固定多 6s）。
	if conns, err := fetchJSON(client, clashURL+"/connections"); err == nil {
		out["connections"] = conns
	}
	return out
}

func Unbound(logPath string, tailLines int) map[string]any {
	if logPath == "" {
		if v := strings.TrimSpace(os.Getenv("GFC_LOG_DIR")); v != "" {
			logPath = filepath.Join(v, "unbound.log")
		} else {
			logPath = filepath.Join(config.DefaultLog, "unbound.log")
		}
	}
	return dnsLogStats(logPath, tailLines)
}

func MosDNS(logPath string, tailLines int) map[string]any {
	return Unbound(logPath, tailLines)
}

func dnsLogStats(logPath string, tailLines int) map[string]any {
	if tailLines <= 0 {
		tailLines = 500
	}
	lines, err := tailFile(logPath, tailLines)
	if err != nil {
		return map[string]any{"ok": false, "path": logPath, "error": err.Error()}
	}
	queries := 0
	var recent []string
	for _, line := range lines {
		lower := strings.ToLower(line)
		if strings.Contains(lower, "query") || strings.Contains(lower, "question") {
			queries++
			recent = append(recent, line)
			if len(recent) > 20 {
				recent = recent[1:]
			}
		}
	}
	return map[string]any{
		"ok":            true,
		"path":          logPath,
		"recent_lines":  len(lines),
		"query_lines":   queries,
		"recent_sample": recent,
	}
}

func AgentStatus(cfg *config.Config) map[string]any {
	state := readJSON(cfg.Paths.StateFile)
	bundleVer := ""
	if data, err := os.ReadFile(cfg.Paths.ConfigBundle); err == nil {
		var b map[string]any
		if json.Unmarshal(data, &b) == nil {
			bundleVer = "present"
		}
	}
	applied := ""
	if v, ok := state["applied_version"].(string); ok {
		applied = v
	}
	status := readJSON(cfg.Paths.StatusFile)
	metrics, _ := status["metrics"].(map[string]any)
	return map[string]any{
		"version":          upgrade.LocalVersion(),
		"applied_version":  applied,
		"bundle":           bundleVer,
		"agent_state":      metrics["agent_state"],
		"control_plane":    metrics["control_plane_url"],
		"cp_reachable":     metrics["control_plane_reachable"],
		"proxy_mode":       cfg.ProxyMode,
		"poll_seconds":     cfg.PollSeconds,
		"backup_generations": config.BackupGenerations,
	}
}

func CollectExtended(cfg *config.Config, controlPlaneURL string, reachable bool) map[string]any {
	hostname, _ := os.Hostname()
	m := map[string]any{
		"ts":                      time.Now().UTC().Format(time.RFC3339),
		"hostname":                hostname,
		"agent_version":           upgrade.LocalVersion(),
		"control_plane_url":       controlPlaneURL,
		"control_plane_reachable": reachable,
		"proxy_mode":              cfg.ProxyMode,
		"system":                  System(),
		"tun":                     TunStatus(config.TunInterface),
		"dns":                     DNSProbe("127.0.0.1", config.DefaultMosDNS),
		"egress":                  EgressStatus(cfg),
	}
	// 上报盒子实际应用的配置版本，供平台判断盒子是否已应用当前线路的配置。
	// ADR-0005 D10 延伸：换线/切协议的 apply 窗口内，盒子 egress.actual 仍是旧
	// 线路残留，平台据此（applied_version != current_config_version）跳过
	// line.transport 自动同步，避免把旧协议污染到新线路上。
	if st := readJSON(cfg.Paths.StateFile); st != nil {
		if v, ok := st["applied_version"].(string); ok && strings.TrimSpace(v) != "" {
			m["applied_version"] = v
		}
	}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		var ips []string
		for _, a := range addrs {
			if ipnet, ok := a.(*net.IPNet); ok && ipnet.IP.To4() != nil {
				ips = append(ips, ipnet.IP.String())
			}
		}
		m["ips"] = ips
	}
	return m
}

func fetchJSON(client *http.Client, url string) (map[string]any, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		return map[string]any{"raw": string(body)}, nil
	}
	return out, nil
}

func readJSON(path string) map[string]any {
	data, err := os.ReadFile(path)
	if err != nil {
		return map[string]any{}
	}
	var m map[string]any
	if json.Unmarshal(data, &m) != nil {
		return map[string]any{}
	}
	return m
}

func tailFile(path string, n int) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		// easymosdns may log beside config
		alt := filepath.Join(filepath.Dir(path), "mosdns.log")
		if alt != path {
			return tailFile(alt, n)
		}
		return nil, err
	}
	defer f.Close()
	var ring []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		ring = append(ring, sc.Text())
		if len(ring) > n {
			ring = ring[1:]
		}
	}
	return ring, sc.Err()
}

var (
	cpuMu        sync.Mutex
	cpuPrevIdle  uint64
	cpuPrevTotal uint64
	cpuInited    bool
)

// cpuPercent 用两次 /proc/stat 采样的差值计算，避免每次调用都 sleep 200ms。
// 第一次调用用 100ms 的短采样建立基线；之后直接使用距上次调用的区间。
func cpuPercent() float64 {
	cpuMu.Lock()
	defer cpuMu.Unlock()
	idle, total := readCPUStat()
	if !cpuInited {
		cpuInited = true
		cpuPrevIdle, cpuPrevTotal = idle, total
		time.Sleep(100 * time.Millisecond)
		idle, total = readCPUStat()
	}
	if total <= cpuPrevTotal {
		cpuPrevIdle, cpuPrevTotal = idle, total
		return 0
	}
	dIdle := idle - cpuPrevIdle
	dTotal := total - cpuPrevTotal
	cpuPrevIdle, cpuPrevTotal = idle, total
	return (1 - float64(dIdle)/float64(dTotal)) * 100
}

func readCPUStat() (idle, total uint64) {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0
	}
	line := strings.Split(string(data), "\n")[0]
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0
	}
	for i := 1; i < len(fields); i++ {
		v, _ := strconv.ParseUint(fields[i], 10, 64)
		total += v
		if i == 4 {
			idle = v
		}
	}
	return idle, total
}

func memoryStats() map[string]any {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	vals := map[string]uint64{}
	for _, line := range strings.Split(string(data), "\n") {
		parts := strings.Fields(line)
		if len(parts) < 2 {
			continue
		}
		key := strings.TrimSuffix(parts[0], ":")
		v, _ := strconv.ParseUint(parts[1], 10, 64)
		vals[key] = v * 1024
	}
	total := vals["MemTotal"]
	avail := vals["MemAvailable"]
	used := total - avail
	pct := 0.0
	if total > 0 {
		pct = float64(used) / float64(total) * 100
	}
	return map[string]any{
		"total_bytes": total, "used_bytes": used, "available_bytes": avail,
		"used_percent": pct,
	}
}

func diskStats(mount string) map[string]any {
	out, err := exec.Command("df", "-B1", mount).Output()
	if err != nil {
		return diskStatsKiB(mount, err.Error())
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) < 2 {
		return map[string]any{"mount": mount}
	}
	fields := strings.Fields(lines[1])
	if len(fields) < 6 {
		return map[string]any{"mount": mount}
	}
	total, _ := strconv.ParseUint(fields[1], 10, 64)
	used, _ := strconv.ParseUint(fields[2], 10, 64)
	pctStr := strings.TrimSuffix(fields[4], "%")
	pct, _ := strconv.ParseFloat(pctStr, 64)
	return map[string]any{
		"mount": mount, "total_bytes": total, "used_bytes": used, "used_percent": pct,
	}
}

func diskStatsKiB(mount string, fallbackErr string) map[string]any {
	out, err := exec.Command("df", "-k", mount).Output()
	if err != nil {
		return map[string]any{"mount": mount, "error": fallbackErr}
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) < 2 {
		return map[string]any{"mount": mount}
	}
	fields := strings.Fields(lines[1])
	if len(fields) < 5 {
		return map[string]any{"mount": mount}
	}
	totalKiB, _ := strconv.ParseUint(fields[1], 10, 64)
	usedKiB, _ := strconv.ParseUint(fields[2], 10, 64)
	pctStr := strings.TrimSuffix(fields[4], "%")
	pct, _ := strconv.ParseFloat(pctStr, 64)
	return map[string]any{
		"mount": mount, "total_bytes": totalKiB * 1024, "used_bytes": usedKiB * 1024, "used_percent": pct,
	}
}

func uptimeSeconds() float64 {
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(fields[0], 64)
	return v
}
