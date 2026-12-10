package tunnels

import (
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os/exec"
	"strings"
)

// Keypair is returned once by the generation endpoint. The private key is never
// persisted in tunnels.json and is never returned by list/detail APIs.
type Keypair struct {
	PrivateKey string `json:"private_key"`
	PublicKey  string `json:"public_key"`
}

// GenerateKeypair creates a WireGuard-compatible X25519 keypair.
func GenerateKeypair() (Keypair, error) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return Keypair{}, err
	}
	return Keypair{
		PrivateKey: base64.StdEncoding.EncodeToString(priv.Bytes()),
		PublicKey:  base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes()),
	}, nil
}

// PublicKeyFromPrivate validates a base64 X25519 private key and derives its
// public key.
func PublicKeyFromPrivate(privateKey string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(privateKey))
	if err != nil {
		return "", fmt.Errorf("私钥不是合法 base64")
	}
	if len(raw) != 32 {
		return "", fmt.Errorf("私钥长度必须为 32 字节")
	}
	priv, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		return "", fmt.Errorf("私钥无效: %w", err)
	}
	return base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes()), nil
}

// Fingerprint returns the WireGuard-style SHA256 fingerprint of a public key.
func Fingerprint(publicKey string) string {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(publicKey))
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return "SHA256:" + base64.StdEncoding.EncodeToString(sum[:])
}

// interfacePublicKey asks wg/awg for the live public key of an interface.
func interfacePublicKey(ifname string) string {
	for _, bin := range []string{"wg", "awg"} {
		out, err := exec.Command(bin, "show", ifname, "public-key").Output()
		if err != nil {
			continue
		}
		if key := strings.TrimSpace(string(out)); key != "" {
			return key
		}
	}
	return ""
}
