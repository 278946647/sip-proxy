package api

import (
	"net/url"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/278946647/sip-proxy/gfc-client/internal/stats"
)

// connectivityOverview aggregates the same read-only data used by the 线路 pages
// into a single response, so the frontend does not need five separate calls.
func (s *Server) getConnectivityOverview(c *gin.Context) {
	code, payload, _ := s.activation.ReadActivation()
	nodes := s.currentNodes()

	// 按协议端点统计：每个节点同时具备 awg（系统默认出口 awg0）与 vless（节点下发端口）。
	// HY2 仅保留未启用，不计入检测协议分布。
	byProtocol := map[string]int{}
	enabled := 0
	for _, n := range nodes {
		for _, ep := range nodeEndpoints(n) {
			byProtocol[ep.Protocol]++
		}
		if b, ok := n["enabled"].(bool); !ok || b {
			enabled++
		}
	}

	agent := stats.AgentStatus(s.cfg)
	singbox := stats.Singbox("http://127.0.0.1:9090")

	lineID := ""
	lineName := ""
	deviceID := ""
	controlPlane := ""
	if payload != nil {
		lineID = anyString(payload["lineId"])
		lineName = anyString(payload["nodeName"])
		deviceID = anyString(payload["tid"])
		controlPlane = anyString(payload["server"])
	}
	if controlPlane == "" {
		controlPlane = anyString(agent["control_plane"])
	}

	s.ok(c, gin.H{
		"activation": gin.H{
			"code_present":  code != "",
			"control_plane": controlPlane,
			"line_id":       lineID,
			"line_name":     lineName,
			"device_id":     deviceID,
			"registered":    lineID != "",
		},
		"agent":        agent,
		"nodes":        gin.H{"total": len(nodes), "enabled": enabled, "by_protocol": byProtocol},
		"singbox":      singbox,
		"egress":       s.buildEgressStatus(),
		"generated_at": time.Now().UTC().Format(time.RFC3339),
	})
}

type nodeEndpoint struct {
	Protocol string `json:"protocol"`
	Port     int    `json:"port"`
	Label    string `json:"label"`
}

type nodeLatencyResult struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Address     string         `json:"address"`
	Protocol    string         `json:"protocol"`
	Port        int            `json:"port"`
	Endpoints   []nodeEndpoint `json:"endpoints"`
	OK          bool           `json:"ok"`
	LatencyMS   int64          `json:"latency_ms"`
	LossRate    float64        `json:"loss_rate"`
	PacketCount int            `json:"packet_count"`
	Error       string         `json:"error,omitempty"`
}

// postConnectivityNodeTest performs TCP reachability checks against platform
// nodes. It never writes node configuration; results are ephemeral.
func (s *Server) postConnectivityNodeTest(c *gin.Context) {
	var body struct {
		IDs []string `json:"ids"`
	}
	_ = c.ShouldBindJSON(&body)
	wanted := map[string]bool{}
	for _, id := range body.IDs {
		wanted[id] = true
	}

	nodes := s.currentNodes()
	results := probeNodes(nodes, wanted)
	s.recordConnectivityHealth(results)
	s.ok(c, gin.H{"results": results, "tested_at": time.Now().UTC().Format(time.RFC3339)})
}

// postConnectivityHealthCheck runs probes and returns the persisted health
// snapshot with history and selection-change events.
func (s *Server) postConnectivityHealthCheck(c *gin.Context) {
	results := probeNodes(s.currentNodes(), nil)
	s.ok(c, s.recordConnectivityHealth(results))
}

func probeNodes(nodes []map[string]any, wanted map[string]bool) []nodeLatencyResult {
	results := make([]nodeLatencyResult, len(nodes))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, n := range nodes {
		id := anyString(n["id"])
		if len(wanted) > 0 && !wanted[id] {
			continue
		}
		wg.Add(1)
		go func(i int, n map[string]any) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = testNodeLatency(n)
		}(i, n)
	}
	wg.Wait()

	out := make([]nodeLatencyResult, 0, len(results))
	for _, r := range results {
		if r.ID == "" && r.Address == "" {
			continue
		}
		out = append(out, r)
	}
	return out
}

func testNodeLatency(n map[string]any) nodeLatencyResult {
	addr := nodeAddress(n)
	res := nodeLatencyResult{
		ID:        anyString(n["id"]),
		Name:      anyString(n["name"]),
		Address:   addr,
		Protocol:  nodeProtocol(n),
		Port:      nodePort(n),
		Endpoints: nodeEndpoints(n),
	}
	if addr == "" {
		res.Error = "缺少地址"
		return res
	}
	// 统一用 ICMP 多包探测：awg 与 vless 终结在同一台节点服务器，
	// 网络层丢包率 + 平均往返延迟是「到节点稳定性」的可比观测指标。
	loss, avg, ok, count, errMsg := probeNodeICMP(addr, 10)
	res.LossRate = loss
	res.PacketCount = count
	res.LatencyMS = avg
	res.OK = ok
	if errMsg != "" {
		res.Error = errMsg
	}
	return res
}

