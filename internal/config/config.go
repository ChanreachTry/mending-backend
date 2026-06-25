package config

import (
	"fmt"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/joho/godotenv"
)

type Config struct {
	Server   ServerConfig
	Database DatabaseConfig
	Auth     AuthConfig
	OAuth    OAuthConfig
	Storage  StorageConfig
	Email    EmailConfig
}

type EmailConfig struct {
	Host      string `env:"BREVO_SMTP_HOST" envDefault:"smtp-relay.brevo.com"`
	Port      int    `env:"BREVO_SMTP_PORT" envDefault:"587"`
	Login     string `env:"BREVO_SMTP_LOGIN,required"`
	Password  string `env:"BREVO_SMTP_PASSWORD,required"`
	FromEmail string `env:"BREVO_FROM_EMAIL,required"`
	FromName  string `env:"BREVO_FROM_NAME" envDefault:"Mending"`
}

type StorageConfig struct {
	Endpoint  string `env:"STORAGE_ENDPOINT,required"`
	AccessKey string `env:"STORAGE_ACCESS_KEY,required"`
	SecretKey string `env:"STORAGE_SECRET_KEY,required"`
	Bucket    string `env:"STORAGE_BUCKET,required"`
	Region    string `env:"STORAGE_REGION,required"`
	PublicURL string `env:"STORAGE_PUBLIC_URL,required"`
}

type ServerConfig struct {
	Env             string        `env:"APP_ENV" envDefault:"development"`
	Port            string        `env:"SERVER_PORT" envDefault:"8080"`
	ReadTimeout     time.Duration `env:"SERVER_READ_TIMEOUT" envDefault:"5s"`
	WriteTimeout    time.Duration `env:"SERVER_WRITE_TIMEOUT" envDefault:"10s"`
	IdleTimeout     time.Duration `env:"SERVER_IDLE_TIMEOUT" envDefault:"120s"`
	ShutdownTimeout time.Duration `env:"SERVER_SHUTDOWN_TIMEOUT" envDefault:"15s"`
	AllowedOrigins  []string      `env:"ALLOWED_ORIGINS" envSeparator:","`
	FrontendURL     string        `env:"FRONTEND_URL" envDefault:"http://localhost:3000"`
	AdminURL        string        `env:"ADMIN_URL" envDefault:""`
	CookieDomain    string        `env:"COOKIE_DOMAIN" envDefault:""`
}

type DatabaseConfig struct {
	DSN             string        `env:"DATABASE_URL"`
	MaxConns        int32         `env:"DATABASE_MAX_CONNS" envDefault:"25"`
	MinConns        int32         `env:"DATABASE_MIN_CONNS" envDefault:"5"`
	MaxConnLifetime time.Duration `env:"DATABASE_MAX_CONN_LIFETIME" envDefault:"1h"`
	MaxIdleTime     time.Duration `env:"DATABASE_MAX_IDLE_TIME" envDefault:"30m"`
	StartupTimeout  time.Duration `env:"DATABASE_STARTUP_TIMEOUT" envDefault:"30s"`
}

type AuthConfig struct {
	JWTSecret               string        `env:"JWT_SECRET"`
	AccessTokenTTL          time.Duration `env:"ACCESS_TOKEN_TTL" envDefault:"15m"`
	RefreshTokenTTL         time.Duration `env:"REFRESH_TOKEN_TTL" envDefault:"168h"`
	RefreshTokenRenewBefore time.Duration `env:"REFRESH_TOKEN_RENEW_BEFORE" envDefault:"24h"`
}

func Load() (*Config, error) {
	_ = godotenv.Load() // Load .env file if it exists, ignore error if not

	cfg := &Config{}
	if err := env.Parse(cfg); err != nil {
		return nil, fmt.Errorf("parse environment variables: %w", err)
	}

	// Validate required fields
	if len(cfg.Server.AllowedOrigins) == 0 {
		return nil, fmt.Errorf("ALLOWED_ORIGINS is required and must contain at least one origin")
	}
	if cfg.Database.DSN == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}
	if len(cfg.Auth.JWTSecret) < 32 {
		return nil, fmt.Errorf("JWT_SECRET is required and must be at least 32 characters long")
	}
	if cfg.OAuth.Google.ClientID == "" || cfg.OAuth.Google.ClientSecret == "" || cfg.OAuth.Google.RedirectURL == "" {
		return nil, fmt.Errorf("GOOGLE_CLIENT_ID, GOOGLE_CLIENT_SECRET, and GOOGLE_REDIRECT_URL are required for Google OAuth")
	}
	return cfg, nil
}
