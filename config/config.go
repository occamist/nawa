package config

import (
	"errors"
	"fmt"
	"strings"

	"github.com/caarlos0/env/v11"

	"github.com/occamist/nawa/secrets"
)

type Config struct {
	JWTSecret     string `env:"JWT_SECRET,required,notEmpty"`
	EncryptionKey string `env:"ENCRYPTION_KEY,required,notEmpty"` // encrypts stack env values only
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

// validate rejects a JWT secret that is too short to sign tokens safely, and an encryption key
// that is unusable or shared with the JWT secret.
func (c Config) validate() error {
	if !c.Dev && len(c.JWTSecret) < minJWTSecretLen {
		return fmt.Errorf(`JWT_SECRET must be at least %d characters, generate one with: "openssl rand -hex 32"`, minJWTSecretLen)
	}
	if _, err := secrets.New(c.EncryptionKey); err != nil {
		return fmt.Errorf(`ENCRYPTION_KEY is invalid, generate one with "openssl rand -hex 32": %w`, err)
	}
	// ignoring case, as the same hex digits in another case are the same key
	if strings.EqualFold(c.EncryptionKey, c.JWTSecret) {
		return errors.New("ENCRYPTION_KEY must not be the same as JWT_SECRET")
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
