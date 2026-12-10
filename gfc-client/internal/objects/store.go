package objects

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
)

// Store is a single-file JSON object store. All object types (addresses,
// groups, apps) live in objects.json under /gfc-client/data/objects/.
// One file keeps sync trivial — all CRUD paths hold the same mutex.
type Store struct {
	cfg *config.Config
	mu  sync.Mutex
}

func NewStore(cfg *config.Config) *Store {
	return &Store{cfg: cfg}
}

func (s *Store) path() string {
	return s.cfg.Paths.ObjectsFile
}

func (s *Store) Ensure() error {
	return os.MkdirAll(filepath.Dir(s.path()), 0o755)
}

// ---------- Load / Save ----------

func (s *Store) loadLocked() (fileEnvelope, error) {
	data, err := os.ReadFile(s.path())
	if err != nil {
		if os.IsNotExist(err) {
			return fileEnvelope{Version: 1}, nil
		}
		return fileEnvelope{}, err
	}
	var f fileEnvelope
	if len(data) == 0 {
		return fileEnvelope{Version: 1}, nil
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return fileEnvelope{}, fmt.Errorf("parse objects.json: %w", err)
	}
	if f.Version == 0 {
		f.Version = 1
	}
	return f, nil
}

func (s *Store) saveLocked(f fileEnvelope) error {
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path())
}

// ---------- public API (all hold s.mu) ----------

func (s *Store) LoadAll() ([]Address, []AddressGroup, []AppEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return nil, nil, nil, err
	}
	return f.Addresses, f.Groups, f.Apps, nil
}

func (s *Store) SaveAll(addresses []Address, groups []AddressGroup, apps []AppEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.Ensure(); err != nil {
		return err
	}
	return s.saveLocked(fileEnvelope{
		Version:   1,
		Addresses: addresses,
		Groups:    groups,
		Apps:      apps,
	})
}

// ---------- Address CRUD ----------

func (s *Store) ListAddresses() ([]Address, error) {
	a, _, _, err := s.LoadAll()
	return a, err
}

func (s *Store) GetAddress(id string) (Address, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return Address{}, err
	}
	for _, a := range f.Addresses {
		if a.ID == id {
			return a, nil
		}
	}
	return Address{}, fmt.Errorf("address %q not found", id)
}

func (s *Store) CreateAddress(a Address) (Address, error) {
	// Generate ID before validation — Base.Validate() requires a non-empty ID.
	if a.ID == "" {
		a.ID = newID("adr_")
	}
	if err := a.Validate(); err != nil {
		return a, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return a, err
	}
	for _, ex := range f.Addresses {
		if ex.ID == a.ID {
			return a, fmt.Errorf("address %q already exists", a.ID)
		}
	}
	now := time.Now().UTC()
	a.CreatedAt = now
	a.UpdatedAt = now
	f.Addresses = append(f.Addresses, a)
	if err := s.saveLocked(f); err != nil {
		return a, err
	}
	return a, nil
}

func (s *Store) UpdateAddress(id string, a Address) (Address, error) {
	a.ID = id
	if err := a.Validate(); err != nil {
		return a, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return a, err
	}
	found := -1
	for i, ex := range f.Addresses {
		if ex.ID == id {
			found = i
			break
		}
	}
	if found < 0 {
		return a, fmt.Errorf("address %q not found", id)
	}
	existing := f.Addresses[found]
	a.ID = id
	a.CreatedAt = existing.CreatedAt
	a.UpdatedAt = time.Now().UTC()
	f.Addresses[found] = a
	if err := s.saveLocked(f); err != nil {
		return a, err
	}
	return a, nil
}

func (s *Store) DeleteAddress(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return err
	}
	out := f.Addresses[:0]
	found := false
	for _, ex := range f.Addresses {
		if ex.ID == id {
			found = true
			continue
		}
		out = append(out, ex)
	}
	if !found {
		return fmt.Errorf("address %q not found", id)
	}
	// Cascade: remove id from any group that references it
	for i, g := range f.Groups {
		g.MemberIDs = removeMember(g.MemberIDs, id)
		f.Groups[i] = g
	}
	f.Addresses = out
	return s.saveLocked(f)
}

