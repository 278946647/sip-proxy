package api

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/278946647/sip-proxy/gfc-client/internal/policyrouting"
)

// overviewUserPolicy is one read-only row of the unified policy chain.
type overviewUserPolicy struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Enabled     bool   `json:"enabled"`
	Rank        int    `json:"rank"`
	Action      string `json:"action"`
	SrcGroup    string `json:"src_group,omitempty"`
	DstGroup    string `json:"dst_group,omitempty"`
	DomainGroup string `json:"domain_group,omitempty"`
	App         string `json:"app,omitempty"`
	Status      string `json:"status,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

type overviewFirewallPolicy struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Enabled  bool     `json:"enabled"`
	Rank     int      `json:"rank"`
	Action   string   `json:"action"`
	NAT      string   `json:"nat,omitempty"`
	SrcZones []string `json:"src_zones,omitempty"`
	DstZones []string `json:"dst_zones,omitempty"`
	SrcCIDRs []string `json:"src_cidrs,omitempty"`
	DstCIDRs []string `json:"dst_cidrs,omitempty"`
	Services []string `json:"services,omitempty"`
	Comment  string   `json:"comment,omitempty"`
}

// getPolicyOverview aggregates every policy layer into one read-only view.
// It never writes to the dataplane.
func (s *Server) getPolicyOverview(c *gin.Context) {
	svc := s.policyRouting()
	sysRules, err := svc.SystemRules()
	if err != nil {
		s.fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	groups, err := svc.GetGroups()
	if err != nil {
		s.fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	policies, err := svc.GetPolicies()
	if err != nil {
		s.fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	apps, err := svc.GetApps()
	if err != nil {
		s.fail(c, http.StatusInternalServerError, err.Error())
		return
	}

	groupNames := make(map[string]string, len(groups))
	for _, g := range groups {
		groupNames[g.ID] = g.Name
	}
	appNames := make(map[string]string, len(apps))
	for _, a := range apps {
		appNames[a.ID] = a.Name
	}

	// Safety rail: only the immutable safety layer of the system rules.
	safety := make([]policyrouting.SystemRule, 0, len(sysRules.DefaultRules))
	for _, r := range sysRules.DefaultRules {
		if r.Layer == policyrouting.LayerSafety {
			safety = append(safety, r)
		}
	}

	user := make([]overviewUserPolicy, 0, len(policies))
	for _, p := range policies {
		user = append(user, overviewUserPolicy{
			ID:          p.ID,
			Name:        p.Name,
			Enabled:     p.Enabled,
			Rank:        p.Rank,
			Action:      p.Action,
			SrcGroup:    groupNames[p.MatchSrcGroupID],
			DstGroup:    groupNames[p.MatchDstGroupID],
			DomainGroup: groupNames[p.MatchDomainGroupID],
			App:         appNames[p.MatchAppID],
			Status:      p.Status,
			Reason:      p.Reason,
		})
	}

	fwDoc := s.network.LoadFW()
	firewall := make([]overviewFirewallPolicy, 0, len(fwDoc.Policies))
	for _, p := range fwDoc.Policies {
		firewall = append(firewall, overviewFirewallPolicy{
			ID:       p.ID,
			Name:     p.Name,
			Enabled:  p.Enabled,
			Rank:     p.Rank,
			Action:   p.Action,
			NAT:      p.NAT,
			SrcZones: p.SrcZones,
			DstZones: p.DstZones,
			SrcCIDRs: p.SrcCIDRs,
			DstCIDRs: p.DstCIDRs,
			Services: p.Services,
			Comment:  p.Comment,
		})
	}

	dnsLists := map[string]any{}
	if stats := s.dns.Stats(); stats != nil {
		if lists, ok := stats["lists"].(map[string]any); ok {
			dnsLists = lists
		}
	}
	dnsCount := func(key string) int {
		if row, ok := dnsLists[key].(map[string]any); ok {
			if n, ok := row["count"].(int); ok {
				return n
			}
		}
		return 0
	}

	s.ok(c, gin.H{
		"safety":       safety,
		"system_rules": sysRules.DefaultRules,
		"user_policy":  user,
		"firewall":     firewall,
		"dataplane":    svc.Dataplane(),
		"system": gin.H{
			"default_action":    sysRules.DefaultAction,
			"proxy_mode":        sysRules.ProxyMode,
			"routing_mode":      sysRules.RoutingMode,
			"mark_path":         sysRules.MarkPath,
			"dataplane_applied": sysRules.DataplaneApplied,
			"dataplane_note":    sysRules.DataplaneNote,
		},
		"dns": gin.H{
			"domestic":      dnsCount("china"),
			"international": dnsCount("global"),
			"block":         dnsCount("block"),
		},
		"meta": gin.H{
			"generated_at": time.Now().UTC().Format(time.RFC3339),
			"readonly":     true,
		},
	})
}
