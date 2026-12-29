package policyrouting

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
)

// GeoIP text source. The ADR originally named a MetaCubeX text repo, but that
// project only publishes binary .srs/.dat; Loyalsoldier publishes plain CIDR
// text for every ISO country, which matches the "no binary parsing" intent.
// Override with GFC_GEOIP_TEXT_BASE (e.g. a mirror).
const geoipDefaultBase = "https://raw.githubusercontent.com/Loyalsoldier/geoip/release/text"

const geoipMaxDownload = 32 << 20 // 32 MiB safety cap

type GeoIPEntry struct {
	Country   string `json:"country"`
	Count     int    `json:"count"`
	Bytes     int64  `json:"bytes"`
	UpdatedAt string `json:"updated_at,omitempty"`
	Cached    bool   `json:"cached"`
}

type geoipIndexFile struct {
	Entries map[string]GeoIPEntry `json:"entries"`
}

// GeoIPDir is where per-country CIDR text caches live.
func GeoIPDir(cfg *config.Config) string {
	if cfg == nil {
		return "geoip"
	}
	return filepath.Join(cfg.Paths.RulesDir, "geoip")
}

func geoipBase() string {
	if v := strings.TrimSpace(os.Getenv("GFC_GEOIP_TEXT_BASE")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return geoipDefaultBase
}

func countryCodeOK(cc string) bool {
	if len(cc) != 2 {
		return false
	}
	for _, r := range cc {
		if r < 'a' || r > 'z' {
			return false
		}
	}
	return true
}

func geoipCachePath(cfg *config.Config, cc string) string {
	return filepath.Join(GeoIPDir(cfg), cc+".txt")
}

func geoipBundledFallback(cfg *config.Config, cc string) string {
	if cc != "cn" || cfg == nil {
		return ""
	}
	// ADR-0008: 覆盖层（运行期在线更新）优先于捆绑默认，与 gfc-routing.sh 一致。
	for _, p := range []string{
		filepath.Join(cfg.Paths.Etc, "rules", "china_ip_list.txt"),
		filepath.Join(cfg.Paths.Root, "share", "rules", "china_ip_list.txt"),
	} {
		if st, err := os.Stat(p); err == nil && st.Size() > 0 {
			return p
		}
	}
	return ""
}

// ParseGeoIPText parses a CIDR text list tolerantly (plain CIDR/IP,
// "IP-CIDR,x/y" lines, comments) and returns merged, sorted IPv4 CIDRs.
func ParseGeoIPText(data []byte) []string {
	var raw []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if i := strings.IndexAny(line, "#"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		if i := strings.Index(line, "//"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		if line == "" {
			continue
		}
		upper := strings.ToUpper(line)
		if strings.HasPrefix(upper, "IP-CIDR6") {
			continue
		}
		cand := line
		if strings.HasPrefix(upper, "IP-CIDR") {
			parts := strings.Split(line, ",")
			if len(parts) < 2 {
				continue
			}
			cand = strings.TrimSpace(parts[1])
		} else if fields := strings.Fields(line); len(fields) > 1 {
			cand = fields[0]
		}
		v, err := normalizeIPOrCIDR(cand)
		if err != nil {
			continue // skip IPv6 / malformed rows
		}
		if !strings.Contains(v, "/") {
			v += "/32"
		}
		raw = append(raw, v)
	}
	return mergeCIDRStrings(raw)
}

// LoadCountryCIDRs reads the cached CIDR list for a country (merged). Falls
// back to the bundled CN list when the cache is absent.
func LoadCountryCIDRs(cfg *config.Config, cc string) ([]string, error) {
	cc = strings.ToLower(strings.TrimSpace(cc))
	if !countryCodeOK(cc) {
		return nil, fmt.Errorf("无效国家码: %q", cc)
	}
	path := geoipCachePath(cfg, cc)
	data, err := os.ReadFile(path)
	if err != nil {
		if fb := geoipBundledFallback(cfg, cc); fb != "" {
			data, err = os.ReadFile(fb)
		}
		if err != nil {
			return nil, fmt.Errorf("国家 %s 本地无 GeoIP 数据（请先同步）", cc)
		}
	}
	return ParseGeoIPText(data), nil
}

// SyncCountries downloads/refreshes the text lists for the given countries.
func SyncCountries(cfg *config.Config, ccs []string) (updated []string, errs []string) {
	dir := GeoIPDir(cfg)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, []string{"创建目录失败: " + err.Error()}
	}
	index := readGeoIPIndex(cfg)
	if index.Entries == nil {
		index.Entries = map[string]GeoIPEntry{}
	}
	client := &http.Client{Timeout: 60 * time.Second}
	seen := map[string]bool{}
	for _, raw := range ccs {
		cc := strings.ToLower(strings.TrimSpace(raw))
		if !countryCodeOK(cc) {
			errs = append(errs, fmt.Sprintf("%q: 无效国家码", raw))
			continue
		}
		if seen[cc] {
			continue
		}
		seen[cc] = true
		url := geoipBase() + "/" + cc + ".txt"
		data, err := fetchGeoIP(client, url)
		if err != nil {
			errs = append(errs, cc+": "+err.Error())
			continue
		}
		cidrs := ParseGeoIPText(data)
		if len(cidrs) == 0 {
			errs = append(errs, cc+": 解析后无有效 IPv4 CIDR")
			continue
		}
		dst := geoipCachePath(cfg, cc)
		changed := true
		if old, rerr := os.ReadFile(dst); rerr == nil && string(old) == string(data) {
			changed = false
		}
		if changed {
			tmp := dst + ".tmp"
			if werr := os.WriteFile(tmp, data, 0o644); werr != nil {
				errs = append(errs, cc+": "+werr.Error())
				continue
			}
			if rerr := os.Rename(tmp, dst); rerr != nil {
				errs = append(errs, cc+": "+rerr.Error())
				continue
			}
		}
		index.Entries[cc] = GeoIPEntry{
			Country: cc, Count: len(cidrs), Bytes: int64(len(data)),
			UpdatedAt: time.Now().UTC().Format(time.RFC3339), Cached: true,
		}
		if changed {
			updated = append(updated, cc)
		}
	}
	writeGeoIPIndex(cfg, index)
	sort.Strings(updated)
	return updated, errs
}

func fetchGeoIP(client *http.Client, url string) ([]byte, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, geoipMaxDownload))
	if err != nil {
		return nil, err
	}
	if len(data) < 64 {
		return nil, fmt.Errorf("内容过小（%d bytes）", len(data))
	}
	return data, nil
}

