// Package config membaca konfigurasi dari environment variable.
// Tidak ada file konfigurasi rahasia di repo; lihat .env.example.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"
)

type Config struct {
	Env             string        // dev | staging | production
	HTTPAddr        string        // alamat listen API, mis. ":8080"
	DatabaseURL     string        // koneksi role parkon_app (tunduk RLS)
	RedisURL        string        // belum dipakai di skeleton
	JWTSeed         string        // seed Ed25519 base64 untuk token akses (wajib untuk api)
	AccessTokenTTL  time.Duration // umur token akses
	ShutdownTimeout time.Duration // batas waktu graceful shutdown
	LogLevel        string        // debug | info | warn | error
}

// Load membaca environment. Fungsi getenv bisa diganti saat test.
func Load(getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	c := Config{
		Env:         withDefault(getenv("PARKON_ENV"), "dev"),
		HTTPAddr:    withDefault(getenv("PARKON_HTTP_ADDR"), ":8080"),
		DatabaseURL: getenv("PARKON_DATABASE_URL"),
		RedisURL:    getenv("PARKON_REDIS_URL"),
		JWTSeed:     getenv("PARKON_JWT_SEED"),
		LogLevel:    withDefault(getenv("PARKON_LOG_LEVEL"), "info"),
	}

	timeout := withDefault(getenv("PARKON_SHUTDOWN_TIMEOUT_SECONDS"), "15")
	secs, err := strconv.Atoi(timeout)
	if err != nil || secs <= 0 {
		return Config{}, fmt.Errorf("PARKON_SHUTDOWN_TIMEOUT_SECONDS tidak valid: %q", timeout)
	}
	c.ShutdownTimeout = time.Duration(secs) * time.Second

	ttl := withDefault(getenv("PARKON_ACCESS_TOKEN_MINUTES"), "15")
	mins, err := strconv.Atoi(ttl)
	if err != nil || mins < 1 || mins > 120 {
		return Config{}, fmt.Errorf("PARKON_ACCESS_TOKEN_MINUTES harus 1-120: %q", ttl)
	}
	c.AccessTokenTTL = time.Duration(mins) * time.Minute

	switch c.Env {
	case "dev", "staging", "production":
	default:
		return Config{}, fmt.Errorf("PARKON_ENV harus dev, staging, atau production, bukan %q", c.Env)
	}
	if c.DatabaseURL == "" {
		return Config{}, errors.New("PARKON_DATABASE_URL wajib diisi")
	}
	return c, nil
}

func withDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
