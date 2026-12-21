package policyrouting

import (
	"strings"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
)

// 盒子内置应用：v2.2.7 起收敛后的必备分类（单一数据源）。
// 客户看板「应用分流」与「对象管理 → 应用库」共享同一份内置清单；
// 其余应用一律由管理员在控制平台创建对象组并订阅下发（platform_app_*），
// 不再在固件里内置大而全、难以维护的域名清单。
//
// 规则：
//   - 启动时收敛：缺失的内置应用补建；已存在的内置应用（Source=builtin 且 ID 命中本清单）
//     刷新域名/分类到最新定义，保证单一数据源随版本自动维护（用户要求的"重新检索"升级即生效）。
//   - manual / platform 来源的同 ID 或同名应用不触碰，避免覆盖用户自建 / 平台订阅。
//   - 纯域名走 dnsmasq nftset 后缀匹配，填裸域名即可覆盖子域。
//   - Source=builtin；与 platform（平台订阅）/ manual（自建）区分。
//   - 现网老盒子升级后，PruneObsoleteBuiltinApps 会清理不在本清单的旧内置应用
//     （被策略引用的跳过并打日志，避免策略悬空）。

type BuiltinAppDef struct {
	Key       string
	Name      string
	Category  string
	Domains   []string
	UseCNList bool // 国内流量：用 CN 前缀列表填充 Subnets
}

var builtinAppDefs = []BuiltinAppDef{
	{Key: "domestic", Name: "国内流量", Category: "客户看板", UseCNList: true},
	{Key: "windows_update", Name: "Windows Update", Category: "客户看板", Domains: []string{
		"adl.windows.com", "api.cdp.microsoft.com", "definitionupdates.microsoft.com",
		"delivery.mp.microsoft.com", "dl.delivery.mp.microsoft.com", "download.microsoft.com",
		"emdl.ws.microsoft.com", "prod.do.dsp.mp.microsoft.com",
		"tsfe.trafficshaping.dsp.mp.microsoft.com", "update.microsoft.com",
		"windowsupdate.com", "windowsupdate.microsoft.com", "wustat.windows.com",
	}},
	{Key: "onedrive_sharepoint", Name: "OneDrive/SharePoint", Category: "客户看板", Domains: []string{
		"onedrive.com", "onedrive.live.com", "sharepoint.com", "sharepointonline.com",
		"officeapps.live.com", "office.live.com", "storage.live.com", "1drv.com", "1drv.ms",
	}},
	{Key: "openai", Name: "OpenAI", Category: "客户看板", Domains: []string{
		"openai.com", "chatgpt.com", "oaistatic.com", "oaiusercontent.com",
		"oaistatsig.com", "openaimerge.com", "sora.com", "chat.com",
	}},
	{Key: "apple", Name: "苹果服务", Category: "客户看板", Domains: []string{
		"apple.com", "cdn-apple.com", "icloud.com", "icloud.com.cn", "icloude.com",
		"icloud-content.com", "apple-cloudkit.com", "mzstatic.com", "itunes.com",
		"appstore.com", "me.com", "aaplimg.com", "apple-dns.net", "apple-mapkit.com",
		"push.apple.com", "mask.icloud.com", "mask-h2.icloud.com", "mask-api.icloud.com",
	}},
}

// BuiltinAppDefs 返回内置应用定义的副本（供 api 层派生客户看板视图，保持顺序一致）。
func BuiltinAppDefs() []BuiltinAppDef {
	out := make([]BuiltinAppDef, 0, len(builtinAppDefs))
	for _, d := range builtinAppDefs {
		domains := make([]string, len(d.Domains))
		copy(domains, d.Domains)
		out = append(out, BuiltinAppDef{
			Key:       d.Key,
			Name:      d.Name,
			Category:  d.Category,
			Domains:   domains,
			UseCNList: d.UseCNList,
		})
	}
	return out
}

// BuiltinAppID 返回内置应用的稳定 ID（app_cust_<key>）。
func BuiltinAppID(key string) string { return "app_cust_" + key }

// BuiltinAppIDs 返回当前内置应用的 ID 集合，用作迁移清理时的 keep-set。
func BuiltinAppIDs() map[string]struct{} {
	m := make(map[string]struct{}, len(builtinAppDefs))
	for _, d := range builtinAppDefs {
		m[BuiltinAppID(d.Key)] = struct{}{}
	}
	return m
}

