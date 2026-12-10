package policyrouting

import (
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DataplaneView is a read-only snapshot of the live nft / ip rule / route state.
// It is used by the policy overview and the nftables viewer page.
type DataplaneView struct {
	Available   bool         `json:"available"`
	Tables      []NFTTable   `json:"tables"`
	IPRules     []IPRule     `json:"ip_rules"`
	Routes      []RouteTable `json:"routes"`
	Error       string       `json:"error,omitempty"`
	GeneratedAt string       `json:"generated_at"`
}

type NFTTable struct {
	Name   string     `json:"name"`
	Chains []NFTChain `json:"chains"`
	Sets   []NFTSet   `json:"sets"`
}

type NFTChain struct {
	Table    string    `json:"table"`
	Name     string    `json:"name"`
	Type     string    `json:"type,omitempty"`
	Hook     string    `json:"hook,omitempty"`
	Priority string    `json:"priority,omitempty"`
	Policy   string    `json:"policy,omitempty"`
	Rules    []NFTRule `json:"rules"`
}

type NFTRule struct {
	Handle     int    `json:"handle"`
	Expr       string `json:"expr"`
	Comment    string `json:"comment,omitempty"`
	Kind       string `json:"kind"` // user | system | firewall
	PolicyID   string `json:"policy_id,omitempty"`
	PolicyName string `json:"policy_name,omitempty"`
}

type NFTSet struct {
	Name  string `json:"name"`
	Type  string `json:"type,omitempty"`
	Flags string `json:"flags,omitempty"`
	Count int    `json:"count"`
}

type IPRule struct {
	Priority int    `json:"priority"`
	Fwmark   string `json:"fwmark,omitempty"`
	Lookup   string `json:"lookup,omitempty"`
	Raw      string `json:"raw"`
}

type RouteTable struct {
	Table string   `json:"table"`
	Lines []string `json:"lines"`
}

var (
	nftCommentRe = regexp.MustCompile(`comment "([^"]*)"`)
	nftHandleRe  = regexp.MustCompile(`# handle (\d+)`)
)

var dataplaneTables = []string{"gfc", "gfc_fw", "gfc_fw_nat"}

// Dataplane collects the live nft tables, ip rules and route tables. Errors are
// reported in the payload instead of failing: the page is diagnostic.
func (s *Service) Dataplane() DataplaneView {
	view := DataplaneView{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Tables:      []NFTTable{},
		IPRules:     []IPRule{},
		Routes:      []RouteTable{},
	}
	for _, name := range dataplaneTables {
		out, err := exec.Command("nft", "-a", "list", "table", "inet", name).CombinedOutput()
		if err != nil {
			if name == "gfc" {
				view.Error = strings.TrimSpace(string(out))
			}
			continue
		}
		view.Available = true
		view.Tables = append(view.Tables, parseNFTTable(name, string(out)))
	}

	view.IPRules = parseIPRules(runIPCmd("-4", "rule", "list"))
	tables := collectRouteTables(view.IPRules)
	for _, tb := range tables {
		raw := runIPCmd("-4", "route", "show", "table", tb)
		lines := nonEmptyLines(raw)
		if len(lines) == 0 {
			continue
		}
		view.Routes = append(view.Routes, RouteTable{Table: tb, Lines: lines})
	}
	return view
}

func runIPCmd(args ...string) string {
	out, err := exec.Command("ip", args...).CombinedOutput()
	if err != nil {
		return ""
	}
	return string(out)
}

func nonEmptyLines(raw string) []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) != "" {
			out = append(out, strings.TrimRight(line, "\r"))
		}
	}
	return out
}

