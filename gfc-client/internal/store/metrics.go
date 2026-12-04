package store

import (
	"database/sql"
	"time"
)

const systemMetricsRetention = 7 * 24 * time.Hour

// SystemMetric 是每分钟一次的系统资源快照，供 Dashboard 历史趋势图使用。
type SystemMetric struct {
	TS         int64
	CPUPercent float64
	MemPercent float64
	DiskPercent float64
}

// InsertSystemMetric 写入一条系统指标快照。ts 取分钟级（向下取整），
// 主键去重，避免多个进程重复写入同一分钟。
func (s *Store) InsertSystemMetric(cpu, mem, disk float64, at time.Time) error {
	ts := at.UTC().Truncate(time.Minute).Unix()
	if _, err := s.db.Exec(
		`INSERT OR REPLACE INTO system_metrics (ts, cpu_percent, mem_percent, disk_percent) VALUES (?, ?, ?, ?)`,
		ts, cpu, mem, disk,
	); err != nil {
		return err
	}
	cutoff := time.Now().UTC().Add(-systemMetricsRetention).Unix()
	_, _ = s.db.Exec(`DELETE FROM system_metrics WHERE ts < ?`, cutoff)
	return nil
}

// ListSystemMetrics 返回 since 之后的系统指标，按时间升序。
func (s *Store) ListSystemMetrics(since time.Time) ([]SystemMetric, error) {
	rows, err := s.db.Query(
		`SELECT ts, cpu_percent, mem_percent, disk_percent FROM system_metrics WHERE ts >= ? ORDER BY ts ASC`,
		since.UTC().Unix(),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SystemMetric
	for rows.Next() {
		var m SystemMetric
		var cpu, mem, disk sql.NullFloat64
		if err := rows.Scan(&m.TS, &cpu, &mem, &disk); err != nil {
			return nil, err
		}
		if cpu.Valid {
			m.CPUPercent = cpu.Float64
		}
		if mem.Valid {
			m.MemPercent = mem.Float64
		}
		if disk.Valid {
			m.DiskPercent = disk.Float64
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
