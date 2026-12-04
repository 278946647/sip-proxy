package network

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
	"github.com/278946647/sip-proxy/gfc-client/internal/platform"
)

// ifaceGuard 串行化 Apply/Confirm/Rollback 与轮询回滚，避免 pending 文件竞争。
var ifaceGuardMu sync.Mutex

// pendingIface 是待确认接口变更的落盘标记。进程重启后 StartIfaceGuard 仍能据此回滚。
type pendingIface struct {
	Token      string `json:"token"`
	SnapshotID string `json:"snapshot_id"`
	Name       string `json:"name"`
	Summary    string `json:"summary"`
	ExpiresAt  string `json:"expires_at"` // RFC3339 UTC
}

func (m *Manager) ifacePendingPath() string {
	return filepath.Join(m.cfg.Paths.Etc, "network-iface-pending.json")
}

func loadIfacePending(cfg *config.Config) (*pendingIface, error) {
	path := filepath.Join(cfg.Paths.Etc, "network-iface-pending.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var p pendingIface
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, err
	}
	if p.Token == "" {
		return nil, nil
	}
	return &p, nil
}

func saveIfacePending(cfg *config.Config, p *pendingIface) error {
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(cfg.Paths.Etc, "network-iface-pending.json"), raw, 0o600)
}

func clearIfacePending(cfg *config.Config) error {
	path := filepath.Join(cfg.Paths.Etc, "network-iface-pending.json")
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func pendingExpired(p *pendingIface, now time.Time) bool {
	exp, err := time.Parse(time.RFC3339, p.ExpiresAt)
	if err != nil {
		return true
	}
	return now.After(exp)
}

func (m *Manager) pendingView(p *pendingIface) map[string]any {
	exp, _ := time.Parse(time.RFC3339, p.ExpiresAt)
	left := int(time.Until(exp).Seconds())
	if left < 0 {
		left = 0
	}
	return map[string]any{
		"token":       p.Token,
		"name":        p.Name,
		"summary":     p.Summary,
		"snapshot_id": p.SnapshotID,
		"expires_at":  p.ExpiresAt,
		"seconds_left": left,
	}
}

// IfacePendingView 返回当前待确认变更（供 /network/uci 合并展示）；无则返回 false。
func (m *Manager) IfacePendingView() (map[string]any, bool) {
	ifaceGuardMu.Lock()
	defer ifaceGuardMu.Unlock()
	p, _ := loadIfacePending(m.cfg)
	if p == nil {
		return nil, false
	}
	return m.pendingView(p), true
}

// ApplyIface 在防回滚守护下修改一个 UCI 逻辑接口：
// 快照 → 写 UCI → commit → 落盘 pending → 延后 ifup 重载。
// 超时未确认会由 StartIfaceGuard 自动回滚到快照。
func (m *Manager) ApplyIface(body map[string]any) (map[string]any, error) {
	ifaceGuardMu.Lock()
	defer ifaceGuardMu.Unlock()

	if !platform.IsOpenWrt() {
		return nil, fmt.Errorf("interface apply is only supported on ImmortalWrt/OpenWrt")
	}
	name := strings.TrimSpace(text(body["name"]))
	if name == "" {
		return nil, fmt.Errorf("缺少接口名 name")
	}
	if name == "loopback" {
		return nil, fmt.Errorf("不允许编辑 loopback 接口")
	}
	// 只允许编辑已存在的逻辑接口段，防止误造新段破坏网络。
	cur := ListNetworkUCI()
	found := false
	for _, it := range objectList(cur["interfaces"]) {
		if text(it["name"]) == name {
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("接口 %s 不存在", name)
	}

	if existing, _ := loadIfacePending(m.cfg); existing != nil {
		if pendingExpired(existing, time.Now().UTC()) {
			_, _ = m.rollbackIfaceLocked("timeout")
		} else {
			return nil, fmt.Errorf("已有未确认的接口变更（%s），请先确认或等待回滚", existing.Name)
		}
	}

	proto := strings.ToLower(strings.TrimSpace(text(body["proto"])))
	allowed := map[string]bool{"dhcp": true, "static": true, "pppoe": true, "dhcpv6": true, "none": true, "": true}
	if !allowed[proto] {
		return nil, fmt.Errorf("不支持的协议: %s", proto)
	}
	if proto == "static" && strings.TrimSpace(text(body["ipaddr"])) == "" {
		return nil, fmt.Errorf("static 协议必须填写 ipaddr")
	}

	snapID, err := m.snapshotOpenWrtNetwork()
	if err != nil {
		return nil, fmt.Errorf("备份网络配置失败: %w", err)
	}

	section := "network." + name
	set := func(k, v string) {
		if v = strings.TrimSpace(v); v == "" {
			return
		}
		_, _ = uci("set", section+"."+k+"="+v)
	}
	if proto != "" {
		set("proto", proto)
	}
	if dev := text(body["device"]); dev != "" {
		set("device", dev)
	}
	set("ipaddr", text(body["ipaddr"]))
	set("netmask", text(body["netmask"]))
	set("gateway", text(body["gateway"]))
	if v, ok := body["metric"]; ok && v != nil {
		set("metric", fmt.Sprint(v))
	}
	if v, ok := body["mtu"]; ok && v != nil {
		set("mtu", fmt.Sprint(v))
	}
	if v, ok := body["peerdns"]; ok && v != nil {
		set("peerdns", fmt.Sprint(v))
	}
	if _, err := uci("commit", "network"); err != nil {
		_, _ = m.restoreSnapshot(snapID)
		return nil, fmt.Errorf("uci commit 失败: %w", err)
	}

	timeout := clampSec(intValue(body["confirm_timeout_sec"], 90), 30, 300)
	p := &pendingIface{
		Token:      newIfaceToken(),
		SnapshotID: snapID,
		Name:       name,
		Summary:    fmt.Sprintf("%s proto=%s ip=%s gw=%s", name, proto, text(body["ipaddr"]), text(body["gateway"])),
		ExpiresAt:  time.Now().UTC().Add(time.Duration(timeout) * time.Second).Format(time.RFC3339),
	}
	if err := saveIfacePending(m.cfg, p); err != nil {
		_, _ = m.restoreSnapshot(snapID)
		return nil, err
	}

	// 提交已落盘；延后重载，避免网络闪断导致 HTTP 响应发不回去。
	go m.reloadIfaceAfterCommit(name)
	return m.pendingView(p), nil
}

func (m *Manager) reloadIfaceAfterCommit(name string) {
	time.Sleep(400 * time.Millisecond)
	out, err := exec.Command("ifup", name).CombinedOutput()
	if err != nil {
		log.Printf("iface-guard: ifup %s 失败 (%v): %s；回退到 network restart", name, err, strings.TrimSpace(string(out)))
		if _, err := initd("network", "restart"); err != nil {
			log.Printf("iface-guard: network restart 失败: %v", err)
		}
	}
}

// ConfirmIface 确认待确认变更，清除 pending。
func (m *Manager) ConfirmIface(token string) (map[string]any, error) {
	ifaceGuardMu.Lock()
	defer ifaceGuardMu.Unlock()
	p, err := loadIfacePending(m.cfg)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, fmt.Errorf("没有待确认的接口变更")
	}
	if pendingExpired(p, time.Now().UTC()) {
		_, _ = m.rollbackIfaceLocked("timeout")
		return nil, fmt.Errorf("确认已超时，接口配置已回滚")
	}
	if token != "" && token != p.Token {
		return nil, fmt.Errorf("确认令牌不匹配")
	}
	if err := clearIfacePending(m.cfg); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "message": "接口变更已确认"}, nil
}

