package policyrouting

import (
	"fmt"
	"strings"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
)

type Service struct {
	cfg      *config.Config
	store    *Store
	envFn    func() Env
	tunnelFn func(id string) (name, mark string, err error)
}

// SetTunnelResolver injects the tunnel lookup used to validate tunnel actions
// and to obtain their fwmark at apply/probe time.
func (s *Service) SetTunnelResolver(fn func(id string) (name, mark string, err error)) {
	s.tunnelFn = fn
}

func (s *Service) resolveTunnel(id string) (string, string, error) {
	if s.tunnelFn == nil {
		return "", "", fmt.Errorf("隧道解析器未配置")
	}
	return s.tunnelFn(id)
}

// validateTunnelActions ensures every tunnel policy points at a live tunnel.
func (s *Service) validateTunnelActions(policies []Policy) error {
	for _, p := range policies {
		if p.Action != ActionTunnel {
			continue
		}
		if strings.TrimSpace(p.TunnelID) == "" {
			return fmt.Errorf("策略 %q 未选择隧道", p.Name)
		}
		if _, _, err := s.resolveTunnel(p.TunnelID); err != nil {
			return fmt.Errorf("策略 %q: %w", p.Name, err)
		}
	}
	return nil
}

// TunnelRefs lists policies that reference the given tunnel ID.
func (s *Service) TunnelRefs(id string) ([]TunnelRef, error) {
	_, policies, err := s.store.LoadAll()
	if err != nil {
		return nil, err
	}
	var refs []TunnelRef
	for _, p := range policies {
		if p.TunnelID == id {
			refs = append(refs, TunnelRef{PolicyID: p.ID, PolicyName: p.Name})
		}
	}
	return refs, nil
}

func NewService(cfg *config.Config, envFn func() Env) *Service {
	if envFn == nil {
		envFn = DefaultEnv
	}
	return &Service{cfg: cfg, store: NewStore(cfg), envFn: envFn}
}

func (s *Service) Store() *Store { return s.store }

func (s *Service) GetGroups() ([]Group, error) {
	groups, policies, err := s.store.LoadAll()
	if err != nil {
		return nil, err
	}
	return withRefCounts(groups, policies), nil
}

func (s *Service) GetPolicies() ([]Policy, error) {
	groups, policies, err := s.store.LoadAll()
	if err != nil {
		return nil, err
	}
	apps, err := s.store.LoadApps()
	if err != nil {
		return nil, err
	}
	out, err := NormalizeAndValidatePolicies(clonePolicies(policies), groups, apps, policies)
	if err != nil {
		annotateStatuses(policies, groups, apps)
		return policies, nil
	}
	return out, nil
}

func (s *Service) PutGroups(groups []Group) ([]Group, error) {
	prevGroups, policies, err := s.store.LoadAll()
	if err != nil {
		return nil, err
	}
	objs, err := s.store.LoadObjects()
	if err != nil {
		return nil, err
	}
	norm, err := NormalizeAndValidateGroups(groups, objs)
	if err != nil {
		return nil, err
	}
	if err := ensureGroupsNotOrphanDeleted(prevGroups, norm, policies); err != nil {
		return nil, err
	}
	// Re-validate policies against new groups
	apps, err := s.store.LoadApps()
	if err != nil {
		return nil, err
	}
	if _, err := NormalizeAndValidatePolicies(clonePolicies(policies), norm, apps, policies); err != nil {
		return nil, fmt.Errorf("更新组后策略校验失败: %w", err)
	}
	if err := s.store.SaveAll(norm, policies); err != nil {
		return nil, err
	}
	return withRefCounts(norm, policies), nil
}

