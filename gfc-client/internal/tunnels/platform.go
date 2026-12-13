package tunnels

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
)

// PlatformEgress mirrors one entry of payload.secondary_egresses[] (ADR-0004).
// The control plane deliberately omits iface/mark/table/pref — the box
// allocator picks them — and the private key is written straight to UCI.
type PlatformEgress struct {
	LineID        int                `json:"lineId"`
	PlatformRef   string             `json:"platformRef"`
	Label         string             `json:"label"`
	Transport     string             `json:"transport"`
	BandwidthMbps int                `json:"bandwidthMbps"`
	Node          PlatformEgressNode `json:"node"`
	Awg           PlatformEgressAwg  `json:"awg"`
}

type PlatformEgressNode struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Address string `json:"address"`
	Port    int    `json:"port"`
}

type PlatformEgressAwg struct {
	InnerIP             string    `json:"innerIp"`
	Endpoint            string    `json:"endpoint"`
	PrivateKey          string    `json:"privateKey"`
	ServerPublicKey     string    `json:"serverPublicKey"`
	PresharedKey        string    `json:"presharedKey"`
	ParamsVersion       int       `json:"paramsVersion"`
	Obfuscation         AwgParams `json:"obfuscation"`
	Checksum            string    `json:"checksum"`
	MTU                 int       `json:"mtu"`
	PersistentKeepalive int       `json:"persistentKeepalive"`
}

// PlatformEgressState is the runtime snapshot the agent reports in heartbeats.
type PlatformEgressState struct {
	PlatformRef   string `json:"platformRef"`
	LineID        int    `json:"lineId,omitempty"`
	Iface         string `json:"iface,omitempty"`
	Status        string `json:"status"`
	LastHandshake int64  `json:"lastHandshake,omitempty"`
	Orphan        bool   `json:"orphan"`
	Mark          string `json:"mark,omitempty"`
	Table         string `json:"table,omitempty"`
	Pref          int    `json:"pref,omitempty"`
	RxBytes       int64  `json:"rxBytes,omitempty"`
	TxBytes       int64  `json:"txBytes,omitempty"`
	Message       string `json:"message,omitempty"`
}

// ReconcileResult aggregates one reconcile pass.
type ReconcileResult struct {
	States  []PlatformEgressState
	Changed bool
	Errors  []string
}

// ParsePlatformEgresses decodes payload["secondary_egresses"]. Missing or
// malformed values yield nil, which makes reconcile treat the set as empty
// (old firmware / no secondary egresses).
func ParsePlatformEgresses(payload map[string]any) []PlatformEgress {
	if payload == nil {
		return nil
	}
	raw, ok := payload["secondary_egresses"]
	if !ok || raw == nil {
		return nil
	}
	buf, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []PlatformEgress
	if err := json.Unmarshal(buf, &out); err != nil {
		return nil
	}
	return out
}

// PlatformSpecFingerprint gives a stable fingerprint of the desired set so the
// runner can skip reconcile when nothing changed.
func PlatformSpecFingerprint(specs []PlatformEgress) string {
	if len(specs) == 0 {
		return "empty"
	}
	buf, err := json.Marshal(specs)
	if err != nil {
		return "invalid"
	}
	sum := sha256.Sum256(buf)
	return hex.EncodeToString(sum[:])[:16]
}

func tunnelRef(t Tunnel) string {
	if strings.TrimSpace(t.PlatformRef) != "" {
		return t.PlatformRef
	}
	return t.ID
}