// SeedBuiltinApps 幂等地把内置应用收敛进 apps.json，返回 (created, refreshed, error)：
//   - 缺失的内置应用 → 补建（计入 created）；
//   - 已存在的内置应用（Source=builtin 且 ID 命中内置清单）→ 刷新域名/分类/子网到最新定义
//     （计入 refreshed），保证单一数据源随版本自动维护——用户要求的"重新检索"在升级后即生效，
//     后续版本更新内置域名也无需人工逐台维护；
//   - manual / platform 来源的同 ID 或同名应用 → 不触碰，避免覆盖用户自建 / 平台订阅。
// 直接写 store，不走 Service，避免每条触发一次数据面 apply。失败不影响启动。
func SeedBuiltinApps(st *Store, cfg *config.Config) (created, refreshed int, err error) {
	if st == nil {
		return 0, 0, nil
	}
	apps, err := st.LoadApps()
	if err != nil {
		return 0, 0, err
	}
	merged := make([]App, len(apps))
	copy(merged, apps)
	idxByID := make(map[string]int, len(merged))
	byName := make(map[string]struct{}, len(merged))
	for i := range merged {
		idxByID[merged[i].ID] = i
		if n := strings.ToLower(strings.TrimSpace(merged[i].Name)); n != "" {
			byName[n] = struct{}{}
		}
	}

	changed := false
	for _, def := range builtinAppDefs {
		id := BuiltinAppID(def.Key)
		nameKey := strings.ToLower(def.Name)
		if i, ok := idxByID[id]; ok {
			// 已存在同 ID：仅当它是内置应用时收敛到最新定义；
			// 同 ID 但非内置（异常情况）不触碰。
			if merged[i].Source != SourceBuiltin {
				continue
			}
			merged[i].Domains = append([]string{}, def.Domains...)
			merged[i].Category = def.Category
			if def.UseCNList && cfg != nil {
				if cidrs, cerr := LoadCountryCIDRs(cfg, "cn"); cerr == nil {
					merged[i].Subnets = cidrs
				}
				// CN 列表加载失败时保留已有子网，不清空（打开客户看板时会重试）。
			} else {
				merged[i].Subnets = nil
			}
			refreshed++
			changed = true
			continue
		}
		// 不存在同 ID：若同名应用已存在（用户自建 / 平台订阅同名），跳过避免冲突。
		if _, ok := byName[nameKey]; ok {
			continue
		}
		app := App{
			ID:       id,
			Name:     def.Name,
			Category: def.Category,
			Domains:  append([]string{}, def.Domains...),
			Source:   SourceBuiltin,
		}
		if def.UseCNList && cfg != nil {
			if cidrs, cerr := LoadCountryCIDRs(cfg, "cn"); cerr == nil {
				app.Subnets = cidrs
			}
		}
		if len(app.Domains) == 0 && len(app.Subnets) == 0 {
			// 国内流量依赖 CN 列表：若加载失败则暂不持久化，避免 NormalizeAndValidateApps
			// 因空应用报错导致整批 seed 失败。
			continue
		}
		merged = append(merged, app)
		idxByID[id] = len(merged) - 1
		byName[nameKey] = struct{}{}
		created++
		changed = true
	}
	if !changed {
		return created, refreshed, nil
	}
	norm, err := NormalizeAndValidateApps(merged)
	if err != nil {
		return 0, 0, err
	}
	if err := st.SaveApps(norm); err != nil {
		return 0, 0, err
	}
	return created, refreshed, nil
}

// PruneObsoleteBuiltinApps 删除 Source=builtin 但不在 keep 集合里的旧内置应用。
// 安全锁：
//   - 只删 Source=builtin，不碰 manual / platform 应用；
//   - 仍被任意策略 MatchAppID 引用的跳过（避免策略悬空），计入 skipped。
//
// 幂等：已清理过的盒子再次启动不会重复删。返回 removed/skipped 条数。
func PruneObsoleteBuiltinApps(st *Store, keep map[string]struct{}) (removed, skipped int, err error) {
	if st == nil {
		return 0, 0, nil
	}
	apps, err := st.LoadApps()
	if err != nil {
		return 0, 0, err
	}
	policies, err := st.LoadPolicies()
	if err != nil {
		return 0, 0, err
	}
	referenced := make(map[string]struct{}, len(policies))
	for _, p := range policies {
		if p.MatchAppID != "" {
			referenced[p.MatchAppID] = struct{}{}
		}
	}

	out := make([]App, 0, len(apps))
	for _, a := range apps {
		if a.Source != SourceBuiltin {
			out = append(out, a)
			continue
		}
		if _, isKept := keep[a.ID]; isKept {
			out = append(out, a)
			continue
		}
		if _, inUse := referenced[a.ID]; inUse {
			skipped++
			out = append(out, a)
			continue
		}
		removed++
		// 丢弃
	}
	if removed == 0 {
		return 0, skipped, nil
	}
	if err := st.SaveApps(out); err != nil {
		return 0, 0, err
	}
	return removed, skipped, nil
}
