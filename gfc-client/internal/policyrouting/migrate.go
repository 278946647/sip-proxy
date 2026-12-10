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
	SourceBuiltin      = "builtin"
	legacyIDPrefix     = "imp_"
)

// MigrateLegacyObjects performs the one-time legacy import at startup:
//  1. When policy-routing/objects.json does not exist yet, every legacy
//     internal/objects Address becomes a unified Object (IDs and names kept).
//  2. Legacy addresses/groups/apps are mirrored into policyrouting groups as
//     before; single-address groups additionally reference the imported object.
//
// It never overwrites an existing objects.json, so user edits survive restarts.
func MigrateLegacyObjects(st *Store, objs *objects.Manager) (objectsCount int, groupsCount int, err error) {
	if st == nil || objs == nil {
		return 0, 0, nil
	}
	if !st.ObjectsFileExists() {
		addrs, _, _, lerr := objs.Store().LoadAll()
		if lerr != nil {
			return 0, 0, fmt.Errorf("load legacy objects: %w", lerr)
		}
		imported := make([]Object, 0, len(addrs))
		for _, a := range addrs {
			// 平台对象由 SyncPlatformObjects 负责 mirror（Source=platform），
			// 不走旧版导入，避免同 ID 重复。
			if a.Platform {
				continue
			}
			if o, ok := objectFromLegacyAddress(a); ok {
				imported = append(imported, o)
			}
		}
		if err := st.SaveObjects(imported); err != nil {
			return 0, 0, err
		}
		objectsCount = len(imported)
	}
	// Best effort: import the legacy app entries once so the application
	// library starts populated. Skipped when apps.json already exists.
	_, _ = MigrateLegacyApps(st, objs)
	groupsCount, err = ImportLegacyObjects(st, objs)
	return objectsCount, groupsCount, err
}

// MigrateLegacyApps imports legacy objects.AppEntry records into apps.json when
// it does not exist yet. Kind (proxy/direct) is intentionally dropped: an
// application is only a match target now, never an action.
func MigrateLegacyApps(st *Store, objs *objects.Manager) (int, error) {
	if st == nil || objs == nil || st.AppsFileExists() {
		return 0, nil
	}
	_, _, apps, err := objs.Store().LoadAll()
	if err != nil {
		return 0, fmt.Errorf("load legacy apps: %w", err)
	}
	imported := make([]App, 0, len(apps))
	for _, a := range apps {
		if a.Platform {
			continue // 平台应用由 SyncPlatformObjects 负责，避免重复
		}
		app := App{
			ID:          a.ID,
			Name:        strings.TrimSpace(a.Name),
			Category:    strings.TrimSpace(a.Category),
			Description: strings.TrimSpace(a.Desc),
			Domains:     append([]string{}, a.Domains...),
			Subnets:     append([]string{}, a.Subnets...),
			Source:      SourceLegacyImport,
		}
		if app.ID == "" || app.Name == "" {
			continue
		}
		imported = append(imported, app)
	}
	if len(imported) == 0 {
		return 0, st.SaveApps([]App{})
	}
	norm, err := NormalizeAndValidateApps(imported)
	if err != nil {
		return 0, err
	}
	return len(norm), st.SaveApps(norm)
}

// objectFromLegacyAddress converts an internal/objects Address into a unified
// Object, preserving ID, name and value. Invalid/empty values are skipped.
func objectFromLegacyAddress(a objects.Address) (Object, bool) {
	o := Object{
		ID:          a.ID,
		Name:        strings.TrimSpace(a.Name),
		Description: strings.TrimSpace(a.Desc),
		Source:      SourceLegacyImport,
	}
	if o.ID == "" || o.Name == "" {
		return Object{}, false
	}
	switch a.Kind {
	case objects.KindSubnet:
		v := strings.TrimSpace(a.CIDR)
		if v == "" || !strings.Contains(v, "/") {
			return Object{}, false
		}
		o.Type, o.Value = ObjectTypeSubnet, v
	case objects.KindRange:
		s, e := strings.TrimSpace(a.StartIP), strings.TrimSpace(a.EndIP)
		if s == "" || e == "" {
			return Object{}, false
		}
		o.Type, o.Value = ObjectTypeRange, s+"-"+e
	case objects.KindFQDN:
		v := strings.TrimSpace(a.Domain)
		if v == "" {
			return Object{}, false
		}
		o.Type, o.Value = ObjectTypeFQDN, v
	case objects.KindGeoIP:
		v := strings.ToLower(strings.TrimSpace(a.CountryCode))
		if len(v) != 2 {
			return Object{}, false
		}
		o.Type, o.Value = ObjectTypeCountry, v
	default:
		return Object{}, false
	}
	return o, true
}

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
	// Object IDs available for MemberIDs linking (empty when the object store
	// has not been migrated yet, e.g. in unit tests).
	objIDs := map[string]struct{}{}
	if stored, oerr := st.LoadObjects(); oerr == nil {
		for _, o := range stored {
			objIDs[o.ID] = struct{}{}
		}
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
		// Standalone legacy addresses map 1:1 to an imported Object; link it so
		// the UI can show and edit the source object directly.
		if len(g.Members) == 1 && g.LegacyID != "" {
			if _, ok := objIDs[g.LegacyID]; ok {
				g.MemberIDs = []string{g.LegacyID}
			}
		}
		want[g.ID] = g
	}

	// 1. Standalone addresses (not members of any legacy group).
	for _, a := range addrs {
		if a.Platform || memberOf[a.ID] {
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
		if lg.Platform {
			continue // 平台组由 SyncPlatformObjects 负责，避免同名/同 ID 重复
		}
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
		if app.Platform {
			continue // 平台应用由 SyncPlatformObjects 负责，避免同名重复
		}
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
				// Keep user-applied object links across refreshes.
				if len(desired.MemberIDs) == 0 && len(g.MemberIDs) > 0 {
					desired.MemberIDs = append([]string{}, g.MemberIDs...)
				}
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
