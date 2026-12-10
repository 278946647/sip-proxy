package policyrouting

import (
	"fmt"
	"strings"
)

const (
	KindSrcCIDR = "src_cidr"
	KindDstCIDR = "dst_cidr"
	KindDomain  = "domain"
	// KindGeoIP is a destination group whose Members are ISO 3166-1 alpha-2
	// country codes (e.g. "jp"). At apply time each code is expanded into
	// merged IPv4 CIDRs from the local geoip text cache and written to the
	// usr_dst_* nft set, so it behaves exactly like a dst_cidr group.
	KindGeoIP = "geoip"

	ActionDirect = "direct"
	ActionProxy  = "proxy"
	// ActionTunnel sends matched traffic through a user tunnel (custom PBR).
	// The tunnel mark is resolved from internal/tunnels at apply time.
	ActionTunnel = "tunnel"

	// DefaultAction* control what happens to traffic that passes the safety
	// rails and matches no user policy. Persisted in settings.json.
	DefaultActionSystem = "system" // keep gfc-routing.sh system default (split/global)
	DefaultActionDirect = "direct" // reverse mode: default direct, only proxy policies tunnel
	DefaultActionProxy  = "proxy"  // default proxy everything not matched by a policy

	StatusActive   = "active"
	StatusShadowed = "shadowed"
	StatusBlocked  = "blocked_by_safety"

	LayerSafety = "safety_rail"
	LayerUser   = "user_override"
	LayerSystem = "system_default"

	DirName      = "policy-routing"
	GroupsFile   = "groups.json"
	PoliciesFile = "policies.json"
	SettingsFile = "settings.json"
	ObjectsFile  = "objects.json"
	AppsFile     = "apps.json"
	SetPrefixSrc = "usr_src_"
	SetPrefixDst = "usr_dst_"
	SetPrefixDom = "usr_dom_"

	DangerSrcOnly    = "该源访问任意目的将强制 %s，可能影响该主机全部上网路径。"
	DangerOverride   = "此规则将覆盖系统默认分流（例如国内走代理或国际走直连）。"
	DataplanePending = "nft usr_* overlay 尚未应用到数据面（存盘成功，或上次 apply 失败）。"
)

// ObjectType* are the unified address-object kinds. "country" replaces the
// legacy geoip address: a group containing a country object is expanded into
// merged CIDRs from the local geoip cache at apply time.
const (
	ObjectTypeSubnet  = "subnet"
	ObjectTypeRange   = "range"
	ObjectTypeFQDN    = "fqdn"
	ObjectTypeCountry = "country"
)

// Object is a single address/domain/country record. Groups reference objects
// by ID via Group.MemberIDs; the legacy inline Group.Members list is kept for
// backward compatibility with groups imported before the object library merge.
type Object struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	// Value holds the payload for the type:
	//   subnet  → CIDR (e.g. 10.0.0.0/24)
	//   range   → start-end (e.g. 10.0.0.1-10.0.0.9)
	//   fqdn    → domain (e.g. example.com / *.example.com)
	//   country → ISO 3166-1 alpha-2 code (e.g. jp)
	Value       string `json:"value"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source,omitempty"`
	RefCount    int    `json:"ref_count"`
}

type objectsFile struct {
	Objects []Object `json:"objects"`
}

type Group struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	// MemberIDs references Objects in objects.json. UI-created groups only use
	// MemberIDs; Members remains for legacy inline values (read-only in UI).
	MemberIDs   []string `json:"member_ids,omitempty"`
	Members     []string `json:"members"`
	Description string   `json:"description,omitempty"`
	RefCount    int      `json:"ref_count"`
	// Source marks where the group came from: "" / "manual" (user-created) or
	// "legacy_import" (mirrored from objects.json at startup). Empty is treated
	// as manual. Import logic only ever writes groups with Source=legacy_import.
	Source   string `json:"source,omitempty"`
	LegacyID string `json:"legacy_id,omitempty"`
}

