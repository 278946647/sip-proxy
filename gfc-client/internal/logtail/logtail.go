package logtail

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
	"github.com/278946647/sip-proxy/gfc-client/internal/platform"
)

var logFiles = map[string]string{
	"agent":    "gfc-agent.log",
	"sing-box": "sing-box.log",
	"unbound":  "unbound.log",
	"api":      "gfc-api.log",
	"web":      "gfc-api.log",
}

// Options 是日志查询的过滤条件。
type Options struct {
	Service string // 服务名（子串匹配，awg/firewall/system 为逻辑分组）
	Level   string // 最低级别：debug/info/notice/warn/error
	Query   string // 关键字（大小写不敏感）
	Lines   int    // 返回条数
	Compact bool   // 精简模式：隐藏心跳类噪音
	Events  bool   // 只看关键事件
}

// Entry 是一行结构化日志。
type Entry struct {
	Time    string `json:"time"`
	Level   string `json:"level"`
	Service string `json:"service"`
	Message string `json:"message"`
	Raw     string `json:"raw"`
}

var (
	syslogRe = regexp.MustCompile(`^([A-Z][a-z]{2}\s+[A-Z][a-z]{2}\s+\d+\s+\d{2}:\d{2}:\d{2}(?:\s+\d{4})?)\s+(\w+)\.(\w+)\s+([^:]+):\s?(.*)$`)
	eventRe  = regexp.MustCompile(`(?i)(error|failed|failure|timeout|timed out|refused|unreachable|handshake|rollback|restart|denied|no space|out of memory|\boom\b|link (down|up)|carrier|disconnect|reconnect|upgrade|panic|fatal|cannot|unable|失败|错误|异常|超时|断开|握手|回滚|重启|升级|缺失|恢复)`)
)

// Query 读取日志并按服务、级别、关键字、模式过滤。
func Query(cfg *config.Config, opt Options) map[string]any {
	if opt.Lines <= 0 {
		opt.Lines = 200
	}
	if opt.Lines > 1000 {
		opt.Lines = 1000
	}
	var raw []string
	source := "logread"
	if platform.IsOpenWrt() {
		n := opt.Lines * 4
		if n < 400 {
			n = 400
		}
		if n > 4000 {
			n = 4000
		}
		out, err := exec.Command("logread", "-l", strconv.Itoa(n)).CombinedOutput()
		if err != nil {
			return map[string]any{
				"service": opt.Service, "source": source,
				"error": strings.TrimSpace(string(out)),
				"lines": []string{}, "entries": []Entry{},
			}
		}
		raw = strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	} else {
		name, ok := logFiles[opt.Service]
		if !ok {
			name = "gfc-api.log"
		}
		path := filepath.Join(cfg.Paths.Log, name)
		source = path
		content, err := tailFile(path, opt.Lines*4)
		if err != nil {
			return map[string]any{
				"service": opt.Service, "path": path,
				"error": err.Error(),
				"lines": []string{}, "entries": []Entry{},
			}
		}
		raw = content
	}

	entries := make([]Entry, 0, len(raw))
	for _, line := range raw {
		if line == "" {
			continue
		}
		e := parseLine(line)
		if !matchService(opt.Service, e) {
			continue
		}
		if !matchLevel(opt.Level, e.Level) {
			continue
		}
		if opt.Compact && isNoise(e) {
			continue
		}
		if opt.Events && !eventRe.MatchString(e.Message) {
			continue
		}
		if q := strings.TrimSpace(opt.Query); q != "" &&
			!strings.Contains(strings.ToLower(e.Raw), strings.ToLower(q)) {
			continue
		}
		entries = append(entries, e)
	}
	if len(entries) > opt.Lines {
		entries = entries[len(entries)-opt.Lines:]
	}
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		lines = append(lines, e.Raw)
	}
	return map[string]any{
		"service": opt.Service,
		"source":  source,
		"total":   len(entries),
		"entries": entries,
		"lines":   lines,
	}
}

func parseLine(line string) Entry {
	e := Entry{Raw: line, Level: "info", Message: line}
	m := syslogRe.FindStringSubmatch(line)
	if len(m) != 6 {
		return e
	}
	e.Time = m[1]
	e.Level = normalizeLevel(m[3])
	svc := strings.TrimSpace(m[4])
	if i := strings.Index(svc, "["); i > 0 {
		svc = svc[:i]
	}
	e.Service = svc
	e.Message = m[5]
	return e
}

func normalizeLevel(l string) string {
	switch strings.ToLower(l) {
	case "warning":
		return "warn"
	case "err":
		return "error"
	}
	return strings.ToLower(l)
}

func levelRank(l string) int {
	switch strings.ToLower(l) {
	case "debug":
		return 0
	case "info":
		return 1
	case "notice":
		return 2
	case "warn", "warning":
		return 3
	case "error", "err":
		return 4
	case "crit", "critical":
		return 5
	case "alert":
		return 6
	case "emerg", "emergency":
		return 7
	}
	return 1
}

func matchLevel(min, level string) bool {
	min = strings.ToLower(strings.TrimSpace(min))
	if min == "" || min == "all" {
		return true
	}
	return levelRank(level) >= levelRank(min)
}

func matchService(filter string, e Entry) bool {
	f := strings.ToLower(strings.TrimSpace(filter))
	if f == "" || f == "all" {
		return true
	}
	hay := strings.ToLower(e.Service + " " + e.Raw)
	switch f {
	case "awg":
		return strings.Contains(hay, "awg") || strings.Contains(hay, "amnezia") || strings.Contains(hay, "wireguard")
	case "firewall":
		return strings.Contains(hay, "firewall") || strings.Contains(hay, "nft") || strings.Contains(hay, "kmod")
	case "system":
		switch e.Service {
		case "kernel", "procd", "sysinit", "netifd", "hotplug":
			return true
		}
		return false
	default:
		return strings.Contains(hay, f)
	}
}

func isNoise(e Entry) bool {
	l := strings.ToLower(e.Raw)
	for _, p := range []string{
		"reverse ssh: reverse ssh disabled",
		"heartbeat ok",
		"no changes",
		"already applied",
	} {
		if strings.Contains(l, p) {
			return true
		}
	}
	return false
}

func tailFile(path string, n int) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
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
