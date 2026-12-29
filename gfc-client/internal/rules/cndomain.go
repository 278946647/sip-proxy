package rules

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

// ADR-0008 D6：CN 域名生产线。
// 上游 dnsmasq-china-list 是 dnsmasq 语法（server=/domain/114.114.114.114），
// 这里转成 unbound forward-zone。默认 DNS 必须换成项目现用的 223.5.5.5 /
// 119.29.29.29 —— render/unbound 的 patchDomesticInclude 依赖这两个字面量
// 做字符串替换，换成别的地址会让用户配置的国内 DNS 主备失效。
const (
	cndomainDefaultSource = "https://raw.githubusercontent.com/felixonmars/dnsmasq-china-list/master/accelerated-domains.china.conf"
	cndomainMaxBytes      = 32 << 20

	cnDomainPrimary   = "223.5.5.5"
	cnDomainSecondary = "119.29.29.29"
)

// 校验阈值（var 而非 const，便于单测下调）。
var (
	cndomainMinEntries = 20000
	cndomainMaxEntries = 200000
)

var cndomainAnchorDomains = []string{"baidu.com", "qq.com", "taobao.com", "bilibili.com", "weibo.com"}

func (m *Manager) cndomainSource() string {
	if v := strings.TrimSpace(os.Getenv("GFC_CNDOMAIN_SOURCE")); v != "" {
		return v
	}
	return cndomainDefaultSource
}

// generateCNDomain 拉取 dnsmasq 列表并生成 unbound forward-zone 配置。
func (m *Manager) generateCNDomain() (data []byte, entries int, source, upstreamSHA string, err error) {
	source = m.cndomainSource()
	raw, upstreamSHA, err := fetchDataset(source, cndomainMaxBytes)
	if err != nil {
		return nil, 0, source, "", err
	}
	set := make(map[string]struct{}, 128*1024)
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "server=/") {
			continue
		}
		rest := line[len("server=/"):]
		idx := strings.IndexByte(rest, '/')
		if idx <= 0 {
			continue
		}
		domain := normalizeDomain(rest[:idx])
		if domain == "" || !strings.Contains(domain, ".") {
			continue
		}
		set[domain] = struct{}{}
	}
	if len(set) < cndomainMinEntries {
		return nil, 0, source, upstreamSHA, fmt.Errorf(
			"解析后仅 %d 条域名，低于下限 %d，拒绝替换", len(set), cndomainMinEntries)
	}
	if len(set) > cndomainMaxEntries {
		return nil, 0, source, upstreamSHA, fmt.Errorf(
			"解析后 %d 条域名，超过上限 %d，拒绝替换", len(set), cndomainMaxEntries)
	}
	domains := make([]string, 0, len(set))
	for d := range set {
		domains = append(domains, d)
	}
	sort.Strings(domains)
	hit := 0
	for _, anchor := range cndomainAnchorDomains {
		if _, ok := set[anchor]; ok {
			hit++
		}
	}
	if hit < 2 {
		return nil, 0, source, upstreamSHA, fmt.Errorf(
			"锚点抽查失败（命中 %d/%d），上游数据可能异常，拒绝替换", hit, len(cndomainAnchorDomains))
	}

	var b strings.Builder
	b.Grow(len(domains)*80 + 256)
	fmt.Fprintf(&b, "# ADR-0008 生成物，请勿手工编辑\n")
	fmt.Fprintf(&b, "# source: %s\n", source)
	fmt.Fprintf(&b, "# entries: %d\n", len(domains))
	fmt.Fprintf(&b, "# generated_at: %s\n", time.Now().Format(time.RFC3339))
	for _, d := range domains {
		fmt.Fprintf(&b, "forward-zone:\n    name: \"%s\"\n    forward-addr: %s\n    forward-addr: %s\n",
			d, cnDomainPrimary, cnDomainSecondary)
	}
	return []byte(b.String()), len(domains), source, upstreamSHA, nil
}

// normalizeDomain 统一小写并去掉 FQDN 尾部点（现网文件两种写法混用）。
func normalizeDomain(d string) string {
	d = strings.TrimSpace(strings.ToLower(d))
	d = strings.TrimRight(d, ".")
	return d
}
