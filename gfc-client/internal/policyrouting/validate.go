package policyrouting

import (
	"fmt"
	"strings"
)

// NormalizeAndValidateGroups normalizes members/member_ids and assigns missing
// IDs. Object references are validated against the unified object library.
func NormalizeAndValidateGroups(groups []Group, objs []Object) ([]Group, error) {
	om := objectMap(objs)
	out := make([]Group, 0, len(groups))
	seenID := map[string]struct{}{}
	seenName := map[string]struct{}{}
	for i, g := range groups {
		g.ID = trimID(g.ID)
		g.Name = strings.TrimSpace(g.Name)
		g.Kind = strings.TrimSpace(strings.ToLower(g.Kind))
		g.Description = strings.TrimSpace(g.Description)
		if g.Name == "" {
			return nil, fmt.Errorf("组 #%d 名称不能为空", i+1)
		}
		if _, ok := seenName[strings.ToLower(g.Name)]; ok {
			return nil, fmt.Errorf("组名称重复: %s", g.Name)
		}
		seenName[strings.ToLower(g.Name)] = struct{}{}
		switch g.Kind {
		case KindSrcCIDR, KindDstCIDR, KindDomain, KindGeoIP:
		default:
			return nil, fmt.Errorf("组 %q 类型无效: %s（允许 src_cidr|dst_cidr|domain|geoip）", g.Name, g.Kind)
		}
		members, err := normalizeMembers(g.Kind, g.Members)
		if err != nil {
			return nil, fmt.Errorf("组 %q: %w", g.Name, err)
		}
		g.Members = members

		ids, err := normalizeMemberIDs(g.Kind, g.MemberIDs, om)
		if err != nil {
			return nil, fmt.Errorf("组 %q: %w", g.Name, err)
		}
		g.MemberIDs = ids
		if len(g.Members) == 0 && len(g.MemberIDs) == 0 {
			return nil, fmt.Errorf("组 %q 成员不能为空", g.Name)
		}
		if g.ID == "" {
			g.ID = newID("g_")
		}
		if _, ok := seenID[g.ID]; ok {
			return nil, fmt.Errorf("组 id 重复: %s", g.ID)
		}
		seenID[g.ID] = struct{}{}
		out = append(out, g)
	}
	return out, nil
}

