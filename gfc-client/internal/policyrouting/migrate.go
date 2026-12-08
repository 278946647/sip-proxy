package policyrouting

import (
	"fmt"
	"strings"

	"github.com/278946647/sip-proxy/gfc-client/internal/objects"
)

// Group source markers. Empty Source is treated as manual by callers.
const (
	SourceManual       = "manual"
	SourceLegacyImport = "legacy_import"
	legacyIDPrefix     = "imp_"
)

// ImportLegacyObjects mirrors legacy objects.json entries into policyrouting
// groups as a one-way, read-only mirror. objects.json is never modified.
//
// Guarantees:
//   - Idempotent: re-running produces the same on-disk state.
//   - Never touches manual groups (Source != legacy_import), even on ID/name
//     collision — only groups carrying an imp_<kind>_<id> ID and
//     Source=legacy_import are created or refreshed.
//   - geoip addresses are skipped (policyrouting has no geoip Kind yet; P4
//     materializes them).
//   - An imported group whose backing object disappeared from objects.json is
//     dropped from the mirror, EXCEPT when a policy still references it — in
//     that case the stale group is kept to avoid orphaning the policy.
//
// Returns the number of desired imported groups.
func ImportLegacyObjects(st *Store, objs *objects.Manager) (int, error) {
	if st == nil || objs == nil {
		return 0, nil
	}
	addrs, legacyGroups, apps, err := objs.Store().LoadAll()
	if err != nil {
		return 0, fmt.Errorf("load legacy objects: %w", err)
	}
	existing, policies, err := st.LoadAll()
	if err != nil {
		return 0, err
	}

	addrMap := make(map[string]objects.Address, len(addrs))
	for _, a := range addrs {
		addrMap[a.ID] = a
	}
	memberOf := make(map[string]bool)
	for _, lg := range legacyGroups {
		for _, mid := range lg.MemberIDs {
			memberOf[mid] = true
		}
	}

	want := make(map[string]Group)
	addImported := func(g Group) {
		if g.Kind == "" || len(g.Members) == 0 {
			return
		}
		g.Source = SourceLegacyImport
		g.RefCount = 0
		want[g.ID] = g
	}

	// 1. Standalone addresses (not members of any legacy group).
	for _, a := range addrs {
		if memberOf[a.ID] {
			continue
		}
		id := legacyIDPrefix + "addr_" + a.ID
		desc := legacyDesc("address", a.ID, a.Action)
		switch a.Kind {
		case objects.KindGeoIP:
			// skip — P4 materializes geoip.
			continue
		case objects.KindFQDN:
			if d := strings.TrimSpace(a.Domain); d != "" {
				addImported(Group{ID: id, Name: a.Name, Kind: KindDomain, Members: []string{d}, Description: desc, LegacyID: a.ID})
			}
		case objects.KindSubnet:
			if c := strings.TrimSpace(a.CIDR); c != "" {
				addImported(Group{ID: id, Name: a.Name, Kind: KindDstCIDR, Members: []string{c}, Description: desc, LegacyID: a.ID})
			}
		case objects.KindRange:
			addImported(Group{ID: id, Name: a.Name, Kind: KindDstCIDR, Members: objects.IPRangeToCIDRs(a.StartIP, a.EndIP), Description: desc, LegacyID: a.ID})
		}
	}

	// 2. Legacy address groups: expand members, split mixed CIDR/domain into
	//    two groups (dst_cidr + domain) when both are present.
	for _, lg := range legacyGroups {
		var cidrs, doms []string
		for _, mid := range lg.MemberIDs {
			a, ok := addrMap[mid]
			if !ok {
				continue
			}
			switch a.Kind {
			case objects.KindSubnet:
				cidrs = append(cidrs, a.CIDR)
			case objects.KindRange:
				cidrs = append(cidrs, objects.IPRangeToCIDRs(a.StartIP, a.EndIP)...)
			case objects.KindFQDN:
				doms = append(doms, a.Domain)
			case objects.KindGeoIP:
				// skip
			}
		}
		desc := legacyDesc("group", lg.ID, lg.Action)
		if len(cidrs) > 0 {
			addImported(Group{ID: legacyIDPrefix + "grp_cidr_" + lg.ID, Name: lg.Name, Kind: KindDstCIDR, Members: cidrs, Description: desc, LegacyID: lg.ID})
		}
		if len(doms) > 0 {
			addImported(Group{ID: legacyIDPrefix + "grp_dom_" + lg.ID, Name: lg.Name, Kind: KindDomain, Members: doms, Description: desc, LegacyID: lg.ID})
		}
	}

	// 3. Apps: domains → domain group, subnets → dst_cidr group.
	for _, app := range apps {
		desc := legacyDesc("app:"+app.Kind, app.ID, app.Category)
		if len(app.Domains) > 0 {
			addImported(Group{ID: legacyIDPrefix + "app_dom_" + app.ID, Name: app.Name, Kind: KindDomain, Members: app.Domains, Description: desc, LegacyID: app.ID})
		}
		if len(app.Subnets) > 0 {
			addImported(Group{ID: legacyIDPrefix + "app_cidr_" + app.ID, Name: app.Name, Kind: KindDstCIDR, Members: app.Subnets, Description: desc, LegacyID: app.ID})
		}
	}

	// Merge: manual groups pass through untouched; legacy_import groups are
	// refreshed from `want` or dropped when no longer backed (unless referenced).
	merged := make([]Group, 0, len(existing)+len(want))
	handled := make(map[string]struct{}, len(want))
	for _, g := range existing {
		if g.Source == SourceLegacyImport {
			if desired, ok := want[g.ID]; ok {
				merged = append(merged, desired)
				handled[g.ID] = struct{}{}
				continue
			}
			// Backing object gone: drop unless a policy still references it.
			if groupReferencedByPolicy(g.ID, policies) {
				merged = append(merged, g)
			}
			continue
		}
		merged = append(merged, g) // manual: never modified
	}
	for id, g := range want {
		if _, ok := handled[id]; ok {
			continue
		}
		merged = append(merged, g)
	}

	if err := st.SaveAll(merged, policies); err != nil {
		return 0, err
	}
	return len(want), nil
}

func legacyDesc(kind, id, extra string) string {
	parts := []string{"从旧对象自动导入", kind, id}
	if extra = strings.TrimSpace(extra); extra != "" {
		parts = append(parts, extra)
	}
	return strings.Join(parts, " / ")
}