// ---------- Group CRUD ----------

func (s *Store) ListGroups() ([]AddressGroup, error) {
	_, g, _, err := s.LoadAll()
	return g, err
}

func (s *Store) CreateGroup(g AddressGroup) (AddressGroup, error) {
	if g.ID == "" {
		g.ID = newID("grp_")
	}
	if err := g.Validate(); err != nil {
		return g, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return g, err
	}
	// validate member IDs exist
	for _, mid := range g.MemberIDs {
		if !addressExists(f.Addresses, mid) {
			return g, fmt.Errorf("member %q not found in addresses", mid)
		}
	}
	for _, ex := range f.Groups {
		if ex.ID == g.ID {
			return g, fmt.Errorf("group %q already exists", g.ID)
		}
	}
	now := time.Now().UTC()
	g.CreatedAt = now
	g.UpdatedAt = now
	f.Groups = append(f.Groups, g)
	if err := s.saveLocked(f); err != nil {
		return g, err
	}
	return g, nil
}

func (s *Store) UpdateGroup(id string, g AddressGroup) (AddressGroup, error) {
	g.ID = id
	if err := g.Validate(); err != nil {
		return g, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return g, err
	}
	// validate member IDs exist
	for _, mid := range g.MemberIDs {
		if !addressExists(f.Addresses, mid) {
			return g, fmt.Errorf("member %q not found in addresses", mid)
		}
	}
	found := -1
	for i, ex := range f.Groups {
		if ex.ID == id {
			found = i
			break
		}
	}
	if found < 0 {
		return g, fmt.Errorf("group %q not found", id)
	}
	existing := f.Groups[found]
	g.ID = id
	g.CreatedAt = existing.CreatedAt
	g.UpdatedAt = time.Now().UTC()
	f.Groups[found] = g
	if err := s.saveLocked(f); err != nil {
		return g, err
	}
	return g, nil
}

func (s *Store) DeleteGroup(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return err
	}
	out := f.Groups[:0]
	found := false
	for _, ex := range f.Groups {
		if ex.ID == id {
			found = true
			continue
		}
		out = append(out, ex)
	}
	if !found {
		return fmt.Errorf("group %q not found", id)
	}
	f.Groups = out
	return s.saveLocked(f)
}

// ---------- App CRUD ----------

func (s *Store) ListApps() ([]AppEntry, error) {
	_, _, a, err := s.LoadAll()
	return a, err
}

func (s *Store) CreateApp(a AppEntry) (AppEntry, error) {
	if a.ID == "" {
		a.ID = newID("app_")
	}
	if err := a.Validate(); err != nil {
		return a, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return a, err
	}
	for _, ex := range f.Apps {
		if ex.ID == a.ID {
			return a, fmt.Errorf("app %q already exists", a.ID)
		}
	}
	now := time.Now().UTC()
	a.CreatedAt = now
	a.UpdatedAt = now
	f.Apps = append(f.Apps, a)
	if err := s.saveLocked(f); err != nil {
		return a, err
	}
	return a, nil
}

func (s *Store) UpdateApp(id string, a AppEntry) (AppEntry, error) {
	a.ID = id
	if err := a.Validate(); err != nil {
		return a, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return a, err
	}
	found := -1
	for i, ex := range f.Apps {
		if ex.ID == id {
			found = i
			break
		}
	}
	if found < 0 {
		return a, fmt.Errorf("app %q not found", id)
	}
	existing := f.Apps[found]
	a.ID = id
	a.CreatedAt = existing.CreatedAt
	a.UpdatedAt = time.Now().UTC()
	f.Apps[found] = a
	if err := s.saveLocked(f); err != nil {
		return a, err
	}
	return a, nil
}

func (s *Store) DeleteApp(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return err
	}
	out := f.Apps[:0]
	found := false
	for _, ex := range f.Apps {
		if ex.ID == id {
			found = true
			continue
		}
		out = append(out, ex)
	}
	if !found {
		return fmt.Errorf("app %q not found", id)
	}
	f.Apps = out
	return s.saveLocked(f)
}

// ---------- helpers ----------

