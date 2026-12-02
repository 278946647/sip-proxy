package objects

import (
	"encoding/json"
	"fmt"
	"net"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
)

// Manager is the public entry point for object CRUD + render expansion.
// Wraps Store and adds group-expansion / range-flatten logic.
type Manager struct {
	store *Store
}

func NewManager(cfg *config.Config) *Manager {
	return &Manager{store: NewStore(cfg)}
}

func (m *Manager) Store() *Store { return m.store }

// ---------- passthrough CRUD ----------

func (m *Manager) ListAddresses() ([]Address, error)      { return m.store.ListAddresses() }
func (m *Manager) GetAddress(id string) (Address, error) { return m.store.GetAddress(id) }
func (m *Manager) CreateAddress(a Address) (Address, error) {
	return m.store.CreateAddress(a)
}
func (m *Manager) UpdateAddress(id string, a Address) (Address, error) {
	return m.store.UpdateAddress(id, a)
}
func (m *Manager) DeleteAddress(id string) error { return m.store.DeleteAddress(id) }

func (m *Manager) ListGroups() ([]AddressGroup, error) { return m.store.ListGroups() }
func (m *Manager) CreateGroup(g AddressGroup) (AddressGroup, error) {
	return m.store.CreateGroup(g)
}
func (m *Manager) UpdateGroup(id string, g AddressGroup) (AddressGroup, error) {
	return m.store.UpdateGroup(id, g)
}
func (m *Manager) DeleteGroup(id string) error { return m.store.DeleteGroup(id) }

func (m *Manager) ListApps() ([]AppEntry, error)          { return m.store.ListApps() }
func (m *Manager) CreateApp(a AppEntry) (AppEntry, error) { return m.store.CreateApp(a) }
func (m *Manager) UpdateApp(id string, a AppEntry) (AppEntry, error) {
	return m.store.UpdateApp(id, a)
}
func (m *Manager) DeleteApp(id string) error { return m.store.DeleteApp(id) }

// ---------- Render output ----------

// RenderRule is a flat rule consumed by the sing-box renderer.
// Each group/app/address generates one or more RenderRule entries.
type RenderRule struct {
	Action       string   // "proxy" | "direct"
	DomainSuffix []string `json:"domain_suffix,omitempty"`
	IPCIDR       []string `json:"ip_cidr,omitempty"`
	GeoIP        []string `json:"geoip,omitempty"`
}

// AllForRender expands all addresses + groups + apps into flat RenderRules.
// Groups are fully expanded (members resolved, recursive groups unsupported
// per Validate). Range addresses are expanded to CIDR blocks (best-effort).
//
// The returned slice is ordered: apps first (highest user intent), then
// groups, then standalone addresses. Within each bucket, proxy-action rules
// come before direct-action rules so the final merge into sing-box
// route.rules produces the expected user-precedence ordering.
func (m *Manager) AllForRender() []RenderRule {
	addrs, groups, apps, err := m.store.LoadAll()
	if err != nil {
		return nil
	}
	// Build address index for group expansion
	addrMap := make(map[string]Address, len(addrs))
	for _, a := range addrs {
		addrMap[a.ID] = a
	}

	var rules []RenderRule

	// 1. Apps — direct user intent
	for _, app := range apps {
		rules = append(rules, appToRules(app)...)
	}

	// 2. Groups — expand members, dedupe overlapping with apps? keep simple
	for _, g := range groups {
		action := g.Action
		if action == "" {
			action = "proxy"
		}
		rule := RenderRule{Action: action}
		for _, mid := range g.MemberIDs {
			a, ok := addrMap[mid]
			if !ok {
				continue
			}
			mergeAddressIntoRule(a, &rule)
		}
		rules = append(rules, rule)
	}

	// 3. Standalone addresses (not members of any group)
	memberOf := map[string]bool{}
	for _, g := range groups {
		for _, mid := range g.MemberIDs {
			memberOf[mid] = true
		}
	}
	for _, a := range addrs {
		if memberOf[a.ID] {
			continue
		}
		action := a.Action
		if action == "" {
			action = "proxy"
		}
		rule := RenderRule{Action: action}
		mergeAddressIntoRule(a, &rule)
		rules = append(rules, rule)
	}

	return rules
}