func parseNFTTable(name, raw string) NFTTable {
	table := NFTTable{Name: name, Chains: []NFTChain{}, Sets: []NFTSet{}}
	chainIdx := -1
	setIdx := -1
	var setBuf strings.Builder

	for _, line := range strings.Split(raw, "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}

		if setIdx >= 0 {
			setBuf.WriteString(t)
			setBuf.WriteString("\n")
			if strings.HasPrefix(t, "type ") {
				table.Sets[setIdx].Type = tokenAfter(t, "type ")
			}
			if strings.HasPrefix(t, "flags ") {
				table.Sets[setIdx].Flags = strings.TrimSpace(strings.TrimPrefix(t, "flags "))
			}
			if t == "}" {
				table.Sets[setIdx].Count = countSetElements(setBuf.String())
				setIdx = -1
				setBuf.Reset()
			}
			continue
		}

		if strings.HasPrefix(t, "set ") && strings.Contains(t, "{") {
			setName := strings.TrimSpace(strings.TrimPrefix(t, "set "))
			if i := strings.Index(setName, "{"); i > 0 {
				setName = strings.TrimSpace(setName[:i])
			}
			if setName != "" {
				table.Sets = append(table.Sets, NFTSet{Name: setName})
				setIdx = len(table.Sets) - 1
				setBuf.Reset()
			}
			continue
		}

		if strings.HasPrefix(t, "chain ") && strings.Contains(t, "{") {
			chainName := strings.TrimSpace(strings.TrimPrefix(t, "chain "))
			if i := strings.Index(chainName, "{"); i > 0 {
				chainName = strings.TrimSpace(chainName[:i])
			}
			if chainName != "" {
				table.Chains = append(table.Chains, NFTChain{Table: name, Name: chainName, Rules: []NFTRule{}})
				chainIdx = len(table.Chains) - 1
			}
			continue
		}

		if chainIdx < 0 {
			continue
		}
		ch := &table.Chains[chainIdx]
		if t == "}" {
			chainIdx = -1
			continue
		}
		if strings.HasPrefix(t, "type ") {
			ch.Type = tokenAfter(t, "type ")
			ch.Hook = tokenAfter(t, "hook ")
			ch.Priority = tokenAfter(t, "priority ")
			if i := strings.Index(t, "policy "); i >= 0 {
				ch.Policy = tokenAfter(t[i:], "policy ")
			}
			continue
		}
		mt := nftHandleRe.FindStringSubmatch(t)
		if mt == nil {
			continue
		}
		handle, _ := strconv.Atoi(mt[1])
		expr := strings.TrimSpace(nftHandleRe.ReplaceAllString(t, ""))
		rule := NFTRule{Handle: handle, Expr: expr}
		if cm := nftCommentRe.FindStringSubmatch(expr); cm != nil {
			rule.Comment = cm[1]
			rule.Kind, rule.PolicyID, rule.PolicyName = classifyNFTComment(cm[1])
		} else {
			rule.Kind = "system"
		}
		ch.Rules = append(ch.Rules, rule)
	}

	for i := range table.Sets {
		if table.Sets[i].Count == 0 {
			// compact single-line forms are counted below
			table.Sets[i].Count = countSetElements(rawSetBlock(raw, table.Sets[i].Name))
		}
	}
	return table
}

// rawSetBlock extracts `set <name> { ... }` for compact sets whose closing brace
// shares the line with elements.
func rawSetBlock(raw, name string) string {
	idx := strings.Index(raw, "set "+name+" {")
	if idx < 0 {
		return ""
	}
	rest := raw[idx:]
	if end := strings.Index(rest, "\n\t}"); end > 0 {
		return rest[:end]
	}
	return rest
}

func tokenAfter(line, prefix string) string {
	i := strings.Index(line, prefix)
	if i < 0 {
		return ""
	}
	rest := strings.TrimSpace(line[i+len(prefix):])
	if rest == "" {
		return ""
	}
	return strings.FieldsFunc(rest, func(r rune) bool {
		return r == ' ' || r == '\t' || r == ';'
	})[0]
}

func countSetElements(block string) int {
	i := strings.Index(block, "elements = {")
	if i < 0 {
		return 0
	}
	rest := block[i+len("elements = {"):]
	depth := 1
	end := len(rest)
	for idx, r := range rest {
		if r == '{' {
			depth++
		} else if r == '}' {
			depth--
			if depth == 0 {
				end = idx
				break
			}
		}
	}
	inner := strings.TrimSpace(rest[:end])
	if inner == "" {
		return 0
	}
	count := 1
	depth = 0
	for _, r := range inner {
		switch r {
		case '{':
			depth++
		case '}':
			depth--
		case ',':
			if depth == 0 {
				count++
			}
		}
	}
	return count
}

func classifyNFTComment(comment string) (kind, policyID, policyName string) {
	if strings.HasPrefix(comment, "Override#") {
		rest := strings.TrimPrefix(comment, "Override#")
		id := rest
		name := ""
		if i := strings.Index(rest, " "); i > 0 {
			id = rest[:i]
			name = strings.TrimSpace(rest[i+1:])
		}
		for _, suf := range []string{" trans-br", " trans", " wan", " out"} {
			name = strings.TrimSuffix(name, suf)
		}
		if i := strings.Index(name, " app #"); i > 0 {
			name = name[:i]
		}
		name = strings.TrimSuffix(name, " app")
		return "user", id, name
	}
	if strings.HasPrefix(comment, "fw:") {
		return "firewall", strings.TrimPrefix(comment, "fw:"), ""
	}
	return "system", "", ""
}

func parseIPRules(raw string) []IPRule {
	var out []IPRule
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		prioRaw := strings.TrimSuffix(fields[0], ":")
		prio, err := strconv.Atoi(prioRaw)
		if err != nil {
			continue
		}
		rule := IPRule{Priority: prio, Raw: line}
		for i := 1; i < len(fields); i++ {
			switch fields[i] {
			case "fwmark":
				if i+1 < len(fields) {
					rule.Fwmark = fields[i+1]
				}
			case "lookup":
				if i+1 < len(fields) {
					rule.Lookup = fields[i+1]
				}
			}
		}
		out = append(out, rule)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Priority < out[j].Priority })
	return out
}

func collectRouteTables(rules []IPRule) []string {
	seen := map[string]bool{"2022": true}
	for _, r := range rules {
		if r.Lookup == "" {
			continue
		}
		if _, err := strconv.Atoi(r.Lookup); err != nil {
			continue
		}
		seen[r.Lookup] = true
	}
	out := make([]string, 0, len(seen))
	for tb := range seen {
		out = append(out, tb)
	}
	sort.Slice(out, func(i, j int) bool {
		a, _ := strconv.Atoi(out[i])
		b, _ := strconv.Atoi(out[j])
		return a < b
	})
	return out
}
