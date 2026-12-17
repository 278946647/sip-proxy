package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
	"github.com/278946647/sip-proxy/gfc-client/internal/platform"
)

// schema 1: files stored base64-encoded.
// schema 2: files stored as raw text (human-readable, editable outside the box).
// Import accepts both 1 and 2 for backward compatibility.
const backupSchema = 2

// 功能配置：默认导出/导入。
var backupConfigFiles = []string{
	"data/gfc.env",
	"data/egress.json",
	"data/dataplane-mode.json",
	"data/firewall-policies.json",
	"data/network-roles.json",
	"data/network-routes.json",
	"data/network-wan.json",
	"data/network-zones.env",
	"data/health-collect.json",
	"data/routing-mode.json",
	"data/sing-box.json",
	"data/objects/objects.json",
	"data/policy-routing/apps.json",
	"data/policy-routing/groups.json",
	"data/policy-routing/objects.json",
	"data/policy-routing/policies.json",
	"data/policy-routing/settings.json",
	"data/policy-routing/customer.json",
	"data/policy-routing/overlay-meta.json",
	"data/tunnels/tunnels.json",
	"etc/config/network",
	"etc/config/dhcp",
	"etc/config/firewall",
	"lib/state/config_bundle.json",
}

// 敏感项：仅在勾选“包含敏感信息”时导出。
var backupSecretFiles = []string{
	"data/.jwt-secret",
	"data/admin.json",
	"data/activation.b32",
	"data/reverse_ssh_id",
	"data/reverse_ssh_id.pub",
}

type configArchive struct {
	Schema          int               `json:"schema"`
	CreatedAt       string            `json:"created_at"`
	Version         string            `json:"version"`
	Device          string            `json:"device"`
	IncludesSecrets bool              `json:"includes_secrets"`
	Files           map[string]string `json:"files"`
}

type pendingImportFile struct {
	key  string
	path string
	data []byte
	mode os.FileMode
}

