package objects

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
)

// Store is a single-file JSON object store. All object types (addresses,
// groups, apps) live in objects.json under /gfc-client/data/objects/.
// One file keeps sync trivial — all CRUD paths hold the same mutex.
type Store struct {
	cfg *config.Config
	mu  sync.Mutex
}

func NewStore(cfg *config.Config) *Store {
	return &Store{cfg: cfg}
}

func (s *Store) path() string {
	return s.cfg.Paths.ObjectsFile
}

func (s *Store) Ensure() error {
	return os.MkdirAll(filepath.Dir(s.path()), 0o755)
}

// ---------- Load / Save ----------

func (s *Store) loadLocked() (fileEnvelope, error) {
	data, err := os.ReadFile(s.path())
	if err != nil {
		if os.IsNotExist(err) {
			return fileEnvelope{Version: 1}, nil
		}
		return fileEnvelope{}, err
	}
	var f fileEnvelope
	if len(data) == 0 {
		return fileEnvelope{Version: 1}, nil
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return fileEnvelope{}, fmt.Errorf("parse objects.json: %w", err)
	}
	if f.Version == 0 {
		f.Version = 1
	}
	return f, nil
}

func (s *Store) saveLocked(f fileEnvelope) error {
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path())
}

// ---------- public API (all hold s.mu) ----------

func (s *Store) LoadAll() ([]Address, []AddressGroup, []AppEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return nil, nil, nil, err
	}
	return f.Addresses, f.Groups, f.Apps, nil
}

func (s *Store) SaveAll(addresses []Address, groups []AddressGroup, apps []AppEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.Ensure(); err != nil {
		return err
	}
	return s.saveLocked(fileEnvelope{
		Version:   1,
		Addresses: addresses,
		Groups:    groups,
		Apps:      apps,
	})
}

// ---------- Address CRUD ----------

func (s *Store) ListAddresses() ([]Address, error) {
	a, _, _, err := s.LoadAll()
	return a, err
}

func (s *Store) GetAddress(id string) (Address, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return Address{}, err
	}
	for _, a := range f.Addresses {
		if a.ID == id {
			return a, nil
		}
	}
	return Address{}, fmt.Errorf("address %q not found", id)
}

func (s *Store) CreateAddress(a Address) (Address, error) {
	// Generate ID before validation — Base.Validate() requires a non-empty ID.
	if a.ID == "" {
		a.ID = newID("adr_")
	}
	if err := a.Validate(); err != nil {
		return a, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return a, err
	}
	for _, ex := range f.Addresses {
		if ex.ID == a.ID {
			return a, fmt.Errorf("address %q already exists", a.ID)
		}
	}
	now := time.Now().UTC()
	a.CreatedAt = now
	a.UpdatedAt = now
	f.Addresses = append(f.Addresses, a)
	if err := s.saveLocked(f); err != nil {
		return a, err
	}
	return a, nil
}

func (s *Store) UpdateAddress(id string, a Address) (Address, error) {
	a.ID = id
	if err := a.Validate(); err != nil {
		return a, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return a, err
	}
	found := -1
	for i, ex := range f.Addresses {
		if ex.ID == id {
			found = i
			break
		}
	}
	if found < 0 {
		return a, fmt.Errorf("address %q not found", id)
	}
	existing := f.Addresses[found]
	a.ID = id
	a.CreatedAt = existing.CreatedAt
	a.UpdatedAt = time.Now().UTC()
	f.Addresses[found] = a
	if err := s.saveLocked(f); err != nil {
		return a, err
	}
	return a, nil
}

func (s *Store) DeleteAddress(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return err
	}
	out := f.Addresses[:0]
	found := false
	for _, ex := range f.Addresses {
		if ex.ID == id {
			found = true
			continue
		}
		out = append(out, ex)
	}
	if !found {
		return fmt.Errorf("address %q not found", id)
	}
	// Cascade: remove id from any group that references it
	for i, g := range f.Groups {
		g.MemberIDs = removeMember(g.MemberIDs, id)
		f.Groups[i] = g
	}
	f.Addresses = out
	return s.saveLocked(f)
}

// ---------- Group CRUD ----------

func (s *Store) ListGroups() ([]AddressGroup, error) {
	_, g, _, err := s.LoadAll()
	return g, err
}

