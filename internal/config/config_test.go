package config

import (
	"testing"
)

func TestLoad_Defaults(t *testing.T) {
	t.Setenv("DB_HOST", "")
	t.Setenv("DB_USER", "")
	cfg, err := Load(nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.GRPCPort != 50051 {
		t.Errorf("GRPCPort = %d, want 50051", cfg.GRPCPort)
	}
	if cfg.Grinex.Market != "usdta7a5" {
		t.Errorf("market = %q, want usdta7a5", cfg.Grinex.Market)
	}
}

func TestLoad_EnvOverride(t *testing.T) {
	t.Setenv("GRPC_PORT", "60000")
	t.Setenv("GRINEX_MARKET", "btcusdt")
	cfg, err := Load(nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.GRPCPort != 60000 {
		t.Errorf("GRPCPort = %d, want 60000", cfg.GRPCPort)
	}
	if cfg.Grinex.Market != "btcusdt" {
		t.Errorf("market = %q, want btcusdt", cfg.Grinex.Market)
	}
}

func TestLoad_FlagOverridesEnv(t *testing.T) {
	t.Setenv("GRPC_PORT", "60000")
	cfg, err := Load([]string{"--grpc-port", "7000"})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.GRPCPort != 7000 {
		t.Errorf("GRPCPort = %d, want 7000", cfg.GRPCPort)
	}
}

func TestDB_DSN(t *testing.T) {
	db := DB{Host: "h", Port: 5432, User: "u", Password: "p", Name: "n", SSLMode: "disable"}
	want := "host=h port=5432 user=u password=p dbname=n sslmode=disable"
	if got := db.DSN(); got != want {
		t.Errorf("DSN = %q, want %q", got, want)
	}
}
