package api

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/278946647/sip-proxy/gfc-client/internal/tunnels"
)

func (s *Server) getPolicyRoutingTunnels(c *gin.Context) {
	list, err := s.tunnels.List()
	if err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	s.ok(c, gin.H{"tunnels": list})
}

func (s *Server) postPolicyRoutingTunnels(c *gin.Context) {
	var body tunnels.Tunnel
	if err := c.BindJSON(&body); err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	view, err := s.tunnels.Create(body)
	if err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	s.ok(c, gin.H{"tunnel": view})
}

func (s *Server) putPolicyRoutingTunnel(c *gin.Context) {
	var body tunnels.Tunnel
	if err := c.BindJSON(&body); err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	view, err := s.tunnels.Update(c.Param("id"), body)
	if err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	s.ok(c, gin.H{"tunnel": view})
}

func (s *Server) deletePolicyRoutingTunnel(c *gin.Context) {
	id := c.Param("id")
	refs, err := s.policyRouting().TunnelRefs(id)
	if err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	if len(refs) > 0 {
		c.JSON(http.StatusOK, gin.H{
			"ok": false,
			"error": gin.H{
				"message":    fmt.Sprintf("隧道仍被 %d 条策略引用，不能删除", len(refs)),
				"references": refs,
			},
		})
		return
	}
	if err := s.tunnels.Delete(id); err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	s.ok(c, gin.H{"ok": true})
}

func (s *Server) postPolicyRoutingTunnelApply(c *gin.Context) {
	if err := s.tunnels.ApplyOne(c.Param("id")); err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	s.ok(c, gin.H{"ok": true})
}

// postPolicyRoutingTunnelKeypair generates an outbound tunnel keypair. The
// private key is returned once for the form; list/detail APIs never expose it.
func (s *Server) postPolicyRoutingTunnelKeypair(c *gin.Context) {
	kp, err := tunnels.GenerateKeypair()
	if err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	s.ok(c, gin.H{
		"private_key": kp.PrivateKey,
		"public_key":  kp.PublicKey,
		"fingerprint": tunnels.Fingerprint(kp.PublicKey),
	})
}

type vpnLocalKey struct {
	Role        string `json:"role"` // system | outbound
	TunnelID    string `json:"tunnel_id,omitempty"`
	TunnelName  string `json:"tunnel_name"`
	Type        string `json:"type"`
	Interface   string `json:"interface"`
	PublicKey   string `json:"public_key"`
	Fingerprint string `json:"fingerprint"`
	RefCount    int    `json:"ref_count"`
}

// getVpnLocalKeys exposes local public keys only (never private keys) for the
// VPN overview "本机密钥" list.
func (s *Server) getVpnLocalKeys(c *gin.Context) {
	list, err := s.tunnels.List()
	if err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	policies, err := s.policyRouting().GetPolicies()
	if err != nil {
		s.failLuCI(c, err.Error())
		return
	}
	refs := map[string]int{}
	for _, p := range policies {
		if p.TunnelID != "" {
			refs[p.TunnelID]++
		}
	}
	keys := make([]vpnLocalKey, 0, len(list))
	for _, v := range list {
		if v.Type == tunnels.TypeGRE {
			continue // GRE has no local keypair
		}
		role := "outbound"
		if v.Source == tunnels.SourceSystem {
			role = "system"
		}
		keys = append(keys, vpnLocalKey{
			Role:        role,
			TunnelID:    v.ID,
			TunnelName:  v.Name,
			Type:        v.Type,
			Interface:   v.IfName,
			PublicKey:   v.PublicKey,
			Fingerprint: tunnels.Fingerprint(v.PublicKey),
			RefCount:    refs[v.ID],
		})
	}
	s.ok(c, gin.H{"keys": keys})
}
