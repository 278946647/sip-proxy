package policyrouting

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ---- store ----

func (s *Store) appsPath() string {
	return filepath.Join(s.dir(), AppsFile)
}

// AppsFileExists reports whether apps.json exists. Migration only imports the
// legacy app entries when it is absent, so user edits are never overwritten.
func (s *Store) AppsFileExists() bool {
	_, err := os.Stat(s.appsPath())
	return err == nil
}

func (s *Store) LoadApps() ([]App, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadAppsLocked()
}

func (s *Store) SaveApps(apps []App) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.Ensure(); err != nil {
		return err
	}
	return writeJSON(s.appsPath(), appsFile{Apps: apps})
}

func (s *Store) loadAppsLocked() ([]App, error) {
	data, err := os.ReadFile(s.appsPath())
	if err != nil {
		if os.IsNotExist(err) {
			return []App{}, nil
		}
		return nil, err
	}
	var f appsFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("解析 apps.json: %w", err)
	}
	if f.Apps == nil {
		return []App{}, nil
	}
	return f.Apps, nil
}

// ---- validation ----

func appMap(apps []App) map[string]App {
	m := make(map[string]App, len(apps))
	for _, a := range apps {
		m[a.ID] = a
	}
	return m
}

// NormalizeAndValidateApps trims fields, normalizes domains/subnets and assigns
// missing IDs. An application needs at least one domain or subnet.
func NormalizeAndValidateApps(apps []App) ([]App, error) {
	out := make([]App, 0, len(apps))
	seenID := map[string]struct{}{}
	seenName := map[string]struct{}{}
	for i, a := range apps {
		a.ID = trimID(a.ID)
		a.Name = strings.TrimSpace(a.Name)
		a.Category = strings.TrimSpace(a.Category)
		a.Description = strings.TrimSpace(a.Description)
		if a.Source == "" {
			a.Source = SourceManual
		}
		if a.Name == "" {
			return nil, fmt.Errorf("应用 #%d 名称不能为空", i+1)
		}
		if _, ok := seenName[strings.ToLower(a.Name)]; ok {
			return nil, fmt.Errorf("应用名称重复: %s", a.Name)
		}
		seenName[strings.ToLower(a.Name)] = struct{}{}

		doms, err := normalizeAppDomains(a.Domains)
		if err != nil {
			return nil, fmt.Errorf("应用 %q: %w", a.Name, err)
		}
		a.Domains = doms
		subs, err := normalizeAppSubnets(a.Subnets)
		if err != nil {
			return nil, fmt.Errorf("应用 %q: %w", a.Name, err)
		}
		a.Subnets = subs
		if len(a.Domains) == 0 && len(a.Subnets) == 0 {
			return nil, fmt.Errorf("应用 %q 域名与网段不能同时为空", a.Name)
		}

		if a.ID == "" {
			a.ID = newID("app_")
		}
		if _, ok := seenID[a.ID]; ok {
			return nil, fmt.Errorf("应用 id 重复: %s", a.ID)
		}
		seenID[a.ID] = struct{}{}
		out = append(out, a)
	}
	return out, nil
}

