package rules

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
)

// ADR-0008: CN 规则数据生产线。
//
//	cn_ip     → nft 集合 TO_CN（分流）与 netdev gfc_trans no_steal_dst（透明桥）
//	cn_domain → unbound 国内域名 forward-zone
//
// 落盘三层，优先级：显式 env > 覆盖层 $GFC_ETC/rules > 捆绑默认 $GFC_ROOT/share。
// 覆盖层在 OTA 换掉 app 目录后仍然保留，因此运行期更新只写覆盖层。
const (
	KindCNIP     = "cn_ip"
	KindCNDomain = "cn_domain"

	layerOverride = "override"
	layerBundled  = "bundled"
	layerMissing  = "missing"

	// 条数变化超过该比例必须显式 confirm，避免上游异常导致表被腰斩或暴涨。
	changeRatioLimit = 0.5
)

// DatasetStatus 是 UI/API 展示用的数据状态。
type DatasetStatus struct {
	Kind       string `json:"kind"`
	Title      string `json:"title"`
	Layer      string `json:"layer"`
	Path       string `json:"path"`
	Entries    int    `json:"entries"`
	Bytes      int64  `json:"bytes"`
	SHA8       string `json:"sha8,omitempty"`
	UpdatedAt  string `json:"updated_at,omitempty"`
	Source     string `json:"source,omitempty"`
	FetchedAt  string `json:"fetched_at,omitempty"`
	AppliedAt  string `json:"applied_at,omitempty"`
	LastError  string `json:"last_error,omitempty"`
	AutoUpdate bool   `json:"auto_update"`
}

// Manifest 记录一次生成/更新的来源与校验信息，供排查与幂等判断。
type Manifest struct {
	Kind             string `json:"kind"`
	SourceURL        string `json:"source_url"`
	FetchedAt        string `json:"fetched_at,omitempty"`
	AppliedAt        string `json:"applied_at,omitempty"`
	UpstreamSHA256   string `json:"upstream_sha256,omitempty"`
	OutSHA256        string `json:"out_sha256,omitempty"`
	Entries          int    `json:"entries"`
	PrevEntries      int    `json:"prev_entries"`
	GeneratorVersion string `json:"generator_version,omitempty"`
	ApplyResult      string `json:"apply_result,omitempty"`
	LastError        string `json:"last_error,omitempty"`
}

// updateMu 串行化所有数据集更新/回滚（跨 Manager 实例，避免并发重装集合）。
var updateMu sync.Mutex

func (m *Manager) applyDataplane(kind string) error {
	if m.apply == nil {
		return fmt.Errorf("数据面联动未初始化，拒绝更新（否则文件与生效集合会不一致）")
	}
	return m.apply(kind)
}

// ---------- 路径 ----------

func (m *Manager) overridePath(kind string) string {
	switch kind {
	case KindCNIP:
		return filepath.Join(m.cfg.Paths.RulesOverrideDir, "china_ip_list.txt")
	case KindCNDomain:
		return filepath.Join(m.cfg.Paths.RulesOverrideDir, "cn.unbound.conf")
	}
	return ""
}

func (m *Manager) bundledPath(kind string) string {
	switch kind {
	case KindCNIP:
		return filepath.Join(m.cfg.Paths.Root, "share", "rules", "china_ip_list.txt")
	case KindCNDomain:
		return filepath.Join(m.cfg.Paths.Root, "share", "unbound", "conf.d", "cn.unbound.conf")
	}
	return ""
}

// effectivePath 返回当前生效文件与其层级（覆盖层优先）。
func (m *Manager) effectivePath(kind string) (string, string) {
	if p := m.overridePath(kind); p != "" {
		if st, err := os.Stat(p); err == nil && st.Size() > 0 {
			return p, layerOverride
		}
	}
	if p := m.bundledPath(kind); p != "" {
		if st, err := os.Stat(p); err == nil && st.Size() > 0 {
			return p, layerBundled
		}
	}
	return "", layerMissing
}

func (m *Manager) datasetBackupDir() string {
	return filepath.Join(m.cfg.Paths.BackupsDir, "rules")
}

func (m *Manager) manifestPath(kind string) string {
	return filepath.Join(m.cfg.Paths.RulesOverrideDir, "manifest-"+kind+".json")
}

func titleOf(kind string) string {
	switch kind {
	case KindCNIP:
		return "国内 IP 库（nft TO_CN / no_steal）"
	case KindCNDomain:
		return "国内域名库（unbound forward-zone）"
	}
	return kind
}

func extOf(kind string) string {
	if kind == KindCNDomain {
		return ".conf"
	}
	return ".txt"
}

// Generate 只产出数据（不落盘、不联动），供构建期打包使用。
// ADR-0008 D1：构建期与运行期必须走同一实现，禁止第二种产物形态。
func (m *Manager) Generate(kind string) (data []byte, entries int, source string, err error) {
	switch kind {
	case KindCNIP:
		data, entries, source, _, err = m.generateCNIP()
	case KindCNDomain:
		data, entries, source, _, err = m.generateCNDomain()
	default:
		err = fmt.Errorf("未知数据类型: %q", kind)
	}
	return data, entries, source, err
}