func (s *Service) PutPolicies(policies []Policy) ([]Policy, error) {
	groups, prev, err := s.store.LoadAll()
	if err != nil {
		return nil, err
	}
	apps, err := s.store.LoadApps()
	if err != nil {
		return nil, err
	}
	norm, err := NormalizeAndValidatePolicies(policies, groups, apps, prev)
	if err != nil {
		return nil, err
	}
	if err := s.validateTunnelActions(norm); err != nil {
		return nil, err
	}
	if err := s.store.SaveAll(groups, norm); err != nil {
		return nil, err
	}
	return norm, nil
}

func (s *Service) GetSettings() Settings {
	return s.store.LoadSettings()
}

func (s *Service) PutSettings(v Settings) error {
	return s.store.SaveSettings(v)
}

func (s *Service) Apply(in ApplyInput) (ApplyResult, error) {
	prevGroups, prevPolicies, err := s.store.LoadAll()
	if err != nil {
		return ApplyResult{}, err
	}
	groups := in.Groups
	if groups == nil {
		groups = prevGroups
	}
	policies := in.Policies
	if policies == nil {
		policies = prevPolicies
	}
	objs, err := s.store.LoadObjects()
	if err != nil {
		return ApplyResult{}, err
	}
	normGroups, err := NormalizeAndValidateGroups(groups, objs)
	if err != nil {
		return ApplyResult{}, err
	}
	if err := ensureGroupsNotOrphanDeleted(prevGroups, normGroups, policies); err != nil {
		return ApplyResult{}, err
	}
	apps, err := s.store.LoadApps()
	if err != nil {
		return ApplyResult{}, err
	}
	normPolicies, err := NormalizeAndValidatePolicies(policies, normGroups, apps, prevPolicies)
	if err != nil {
		return ApplyResult{}, err
	}
	if err := s.validateTunnelActions(normPolicies); err != nil {
		return ApplyResult{}, err
	}
	if err := s.store.SaveAll(normGroups, normPolicies); err != nil {
		return ApplyResult{}, err
	}
	env := s.envFn()
	env.DefaultAction = s.store.LoadSettings().DefaultAction
	if err := s.ApplyDataplane(normGroups, normPolicies, env); err != nil {
		writeOverlayMeta(s.overlayMetaPath(), false, err.Error())
		return ApplyResult{
			Groups:           withRefCounts(normGroups, normPolicies),
			Policies:         normPolicies,
			DataplaneApplied: false,
			DataplaneNote:    "配置已存盘，但数据面 apply 失败: " + err.Error(),
			DomainMap:        s.LoadDomainMap(),
		}, nil
	}
	_, note := readOverlayMeta(s.overlayMetaPath())
	return ApplyResult{
		Groups:           withRefCounts(normGroups, normPolicies),
		Policies:         normPolicies,
		DataplaneApplied: true,
		DataplaneNote:    note,
		DomainMap:        s.LoadDomainMap(),
	}, nil
}

func (s *Service) Probe(req ProbeRequest) (ProbeResult, error) {
	groups, policies, err := s.store.LoadAll()
	if err != nil {
		return ProbeResult{}, err
	}
	// Probe only matches against local data; never trigger downloads here.
	objs, err := s.store.LoadObjects()
	if err != nil {
		return ProbeResult{}, err
	}
	apps, err := s.store.LoadApps()
	if err != nil {
		return ProbeResult{}, err
	}
	groups, _ = ResolveGroups(s.cfg, groups, objs, false)
	env := s.envFn()
	env.DefaultAction = s.store.LoadSettings().DefaultAction
	domain := strings.TrimSpace(req.ProbeDomain)
	if domain != "" && len(req.ResolvedIPs) == 0 {
		if ips, err := ResolveDomainForProbe(domain); err == nil {
			req.ResolvedIPs = ips
		}
	}
	snap := CollectSnapshot()
	dst := strings.TrimSpace(req.ProbeDst)
	if dst == "" && len(req.ResolvedIPs) > 0 {
		dst = req.ResolvedIPs[0]
	}
	enrichSnapshotForProbe(&snap, dst)
	res, err := Probe(req, groups, policies, apps, env, snap)
	if err != nil {
		return ProbeResult{}, err
	}
	for i := range res.Chain {
		if res.Chain[i].TunnelID == "" {
			continue
		}
		if name, _, terr := s.resolveTunnel(res.Chain[i].TunnelID); terr == nil {
			res.Chain[i].TunnelName = name
		}
	}
	if domain != "" {
		res.ResolveSource = resolveViaUnboundSource()
	}
	applied, note := readOverlayMeta(s.overlayMetaPath())
	if applied {
		res.DataplaneNote = note
	}
	return res, nil
}