type Policy struct {
	ID                 string `json:"id"`
	Enabled            bool   `json:"enabled"`
	Name               string `json:"name"`
	Rank               int    `json:"rank"`
	MatchSrcGroupID    string `json:"match_src_group_id,omitempty"`
	MatchDstGroupID    string `json:"match_dst_group_id,omitempty"`
	MatchDomainGroupID string `json:"match_domain_group_id,omitempty"`
	// MatchAppID matches a local application library entry (domains + subnets).
	// It is mutually exclusive with MatchDstGroupID / MatchDomainGroupID.
	MatchAppID      string   `json:"match_app_id,omitempty"`
	Action          string   `json:"action"`
	TunnelID        string   `json:"tunnel_id,omitempty"`
	OverridesSystem bool     `json:"overrides_system"`
	DangerAck       bool     `json:"danger_ack"`
	Notes           string   `json:"notes,omitempty"`
	Status          string   `json:"status,omitempty"`
	Reason          string   `json:"reason,omitempty"`
	DangerTexts     []string `json:"danger_texts,omitempty"`
}

type groupsFile struct {
	Groups []Group `json:"groups"`
}

type policiesFile struct {
	Policies []Policy `json:"policies"`
}

// Settings holds the persisted default direction applied at the tail of the
// user overlay chains. It is independent of split/global routing mode.
type Settings struct {
	DefaultAction string `json:"default_action"`
}

// NormalizeDefaultAction maps arbitrary input to a supported value, defaulting
// to "system" so existing installs keep their current behaviour.
func NormalizeDefaultAction(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case DefaultActionDirect:
		return DefaultActionDirect
	case DefaultActionProxy:
		return DefaultActionProxy
	default:
		return DefaultActionSystem
	}
}

type Env struct {
	ProxyMode       string
	RoutingMode     string
	DefaultAction   string
	LANCIDR         string
	CustomerHosts   []string
	TransparentDual bool
	LearnedCE       string
	Mark            string
	Table           string
	Tun             string
}

func DefaultEnv() Env {
	return Env{
		ProxyMode:   "gateway",
		RoutingMode: "split",
		Mark:        "0x2023",
		Table:       "2022",
		Tun:         "gfctun",
	}
}

type Snapshot struct {
	BypassIP      []string
	TOCN          []string
	ExtConst      []string
	Ext           []string
	RFC1918       []string
	IPRules       string
	Table2022     string
	Source        string
	BypassCount   int
	TOCNCount     int
	ExtConstCount int
	ExtCount      int
}

type ProbeRequest struct {
	ProbeSrc    string   `json:"probe_src"`
	ProbeDst    string   `json:"probe_dst"`
	ProbeDomain string   `json:"probe_domain"`
	ResolvedIPs []string `json:"resolved_ips,omitempty"`
}

type ProbeHop struct {
	Layer      string `json:"layer"`
	ID         string `json:"id,omitempty"`
	Name       string `json:"name,omitempty"`
	Action     string `json:"action,omitempty"`
	TunnelID   string `json:"tunnel_id,omitempty"`
	TunnelName string `json:"tunnel_name,omitempty"`
	Matched    bool   `json:"matched"`
	Reason     string `json:"reason"`
}

// TunnelRef names a policy that references a tunnel.
type TunnelRef struct {
	PolicyID   string `json:"policy_id"`
	PolicyName string `json:"policy_name"`
}

type ProbeResult struct {
	IngressEligible bool       `json:"ingress_eligible"`
	IngressReason   string     `json:"ingress_reason"`
	ProxyMode       string     `json:"proxy_mode"`
	ResolvedIPs     []string   `json:"resolved_ips,omitempty"`
	DomainSets      []string   `json:"usr_dom_sets,omitempty"`
	ResolveSource   string     `json:"resolve_source,omitempty"`
	Chain           []ProbeHop `json:"chain"`
	WinnerID        string     `json:"winner_id"`
	WinnerLayer     string     `json:"winner_layer"`
	WinnerName      string     `json:"winner_name,omitempty"`
	Action          string     `json:"action"`
	Reason          string     `json:"reason"`
	DataplaneNote   string     `json:"dataplane_note,omitempty"`
}

type ApplyInput struct {
	Groups   []Group  `json:"groups"`
	Policies []Policy `json:"policies"`
}

type ApplyResult struct {
	Groups           []Group   `json:"groups"`
	Policies         []Policy  `json:"policies"`
	DataplaneApplied bool      `json:"dataplane_applied"`
	DataplaneNote    string    `json:"dataplane_note"`
	DomainMap        DomainMap `json:"domain_map"`
}