// normalize fills defaults and validates one egress spec.
func (e *PlatformEgress) normalize() error {
	e.PlatformRef = strings.TrimSpace(e.PlatformRef)
	if e.PlatformRef == "" {
		e.PlatformRef = fmt.Sprintf("pline-%d", e.LineID)
	}
	e.Transport = strings.ToLower(strings.TrimSpace(e.Transport))
	if e.Transport == "" {
		e.Transport = "awg"
	}
	if e.Transport != "awg" {
		return fmt.Errorf("暂不支持 transport=%s（首期仅 awg）", e.Transport)
	}
	e.Label = strings.TrimSpace(e.Label)
	if e.Label == "" {
		e.Label = e.PlatformRef
	}

	e.Awg.InnerIP = strings.TrimSpace(e.Awg.InnerIP)
	if e.Awg.InnerIP == "" {
		return fmt.Errorf("缺少接口地址 innerIp")
	}
	if !strings.Contains(e.Awg.InnerIP, "/") {
		e.Awg.InnerIP += "/32"
	}
	if _, _, err := net.ParseCIDR(e.Awg.InnerIP); err != nil {
		return fmt.Errorf("接口地址无效: %s", e.Awg.InnerIP)
	}

	e.Awg.PrivateKey = strings.TrimSpace(e.Awg.PrivateKey)
	if err := validateKeyString(e.Awg.PrivateKey); err != nil {
		return fmt.Errorf("私钥无效: %w", err)
	}
	e.Awg.ServerPublicKey = strings.TrimSpace(e.Awg.ServerPublicKey)
	if err := validateKeyString(e.Awg.ServerPublicKey); err != nil {
		return fmt.Errorf("服务端公钥无效: %w", err)
	}
	e.Awg.PresharedKey = strings.TrimSpace(e.Awg.PresharedKey)

	e.Awg.Endpoint = strings.TrimSpace(e.Awg.Endpoint)
	if e.Awg.Endpoint == "" {
		addr := strings.TrimSpace(e.Node.Address)
		if addr == "" {
			return fmt.Errorf("缺少 endpoint，且节点地址为空")
		}
		port := e.Node.Port
		if port <= 0 {
			port = 51820
		}
		e.Awg.Endpoint = net.JoinHostPort(addr, strconv.Itoa(port))
	}
	host, portStr, err := net.SplitHostPort(e.Awg.Endpoint)
	if err != nil || strings.TrimSpace(host) == "" {
		return fmt.Errorf("endpoint 无效: %s", e.Awg.Endpoint)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return fmt.Errorf("endpoint 端口无效: %s", e.Awg.Endpoint)
	}
	if strings.ContainsAny(host, " \t\r\n/'\"") {
		return fmt.Errorf("endpoint 地址无效: %s", host)
	}

	if e.Awg.MTU <= 0 {
		e.Awg.MTU = 1280
	}
	if e.Awg.MTU < 576 || e.Awg.MTU > 9000 {
		return fmt.Errorf("MTU 无效: %d", e.Awg.MTU)
	}
	if e.Awg.PersistentKeepalive <= 0 {
		e.Awg.PersistentKeepalive = 25
	}
	return nil
}

func validateKeyString(raw string) error {
	if len(raw) < 32 {
		return fmt.Errorf("长度不足")
	}
	if strings.ContainsAny(raw, " \t\r\n'\"") {
		return fmt.Errorf("包含非法字符")
	}
	return nil
}

// hash fingerprints the effective spec so unchanged re-applies are skipped.
func (e PlatformEgress) hash() string {
	payload := struct {
		Ref       string
		InnerIP   string
		Endpoint  string
		Priv      string
		Pub       string
		Psk       string
		ParamsVer int
		MTU       int
		KA        int
		Awg       AwgParams
	}{
		Ref: e.PlatformRef, InnerIP: e.Awg.InnerIP, Endpoint: e.Awg.Endpoint,
		Priv: e.Awg.PrivateKey, Pub: e.Awg.ServerPublicKey, Psk: e.Awg.PresharedKey,
		ParamsVer: e.Awg.ParamsVersion, MTU: e.Awg.MTU, KA: e.Awg.PersistentKeepalive,
		Awg: e.Awg.Obfuscation,
	}
	buf, _ := json.Marshal(payload)
	sum := sha256.Sum256(buf)
	return hex.EncodeToString(sum[:])[:16]
}

// tunnel builds the persisted tunnel model for one egress spec.
func (e PlatformEgress) tunnel(ifName, mark, table string, pref int) Tunnel {
	host, portStr, _ := net.SplitHostPort(e.Awg.Endpoint)
	port, _ := strconv.Atoi(portStr)
	t := Tunnel{
		ID:          e.PlatformRef,
		Name:        e.Label,
		Type:        TypeAmneziaWG,
		IfName:      ifName,
		Mark:        mark,
		Table:       table,
		Pref:        pref,
		Enabled:     true,
		Addresses:   []string{e.Awg.InnerIP},
		MTU:         e.Awg.MTU,
		Awg:         e.Awg.Obfuscation,
		Description: fmt.Sprintf("平台下发 · 线路 #%d", e.LineID),
		Source:      SourcePlatform,
		PlatformRef: e.PlatformRef,
		SpecHash:    e.hash(),
		PrivateKey:  e.Awg.PrivateKey,
		Peers: []Peer{{
			PublicKey:           e.Awg.ServerPublicKey,
			PresharedKey:        e.Awg.PresharedKey,
			EndpointHost:        host,
			EndpointPort:        port,
			AllowedIPs:          []string{"0.0.0.0/0"},
			PersistentKeepalive: e.Awg.PersistentKeepalive,
		}},
	}
	if pub, err := PublicKeyFromPrivate(e.Awg.PrivateKey); err == nil {
		t.PublicKey = pub
	}
	return t
}

