package api

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
)

// collectorConfig 是运行时采集开关，持久化到 /gfc-client/data/health-collect.json。
// 平台下发的当前运行节点默认开启；其余节点默认关闭，可手动开启（最多 5 个）。
type collectorConfig struct {
	Paused        bool            `json:"paused"`
	IntervalMS    int             `json:"interval_ms"`
	PacketsPerSec int             `json:"packets_per_sec"`
	Nodes         map[string]bool `json:"nodes"`
	UpdatedAt     string          `json:"updated_at"`
}

var (
	connectivityCollectorOnce sync.Once
	connectivityCollectorBusy int32
)

// startConnectivityCollector 启动秒级 ICMP 采集器。若原始 ICMP 套接字不可用，
// 回退到旧的 30s busybox ping 采集（写入 connectivity-health.json）。
func (s *Server) startConnectivityCollector() {
	connectivityCollectorOnce.Do(func() {
		if s.cfg == nil {
			return
		}
		probeMu.Lock()
		probeEtcDir = s.cfg.Paths.Etc
		probeMu.Unlock()

		cfg := s.loadOrInitCollectorConfig()
		probeMu.Lock()
		probeCfg = cfg
		probeMu.Unlock()

		loadProbeAgg(s.cfg.Paths.Etc)

		if err := startICMPProbe(); err != nil {
			log.Printf("connectivity probe: raw ICMP unavailable (%v); fallback to 30s ping collector", err)
			probeMu.Lock()
			probeMode = "exec"
			probeMu.Unlock()
			go s.runLegacyCollector(30 * time.Second)
			return
		}
		probeMu.Lock()
		probeMode = "icmp"
		probeMu.Unlock()
		go s.runProbeLoop()
		log.Printf("connectivity probe: 1s ICMP collector started (%d pkt/s per node)", probePacketsPerSec)
	})
}

func (s *Server) collectorPath() string {
	return filepath.Join(s.cfg.Paths.Etc, probeCollectorFile)
}

func (s *Server) loadOrInitCollectorConfig() collectorConfig {
	path := s.collectorPath()
	if raw, err := os.ReadFile(path); err == nil {
		var cfg collectorConfig
		if json.Unmarshal(raw, &cfg) == nil {
			normalizeCollectorConfig(&cfg)
			return cfg
		}
	}
	// 首次运行：默认开启平台下发的当前运行节点。
	cfg := collectorConfig{
		IntervalMS:    int(probeSampleEvery / time.Millisecond),
		PacketsPerSec: probePacketsPerSec,
		Nodes:         map[string]bool{},
		UpdatedAt:     time.Now().UTC().Format(time.RFC3339),
	}
	if id := s.defaultRunningNodeID(); id != "" {
		cfg.Nodes[id] = true
	}
	_ = s.saveCollectorConfig(cfg)
	return cfg
}

func normalizeCollectorConfig(cfg *collectorConfig) {
	if cfg.Nodes == nil {
		cfg.Nodes = map[string]bool{}
	}
	if cfg.IntervalMS <= 0 {
		cfg.IntervalMS = int(probeSampleEvery / time.Millisecond)
	}
	if cfg.PacketsPerSec <= 0 {
		cfg.PacketsPerSec = probePacketsPerSec
	}
	// 保证启用数不超过上限：按 id 排序后截断，避免map随机顺序。
	if countEnabled(cfg.Nodes) > probeMaxEnabledNodes {
		ids := make([]string, 0, len(cfg.Nodes))
		for id, on := range cfg.Nodes {
			if on {
				ids = append(ids, id)
			}
		}
		sort.Strings(ids)
		for _, id := range ids[probeMaxEnabledNodes:] {
			delete(cfg.Nodes, id)
		}
	}
}

func countEnabled(nodes map[string]bool) int {
	n := 0
	for _, on := range nodes {
		if on {
			n++
		}
	}
	return n
}

func (s *Server) saveCollectorConfig(cfg collectorConfig) error {
	if err := os.MkdirAll(filepath.Dir(s.collectorPath()), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.collectorPath() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.collectorPath())
}

// defaultRunningNodeID 返回默认应开启采集的节点（当前运行/首个下发节点）。
func (s *Server) defaultRunningNodeID() string {
	nodes := s.currentNodes()
	_, payload, err := s.activation.ReadActivation()
	lineID, lineName := "", ""
	if err == nil && payload != nil {
		lineID = anyString(payload["lineId"])
		lineName = anyString(payload["nodeName"])
	}
	for _, n := range nodes {
		id := nodeKey(n)
		name := anyString(n["name"])
		if (lineID != "" && id == lineID) || (lineName != "" && name == lineName) {
			return id
		}
	}
	if len(nodes) > 0 {
		return nodeKey(nodes[0])
	}
	return ""
}