// ---------- 状态 ----------

// DatasetStatuses 返回两类数据的当前状态。
func (m *Manager) DatasetStatuses() []DatasetStatus {
	out := make([]DatasetStatus, 0, 2)
	for _, kind := range []string{KindCNIP, KindCNDomain} {
		st := DatasetStatus{Kind: kind, Title: titleOf(kind)}
		path, layer := m.effectivePath(kind)
		st.Layer = layer
		st.Path = path
		if path != "" {
			if data, err := os.ReadFile(path); err == nil {
				st.Entries = countEntries(kind, data)
				st.Bytes = int64(len(data))
				sum := sha256.Sum256(data)
				st.SHA8 = hex.EncodeToString(sum[:])[:8]
			}
			if fi, err := os.Stat(path); err == nil {
				st.UpdatedAt = fi.ModTime().Format(time.RFC3339)
			}
		}
		if mf, err := readManifest(m.manifestPath(kind)); err == nil {
			st.Source = mf.SourceURL
			st.FetchedAt = mf.FetchedAt
			st.AppliedAt = mf.AppliedAt
			st.LastError = mf.LastError
		}
		out = append(out, st)
	}
	return out
}

func countEntries(kind string, data []byte) int {
	switch kind {
	case KindCNIP:
		n := 0
		for _, line := range strings.Split(string(data), "\n") {
			if isIPv4CIDR(strings.TrimSpace(line)) {
				n++
			}
		}
		return n
	case KindCNDomain:
		return strings.Count(string(data), "forward-zone:")
	}
	return 0
}

// ---------- 更新 ----------

// UpdateDataset 抓取→校验→落覆盖层→联动 apply；apply 失败自动回滚并重放。
// confirm=true 用于越过条数变化护栏（上游规模确实变了时由人确认）。
func (m *Manager) UpdateDataset(kind string, confirm bool) (map[string]any, error) {
	updateMu.Lock()
	defer updateMu.Unlock()
	if kind != KindCNIP && kind != KindCNDomain {
		return nil, fmt.Errorf("未知数据类型: %q", kind)
	}
	if err := os.MkdirAll(m.cfg.Paths.RulesOverrideDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(m.datasetBackupDir(), 0o755); err != nil {
		return nil, err
	}

	var (
		data        []byte
		entries     int
		source      string
		upstreamSHA string
		err         error
	)
	switch kind {
	case KindCNIP:
		data, entries, source, upstreamSHA, err = m.generateCNIP()
	case KindCNDomain:
		data, entries, source, upstreamSHA, err = m.generateCNDomain()
	}
	if err != nil {
		m.saveManifest(kind, Manifest{Kind: kind, SourceURL: source, LastError: err.Error()})
		return nil, err
	}

	prevPath, _ := m.effectivePath(kind)
	prevEntries := 0
	if prevPath != "" {
		if old, rerr := os.ReadFile(prevPath); rerr == nil {
			prevEntries = countEntries(kind, old)
			if oldSum, newSum := sha256.Sum256(old), sha256.Sum256(data); oldSum == newSum {
				m.saveManifest(kind, Manifest{
					Kind: kind, SourceURL: source, UpstreamSHA256: upstreamSHA,
					OutSHA256: hex.EncodeToString(newSum[:]), Entries: entries,
					PrevEntries: prevEntries, ApplyResult: "no_change",
				})
				return map[string]any{"ok": true, "changed": false, "entries": entries,
					"message": "数据与现网一致，无需更新"}, nil
			}
		}
	}
	if prevEntries > 0 && !confirm {
		delta := float64(entries-prevEntries) / float64(prevEntries)
		if delta > changeRatioLimit || delta < -changeRatioLimit {
			return nil, fmt.Errorf(
				"条数变化 %.0f%%（%d → %d）超过 %.0f%% 护栏，需确认后重试（confirm=true）",
				delta*100, prevEntries, entries, changeRatioLimit*100)
		}
	}

	target := m.overridePath(kind)
	backup, berr := m.backupEffective(kind, prevPath)
	if berr != nil {
		return nil, fmt.Errorf("备份失败，已中止更新: %w", berr)
	}
	if err := atomicWrite(target, data); err != nil {
		return nil, fmt.Errorf("写入覆盖层失败: %w", err)
	}
	outSum := sha256.Sum256(data)
	mf := Manifest{
		Kind: kind, SourceURL: source, FetchedAt: time.Now().Format(time.RFC3339),
		UpstreamSHA256: upstreamSHA, OutSHA256: hex.EncodeToString(outSum[:]),
		Entries: entries, PrevEntries: prevEntries, ApplyResult: "pending",
	}
	m.saveManifest(kind, mf)

	if aerr := m.applyDataplane(kind); aerr != nil {
		rollbackErr := m.restoreBackup(kind, backup)
		_ = m.applyDataplane(kind) // 重放旧数据，尽力恢复一致
		mf.ApplyResult = "rollback"
		mf.LastError = aerr.Error()
		if rollbackErr != nil {
			mf.LastError += "; 回滚失败: " + rollbackErr.Error()
		}
		m.saveManifest(kind, mf)
		return nil, fmt.Errorf("联动应用失败，已回滚: %w", aerr)
	}

	mf.ApplyResult = "ok"
	mf.AppliedAt = time.Now().Format(time.RFC3339)
	m.saveManifest(kind, mf)
	return map[string]any{
		"ok": true, "changed": true, "entries": entries, "prev_entries": prevEntries,
		"path": target, "sha8": hex.EncodeToString(outSum[:])[:8], "backup": filepath.Base(backup),
		"message": fmt.Sprintf("%s 已更新：%d 条", titleOf(kind), entries),
	}, nil
}

// RollbackDataset 回滚到最近一次备份；无备份时删除覆盖层回落到捆绑默认。
func (m *Manager) RollbackDataset(kind string) (map[string]any, error) {
	updateMu.Lock()
	defer updateMu.Unlock()
	if kind != KindCNIP && kind != KindCNDomain {
		return nil, fmt.Errorf("未知数据类型: %q", kind)
	}
	backups := m.ListBackups(kind)
	target := m.overridePath(kind)
	if len(backups) == 0 {
		if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if err := m.applyDataplane(kind); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "layer": layerBundled,
			"message": "无备份，已删除覆盖层并回落到捆绑默认数据"}, nil
	}
	latest := filepath.Join(m.datasetBackupDir(), backups[len(backups)-1])
	data, err := os.ReadFile(latest)
	if err != nil {
		return nil, err
	}
	if err := atomicWrite(target, data); err != nil {
		return nil, err
	}
	if err := m.applyDataplane(kind); err != nil {
		return nil, fmt.Errorf("回滚后联动失败: %w", err)
	}
	entries := countEntries(kind, data)
	return map[string]any{"ok": true, "layer": layerOverride, "backup": backups[len(backups)-1],
		"entries": entries, "message": fmt.Sprintf("已回滚到 %s（%d 条）", backups[len(backups)-1], entries)}, nil
}