func (s *Service) SystemRules() (SystemRules, error) {
	groups, policies, err := s.store.LoadAll()
	if err != nil {
		return SystemRules{}, err
	}
	env := s.envFn()
	env.DefaultAction = s.store.LoadSettings().DefaultAction
	snap := CollectSnapshot()
	markPath := fmt.Sprintf("%s → table %s → %s", env.Mark, env.Table, env.Tun)

	sets := map[string]SetView{
		"TO_CN": {
			Name: "TO_CN", Count: snap.TOCNCount, Sample: snap.TOCN, Writable: "readonly",
		},
		"bypass_ip": {
			Name: "bypass_ip", Count: snap.BypassCount, Sample: snap.BypassIP, Writable: "system_merge_only",
		},
		"ext_const": {
			Name: "ext_const", Count: snap.ExtConstCount, Sample: snap.ExtConst, Writable: "readonly",
		},
		"ext": {
			Name: "ext", Count: snap.ExtCount, Sample: snap.Ext, Writable: "readonly",
		},
	}

	defaultTail := SystemRule{ID: "sys_catch_all", Name: "其余 → 打标进代理", Action: ActionProxy, Layer: LayerSystem}
	switch NormalizeDefaultAction(env.DefaultAction) {
	case DefaultActionDirect:
		defaultTail = SystemRule{ID: "user_default", Name: "直连（反向模式）", Action: ActionDirect, Layer: LayerSystem}
	case DefaultActionProxy:
		defaultTail = SystemRule{ID: "user_default", Name: "全局代理", Action: ActionProxy, Layer: LayerSystem}
	}
	defaults := []SystemRule{
		{ID: "safety_bypass", Name: "bypass_ip 安全轨", Action: ActionDirect, Layer: LayerSafety},
		{ID: "safety_rfc1918", Name: "RFC1918 / 本机", Action: ActionDirect, Layer: LayerSafety},
		{ID: "sys_ext_const", Name: "ext_const → 代理", Action: ActionProxy, Layer: LayerSystem},
		{ID: "sys_to_cn", Name: "TO_CN → 直连", Action: ActionDirect, Layer: LayerSystem},
		defaultTail,
	}
	for i := range defaults {
		for _, p := range policies {
			if !p.Enabled {
				continue
			}
			if p.OverridesSystem {
				defaults[i].CoveredBy = p.ID
				defaults[i].CoveredByName = p.Name
				break
			}
		}
	}

	apps, err := s.store.LoadApps()
	if err != nil {
		return SystemRules{}, err
	}
	annotated, _ := NormalizeAndValidatePolicies(clonePolicies(policies), groups, apps, policies)
	if annotated == nil {
		annotated = policies
		annotateStatuses(annotated, groups, apps)
	}

	applied, note := readOverlayMeta(s.overlayMetaPath())

	return SystemRules{
		ProxyMode:     env.ProxyMode,
		RoutingMode:   env.RoutingMode,
		DefaultAction: NormalizeDefaultAction(env.DefaultAction),
		MarkPath:      markPath,
		SafetyRailHealth: map[string]any{
			"bypass_ip_count": snap.BypassCount,
			"mark_path_ok":    strings.Contains(snap.IPRules, "2022") || strings.Contains(snap.Table2022, env.Tun),
			"table_2022":      snap.Table2022 != "",
		},
		Sets:              sets,
		CustomerHostsHint: "旁路 @customer_hosts 在「设备运行模式」页维护，不在本页改写",
		DefaultRules:      defaults,
		UserOverrides:     annotated,
		IPRules:           snap.IPRules,
		Table2022:         snap.Table2022,
		DataplaneApplied:  applied,
		DataplaneNote:     note,
		SnapshotSource:    snap.Source,
		DomainMap:         s.LoadDomainMap(),
	}, nil
}