// GeoIPIndex lists cached countries for the UI.
func GeoIPIndex(cfg *config.Config) []GeoIPEntry {
	index := readGeoIPIndex(cfg)
	out := make([]GeoIPEntry, 0, len(index.Entries))
	seen := map[string]bool{}
	dir := GeoIPDir(cfg)
	if names, err := os.ReadDir(dir); err == nil {
		for _, name := range names {
			if name.IsDir() || !strings.HasSuffix(name.Name(), ".txt") {
				continue
			}
			cc := strings.ToLower(strings.TrimSuffix(name.Name(), ".txt"))
			if !countryCodeOK(cc) {
				continue
			}
			seen[cc] = true
			e := index.Entries[cc]
			e.Country = cc
			e.Cached = true
			path := filepath.Join(dir, name.Name())
			if st, err := os.Stat(path); err == nil {
				e.Bytes = st.Size()
				if e.UpdatedAt == "" {
					e.UpdatedAt = st.ModTime().UTC().Format(time.RFC3339)
				}
			}
			if e.Count == 0 {
				if data, err := os.ReadFile(path); err == nil {
					e.Count = len(ParseGeoIPText(data))
				}
			}
			out = append(out, e)
		}
	}
	for cc, e := range index.Entries {
		if seen[cc] {
			continue
		}
		e.Country = cc
		e.Cached = false
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Country < out[j].Country })
	return out
}