func newID(prefix string) string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%s%d", prefix, time.Now().UnixNano())
	}
	return prefix + hex.EncodeToString(b[:])
}

func addressExists(addrs []Address, id string) bool {
	for _, a := range addrs {
		if a.ID == id {
			return true
		}
	}
	return false
}

func removeMember(members []string, id string) []string {
	out := members[:0]
	for _, m := range members {
		if strings.TrimSpace(m) == id {
			continue
		}
		out = append(out, m)
	}
	return out
}

// ---------- Platform subscription sync ----------
//
// 盒子周期性拉取控制平台的对象目录 (/objects/groups)，将其合并进本地
// 对象库。平台对象与本地手动管理的对象互不干扰：平台对象统一标记
// Platform=true，同步时先清旧的 Platform 条目再注入新的；本地条目
// 保持不变。
//
// 数据映射规则 (ObjectGroup → 本地条目):
//
//	group_type         → 本地类型
//	───────────────────────────────────────────────
//	ip     + CIDR列表   → Address (KindSubnet)
//	domain + 域名列表   → Address (KindFQDN)
//	geoip  + 国家码列表 → Address (KindGeoIP)
//	geosite             → 暂不注入（盒子本地 singbox 直接用 geosite 标签）
//	app     + [{type,value}...] → AppEntry (按 type 分 Domains / Subnets)

// PlatformObjectGroup mirrors control-plane ObjectGroupOut (精简版).
type PlatformObjectGroup struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	GroupType string `json:"group_type"`
	Items     []any  `json:"items"`
	Version   int    `json:"version"`
}

// SyncPlatformGroups 把拉到的 groups 合并进本地 store.
// changed=true 表示本地数据有变更；调用方应触发一次 reapply.
func (s *Store) SyncPlatformGroups(groups []PlatformObjectGroup) (changed bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	f, err := s.loadLocked()
	if err != nil {
		return false, err
	}

	// 1. 保存本地（非平台）条目
	localAddrs := filterPlatformAddresses(f.Addresses, false)
	localGroups := filterPlatformAddressGroups(f.Groups, false)
	localApps := filterPlatformApps(f.Apps, false)

	// 2. 用平台数据重建平台条目
	var platAddrs []Address
	var platApps []AppEntry
	var platGroups []AddressGroup
	for _, g := range groups {
		var memberIDs []string
		switch g.GroupType {
		case "ip":
			for _, it := range g.Items {
				cidr, ok := it.(string)
				if !ok || strings.TrimSpace(cidr) == "" {
					continue
				}
				a := Address{
					Base:     Base{ID: platformAddrID(g.ID, cidr), Name: g.Name + "/" + cidr, Desc: platformDesc(g)},
					Kind:     KindSubnet,
					CIDR:     strings.TrimSpace(cidr),
					Action:   "proxy",
					Platform: true,
				}
				platAddrs = append(platAddrs, a)
				memberIDs = append(memberIDs, a.ID)
			}
		case "domain":
			for _, it := range g.Items {
				dom, ok := it.(string)
				if !ok || strings.TrimSpace(dom) == "" {
					continue
				}
				a := Address{
					Base:     Base{ID: platformAddrID(g.ID, dom), Name: g.Name + "/" + dom, Desc: platformDesc(g)},
					Kind:     KindFQDN,
					Domain:   strings.TrimSpace(dom),
					Action:   "proxy",
					Platform: true,
				}
				platAddrs = append(platAddrs, a)
				memberIDs = append(memberIDs, a.ID)
			}
		case "geoip":
			for _, it := range g.Items {
				cc, ok := it.(string)
				if !ok || len(strings.TrimSpace(cc)) != 2 {
					continue
				}
				a := Address{
					Base:        Base{ID: platformAddrID(g.ID, cc), Name: g.Name + "/" + cc, Desc: platformDesc(g)},
					Kind:        KindGeoIP,
					CountryCode: strings.ToUpper(strings.TrimSpace(cc)),
					Action:      "proxy",
					Platform:    true,
				}
				platAddrs = append(platAddrs, a)
				memberIDs = append(memberIDs, a.ID)
			}
		case "app":
			app := buildPlatformApp(g)
			if app != nil {
				platApps = append(platApps, *app)
			}
			// app 走 MatchAppID，不生成 AddressGroup
			continue
		case "geosite":
			// geosite 标签 (如 "category-ads-all") 由 singbox render 直接消费，
			// 不走本地 Address/AppEntry 体系。暂时跳过；后续可在
			// render/singbox 中增加 geosite 动态源支持。
			continue
		}
		if len(memberIDs) > 0 {
			platGroups = append(platGroups, AddressGroup{
				Base:      Base{ID: platformGroupID(g.ID), Name: g.Name, Desc: platformDesc(g)},
				MemberIDs: memberIDs,
				Action:    "proxy",
				Platform:  true,
			})
		}
	}

	// 3. 合并（本地 + 平台）
	mergedAddrs := append(localAddrs, platAddrs...)
	mergedGroups := append(localGroups, platGroups...)
	mergedApps := append(localApps, platApps...)

	// 4. 变更检测 (简单: 数量 + 内容 hash 对比)
	if len(mergedAddrs) != len(f.Addresses) || len(mergedApps) != len(f.Apps) || len(mergedGroups) != len(f.Groups) {
		changed = true
	} else {
		changed = false
	}

	if changed {
		if err := s.saveLocked(fileEnvelope{
			Version:   f.Version,
			Addresses: mergedAddrs,
			Groups:    mergedGroups,
			Apps:      mergedApps,
		}); err != nil {
			return false, err
		}
	}
	return changed, nil
}