var (
	pingTXRE   = regexp.MustCompile(`(\d+) packets transmitted`)
	pingLossRE = regexp.MustCompile(`([\d.]+)% packet loss`)
	pingRTTRE  = regexp.MustCompile(`min/avg/max[^=]*=\s*([\d.]+)/([\d.]+)/([\d.]+)`)
)

// probeNodeICMP sends count ICMP echo requests and returns packet loss %,
// average round-trip latency, reachability and the transmitted packet count.
// It parses both busybox and iputils ping summary output.
func probeNodeICMP(addr string, count int) (loss float64, avgMS int64, ok bool, packetCount int, errMsg string) {
	if count <= 0 {
		count = 10
	}
	packetCount = count
	// busybox ping 的 -i 仅接受整数秒，故用 1s 间隔；count 包统计丢包率与平均延迟。
	out, err := exec.Command("ping", "-c", strconv.Itoa(count), "-i", "1", "-W", "2", addr).CombinedOutput()
	s := string(out)
	if m := pingTXRE.FindStringSubmatch(s); len(m) == 2 {
		if n, e := strconv.Atoi(m[1]); e == nil && n > 0 {
			packetCount = n
		}
	}
	if m := pingLossRE.FindStringSubmatch(s); len(m) == 2 {
		if f, e := strconv.ParseFloat(m[1], 64); e == nil {
			loss = f
		}
	} else if err != nil {
		loss = 100
	}
	ok = loss < 100
	if m := pingRTTRE.FindStringSubmatch(s); len(m) >= 4 {
		if f, e := strconv.ParseFloat(m[2], 64); e == nil {
			avgMS = int64(f)
		}
	}
	if !ok {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			errMsg = trimmed
		} else if err != nil {
			errMsg = err.Error()
		}
	}
	return loss, avgMS, ok, packetCount, errMsg
}

func (s *Server) currentNodes() []map[string]any {
	nodes, _ := s.store.ListNodes()
	if len(nodes) == 0 {
		payload := s.engine.LoadBundle()
		if payload != nil {
			if node, ok := payload["node"].(map[string]any); ok {
				nodes = []map[string]any{node}
			}
		}
	}
	return nodes
}

// nodeProtocol returns the primary detection protocol label. Only awg and
// vless are detection protocols; HY2 / hysteria2 are reserved and never
// returned as the node's protocol.
func nodeProtocol(n map[string]any) string {
	allowed := func(v string) bool {
		switch strings.ToLower(v) {
		case "vless", "awg", "amneziawg", "wireguard":
			return true
		}
		return false
	}
	if v := anyString(n["type"]); v != "" && allowed(v) {
		return v
	}
	if v := anyString(n["protocol"]); v != "" && allowed(v) {
		return v
	}
	if nodePort(n) > 0 {
		return "vless"
	}
	return "awg"
}

// nodeEndpoints returns the detection protocol endpoints available on a node.
// awg0 is the system default exit and always present; vless uses the node's
// 下发端口. Reserved protocols (e.g. HY2) are intentionally excluded.
func nodeEndpoints(n map[string]any) []nodeEndpoint {
	eps := []nodeEndpoint{{Protocol: "awg", Port: 0, Label: "awg0"}}
	if p := nodePort(n); p > 0 {
		eps = append(eps, nodeEndpoint{Protocol: "vless", Port: p, Label: "vless:" + strconv.Itoa(p)})
	}
	return eps
}

func nodeAddress(n map[string]any) string {
	raw := anyString(n["address"])
	if raw == "" {
		raw = anyString(n["server"])
	}
	if raw == "" {
		raw = anyString(n["host"])
	}
	if raw == "" {
		raw = anyString(n["ip"])
	}
	if raw == "" {
		return ""
	}
	if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return strings.TrimSpace(raw)
}

func nodePort(n map[string]any) int {
	// vless 端口（节点下发）；hy2Port 是保留协议端口，不计入检测端口。
	for _, key := range []string{"port", "listen_port"} {
		if v, ok := n[key]; ok {
			switch t := v.(type) {
			case float64:
				return int(t)
			case int:
				return t
			case string:
				if n, err := strconv.Atoi(t); err == nil {
					return n
				}
			}
		}
	}
	return 0
}

func anyString(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		return ""
	}
}
