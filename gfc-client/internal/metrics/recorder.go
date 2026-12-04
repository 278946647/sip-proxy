package metrics

import (
	"log"
	"time"

	"github.com/278946647/sip-proxy/gfc-client/internal/stats"
	"github.com/278946647/sip-proxy/gfc-client/internal/store"
)

// SystemRecorder 每分钟采集一次 CPU/内存/磁盘占用，写入 SQLite，
// 供 Dashboard 展示历史趋势（最长 7 天）。
type SystemRecorder struct {
	store *store.Store
}

func NewSystemRecorder(st *store.Store) *SystemRecorder {
	return &SystemRecorder{store: st}
}

// Run 阻塞运行；调用方用 goroutine 启动。
func (r *SystemRecorder) Run() {
	r.tick() // 启动即采一次，避免首分钟空白
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		r.tick()
	}
}

func (r *SystemRecorder) tick() {
	sys := stats.System()
	cpu, _ := sys["cpu_percent"].(float64)
	mem := 0.0
	if m, ok := sys["memory"].(map[string]any); ok {
		if p, ok := m["used_percent"].(float64); ok {
			mem = p
		}
	}
	disk := 0.0
	if d, ok := sys["disk"].(map[string]any); ok {
		if p, ok := d["used_percent"].(float64); ok {
			disk = p
		}
	}
	if err := r.store.InsertSystemMetric(cpu, mem, disk, time.Now()); err != nil {
		log.Printf("system metrics recorder: %v", err)
	}
}