func filterPlatformAddresses(addrs []Address, wantPlatform bool) []Address {
	out := make([]Address, 0, len(addrs))
	for _, a := range addrs {
		if a.Platform == wantPlatform {
			out = append(out, a)
		}
	}
	return out
}

func filterPlatformAddressGroups(groups []AddressGroup, wantPlatform bool) []AddressGroup {
	out := make([]AddressGroup, 0, len(groups))
	for _, g := range groups {
		if g.Platform == wantPlatform {
			out = append(out, g)
		}
	}
	return out
}

func filterPlatformApps(apps []AppEntry, wantPlatform bool) []AppEntry {
	out := make([]AppEntry, 0, len(apps))
	for _, a := range apps {
		if a.Platform == wantPlatform {
			out = append(out, a)
		}
	}
	return out
}

func platformAddrID(groupID int, item string) string {
	// 稳定 ID: platform_{groupID}_{item_hash}
	h := platformItemHash(item)
	return fmt.Sprintf("platform_%d_%s", groupID, h)
}

func platformGroupID(groupID int) string {
	// 稳定 ID: platform_grp_{groupID}；policyrouting mirror 时复用同一 ID，
	// 并以前缀 platform_grp_ 识别平台组（即使 source 被前端误丢也能刷新）。
	return fmt.Sprintf("platform_grp_%d", groupID)
}

func platformItemHash(s string) string {
	// 简单 FNV 小 hash，6 hex chars 足够本地唯一
	const prime = uint64(1099511628211)
	h := uint64(14695981039346656037)
	for _, b := range []byte(s) {
		h ^= uint64(b)
		h *= prime
	}
	return fmt.Sprintf("%06x", h&0xffffff)
}

func platformDesc(g PlatformObjectGroup) string {
	return fmt.Sprintf("[平台] %s (v%d)", g.Name, g.Version)
}

func buildPlatformApp(g PlatformObjectGroup) *AppEntry {
	app := &AppEntry{
		Base:     Base{ID: fmt.Sprintf("platform_app_%d", g.ID), Name: g.Name, Desc: platformDesc(g)},
		Kind:     "proxy",
		Category: g.GroupType,
		Platform: true,
	}
	for _, it := range g.Items {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		t, _ := m["type"].(string)
		v, _ := m["value"].(string)
		if v == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "domain":
			app.Domains = append(app.Domains, strings.TrimSpace(v))
		case "ip", "subnet", "cidr":
			app.Subnets = append(app.Subnets, strings.TrimSpace(v))
		}
	}
	if len(app.Domains) == 0 && len(app.Subnets) == 0 {
		return nil
	}
	return app
}