func (s *Service) Effective() (Effective, error) {
	groups, err := s.GetGroups()
	if err != nil {
		return Effective{}, err
	}
	policies, err := s.GetPolicies()
	if err != nil {
		return Effective{}, err
	}
	env := s.envFn()
	applied, note := readOverlayMeta(s.overlayMetaPath())
	return Effective{
		Groups:           groups,
		Policies:         policies,
		ProxyMode:        env.ProxyMode,
		MarkPath:         fmt.Sprintf("%s → table %s → %s", env.Mark, env.Table, env.Tun),
		DataplaneApplied: applied,
		DataplaneNote:    note,
		DomainMap:        s.LoadDomainMap(),
	}, nil
}

func (s *Service) DomainMapView() DomainMap {
	return s.LoadDomainMap()
}

// ---- Unified object library ----

// GetObjects lists objects with ref counts derived from group membership.
func (s *Service) GetObjects() ([]Object, error) {
	objs, err := s.store.LoadObjects()
	if err != nil {
		return nil, err
	}
	groups, _, err := s.store.LoadAll()
	if err != nil {
		return nil, err
	}
	return withObjectRefCounts(objs, groups), nil
}

func (s *Service) CreateObject(in Object) (Object, error) {
	objs, err := s.store.LoadObjects()
	if err != nil {
		return Object{}, err
	}
	norm, err := NormalizeAndValidateObjects(append(cloneObjects(objs), in))
	if err != nil {
		return Object{}, err
	}
	if err := s.store.SaveObjects(norm); err != nil {
		return Object{}, err
	}
	return norm[len(norm)-1], nil
}

func (s *Service) UpdateObject(id string, in Object) (Object, error) {
	id = trimID(id)
	objs, err := s.store.LoadObjects()
	if err != nil {
		return Object{}, err
	}
	idx := -1
	for i, o := range objs {
		if o.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return Object{}, fmt.Errorf("对象 %q 不存在", id)
	}
	in.ID = id
	merged := cloneObjects(objs)
	merged[idx] = in
	norm, err := NormalizeAndValidateObjects(merged)
	if err != nil {
		return Object{}, err
	}
	// A type change may invalidate groups referencing this object.
	groups, _, err := s.store.LoadAll()
	if err != nil {
		return Object{}, err
	}
	if _, err := NormalizeAndValidateGroups(groups, norm); err != nil {
		return Object{}, fmt.Errorf("对象被引用，修改后类型不兼容: %w", err)
	}
	if err := s.store.SaveObjects(norm); err != nil {
		return Object{}, err
	}
	return norm[idx], nil
}

func (s *Service) DeleteObject(id string) error {
	id = trimID(id)
	objs, err := s.store.LoadObjects()
	if err != nil {
		return err
	}
	idx := -1
	for i, o := range objs {
		if o.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("对象 %q 不存在", id)
	}
	groups, _, err := s.store.LoadAll()
	if err != nil {
		return err
	}
	if refs := objectRefs(id, groups); len(refs) > 0 {
		return &ObjectInUseError{ObjectID: id, ObjectName: objs[idx].Name, Refs: refs}
	}
	next := append(cloneObjects(objs[:idx]), objs[idx+1:]...)
	return s.store.SaveObjects(next)
}

func cloneObjects(in []Object) []Object {
	out := make([]Object, len(in))
	copy(out, in)
	return out
}
