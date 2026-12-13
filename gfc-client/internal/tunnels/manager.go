package tunnels

import (
	"fmt"
	"net"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
)

// View is the API/UI representation: tunnel fields plus live status.
type View struct {
	Tunnel
	Status Status `json:"status"`
}

type Manager struct {
	cfg *config.Config
	mu  sync.Mutex
}

func New(cfg *config.Config) *Manager {
	return &Manager{cfg: cfg}
}

func (m *Manager) load() ([]Tunnel, error) {
	return load(m.cfg)
}

// systemTunnel registers the built-in proxy exit for read-only display.
func systemTunnel() Tunnel {
	return Tunnel{
		ID:      SystemTunnelID,
		Name:    "默认代理出口（系统）",
		Type:    TypeSystem,
		IfName:  "awg0",
		Mark:    SystemMark,
		Table:   SystemTable,
		Pref:    SystemPref,
		Enabled: true,
		Source:  SourceSystem,
	}
}

// List returns the system tunnel followed by user tunnels, with live status.
func (m *Manager) List() ([]View, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	users, err := load(m.cfg)
	if err != nil {
		return nil, err
	}
	out := make([]View, 0, len(users)+1)
	sys := systemTunnel()
	sys.PublicKey = interfacePublicKey(sys.IfName)
	out = append(out, View{Tunnel: sys, Status: ReadStatus(sys)})
	for _, t := range users {
		m.enrichPublicKey(&t)
		out = append(out, View{Tunnel: t, Status: ReadStatus(t)})
	}
	return out, nil
}

// enrichPublicKey backfills the public key for tunnels created before it was
// persisted, using the UCI private key (or the live interface as fallback).
func (m *Manager) enrichPublicKey(t *Tunnel) {
	if t.PublicKey != "" || t.Type == TypeGRE {
		return
	}
	if priv := uciGet("network." + t.IfName + ".private_key"); priv != "" && priv != "generate" {
		if pub, err := PublicKeyFromPrivate(priv); err == nil {
			t.PublicKey = pub
			return
		}
	}
	t.PublicKey = interfacePublicKey(t.IfName)
}

// Resolve returns the tunnel display name and mark for policy apply/probe.
func (m *Manager) Resolve(id string) (string, string, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", "", fmt.Errorf("隧道 id 为空")
	}
	if id == SystemTunnelID {
		return systemTunnel().Name, SystemMark, nil
	}
	users, err := load(m.cfg)
	if err != nil {
		return "", "", err
	}
	for _, t := range users {
		if t.ID != id {
			continue
		}
		if !t.Enabled {
			return t.Name, "", fmt.Errorf("隧道 %q 已停用", t.Name)
		}
		return t.Name, t.Mark, nil
	}
	return "", "", fmt.Errorf("隧道 %q 不存在", id)
}

var ifNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]{1,14}$`)

func normalizeTunnel(in Tunnel, list []Tunnel, updating *Tunnel) (Tunnel, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	in.Type = normalizeType(in.Type)
	if in.Name == "" {
		return Tunnel{}, fmt.Errorf("隧道名称不能为空")
	}
	for _, t := range list {
		if updating != nil && t.ID == updating.ID {
			continue
		}
		if strings.EqualFold(t.Name, in.Name) {
			return Tunnel{}, fmt.Errorf("隧道名称重复: %s", in.Name)
		}
	}
	if !isUserType(in.Type) {
		return Tunnel{}, fmt.Errorf("隧道类型无效: %s（允许 wireguard|amneziawg|gre）", in.Type)
	}
	if updating != nil && (updating.Type == TypeGRE) != (in.Type == TypeGRE) {
		return Tunnel{}, fmt.Errorf("GRE 与非 GRE 隧道之间不能直接切换类型，请删除后重建")
	}

	for i, a := range in.Addresses {
		if _, _, err := net.ParseCIDR(strings.TrimSpace(a)); err != nil {
			return Tunnel{}, fmt.Errorf("接口地址无效: %s", a)
		}
		in.Addresses[i] = strings.TrimSpace(a)
	}
	if len(in.Addresses) == 0 {
		return Tunnel{}, fmt.Errorf("至少需要一个接口地址（CIDR）")
	}

	if in.Type == TypeGRE {
		if err := normalizeGRE(&in); err != nil {
			return Tunnel{}, err
		}
	} else {
		in.GRELocal, in.GRERemote, in.GRETTL, in.GREMTU, in.GREKey = "", "", 0, 0, 0
		if in.ListenPort < 0 || in.ListenPort > 65535 {
			return Tunnel{}, fmt.Errorf("监听端口无效: %d", in.ListenPort)
		}
		if in.MTU != 0 && (in.MTU < 576 || in.MTU > 9000) {
			return Tunnel{}, fmt.Errorf("MTU 无效: %d（0 或 576–9000）", in.MTU)
		}
		if len(in.Peers) == 0 {
			return Tunnel{}, fmt.Errorf("至少需要一个 Peer")
		}
		for i := range in.Peers {
			p := &in.Peers[i]
			p.PublicKey = strings.TrimSpace(p.PublicKey)
			p.EndpointHost = strings.TrimSpace(strings.Trim(p.EndpointHost, "[]"))
			p.PresharedKey = strings.TrimSpace(p.PresharedKey)
			if len(p.PublicKey) < 32 || strings.ContainsAny(p.PublicKey, " \t\r\n'\"") {
				return Tunnel{}, fmt.Errorf("Peer #%d 公钥无效", i+1)
			}
			if p.EndpointPort < 0 || p.EndpointPort > 65535 {
				return Tunnel{}, fmt.Errorf("Peer #%d 端点端口无效", i+1)
			}
			if strings.ContainsAny(p.EndpointHost, " \t\r\n/'\"") {
				return Tunnel{}, fmt.Errorf("Peer #%d 端点地址无效", i+1)
			}
			if len(p.AllowedIPs) == 0 {
				return Tunnel{}, fmt.Errorf("Peer #%d 至少需要一个 AllowedIP", i+1)
			}
			for _, ip := range p.AllowedIPs {
				if err := validateAllowedIP(ip); err != nil {
					return Tunnel{}, fmt.Errorf("Peer #%d: %w", i+1, err)
				}
			}
		}
		if in.Type != TypeAmneziaWG {
			in.Awg = AwgParams{}
		}

		// Key handling: an explicit private key is validated and its public key
		// derived. New tunnels without a key get a server-generated pair; edits
		// without a key keep the existing public key and UCI private key.
		in.PrivateKey = strings.TrimSpace(in.PrivateKey)
		if in.PrivateKey != "" {
			pub, err := PublicKeyFromPrivate(in.PrivateKey)
			if err != nil {
				return Tunnel{}, fmt.Errorf("私钥无效: %w", err)
			}
			in.PublicKey = pub
		} else if updating != nil {
			in.PublicKey = updating.PublicKey
		} else {
			kp, err := GenerateKeypair()
			if err != nil {
				return Tunnel{}, err
			}
			in.PrivateKey = kp.PrivateKey
			in.PublicKey = kp.PublicKey
		}
	}

	if updating != nil {
		in.IfName = updating.IfName
		in.Mark = updating.Mark
		in.Table = updating.Table
		in.Pref = updating.Pref
		return in, nil
	}

	if in.IfName == "" {
		in.IfName = freeIfName(in.ID, list)
	}
	if !ifNameRe.MatchString(in.IfName) {
		return Tunnel{}, fmt.Errorf("接口名无效: %s（小写字母开头，2–15 位字母数字下划线）", in.IfName)
	}
	if in.IfName == systemTunnel().IfName {
		return Tunnel{}, fmt.Errorf("接口名 %s 为系统保留", in.IfName)
	}
	for _, t := range list {
		if t.IfName == in.IfName {
			return Tunnel{}, fmt.Errorf("接口名 %s 已被隧道 %s 使用", in.IfName, t.Name)
		}
	}
	if linkExists(in.IfName) {
		return Tunnel{}, fmt.Errorf("接口 %s 已存在，请换一个接口名", in.IfName)
	}
	if strings.TrimSpace(in.Mark) == "" || strings.TrimSpace(in.Table) == "" || in.Pref == 0 {
		in.Mark, in.Table, in.Pref = allocate(list)
	}
	return in, nil
}

func validateAllowedIP(raw string) error {
	v := strings.TrimSpace(raw)
	if v == "" {
		return fmt.Errorf("AllowedIP 不能为空")
	}
	if strings.Contains(v, "/") {
		if _, _, err := net.ParseCIDR(v); err != nil {
			return fmt.Errorf("AllowedIP 无效: %s", raw)
		}
		return nil
	}
	if net.ParseIP(v) == nil {
		return fmt.Errorf("AllowedIP 无效: %s", raw)
	}
	return nil
}

// normalizeGRE validates GRE endpoints and options. GRE has no peers or keys,
// so any WireGuard-only fields are cleared.
func normalizeGRE(in *Tunnel) error {
	in.GRELocal = strings.TrimSpace(in.GRELocal)
	in.GRERemote = strings.TrimSpace(in.GRERemote)
	if in.GRERemote == "" {
		return fmt.Errorf("GRE 远端地址不能为空")
	}
	if ip := net.ParseIP(in.GRERemote); ip == nil || ip.To4() == nil {
		return fmt.Errorf("GRE 远端地址无效: %s（需为 IPv4）", in.GRERemote)
	}
	if in.GRELocal != "" {
		if ip := net.ParseIP(in.GRELocal); ip == nil || ip.To4() == nil {
			return fmt.Errorf("GRE 本地地址无效: %s（需为 IPv4）", in.GRELocal)
		}
	}
	if in.GRETTL < 0 || in.GRETTL > 255 {
		return fmt.Errorf("GRE TTL 无效: %d（0–255）", in.GRETTL)
	}
	if in.GREMTU != 0 && (in.GREMTU < 576 || in.GREMTU > 9000) {
		return fmt.Errorf("GRE MTU 无效: %d（0 或 576–9000）", in.GREMTU)
	}
	if in.GREKey < 0 || in.GREKey > 4294967295 {
		return fmt.Errorf("GRE Key 无效: %d（0–4294967295）", in.GREKey)
	}
	in.ListenPort = 0
	in.MTU = 0
	in.Peers = nil
	in.Awg = AwgParams{}
	in.PrivateKey = ""
	in.PublicKey = ""
	return nil
}

func linkExists(name string) bool {
	return exec.Command("ip", "link", "show", "dev", name).Run() == nil
}

func freeIfName(id string, list []Tunnel) string {
	base := strings.TrimPrefix(id, "tun_")
	if len(base) > 8 {
		base = base[:8]
	}
	candidate := "gfc" + base
	used := map[string]bool{systemTunnel().IfName: true}
	for _, t := range list {
		used[t.IfName] = true
	}
	for i := 0; i < 20; i++ {
		name := candidate
		if i > 0 {
			name = fmt.Sprintf("gfc%s%d", base[:min(5, len(base))], i)
		}
		if len(name) <= 15 && !used[name] && !linkExists(name) {
			return name
		}
	}
	return "gfc" + strconv.FormatInt(int64(len(list)+1), 10)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func parseMark(s string) (uint64, bool) {
	v := strings.ToLower(strings.TrimSpace(s))
	v = strings.TrimPrefix(v, "0x")
	n, err := strconv.ParseUint(v, 16, 32)
	return n, err == nil
}

// allocate picks the next free mark/table/pref, skipping the system triple and
// any value already used by an existing tunnel.
func allocate(list []Tunnel) (string, string, int) {
	usedM := map[uint64]bool{0x2023: true}
	usedT := map[uint64]bool{2022: true}
	usedP := map[int]bool{100: true}
	for _, t := range list {
		if n, ok := parseMark(t.Mark); ok {
			usedM[n] = true
		}
		if n, err := strconv.ParseUint(strings.TrimSpace(t.Table), 10, 32); err == nil {
			usedT[n] = true
		}
		if t.Pref > 0 {
			usedP[t.Pref] = true
		}
	}
	m := uint64(firstMark)
	for usedM[m] {
		m++
	}
	t := uint64(firstTable)
	for usedT[t] {
		t++
	}
	p := firstPref
	for usedP[p] {
		p++
	}
	return fmt.Sprintf("0x%x", m), strconv.FormatUint(t, 10), p
}

// Create validates, writes UCI, persists the model and programs the rules.
func (m *Manager) Create(in Tunnel) (View, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := load(m.cfg)
	if err != nil {
		return View{}, err
	}
	in.ID = newID()
	in.Source = SourceUser
	in, err = normalizeTunnel(in, list, nil)
	if err != nil {
		return View{}, err
	}
	if err := writeUCI(m.cfg, in, in.PrivateKey); err != nil {
		return View{}, err
	}
	next := append(append([]Tunnel{}, list...), in)
	if err := save(m.cfg, next); err != nil {
		_ = m.RemoveRules(in)
		_ = deleteLink(in)
		return View{}, err
	}
	if in.Enabled {
		if err := m.EnsureRules(in); err != nil {
			// Keep create atomic: roll back UCI + store on rule failure.
			_ = m.RemoveRules(in)
			_ = deleteLink(in)
			_ = save(m.cfg, list)
			return View{}, err
		}
	}
	refreshNAT()
	out := in
	out.PrivateKey = ""
	return View{Tunnel: out, Status: ReadStatus(out)}, nil
}

// Update rewrites the interface/peers and refreshes rules.
func (m *Manager) Update(id string, in Tunnel) (View, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := load(m.cfg)
	if err != nil {
		return View{}, err
	}
	idx := -1
	for i, t := range list {
		if t.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return View{}, fmt.Errorf("隧道 %q 不存在", id)
	}
	if list[idx].Source == SourceSystem {
		return View{}, fmt.Errorf("系统隧道不可修改")
	}
	if list[idx].Source == SourcePlatform {
		return View{}, fmt.Errorf("隧道 %q 由控制平台下发，不能手工修改（请到平台调整分流出口）", list[idx].Name)
	}
	prev := list[idx]
	in.ID = prev.ID
	in.Source = SourceUser
	in, err = normalizeTunnel(in, list, &prev)
	if err != nil {
		return View{}, err
	}
	if err := writeUCI(m.cfg, in, in.PrivateKey); err != nil {
		return View{}, err
	}
	next := append([]Tunnel{}, list...)
	next[idx] = in
	if err := save(m.cfg, next); err != nil {
		return View{}, err
	}
	if in.Enabled {
		if err := m.ensureRules(in, in.Type == TypeGRE); err != nil {
			return View{}, err
		}
	} else {
		_ = m.RemoveRules(in)
	}
	refreshNAT()
	out := in
	out.PrivateKey = ""
	return View{Tunnel: out, Status: ReadStatus(out)}, nil
}

// Delete tears down rules, UCI and the persisted record.
func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := load(m.cfg)
	if err != nil {
		return err
	}
	idx := -1
	for i, t := range list {
		if t.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("隧道 %q 不存在", id)
	}
	if list[idx].Source == SourceSystem {
		return fmt.Errorf("系统隧道不可删除")
	}
	t := list[idx]
	_ = m.RemoveRules(t)
	if err := deleteLink(t); err != nil {
		return err
	}
	next := append(append([]Tunnel{}, list[:idx]...), list[idx+1:]...)
	if err := save(m.cfg, next); err != nil {
		return err
	}
	refreshNAT()
	return nil
}

// ApplyOne (re)programs a single tunnel's routing rules.
func (m *Manager) ApplyOne(id string) error {
	list, err := m.load()
	if err != nil {
		return err
	}
	for _, t := range list {
		if t.ID == id {
			return m.ensureRules(t, t.Type == TypeGRE)
		}
	}
	if id == SystemTunnelID {
		return nil
	}
	return fmt.Errorf("隧道 %q 不存在", id)
}
