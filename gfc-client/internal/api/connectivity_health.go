package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	healthRetention  = 24 * time.Hour // 样本保留窗口（1 天）
	healthMaxSamples = 3000           // 单节点样本上限，防止状态文件膨胀
	healthEventLimit = 100
)

type healthSample struct {
	At          string  `json:"at"`
	OK          bool    `json:"ok"`
	LatencyMS   int64   `json:"latency_ms"`
	LossRate    float64 `json:"loss_rate"`
	PacketCount int     `json:"packet_count"`
	Error       string  `json:"error,omitempty"`
}

type healthNode struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Address   string         `json:"address"`
	Protocol  string         `json:"protocol"`
	Port      int            `json:"port"`
	Endpoints []nodeEndpoint `json:"endpoints,omitempty"`
	Samples   []healthSample `json:"samples"`
}

type healthEvent struct {
	At        string `json:"at"`
	GroupID   string `json:"group_id"`
	GroupName string `json:"group_name"`
	From      string `json:"from"`
	To        string `json:"to"`
}

type healthFileData struct {
	Nodes      map[string]*healthNode `json:"nodes"`
	Events     []healthEvent          `json:"events"`
	Selections map[string]string      `json:"selections"`
	LastCheck  string                 `json:"last_check"`
}

type connectivityHealthNode struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Address   string         `json:"address"`
	Protocol  string         `json:"protocol"`
	Port      int            `json:"port"`
	Endpoints []nodeEndpoint `json:"endpoints,omitempty"`
	Latest    *healthSample  `json:"latest,omitempty"`
	Samples   []healthSample `json:"samples"`
	Success   int            `json:"success"`
	Total     int            `json:"total"`
}

type connectivityHealthSnapshot struct {
	Nodes     []connectivityHealthNode `json:"nodes"`
	Events    []healthEvent            `json:"events"`
	LastCheck string                   `json:"last_check"`
}

var connectivityHealthMu sync.Mutex

func (s *Server) healthPath() string {
	return filepath.Join(s.cfg.Paths.Etc, "connectivity-health.json")
}

func (s *Server) loadHealthLocked() healthFileData {
	var data healthFileData
	raw, err := os.ReadFile(s.healthPath())
	if err != nil {
		return healthFileData{Nodes: map[string]*healthNode{}, Selections: map[string]string{}}
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return healthFileData{Nodes: map[string]*healthNode{}, Selections: map[string]string{}}
	}
	if data.Nodes == nil {
		data.Nodes = map[string]*healthNode{}
	}
	if data.Selections == nil {
		data.Selections = map[string]string{}
	}
	return data
}

func (s *Server) saveHealthLocked(data healthFileData) error {
	if err := os.MkdirAll(filepath.Dir(s.healthPath()), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.healthPath() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.healthPath())
}

// recordConnectivityHealth appends probe samples (loss rate + latency) to the
// 24h rolling health window. It never modifies node or platform configuration.
func (s *Server) recordConnectivityHealth(results []nodeLatencyResult) connectivityHealthSnapshot {
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	cutoff := now.Add(-healthRetention)

	connectivityHealthMu.Lock()
	defer connectivityHealthMu.Unlock()

	data := s.loadHealthLocked()
	for _, r := range results {
		if r.ID == "" {
			continue
		}
		n := data.Nodes[r.ID]
		if n == nil {
			n = &healthNode{ID: r.ID}
			data.Nodes[r.ID] = n
		}
		n.Name = r.Name
		n.Address = r.Address
		n.Protocol = r.Protocol
		n.Port = r.Port
		n.Endpoints = append([]nodeEndpoint(nil), r.Endpoints...)
		n.Samples = append(n.Samples, healthSample{
			At: nowStr, OK: r.OK, LatencyMS: r.LatencyMS,
			LossRate: r.LossRate, PacketCount: r.PacketCount, Error: r.Error,
		})
		n.Samples = pruneHealthSamples(n.Samples, cutoff)
	}
	data.LastCheck = nowStr
	_ = s.saveHealthLocked(data)

	return buildHealthSnapshot(data)
}

// pruneHealthSamples drops samples older than the retention window and enforces
// the per-node sample cap (oldest first).
func pruneHealthSamples(samples []healthSample, cutoff time.Time) []healthSample {
	out := samples[:0]
	for _, s := range samples {
		t, err := time.Parse(time.RFC3339, s.At)
		if err != nil || t.After(cutoff) {
			out = append(out, s)
		}
	}
	if len(out) > healthMaxSamples {
		out = out[len(out)-healthMaxSamples:]
	}
	return out
}

func buildHealthSnapshot(data healthFileData) connectivityHealthSnapshot {
	nodes := make([]connectivityHealthNode, 0, len(data.Nodes))
	for _, n := range data.Nodes {
		out := connectivityHealthNode{
			ID: n.ID, Name: n.Name, Address: n.Address, Protocol: n.Protocol, Port: n.Port,
			Endpoints: append([]nodeEndpoint(nil), n.Endpoints...),
			Samples:   append([]healthSample(nil), n.Samples...),
		}
		out.Total = len(n.Samples)
		for _, s := range n.Samples {
			if s.OK {
				out.Success++
			}
		}
		if len(n.Samples) > 0 {
			latest := n.Samples[len(n.Samples)-1]
			out.Latest = &latest
		}
		nodes = append(nodes, out)
	}
	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].Name == nodes[j].Name {
			return nodes[i].ID < nodes[j].ID
		}
		return nodes[i].Name < nodes[j].Name
	})

	events := make([]healthEvent, 0, len(data.Events))
	events = append(events, data.Events...)
	for i, j := 0, len(events)-1; i < j; i, j = i+1, j-1 {
		events[i], events[j] = events[j], events[i]
	}
	return connectivityHealthSnapshot{Nodes: nodes, Events: events, LastCheck: data.LastCheck}
}

func (s *Server) getConnectivityHealth(c *gin.Context) {
	connectivityHealthMu.Lock()
	data := s.loadHealthLocked()
	connectivityHealthMu.Unlock()
	s.ok(c, buildHealthSnapshot(data))
}