func (s *Store) CreateGroup(g AddressGroup) (AddressGroup, error) {
	if g.ID == "" {
		g.ID = newID("grp_")
	}
	if err := g.Validate(); err != nil {
		return g, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return g, err
	}
	// validate member IDs exist
	for _, mid := range g.MemberIDs {
		if !addressExists(f.Addresses, mid) {
			return g, fmt.Errorf("member %q not found in addresses", mid)
		}
	}
	for _, ex := range f.Groups {
		if ex.ID == g.ID {
			return g, fmt.Errorf("group %q already exists", g.ID)
		}
	}
	now := time.Now().UTC()
	g.CreatedAt = now
	g.UpdatedAt = now
	f.Groups = append(f.Groups, g)
	if err := s.saveLocked(f); err != nil {
		return g, err
	}
	return g, nil
}

func (s *Store) UpdateGroup(id string, g AddressGroup) (AddressGroup, error) {
	g.ID = id
	if err := g.Validate(); err != nil {
		return g, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return g, err
	}
	// validate member IDs exist
	for _, mid := range g.MemberIDs {
		if !addressExists(f.Addresses, mid) {
			return g, fmt.Errorf("member %q not found in addresses", mid)
		}
	}
	found := -1
	for i, ex := range f.Groups {
		if ex.ID == id {
			found = i
			break
		}
	}
	if found < 0 {
		return g, fmt.Errorf("group %q not found", id)
	}
	existing := f.Groups[found]
	g.ID = id
	g.CreatedAt = existing.CreatedAt
	g.UpdatedAt = time.Now().UTC()
	f.Groups[found] = g
	if err := s.saveLocked(f); err != nil {
		return g, err
	}
	return g, nil
}

func (s *Store) DeleteGroup(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return err
	}
	out := f.Groups[:0]
	found := false
	for _, ex := range f.Groups {
		if ex.ID == id {
			found = true
			continue
		}
		out = append(out, ex)
	}
	if !found {
		return fmt.Errorf("group %q not found", id)
	}
	f.Groups = out
	return s.saveLocked(f)
}

// ---------- App CRUD ----------

func (s *Store) ListApps() ([]AppEntry, error) {
	_, _, a, err := s.LoadAll()
	return a, err
}

func (s *Store) CreateApp(a AppEntry) (AppEntry, error) {
	if a.ID == "" {
		a.ID = newID("app_")
	}
	if err := a.Validate(); err != nil {
		return a, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return a, err
	}
	for _, ex := range f.Apps {
		if ex.ID == a.ID {
			return a, fmt.Errorf("app %q already exists", a.ID)
		}
	}
	now := time.Now().UTC()
	a.CreatedAt = now
	a.UpdatedAt = now
	f.Apps = append(f.Apps, a)
	if err := s.saveLocked(f); err != nil {
		return a, err
	}
	return a, nil
}

func (s *Store) UpdateApp(id string, a AppEntry) (AppEntry, error) {
	a.ID = id
	if err := a.Validate(); err != nil {
		return a, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return a, err
	}
	found := -1
	for i, ex := range f.Apps {
		if ex.ID == id {
			found = i
			break
		}
	}
	if found < 0 {
		return a, fmt.Errorf("app %q not found", id)
	}
	existing := f.Apps[found]
	a.ID = id
	a.CreatedAt = existing.CreatedAt
	a.UpdatedAt = time.Now().UTC()
	f.Apps[found] = a
	if err := s.saveLocked(f); err != nil {
		return a, err
	}
	return a, nil
}

func (s *Store) DeleteApp(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked()
	if err != nil {
		return err
	}
	out := f.Apps[:0]
	found := false
	for _, ex := range f.Apps {
		if ex.ID == id {
			found = true
			continue
		}
		out = append(out, ex)
	}
	if !found {
		return fmt.Errorf("app %q not found", id)
	}
	f.Apps = out
	return s.saveLocked(f)
}

// ---------- helpers ----------

func newID(prefix string) string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%s%d", prefix, time.Now().UnixNano())
	}
	return prefix + hex.EncodeToString(b[:])
}

func addressExists(addrs []Address, id string) bool {
	for _, a := range addrs {
		if a.ID == id {
			return true
		}
	}
	return false
}

func removeMember(members []string, id string) []string {
	out := members[:0]
	for _, m := range members {
		if strings.TrimSpace(m) == id {
			continue
		}
		out = append(out, m)
	}
	return out
}