// enabledNodeIDs 返回当前启用的节点（受上限约束）。
func enabledNodeIDs() map[string]bool {
	probeMu.Lock()
	defer probeMu.Unlock()
	out := map[string]bool{}
	n := 0
	for id, on := range probeCfg.Nodes {
		if !on {
			continue
		}
		if n >= probeMaxEnabledNodes {
			break
		}
		out[id] = true
		n++
	}
	return out
}

// getCollectorStatus 返回采集器运行状态与各节点开关。
func (s *Server) getCollectorStatus(c *gin.Context) {
	s.ok(c, s.buildCollectorStatus())
}

func (s *Server) buildCollectorStatus() gin.H {
	probeMu.Lock()
	cfg := collectorConfig{
		Paused:        probeCfg.Paused,
		IntervalMS:    probeCfg.IntervalMS,
		PacketsPerSec: probeCfg.PacketsPerSec,
		UpdatedAt:     probeCfg.UpdatedAt,
		Nodes:         map[string]bool{},
	}
	for k, v := range probeCfg.Nodes {
		cfg.Nodes[k] = v
	}
	mode := probeMode
	rawBytes := map[string]int{}
	aggPts := map[string]int{}
	for id, r := range probeRings {
		rawBytes[id] = len(r.samples) * 8
	}
	for id, l := range probeAgg {
		aggPts[id] = len(l)
	}
	probeMu.Unlock()

	nodes := s.currentNodes()
	list := make([]gin.H, 0, len(nodes))
	enabledCount := 0
	for _, n := range nodes {
		id := nodeKey(n)
		on := cfg.Nodes[id]
		if on {
			enabledCount++
		}
		list = append(list, gin.H{
			"id":             id,
			"name":           anyString(n["name"]),
			"address":        nodeAddress(n),
			"enabled":        on,
			"used_raw_bytes": rawBytes[id],
			"agg_points":     aggPts[id],
		})
	}
	return gin.H{
		"paused":          cfg.Paused,
		"running":         mode == "icmp" && !cfg.Paused,
		"mode":            mode,
		"interval_ms":     cfg.IntervalMS,
		"packets_per_sec": cfg.PacketsPerSec,
		"max_nodes":       probeMaxEnabledNodes,
		"enabled_count":   enabledCount,
		"nodes":           list,
		"updated_at":      cfg.UpdatedAt,
	}
}

// postCollectorConfig 切换采集开关：全局暂停，或启用/停用某个节点。
func (s *Server) postCollectorConfig(c *gin.Context) {
	var body struct {
		Paused  *bool           `json:"paused"`
		NodeID  string          `json:"node_id"`
		Enabled *bool           `json:"enabled"`
		Nodes   map[string]bool `json:"nodes"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		s.fail(c, 400, err.Error())
		return
	}

	probeMu.Lock()
	cfg := collectorConfig{
		Paused:        probeCfg.Paused,
		IntervalMS:    probeCfg.IntervalMS,
		PacketsPerSec: probeCfg.PacketsPerSec,
		UpdatedAt:     probeCfg.UpdatedAt,
		Nodes:         map[string]bool{},
	}
	for k, v := range probeCfg.Nodes {
		cfg.Nodes[k] = v
	}
	probeMu.Unlock()

	if body.Paused != nil {
		cfg.Paused = *body.Paused
	}
	for id, on := range body.Nodes {
		if on {
			cfg.Nodes[id] = true
		} else {
			delete(cfg.Nodes, id)
		}
	}
	if body.NodeID != "" && body.Enabled != nil {
		if *body.Enabled {
			cfg.Nodes[body.NodeID] = true
		} else {
			delete(cfg.Nodes, body.NodeID)
		}
	}
	if countEnabled(cfg.Nodes) > probeMaxEnabledNodes {
		s.fail(c, 400, fmt.Sprintf("最多同时采集 %d 个节点", probeMaxEnabledNodes))
		return
	}
	cfg.UpdatedAt = time.Now().UTC().Format(time.RFC3339)

	probeMu.Lock()
	probeCfg = cfg
	probeMu.Unlock()

	if err := s.saveCollectorConfig(cfg); err != nil {
		s.fail(c, 500, err.Error())
		return
	}
	s.reconcileProbeTargets()
	s.ok(c, s.buildCollectorStatus())
}

// --- 回退：原始 ICMP 不可用时沿用旧的 30s busybox ping 采集 ---

func (s *Server) runLegacyCollector(interval time.Duration) {
	time.Sleep(5 * time.Second)
	s.collectConnectivityOnce()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		s.collectConnectivityOnce()
	}
}

func (s *Server) collectConnectivityOnce() {
	if !atomic.CompareAndSwapInt32(&connectivityCollectorBusy, 0, 1) {
		return
	}
	defer atomic.StoreInt32(&connectivityCollectorBusy, 0)
	defer func() {
		if r := recover(); r != nil {
			log.Printf("connectivity collector panic: %v", r)
		}
	}()
	results := probeNodes(s.currentNodes(), nil)
	s.recordConnectivityHealth(results)
}
