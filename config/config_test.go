package config

import (
	"os"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// genTestSecret returns a JWT secret that is n characters long.
func genTestSecret(n int) string { return strings.Repeat("s", n) }

func TestLoad(t *testing.T) {
	t.Setenv("JWT_SECRET", genTestSecret(minJWTSecretLen))

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if want := "127.0.0.1"; cfg.Host != want {
		t.Errorf("want Host = %q, got %q", want, cfg.Host)
	}
	if cfg.CookieSecure {
		t.Error("want CookieSecure to default to false")
	}
}

func TestLoad_Host(t *testing.T) {
	t.Setenv("JWT_SECRET", genTestSecret(minJWTSecretLen))

	tests := map[string]string{
		"0.0.0.0": "0.0.0.0", // listening on every interface has to be asked for
		"::1":     "::1",
		"":        "127.0.0.1", // set but empty is the same as unset
	}
	for host, want := range tests {
		t.Run("HOST="+host, func(t *testing.T) {
			t.Setenv("HOST", host)
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.Host != want {
				t.Errorf("want Host = %q, got %q", want, cfg.Host)
			}
		})
	}
}

func TestLoad_JWTSecretLength(t *testing.T) {
	tests := []struct {
		name    string
		secret  string
		dev     string
		wantErr bool
	}{
		{"one short of the minimum", genTestSecret(minJWTSecretLen - 1), "", true},
		{"the minimum", genTestSecret(minJWTSecretLen), "", false},
		{"longer", genTestSecret(minJWTSecretLen * 2), "", false},
		{"short in dev mode", "dev", "true", false},
		{"short with dev mode off", "dev", "false", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("JWT_SECRET", tt.secret)
			t.Setenv("NAWA_DEV", tt.dev)

			_, err := Load()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Load() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && !strings.Contains(err.Error(), "openssl rand -hex 32") {
				t.Errorf("want the error to say how to generate a secret, got %q", err)
			}
		})
	}
}

func TestLoad_MissingJWTSecret(t *testing.T) {
	t.Setenv("NAWA_DEV", "true") // the secret is required even in dev mode

	t.Run("empty", func(t *testing.T) {
		t.Setenv("JWT_SECRET", "")
		if _, err := Load(); err == nil {
			t.Error("Load() with an empty JWT_SECRET: want an error, got nil")
		}
	})
	t.Run("unset", func(t *testing.T) {
		t.Setenv("JWT_SECRET", "") // registers the restore, then removes the variable
		if err := os.Unsetenv("JWT_SECRET"); err != nil {
			t.Fatalf("failed to unset JWT_SECRET: %v", err)
		}
		if _, err := Load(); err == nil {
			t.Error("Load() without JWT_SECRET: want an error, got nil")
		}
	})
}

func TestWarnings(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
		want int
	}{
		{"insecure cookie", Config{}, 1},
		{"secure cookie", Config{CookieSecure: true}, 0},
		{"insecure cookie in dev mode", Config{Dev: true}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.cfg.Warnings()
			if !cmp.Equal(tt.want, len(got)) {
				t.Errorf("want %d warnings, got %q", tt.want, got)
			}
			for _, w := range got {
				if !strings.Contains(w, "COOKIE_SECURE") {
					t.Errorf("want the warning to name COOKIE_SECURE, got %q", w)
				}
			}
		})
	}
}
