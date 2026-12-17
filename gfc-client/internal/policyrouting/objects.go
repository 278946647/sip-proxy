package policyrouting

import (
	"fmt"
	"net"
	"strings"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
)

// objectMap indexes objects by ID for group resolution.
func objectMap(objs []Object) map[string]Object {
	m := make(map[string]Object, len(objs))
	for _, o := range objs {
		m[o.ID] = o
	}
	return m
}

// kindAcceptsObjectType reports whether an object type may be a member of a
// group of the given kind.
func kindAcceptsObjectType(kind, typ string) bool {
	switch kind {
	case KindSrcCIDR:
		return typ == ObjectTypeSubnet || typ == ObjectTypeRange
	case KindDstCIDR:
		return typ == ObjectTypeSubnet || typ == ObjectTypeRange || typ == ObjectTypeCountry
	case KindDomain:
		return typ == ObjectTypeFQDN
	case KindGeoIP:
		return typ == ObjectTypeCountry
	default:
		return false
	}
}

// NormalizeAndValidateObjects trims fields, validates values and assigns IDs.
func NormalizeAndValidateObjects(objs []Object) ([]Object, error) {
	out := make([]Object, 0, len(objs))
	seenID := map[string]struct{}{}
	seenName := map[string]struct{}{}
	for i, o := range objs {
		o.ID = trimID(o.ID)
		o.Name = strings.TrimSpace(o.Name)
		o.Type = strings.ToLower(strings.TrimSpace(o.Type))
		o.Value = strings.TrimSpace(o.Value)
		o.Description = strings.TrimSpace(o.Description)
		if o.Name == "" {
			return nil, fmt.Errorf("对象 #%d 名称不能为空", i+1)
		}
		if _, ok := seenName[strings.ToLower(o.Name)]; ok {
			return nil, fmt.Errorf("对象名称重复: %s", o.Name)
		}
		seenName[strings.ToLower(o.Name)] = struct{}{}

		var err error
		switch o.Type {
		case ObjectTypeSubnet:
			if !strings.Contains(o.Value, "/") {
				return nil, fmt.Errorf("对象 %q 网段须为 CIDR（如 10.0.0.0/24）", o.Name)
			}
			o.Value, err = normalizeIPOrCIDR(o.Value)
		case ObjectTypeRange:
			o.Value, err = normalizeRangeValue(o.Value)
		case ObjectTypeFQDN:
			o.Value, err = normalizeFQDN(o.Value)
		case ObjectTypeCountry:
			o.Value, err = normalizeCountryCode(o.Value)
		default:
			return nil, fmt.Errorf("对象 %q 类型无效: %s（允许 subnet|range|fqdn|country）", o.Name, o.Type)
		}
		if err != nil {
			return nil, fmt.Errorf("对象 %q: %w", o.Name, err)
		}

		if o.ID == "" {
			o.ID = newID("obj_")
		}
		if _, ok := seenID[o.ID]; ok {
			return nil, fmt.Errorf("对象 id 重复: %s", o.ID)
		}
		seenID[o.ID] = struct{}{}
		out = append(out, o)
	}
	return out, nil
}

func normalizeRangeValue(raw string) (string, error) {
	parts := strings.SplitN(raw, "-", 2)
	if len(parts) != 2 {
		return "", fmt.Errorf("IP 范围格式应为 起始-结束（如 10.0.0.1-10.0.0.9）")
	}
	start := net.ParseIP(strings.TrimSpace(parts[0]))
	end := net.ParseIP(strings.TrimSpace(parts[1]))
	if start == nil || start.To4() == nil {
		return "", fmt.Errorf("范围起始 IP 无效: %q", parts[0])
	}
	if end == nil || end.To4() == nil {
		return "", fmt.Errorf("范围结束 IP 无效: %q", parts[1])
	}
	s := ipToUint32(start.To4())
	e := ipToUint32(end.To4())
	if s > e {
		return "", fmt.Errorf("范围起始 IP 不能大于结束 IP")
	}
	return start.To4().String() + "-" + end.To4().String(), nil
}

func ipToUint32(ip net.IP) uint32 {
	v4 := ip.To4()
	if v4 == nil {
		return 0
	}
	return uint32(v4[0])<<24 | uint32(v4[1])<<16 | uint32(v4[2])<<8 | uint32(v4[3])
}

// objectRangeCIDRs expands a normalized "start-end" value into merged CIDRs.
func objectRangeCIDRs(value string) []string {
	parts := strings.SplitN(value, "-", 2)
	if len(parts) != 2 {
		return nil
	}
	start := net.ParseIP(strings.TrimSpace(parts[0]))
	end := net.ParseIP(strings.TrimSpace(parts[1]))
	if start == nil || start.To4() == nil || end == nil || end.To4() == nil {
		return nil
	}
	return rangeToCIDRs(uint64(ipToUint32(start.To4())), uint64(ipToUint32(end.To4())))
}

