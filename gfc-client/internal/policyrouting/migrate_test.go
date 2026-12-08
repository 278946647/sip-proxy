package policyrouting

import (
	"path/filepath"
	"sort"
	"testing"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
	"github.com/278946647/sip-proxy/gfc-client/internal/objects"
)

func testMigrateCfg(t *testing.T) *config.Config {
	t.Helper()
	dir := t.TempDir()
	return &config.Config{Paths: config.Paths{
		Etc:         dir,
		ObjectsFile: filepath.Join(dir, "objects.json"),
	}}
}

func TestImportLegacyObjects_MappingAndIdempotency(t *testing.T) {
	cfg := testMigrateCfg(t)
	st := NewStore(cfg)
	objs := objects.NewManager(cfg)

	mustCreate := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	mustCreate(objs.CreateAddress(objects.Address{Base: objects.Base{ID: "a1", Name: "办公网段"}, Kind: objects.KindSubnet, CIDR: "10.0.0.0/24", Action: "direct"}))
	mustCreate(objs.CreateAddress(objects.Address{Base: objects.Base{ID: "a2", Name: "内网域名"}, Kind: objects.KindFQDN, Domain: "corp.example.com"}))
	mustCreate(objs.CreateAddress(objects.Address{Base: objects.Base{ID: "a3", Name: "某国IP段"}, Kind: objects.KindGeoIP, CountryCode: "US"}))
	mustCreate(objs.CreateAddress(objects.Address{Base: objects.Base{ID: "a4", Name: "某范围"}, Kind: objects.KindRange, StartIP: "192.168.1.1", EndIP: "192.168.1.5"}))
	mustCreate(objs.CreateApp(objects.AppEntry{Base: objects.Base{ID: "app1", Name: "某视频"}, Kind: "proxy", Category: "video", Domains: []string{"video.example.com"}, Subnets: []string{"1.2.3.0/24"}}))
	mustCreate(objs.CreateAddress(objects.Address{Base: objects.Base{ID: "m1", Name: "m1"}, Kind: objects.KindSubnet, CIDR: "192.168.1.0/24"}))
	mustCreate(objs.CreateAddress(objects.Address{Base: objects.Base{ID: "m2", Name: "m2"}, Kind: objects.KindFQDN, Domain: "mixed.example.com"}))
	mustCreate(objs.CreateGroup(objects.AddressGroup{Base: objects.Base{ID: "g1", Name: "混合组"}, MemberIDs: []string{"m1", "m2"}}))

	n, err := ImportLegacyObjects(st, objs)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if n == 0 {
		t.Fatal("expected imported groups")
	}

	groups, _, err := st.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]Group{}
	for _, g := range groups {
		byID[g.ID] = g
	}

	if g, ok := byID["imp_addr_a1"]; !ok || g.Kind != KindDstCIDR || len(g.Members) != 1 || g.Members[0] != "10.0.0.0/24" {
		t.Fatalf("subnet mapping wrong: %+v", g)
	}
	if g, ok := byID["imp_addr_a2"]; !ok || g.Kind != KindDomain || len(g.Members) != 1 || g.Members[0] != "corp.example.com" {
		t.Fatalf("fqdn mapping wrong: %+v", g)
	}
	if _, ok := byID["imp_addr_a3"]; ok {
		t.Fatal("geoip should be skipped")
	}
	if g, ok := byID["imp_addr_a4"]; !ok || g.Kind != KindDstCIDR || len(g.Members) == 0 {
		t.Fatalf("range mapping wrong: %+v", g)
	}
	if g, ok := byID["imp_app_dom_app1"]; !ok || g.Kind != KindDomain || len(g.Members) != 1 {
		t.Fatalf("app domain mapping wrong: %+v", g)
	}
	if g, ok := byID["imp_app_cidr_app1"]; !ok || g.Kind != KindDstCIDR {
		t.Fatalf("app cidr mapping wrong: %+v", g)
	}
	if _, ok := byID["imp_grp_cidr_g1"]; !ok {
		t.Fatal("group cidr split missing")
	}
	if _, ok := byID["imp_grp_dom_g1"]; !ok {
		t.Fatal("group domain split missing")
	}
	for _, g := range groups {
		if g.Source != SourceLegacyImport {
			t.Fatalf("group %s missing legacy marker: %+v", g.ID, g)
		}
		if g.LegacyID == "" {
			t.Fatalf("group %s missing legacy_id", g.ID)
		}
	}

	// Idempotency: second import must yield identical group IDs.
	first := sortedGroupIDs(groups)
	if _, err := ImportLegacyObjects(st, objs); err != nil {
		t.Fatal(err)
	}
	groups2, _, _ := st.LoadAll()
	if second := sortedGroupIDs(groups2); !equalStringSlice(first, second) {
		t.Fatalf("not idempotent: %v vs %v", first, second)
	}
}

func TestImportLegacyObjects_NeverTouchesManual(t *testing.T) {
	cfg := testMigrateCfg(t)
	st := NewStore(cfg)
	objs := objects.NewManager(cfg)
	if _, err := objs.CreateAddress(objects.Address{Base: objects.Base{ID: "a1", Name: "A1"}, Kind: objects.KindSubnet, CIDR: "10.0.0.0/8"}); err != nil {
		t.Fatal(err)
	}
	manual := Group{ID: "g_manual", Name: "用户自建", Kind: KindDstCIDR, Members: []string{"172.16.0.0/12"}, Source: SourceManual}
	if err := st.SaveAll([]Group{manual}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportLegacyObjects(st, objs); err != nil {
		t.Fatal(err)
	}
	groups, _, _ := st.LoadAll()
	var found bool
	for _, g := range groups {
		if g.ID == "g_manual" {
			found = true
			if g.Name != "用户自建" || g.Source != SourceManual || len(g.Members) != 1 || g.Members[0] != "172.16.0.0/12" {
				t.Fatalf("manual group mutated: %+v", g)
			}
		}
	}
	if !found {
		t.Fatal("manual group disappeared after import")
	}
}

func TestImportLegacyObjects_ReferencedStaleKept(t *testing.T) {
	cfg := testMigrateCfg(t)
	st := NewStore(cfg)
	objs := objects.NewManager(cfg) // empty objects
	stale := Group{ID: "imp_addr_gone", Name: "已删旧对象", Kind: KindDstCIDR, Members: []string{"9.9.9.0/24"}, Source: SourceLegacyImport, LegacyID: "gone"}
	pol := Policy{ID: "p1", Name: "P1", Action: ActionDirect, MatchDstGroupID: "imp_addr_gone"}
	if err := st.SaveAll([]Group{stale}, []Policy{pol}); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportLegacyObjects(st, objs); err != nil {
		t.Fatal(err)
	}
	groups, policies, _ := st.LoadAll()
	if len(policies) != 1 {
		t.Fatalf("policy was mutated: %+v", policies)
	}
	var found bool
	for _, g := range groups {
		if g.ID == "imp_addr_gone" {
			found = true
		}
	}
	if !found {
		t.Fatal("referenced stale imported group was dropped, orphaning the policy")
	}
}

func sortedGroupIDs(groups []Group) []string {
	out := make([]string, 0, len(groups))
	for _, g := range groups {
		out = append(out, g.ID)
	}
	sort.Strings(out)
	return out
}

func equalStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