// ReconcilePlatformEgresses makes the box match the platform's desired set:
//   - new platformRef  → create awgN tunnel (allocator picks mark/table/pref)
//   - known platformRef → update params in place only when the spec changed
//   - missing platformRef → no policy refs: tear down; still referenced:
//     keep the tunnel, disable it and mark orphan (ADR-0004 D8)
//
// refsFn reports policies that reference a tunnel id (nil = assume none).
func (m *Manager) ReconcilePlatformEgresses(specs []PlatformEgress, refsFn func(id string) ([]Ref, error)) ReconcileResult {
	m.mu.Lock()
	defer m.mu.Unlock()

	res := ReconcileResult{}
	list, err := load(m.cfg)
	if err != nil {
		res.Errors = append(res.Errors, err.Error())
		return res
	}

	next := append([]Tunnel{}, list...)
	index := map[string]int{}
	for i, t := range next {
		if t.Source == SourcePlatform {
			index[tunnelRef(t)] = i
		}
	}
	wanted := map[string]bool{}

	for _, raw := range specs {
		spec := raw
		if err := spec.normalize(); err != nil {
			// Keep any existing tunnel for this ref untouched: a malformed spec
			// must not tear down a working egress.
			if spec.PlatformRef != "" {
				wanted[spec.PlatformRef] = true
			}
			res.States = append(res.States, PlatformEgressState{
				PlatformRef: spec.PlatformRef, LineID: spec.LineID,
				Status: "invalid", Message: err.Error(),
			})
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", refOrLine(spec), err))
			continue
		}
		wanted[spec.PlatformRef] = true
		i, exists := index[spec.PlatformRef]
		if exists {
			cur := next[i]
			if cur.Orphan {
				// D8: never recreate while an orphan with the same ref persists.
				st := stateFrom(cur)
				st.Status = "conflict"
				st.Message = "平台已解绑但本地策略仍引用该隧道，禁止重建同一 platformRef；请先清理策略"
				res.States = append(res.States, st)
				res.Errors = append(res.Errors, fmt.Sprintf("%s: orphan 未清理，拒绝重建", spec.PlatformRef))
				continue
			}
			desired := spec.tunnel(cur.IfName, cur.Mark, cur.Table, cur.Pref)
			if desired.PublicKey == "" {
				desired.PublicKey = cur.PublicKey
			}
			if cur.SpecHash != "" && cur.SpecHash == desired.SpecHash {
				// Unchanged spec: ensure rules are still programmed (idempotent)
				// so a failed apply or a link lost on reboot self-heals.
				if err := m.ensureRules(cur, false); err != nil {
					res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", cur.Name, err))
					st := stateFrom(cur)
					st.Message = err.Error()
					res.States = append(res.States, st)
					continue
				}
				res.States = append(res.States, stateFrom(cur))
				continue
			}
			if err := writeUCI(m.cfg, desired, desired.PrivateKey); err != nil {
				res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", spec.Label, err))
				st := stateFrom(cur)
				st.Status = "down"
				st.Message = err.Error()
				res.States = append(res.States, st)
				continue
			}
			next[i] = desired
			if err := save(m.cfg, next); err != nil {
				res.Errors = append(res.Errors, err.Error())
			}
			applyErr := m.ensureRules(desired, false)
			if applyErr != nil {
				res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", spec.Label, applyErr))
			}
			res.Changed = true
			st := stateFrom(desired)
			if applyErr != nil {
				st.Message = applyErr.Error()
			}
			res.States = append(res.States, st)
			continue
		}

		mark, table, pref := allocate(next)
		desired := spec.tunnel(freeAwgIfName(next), mark, table, pref)
		if err := writeUCI(m.cfg, desired, desired.PrivateKey); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", spec.Label, err))
			res.States = append(res.States, PlatformEgressState{
				PlatformRef: spec.PlatformRef, LineID: spec.LineID,
				Status: "down", Message: err.Error(),
			})
			continue
		}
		next = append(next, desired)
		index[desired.PlatformRef] = len(next) - 1
		if err := save(m.cfg, next); err != nil {
			res.Errors = append(res.Errors, err.Error())
		}
		applyErr := m.ensureRules(desired, false)
		if applyErr != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", spec.Label, applyErr))
		}
		res.Changed = true
		st := stateFrom(desired)
		if applyErr != nil {
			st.Message = applyErr.Error()
		}
		res.States = append(res.States, st)
	}

	// Removal pass: platform tunnels that the desired set no longer contains.
	kept := make([]Tunnel, 0, len(next))
	removedAny := false
	for _, t := range next {
		if t.Source != SourcePlatform {
			kept = append(kept, t)
			continue
		}
		ref := tunnelRef(t)
		if wanted[ref] {
			kept = append(kept, t)
			continue
		}
		var refs []Ref
		if refsFn != nil {
			refs, _ = refsFn(ref)
		}
		if len(refs) > 0 {
			// D8: keep the tunnel running and only mark it orphan. Disabling it
			// would make policyrouting validation reject the whole policy set
			// ("隧道已停用"), which would block every later apply — exactly the
			// breakage orphan protection exists to avoid.
			if !t.Orphan {
				t.Orphan = true
				res.Changed = true
			}
			kept = append(kept, t)
			st := stateFrom(t)
			st.Status = "orphan"
			st.Orphan = true
			names := make([]string, 0, len(refs))
			for _, r := range refs {
				names = append(names, r.PolicyName)
			}
			st.Message = fmt.Sprintf("平台已解绑，仍被本地策略引用：%s", strings.Join(names, "、"))
			res.States = append(res.States, st)
			continue
		}
		_ = m.RemoveRules(t)
		_ = deleteLink(t)
		removedAny = true
		res.Changed = true
	}
	if removedAny || tokensChanged(list, kept) {
		if err := save(m.cfg, kept); err != nil {
			res.Errors = append(res.Errors, err.Error())
		}
	}
	if res.Changed {
		// Keep inet nat in sync (SNAT to each tunnel's inner IP + MSS clamp).
		refreshNAT()
	}

	sort.SliceStable(res.States, func(i, j int) bool {
		if res.States[i].LineID == res.States[j].LineID {
			return res.States[i].PlatformRef < res.States[j].PlatformRef
		}
		return res.States[i].LineID < res.States[j].LineID
	})
	return res
}