type SystemRule struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Action        string `json:"action"`
	Layer         string `json:"layer"`
	CoveredBy     string `json:"covered_by,omitempty"`
	CoveredByName string `json:"covered_by_name,omitempty"`
}

type SetView struct {
	Name     string   `json:"name"`
	Count    int      `json:"count"`
	Sample   []string `json:"sample"`
	Writable string   `json:"writable"`
}

type SystemRules struct {
	ProxyMode         string             `json:"proxy_mode"`
	RoutingMode       string             `json:"routing_mode"`
	DefaultAction     string             `json:"default_action"`
	MarkPath          string             `json:"mark_path"`
	SafetyRailHealth  map[string]any     `json:"safety_rail_health"`
	Sets              map[string]SetView `json:"sets"`
	CustomerHostsHint string             `json:"customer_hosts_hint"`
	DefaultRules      []SystemRule       `json:"default_rules"`
	UserOverrides     []Policy           `json:"user_overrides"`
	IPRules           string             `json:"ip_rules"`
	Table2022         string             `json:"table_2022"`
	DataplaneApplied  bool               `json:"dataplane_applied"`
	DataplaneNote     string             `json:"dataplane_note"`
	SnapshotSource    string             `json:"snapshot_source"`
	DomainMap         DomainMap          `json:"domain_map"`
}

type Effective struct {
	Groups           []Group   `json:"groups"`
	Policies         []Policy  `json:"policies"`
	ProxyMode        string    `json:"proxy_mode"`
	MarkPath         string    `json:"mark_path"`
	DataplaneApplied bool      `json:"dataplane_applied"`
	DataplaneNote    string    `json:"dataplane_note"`
	DomainMap        DomainMap `json:"domain_map"`
}

// GroupInUseRef describes a single policy that references a group, and which
// match field the group occupies.
type GroupInUseRef struct {
	PolicyID   string `json:"policy_id"`
	PolicyName string `json:"policy_name"`
	MatchField string `json:"match_field"` // src | dst | domain
}

// GroupInUseError is returned when an attempt is made to delete (or orphan) a
// group that is still referenced by one or more policies. The API layer maps
// it to a structured response so the UI can list the blocking policies.
type GroupInUseError struct {
	GroupID   string
	GroupName string
	Refs      []GroupInUseRef
}

func (e *GroupInUseError) Error() string {
	names := make([]string, 0, len(e.Refs))
	for _, r := range e.Refs {
		names = append(names, r.PolicyName)
	}
	return fmt.Sprintf("组 %q 仍被策略 %v 引用，不能删除", e.GroupName, names)
}

// ObjectInUseRef describes a group that references an object.
type ObjectInUseRef struct {
	GroupID   string `json:"group_id"`
	GroupName string `json:"group_name"`
}

// ObjectInUseError blocks deleting an object that is still a member of one or
// more groups; the API maps it to a structured references list.
type ObjectInUseError struct {
	ObjectID   string
	ObjectName string
	Refs       []ObjectInUseRef
}

// App is a local application library entry (e.g. Netflix, TikTok). Policies
// match it as "destination IP ∈ subnets OR domain ∈ domains".
type App struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Category    string   `json:"category,omitempty"`
	Description string   `json:"description,omitempty"`
	Domains     []string `json:"domains,omitempty"`
	Subnets     []string `json:"subnets,omitempty"`
	Source      string   `json:"source,omitempty"`
	RefCount    int      `json:"ref_count"`
}

type appsFile struct {
	Apps []App `json:"apps"`
}

// AppInUseRef names a policy that references an application.
type AppInUseRef struct {
	PolicyID   string `json:"policy_id"`
	PolicyName string `json:"policy_name"`
}

// AppInUseError blocks deleting an application still referenced by policies.
type AppInUseError struct {
	AppID   string
	AppName string
	Refs    []AppInUseRef
}

func (e *AppInUseError) Error() string {
	names := make([]string, 0, len(e.Refs))
	for _, r := range e.Refs {
		names = append(names, r.PolicyName)
	}
	return fmt.Sprintf("应用 %q 仍被策略 %v 引用，不能删除", e.AppName, names)
}

func (e *ObjectInUseError) Error() string {
	names := make([]string, 0, len(e.Refs))
	for _, r := range e.Refs {
		names = append(names, r.GroupName)
	}
	return fmt.Sprintf("对象 %q 仍被组 %v 引用，不能删除", e.ObjectName, names)
}
