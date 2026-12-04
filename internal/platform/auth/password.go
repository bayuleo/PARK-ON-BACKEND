// Package auth: hash password, token akses (JWT EdDSA), dan middleware otorisasi.
// Semua memakai library standar Go.
package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// PBKDF2-HMAC-SHA256, 600.000 iterasi (rekomendasi OWASP 2023 untuk SHA-256).
// Format tersimpan: pbkdf2-sha256$<iterasi>$<salt base64>$<hash base64>
const (
	pbkdf2Iter   = 600_000
	pbkdf2KeyLen = 32
	saltLen      = 16
	MinPassword  = 8
)

var ErrWeakPassword = fmt.Errorf("password minimal %d karakter", MinPassword)

func HashPassword(pw string) (string, error) {
	if len(pw) < MinPassword {
		return "", ErrWeakPassword
	}
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	return hashWith(pw, salt, pbkdf2Iter)
}

func hashWith(pw string, salt []byte, iter int) (string, error) {
	key, err := pbkdf2.Key(sha256.New, pw, salt, iter, pbkdf2KeyLen)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", iter, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

var errBadHash = errors.New("format hash password tidak dikenal")

// VerifyPassword membandingkan password dengan hash tersimpan dalam waktu konstan.
func VerifyPassword(pw, stored string) (bool, error) {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false, errBadHash
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 {
		return false, errBadHash
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		return false, errBadHash
	}
	got, err := hashWith(pw, salt, iter)
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(stored)) == 1, nil
}

// DummyVerify menghabiskan waktu yang sama dengan VerifyPassword, dipakai saat pengguna
// tidak ditemukan supaya waktu respons tidak membocorkan akun mana yang ada.
func DummyVerify(pw string) {
	_, _ = hashWith(pw, make([]byte, saltLen), pbkdf2Iter)
}
