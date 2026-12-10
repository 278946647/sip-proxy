package policyrouting

import (
	"log"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
)

const (
	domainSetRefresh = 10 * time.Minute
	domainSetWarmup  = 45 * time.Second
)

// StartDomainSetKeeper keeps domain-based nft sets warm. DNS snooping alone
// lets learned IPs expire when clients stop resolving for a while; the keeper
// re-resolves exact domains and re-adds cached addresses so an enabled policy
// never loses its match set.
func StartDomainSetKeeper(cfg *config.Config) {
	st := NewStore(cfg)
	etc := cfg.Paths.Etc
	go func() {
		timer := time.NewTimer(domainSetWarmup)
		defer timer.Stop()
		for {
			<-timer.C
			sets, ips, err := refreshDomainSets(st, etc)
			if err != nil {
				log.Printf("policy-routing keeper: %v", err)
			} else if sets > 0 {
				log.Printf("policy-routing keeper: refreshed %d domain set(s), %d IPs", sets, ips)
			}
			timer.Reset(domainSetRefresh)
		}
	}()
}

// refreshDomainSets refreshes every domain group referenced by an enabled
// policy. Returns the number of sets touched and the number of addresses added.
func refreshDomainSets(st *Store, etc string) (int, int, error) {
	groups, policies, err := st.LoadAll()
	if err != nil {
		return 0, 0, err
	}
	apps, err := st.LoadApps()
	if err != nil {
		return 0, 0, err
	}
	targets := keeperTargets(groups, policies, apps)
	if len(targets) == 0 {
		return 0, 0, nil
	}
	dm := loadDomainMapFile(filepath.Join(etc, DirName, DomainMapFile))
	now := time.Now().UTC()
	sets, total := 0, 0
	for _, g := range targets {
		name := setNameFor(g)
		if name == "" || !nftSetExists(name) {
			continue
		}
		seen := map[string]struct{}{}
		prev := dm.Groups[g.ID]
		// Cached exact resolutions survive a temporary resolver failure.
		for _, de := range prev.Domains {
			for _, ip := range de.IPs {
				seen[ip] = struct{}{}
			}
		}
		// Learned (wildcard) addresses are re-added while the 7-day cache lasts.
		for _, l := range keepLearned(g, prev, now) {
			for _, ip := range l.IPs {
				seen[ip] = struct{}{}
			}
		}
		fails := 0
		for _, d := range g.Members {
			if strings.Contains(d, "*") {
				continue
			}
			if fails >= 3 {
				break
			}
			ips, rerr := resolveViaUnbound(d)
			if rerr != nil {
				fails++
				continue
			}
			fails = 0
			for _, ip := range ips {
				seen[ip] = struct{}{}
			}
		}
		if len(seen) == 0 {
			continue
		}
		ips := make([]string, 0, len(seen))
		for ip := range seen {
			ips = append(ips, ip)
		}
		sort.Strings(ips)
		if err := addSetElementsTimeout(name, ips, domainSetTTL); err != nil {
			log.Printf("policy-routing keeper: %s: %v", name, err)
			continue
		}
		sets++
		total += len(ips)
	}
	return sets, total, nil
}

// keeperTargets collects the domain groups an enabled policy actually uses:
// user-created domain groups plus the synthetic sets expanded from apps.
func keeperTargets(groups []Group, policies []Policy, apps []App) []Group {
	gm := make(map[string]Group, len(groups))
	for _, g := range groups {
		gm[g.ID] = g
	}
	am := make(map[string]App, len(apps))
	for _, a := range apps {
		am[a.ID] = a
	}
	out := map[string]Group{}
	for _, p := range policies {
		if !p.Enabled {
			continue
		}
		if g, ok := gm[p.MatchDomainGroupID]; ok && g.Kind == KindDomain {
			out[g.ID] = g
		}
		if a, ok := am[p.MatchAppID]; ok && len(a.Domains) > 0 {
			id := "app_dom_" + a.ID
			out[id] = Group{
				ID:      id,
				Name:    a.Name + "（域名）",
				Kind:    KindDomain,
				Members: append([]string{}, a.Domains...),
			}
		}
	}
	res := make([]Group, 0, len(out))
	for _, g := range out {
		res = append(res, g)
	}
	sort.Slice(res, func(i, j int) bool { return res[i].ID < res[j].ID })
	return res
}
