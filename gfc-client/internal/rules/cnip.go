package rules

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
	"github.com/278946647/sip-proxy/gfc-client/internal/policyrouting"
)

// ADR-0008 D3/D4：CN IP 只产出 IPv4 并聚合。
// 主源 fernvenue/chn-cidr-list 的 ipv4.txt（纯 IPv4、已聚合到 /24、有 GitLab 镜像），
// 再并上本地增量白名单 cn_ip_extra.txt（人工核定，不参与自动更新）。
const (
	cnipDefaultSource = "https://raw.githubusercontent.com/fernvenue/chn-cidr-list/master/ipv4.txt"
	cnipMaxBytes      = 16 << 20
)

// 校验阈值（var 而非 const，便于单测下调）。
var (
	cnipMinEntries = 5000  // 低于此值视为上游异常，拒绝替换
	cnipMaxEntries = 20000 // 高于此值说明聚合失效，拒绝替换
)

// cnipAnchorIPs 抽查国内稳定锚点，防止上游返回了别的国家/残缺数据。
var cnipAnchorIPs = []string{"114.114.114.114", "223.5.5.5", "119.29.29.29", "180.76.76.76"}

func (m *Manager) cnipSource() string {
	if v := strings.TrimSpace(os.Getenv("GFC_CNIP_SOURCE")); v != "" {
		return v
	}
	return cnipDefaultSource
}

// cnipExtraFiles 返回增量白名单的候选路径（先覆盖层、后捆绑），首个存在者生效。
// 白名单是人工核定的静态清单，不参与在线更新 —— 它随镜像/OTA 走。
func (m *Manager) cnipExtraFiles() []string {
	return []string{
		filepath.Join(m.cfg.Paths.RulesOverrideDir, "cn_ip_extra.txt"),
		filepath.Join(m.cfg.Paths.Root, "share", "rules", "cn_ip_extra.txt"),
	}
}

// generateCNIP 拉取主源 + 本地增量，解析合并后输出纯 IPv4 CIDR 文本。
func (m *Manager) generateCNIP() (data []byte, entries int, source, upstreamSHA string, err error) {
	source = m.cnipSource()
	raw, upstreamSHA, err := fetchDataset(source, cnipMaxBytes)
	if err != nil {
		return nil, 0, source, "", err
	}
	combined := raw
	for _, p := range m.cnipExtraFiles() {
		extra, eerr := os.ReadFile(p)
		if eerr != nil || len(extra) == 0 {
			continue
		}
		combined = append(append(combined, '\n'), extra...)
		break
	}
	// ParseGeoIPText 会丢弃 IPv6、归一化并合并相邻 CIDR（等价 collapse）。
	cidrs := policyrouting.ParseGeoIPText(combined)
	if len(cidrs) < cnipMinEntries {
		return nil, 0, source, upstreamSHA, fmt.Errorf(
			"解析后仅 %d 条 IPv4 CIDR，低于下限 %d，拒绝替换", len(cidrs), cnipMinEntries)
	}
	if len(cidrs) > cnipMaxEntries {
		return nil, 0, source, upstreamSHA, fmt.Errorf(
			"解析后 %d 条 IPv4 CIDR，超过上限 %d（聚合失效？），拒绝替换", len(cidrs), cnipMaxEntries)
	}
	hit := 0
	for _, anchor := range cnipAnchorIPs {
		if prefixesContain(cidrs, anchor) {
			hit++
		}
	}
	if hit < len(cnipAnchorIPs)-1 {
		return nil, 0, source, upstreamSHA, fmt.Errorf(
			"锚点抽查失败（命中 %d/%d），上游数据可能异常，拒绝替换", hit, len(cnipAnchorIPs))
	}
	return []byte(strings.Join(cidrs, "\n") + "\n"), len(cidrs), source, upstreamSHA, nil
}

// prefixesContain 判断 target 是否落在任一 CIDR 内（聚合后不保证逐条相等）。
func prefixesContain(cidrs []string, target string) bool {
	ip, err := netip.ParseAddr(target)
	if err != nil {
		return false
	}
	for _, c := range cidrs {
		p, err := netip.ParsePrefix(c)
		if err != nil {
			continue
		}
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// fetchDataset 下载上游数据并返回内容与 sha256（用于 manifest 与变更判断）。
func fetchDataset(url string, maxBytes int64) ([]byte, string, error) {
	client := &http.Client{Timeout: 120 * time.Second}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "gfc-client-rules/"+config.Version)
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("下载失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("下载失败: HTTP %d (%s)", resp.StatusCode, url)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("读取响应失败: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, "", fmt.Errorf("上游文件超过 %d 字节上限", maxBytes)
	}
	if len(data) < 64 {
		return nil, "", fmt.Errorf("上游文件异常（仅 %d 字节）", len(data))
	}
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:]), nil
}