func normalizeAppDomains(raw []string) ([]string, error) {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(raw))
	for _, d := range raw {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		v, err := normalizeFQDN(d)
		if err != nil {
			return nil, err
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out, nil
}

func normalizeAppSubnets(raw []string) ([]string, error) {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		v, err := normalizeIPOrCIDR(s)
		if err != nil {
			return nil, err
		}
		if !strings.Contains(v, "/") {
			v += "/32"
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	sort.Strings(out)
	return out, nil
}

// filterValidIPv4Subnets 宽松过滤：只保留合法 IPv4 地址/网段，丢弃 IPv6、
// 非法值与重复项，不报错。用于平台下发等不可信数据源——单个坏元素（如
// Microsoft 365 库里的 IPv6 前缀）不应导致整个应用丢失，或让 nft ipv4_addr
// 集整批原子失败、apply 提前 abort。手动录入走 normalizeAppSubnets 会报错
// 提示用户，平台/外部数据走本函数静默丢弃。
func filterValidIPv4Subnets(raw []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		v, err := normalizeIPOrCIDR(s)
		if err != nil {
			continue
		}
		if !strings.Contains(v, "/") {
			v += "/32"
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

// filterValidDomains 宽松过滤：只保留合法 FQDN（含 *. 通配），丢弃非法项，
// 不报错。用途同 filterValidIPv4Subnets——平台数据绕过 NormalizeAndValidateApps，
// 需在此兜底清洗。
func filterValidDomains(raw []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(raw))
	for _, d := range raw {
		v, err := normalizeFQDN(strings.TrimSpace(d))
		if err != nil {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

// ---- service ----

func (s *Service) GetApps() ([]App, error) {
	apps, err := s.store.LoadApps()
	if err != nil {
		return nil, err
	}
	_, policies, err := s.store.LoadAll()
	if err != nil {
		return nil, err
	}
	return withAppRefCounts(apps, policies), nil
}

func (s *Service) CreateApp(in App) (App, error) {
	apps, err := s.store.LoadApps()
	if err != nil {
		return App{}, err
	}
	norm, err := NormalizeAndValidateApps(append(cloneApps(apps), in))
	if err != nil {
		return App{}, err
	}
	if err := s.store.SaveApps(norm); err != nil {
		return App{}, err
	}
	return norm[len(norm)-1], nil
}

func (s *Service) UpdateApp(id string, in App) (App, error) {
	id = trimID(id)
	apps, err := s.store.LoadApps()
	if err != nil {
		return App{}, err
	}
	idx := -1
	for i, a := range apps {
		if a.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return App{}, fmt.Errorf("应用 %q 不存在", id)
	}
	in.ID = id
	// 来源（builtin/platform/manual）由系统维护，不接受客户端改写；
	// 避免内置应用被编辑后丢掉「内置」标记而绕过删除保护。
	if apps[idx].Source != "" {
		in.Source = apps[idx].Source
	}
	merged := cloneApps(apps)
	merged[idx] = in
	norm, err := NormalizeAndValidateApps(merged)
	if err != nil {
		return App{}, err
	}
	if err := s.store.SaveApps(norm); err != nil {
		return App{}, err
	}
	return norm[idx], nil
}

func (s *Service) DeleteApp(id string) error {
	id = trimID(id)
	apps, err := s.store.LoadApps()
	if err != nil {
		return err
	}
	idx := -1
	for i, a := range apps {
		if a.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("应用 %q 不存在", id)
	}
	if apps[idx].Source == SourceBuiltin {
		return fmt.Errorf("「%s」是内置应用，不可删除；如需调整请新建自定义应用，或修改引用它的策略", apps[idx].Name)
	}
	_, policies, err := s.store.LoadAll()
	if err != nil {
		return err
	}
	if refs := appRefs(id, policies); len(refs) > 0 {
		return &AppInUseError{AppID: id, AppName: apps[idx].Name, Refs: refs}
	}
	next := append(cloneApps(apps[:idx]), apps[idx+1:]...)
	return s.store.SaveApps(next)
}

func cloneApps(in []App) []App {
	out := make([]App, len(in))
	copy(out, in)
	for i := range out {
		out[i].Domains = append([]string{}, in[i].Domains...)
		out[i].Subnets = append([]string{}, in[i].Subnets...)
	}
	return out
}

func withAppRefCounts(apps []App, policies []Policy) []App {
	counts := map[string]int{}
	for _, p := range policies {
		if p.MatchAppID != "" {
			counts[p.MatchAppID]++
		}
	}
	out := cloneApps(apps)
	for i := range out {
		out[i].RefCount = counts[out[i].ID]
	}
	return out
}

func appRefs(appID string, policies []Policy) []AppInUseRef {
	var refs []AppInUseRef
	for _, p := range policies {
		if p.MatchAppID == appID {
			refs = append(refs, AppInUseRef{PolicyID: p.ID, PolicyName: p.Name})
		}
	}
	return refs
}

// appExpansion holds the synthetic groups generated for one application:
// subnets become a dst_cidr set, domains become a domain set. Either side may
// be empty when the application only defines one of them.
type appExpansion struct {
	App      App
	HasDst   bool
	HasDom   bool
	DstGroup Group
	DomGroup Group
}

// expandApps builds synthetic groups for every application referenced by an
// enabled policy. The groups intentionally reuse the standard usr_dst_ / usr_dom_
// set naming so apply/probe treat them exactly like user groups.
func expandApps(apps []App, policies []Policy) map[string]appExpansion {
	am := appMap(apps)
	out := map[string]appExpansion{}
	for _, p := range policies {
		if !p.Enabled || p.MatchAppID == "" {
			continue
		}
		if _, ok := out[p.MatchAppID]; ok {
			continue
		}
		a, ok := am[p.MatchAppID]
		if !ok {
			continue
		}
		ex := appExpansion{App: a}
		if len(a.Subnets) > 0 {
			ex.HasDst = true
			ex.DstGroup = Group{
				ID:      "app_cidr_" + a.ID,
				Name:    a.Name + "（IP）",
				Kind:    KindDstCIDR,
				Members: append([]string{}, a.Subnets...),
				Source:  "app",
			}
		}
		if len(a.Domains) > 0 {
			ex.HasDom = true
			ex.DomGroup = Group{
				ID:      "app_dom_" + a.ID,
				Name:    a.Name + "（域名）",
				Kind:    KindDomain,
				Members: append([]string{}, a.Domains...),
				Source:  "app",
			}
		}
		out[p.MatchAppID] = ex
	}
	return out
}

func appExpansionGroups(exps map[string]appExpansion) []Group {
	out := make([]Group, 0, len(exps)*2)
	for _, ex := range exps {
		if ex.HasDst {
			out = append(out, ex.DstGroup)
		}
		if ex.HasDom {
			out = append(out, ex.DomGroup)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
