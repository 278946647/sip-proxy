package policyrouting

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// CustomerFile 是客户看板的展示状态：哪些应用库应用被展示、哪些内置分类被隐藏。
// 它只影响看板展示，不参与路由；路由仍由 apps.json + policies.json 决定。
const CustomerFile = "customer.json"

type CustomerView struct {
	VisibleApps    []string `json:"visible_apps,omitempty"`
	HiddenBuiltins []string `json:"hidden_builtins,omitempty"`
}

func (s *Store) customerPath() string {
	return filepath.Join(s.dir(), CustomerFile)
}

func (s *Store) LoadCustomerView() (CustomerView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(s.customerPath())
	if err != nil {
		if os.IsNotExist(err) {
			return CustomerView{}, nil
		}
		return CustomerView{}, err
	}
	var v CustomerView
	if err := json.Unmarshal(data, &v); err != nil {
		return CustomerView{}, fmt.Errorf("解析 customer.json: %w", err)
	}
	return normalizeCustomerView(v), nil
}

func (s *Store) SaveCustomerView(v CustomerView) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.Ensure(); err != nil {
		return err
	}
	return writeJSON(s.customerPath(), normalizeCustomerView(v))
}

func normalizeCustomerView(v CustomerView) CustomerView {
	v.VisibleApps = dedupeIDs(v.VisibleApps)
	v.HiddenBuiltins = dedupeIDs(v.HiddenBuiltins)
	return v
}

func dedupeIDs(raw []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(raw))
	for _, id := range raw {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
