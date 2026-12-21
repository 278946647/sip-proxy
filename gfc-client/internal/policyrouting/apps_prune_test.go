package policyrouting

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	dir, err := os.MkdirTemp("", "gfc-pr-*")
	if err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return NewStore(&config.Config{Paths: config.Paths{Etc: dir}})
}

func mustSaveApps(t *testing.T, st *Store, apps []App) {
	t.Helper()
	if err := st.SaveApps(apps); err != nil {
		t.Fatalf("SaveApps: %v", err)
	}
}

func mustSavePolicies(t *testing.T, st *Store, policies []Policy) {
	t.Helper()
	if err := st.SaveAll(nil, policies); err != nil {
		t.Fatalf("SaveAll: %v", err)
	}
}

func appIDs(apps []App) map[string]struct{} {
	m := make(map[string]struct{}, len(apps))
	for _, a := range apps {
		m[a.ID] = struct{}{}
	}
	return m
}

// PruneObsoleteBuiltinApps 行为锁定：
//   - 弃用内置（Source=builtin 且不在 keep、未被引用）→ 删除
//   - 弃用内置但被策略引用 → 跳过（保留），计入 skipped
//   - keep 集合里的内置 → 保留
//   - manual / platform 应用 → 永不触碰
//   - 幂等：二次调用不再删除
func TestPruneObsoleteBuiltinApps(t *testing.T) {
	st := newTestStore(t)

	apps := []App{
		{ID: "app_cust_domestic", Name: "国内流量", Source: SourceBuiltin},          // keep
		{ID: "app_cust_openai", Name: "OpenAI", Source: SourceBuiltin},              // keep
		{ID: "app_cust_overseas", Name: "海外流量", Source: SourceBuiltin},          // 弃用，未引用 → 删
		{ID: "app_cust_tiktok", Name: "TikTok", Source: SourceBuiltin},              // 弃用，被引用 → 跳过
		{ID: "app_builtin_netflix", Name: "Netflix", Source: SourceBuiltin},         // 弃用，未引用 → 删
		{ID: "app_made_up", Name: "我自建的", Source: "manual"},                      // manual → 保留
		{ID: "platform_app_1", Name: "Microsoft 365", Source: "platform"},           // platform → 保留
	}
	mustSaveApps(t, st, apps)

	policies := []Policy{
		{ID: "ovr_cust_app_cust_tiktok", MatchAppID: "app_cust_tiktok", Action: "direct"},
	}
	mustSavePolicies(t, st, policies)

	keep := map[string]struct{}{
		"app_cust_domestic": {},
		"app_cust_openai":   {},
	}

	removed, skipped, err := PruneObsoleteBuiltinApps(st, keep)
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if removed != 2 {
		t.Fatalf("removed = %d, want 2 (overseas + netflix)", removed)
	}
	if skipped != 1 {
		t.Fatalf("skipped = %d, want 1 (tiktok referenced)", skipped)
	}

	got, _ := st.LoadApps()
	ids := appIDs(got)
	for _, want := range []string{"app_cust_domestic", "app_cust_openai", "app_cust_tiktok", "app_made_up", "platform_app_1"} {
		if _, ok := ids[want]; !ok {
			t.Errorf("expected %q to remain, got ids=%v", want, ids)
		}
	}
	for _, gone := range []string{"app_cust_overseas", "app_builtin_netflix"} {
		if _, ok := ids[gone]; ok {
			t.Errorf("expected %q to be pruned, got ids=%v", gone, ids)
		}
	}

	// 幂等：再跑一次应无删除
	r2, s2, err := PruneObsoleteBuiltinApps(st, keep)
	if err != nil {
		t.Fatalf("prune2: %v", err)
	}
	if r2 != 0 {
		t.Errorf("second prune removed = %d, want 0 (idempotent)", r2)
	}
	if s2 != 1 {
		t.Errorf("second prune skipped = %d, want 1 (tiktok still referenced)", s2)
	}
}

// SeedBuiltinApps 只补缺不覆盖：已存在同名/同 ID 不被复原，且新内置会被补入。
func TestSeedBuiltinAppsOnlyFillsMissing(t *testing.T) {
	st := newTestStore(t)
	// 预置一个用户改名后的同名应用，确认 seed 不会覆盖它。
	mustSaveApps(t, st, []App{
		{ID: "user_netflix", Name: "Netflix", Source: "manual", Domains: []string{"netflix.com"}},
	})
	n, err := SeedBuiltinApps(st, &config.Config{Paths: config.Paths{Etc: filepath.Join(t.TempDir(), "etc")}})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	// 测试环境无 CN 列表，国内流量（UseCNList）会被安全跳过；其余 4 个应补入。
	if n != 4 {
		t.Fatalf("seeded = %d, want 4", n)
	}
	got, _ := st.LoadApps()
	ids := appIDs(got)
	for _, id := range []string{"app_cust_windows_update", "app_cust_onedrive_sharepoint", "app_cust_openai", "app_cust_apple"} {
		if _, ok := ids[id]; !ok {
			t.Errorf("expected builtin %q seeded, got ids=%v", id, ids)
		}
	}
	if _, ok := ids["app_cust_domestic"]; ok {
		t.Errorf("domestic should be skipped without CN list, got ids=%v", ids)
	}
}
