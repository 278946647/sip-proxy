package api

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/278946647/sip-proxy/gfc-client/internal/envfile"
	"github.com/278946647/sip-proxy/gfc-client/internal/platform"
)

// 时区选项：IANA 名称用于 Go（内置 tzdata），POSIX 字符串用于无 zoneinfo 的
// busybox/logread 与 UCI system.timezone。
type timezoneOption struct {
	Zone  string `json:"zone"`
	Posix string `json:"timezone"`
	Label string `json:"label"`
}

var timezoneOptions = []timezoneOption{
	{Zone: "Asia/Shanghai", Posix: "CST-8", Label: "中国标准时间 Asia/Shanghai (UTC+8)"},
	{Zone: "Asia/Hong_Kong", Posix: "HKT-8", Label: "香港 Asia/Hong_Kong (UTC+8)"},
	{Zone: "Asia/Taipei", Posix: "CST-8", Label: "台北 Asia/Taipei (UTC+8)"},
	{Zone: "Asia/Tokyo", Posix: "JST-9", Label: "东京 Asia/Tokyo (UTC+9)"},
	{Zone: "Asia/Seoul", Posix: "KST-9", Label: "首尔 Asia/Seoul (UTC+9)"},
	{Zone: "Asia/Singapore", Posix: "SGT-8", Label: "新加坡 Asia/Singapore (UTC+8)"},
	{Zone: "Asia/Bangkok", Posix: "ICT-7", Label: "曼谷 Asia/Bangkok (UTC+7)"},
	{Zone: "Asia/Kolkata", Posix: "IST-5:30", Label: "印度 Asia/Kolkata (UTC+5:30)"},
	{Zone: "Asia/Dubai", Posix: "GST-4", Label: "迪拜 Asia/Dubai (UTC+4)"},
	{Zone: "Europe/London", Posix: "GMT0BST,M3.5.0/1,M10.5.0", Label: "伦敦 Europe/London"},
	{Zone: "Europe/Berlin", Posix: "CET-1CEST,M3.5.0,M10.5.0/3", Label: "柏林 Europe/Berlin"},
	{Zone: "Europe/Moscow", Posix: "MSK-3", Label: "莫斯科 Europe/Moscow (UTC+3)"},
	{Zone: "America/New_York", Posix: "EST5EDT,M3.2.0,M11.1.0", Label: "纽约 America/New_York"},
	{Zone: "America/Chicago", Posix: "CST6CDT,M3.2.0,M11.1.0", Label: "芝加哥 America/Chicago"},
	{Zone: "America/Denver", Posix: "MST7MDT,M3.2.0,M11.1.0", Label: "丹佛 America/Denver"},
	{Zone: "America/Los_Angeles", Posix: "PST8PDT,M3.2.0,M11.1.0", Label: "洛杉矶 America/Los_Angeles"},
	{Zone: "Australia/Sydney", Posix: "AEST-10AEDT,M10.1.0,M4.1.0/3", Label: "悉尼 Australia/Sydney"},
	{Zone: "Pacific/Auckland", Posix: "NZST-12NZDT,M9.5.0,M4.1.0/3", Label: "奥克兰 Pacific/Auckland"},
	{Zone: "UTC", Posix: "UTC0", Label: "协调世界时 UTC"},
}

func timezoneByZone(zone string) (timezoneOption, bool) {
	for _, opt := range timezoneOptions {
		if opt.Zone == zone {
			return opt, true
		}
	}
	return timezoneOption{}, false
}