// tokensChanged reports whether any tunnel's mutable flags differ, so a state
// change (e.g. orphan flag) is persisted even without removals.
func tokensChanged(before, after []Tunnel) bool {
	if len(before) != len(after) {
		return true
	}
	for i := range before {
		if before[i].Orphan != after[i].Orphan || before[i].Enabled != after[i].Enabled ||
			before[i].SpecHash != after[i].SpecHash || before[i].IfName != after[i].IfName {
			return true
		}
	}
	return false
}

func refOrLine(e PlatformEgress) string {
	if strings.TrimSpace(e.PlatformRef) != "" {
		return e.PlatformRef
	}
	return fmt.Sprintf("line#%d", e.LineID)
}

// freeAwgIfName picks the first unused awgN (awg0 is the system tunnel).
func freeAwgIfName(list []Tunnel) string {
	used := map[string]bool{systemTunnel().IfName: true}
	for _, t := range list {
		if t.IfName != "" {
			used[t.IfName] = true
		}
	}
	for i := 1; i < 32; i++ {
		name := fmt.Sprintf("awg%d", i)
		if used[name] || linkExists(name) {
			continue
		}
		return name
	}
	return fmt.Sprintf("awg%d", len(list)+1)
}

// stateFrom snapshots live status for heartbeat reporting.
func stateFrom(t Tunnel) PlatformEgressState {
	st := PlatformEgressState{
		PlatformRef: tunnelRef(t),
		Iface:       t.IfName,
		Mark:        t.Mark,
		Table:       t.Table,
		Pref:        t.Pref,
		Orphan:      t.Orphan,
	}
	rs := ReadStatus(t)
	st.LastHandshake = rs.LastHandshake
	st.RxBytes, st.TxBytes = readTransfer(t)
	switch {
	case t.Orphan:
		st.Status = "orphan"
	case !t.Enabled:
		st.Status = "disabled"
	case rs.LinkUp && rs.LastHandshake > 0 && time.Since(time.Unix(rs.LastHandshake, 0)) <= 180*time.Second:
		st.Status = "up"
	case rs.LinkUp:
		st.Status = "down"
		st.Message = "接口已启用但最近无握手"
	default:
		st.Status = "down"
	}
	return st
}

// readTransfer sums per-peer rx/tx counters (best effort).
func readTransfer(t Tunnel) (rx, tx int64) {
	tool := "wg"
	if t.Type == TypeAmneziaWG || strings.HasPrefix(t.IfName, "awg") {
		tool = "awg"
	}
	out, err := exec.Command(tool, "show", t.IfName, "transfer").Output()
	if err != nil {
		return 0, 0
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		r, err1 := strconv.ParseInt(f[1], 10, 64)
		s, err2 := strconv.ParseInt(f[2], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		rx += r
		tx += s
	}
	return rx, tx
}