// ListBackups 返回某类数据的备份文件名（升序，最后一个是最近一次）。
func (m *Manager) ListBackups(kind string) []string {
	entries, err := os.ReadDir(m.datasetBackupDir())
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), kind+"-") {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

// ---------- 内部工具 ----------

func (m *Manager) backupEffective(kind, prevPath string) (string, error) {
	if prevPath == "" {
		return "", nil
	}
	data, err := os.ReadFile(prevPath)
	if err != nil {
		return "", err
	}
	name := fmt.Sprintf("%s-%s%s", kind, time.Now().Format("20060102T150405"), extOf(kind))
	dst := filepath.Join(m.datasetBackupDir(), name)
	if err := atomicWrite(dst, data); err != nil {
		return "", err
	}
	m.pruneBackups(kind, 5)
	return dst, nil
}

func (m *Manager) pruneBackups(kind string, keep int) {
	names := m.ListBackups(kind)
	if len(names) <= keep {
		return
	}
	for _, n := range names[:len(names)-keep] {
		_ = os.Remove(filepath.Join(m.datasetBackupDir(), n))
	}
}

func (m *Manager) restoreBackup(kind, backup string) error {
	target := m.overridePath(kind)
	if backup == "" {
		if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	data, err := os.ReadFile(backup)
	if err != nil {
		return err
	}
	return atomicWrite(target, data)
}

func atomicWrite(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func readManifest(path string) (Manifest, error) {
	var mf Manifest
	data, err := os.ReadFile(path)
	if err != nil {
		return mf, err
	}
	err = json.Unmarshal(data, &mf)
	return mf, err
}

func (m *Manager) saveManifest(kind string, mf Manifest) {
	mf.Kind = kind
	if mf.GeneratorVersion == "" {
		mf.GeneratorVersion = config.Version
	}
	data, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		return
	}
	_ = atomicWrite(m.manifestPath(kind), append(data, '\n'))
}

func isIPv4CIDR(s string) bool {
	slash := strings.IndexByte(s, '/')
	if slash <= 0 || slash == len(s)-1 {
		return false
	}
	ip, bits := s[:slash], s[slash+1:]
	if strings.Count(ip, ".") != 3 || strings.Contains(ip, ":") {
		return false
	}
	for _, part := range strings.Split(ip, ".") {
		if part == "" || len(part) > 3 {
			return false
		}
		for _, c := range part {
			if c < '0' || c > '9' {
				return false
			}
		}
		if n, err := strconv.Atoi(part); err != nil || n > 255 {
			return false
		}
	}
	for _, c := range bits {
		if c < '0' || c > '9' {
			return false
		}
	}
	n, err := strconv.Atoi(bits)
	return err == nil && n >= 0 && n <= 32
}

