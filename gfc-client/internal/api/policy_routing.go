package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/278946647/sip-proxy/gfc-client/internal/policyrouting"
	"github.com/278946647/sip-proxy/gfc-client/internal/proxymode"
	"github.com/278946647/sip-proxy/gfc-client/internal/render/singbox"
)

func (s *Server) policyRoutingEnv() policyrouting.Env {
	env := policyrouting.DefaultEnv()
	pm := s.proxyMode.Status()
	env.ProxyMode = pm.Mode
	if env.ProxyMode == "" {
		env.ProxyMode = proxymode.NormalizeMode(s.cfg.ProxyMode)
	}
	env.CustomerHosts = pm.CustomerHosts
	env.LANCIDR = pm.LANCIDR
	if env.LANCIDR == "" {
		env.LANCIDR = s.lanCIDR()
	}
	env.RoutingMode = singbox.NewRenderer(s.cfg).RoutingMode()
	env.TransparentDual = strings.EqualFold(pm.TransparentState, "dual") && strings.TrimSpace(pm.LearnedCE) != ""
	env.LearnedCE = pm.LearnedCE
	return env
}

func (s *Server) policyRouting() *policyrouting.Service {
	svc := policyrouting.NewService(s.cfg, s.policyRoutingEnv)
	if s.tunnels != nil {
		svc.SetTunnelResolver(s.tunnels.Resolve)
	}
	return svc
}

// applyPolicyRoutingFromStore reconciles the live nft dataplane to whatever is
// currently saved on disk. It runs automatically after every policy-routing
// mutation so deletions/edits take effect immediately instead of requiring a
// manual "应用到数据面" click (B-5). Apply failures are best-effort: the save
// already succeeded, so the apply outcome is surfaced in the response rather
// than failing the request.
func (s *Server) applyPolicyRoutingFromStore() gin.H {
	if s.tunnels != nil {
		_ = s.tunnels.ApplyAll()
	}
	res, err := s.policyRouting().Apply(policyrouting.ApplyInput{})
	out := gin.H{"applied": false, "note": res.DataplaneNote}
	if res.DataplaneApplied {
		out["applied"] = true
	}
	if err != nil {
		out["error"] = err.Error()
	}
	return out
}

// applyFirewall re-renders and re-applies the unified firewall table. Used
// after an object is created/edited/deleted so any firewall policy that
// inlines that object's CIDRs picks up the change (B-3: 编辑对象需重应用).
func (s *Server) applyFirewall() gin.H {
	out := gin.H{"applied": false}
	if s.network == nil {
		return out
	}
	reload, err := s.network.ApplyFirewallPolicies()
	out["reload"] = reload
	if err == nil {
		out["applied"] = true
	} else {
		out["error"] = err.Error()
	}
	return out
}

// firewallRefsToObject returns the names of firewall policies that reference
// the given object ID in their src_objects / dst_objects. Used to block
// deleting an object that is still inlined into an active firewall rule (B-3).
func (s *Server) firewallRefsToObject(id string) []string {
	if s.network == nil {
		return nil
	}
	var names []string
	for _, p := range s.network.LoadFW().Policies {
		for _, oid := range p.SrcObjects {
			if oid == id {
				names = append(names, p.Name)
				break
			}
		}
		for _, oid := range p.DstObjects {
			if oid == id {
				names = append(names, p.Name)
				break
			}
		}
	}
	return names
}

// failLuCI returns HTTP 200 with ok=false so BusyBox wget (used by luci-app-gfc)
// can read the JSON error. wget -qO- on HTTP 4xx exits 8 with empty stdout
// ("wget exit 8") and hides the real message.
func (s *Server) failLuCI(c *gin.Context, msg string) {
	c.JSON(http.StatusOK, gin.H{"ok": false, "error": gin.H{"message": msg}})
}