func (s *Server) exportConfig(c *gin.Context) {
	includeSecrets := c.Query("secrets") == "1"
	// 敏感项包含管理密码哈希、JWT 密钥与反连私钥，必须管理员登录后导出。
	if includeSecrets && !s.requireAdminAuth(c) {
		return
	}
	archive, err := s.buildConfigArchive(includeSecrets)
	if err != nil {
		s.fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	body, err := json.MarshalIndent(archive, "", "  ")
	if err != nil {
		s.fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	stamp := time.Now().Format("20060102-150405")
	name := fmt.Sprintf("gfc-config-%s-%s.gfcbackup", sanitizeFileName(archive.Device), stamp)
	c.Header("Content-Disposition", `attachment; filename="`+name+`"`)
	c.Data(http.StatusOK, "application/json; charset=utf-8", body)
}

func (s *Server) importConfig(c *gin.Context) {
	// 导入会覆盖设备功能配置，必须管理员登录后操作。
	if !s.requireAdminAuth(c) {
		return
	}
	archive, err := s.readBackupArchive(c)
	if err != nil {
		s.fail(c, http.StatusBadRequest, err.Error())
		return
	}

	items, skipped, err := s.collectImportItems(archive)
	if err != nil {
		s.fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if len(items) == 0 {
		s.fail(c, http.StatusBadRequest, "没有可导入的配置文件")
		return
	}

	// 导入前自动备份当前配置（含敏感项，便于回滚）。
	autoBackup, backupErr := s.writeAutoBackup()

	// 先写临时文件，全部成功后再统一 rename，避免写到一半留下混合配置。
	for _, it := range items {
		if err := os.MkdirAll(filepath.Dir(it.path), 0o755); err != nil {
			s.fail(c, http.StatusInternalServerError, err.Error())
			return
		}
		tmp := it.path + ".import.tmp"
		if err := os.WriteFile(tmp, it.data, it.mode); err != nil {
			s.cleanupImportTemps(items)
			s.fail(c, http.StatusInternalServerError, "写入失败: "+it.key+": "+err.Error())
			return
		}
	}
	for _, it := range items {
		if err := os.Rename(it.path+".import.tmp", it.path); err != nil {
			s.cleanupImportTemps(items)
			s.fail(c, http.StatusInternalServerError, "替换失败: "+it.key+": "+err.Error())
			return
		}
	}

	uciChanged := map[string]bool{}
	envChanged := false
	for _, it := range items {
		if strings.HasPrefix(it.key, "etc/config/") {
			uciChanged[strings.TrimPrefix(it.key, "etc/config/")] = true
		}
		if it.key == "data/gfc.env" {
			envChanged = true
		}
	}
	for pkg := range uciChanged {
		_ = exec.Command("uci", "commit", pkg).Run()
	}

	// 数据面立即重载；网络/UCI 与 env 变更需要重启才完全生效。
	routingOK, routingMsg := s.engine.ReloadRoutingPolicy()
	dnsOK, dnsMsg := s.engine.ReloadDNS()
	sbOK, sbMsg := s.engine.ReloadSingbox()

	out := gin.H{
		"applied":          len(items),
		"skipped":          skipped,
		"includes_secrets": archive.IncludesSecrets,
		"reboot_required":  len(uciChanged) > 0,
		"restart_required": envChanged,
		"reload": gin.H{
			"routing": gin.H{"ok": routingOK, "message": routingMsg},
			"dns":     gin.H{"ok": dnsOK, "message": dnsMsg},
			"singbox": gin.H{"ok": sbOK, "message": sbMsg},
		},
	}
	if backupErr == nil {
		out["auto_backup"] = autoBackup
	} else {
		out["auto_backup_error"] = backupErr.Error()
	}
	s.ok(c, out)
}

// readBackupArchive 读取并解析上传的 .gfcbackup（不写盘），兼容 schema 1/2。
func (s *Server) readBackupArchive(c *gin.Context) (configArchive, error) {
	fh, err := c.FormFile("file")
	if err != nil {
		return configArchive{}, fmt.Errorf("请上传 .gfcbackup 文件")
	}
	if fh.Size > 32<<20 {
		return configArchive{}, fmt.Errorf("文件超过 32MB")
	}
	f, err := fh.Open()
	if err != nil {
		return configArchive{}, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 32<<20))
	if err != nil {
		return configArchive{}, err
	}
	var archive configArchive
	if err := json.Unmarshal(raw, &archive); err != nil {
		return configArchive{}, fmt.Errorf("不是有效的配置备份文件: %w", err)
	}
	if archive.Schema < 1 || archive.Schema > backupSchema {
		return configArchive{}, fmt.Errorf("不支持的备份版本 schema=%d", archive.Schema)
	}
	if len(archive.Files) == 0 {
		return configArchive{}, fmt.Errorf("备份文件不包含任何配置")
	}
	return archive, nil
}

// decodeBackupFile 按 schema 解码备份中的文件内容：schema 1 为 base64，schema 2 为原始文本。
func decodeBackupFile(archive configArchive, encoded string) ([]byte, error) {
	switch archive.Schema {
	case 1:
		return base64.StdEncoding.DecodeString(encoded)
	case 2:
		return []byte(encoded), nil
	default:
		return nil, fmt.Errorf("不支持的备份版本 schema=%d", archive.Schema)
	}
}

// collectImportItems 把备份文件解码为待写入项，并返回不在白名单/当前平台不适用的跳过项。
func (s *Server) collectImportItems(archive configArchive) ([]pendingImportFile, []string, error) {
	allowed := map[string]bool{}
	for _, key := range backupConfigFiles {
		allowed[key] = true
	}
	for _, key := range backupSecretFiles {
		allowed[key] = true
	}
	var items []pendingImportFile
	var skipped []string
	for key, encoded := range archive.Files {
		if !allowed[key] {
			skipped = append(skipped, key)
			continue
		}
		path := s.backupFilePath(key)
		if path == "" || (strings.HasPrefix(key, "etc/") && !platform.IsOpenWrt()) {
			skipped = append(skipped, key)
			continue
		}
		data, err := decodeBackupFile(archive, encoded)
		if err != nil {
			return nil, nil, fmt.Errorf("文件内容解码失败: %s: %w", key, err)
		}
		mode := os.FileMode(0o644)
		if isSecretBackupFile(key) {
			mode = 0o600
		}
		items = append(items, pendingImportFile{key: key, path: path, data: data, mode: mode})
	}
	return items, skipped, nil
}

// previewConfig 只解析上传备份并与当前磁盘内容做 diff，不写盘、不生成自动备份，供导入前人工确认。
func (s *Server) previewConfig(c *gin.Context) {
	if !s.requireAdminAuth(c) {
		return
	}
	archive, err := s.readBackupArchive(c)
	if err != nil {
		s.fail(c, http.StatusBadRequest, err.Error())
		return
	}
	items, skipped, err := s.collectImportItems(archive)
	if err != nil {
		s.fail(c, http.StatusBadRequest, err.Error())
		return
	}

	type fileDiff struct {
		Key            string `json:"key"`
		Changed        bool   `json:"changed"`
		CurrentExists  bool   `json:"current_exists"`
		CurrentSHA     string `json:"current_sha"`
		NewSHA         string `json:"new_sha"`
		CurrentPreview string `json:"current_preview"`
		NewPreview     string `json:"new_preview"`
	}
	changes := make([]fileDiff, 0, len(items))
	changedCount := 0
	rebootRequired := false
	restartRequired := false
	for _, it := range items {
		cur, curErr := os.ReadFile(it.path)
		curExists := curErr == nil
		curSHA := ""
		if curExists {
			curSHA = sha256hex(cur)
		}
		newSHA := sha256hex(it.data)
		changed := !curExists || !bytes.Equal(cur, it.data)
		if changed {
			changedCount++
			if strings.HasPrefix(it.key, "etc/config/") {
				rebootRequired = true
			}
			if it.key == "data/gfc.env" {
				restartRequired = true
			}
		}
		changes = append(changes, fileDiff{
			Key:            it.key,
			Changed:        changed,
			CurrentExists:  curExists,
			CurrentSHA:     curSHA,
			NewSHA:         newSHA,
			CurrentPreview: previewText(cur),
			NewPreview:     previewText(it.data),
		})
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Key < changes[j].Key })
	sort.Strings(skipped)

	s.ok(c, gin.H{
		"schema":           archive.Schema,
		"device":           archive.Device,
		"version":          archive.Version,
		"created_at":       archive.CreatedAt,
		"includes_secrets": archive.IncludesSecrets,
		"changes":          changes,
		"changed_count":    changedCount,
		"total":            len(changes),
		"skipped":          skipped,
		"reboot_required":  rebootRequired,
		"restart_required": restartRequired,
	})
}

func sha256hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func previewText(b []byte) string {
	const max = 600
	if len(b) > max {
		return string(b[:max]) + "…"
	}
	return string(b)
}

func (s *Server) buildConfigArchive(includeSecrets bool) (configArchive, error) {
	host, _ := os.Hostname()
	archive := configArchive{
		Schema:          backupSchema,
		CreatedAt:       time.Now().UTC().Format(time.RFC3339),
		Version:         config.Version,
		Device:          host,
		IncludesSecrets: includeSecrets,
		Files:           map[string]string{},
	}
	keys := append([]string{}, backupConfigFiles...)
	if includeSecrets {
		keys = append(keys, backupSecretFiles...)
	}
	for _, key := range keys {
		path := s.backupFilePath(key)
		if path == "" {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		// schema 2: 存原始文本，JSON 序列化时自动转义，便于在盒子外人工查看/编辑。
		archive.Files[key] = string(data)
	}
	return archive, nil
}

func (s *Server) writeAutoBackup() (string, error) {
	archive, err := s.buildConfigArchive(true)
	if err != nil {
		return "", err
	}
	body, err := json.MarshalIndent(archive, "", "  ")
	if err != nil {
		return "", err
	}
	dir := filepath.Join(s.cfg.Paths.Etc, "backups")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, fmt.Sprintf("auto-%d.gfcbackup", time.Now().Unix()))
	if err := os.WriteFile(path, body, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func (s *Server) backupFilePath(key string) string {
	switch {
	case strings.HasPrefix(key, "data/"):
		return filepath.Join(s.cfg.Paths.Etc, strings.TrimPrefix(key, "data/"))
	case strings.HasPrefix(key, "lib/"):
		return filepath.Join(s.cfg.Paths.Lib, strings.TrimPrefix(key, "lib/"))
	case strings.HasPrefix(key, "etc/"):
		return filepath.Join("/", key)
	}
	return ""
}

func (s *Server) cleanupImportTemps(items []pendingImportFile) {
	for _, it := range items {
		_ = os.Remove(it.path + ".import.tmp")
	}
}

// requireAdminAuth 校验管理员 JWT（或兼容的 X-GFC-Token）。
// 尚未设置管理密码时放行，便于首次部署与故障恢复。
func (s *Server) requireAdminAuth(c *gin.Context) bool {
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
	s.fail(c, http.StatusUnauthorized, "需要管理员登录后操作")
	return false
}

func isSecretBackupFile(key string) bool {
	for _, k := range backupSecretFiles {
		if k == key {
			return true
		}
	}
	return false
}

func sanitizeFileName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "device"
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "device"
	}
	return b.String()
}
