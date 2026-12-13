package tunnels

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// refreshNAT re-applies gfc-routing's inet nat table so per-tunnel SNAT/MSS
// rules match the tunnels that currently exist (ADR-0004). LAN traffic routed
// to a custom/platform tunnel must be sourced from that tunnel's inner IP,
// otherwise the node has no return route; the routing script derives those
// rules from UCI. Best effort: dev hosts / images without gfc-routing no-op.
func refreshNAT() {
	script := routingScriptPath()
	if script == "" {
		return
	}
	out, err := exec.Command("sh", script, "refresh-nat").CombinedOutput()
	if err != nil {
		log.Printf("tunnels: refresh-nat failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}
}

func routingScriptPath() string {
	var candidates []string
	if root := strings.TrimSpace(os.Getenv("GFC_ROOT")); root != "" {
		candidates = append(candidates, filepath.Join(root, "deploy", "immortalwrt", "gfc-routing.sh"))
	}
	candidates = append(candidates,
		"/gfc-client/app/deploy/immortalwrt/gfc-routing.sh",
		"/usr/lib/gfc-client/deploy/immortalwrt/gfc-routing.sh",
	)
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}