// failPolicyRouting maps a service error to the LuCI-friendly 200/ok:false
// envelope. GroupInUseError carries a structured references list so the UI can
// show which policies block the deletion.
func (s *Server) failPolicyRouting(c *gin.Context, err error) {
	var groupInUse *policyrouting.GroupInUseError
	if errors.As(err, &groupInUse) {
		c.JSON(http.StatusOK, gin.H{
			"ok": false,
			"error": gin.H{
				"message":    groupInUse.Error(),
				"references": groupInUse.Refs,
			},
		})
		return
	}
	var objInUse *policyrouting.ObjectInUseError
	if errors.As(err, &objInUse) {
		c.JSON(http.StatusOK, gin.H{
			"ok": false,
			"error": gin.H{
				"message":    objInUse.Error(),
				"references": objInUse.Refs,
			},
		})
		return
	}
	var appInUse *policyrouting.AppInUseError
	if errors.As(err, &appInUse) {
		c.JSON(http.StatusOK, gin.H{
			"ok": false,
			"error": gin.H{
				"message":    appInUse.Error(),
				"references": appInUse.Refs,
			},
		})
		return
	}
	s.failLuCI(c, err.Error())
}

// ---- unified object library ----

func (s *Server) getPolicyRoutingObjects(c *gin.Context) {
	objs, err := s.policyRouting().GetObjects()
	if err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	s.ok(c, gin.H{"objects": objs})
}

func (s *Server) postPolicyRoutingObjects(c *gin.Context) {
	var body policyrouting.Object
	if err := c.BindJSON(&body); err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	obj, err := s.policyRouting().CreateObject(body)
	if err != nil {
		s.failPolicyRouting(c, err)
		return
	}
	s.ok(c, gin.H{"object": obj, "apply": s.applyPolicyRoutingFromStore(), "fw_reload": s.applyFirewall()})
}

func (s *Server) putPolicyRoutingObject(c *gin.Context) {
	var body policyrouting.Object
	if err := c.BindJSON(&body); err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	obj, err := s.policyRouting().UpdateObject(c.Param("id"), body)
	if err != nil {
		s.failPolicyRouting(c, err)
		return
	}
	s.ok(c, gin.H{"object": obj, "apply": s.applyPolicyRoutingFromStore(), "fw_reload": s.applyFirewall()})
}

func (s *Server) deletePolicyRoutingObject(c *gin.Context) {
	id := c.Param("id")
	// B-3: block deletion if a firewall policy still inlines this object.
	if refs := s.firewallRefsToObject(id); len(refs) > 0 {
		s.failLuCI(c, "对象被防火墙策略 "+strings.Join(refs, "、")+" 引用，无法删除（请先从防火墙策略中移除该对象）")
		return
	}
	if err := s.policyRouting().DeleteObject(id); err != nil {
		s.failPolicyRouting(c, err)
		return
	}
	s.ok(c, gin.H{"ok": true, "apply": s.applyPolicyRoutingFromStore(), "fw_reload": s.applyFirewall()})
}

// ---- local application library ----

func (s *Server) getPolicyRoutingApps(c *gin.Context) {
	apps, err := s.policyRouting().GetApps()
	if err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	s.ok(c, gin.H{"apps": apps})
}

func (s *Server) postPolicyRoutingApp(c *gin.Context) {
	var body policyrouting.App
	if err := c.BindJSON(&body); err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	app, err := s.policyRouting().CreateApp(body)
	if err != nil {
		s.failPolicyRouting(c, err)
		return
	}
	s.ok(c, gin.H{"app": app, "apply": s.applyPolicyRoutingFromStore()})
}

func (s *Server) putPolicyRoutingApp(c *gin.Context) {
	var body policyrouting.App
	if err := c.BindJSON(&body); err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	app, err := s.policyRouting().UpdateApp(c.Param("id"), body)
	if err != nil {
		s.failPolicyRouting(c, err)
		return
	}
	s.ok(c, gin.H{"app": app, "apply": s.applyPolicyRoutingFromStore()})
}

func (s *Server) deletePolicyRoutingApp(c *gin.Context) {
	if err := s.policyRouting().DeleteApp(c.Param("id")); err != nil {
		s.failPolicyRouting(c, err)
		return
	}
	s.ok(c, gin.H{"ok": true, "apply": s.applyPolicyRoutingFromStore()})
}

func (s *Server) getPolicyRoutingGroups(c *gin.Context) {
	groups, err := s.policyRouting().GetGroups()
	if err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	s.ok(c, gin.H{"groups": groups})
}

func (s *Server) putPolicyRoutingGroups(c *gin.Context) {
	var body struct {
		Groups []policyrouting.Group `json:"groups"`
	}
	if err := c.BindJSON(&body); err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	groups, err := s.policyRouting().PutGroups(body.Groups)
	if err != nil {
		s.failPolicyRouting(c, err)
		return
	}
	s.ok(c, gin.H{"groups": groups, "apply": s.applyPolicyRoutingFromStore()})
}

