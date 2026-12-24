package tunnels

import (
	"fmt"
	"strconv"
	"strings"
)

// flexInt decodes a JSON number OR a numeric string (empty string / null → 0).
// It lets AwgParams.H1–H4 accept both the control platform's numeric contract
// (e.g. {"h1":1}) and the web UI's string/empty inputs without breaking either
// path. On marshal it emits a string so existing persisted state and the web UI
// edit flow (which calls .trim() on the field) keep their current behaviour.
type flexInt int

func (f *flexInt) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(strings.Trim(string(data), `"`))
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return err
	}
	*f = flexInt(n)
	return nil
}

func (f flexInt) MarshalJSON() ([]byte, error) {
	return []byte(`"` + strconv.Itoa(int(f)) + `"`), nil
}

const (
	TypeWireGuard = "wireguard"
	TypeAmneziaWG = "amneziawg"
	TypeGRE       = "gre"
	TypeSystem    = "system"

	SourceUser     = "user"
	SourceSystem   = "system"
	SourcePlatform = "platform" // 控制平台下发的分流出口（ADR-0004，只读）

	DirName  = "tunnels"
	FileName = "tunnels.json"

	// SystemTunnelID is the built-in proxy exit (awg0). It is read-only and
	// never participates in user mark/table/pref allocation.
	SystemTunnelID = "sys_proxy"

	SystemMark  = "0x2023"
	SystemTable = "2022"
	SystemPref  = 100

	firstMark  = 0x2024
	firstTable = 2023
	firstPref  = 150
)

// Peer is a single WireGuard/AmneziaWG peer. PresharedKey is accepted only on
// create/update and is written straight to UCI — it is never persisted here.
type Peer struct {
	PublicKey           string   `json:"public_key"`
	PresharedKey        string   `json:"preshared_key,omitempty"`
	EndpointHost        string   `json:"endpoint_host,omitempty"`
	EndpointPort        int      `json:"endpoint_port,omitempty"`
	AllowedIPs          []string `json:"allowed_ips"`
	PersistentKeepalive int      `json:"persistent_keepalive,omitempty"`
}

// AwgParams carries AmneziaWG obfuscation parameters (all optional).
type AwgParams struct {
	Jc   int     `json:"jc,omitempty"`
	Jmin int     `json:"jmin,omitempty"`
	Jmax int     `json:"jmax,omitempty"`
	S1   int     `json:"s1,omitempty"`
	S2   int     `json:"s2,omitempty"`
	S3   int     `json:"s3,omitempty"`
	S4   int     `json:"s4,omitempty"`
	H1   flexInt `json:"h1,omitempty"`
	H2   flexInt `json:"h2,omitempty"`
	H3   flexInt `json:"h3,omitempty"`
	H4   flexInt `json:"h4,omitempty"`
}

// Tunnel is the persisted model. PrivateKey is intentionally not persisted: it
// only travels in on create/update and lives in /etc/config/network.
type Tunnel struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Type        string    `json:"type"`
	IfName      string    `json:"if_name"`
	Mark        string    `json:"mark"`
	Table       string    `json:"table"`
	Pref        int       `json:"pref"`
	Enabled     bool      `json:"enabled"`
	Addresses   []string  `json:"addresses"`
	ListenPort  int       `json:"listen_port,omitempty"`
	MTU         int       `json:"mtu,omitempty"`
	Peers       []Peer    `json:"peers"`
	Awg         AwgParams `json:"awg,omitempty"`
	Description string    `json:"description,omitempty"`
	Source      string    `json:"source,omitempty"`

	// PlatformRef/SpecHash/Orphan are platform-egress bookkeeping (ADR-0004).
	// PlatformRef is the control-plane identity ("pline-<lineId>"), SpecHash is
	// the last applied spec fingerprint (skip no-op re-applies), and Orphan
	// means the platform unbound the egress while local policies still use it.
	PlatformRef string `json:"platform_ref,omitempty"`
	SpecHash    string `json:"spec_hash,omitempty"`
	Orphan      bool   `json:"orphan,omitempty"`

	// PublicKey is the local interface public key derived from the private key.
	// It is safe to persist and display; PrivateKey never is.
	PublicKey string `json:"public_key,omitempty"`

	// PrivateKey is write-only (create/update). Never returned or stored.
	PrivateKey string `json:"private_key,omitempty"`

	// GRE endpoints/options (only meaningful for TypeGRE).
	// Local is optional: empty lets the kernel pick the source address.
	// Remote is required and must be an IPv4 address.
	GRELocal  string `json:"gre_local,omitempty"`
	GRERemote string `json:"gre_remote,omitempty"`
	GRETTL    int    `json:"gre_ttl,omitempty"`
	GREMTU    int    `json:"gre_mtu,omitempty"`
	GREKey    int64  `json:"gre_key,omitempty"`
}

// Status is the read-only runtime state shown in the UI.
type Status struct {
	LinkUp        bool  `json:"link_up"`
	LastHandshake int64 `json:"last_handshake,omitempty"`
}

// Ref is a policy that references a tunnel (for structured delete errors).
type Ref struct {
	PolicyID   string `json:"policy_id"`
	PolicyName string `json:"policy_name"`
}

// InUseError blocks deleting a tunnel that is still referenced by policies.
type InUseError struct {
	TunnelID   string
	TunnelName string
	Refs       []Ref
}

func (e *InUseError) Error() string {
	names := make([]string, 0, len(e.Refs))
	for _, r := range e.Refs {
		names = append(names, r.PolicyName)
	}
	return fmt.Sprintf("隧道 %q 仍被策略 %v 引用，不能删除", e.TunnelName, names)
}

func normalizeType(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

func isUserType(t string) bool {
	return t == TypeWireGuard || t == TypeAmneziaWG || t == TypeGRE
}
