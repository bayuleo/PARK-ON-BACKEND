package auth

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Claims isi token akses. Token berumur pendek (default 15 menit); refresh token
// disimpan (hash-nya) di database dan bisa dicabut.
type Claims struct {
	Subject  string   `json:"sub"`           // iam.app_user.id
	Tenant   string   `json:"tid"`           // org.tenant.id
	Roles    []string `json:"roles"`         // peran di tenant ini
	Device   string   `json:"did,omitempty"` // iam.device.id, hanya untuk token app jukir
	Employee string   `json:"eid,omitempty"` // workforce.employee.id, jika ada
	IssuedAt int64    `json:"iat"`
	Expires  int64    `json:"exp"`
	Issuer   string   `json:"iss"`
}

func (c Claims) HasRole(roles ...string) bool {
	for _, r := range roles {
		if slices.Contains(c.Roles, r) {
			return true
		}
	}
	return false
}

// Issuer menandatangani dan memverifikasi token akses dengan Ed25519 (JWT alg EdDSA).
type Issuer struct {
	priv ed25519.PrivateKey
	pub  ed25519.PublicKey
	ttl  time.Duration
	now  func() time.Time
}

const issuerName = "parkon"

// NewIssuer menerima seed Ed25519 32 byte dalam base64 (PARKON_JWT_SEED).
func NewIssuer(seedB64 string, ttl time.Duration) (*Issuer, error) {
	seed, err := base64.StdEncoding.DecodeString(seedB64)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("PARKON_JWT_SEED harus base64 dari 32 byte")
	}
	priv := ed25519.NewKeyFromSeed(seed)
	return &Issuer{priv: priv, pub: priv.Public().(ed25519.PublicKey), ttl: ttl, now: time.Now}, nil
}

// NewSeed membuat seed acak, untuk mengisi PARKON_JWT_SEED.
func NewSeed() string {
	b := make([]byte, ed25519.SeedSize)
	_, _ = rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

var jwtHeader = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"EdDSA","typ":"JWT"}`))

// Issue membuat token akses dan mengembalikan waktu kedaluwarsanya.
func (i *Issuer) Issue(c Claims) (string, time.Time, error) {
	now := i.now()
	exp := now.Add(i.ttl)
	c.IssuedAt, c.Expires, c.Issuer = now.Unix(), exp.Unix(), issuerName
	body, err := json.Marshal(c)
	if err != nil {
		return "", time.Time{}, err
	}
	signing := jwtHeader + "." + base64.RawURLEncoding.EncodeToString(body)
	sig := ed25519.Sign(i.priv, []byte(signing))
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig), exp, nil
}

var (
	ErrTokenInvalid = errors.New("token tidak valid")
	ErrTokenExpired = errors.New("token kedaluwarsa")
)

func (i *Issuer) Parse(token string) (Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != jwtHeader {
		return Claims{}, ErrTokenInvalid
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !ed25519.Verify(i.pub, []byte(parts[0]+"."+parts[1]), sig) {
		return Claims{}, ErrTokenInvalid
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Claims{}, ErrTokenInvalid
	}
	var c Claims
	if err := json.Unmarshal(body, &c); err != nil || c.Issuer != issuerName || c.Subject == "" || c.Tenant == "" {
		return Claims{}, ErrTokenInvalid
	}
	if i.now().Unix() >= c.Expires {
		return Claims{}, ErrTokenExpired
	}
	return c, nil
}

// NewOpaqueToken membuat token acak (refresh token, kode enrollment) beserta hash
// SHA-256-nya. Yang disimpan di database hanya hash.
func NewOpaqueToken(nBytes int) (token string, hash []byte) {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, HashOpaque(token)
}

func HashOpaque(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// NewEnrollmentCode membuat kode pendek yang mudah diketik petugas: 10 karakter
// tanpa huruf/angka yang mirip (0/O, 1/I/L), mis. "K7Q2-M9XT-4H".
func NewEnrollmentCode() (code string, hash []byte) {
	const alphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	var sb strings.Builder
	for i, v := range b {
		if i == 4 || i == 8 {
			sb.WriteByte('-')
		}
		sb.WriteByte(alphabet[int(v)%len(alphabet)])
	}
	code = sb.String()
	return code, HashOpaque(NormalizeEnrollmentCode(code))
}

// NormalizeEnrollmentCode: huruf besar, tanpa tanda hubung dan spasi.
func NormalizeEnrollmentCode(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		case r == '-' || r == ' ':
			return -1
		}
		return r
	}, s)
}

func (i *Issuer) String() string { return fmt.Sprintf("Issuer(ttl=%s)", i.ttl) }
