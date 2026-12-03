package auth

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
)

// Service handles admin password login + JWT token issuance/validation.
// Persists admin password hash and JWT signing secret under /gfc-client/data/.
type Service struct {
	cfg        *config.Config
	jwtSecret  []byte
	secretLoaded bool
}

func New(cfg *config.Config) *Service {
	return &Service{cfg: cfg}
}

// ---------- Admin password ----------

type adminFile struct {
	PasswordHash string    `json:"password_hash"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// AdminExists returns true if admin.json has been written with a password.
func (s *Service) AdminExists() bool {
	_, err := os.Stat(s.cfg.Paths.AdminFile)
	return err == nil
}

// SetPassword hashes and stores a new admin password.
// bcrypt cost 10 (default) — reasonable for OpenWrt.
func (s *Service) SetPassword(plain string) error {
	pw := strings.TrimSpace(plain)
	if len(pw) < 6 {
		return errors.New("password too short (min 6)")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	af := adminFile{PasswordHash: string(hash), CreatedAt: now, UpdatedAt: now}
	// preserve CreatedAt if file exists
	if data, err := os.ReadFile(s.cfg.Paths.AdminFile); err == nil {
		var existing adminFile
		if json.Unmarshal(data, &existing) == nil {
			af.CreatedAt = existing.CreatedAt
		}
	}
	raw, _ := json.MarshalIndent(af, "", "  ")
	return os.WriteFile(s.cfg.Paths.AdminFile, raw, 0o600)
}

// VerifyPassword returns nil if plain matches the stored hash.
func (s *Service) VerifyPassword(plain string) error {
	data, err := os.ReadFile(s.cfg.Paths.AdminFile)
	if err != nil {
		if os.IsNotExist(err) {
			return errors.New("admin password not set — SSH reset required")
		}
		return err
	}
	var af adminFile
	if err := json.Unmarshal(data, &af); err != nil {
		return fmt.Errorf("corrupt admin.json: %w", err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(af.PasswordHash), []byte(plain)); err != nil {
		if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			// Do not leak the underlying bcrypt error to the UI.
			return errors.New("密码错误")
		}
		return err
	}
	return nil
}

// ---------- JWT ----------

const (
	jwtIssuer = "gfc-api"
	// defaultJWTTTL is the default token lifetime. Admin console sessions
	// last hours, not minutes; override with GFC_JWT_TTL (Go duration).
	defaultJWTTTL = 8 * time.Hour
)

// jwtTTL returns the token lifetime from GFC_JWT_TTL, falling back to the
// default when unset or invalid.
func jwtTTL() time.Duration {
	if v := strings.TrimSpace(os.Getenv("GFC_JWT_TTL")); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return defaultJWTTTL
}

// Claims carries the JWT payload. Subject/Issuer/Expiry come from
// RegisteredClaims so there is exactly one "sub" JSON field.
type Claims struct {
	jwt.RegisteredClaims
}

// Login verifies the password and returns a signed JWT token string.
func (s *Service) Login(password string) (string, error) {
	if err := s.VerifyPassword(password); err != nil {
		return "", err
	}
	secret, err := s.loadJWTSecret()
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	claims := Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    jwtIssuer,
			Subject:   "admin",
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(jwtTTL())),
			ID:        fmt.Sprintf("%s-%d", randomHex(8), now.UnixNano()),
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return tok.SignedString(secret)
}

// ValidateJWT parses and validates a JWT token string.
// Returns claims if valid, error otherwise.
func (s *Service) ValidateJWT(tokenStr string) (*Claims, error) {
	secret, err := s.loadJWTSecret()
	if err != nil {
		return nil, err
	}
	tok, err := jwt.ParseWithClaims(tokenStr, &Claims{}, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method %v", t.Header["alg"])
		}
		return secret, nil
	})
	if err != nil {
		return nil, err
	}
	cl, ok := tok.Claims.(*Claims)
	if !ok || !tok.Valid {
		return nil, errors.New("invalid token")
	}
	return cl, nil
}

// ---------- JWT secret persistence ----------

func (s *Service) loadJWTSecret() ([]byte, error) {
	if s.jwtSecret != nil && s.secretLoaded {
		return s.jwtSecret, nil
	}
	data, err := os.ReadFile(s.cfg.Paths.JWTSecretFile)
	if err == nil && len(data) >= 16 {
		s.jwtSecret = []byte(strings.TrimSpace(string(data)))
		s.secretLoaded = true
		return s.jwtSecret, nil
	}
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	// Generate a new 32-byte secret, persist as hex (don't overwrite existing).
	// IMPORTANT: the in-memory key must be byte-identical to the on-disk value,
	// otherwise tokens signed before a restart fail to verify afterwards.
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return nil, err
	}
	secretStr := hex.EncodeToString(buf[:])
	if err := os.WriteFile(s.cfg.Paths.JWTSecretFile, []byte(secretStr), 0o600); err != nil {
		return nil, err
	}
	s.jwtSecret = []byte(secretStr)
	s.secretLoaded = true
	return s.jwtSecret, nil
}

func randomHex(n int) string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:n])
}