func (s *Server) getPolicyRoutingPolicies(c *gin.Context) {
	policies, err := s.policyRouting().GetPolicies()
	if err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	s.ok(c, gin.H{"policies": policies})
}

func (s *Server) putPolicyRoutingPolicies(c *gin.Context) {
	var body struct {
		Policies []policyrouting.Policy `json:"policies"`
	}
	if err := c.BindJSON(&body); err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	policies, err := s.policyRouting().PutPolicies(body.Policies)
	if err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	s.ok(c, gin.H{"policies": policies, "apply": s.applyPolicyRoutingFromStore()})
}

func (s *Server) postPolicyRoutingApply(c *gin.Context) {
	var body policyrouting.ApplyInput
	_ = c.ShouldBindJSON(&body)
	// Make sure every enabled user tunnel has its fwmark rule/route before the
	// overlay starts setting those marks.
	if err := s.tunnels.ApplyAll(); err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	res, err := s.policyRouting().Apply(body)
	if err != nil {
		s.failPolicyRouting(c, err)
		return
	}
	s.ok(c, res)
}

func (s *Server) postPolicyRoutingProbe(c *gin.Context) {
	var body policyrouting.ProbeRequest
	if err := c.BindJSON(&body); err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	res, err := s.policyRouting().Probe(body)
	if err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	s.ok(c, res)
}

func (s *Server) getPolicyRoutingSystemRules(c *gin.Context) {
	res, err := s.policyRouting().SystemRules()
	if err != nil {
		s.fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.ok(c, res)
}

// getPolicyRoutingDataplane returns the live nft tables / ip rules / routes as
// a read-only snapshot for the overview details and the nftables viewer.
func (s *Server) getPolicyRoutingDataplane(c *gin.Context) {
	s.ok(c, s.policyRouting().Dataplane())
}

// getPolicyRoutingSettings returns the persisted default direction.
func (s *Server) getPolicyRoutingSettings(c *gin.Context) {
	s.ok(c, s.policyRouting().GetSettings())
}

// putPolicyRoutingSettings persists the default direction. The caller must run
// POST /policy-routing/apply afterwards to push the tail rule to nft.
func (s *Server) putPolicyRoutingSettings(c *gin.Context) {
	var body policyrouting.Settings
	if err := c.BindJSON(&body); err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	if err := s.policyRouting().PutSettings(body); err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	s.applyPolicyRoutingFromStore()
	s.ok(c, s.policyRouting().GetSettings())
}

func (s *Server) getPolicyRoutingEffective(c *gin.Context) {
	res, err := s.policyRouting().Effective()
	if err != nil {
		s.fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.ok(c, res)
}

func (s *Server) getPolicyRoutingDomainMap(c *gin.Context) {
	s.ok(c, s.policyRouting().DomainMapView())
}

// getPolicyRoutingGeoIP lists cached per-country CIDR sources.
func (s *Server) getPolicyRoutingGeoIP(c *gin.Context) {
	base := policyrouting.GeoIPDir(s.cfg)
	s.ok(c, gin.H{"countries": policyrouting.GeoIPIndex(s.cfg), "dir": base})
}

// postPolicyRoutingGeoIPSync downloads/refreshes country CIDR lists. An empty
// countries list syncs every country referenced by a geoip group.
func (s *Server) postPolicyRoutingGeoIPSync(c *gin.Context) {
	var body struct {
		Countries []string `json:"countries"`
	}
	_ = c.ShouldBindJSON(&body)

	countries := body.Countries
	if len(countries) == 0 {
		groups, err := s.policyRouting().GetGroups()
		if err != nil {
			s.failLuCI(c, err.Error())
			return
		}
		for _, g := range groups {
			if g.Kind == policyrouting.KindGeoIP {
				countries = append(countries, g.Members...)
			}
		}
		if len(countries) == 0 {
			s.failLuCI(c, "没有可同步的国家：请先在组中创建 geoip 组，或显式指定 countries")
			return
		}
	}
	updated, errs := policyrouting.SyncCountries(s.cfg, countries)
	s.ok(c, gin.H{
		"updated":   updated,
		"errors":    errs,
		"countries": policyrouting.GeoIPIndex(s.cfg),
	})
}
