package objects

import (
	"errors"
	"fmt"
	"net"
	"net/mail"
	"strings"
	"time"
)

// ---- Common base ----

type Base struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Desc      string    `json:"desc,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (b Base) Validate() error {
	if strings.TrimSpace(b.ID) == "" {
		return errors.New("id is required")
	}
	if strings.TrimSpace(b.Name) == "" {
		return errors.New("name is required")
	}
	if len(b.Name) > 64 {
		return errors.New("name too long (max 64)")
	}
	return nil
}

// ---- Address types ----

const (
	KindSubnet = "subnet"
	KindRange  = "range"
	KindFQDN   = "fqdn"
	KindGeoIP  = "geoip"
)

// Address is a tagged IP/host object. One kind per record.
type Address struct {
	Base
	Kind string `json:"kind"` // subnet | range | fqdn | geoip
	// Kind-specific fields:
	CIDR        string `json:"cidr,omitempty"`
	StartIP     string `json:"start_ip,omitempty"`
	EndIP       string `json:"end_ip,omitempty"`
	Domain      string `json:"domain,omitempty"`
	CountryCode string `json:"country_code,omitempty"`
	// Action: what to do when matched. "proxy" | "direct". Default "proxy".
	Action string `json:"action,omitempty"`
	// Platform=true 表示来自控制平台订阅同步，同步时自动覆盖.
	Platform bool `json:"platform,omitempty"`
}

func (a Address) Validate() error {
	if err := a.Base.Validate(); err != nil {
		return err
	}
	switch a.Kind {
	case KindSubnet:
		if _, _, err := net.ParseCIDR(strings.TrimSpace(a.CIDR)); err != nil {
			return fmt.Errorf("cidr invalid: %w", err)
		}
	case KindRange:
		start := net.ParseIP(strings.TrimSpace(a.StartIP))
		end := net.ParseIP(strings.TrimSpace(a.EndIP))
		if start == nil {
			return errors.New("start_ip invalid")
		}
		if end == nil {
			return errors.New("end_ip invalid")
		}
		if compareIP(start, end) > 0 {
			return errors.New("start_ip must be <= end_ip")
		}
	case KindFQDN:
		d := strings.TrimSpace(a.Domain)
		if d == "" {
			return errors.New("domain required")
		}
		if _, err := mail.ParseAddress("user@" + d); err != nil && !isSimpleFQDN(d) {
			return fmt.Errorf("domain invalid: %s", d)
		}
	case KindGeoIP:
		if len(strings.TrimSpace(a.CountryCode)) != 2 {
			return errors.New("country_code must be 2-letter ISO code")
		}
	default:
		return fmt.Errorf("unknown kind %q", a.Kind)
	}
	return nil
}

func isSimpleFQDN(d string) bool {
	if len(d) > 253 {
		return false
	}
	for _, label := range strings.Split(d, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
	}
	return true
}

func compareIP(a, b net.IP) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return int(a[i]) - int(b[i])
		}
	}
	return len(a) - len(b)
}

// ---- Address Group ----

type AddressGroup struct {
	Base
	MemberIDs []string `json:"member_ids"` // address IDs (not group IDs — no nesting)
	Action    string   `json:"action,omitempty"`
	Platform  bool     `json:"platform,omitempty"`
}

func (g AddressGroup) Validate() error {
	if err := g.Base.Validate(); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, id := range g.MemberIDs {
		if id == "" {
			return errors.New("member_ids has empty entry")
		}
		if seen[id] {
			return fmt.Errorf("duplicate member %s", id)
		}
		seen[id] = true
	}
	return nil
}

// ---- App Entry ----

const (
	AppKindProxy = "proxy"
	AppKindDirect = "direct"
)

// AppEntry groups domains + subnets for a single application.
type AppEntry struct {
	Base
	Kind      string   `json:"kind"`       // proxy | direct
	Category  string   `json:"category"`   // e.g. social | video | gaming | finance
	Domains   []string `json:"domains"`    // FQDNs or domain_suffix patterns
	Subnets   []string `json:"subnets"`    // CIDRs
	Platform  bool     `json:"platform,omitempty"`
}

func (a AppEntry) Validate() error {
	if err := a.Base.Validate(); err != nil {
		return err
	}
	if a.Kind != AppKindProxy && a.Kind != AppKindDirect {
		return fmt.Errorf("kind must be %q or %q", AppKindProxy, AppKindDirect)
	}
	if len(a.Domains) == 0 && len(a.Subnets) == 0 {
		return errors.New("app must have at least one domain or subnet")
	}
	for _, d := range a.Domains {
		d = strings.TrimSpace(d)
		if d == "" {
			return errors.New("domains has empty entry")
		}
		if !isSimpleFQDN(d) {
			return fmt.Errorf("domain %q invalid", d)
		}
	}
	for _, s := range a.Subnets {
		if _, _, err := net.ParseCIDR(strings.TrimSpace(s)); err != nil {
			return fmt.Errorf("subnet %q invalid: %w", s, err)
		}
	}
	return nil
}

// ---- Serialization envelope (single file holds all three types) ----

type fileEnvelope struct {
	Version  int            `json:"version"`
	Addresses []Address      `json:"addresses"`
	Groups   []AddressGroup `json:"groups"`
	Apps     []AppEntry    `json:"apps"`
}