// ExpandObjectCIDRs materializes a list of object IDs into their static CIDR
// members, for inlining into firewall nft filter rules. Only subnet and range
// objects resolve to CIDRs; fqdn and country objects cannot be inlined into a
// plain nft filter and are returned in `skipped` so the caller can warn the
// operator (B-3: 防火墙策略引用对象).
func ExpandObjectCIDRs(objs []Object, ids []string) (resolved map[string][]string, skipped []string) {
	resolved = map[string][]string{}
	if len(ids) == 0 {
		return resolved, nil
	}
	om := objectMap(objs)
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		o, ok := om[id]
		if !ok {
			skipped = append(skipped, id)
			continue
		}
		switch o.Type {
		case ObjectTypeSubnet:
			if o.Value != "" {
				resolved[id] = append(resolved[id], o.Value)
			}
		case ObjectTypeRange:
			resolved[id] = append(resolved[id], objectRangeCIDRs(o.Value)...)
		default:
			// fqdn / country cannot be inlined into nft filter rules.
			skipped = append(skipped, id)
		}
	}
	return resolved, skipped
}

type resolvedGroupValues struct {
	Values    []string
	Countries []string
}

// resolveGroupValues merges legacy inline members with object values. Countries
// are returned separately so the caller can expand them via the geoip cache.
func resolveGroupValues(g Group, objs map[string]Object) resolvedGroupValues {
	var out resolvedGroupValues
	seen := map[string]struct{}{}
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		if _, ok := seen[v]; ok {
			return
		}
		seen[v] = struct{}{}
		out.Values = append(out.Values, v)
	}
	seenCC := map[string]struct{}{}
	addCountry := func(cc string) {
		cc = strings.ToLower(strings.TrimSpace(cc))
		if cc == "" {
			return
		}
		if _, ok := seenCC[cc]; ok {
			return
		}
		seenCC[cc] = struct{}{}
		out.Countries = append(out.Countries, cc)
	}

	legacyGeo := g.Kind == KindGeoIP
	for _, m := range g.Members {
		if legacyGeo {
			addCountry(m)
			continue
		}
		add(m)
	}
	for _, id := range g.MemberIDs {
		o, ok := objs[strings.TrimSpace(id)]
		if !ok || !kindAcceptsObjectType(g.Kind, o.Type) {
			continue
		}
		switch o.Type {
		case ObjectTypeSubnet:
			add(o.Value)
		case ObjectTypeRange:
			for _, c := range objectRangeCIDRs(o.Value) {
				add(c)
			}
		case ObjectTypeFQDN:
			add(o.Value)
		case ObjectTypeCountry:
			addCountry(o.Value)
		}
	}
	return out
}

// ResolveGroups returns copies of groups whose Members are fully materialized:
// object values are inlined, ranges are expanded to CIDRs and country objects
// are expanded from the local geoip cache (downloaded once when allowDownload).
func ResolveGroups(cfg *config.Config, groups []Group, objs []Object, allowDownload bool) ([]Group, []string) {
	om := objectMap(objs)
	out := make([]Group, len(groups))
	copy(out, groups)

	resolved := make([]resolvedGroupValues, len(out))
	var missing []string
	markMissing := map[string]bool{}
	for i, g := range out {
		resolved[i] = resolveGroupValues(g, om)
		for _, cc := range resolved[i].Countries {
			if markMissing[cc] {
				continue
			}
			if _, err := LoadCountryCIDRs(cfg, cc); err != nil {
				markMissing[cc] = true
				missing = append(missing, cc)
			}
		}
	}
	if len(missing) > 0 && allowDownload {
		_, _ = SyncCountries(cfg, missing)
	}

	var warnings []string
	for i := range out {
		g := &out[i]
		if g.Kind == KindDomain {
			g.Members = resolved[i].Values
			continue
		}
		all := make([]string, 0, len(resolved[i].Values))
		for _, v := range resolved[i].Values {
			if !strings.Contains(v, "/") {
				v += "/32"
			}
			all = append(all, v)
		}
		var lacking []string
		for _, cc := range resolved[i].Countries {
			cidrs, err := LoadCountryCIDRs(cfg, cc)
			if err != nil || len(cidrs) == 0 {
				lacking = append(lacking, cc)
				continue
			}
			all = append(all, cidrs...)
		}
		g.Members = mergeCIDRStrings(all)
		if len(lacking) > 0 {
			warnings = append(warnings, fmt.Sprintf("组 %s: GeoIP 国家 %s 无本地数据，集合可能不完整（请在数据源页同步）", g.Name, strings.Join(lacking, ",")))
		}
	}
	return out, warnings
}

// withObjectRefCounts fills Object.RefCount from group membership.
func withObjectRefCounts(objs []Object, groups []Group) []Object {
	counts := map[string]int{}
	for _, g := range groups {
		for _, id := range g.MemberIDs {
			counts[id]++
		}
	}
	out := make([]Object, len(objs))
	copy(out, objs)
	for i := range out {
		out[i].RefCount = counts[out[i].ID]
	}
	return out
}

func objectRefs(objectID string, groups []Group) []ObjectInUseRef {
	var refs []ObjectInUseRef
	for _, g := range groups {
		for _, id := range g.MemberIDs {
			if id == objectID {
				refs = append(refs, ObjectInUseRef{GroupID: g.ID, GroupName: g.Name})
				break
			}
		}
	}
	return refs
}
