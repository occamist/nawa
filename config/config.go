package config

import (
	"fmt"

	"github.com/caarlos0/env/v11"
)

type Config struct {
	JWTSecret     string `env:"JWT_SECRET,required,notEmpty"`
	CookieSecure  bool   `env:"COOKIE_SECURE" envDefault:"false"`
	AdminUsername string `env:"ADMIN_USERNAME" envDefault:"admin"`
	AdminPassword string `env:"ADMIN_PASSWORD"`
	Host          string `env:"HOST" envDefault:"127.0.0.1"` // use 0.0.0.0 to listen on every interface
	Port          string `env:"PORT" envDefault:"5555"`
	DataDir       string `env:"DATA_DIR" envDefault:"data"`
	DiskPath      string `env:"DISK_PATH" envDefault:"/"`
	CookieName    string `env:"COOKIE_NAME" envDefault:"nawa_token"`

	// Dev mode instead of serving the built production web-dist.
	Dev bool `env:"NAWA_DEV"`
}

// Load reads the configuration from the environment and validates the values.
func Load() (Config, error) {
	cfg, err := env.ParseAs[Config]()
	if err != nil {
		return Config{}, fmt.Errorf("parse environment: %w", err)
	}
	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// the shortest JWT_SECRET accepted outside dev mode, the length of `openssl rand -hex 32`.
const minJWTSecretLen = 64

// validate rejects a JWT secret that is too short to sign tokens safely.
func (c Config) validate() error {
	if !c.Dev && len(c.JWTSecret) < minJWTSecretLen {
		return fmt.Errorf(`JWT_SECRET must be at least %d characters, generate one with: "openssl rand -hex 32"`, minJWTSecretLen)
	}
	return nil
}

// Warnings lists settings that are allowed but unsafe, for the caller to log at startup.
func (c Config) Warnings() []string {
	var warnings []string
	if !c.CookieSecure && !c.Dev {
		warnings = append(warnings, "COOKIE_SECURE is false, so the session cookie is also sent over plain HTTP, set COOKIE_SECURE=true when serving over HTTPS")
	}
	return warnings
}