func uciGet(path string) string {
	out, err := exec.Command("uci", "-q", "get", path).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// currentTimezone 读取设备当前时区（UCI 优先，回退进程环境）。
func currentTimezone() (string, string) {
	zone := uciGet("system.@system[0].zonename")
	posix := uciGet("system.@system[0].timezone")
	if zone == "" {
		zone = strings.TrimSpace(os.Getenv("GFC_TZ_NAME"))
	}
	if posix == "" {
		posix = strings.TrimSpace(os.Getenv("TZ"))
	}
	if zone == "" {
		zone = "UTC"
	}
	if posix == "" {
		posix = "UTC0"
	}
	return zone, posix
}

func (s *Server) getSystemTime(c *gin.Context) {
	now := time.Now()
	zone, posix := currentTimezone()
	s.ok(c, gin.H{
		"epoch":       now.Unix(),
		"local":       now.Format("2006-01-02 15:04:05"),
		"utc":         now.UTC().Format("2006-01-02 15:04:05"),
		"zonename":    zone,
		"timezone":    posix,
		"ntp_enabled": uciGet("system.ntp.enabled") == "1",
		"options":     timezoneOptions,
	})
}

func (s *Server) putSystemTime(c *gin.Context) {
	var body struct {
		Zonename string `json:"zonename"`
		Epoch    *int64 `json:"epoch"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		s.fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if body.Zonename == "" && body.Epoch == nil {
		s.fail(c, http.StatusBadRequest, "没有需要修改的内容")
		return
	}

	out := gin.H{}
	if body.Zonename != "" {
		opt, ok := timezoneByZone(body.Zonename)
		if !ok {
			s.fail(c, http.StatusBadRequest, "不支持的时区: "+body.Zonename)
			return
		}
		if err := s.applyDeviceTimezone(opt); err != nil {
			s.fail(c, http.StatusInternalServerError, err.Error())
			return
		}
		out["zonename"] = opt.Zone
		out["timezone"] = opt.Posix
	}

	if body.Epoch != nil {
		ts := *body.Epoch
		if ts < 946684800 || ts > 4102444800 {
			s.fail(c, http.StatusBadRequest, "时间超出允许范围")
			return
		}
		target := time.Unix(ts, 0).In(time.Local)
		if raw, err := exec.Command("date", "-s", target.Format("2006-01-02 15:04:05")).CombinedOutput(); err != nil {
			s.fail(c, http.StatusInternalServerError, "设置时间失败: "+strings.TrimSpace(string(raw)))
			return
		}
		out["time_set"] = true
	}

	now := time.Now()
	out["epoch"] = now.Unix()
	out["local"] = now.Format("2006-01-02 15:04:05")
	out["utc"] = now.UTC().Format("2006-01-02 15:04:05")
	s.ok(c, out)
}

// applyDeviceTimezone 持久化时区并立即生效。
func (s *Server) applyDeviceTimezone(opt timezoneOption) error {
	if platform.IsOpenWrt() {
		for _, args := range [][]string{
			{"uci", "set", "system.@system[0].zonename=" + opt.Zone},
			{"uci", "set", "system.@system[0].timezone=" + opt.Posix},
			{"uci", "commit", "system"},
		} {
			if raw, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
				return fmt.Errorf("%s: %s", strings.Join(args, " "), strings.TrimSpace(string(raw)))
			}
		}
		// busybox/logread 读取 /etc/TZ；init.d/system 会据此刷新 /tmp/TZ。
		if err := os.WriteFile("/etc/TZ", []byte(opt.Posix+"\n"), 0o644); err != nil {
			return fmt.Errorf("写入 /etc/TZ: %w", err)
		}
		_ = os.WriteFile("/tmp/TZ", []byte(opt.Posix+"\n"), 0o644)
		// 同步内核时区；hwclock 不可用时忽略失败，UCI 与 TZ 已落盘。
		if raw, err := exec.Command("/etc/init.d/system", "reload").CombinedOutput(); err != nil {
			log.Printf("timezone: system reload: %v (%s)", err, strings.TrimSpace(string(raw)))
		}
	}

	// 进程内立即生效：Go 用 IANA 名称（内置 tzdata），子进程用 POSIX 字符串。
	if loc, err := time.LoadLocation(opt.Zone); err == nil {
		time.Local = loc
	}
	_ = os.Setenv("TZ", opt.Posix)
	_ = os.Setenv("GFC_TZ_NAME", opt.Zone)

	if platform.IsOpenWrt() {
		if err := envfile.Set(s.cfg.Paths.EnvFile, "TZ", opt.Posix); err != nil {
			return fmt.Errorf("写入 gfc.env TZ: %w", err)
		}
		if err := envfile.Set(s.cfg.Paths.EnvFile, "GFC_TZ_NAME", opt.Zone); err != nil {
			return fmt.Errorf("写入 gfc.env GFC_TZ_NAME: %w", err)
		}
	}
	return nil
}
