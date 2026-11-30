package config

import (
	"fmt"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/joho/godotenv"
)

// DefaultJWTSecret is the JWT_SECRET used when none is set. It is public, so production refuses to start with it.
const DefaultJWTSecret = "change-me-in-production"

type Config struct {
	Server   ServerConfig
	Database DatabaseConfig
	Auth     AuthConfig
	Legal    LegalConfig
	Security SecurityConfig
	Mail     MailConfig
	// Retention drives the data lifecycle jobs.
	Retention RetentionConfig
	// Telemetry drives OpenTelemetry traces and metrics (off by default).
	Telemetry TelemetryConfig
	// Internal drives the internal command API (/internal). It is mounted only when a token is set.
	Internal InternalConfig
}

// InternalConfig holds the secret of the internal command API used by the extracted services.
type InternalConfig struct {
	// Token (INTERNAL_API_TOKEN) authenticates the X-Internal-Token header. Empty leaves the group unmounted.
	Token string `env:"INTERNAL_API_TOKEN"`
}

type ServerConfig struct {
	Port           string   `env:"SERVER_PORT" envDefault:"8080"`
	Env            string   `env:"APP_ENV" envDefault:"development"`
	AllowedOrigins []string `env:"CORS_ALLOWED_ORIGIN" envDefault:"http://localhost:5173" envSeparator:","`
	// CorsAllowedOrigins (CORS_ALLOWED_ORIGINS) takes precedence over the legacy singular variable.
	CorsAllowedOrigins []string `env:"CORS_ALLOWED_ORIGINS" envSeparator:","`
	// ReadHeaderTimeout bounds the time a client has to send the request headers (slow header attacks).
	ReadHeaderTimeout time.Duration `env:"SERVER_READ_HEADER_TIMEOUT" envDefault:"5s"`
	ReadTimeout       time.Duration `env:"SERVER_READ_TIMEOUT" envDefault:"10s"`
	WriteTimeout      time.Duration `env:"SERVER_WRITE_TIMEOUT" envDefault:"10s"`
	// IdleTimeout closes keep-alive connections that stay unused.
	IdleTimeout     time.Duration `env:"SERVER_IDLE_TIMEOUT" envDefault:"120s"`
	ShutdownTimeout time.Duration `env:"SERVER_SHUTDOWN_TIMEOUT" envDefault:"15s"`
}

type DatabaseConfig struct {
	Host            string        `env:"DB_HOST" envDefault:"localhost"`
	Port            string        `env:"DB_PORT" envDefault:"5432"`
	User            string        `env:"DB_USER" envDefault:"corelog"`
	Password        string        `env:"DB_PASSWORD" envDefault:"corelog"`
	Name            string        `env:"DB_NAME" envDefault:"corelog"`
	SSLMode         string        `env:"DB_SSLMODE" envDefault:"disable"`
	MaxOpenConns    int           `env:"DB_MAX_OPEN_CONNS" envDefault:"25"`
	MaxIdleConns    int           `env:"DB_MAX_IDLE_CONNS" envDefault:"25"`
	ConnMaxLifetime time.Duration `env:"DB_CONN_MAX_LIFETIME" envDefault:"5m"`
	// SessionHost, SessionPort and SessionName (DB_SESSION_*) address the database for work that needs one
	// PostgreSQL session: advisory locks and LISTEN. Each falls back to the DB_* value when empty.
	SessionHost string `env:"DB_SESSION_HOST"`
	SessionPort string `env:"DB_SESSION_PORT"`
	SessionName string `env:"DB_SESSION_NAME"`
	// Pooler (DB_POOLER) is "none" (direct connection, default) or "pgbouncer" (transaction pooling).
	Pooler string `env:"DB_POOLER" envDefault:"none"`
}

func (d DatabaseConfig) DSN() string {
	return fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=%s",
		d.Host, d.Port, d.User, d.Password, d.Name, d.SSLMode,
	)
}

type AuthConfig struct {
	JWTSecret     string        `env:"JWT_SECRET" envDefault:"change-me-in-production"`
	JWTExpiration time.Duration `env:"JWT_EXPIRATION" envDefault:"24h"`
	// JWTJWKSURL is the JWKS endpoint of the auth service. Its ES256 keys verify access tokens; the set is cached,
	// refreshed on unknown key identifiers and kept for at most one hour when the endpoint fails.
	JWTJWKSURL string `env:"JWT_JWKS_URL"`
	// JWTPublicKeysPEM is a static list of PEM "PUBLIC KEY" blocks (P-256) for tests and bootstrap. Use either
	// this or JWT_JWKS_URL.
	JWTPublicKeysPEM string `env:"JWT_PUBLIC_KEYS_PEM"`
	// JWTJWKSHTTPAllowedHosts lists the host names that JWT_JWKS_URL may use over plain http, for the internal
	// network of a container platform. Exact names only; empty keeps the https-or-loopback rule.
	JWTJWKSHTTPAllowedHosts string `env:"JWT_JWKS_HTTP_ALLOWED_HOSTS"`
	// TwoFactorEncryptionKey is a base64 encoded 32 byte key for the stored TOTP secrets. When empty, a key is
	// derived from JWTSecret in development; outside development the server refuses to start without it.
	TwoFactorEncryptionKey string `env:"TWO_FACTOR_ENCRYPTION_KEY"`
}

// LegalConfig controls how the legal consent requirement is enforced after login.
type LegalConfig struct {
	// Enforcement is "warn" (default: pending consents are only reported) or "block" (authenticated calls other
	// than the consent endpoints answer 403 legal.consent_pending until the user accepts).
	Enforcement string `env:"LEGAL_ENFORCEMENT" envDefault:"warn"`
}

func Load() (*Config, error) {
	_ = godotenv.Load()

	cfg := &Config{}
	if err := env.Parse(cfg); err != nil {
		return nil, fmt.Errorf("config: parse: %w", err)
	}

	if err := cfg.Telemetry.Validate(); err != nil {
		return nil, err
	}

	if err := cfg.Retention.Validate(); err != nil {
		return nil, err
	}

	cfg.Database.applyPoolerDefaults()
	if err := cfg.Database.validateDatabase(); err != nil {
		return nil, err
	}

	if err := cfg.Auth.validateJWTSecret(cfg.Server.IsProduction()); err != nil {
		return nil, err
	}

	return cfg, nil
}

// validateJWTSecret refuses an empty or the default JWT secret in production, where tokens signed with a public
// key would be forgeable. Development and test stacks keep the default so they start without configuration.
func (a AuthConfig) validateJWTSecret(production bool) error {
	if !production {
		return nil
	}
	secret := strings.TrimSpace(a.JWTSecret)
	if secret == "" || secret == DefaultJWTSecret {
		return fmt.Errorf("config: JWT_SECRET must be set to a value other than %q when APP_ENV is production", DefaultJWTSecret)
	}
	return nil
}