// NormalizeAndValidatePolicies validates Override rules against groups and the
// application library. existingPolicies supplies prior danger_ack for same-id
// updates when body omits ack.
func NormalizeAndValidatePolicies(policies []Policy, groups []Group, apps []App, existing []Policy) ([]Policy, error) {
	gm := groupMap(groups)
	am := appMap(apps)
	existingByID := map[string]Policy{}
	for _, p := range existing {
		existingByID[p.ID] = p
	}

	out := make([]Policy, 0, len(policies))
	seenID := map[string]struct{}{}
	seenName := map[string]struct{}{}

	for i, p := range policies {
		p.ID = trimID(p.ID)
		p.Name = strings.TrimSpace(p.Name)
		p.MatchSrcGroupID = trimID(p.MatchSrcGroupID)
		p.MatchDstGroupID = trimID(p.MatchDstGroupID)
		p.MatchDomainGroupID = trimID(p.MatchDomainGroupID)
		p.MatchAppID = trimID(p.MatchAppID)
		p.Action = strings.TrimSpace(strings.ToLower(p.Action))
		p.TunnelID = trimID(p.TunnelID)
		p.Notes = strings.TrimSpace(p.Notes)
		if p.Action != ActionTunnel {
			p.TunnelID = ""
		}
		p.Rank = i // UI list order is authoritative: first row = highest priority

		if p.Name == "" {
			return nil, fmt.Errorf("策略 #%d 名称不能为空", i+1)
		}
		if _, ok := seenName[strings.ToLower(p.Name)]; ok {
			return nil, fmt.Errorf("策略名称重复: %s", p.Name)
		}
		seenName[strings.ToLower(p.Name)] = struct{}{}

		switch p.Action {
		case ActionDirect, ActionProxy:
		case ActionTunnel:
			if p.TunnelID == "" {
				return nil, fmt.Errorf("策略 %q 选择「指定隧道」时必须指定 tunnel_id", p.Name)
			}
		default:
			return nil, fmt.Errorf("策略 %q 动作无效: %s（允许 direct|proxy|tunnel）", p.Name, p.Action)
		}

		hasSrc := p.MatchSrcGroupID != ""
		hasDst := p.MatchDstGroupID != ""
		hasDom := p.MatchDomainGroupID != ""
		hasApp := p.MatchAppID != ""
		if !hasSrc && !hasDst && !hasDom && !hasApp {
			return nil, fmt.Errorf("策略 %q 源与目的/域名/应用不能同时为空", p.Name)
		}
		if (hasDst && hasDom) || (hasApp && (hasDst || hasDom)) {
			return nil, fmt.Errorf("策略 %q 目的组、域名组、应用只能选其一", p.Name)
		}
		if hasApp {
			if _, ok := am[p.MatchAppID]; !ok {
				return nil, fmt.Errorf("策略 %q 应用不存在: %s", p.Name, p.MatchAppID)
			}
		}

		if hasSrc {
			g, ok := gm[p.MatchSrcGroupID]
			if !ok {
				return nil, fmt.Errorf("策略 %q 源组不存在: %s", p.Name, p.MatchSrcGroupID)
			}
			if g.Kind != KindSrcCIDR {
				return nil, fmt.Errorf("策略 %q 源组必须是 src_cidr", p.Name)
			}
		}
		if hasDst {
			g, ok := gm[p.MatchDstGroupID]
			if !ok {
				return nil, fmt.Errorf("策略 %q 目的组不存在: %s", p.Name, p.MatchDstGroupID)
			}
			if g.Kind != KindDstCIDR && g.Kind != KindGeoIP {
				return nil, fmt.Errorf("策略 %q 目的组必须是 dst_cidr 或 geoip", p.Name)
			}
		}
		if hasDom {
			g, ok := gm[p.MatchDomainGroupID]
			if !ok {
				return nil, fmt.Errorf("策略 %q 域名组不存在: %s", p.Name, p.MatchDomainGroupID)
			}
			if g.Kind != KindDomain {
				return nil, fmt.Errorf("策略 %q 域名组必须是 domain", p.Name)
			}
		}

		srcOnly := hasSrc && !hasDst && !hasDom && !hasApp
		overrides := actionOverridesSystem(p.Action, hasDst || hasDom || hasApp)
		p.OverridesSystem = overrides || srcOnly

		var danger []string
		if srcOnly {
			label := "直连"
			switch p.Action {
			case ActionProxy:
				label = "进代理"
			case ActionTunnel:
				label = "走指定隧道"
			}
			danger = append(danger, fmt.Sprintf(DangerSrcOnly, label))
		} else if overrides {
			danger = append(danger, DangerOverride)
		}
		p.DangerTexts = danger

		needAck := len(danger) > 0
		if needAck {
			prev, hadPrev := existingByID[p.ID]
			acked := p.DangerAck || (hadPrev && prev.DangerAck && sameMatchAndAction(prev, p))
			if !acked {
				return nil, fmt.Errorf("策略 %q 须勾选 danger_ack：%s", p.Name, strings.Join(danger, " "))
			}
			p.DangerAck = true
		} else {
			p.DangerAck = false
		}

		if p.ID == "" {
			p.ID = newID("ovr_")
		}
		if _, ok := seenID[p.ID]; ok {
			return nil, fmt.Errorf("策略 id 重复: %s", p.ID)
		}
		seenID[p.ID] = struct{}{}
		out = append(out, p)
	}

	if err := rejectConflictingPolicies(out, groups, apps); err != nil {
		return nil, err
	}
	annotateStatuses(out, groups, apps)
	return out, nil
}