// RollbackIface 手动回滚到快照。
func (m *Manager) RollbackIface() (map[string]any, error) {
	ifaceGuardMu.Lock()
	defer ifaceGuardMu.Unlock()
	return m.rollbackIfaceLocked("manual")
}

func (m *Manager) rollbackIfaceLocked(reason string) (map[string]any, error) {
	p, err := loadIfacePending(m.cfg)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return map[string]any{"ok": true, "message": "无待回滚变更"}, nil
	}
	res, rerr := m.restoreSnapshot(p.SnapshotID)
	_ = clearIfacePending(m.cfg)
	if rerr != nil {
		return nil, fmt.Errorf("回滚失败(%s): %w", reason, rerr)
	}
	res["ok"] = true
	return res, nil
}

// restoreSnapshot 用指定备份 id 恢复 /etc/config/network 并重载。
func (m *Manager) restoreSnapshot(id string) (map[string]any, error) {
	path := filepath.Join(m.cfg.Paths.BackupsDir, "network-"+id, "network")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取备份 %s 失败: %w", id, err)
	}
	if err := os.WriteFile(openWrtNetworkConfig, data, 0o600); err != nil {
		return nil, err
	}
	if _, err := uci("commit", "network"); err != nil {
		return nil, err
	}
	out, err := initd("network", "restart")
	return map[string]any{"reload": strings.TrimSpace(out), "backup": id}, err
}

// StartIfaceGuard 启动轮询：超时未确认的接口变更自动回滚。进程重启后仍生效。
func (m *Manager) StartIfaceGuard() {
	go func() {
		// 启动时先处理一次（覆盖进程重启期间到期的 pending）。
		ifaceGuardMu.Lock()
		if p, _ := loadIfacePending(m.cfg); p != nil && pendingExpired(p, time.Now().UTC()) {
			log.Printf("iface-guard: 启动时发现 %s 变更已过期，自动回滚", p.Name)
			_, _ = m.rollbackIfaceLocked("timeout")
		}
		ifaceGuardMu.Unlock()

		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for range t.C {
			ifaceGuardMu.Lock()
			if p, _ := loadIfacePending(m.cfg); p != nil && pendingExpired(p, time.Now().UTC()) {
				log.Printf("iface-guard: %s 变更超时未确认，自动回滚", p.Name)
				_, _ = m.rollbackIfaceLocked("timeout")
			}
			ifaceGuardMu.Unlock()
		}
	}()
}

func clampSec(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func newIfaceToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}
