// Package config loads service configuration from environment variables
// with command-line flag overrides. Priority (highest first): flags > env > defaults.
//
// The library `envconfig` is intentionally kept instead of viper: we have ~15
// parameters, no hot reload and no multi-format requirements, so a single struct
// tag per field is the cheapest and clearest option.
package config

import (
	"flag"
	"fmt"
	"time"

	"github.com/kelseyhightower/envconfig"
)

// Config is the aggregated service configuration.
type Config struct {
	GRPCPort int `envconfig:"GRPC_PORT" default:"50051"`
	HTTPPort int `envconfig:"HTTP_PORT" default:"8080"`

	DB DB `envconfig:"DB"`

	Grinex Grinex `envconfig:"GRINEX"`

	OTLPEndpoint string `envconfig:"OTEL_EXPORTER_OTLP_ENDPOINT" default:""`
	LogLevel     string `envconfig:"LOG_LEVEL" default:"info"`
	LogEncoding  string `envconfig:"LOG_ENCODING" default:"json"` // "json" or "console"

	ShutdownTimeout time.Duration `envconfig:"SHUTDOWN_TIMEOUT" default:"10s"`
}

// DB holds PostgreSQL connection settings.
type DB struct {
	Host     string `envconfig:"HOST" default:"localhost"`
	Port     int    `envconfig:"PORT" default:"5432"`
	User     string `envconfig:"USER" default:"app"`
	Password string `envconfig:"PASSWORD" default:"app"`
	Name     string `envconfig:"NAME" default:"rates"`
	SSLMode  string `envconfig:"SSLMODE" default:"disable"`
}

// DSN returns a libpq-style connection string for pgx.
func (d DB) DSN() string {
	return fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=%s",
		d.Host, d.Port, d.User, d.Password, d.Name, d.SSLMode,
	)
}

// Grinex holds the exchange HTTP client settings.
type Grinex struct {
	BaseURL string        `envconfig:"BASE_URL" default:"https://grinex.io"`
	Market  string        `envconfig:"MARKET" default:"usdta7a5"`
	Timeout time.Duration `envconfig:"TIMEOUT" default:"5s"`
}

// Load reads configuration from env and applies flag overrides.
// Flags intentionally mirror env names (kebab-case) to avoid surprises.
func Load(args []string) (Config, error) {
	var cfg Config
	if err := envconfig.Process("", &cfg); err != nil {
		return Config{}, fmt.Errorf("process env: %w", err)
	}

	fs := flag.NewFlagSet("grinex-rate-service", flag.ContinueOnError)
	fs.IntVar(&cfg.GRPCPort, "grpc-port", cfg.GRPCPort, "gRPC server port")
	fs.IntVar(&cfg.HTTPPort, "http-port", cfg.HTTPPort, "HTTP server port (metrics, health)")

	fs.StringVar(&cfg.DB.Host, "db-host", cfg.DB.Host, "PostgreSQL host")
	fs.IntVar(&cfg.DB.Port, "db-port", cfg.DB.Port, "PostgreSQL port")
	fs.StringVar(&cfg.DB.User, "db-user", cfg.DB.User, "PostgreSQL user")
	fs.StringVar(&cfg.DB.Password, "db-password", cfg.DB.Password, "PostgreSQL password")
	fs.StringVar(&cfg.DB.Name, "db-name", cfg.DB.Name, "PostgreSQL database name")
	fs.StringVar(&cfg.DB.SSLMode, "db-sslmode", cfg.DB.SSLMode, "PostgreSQL sslmode")

	fs.StringVar(&cfg.Grinex.BaseURL, "grinex-base-url", cfg.Grinex.BaseURL, "Grinex API base URL")
	fs.StringVar(&cfg.Grinex.Market, "grinex-market", cfg.Grinex.Market, "default Grinex market")
	fs.DurationVar(&cfg.Grinex.Timeout, "grinex-timeout", cfg.Grinex.Timeout, "Grinex HTTP timeout")

	fs.StringVar(&cfg.OTLPEndpoint, "otlp-endpoint", cfg.OTLPEndpoint, "OTLP HTTP endpoint; disables tracing if empty")
	fs.StringVar(&cfg.LogLevel, "log-level", cfg.LogLevel, "log level: debug, info, warn, error")
	fs.StringVar(&cfg.LogEncoding, "log-encoding", cfg.LogEncoding, "log encoding: json or console")

	fs.DurationVar(&cfg.ShutdownTimeout, "shutdown-timeout", cfg.ShutdownTimeout, "graceful shutdown timeout")

	if err := fs.Parse(args); err != nil {
		return Config{}, fmt.Errorf("parse flags: %w", err)
	}
	return cfg, nil
}
