package policyrouting

import (
	"encoding/json"
	"strings"

	"github.com/278946647/sip-proxy/gfc-client/internal/objects"
)

// SourcePlatform marks objects/apps mirrored from the control-plane object
// directory. SyncPlatformObjects only replaces entries carrying this source;
// manual and legacy_import entries are preserved.
const SourcePlatform = "platform"

// SyncPlatformObjects mirrors platform-managed objects (Platform=true) from
// the unified objects store into the policyrouting store, so a subsequent
// Apply materializes them into nft. Only Source=platform entries are replaced;
// manual / legacy_import entries survive. Returns changed=true when the
// policyrouting store was modified (caller should then Apply).
func SyncPlatformObjects(st *Store, objStore *objects.Store) (changed bool, err error) {
	if st == nil || objStore == nil {
		return false, nil
	}
	addrs, objGroups, apps, err := objStore.LoadAll()
	if err != nil {
		return false, err
	}

	// --- objects (ip / domain / geoip) ---
	var platObjs []Object
	for _, a := range addrs {
		if !a.Platform {
			continue
		}
		if o, ok := objectFromPlatformAddress(a); ok {
			platObjs = append(platObjs, o)
		}
	}
	existing, err := st.LoadObjects()
	if err != nil {
		return false, err
	}
	kept := make([]Object, 0, len(existing))
	for _, o := range existing {
		if o.Source != SourcePlatform {
			kept = append(kept, o)
		}
	}
	mergedObjs := append(kept, platObjs...)
	if !jsonEqual(existing, mergedObjs) {
		if err := st.SaveObjects(mergedObjs); err != nil {
			return false, err
		}
		changed = true
	}

	// --- apps ---
	// 镜像「策略 → 对象管理 → 应用」的全部条目（平台下发 + 对象库本地录入），
	// 否则客户看板「从应用库添加」与本机应用库看到的不是同一份列表。
	var platApps []App
	for _, a := range apps {
		if app := appFromPlatformEntry(a); app != nil {
			platApps = append(platApps, *app)
		}
	}
	existingApps, err := st.LoadApps()
	if err != nil {
		return false, err
	}
	// 只保护「非平台」条目不被平台同 ID 覆盖；平台条目每轮全量替换。
	// 注意：keptAppIDs 只能登记非平台 ID。若把已存在的平台 app ID 也登记，
	// 下一轮 mirror 会因「dup」跳过它，导致平台 app 被交替擦除——表现为
	// 对象管理里应用忽隐忽现、策略报「应用不存在」（50.21 / 88.184 故障）。
	keptApps := make([]App, 0, len(existingApps))
	keptAppIDs := make(map[string]struct{}, len(existingApps))
	for _, a := range existingApps {
		if a.Source != SourcePlatform {
			keptAppIDs[a.ID] = struct{}{}
			keptApps = append(keptApps, a)
		}
	}
	mergedApps := keptApps
	for _, a := range platApps {
		if _, dup := keptAppIDs[a.ID]; dup {
			continue
		}
		mergedApps = append(mergedApps, a)
	}
	if !jsonEqual(existingApps, mergedApps) {
		if err := st.SaveApps(mergedApps); err != nil {
			return false, err
		}
		changed = true
	}

	// --- groups ---
	// 把平台 AddressGroup 镜像成 policyrouting Group，MemberIDs 指向已 mirror
	// 的 platform Object。ip→dst_cidr / domain→domain / geoip→geoip，app 走
	// MatchAppID 不建组。这样盒子本地 web 的对象库与策略页能看到并手动引用
	// 整个平台组；用户引用后 Apply 即展开到 nft。
	addrByID := make(map[string]objects.Address, len(addrs))
	for _, a := range addrs {
		addrByID[a.ID] = a
	}
	platObjIDs := make(map[string]struct{}, len(platObjs))
	for _, o := range platObjs {
		platObjIDs[o.ID] = struct{}{}
	}
	var platGroups []Group
	for _, lg := range objGroups {
		if !lg.Platform || len(lg.MemberIDs) == 0 {
			continue
		}
		kind := ""
		for _, mid := range lg.MemberIDs {
			a, ok := addrByID[mid]
			if !ok {
				continue
			}
			switch a.Kind {
			case objects.KindSubnet, objects.KindRange:
				kind = KindDstCIDR
			case objects.KindFQDN:
				kind = KindDomain
			case objects.KindGeoIP:
				kind = KindGeoIP
			}
			if kind != "" {
				break
			}
		}
		if kind == "" {
			continue
		}
		memberIDs := make([]string, 0, len(lg.MemberIDs))
		for _, mid := range lg.MemberIDs {
			if _, ok := platObjIDs[mid]; ok {
				memberIDs = append(memberIDs, mid)
			}
		}
		if len(memberIDs) == 0 {
			continue
		}
		platGroups = append(platGroups, Group{
			ID:          lg.ID,
			Name:        strings.TrimSpace(lg.Name),
			Kind:        kind,
			MemberIDs:   memberIDs,
			Description: strings.TrimSpace(lg.Desc),
			Source:      SourcePlatform,
		})
	}
	existingGroups, policies, err := st.LoadAll()
	if err != nil {
		return changed, err
	}
	keptGroups := make([]Group, 0, len(existingGroups))
	for _, g := range existingGroups {
		// 移除平台组：Source=platform，或 ID 前缀 platform_grp_（防止前端
		// 保存时把 source 误丢成 manual 后无法刷新，造成同 ID 重复）。
		if g.Source == SourcePlatform || strings.HasPrefix(g.ID, "platform_grp_") {
			continue
		}
		keptGroups = append(keptGroups, g)
	}
	mergedGroups := append(keptGroups, platGroups...)
	if !jsonEqual(existingGroups, mergedGroups) {
		if err := st.SaveAll(mergedGroups, policies); err != nil {
			return changed, err
		}
		changed = true
	}
	return changed, nil
}

// objectFromPlatformAddress converts a platform objects.Address into a
// policyrouting Object. Mirrors objectFromLegacyAddress but tags Source=platform.
func objectFromPlatformAddress(a objects.Address) (Object, bool) {
	o := Object{
		ID:          a.ID,
		Name:        strings.TrimSpace(a.Name),
		Description: strings.TrimSpace(a.Desc),
		Source:      SourcePlatform,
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

// appFromPlatformEntry converts a platform objects.AppEntry into a policyrouting App.
func appFromPlatformEntry(a objects.AppEntry) *App {
	name := strings.TrimSpace(a.Name)
	if a.ID == "" || name == "" {
		return nil
	}
	// 平台下发数据绕过 NormalizeAndValidateApps，必须在此清洗：丢弃 IPv6 /
	// 非法子网与非法域名，否则它们会原样进入 apps.json，最终把 nft ipv4_addr
	// 集整批写挂（Microsoft 365 故障即此因）。
	subnets := filterValidIPv4Subnets(a.Subnets)
	domains := filterValidDomains(a.Domains)
	if len(subnets) == 0 && len(domains) == 0 {
		return nil
	}
	return &App{
		ID:          a.ID,
		Name:        name,
		Category:    strings.TrimSpace(a.Category),
		Description: strings.TrimSpace(a.Desc),
		Domains:     domains,
		Subnets:     subnets,
		Source:      SourcePlatform,
	}
}

// jsonEqual compares two values by their canonical JSON encoding. Used for
// cheap change detection before an atomic store write.
func jsonEqual(a, b any) bool {
	ra, _ := json.Marshal(a)
	rb, _ := json.Marshal(b)
	return string(ra) == string(rb)
}