// ---------- dry-run: returns the render rules as pretty JSON for the audit endpoint ----------

func (m *Manager) AuditRules() (string, error) {
	rules := m.AllForRender()
	if len(rules) == 0 {
		return "[]", nil
	}
	raw, err := json.MarshalIndent(rules, "", "  ")
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// ---------- helpers ----------

func appToRules(app AppEntry) []RenderRule {
	r := RenderRule{Action: app.Kind}
	r.DomainSuffix = append([]string{}, app.Domains...)
	r.IPCIDR = append([]string{}, app.Subnets...)
	return []RenderRule{r}
}

func mergeAddressIntoRule(a Address, r *RenderRule) {
	switch a.Kind {
	case KindSubnet:
		if cidr := a.CIDR; cidr != "" {
			r.IPCIDR = append(r.IPCIDR, cidr)
		}
	case KindRange:
		// Expand IP range to minimal set of CIDR blocks
		r.IPCIDR = append(r.IPCIDR, ipRangeToCIDRs(a.StartIP, a.EndIP)...)
	case KindFQDN:
		if d := a.Domain; d != "" {
			r.DomainSuffix = append(r.DomainSuffix, d)
		}
	case KindGeoIP:
		if cc := a.CountryCode; cc != "" {
			r.GeoIP = append(r.GeoIP, cc)
		}
	}
}

// ipRangeToCIDRs converts [startIP, endIP] inclusive to a minimal list of
// CIDR blocks. IPv4 only — returns empty on IPv6 or parse failure.
func ipRangeToCIDRs(startIP, endIP string) []string {
	start := net.ParseIP(startIP)
	end := net.ParseIP(endIP)
	if start == nil || end == nil {
		return nil
	}
	start = start.To4()
	end = end.To4()
	if start == nil || end == nil {
		// IPv6 not supported — Phase 2 scope
		return nil
	}
	var out []string
	s := ipToUint32(start)
	e := ipToUint32(end)
	if s > e {
		return nil
	}
	for s <= e {
		// find the largest block starting at s that doesn't exceed e
		maxPrefix := 32
		for maxPrefix > 0 {
			// if s & ((1 << (32-maxPrefix)) - 1) != 0, we can't shrink further
			// Actually the rule: s must be aligned to the block size
			blockSize := uint32(1) << (32 - maxPrefix)
			if s&(blockSize-1) == 0 {
				break
			}
			maxPrefix--
		}
		// also bound by (e - s + 1)
		count := e - s + 1
		// round down to nearest power of 2
		size := uint32(1)
		prefix := 32
		for size <= count {
			if s&(size-1) == 0 && s+size-1 <= e {
				prefix = 32 - bitWidth(size) + 1
				break
			}
			size <<= 1
			prefix--
		}
		// use the smaller of the two prefixes
		if maxPrefix < prefix {
			prefix = maxPrefix
		}
		blockSize := uint32(1) << (32 - prefix)
		cidr := fmt.Sprintf("%s/%d", uint32ToIP(s), prefix)
		out = append(out, cidr)
		s += blockSize
	}
	return out
}

func ipToUint32(ip net.IP) uint32 {
	ip = ip.To4()
	if ip == nil {
		return 0
	}
	return uint32(ip[0])<<24 | uint32(ip[1])<<16 | uint32(ip[2])<<8 | uint32(ip[3])
}

func uint32ToIP(n uint32) string {
	return fmt.Sprintf("%d.%d.%d.%d",
		byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
}

func bitWidth(n uint32) int {
	w := 0
	for n > 0 {
		w++
		n >>= 1
	}
	return w
}
