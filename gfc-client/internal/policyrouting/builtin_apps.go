package policyrouting

import "strings"

// 盒子内置应用库：首次启动时写入 apps.json，供「对象管理 → 应用」与策略路由
// 的「匹配应用」直接选择，避免每台盒子都要手工录入常见服务。
//
// 规则：
//   - 只补缺，不覆盖。已存在同 ID 或同名应用时跳过（用户改名/删除后不会被强行复原）。
//   - 纯域名条目走 dnsmasq nftset 的后缀匹配，填裸域名即可覆盖子域。
//   - Source=builtin，与客户看板的分类应用区分（后者只在打开看板时懒创建）。

type builtinAppDef struct {
	Key      string
	Name     string
	Category string
	Domains  []string
}

var builtinAppLibrary = []builtinAppDef{
	{Key: "netflix", Name: "Netflix", Category: "流媒体", Domains: []string{
		"netflix.com", "nflxvideo.net", "nflximg.net", "nflxext.com", "nflxso.net", "fast.com",
	}},
	{Key: "youtube", Name: "YouTube", Category: "视频", Domains: []string{
		"youtube.com", "youtu.be", "ytimg.com", "googlevideo.com", "youtube-nocookie.com", "ggpht.com",
	}},
	{Key: "google", Name: "Google", Category: "常用服务", Domains: []string{
		"google.com", "googleapis.com", "gstatic.com", "googleusercontent.com", "gmail.com",
		"googlesyndication.com", "googleadservices.com", "google-analytics.com",
	}},
	{Key: "telegram", Name: "Telegram", Category: "通讯", Domains: []string{
		"telegram.org", "t.me", "telegram.me", "telegra.ph", "telesco.pe", "telegram-cdn.org",
	}},
	{Key: "whatsapp", Name: "WhatsApp", Category: "通讯", Domains: []string{
		"whatsapp.com", "whatsapp.net", "wa.me",
	}},
	{Key: "instagram", Name: "Instagram", Category: "社交", Domains: []string{
		"instagram.com", "cdninstagram.com", "instagr.am",
	}},
	{Key: "facebook", Name: "Facebook", Category: "社交", Domains: []string{
		"facebook.com", "fbcdn.net", "fb.com", "fbsbx.com",
	}},
	{Key: "x", Name: "X（Twitter）", Category: "社交", Domains: []string{
		"x.com", "twitter.com", "twimg.com", "t.co",
	}},
	{Key: "tiktok", Name: "TikTok", Category: "短视频", Domains: []string{
		"tiktok.com", "tiktokcdn.com", "tiktokv.com", "ttwstatic.com", "byteoversea.com",
		"ibytedtos.com", "musical.ly",
	}},
	{Key: "spotify", Name: "Spotify", Category: "音乐", Domains: []string{
		"spotify.com", "scdn.co", "spotifycdn.com",
	}},
	{Key: "discord", Name: "Discord", Category: "通讯", Domains: []string{
		"discord.com", "discordapp.com", "discordapp.net", "discord.gg",
	}},
	{Key: "twitch", Name: "Twitch", Category: "直播", Domains: []string{
		"twitch.tv", "ttvnw.net", "jtvnw.net",
	}},
	{Key: "github", Name: "GitHub", Category: "开发者", Domains: []string{
		"github.com", "githubusercontent.com", "githubassets.com", "github.io", "ghcr.io",
	}},
	{Key: "openai", Name: "OpenAI", Category: "AI", Domains: []string{
		"openai.com", "chatgpt.com", "oaistatic.com", "oaiusercontent.com", "sora.com", "chat.com",
	}},
	{Key: "apple", Name: "Apple", Category: "常用服务", Domains: []string{
		"apple.com", "icloud.com", "mzstatic.com", "cdn-apple.com", "appstore.com", "aaplimg.com", "apple-dns.net",
	}},
	{Key: "microsoft", Name: "Microsoft", Category: "常用服务", Domains: []string{
		"microsoft.com", "microsoftonline.com", "live.com", "office.com", "office365.com", "outlook.com",
		"msn.com", "bing.com", "windows.com", "windowsupdate.com", "teams.microsoft.com", "skype.com",
		"xbox.com", "onedrive.com", "azure.com",
	}},
	{Key: "amazon", Name: "Amazon", Category: "购物/云", Domains: []string{
		"amazon.com", "amazonaws.com", "cloudfront.net", "media-amazon.com", "primevideo.com", "aiv-cdn.net",
	}},
	{Key: "steam", Name: "Steam", Category: "游戏", Domains: []string{
		"steampowered.com", "steamcommunity.com", "steamstatic.com", "steamcontent.com",
	}},
	{Key: "wikipedia", Name: "Wikipedia", Category: "资讯", Domains: []string{
		"wikipedia.org", "wikimedia.org", "wiktionary.org",
	}},
	{Key: "reddit", Name: "Reddit", Category: "社区", Domains: []string{
		"reddit.com", "redd.it", "redditstatic.com", "redditmedia.com",
	}},
	{Key: "disney", Name: "Disney+", Category: "流媒体", Domains: []string{
		"disneyplus.com", "disney-plus.net", "dssott.com", "bamgrid.com",
	}},
	{Key: "notion", Name: "Notion", Category: "办公", Domains: []string{
		"notion.so", "notion.com", "notion.site",
	}},
	{Key: "slack", Name: "Slack", Category: "办公", Domains: []string{
		"slack.com", "slack-edge.com", "slack-imgs.com",
	}},
	{Key: "zoom", Name: "Zoom", Category: "办公", Domains: []string{
		"zoom.us", "zoom.com", "zoomgov.com",
	}},
}

func builtinAppID(key string) string {
	return "app_builtin_" + key
}

// SeedBuiltinApps 幂等地把内置应用库补进 apps.json，返回新增条数。
// 已存在同 ID 或同名应用（含用户手工创建、客户看板分类）时跳过该条。
func SeedBuiltinApps(st *Store) (int, error) {
	if st == nil {
		return 0, nil
	}
	apps, err := st.LoadApps()
	if err != nil {
		return 0, err
	}
	byID := make(map[string]struct{}, len(apps))
	byName := make(map[string]struct{}, len(apps))
	for _, a := range apps {
		byID[a.ID] = struct{}{}
		if n := strings.ToLower(strings.TrimSpace(a.Name)); n != "" {
			byName[n] = struct{}{}
		}
	}

	merged := append([]App{}, apps...)
	created := 0
	for _, def := range builtinAppLibrary {
		id := builtinAppID(def.Key)
		if _, ok := byID[id]; ok {
			continue
		}
		nameKey := strings.ToLower(def.Name)
		if _, ok := byName[nameKey]; ok {
			continue
		}
		merged = append(merged, App{
			ID:       id,
			Name:     def.Name,
			Category: def.Category,
			Domains:  append([]string{}, def.Domains...),
			Source:   SourceBuiltin,
		})
		byID[id] = struct{}{}
		byName[nameKey] = struct{}{}
		created++
	}
	if created == 0 {
		return 0, nil
	}
	norm, err := NormalizeAndValidateApps(merged)
	if err != nil {
		return 0, err
	}
	if err := st.SaveApps(norm); err != nil {
		return 0, err
	}
	return created, nil
}
