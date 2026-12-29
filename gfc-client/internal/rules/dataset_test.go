package rules

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
)

func testConfig(t *testing.T) *config.Config {
	t.Helper()
	base := t.TempDir()
	app := filepath.Join(base, "app")
	etc := filepath.Join(base, "data")
	lib := filepath.Join(base, "lib")
	for _, d := range []string{
		filepath.Join(app, "share", "rules"),
		filepath.Join(app, "share", "unbound", "conf.d"),
		etc, lib, filepath.Join(lib, "backups"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return &config.Config{Paths: config.Paths{
		Root:             app,
		Etc:              etc,
		Lib:              lib,
		RulesOverrideDir: filepath.Join(etc, "rules"),
		BackupsDir:       filepath.Join(lib, "backups"),
	}}
}

// serveDataset 起一个本地上游，返回其 URL。
func serveDataset(t *testing.T, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

const cnipFixture4 = `114.114.114.0/24
223.5.5.0/24
119.29.29.0/24
180.76.76.0/24
2001:250::/30
`

const cnipFixture8 = `114.114.114.0/24
223.5.5.0/24
119.29.29.0/24
180.76.76.0/24
36.0.0.0/22
42.0.0.0/22
101.0.0.0/22
116.0.0.0/22
`

func TestIsIPv4CIDR(t *testing.T) {
	cases := map[string]bool{
		"1.0.1.0/24":        true,
		"43.240.128.0/21":   true,
		"2001:250::/30":     false,
		"1.0.1.0":           false,
		"1.0.1.0/":          false,
		"/24":               false,
		"1.0.1.999/24":      false,
		"1.0.1.0/24 # note": false,
		"":                  false,
	}
	for in, want := range cases {
		if got := isIPv4CIDR(in); got != want {
			t.Errorf("isIPv4CIDR(%q)=%v want %v", in, got, want)
		}
	}
}

func TestNormalizeDomain(t *testing.T) {
	cases := map[string]string{
		"Baidu.COM.":  "baidu.com",
		" jszygs.com": "jszygs.com",
		"com.cn":      "com.cn",
	}
	for in, want := range cases {
		if got := normalizeDomain(in); got != want {
			t.Errorf("normalizeDomain(%q)=%q want %q", in, got, want)
		}
	}
}

func TestCountEntries(t *testing.T) {
	if n := countEntries(KindCNIP, []byte(cnipFixture4)); n != 4 {
		t.Errorf("cn_ip entries=%d want 4（IPv6 必须被忽略）", n)
	}
	conf := "forward-zone:\n    name: \"a.com\"\nforward-zone:\n    name: \"b.com\"\n"
	if n := countEntries(KindCNDomain, []byte(conf)); n != 2 {
		t.Errorf("cn_domain entries=%d want 2", n)
	}
}

func TestGenerateCNIPDropsIPv6(t *testing.T) {
	cfg := testConfig(t)
	oldMin, oldMax := cnipMinEntries, cnipMaxEntries
	cnipMinEntries, cnipMaxEntries = 4, 100
	defer func() { cnipMinEntries, cnipMaxEntries = oldMin, oldMax }()
	t.Setenv("GFC_CNIP_SOURCE", serveDataset(t, cnipFixture4))

	data, entries, _, err := New(cfg).Generate(KindCNIP)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if entries != 4 {
		t.Fatalf("entries=%d want 4", entries)
	}
	if strings.Contains(string(data), ":") {
		t.Fatalf("生成物不得包含 IPv6: %s", data)
	}
}

func TestGenerateCNIPRejectsShortList(t *testing.T) {
	cfg := testConfig(t)
	oldMin := cnipMinEntries
	cnipMinEntries = 5000
	defer func() { cnipMinEntries = oldMin }()
	t.Setenv("GFC_CNIP_SOURCE", serveDataset(t, cnipFixture4))
	if _, _, _, err := New(cfg).Generate(KindCNIP); err == nil {
		t.Fatal("条数不足时必须拒绝")
	}
}

func TestUpdateAppliesAndRollsBack(t *testing.T) {
	cfg := testConfig(t)
	oldMin, oldMax := cnipMinEntries, cnipMaxEntries
	cnipMinEntries, cnipMaxEntries = 4, 100
	defer func() { cnipMinEntries, cnipMaxEntries = oldMin, oldMax }()

	var applied []string
	t.Setenv("GFC_CNIP_SOURCE", serveDataset(t, cnipFixture4))
	m := New(cfg)
	m.SetApply(func(kind string) error {
		applied = append(applied, kind)
		return nil
	})

	res, err := m.UpdateDataset(KindCNIP, false)
	if err != nil {
		t.Fatalf("first update: %v", err)
	}
	if res["entries"] != 4 {
		t.Fatalf("entries=%v want 4", res["entries"])
	}
	override := filepath.Join(cfg.Paths.RulesOverrideDir, "china_ip_list.txt")
	if _, err := os.Stat(override); err != nil {
		t.Fatalf("覆盖层未写入: %v", err)
	}
	if len(applied) != 1 || applied[0] != KindCNIP {
		t.Fatalf("apply 调用记录=%v", applied)
	}

	// 条数从 4 涨到 8（+100%）必须被护栏拦住。
	t.Setenv("GFC_CNIP_SOURCE", serveDataset(t, cnipFixture8))
	if _, err := m.UpdateDataset(KindCNIP, false); err == nil {
		t.Fatal("变化超 50% 时未确认必须拒绝")
	}
	if _, err := m.UpdateDataset(KindCNIP, true); err != nil {
		t.Fatalf("confirm 后应允许: %v", err)
	}
	if got := m.ListBackups(KindCNIP); len(got) == 0 {
		t.Fatal("覆盖层已存在时应产生备份")
	}

	// 回滚：回到 4 条的版本。
	if _, err := m.RollbackDataset(KindCNIP); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	data, err := os.ReadFile(override)
	if err != nil {
		t.Fatal(err)
	}
	if n := countEntries(KindCNIP, data); n != 4 {
		t.Fatalf("回滚后 entries=%d want 4", n)
	}
}

func TestUpdateRollsBackWhenApplyFails(t *testing.T) {
	cfg := testConfig(t)
	oldMin, oldMax := cnipMinEntries, cnipMaxEntries
	cnipMinEntries, cnipMaxEntries = 4, 100
	defer func() { cnipMinEntries, cnipMaxEntries = oldMin, oldMax }()

	m := New(cfg)
	calls := 0
	m.SetApply(func(string) error {
		calls++
		if calls == 1 {
			return errors.New("nft 失败")
		}
		return nil
	})
	t.Setenv("GFC_CNIP_SOURCE", serveDataset(t, cnipFixture4))
	if _, err := m.UpdateDataset(KindCNIP, false); err == nil {
		t.Fatal("apply 失败时更新必须报错")
	}
	// 首次更新无历史版本 → 回滚应删掉覆盖层，避免留下"文件与集合不一致"。
	override := filepath.Join(cfg.Paths.RulesOverrideDir, "china_ip_list.txt")
	if _, err := os.Stat(override); !os.IsNotExist(err) {
		t.Fatalf("apply 失败后覆盖层应被清除，err=%v", err)
	}
	if calls < 2 {
		t.Fatalf("回滚后应重放一次 apply，calls=%d", calls)
	}
}

func TestUpdateWithoutApplyFuncRefuses(t *testing.T) {
	cfg := testConfig(t)
	oldMin, oldMax := cnipMinEntries, cnipMaxEntries
	cnipMinEntries, cnipMaxEntries = 4, 100
	defer func() { cnipMinEntries, cnipMaxEntries = oldMin, oldMax }()
	t.Setenv("GFC_CNIP_SOURCE", serveDataset(t, cnipFixture4))
	if _, err := New(cfg).UpdateDataset(KindCNIP, false); err == nil {
		t.Fatal("未注入 apply 时必须拒绝（否则文件与生效集合不一致）")
	}
}