// ExpandGeoIPMembers returns copies of groups with geoip members replaced by
// merged CIDRs. Missing caches are downloaded once when allowDownload is true;
// failures are reported as warnings and never fail the caller.
func ExpandGeoIPMembers(cfg *config.Config, groups []Group, allowDownload bool) ([]Group, []string) {
	out := make([]Group, len(groups))
	copy(out, groups)

	var missing []string
	markMissing := map[string]bool{}
	for _, g := range out {
		if g.Kind != KindGeoIP {
			continue
		}
		for _, cc := range g.Members {
			if markMissing[cc] {
				continue
			}
			if _, err := os.Stat(geoipCachePath(cfg, cc)); err != nil {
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
		if g.Kind != KindGeoIP {
			continue
		}
		var all, lacking []string
		for _, cc := range g.Members {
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

func readGeoIPIndex(cfg *config.Config) geoipIndexFile {
	var idx geoipIndexFile
	path := filepath.Join(GeoIPDir(cfg), "index.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return geoipIndexFile{Entries: map[string]GeoIPEntry{}}
	}
	_ = json.Unmarshal(data, &idx)
	if idx.Entries == nil {
		idx.Entries = map[string]GeoIPEntry{}
	}
	return idx
}

func writeGeoIPIndex(cfg *config.Config, idx geoipIndexFile) {
	raw, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return
	}
	dir := GeoIPDir(cfg)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	tmp := filepath.Join(dir, "index.json.tmp")
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, filepath.Join(dir, "index.json"))
}

// mergeCIDRStrings dedupes and merges overlapping/adjacent IPv4 CIDRs.
func mergeCIDRStrings(raw []string) []string {
	type seg struct{ start, end uint64 }
	seen := make(map[string]bool, len(raw))
	segs := make([]seg, 0, len(raw))
	for _, r := range raw {
		if seen[r] {
			continue
		}
		seen[r] = true
		ip, n, err := net.ParseCIDR(r)
		if err != nil {
			continue
		}
		v4 := ip.To4()
		if v4 == nil {
			continue
		}
		ones, bits := n.Mask.Size()
		if bits != 32 {
			continue
		}
		start := uint64(binary.BigEndian.Uint32(v4))
		end := start + (uint64(1) << uint(32-ones)) - 1
		if end > 0xFFFFFFFF {
			end = 0xFFFFFFFF
		}
		segs = append(segs, seg{start, end})
	}
	if len(segs) == 0 {
		return nil
	}
	sort.Slice(segs, func(i, j int) bool {
		if segs[i].start == segs[j].start {
			return segs[i].end < segs[j].end
		}
		return segs[i].start < segs[j].start
	})
	out := make([]string, 0, len(segs))
	cur := segs[0]
	for _, s := range segs[1:] {
		if s.start <= cur.end+1 {
			if s.end > cur.end {
				cur.end = s.end
			}
			continue
		}
		out = append(out, rangeToCIDRs(cur.start, cur.end)...)
		cur = s
	}
	out = append(out, rangeToCIDRs(cur.start, cur.end)...)
	return out
}

func rangeToCIDRs(start, end uint64) []string {
	var out []string
	for start <= end {
		prefix := 32
		for prefix > 0 {
			block := uint64(1) << uint(33-prefix)
			if start%block != 0 || start+block-1 > end {
				break
			}
			prefix--
		}
		size := uint64(1) << uint(32-prefix)
		out = append(out, fmt.Sprintf("%s/%d", u32ToIP(uint32(start)), prefix))
		start += size
	}
	return out
}

func u32ToIP(v uint32) string {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], v)
	return net.IP(b[:]).String()
}
