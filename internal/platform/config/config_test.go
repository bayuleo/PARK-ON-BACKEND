package config

import (
	"testing"
	"time"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(map[string]string{"PARKON_DATABASE_URL": "postgres://x"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Env != "dev" || c.HTTPAddr != ":8080" || c.ShutdownTimeout != 15*time.Second {
		t.Fatalf("default tidak sesuai: %+v", c)
	}
}

func TestLoadErrors(t *testing.T) {
	cases := map[string]map[string]string{
		"tanpa database":    {},
		"env salah":         {"PARKON_DATABASE_URL": "postgres://x", "PARKON_ENV": "prod"},
		"timeout negatif":   {"PARKON_DATABASE_URL": "postgres://x", "PARKON_SHUTDOWN_TIMEOUT_SECONDS": "-1"},
		"timeout non-angka": {"PARKON_DATABASE_URL": "postgres://x", "PARKON_SHUTDOWN_TIMEOUT_SECONDS": "abc"},
	}
	for name, m := range cases {
		if _, err := Load(env(m)); err == nil {
			t.Errorf("%s: seharusnya error", name)
		}
	}
}
