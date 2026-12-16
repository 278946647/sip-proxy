package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/278946647/sip-proxy/gfc-client/internal/policyrouting"
)

// 客户看板：应用分流 / 实时连接 / 活动接口流量。
// 应用分流复用 policyrouting 的 App + Policy 模型：每个分类对应一个应用，
// 客户选择的出口持久化为一条 MatchAppID 策略，因此不会产生第二套配置。

const (
	customerAppSource    = "customer"
	builtinAppSource     = "builtin"
	customerPolicyPrefix = "ovr_cust_"
)

type builtinAppDef struct {
	Key        string
	Name       string
	Domains    []string
	UseCNList  bool
	UseGFWList bool
}

// 客户侧必备分类（顺序即展示顺序）。域名列表保持精简，覆盖常用服务；
// 更精细的分类可在“自定义应用”里补充。
var customerBuiltinApps = []builtinAppDef{
	{
		Key:  "overseas",
		Name: "海外流量",
		Domains: []string{
			"google.com", "googleapis.com", "gstatic.com", "googlevideo.com", "youtube.com", "ytimg.com",
			"facebook.com", "fbcdn.net", "instagram.com", "cdninstagram.com", "twitter.com", "x.com", "twimg.com",
			"telegram.org", "t.me", "whatsapp.com", "whatsapp.net", "netflix.com", "nflxvideo.net", "nflximg.net",
			"github.com", "githubusercontent.com", "wikipedia.org", "wikimedia.org", "reddit.com",
			"discord.com", "discordapp.com", "spotify.com", "twitch.tv", "amazon.com", "cloudfront.net",
			"medium.com", "quora.com", "stackoverflow.com", "dropbox.com", "notion.so", "slack.com", "zoom.us",
			"pinterest.com", "tumblr.com", "vimeo.com", "soundcloud.com", "bbc.com", "cnn.com", "nytimes.com",
		},
		UseGFWList: true,
	},
	{
		Key:       "domestic",
		Name:      "国内流量",
		UseCNList: true,
	},
	{
		Key:  "apple",
		Name: "苹果服务",
		Domains: []string{
			"apple.com", "icloud.com", "icloude.com", "icloud-content.com", "mzstatic.com", "apple-cloudkit.com",
			"cdn-apple.com", "appstore.com", "itunes.com", "apple.co", "me.com", "aaplimg.com", "apple-dns.net",
			"mask.icloud.com", "mask-h2.icloud.com", "appleid.apple.com", "apple.news", "push.apple.com",
		},
	},
	{
		Key:  "microsoft",
		Name: "微软服务",
		Domains: []string{
			"microsoft.com", "microsoftonline.com", "live.com", "office.com", "office.net", "office365.com",
			"outlook.com", "hotmail.com", "msn.com", "bing.com", "windows.com", "windowsupdate.com",
			"microsoftedge.com", "azure.com", "azureedge.net", "sharepoint.com", "onedrive.com",
			"teams.microsoft.com", "skype.com", "xbox.com", "xboxlive.com", "msftconnecttest.com",
			"visualstudio.com", "copilot.microsoft.com", "linkedin.com",
		},
	},
	{
		Key:  "openai",
		Name: "OpenAI",
		Domains: []string{
			"openai.com", "chatgpt.com", "chat.com", "oaistatic.com", "oaiusercontent.com",
			"openai.azure.com", "sora.com", "platform.openai.com",
		},
	},
	{
		Key:  "tiktok",
		Name: "TikTok",
		Domains: []string{
			"tiktok.com", "tiktokcdn.com", "tiktokv.com", "tiktokcdn-us.com", "byteoversea.com",
			"ibytedtos.com", "ibytedapm.com", "muscdn.com", "musical.ly", "ttwstatic.com", "ttoverseaus.net",
		},
	},
	{
		Key:  "overseas_domain",
		Name: "海外域名",
		Domains: []string{
			"google.com", "youtube.com", "facebook.com", "twitter.com", "instagram.com", "telegram.org",
			"whatsapp.com", "wikipedia.org", "github.com", "reddit.com", "nytimes.com", "bbc.co.uk",
			"bloomberg.com", "medium.com", "quora.com", "discord.com", "openai.com", "chatgpt.com",
			"tiktok.com", "spotify.com", "netflix.com", "hulu.com", "disneyplus.com", "twitch.tv",
			"pinterest.com", "tumblr.com", "soundcloud.com", "vimeo.com", "dropbox.com", "slack.com",
			"zoom.us", "notion.so", "archive.org", "reuters.com", "dw.com", "ft.com", "wsj.com",
			"economist.com", "theguardian.com", "washingtonpost.com", "cnn.com", "huffpost.com",
		},
	},
}

func builtinAppID(key string) string {
	return "app_cust_" + key
}

type resolvedBuiltin struct {
	Key string
	App policyrouting.App
}

