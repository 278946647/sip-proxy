package tunnels

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
)

type storeFile struct {
	Tunnels []Tunnel `json:"tunnels"`
}

func storeDir(cfg *config.Config) string {
	return filepath.Join(cfg.Paths.Etc, DirName)
}

func storePath(cfg *config.Config) string {
	return filepath.Join(storeDir(cfg), FileName)
}

func load(cfg *config.Config) ([]Tunnel, error) {
	data, err := os.ReadFile(storePath(cfg))
	if err != nil {
		if os.IsNotExist(err) {
			return []Tunnel{}, nil
		}
		return nil, err
	}
	var f storeFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("解析 tunnels.json: %w", err)
	}
	// Secrets must only live in UCI; strip anything persisted by older builds.
	for i := range f.Tunnels {
		f.Tunnels[i].PrivateKey = ""
		for j := range f.Tunnels[i].Peers {
			f.Tunnels[i].Peers[j].PresharedKey = ""
		}
	}
	if f.Tunnels == nil {
		return []Tunnel{}, nil
	}
	return f.Tunnels, nil
}

func save(cfg *config.Config, list []Tunnel) error {
	if err := os.MkdirAll(storeDir(cfg), 0o755); err != nil {
		return err
	}
	clean := make([]Tunnel, len(list))
	copy(clean, list)
	for i := range clean {
		clean[i].PrivateKey = ""
		for j := range clean[i].Peers {
			clean[i].Peers[j].PresharedKey = ""
		}
	}
	raw, err := json.MarshalIndent(storeFile{Tunnels: clean}, "", "  ")
	if err != nil {
		return err
	}
	tmp := storePath(cfg) + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, storePath(cfg))
}

func newID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("tun_%d", time.Now().UnixNano())
	}
	return "tun_" + hex.EncodeToString(b[:])
}