// normalizeMemberIDs trims, dedupes and validates object references against the
// group kind. Unknown IDs are rejected so stale UI state cannot be saved.
func normalizeMemberIDs(kind string, raw []string, om map[string]Object) ([]string, error) {
	seen := map[string]struct{}{}
	var out []string
	for _, id := range raw {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		o, ok := om[id]
		if !ok {
			return nil, fmt.Errorf("引用的对象不存在: %s", id)
		}
		if !kindAcceptsObjectType(kind, o.Type) {
			return nil, fmt.Errorf("对象 %q（%s）不能加入 %s 组", o.Name, o.Type, kind)
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out, nil
}

func sameMatchAndAction(a, b Policy) bool {
	return a.MatchSrcGroupID == b.MatchSrcGroupID &&
		a.MatchDstGroupID == b.MatchDstGroupID &&
		a.MatchDomainGroupID == b.MatchDomainGroupID &&
		a.MatchAppID == b.MatchAppID &&
		a.Action == b.Action &&
		a.TunnelID == b.TunnelID
}

// actionOverridesSystem marks CN→proxy / international→direct style overrides.
// Without live IP classification we treat any explicit dst/domain + opposite-of-common-default as needing ack:
// proxy with destination match, or direct with destination match.
func actionOverridesSystem(action string, hasDestMatch bool) bool {
	if !hasDestMatch {
		return false
	}
	return action == ActionProxy || action == ActionDirect || action == ActionTunnel
}

func rejectConflictingPolicies(policies []Policy, groups []Group, apps []App) error {
	gm := groupMap(groups)
	am := appMap(apps)
	enabled := make([]Policy, 0, len(policies))
	for _, p := range policies {
		if p.Enabled {
			enabled = append(enabled, p)
		}
	}
	for i := 0; i < len(enabled); i++ {
		for j := i + 1; j < len(enabled); j++ {
			a, b := enabled[i], enabled[j]
			if a.Action == b.Action && (a.Action != ActionTunnel || a.TunnelID == b.TunnelID) {
				continue
			}
			if !policiesMayConflict(a, b, gm, am) {
				continue
			}
			if a.Rank == b.Rank {
				return fmt.Errorf("策略 %q 与 %q 同优先级且动作相反，请调整顺序或合并", a.Name, b.Name)
			}
		}
	}
	return nil
}

func policiesMayConflict(a, b Policy, gm map[string]Group, am map[string]App) bool {
	if !srcCompatible(a, b, gm) {
		return false
	}
	return destCompatible(a, b, gm, am)
}

func srcCompatible(a, b Policy, gm map[string]Group) bool {
	if a.MatchSrcGroupID == "" || b.MatchSrcGroupID == "" {
		return true
	}
	if a.MatchSrcGroupID == b.MatchSrcGroupID {
		return true
	}
	ga, oka := gm[a.MatchSrcGroupID]
	gb, okb := gm[b.MatchSrcGroupID]
	if !oka || !okb {
		return false
	}
	return listsIntersect(ga.Members, gb.Members)
}

// destSet is one destination dimension of a policy: address bytes or domains.
type destSet struct {
	kind   string // addr | dom
	values []string
}

func policyDestSets(p Policy, gm map[string]Group, am map[string]App) []destSet {
	var out []destSet
	if p.MatchDstGroupID != "" {
		if g, ok := gm[p.MatchDstGroupID]; ok {
			out = append(out, destSet{kind: "addr", values: g.Members})
		}
	}
	if p.MatchDomainGroupID != "" {
		if g, ok := gm[p.MatchDomainGroupID]; ok {
			out = append(out, destSet{kind: "dom", values: g.Members})
		}
	}
	if p.MatchAppID != "" {
		if a, ok := am[p.MatchAppID]; ok {
			if len(a.Subnets) > 0 {
				out = append(out, destSet{kind: "addr", values: a.Subnets})
			}
			if len(a.Domains) > 0 {
				out = append(out, destSet{kind: "dom", values: a.Domains})
			}
		}
	}
	return out
}

func destCompatible(a, b Policy, gm map[string]Group, am map[string]App) bool {
	aAny := a.MatchDstGroupID == "" && a.MatchDomainGroupID == "" && a.MatchAppID == ""
	bAny := b.MatchDstGroupID == "" && b.MatchDomainGroupID == "" && b.MatchAppID == ""
	if aAny || bAny {
		return true
	}
	for _, sa := range policyDestSets(a, gm, am) {
		for _, sb := range policyDestSets(b, gm, am) {
			if sa.kind != sb.kind {
				// dst vs domain: cannot prove intersection without resolution.
				continue
			}
			if sa.kind == "addr" {
				if listsIntersect(sa.values, sb.values) {
					return true
				}
				continue
			}
			for _, da := range sa.values {
				for _, db := range sb.values {
					if membersMayMatchSameQName(da, db) {
						return true
					}
				}
			}
		}
	}
	return false
}

func annotateStatuses(policies []Policy, groups []Group, apps []App) {
	gm := groupMap(groups)
	am := appMap(apps)
	for i := range policies {
		p := &policies[i]
		if !p.Enabled {
			p.Status = StatusShadowed
			p.Reason = "已禁用"
			continue
		}
		p.Status = StatusActive
		p.Reason = "将按用户 Override 优先级参与合成"
		for j := 0; j < i; j++ {
			prev := policies[j]
			if !prev.Enabled {
				continue
			}
			if policiesMayConflict(prev, *p, gm, am) {
				p.Status = StatusShadowed
				p.Reason = fmt.Sprintf("可能被更高优先级 Override#%s（%s）遮蔽", prev.ID, prev.Name)
				break
			}
		}
	}
}

func withRefCounts(groups []Group, policies []Policy) []Group {
	counts := map[string]int{}
	for _, p := range policies {
		if p.MatchSrcGroupID != "" {
			counts[p.MatchSrcGroupID]++
		}
		if p.MatchDstGroupID != "" {
			counts[p.MatchDstGroupID]++
		}
		if p.MatchDomainGroupID != "" {
			counts[p.MatchDomainGroupID]++
		}
	}
	out := cloneGroups(groups)
	for i := range out {
		out[i].RefCount = counts[out[i].ID]
	}
	return out
}

func ensureGroupsNotOrphanDeleted(prev, next []Group, policies []Policy) error {
	nextIDs := map[string]struct{}{}
	for _, g := range next {
		nextIDs[g.ID] = struct{}{}
	}
	for _, g := range prev {
		if _, ok := nextIDs[g.ID]; ok {
			continue
		}
		var refs []GroupInUseRef
		for _, p := range policies {
			if p.MatchSrcGroupID == g.ID {
				refs = append(refs, GroupInUseRef{PolicyID: p.ID, PolicyName: p.Name, MatchField: "src"})
			}
			if p.MatchDstGroupID == g.ID {
				refs = append(refs, GroupInUseRef{PolicyID: p.ID, PolicyName: p.Name, MatchField: "dst"})
			}
			if p.MatchDomainGroupID == g.ID {
				refs = append(refs, GroupInUseRef{PolicyID: p.ID, PolicyName: p.Name, MatchField: "domain"})
			}
		}
		if len(refs) > 0 {
			return &GroupInUseError{GroupID: g.ID, GroupName: g.Name, Refs: refs}
		}
	}
	return nil
}

// groupReferencedByPolicy reports whether any policy references the given group.
func groupReferencedByPolicy(groupID string, policies []Policy) bool {
	for _, p := range policies {
		if p.MatchSrcGroupID == groupID || p.MatchDstGroupID == groupID || p.MatchDomainGroupID == groupID {
			return true
		}
	}
	return false
}
