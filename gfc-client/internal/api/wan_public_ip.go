package api

import "time"

// wanPublicIPInterval 是 WAN 直连公网 IP 的刷新周期。
const wanPublicIPInterval = 5 * time.Minute

// startWANPublicIPRefresher 后台刷新 WAN 直连国内公网 IP。
// 探测走 probeDirectIP 并绑定 WAN 出接口（不能走默认路由，否则拿到隧道出口），
// 单次探测最长 12s，因此只在后台跑，接口侧只读缓存，避免拖死首页 /status。
func (s *Server) startWANPublicIPRefresher() {
	go func() {
		s.refreshWANPublicIP()
		ticker := time.NewTicker(wanPublicIPInterval)
		defer ticker.Stop()
		for range ticker.C {
			s.refreshWANPublicIP()
		}
	}()
}

func (s *Server) refreshWANPublicIP() {
	iface := s.network.WANDevice()
	ip, err, src := probeDirectIP(iface)
	s.wanPubMu.Lock()
	defer s.wanPubMu.Unlock()
	s.wanPubAt = time.Now()
	if err != nil {
		s.wanPubErr = err.Error()
		return
	}
	s.wanPubIP = ip
	s.wanPubSrc = src
	s.wanPubErr = ""
}

// wanPublicIPStatus 返回缓存的 WAN 直连公网 IP 快照（无阻塞）。
func (s *Server) wanPublicIPStatus() map[string]any {
	iface := s.network.WANDevice()
	s.wanPubMu.Lock()
	defer s.wanPubMu.Unlock()
	out := map[string]any{"ip": s.wanPubIP, "iface": iface}
	if s.wanPubSrc != "" {
		out["source"] = s.wanPubSrc
	}
	if !s.wanPubAt.IsZero() {
		out["updated_at"] = s.wanPubAt.UTC().Format(time.RFC3339)
	}
	if s.wanPubErr != "" {
		out["error"] = s.wanPubErr
	}
	return out
}