// resolveBuiltinApps 确保内置分类存在并返回（按展示顺序）。
// hidden 中的分类不再自动创建，也不再展示（管理员可移除内置分类）。
// 若同名应用已存在（例如管理员在应用库里手工建过），直接复用，避免重复。
func (s *Server) resolveBuiltinApps(svc *policyrouting.Service, hidden map[string]bool) ([]resolvedBuiltin, error) {
	apps, err := svc.GetApps()
	if err != nil {
		return nil, err
	}
	byID := map[string]policyrouting.App{}
	byName := map[string]policyrouting.App{}
	for _, a := range apps {
		byID[a.ID] = a
		byName[strings.ToLower(strings.TrimSpace(a.Name))] = a
	}

	out := make([]resolvedBuiltin, 0, len(customerBuiltinApps))
	for _, def := range customerBuiltinApps {
		if hidden[def.Key] {
			continue
		}
		if a, ok := byID[builtinAppID(def.Key)]; ok {
			out = append(out, resolvedBuiltin{Key: def.Key, App: a})
			continue
		}
		if a, ok := byName[strings.ToLower(def.Name)]; ok {
			out = append(out, resolvedBuiltin{Key: def.Key, App: a})
			continue
		}
		app := policyrouting.App{
			ID:       builtinAppID(def.Key),
			Name:     def.Name,
			Category: "客户看板",
			Domains:  append([]string{}, def.Domains...),
			Source:   builtinAppSource,
		}
		if def.UseCNList {
			if cidrs, cerr := policyrouting.LoadCountryCIDRs(s.cfg, "cn"); cerr == nil {
				app.Subnets = cidrs
			}
		}
		if def.UseGFWList {
			app.Subnets = loadBundledCIDRs(s.cfg.Paths.Root, "gfw_ip_list.txt")
		}
		if len(app.Domains) == 0 && len(app.Subnets) == 0 {
			out = append(out, resolvedBuiltin{Key: def.Key, App: app})
			continue
		}
		created, cerr := svc.CreateApp(app)
		if cerr != nil {
			out = append(out, resolvedBuiltin{Key: def.Key, App: app})
			continue
		}
		out = append(out, resolvedBuiltin{Key: def.Key, App: created})
	}
	return out, nil
}

// loadBundledCIDRs 读取随包分发的 IP 列表（容错，失败返回 nil）。
func loadBundledCIDRs(root, name string) []string {
	for _, p := range []string{
		filepath.Join(root, "share", "easymosdns", "rules", name),
		filepath.Join(root, "etc", "rules", name),
	} {
		data, err := os.ReadFile(p)
		if err != nil || len(data) == 0 {
			continue
		}
		return policyrouting.ParseGeoIPText(data)
	}
	return nil
}

type customerAppSplitItem struct {
	ID            string `json:"id"`
	Key           string `json:"key,omitempty"`
	Name          string `json:"name"`
	Builtin       bool   `json:"builtin"`
	Source        string `json:"source,omitempty"`
	Description   string `json:"description,omitempty"`
	DomainCount   int    `json:"domain_count"`
	SubnetCount   int    `json:"subnet_count"`
	PolicyID      string `json:"policy_id,omitempty"`
	Action        string `json:"action"`
	TunnelID      string `json:"tunnel_id,omitempty"`
	PolicyEnabled bool   `json:"policy_enabled"`
}

type customerAppOption struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	DomainCount int    `json:"domain_count"`
	SubnetCount int    `json:"subnet_count"`
	Source      string `json:"source,omitempty"`
}

type customerHiddenBuiltin struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type customerAppSplitView struct {
	Items          []customerAppSplitItem  `json:"items"`
	AvailableApps  []customerAppOption     `json:"available_apps"`
	HiddenBuiltins []customerHiddenBuiltin `json:"hidden_builtins"`
	Tunnels        []map[string]any        `json:"tunnels"`
	Egress         map[string]any          `json:"egress"`
	DefaultAction  string                  `json:"default_action"`
}

