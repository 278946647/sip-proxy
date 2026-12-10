package metrics

import (
	"sync"
	"time"

	"github.com/278946647/sip-proxy/gfc-client/internal/stats"
)

const (
	// RingInterval 是内存采样的间隔；RingWindow 是内存环覆盖的时长。
	RingInterval = 5 * time.Second
	RingWindow   = time.Hour
)

// Sample 是一条 5 秒粒度的系统指标采样。
type Sample struct {
	TS   int64
	CPU  float64
	Mem  float64
	Disk float64
}

var (
	ringMu     sync.RWMutex
	ringPoints []Sample
	ringOnce   sync.Once
)

// StartRing 启动 5 秒粒度的内存采样环，供 Dashboard 1 小时内的趋势图使用。
// 只读内存，不写闪存；分钟级历史仍由 SystemRecorder 落库。
func StartRing() {
	ringOnce.Do(func() {
		go func() {
			sampleRing()
			t := time.NewTicker(RingInterval)
			defer t.Stop()
			for range t.C {
				sampleRing()
			}
		}()
	})
}

// RingSince 返回 cutoff 之后的采样（时间升序）。
func RingSince(cutoff int64) []Sample {
	ringMu.RLock()
	defer ringMu.RUnlock()
	out := make([]Sample, 0, len(ringPoints))
	for _, p := range ringPoints {
		if p.TS >= cutoff {
			out = append(out, p)
		}
	}
	return out
}

func sampleRing() {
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
	now := time.Now()
	cutoff := now.Add(-RingWindow).Unix()
	ringMu.Lock()
	ringPoints = append(ringPoints, Sample{TS: now.Unix(), CPU: cpu, Mem: mem, Disk: disk})
	trim := 0
	for trim < len(ringPoints) && ringPoints[trim].TS < cutoff {
		trim++
	}
	if trim > 0 {
		ringPoints = append([]Sample(nil), ringPoints[trim:]...)
	}
	ringMu.Unlock()
}