func (s *Server) getCustomerAppSplit(c *gin.Context) {
	svc := s.policyRouting()
	view, err := policyrouting.NewStore(s.cfg).LoadCustomerView()
	if err != nil {
		view = policyrouting.CustomerView{}
	}
	hidden := map[string]bool{}
	for _, key := range view.HiddenBuiltins {
		hidden[key] = true
	}
	visible := map[string]bool{}
	for _, id := range view.VisibleApps {
		visible[id] = true
	}

	builtins, err := s.resolveBuiltinApps(svc, hidden)
	if err != nil {
		s.fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	allApps, err := svc.GetApps()
	if err != nil {
		s.fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	policies, err := svc.GetPolicies()
	if err != nil {
		s.fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	policyByApp := map[string]policyrouting.Policy{}
	for _, p := range policies {
		if p.MatchAppID == "" {
			continue
		}
		if _, ok := policyByApp[p.MatchAppID]; !ok {
			policyByApp[p.MatchAppID] = p
		}
	}

	items := make([]customerAppSplitItem, 0, len(builtins)+len(allApps))
	seen := map[string]bool{}
	appendItem := func(a policyrouting.App, key string, builtin bool) {
		if seen[a.ID] {
			return
		}
		seen[a.ID] = true
		item := customerAppSplitItem{
			ID:          a.ID,
			Key:         key,
			Name:        a.Name,
			Builtin:     builtin,
			Source:      a.Source,
			Description: a.Description,
			DomainCount: len(a.Domains),
			SubnetCount: len(a.Subnets),
			Action:      "unset",
		}
		if p, ok := policyByApp[a.ID]; ok {
			item.PolicyID = p.ID
			item.Action = p.Action
			item.TunnelID = p.TunnelID
			item.PolicyEnabled = p.Enabled
		}
		items = append(items, item)
	}

	for _, rb := range builtins {
		appendItem(rb.App, rb.Key, true)
	}
	for _, a := range allApps {
		if a.Source == customerAppSource || visible[a.ID] {
			appendItem(a, "", false)
		}
	}

	// 应用库中尚未展示的应用，供管理员挑选加入看板。
	// 排除「客户看板内置分类」（app_cust_*，由 hidden_builtins / 恢复内置分类
	// 单独管理），其余来源（app_builtin_* 内置库、manual、platform）都应列出，
	// 保证这里与「策略 → 对象管理 → 应用库」看到的是同一份列表。
	customerBuiltinIDs := make(map[string]struct{}, len(customerBuiltinApps))
	for _, def := range customerBuiltinApps {
		customerBuiltinIDs[builtinAppID(def.Key)] = struct{}{}
	}
	available := make([]customerAppOption, 0)
	for _, a := range allApps {
		if seen[a.ID] {
			continue
		}
		if _, isCustomerBuiltin := customerBuiltinIDs[a.ID]; isCustomerBuiltin {
			continue
		}
		available = append(available, customerAppOption{
			ID:          a.ID,
			Name:        a.Name,
			DomainCount: len(a.Domains),
			SubnetCount: len(a.Subnets),
			Source:      a.Source,
		})
	}
	sort.SliceStable(available, func(i, j int) bool { return available[i].Name < available[j].Name })

	hiddenBuiltins := make([]customerHiddenBuiltin, 0)
	for _, def := range customerBuiltinApps {
		if hidden[def.Key] {
			hiddenBuiltins = append(hiddenBuiltins, customerHiddenBuiltin{Key: def.Key, Name: def.Name})
		}
	}

	tunnels := make([]map[string]any, 0)
	if s.tunnels != nil {
		if list, terr := s.tunnels.List(); terr == nil {
			for _, t := range list {
				if t.Source == "system" {
					continue
				}
				tunnels = append(tunnels, map[string]any{
					"id":      t.ID,
					"name":    t.Name,
					"enabled": t.Enabled,
					"link_up": t.Status.LinkUp,
					"if_name": t.IfName,
				})
			}
		}
	}

	eg := s.buildEgressStatus()
	s.ok(c, customerAppSplitView{
		Items:          items,
		AvailableApps:  available,
		HiddenBuiltins: hiddenBuiltins,
		Tunnels:        tunnels,
		Egress: map[string]any{
			"actual":       eg.Actual,
			"actual_iface": eg.ActualIface,
			"awg_iface":    eg.AwgIface,
			"tun_iface":    eg.TunIface,
			"exit_id":      eg.ExitID,
			"exit_name":    eg.ExitName,
			"exit_region":  eg.ExitRegion,
		},
		DefaultAction: svc.GetSettings().DefaultAction,
	})
}

type customerSaveItem struct {
	AppID    string `json:"app_id"`
	Action   string `json:"action"`
	TunnelID string `json:"tunnel_id"`
}

type customerAppSplitReq struct {
	Op       string             `json:"op"`
	AppID    string             `json:"app_id"`
	Action   string             `json:"action"`
	TunnelID string             `json:"tunnel_id"`
	AppIDs   []string           `json:"app_ids"`
	Key      string             `json:"key"`
	Items    []customerSaveItem `json:"items"`
}

func (s *Server) postCustomerAppSplit(c *gin.Context) {
	var req customerAppSplitReq
	if err := c.BindJSON(&req); err != nil {
		s.fail(c, http.StatusBadRequest, "请求体格式错误")
		return
	}
	// :80 免登录端口上的写操作需要管理员鉴权（未设置管理员密码时保持开放）。
	if !s.customerWriteAuthorized(c) {
		c.JSON(http.StatusForbidden, gin.H{
			"ok":    false,
			"error": gin.H{"message": "修改分流需要管理员鉴权", "code": "auth_required"},
		})
		return
	}
	svc := s.policyRouting()
	custStore := policyrouting.NewStore(s.cfg)
	custView, _ := custStore.LoadCustomerView()

	// 仅允许操作客户看板可见的应用（内置分类 + 管理员加入看板的应用库应用），
	// 避免 :80 免登录端口改动管理端的任意外应用策略。
	hidden := map[string]bool{}
	for _, key := range custView.HiddenBuiltins {
		hidden[key] = true
	}
	visible := map[string]bool{}
	for _, id := range custView.VisibleApps {
		visible[id] = true
	}
	builtins, err := s.resolveBuiltinApps(svc, hidden)
	if err != nil {
		s.fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	allowed := map[string]bool{}
	for _, rb := range builtins {
		allowed[rb.App.ID] = true
	}
	allApps, err := svc.GetApps()
	if err != nil {
		s.fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	for _, a := range allApps {
		if a.Source == customerAppSource || visible[a.ID] {
			allowed[a.ID] = true
		}
	}

	switch strings.ToLower(strings.TrimSpace(req.Op)) {
	case "save":
		// 批量保存：整页一次下发，只触发一次数据面 apply，避免逐条切换卡顿。
		if len(req.Items) == 0 {
			s.fail(c, http.StatusBadRequest, "没有需要保存的修改")
			return
		}
		type saveTarget struct{ action, tunnel string }
		desired := map[string]saveTarget{}
		for _, it := range req.Items {
			if !allowed[it.AppID] {
				s.fail(c, http.StatusForbidden, "只能修改客户看板中的应用")
				return
			}
			action := strings.ToLower(strings.TrimSpace(it.Action))
			tunnelID := strings.TrimSpace(it.TunnelID)
			switch action {
			case "", "unset":
				action = ""
			case policyrouting.ActionDirect, policyrouting.ActionProxy:
				tunnelID = ""
			case policyrouting.ActionTunnel:
				if tunnelID == "" {
					s.fail(c, http.StatusBadRequest, "选择指定隧道时必须提供 tunnel_id")
					return
				}
			default:
				s.fail(c, http.StatusBadRequest, "出口必须为 direct / proxy / tunnel")
				return
			}
			desired[it.AppID] = saveTarget{action: action, tunnel: tunnelID}
		}
		appNames := map[string]string{}
		for _, a := range allApps {
			appNames[a.ID] = a.Name
		}
		policies, perr := svc.GetPolicies()
		if perr != nil {
			s.fail(c, http.StatusInternalServerError, perr.Error())
			return
		}
		out := make([]policyrouting.Policy, 0, len(policies)+len(desired))
		handled := map[string]bool{}
		for _, p := range policies {
			t, ok := desired[p.MatchAppID]
			if p.MatchAppID == "" || !ok {
				out = append(out, p)
				continue
			}
			if handled[p.MatchAppID] {
				continue
			}
			handled[p.MatchAppID] = true
			if t.action == "" {
				continue
			}
			p.Enabled = true
			p.Name = customerPolicyName(p.MatchAppID, allApps)
			p.MatchSrcGroupID = ""
			p.MatchDstGroupID = ""
			p.MatchDomainGroupID = ""
			p.Action = t.action
			p.TunnelID = t.tunnel
			p.DangerAck = true
			p.Notes = "客户看板"
			p.OverridesSystem = false
			out = append(out, p)
		}
		for appID, t := range desired {
			if handled[appID] || t.action == "" {
				continue
			}
			out = append(out, policyrouting.Policy{
				ID:         customerPolicyPrefix + appID,
				Enabled:    true,
				Name:       customerPolicyName(appID, allApps),
				MatchAppID: appID,
				Action:     t.action,
				TunnelID:   t.tunnel,
				DangerAck:  true,
				Notes:      "客户看板",
			})
		}
		if _, perr := svc.PutPolicies(out); perr != nil {
			s.failPolicyRouting(c, perr)
			return
		}
		if aerr := s.applyCustomerPolicies(); aerr != nil {
			s.fail(c, http.StatusInternalServerError, "保存成功但下发失败: "+aerr.Error())
			return
		}
		s.ok(c, gin.H{"ok": true, "saved": len(desired)})

	case "set-default":
		action := strings.ToLower(strings.TrimSpace(req.Action))
		switch action {
		case policyrouting.DefaultActionSystem, policyrouting.DefaultActionDirect, policyrouting.DefaultActionProxy:
		default:
			s.fail(c, http.StatusBadRequest, "默认动作需为 system / direct / proxy")
			return
		}
		settings := svc.GetSettings()
		settings.DefaultAction = action
		if err := svc.PutSettings(settings); err != nil {
			s.fail(c, http.StatusInternalServerError, err.Error())
			return
		}
		if aerr := s.applyCustomerPolicies(); aerr != nil {
			s.fail(c, http.StatusInternalServerError, "已保存但下发失败: "+aerr.Error())
			return
		}
		s.ok(c, gin.H{"ok": true, "default_action": action})

	case "set":
		if !allowed[req.AppID] {
			s.fail(c, http.StatusForbidden, "只能修改客户看板中的应用")
			return
		}
		action := strings.ToLower(strings.TrimSpace(req.Action))
		if action != policyrouting.ActionDirect && action != policyrouting.ActionProxy && action != policyrouting.ActionTunnel {
			s.fail(c, http.StatusBadRequest, "出口必须为 direct / proxy / tunnel")
			return
		}
		tunnelID := strings.TrimSpace(req.TunnelID)
		if action == policyrouting.ActionTunnel && tunnelID == "" {
			s.fail(c, http.StatusBadRequest, "选择指定隧道时必须提供 tunnel_id")
			return
		}
		if action != policyrouting.ActionTunnel {
			tunnelID = ""
		}
		name := customerPolicyName(req.AppID, allApps)
		policies, perr := svc.GetPolicies()
		if perr != nil {
			s.fail(c, http.StatusInternalServerError, perr.Error())
			return
		}
		pid := customerPolicyPrefix + req.AppID
		found := false
		for i := range policies {
			if policies[i].ID != pid {
				continue
			}
			policies[i].Enabled = true
			policies[i].Name = name
			policies[i].MatchSrcGroupID = ""
			policies[i].MatchDstGroupID = ""
			policies[i].MatchDomainGroupID = ""
			policies[i].MatchAppID = req.AppID
			policies[i].Action = action
			policies[i].TunnelID = tunnelID
			policies[i].DangerAck = true
			policies[i].Notes = "客户看板"
			policies[i].OverridesSystem = false
			found = true
			break
		}
		if !found {
			policies = append(policies, policyrouting.Policy{
				ID:         pid,
				Enabled:    true,
				Name:       name,
				MatchAppID: req.AppID,
				Action:     action,
				TunnelID:   tunnelID,
				DangerAck:  true,
				Notes:      "客户看板",
			})
		}
		if _, perr := svc.PutPolicies(policies); perr != nil {
			s.failPolicyRouting(c, perr)
			return
		}
		if aerr := s.applyCustomerPolicies(); aerr != nil {
			s.fail(c, http.StatusInternalServerError, "保存成功但下发失败: "+aerr.Error())
			return
		}
		s.ok(c, gin.H{"ok": true})

	case "clear":
		if !allowed[req.AppID] {
			s.fail(c, http.StatusForbidden, "只能修改客户看板中的应用")
			return
		}
		policies, perr := svc.GetPolicies()
		if perr != nil {
			s.fail(c, http.StatusInternalServerError, perr.Error())
			return
		}
		kept := make([]policyrouting.Policy, 0, len(policies))
		for _, p := range policies {
			if p.MatchAppID == req.AppID {
				continue
			}
			kept = append(kept, p)
		}
		if len(kept) != len(policies) {
			if _, perr := svc.PutPolicies(kept); perr != nil {
				s.failPolicyRouting(c, perr)
				return
			}
			if aerr := s.applyCustomerPolicies(); aerr != nil {
				s.fail(c, http.StatusInternalServerError, "清除后下发失败: "+aerr.Error())
				return
			}
		}
		s.ok(c, gin.H{"ok": true})

	case "add":
		// 只把「策略 → 对象管理 → 应用库」里已有的应用加入看板，
		// 不在客户侧创建新应用。
		if len(req.AppIDs) == 0 {
			s.fail(c, http.StatusBadRequest, "请选择要加入看板的应用")
			return
		}
		existing := map[string]bool{}
		for _, a := range allApps {
			existing[a.ID] = true
		}
		added := 0
		for _, id := range req.AppIDs {
			id = strings.TrimSpace(id)
			if id == "" || !existing[id] || visible[id] {
				continue
			}
			custView.VisibleApps = append(custView.VisibleApps, id)
			visible[id] = true
			added++
		}
		if added == 0 {
			s.fail(c, http.StatusBadRequest, "所选应用不存在或已在看板中")
			return
		}
		if serr := custStore.SaveCustomerView(custView); serr != nil {
			s.fail(c, http.StatusInternalServerError, serr.Error())
			return
		}
		s.ok(c, gin.H{"ok": true, "added": added})

	case "restore_builtin":
		kept := make([]string, 0, len(custView.HiddenBuiltins))
		for _, key := range custView.HiddenBuiltins {
			if req.Key != "" && key == req.Key {
				continue
			}
			if req.Key == "" {
				continue
			}
			kept = append(kept, key)
		}
		custView.HiddenBuiltins = kept
		if serr := custStore.SaveCustomerView(custView); serr != nil {
			s.fail(c, http.StatusInternalServerError, serr.Error())
			return
		}
		s.ok(c, gin.H{"ok": true})

	case "delete":
		if !allowed[req.AppID] {
			s.fail(c, http.StatusForbidden, "应用不可见")
			return
		}
		builtinKey := ""
		for _, rb := range builtins {
			if rb.App.ID == req.AppID {
				builtinKey = rb.Key
				break
			}
		}
		var target *policyrouting.App
		for i := range allApps {
			if allApps[i].ID == req.AppID {
				target = &allApps[i]
				break
			}
		}
		if target == nil && builtinKey == "" {
			s.fail(c, http.StatusNotFound, "应用不存在")
			return
		}

		// 内置分类：从看板隐藏（保留应用库条目，可随时恢复）。
		if builtinKey != "" {
			found := false
			for _, key := range custView.HiddenBuiltins {
				if key == builtinKey {
					found = true
					break
				}
			}
			if !found {
				custView.HiddenBuiltins = append(custView.HiddenBuiltins, builtinKey)
			}
			if serr := custStore.SaveCustomerView(custView); serr != nil {
				s.fail(c, http.StatusInternalServerError, serr.Error())
				return
			}
			if _, rerr := s.removeCustomerPolicy(svc, req.AppID); rerr != nil {
				s.fail(c, http.StatusInternalServerError, "已隐藏但清理策略失败: "+rerr.Error())
				return
			}
			s.ok(c, gin.H{"ok": true})
			return
		}

		// 应用库应用：仅从看板移除；旧版通过看板创建的应用一并删除。
		keptApps := make([]string, 0, len(custView.VisibleApps))
		for _, id := range custView.VisibleApps {
			if id != req.AppID {
				keptApps = append(keptApps, id)
			}
		}
		custView.VisibleApps = keptApps
		if serr := custStore.SaveCustomerView(custView); serr != nil {
			s.fail(c, http.StatusInternalServerError, serr.Error())
			return
		}
		removed, rerr := s.removeCustomerPolicy(svc, req.AppID)
		if rerr != nil {
			s.fail(c, http.StatusInternalServerError, "移除失败: "+rerr.Error())
			return
		}
		if target != nil && target.Source == customerAppSource {
			if derr := svc.DeleteApp(req.AppID); derr != nil {
				s.failPolicyRouting(c, derr)
				return
			}
		}
		if !removed {
			s.ok(c, gin.H{"ok": true})
			return
		}
		s.ok(c, gin.H{"ok": true})

	default:
		s.fail(c, http.StatusBadRequest, "未知操作，需为 set / clear / add / delete / restore_builtin")
	}
}

func customerPolicyName(appID string, apps []policyrouting.App) string {
	for _, a := range apps {
		if a.ID == appID {
			return "客户分流·" + a.Name
		}
	}
	return "客户分流·" + appID
}

func (s *Server) applyCustomerPolicies() error {
	if s.tunnels != nil {
		if err := s.tunnels.ApplyAll(); err != nil {
			return err
		}
	}
	_, err := s.policyRouting().Apply(policyrouting.ApplyInput{})
	return err
}

// egressExitName 返回控制平台下发的当前国际出口名称（预留能力，缺省为空）。
func (s *Server) egressExitName() string {
	cfg := s.readEgressConfig()
	return firstNonEmpty(cfg.ExitName, os.Getenv("GFC_EXIT_NAME"))
}

// customerWriteAuthorized 校验客户看板写操作：未设置管理员密码时放行；
// 否则要求有效 JWT 或 X-GFC-Token（:80 端口可用管理员密码换取 JWT）。
func (s *Server) customerWriteAuthorized(c *gin.Context) bool {
	if s.authSvc == nil || !s.authSvc.AdminExists() {
		return true
	}
	if h := c.GetHeader("Authorization"); strings.HasPrefix(h, "Bearer ") {
		tok := strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
		if tok != "" {
			if _, err := s.authSvc.ValidateJWT(tok); err == nil {
				return true
			}
		}
	}
	if legacy := c.GetHeader("X-GFC-Token"); legacy != "" && s.cfg.AdminToken != "" && legacy == s.cfg.AdminToken {
		return true
	}
	return false
}

// removeCustomerPolicy 删除指定应用的看板分流策略并下发，返回是否确有删除。
func (s *Server) removeCustomerPolicy(svc *policyrouting.Service, appID string) (bool, error) {
	policies, err := svc.GetPolicies()
	if err != nil {
		return false, err
	}
	kept := make([]policyrouting.Policy, 0, len(policies))
	for _, p := range policies {
		if p.MatchAppID == appID {
			continue
		}
		kept = append(kept, p)
	}
	if len(kept) == len(policies) {
		return false, nil
	}
	if _, err := svc.PutPolicies(kept); err != nil {
		return false, err
	}
	return true, s.applyCustomerPolicies()
}

// ---- 实时连接 ----

type connSample struct {
	Up   int64
	Down int64
	At   time.Time
}

type customerConnRow struct {
	ID          string  `json:"id"`
	Iface       string  `json:"iface"`
	Line        string  `json:"line"`
	Network     string  `json:"network"`
	Host        string  `json:"host"`
	Source      string  `json:"source"`
	Destination string  `json:"destination"`
	UpBps       float64 `json:"up_bps"`
	DownBps     float64 `json:"down_bps"`
	DurationS   int64   `json:"duration_s"`
	Rule        string  `json:"rule,omitempty"`
	State       string  `json:"state,omitempty"`
	RatesKnown  bool    `json:"rates_known"`
}

type clashConnMeta struct {
	Network         string `json:"network"`
	Type            string `json:"type"`
	SourceIP        string `json:"sourceIP"`
	DestinationIP   string `json:"destinationIP"`
	SourcePort      string `json:"sourcePort"`
	DestinationPort string `json:"destinationPort"`
	Host            string `json:"host"`
}

type clashConn struct {
	ID          string        `json:"id"`
	Metadata    clashConnMeta `json:"metadata"`
	Upload      int64         `json:"upload"`
	Download    int64         `json:"download"`
	Start       string        `json:"start"`
	Chains      []string      `json:"chains"`
	Rule        string        `json:"rule"`
	RulePayload string        `json:"rulePayload"`
}

type clashConns struct {
	DownloadTotal int64       `json:"downloadTotal"`
	UploadTotal   int64       `json:"uploadTotal"`
	Connections   []clashConn `json:"connections"`
}

func (s *Server) getCustomerConnections(c *gin.Context) {
	now := time.Now()
	rows := make([]customerConnRow, 0, 64)
	warnings := make([]string, 0, 2)

	// vless（sing-box Clash API）：逐连接累计字节可用来算实时速率。
	clashURL := "http://127.0.0.1:9090/connections"
	client := &http.Client{Timeout: 2500 * time.Millisecond}
	clashOK := false
	if resp, err := client.Get(clashURL); err != nil {
		warnings = append(warnings, "sing-box 控制器不可用: "+err.Error())
	} else {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			var cc clashConns
			if json.Unmarshal(body, &cc) == nil {
				clashOK = true
				prev := map[string]connSample{}
				s.connMu.Lock()
				if s.connPrev != nil {
					prev = s.connPrev
				}
				next := make(map[string]connSample, len(cc.Connections))
				for k, v := range prev {
					if strings.HasPrefix(k, "ct:") {
						next[k] = v
					}
				}
				for _, item := range cc.Connections {
					sample := connSample{Up: item.Upload, Down: item.Download, At: now}
					next[item.ID] = sample
					var upBps, downBps float64
					known := false
					if old, ok := prev[item.ID]; ok {
						dt := now.Sub(old.At).Seconds()
						if dt > 0.2 && dt < 30 {
							if item.Upload >= old.Up {
								upBps = float64(item.Upload-old.Up) * 8 / dt
							}
							if item.Download >= old.Down {
								downBps = float64(item.Download-old.Down) * 8 / dt
							}
							known = true
						}
					}
					host := item.Metadata.Host
					if host == "" {
						host = item.Metadata.DestinationIP
					}
					src := netJoin(item.Metadata.SourceIP, item.Metadata.SourcePort)
					dst := netJoin(item.Metadata.DestinationIP, item.Metadata.DestinationPort)
					dur := int64(0)
					if t, err := time.Parse(time.RFC3339, item.Start); err == nil {
						dur = int64(now.Sub(t).Seconds())
						if dur < 0 {
							dur = 0
						}
					}
					chain := strings.Join(item.Chains, " › ")
					rows = append(rows, customerConnRow{
						ID:          item.ID,
						Iface:       s.tunIface(),
						Line:        "vless",
						Network:     connNetwork(item.Metadata.Network),
						Host:        host,
						Source:      src,
						Destination: dst,
						UpBps:       upBps,
						DownBps:     downBps,
						DurationS:   dur,
						Rule:        strings.TrimSpace(chain + " " + item.Rule + " " + item.RulePayload),
						RatesKnown:  known,
					})
				}
				s.connPrev = next
				s.connMu.Unlock()
			} else {
				warnings = append(warnings, "sing-box 连接数据解析失败")
			}
		} else {
			warnings = append(warnings, fmt.Sprintf("sing-box 控制器返回 HTTP %d", resp.StatusCode))
		}
	}

	// awg0：内核 WireGuard 没有逐连接计数，best-effort 读取 conntrack（ct mark 0x2023）。
	if ctRows, available := s.awgConntrackRows(now); len(ctRows) > 0 {
		rows = append(rows, ctRows...)
		if !available {
			warnings = append(warnings, "awg0 走内核 WireGuard，conntrack 无字节计数，速率显示为 —")
		}
	}

	sort.SliceStable(rows, func(i, j int) bool {
		return rows[i].UpBps+rows[i].DownBps > rows[j].UpBps+rows[j].DownBps
	})
	if len(rows) > 100 {
		rows = rows[:100]
	}

	var upSum, downSum float64
	for _, r := range rows {
		upSum += r.UpBps
		downSum += r.DownBps
	}
	s.ok(c, gin.H{
		"rows":         rows,
		"clash_ok":     clashOK,
		"summary":      gin.H{"up_bps": upSum, "down_bps": downSum, "active": len(rows)},
		"warnings":     warnings,
		"generated_at": now.UTC().Format(time.RFC3339),
	})
}

// awgConntrackRows 解析 /proc/net/nf_conntrack（或 conntrack -L），挑出带系统 mark
// 的条目。返回 rows 以及“是否具备逐连接字节计数”。
func (s *Server) awgConntrackRows(now time.Time) ([]customerConnRow, bool) {
	raw, err := os.ReadFile("/proc/net/nf_conntrack")
	if err != nil {
		out, cerr := runOut("conntrack", "-L")
		if cerr != nil {
			return nil, false
		}
		raw = []byte(out)
	}
	mark := uint64(0x2023)
	rows := make([]customerConnRow, 0, 16)
	prev := map[string]connSample{}
	next := map[string]connSample{}
	s.connMu.Lock()
	for k, v := range s.connPrev {
		if strings.HasPrefix(k, "ct:") {
			prev[k] = v
		}
	}
	s.connMu.Unlock()

	bytesKnown := false
	var lanNet *net.IPNet
	if cidr := s.lanCIDR(); cidr != "" {
		if _, n, err := net.ParseCIDR(cidr); err == nil {
			lanNet = n
		}
	}
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Fields(line)
		if len(f) < 6 || (f[2] != "tcp" && f[2] != "udp") {
			continue
		}
		fields := map[string]string{}
		state := ""
		bytesSeen := 0
		var up, down int64
		for _, token := range f {
			if token == "[UNREPLIED]" {
				state = "UNREPLIED"
			}
			if token == "[ASSURED]" && state == "" {
				state = "ASSURED"
			}
			if i := strings.Index(token, "="); i > 0 {
				k, v := token[:i], token[i+1:]
				if _, exists := fields[k]; !exists {
					fields[k] = v
				}
				if k == "bytes" {
					bytesSeen++
					if n, ok := parseUint64(v); ok {
						if bytesSeen == 1 {
							up = int64(n)
						} else if bytesSeen == 2 {
							down = int64(n)
						}
					}
				}
			}
		}
		// 只保留局域网客户端发起的原始方向，排除盒子自身流量与回程条目。
		if lanNet != nil {
			ip := net.ParseIP(fields["src"])
			if ip == nil || !lanNet.Contains(ip) {
				continue
			}
		}
		m, merr := strconv.ParseUint(fields["mark"], 10, 64)
		if merr != nil || m&mark != mark {
			continue
		}
		src := netJoin(fields["src"], fields["sport"])
		dst := netJoin(fields["dst"], fields["dport"])
		if src == "" || dst == "" {
			continue
		}
		key := "ct:" + f[2] + src + dst
		if bytesSeen > 0 {
			bytesKnown = true
		}
		sample := connSample{Up: up, Down: down, At: now}
		next[key] = sample
		var upBps, downBps float64
		known := false
		if old, ok := prev[key]; ok && bytesKnown {
			dt := now.Sub(old.At).Seconds()
			if dt > 0.2 && dt < 60 {
				if up >= old.Up {
					upBps = float64(up-old.Up) * 8 / dt
					known = true
				}
				if down >= old.Down {
					downBps = float64(down-old.Down) * 8 / dt
					known = true
				}
			}
		}
		rows = append(rows, customerConnRow{
			ID:          key,
			Iface:       s.awgIface(),
			Line:        "awg",
			Network:     f[2],
			Host:        fields["dst"],
			Source:      src,
			Destination: dst,
			UpBps:       upBps,
			DownBps:     downBps,
			State:       state,
			RatesKnown:  known,
		})
	}
	s.connMu.Lock()
	if s.connPrev == nil {
		s.connPrev = map[string]connSample{}
	}
	for k := range s.connPrev {
		if strings.HasPrefix(k, "ct:") {
			delete(s.connPrev, k)
		}
	}
	for k, v := range next {
		s.connPrev[k] = v
	}
	s.connMu.Unlock()
	return rows, bytesKnown
}

func parseUint64(raw string) (uint64, bool) {
	if raw == "" {
		return 0, false
	}
	v, err := strconv.ParseUint(raw, 10, 64)
	return v, err == nil
}

func netJoin(host, port string) string {
	if host == "" {
		return ""
	}
	if port == "" {
		return host
	}
	return host + ":" + port
}

func connNetwork(network string) string {
	switch strings.ToLower(strings.TrimSpace(network)) {
	case "":
		return "tcp"
	default:
		return network
	}
}

// ---- 活动接口流量 ----

func (s *Server) getCustomerTraffic(c *gin.Context) {
	hours := 6
	if raw := strings.TrimSpace(c.Query("hours")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 && v <= 48 {
			hours = v
		}
	}
	eg := s.buildEgressStatus()
	target := eg.Actual
	iface := eg.ActualIface
	label := ""
	switch target {
	case egressTargetAwg:
		iface = s.awgIface()
		if name := s.egressExitName(); name != "" {
			label = name + "（" + iface + "）"
		} else {
			label = "AWG 隧道（" + iface + "）"
		}
	case egressTargetVless:
		iface = s.tunIface()
		if name := s.egressExitName(); name != "" {
			label = name + "（" + iface + "）"
		} else {
			label = "VLESS 链路（" + iface + "）"
		}
	default:
		target = "direct"
		iface = defaultRouteIface()
		label = "WAN 直连（" + iface + "）"
	}
	if iface == "" {
		iface = defaultRouteIface()
	}

	since := time.Now().UTC().Add(-time.Duration(hours) * time.Hour)
	samples, err := s.store.ListTrafficSamples(iface, since)
	if err != nil {
		s.fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	totalIn, totalOut, peakIn, peakOut, _ := s.store.TrafficSummary(iface, since)
	rows := make([]map[string]any, 0, len(samples))
	for _, sample := range samples {
		rows = append(rows, map[string]any{
			"ts":           time.Unix(sample.TS, 0).UTC().Format(time.RFC3339),
			"rate_in_bps":  sample.BytesIn * 8 / 60,
			"rate_out_bps": sample.BytesOut * 8 / 60,
			"bytes_in":     sample.BytesIn,
			"bytes_out":    sample.BytesOut,
		})
	}
	var curIn, curOut uint64
	if len(samples) > 0 {
		last := samples[len(samples)-1]
		curIn = last.BytesIn * 8 / 60
		curOut = last.BytesOut * 8 / 60
	}
	monthIn, monthOut, _ := s.store.TrafficMonthSummary(iface, time.Now().Format("2006-01"))

	s.ok(c, gin.H{
		"egress":           gin.H{"target": target, "iface": iface, "label": label},
		"hours":            hours,
		"interval_seconds": 60,
		"samples":          rows,
		"summary": gin.H{
			"total_in":        totalIn,
			"total_out":       totalOut,
			"peak_in_bps":     peakIn * 8 / 60,
			"peak_out_bps":    peakOut * 8 / 60,
			"current_in_bps":  curIn,
			"current_out_bps": curOut,
		},
		"month": gin.H{
			"month":     time.Now().Format("2006-01"),
			"bytes_in":  monthIn,
			"bytes_out": monthOut,
		},
	})
}

// defaultRouteIface 解析 main 表默认路由设备，用于“直连”场景的活动接口。
func defaultRouteIface() string {
	out, err := runOut("ip", "-4", "route", "show", "default")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		for i := 0; i+1 < len(f); i++ {
			if f[i] == "dev" {
				return f[i+1]
			}
		}
	}
	return ""
}
