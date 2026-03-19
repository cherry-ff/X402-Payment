package config

import (
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("HTTP_ADDR", "")
	t.Setenv("MYSQL_DSN", "")
	t.Setenv("X402_NETWORK", "")
	t.Setenv("X402_FACILITATOR_URL", "")
	t.Setenv("DEV_ALLOW_PRIVATE_UPSTREAMS", "")
	t.Setenv("PROVIDER_REGISTRATION_TOKEN", "")
	t.Setenv("MYSQL_MAX_OPEN_CONNS", "")
	t.Setenv("MYSQL_MAX_IDLE_CONNS", "")
	t.Setenv("MYSQL_CONN_MAX_LIFETIME_SECONDS", "")
	t.Setenv("MYSQL_CONN_MAX_IDLE_TIME_SECONDS", "")
	t.Setenv("SHUTDOWN_TIMEOUT_SECONDS", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("expected defaults to load, got %v", err)
	}

	if cfg.HTTPAddr != ":8080" {
		t.Fatalf("expected default HTTPAddr, got %q", cfg.HTTPAddr)
	}
	if cfg.X402Network != "eip155:84532" {
		t.Fatalf("expected default X402Network, got %q", cfg.X402Network)
	}
	if cfg.MySQLMaxOpenConns != 20 {
		t.Fatalf("expected default MySQLMaxOpenConns, got %d", cfg.MySQLMaxOpenConns)
	}
	if cfg.MySQLConnMaxLifetime != 5*time.Minute {
		t.Fatalf("expected default MySQLConnMaxLifetime, got %s", cfg.MySQLConnMaxLifetime)
	}
	if cfg.ProviderRegistrationToken != "" {
		t.Fatalf("expected empty ProviderRegistrationToken, got %q", cfg.ProviderRegistrationToken)
	}
	if cfg.PendingCleanupInterval != time.Minute {
		t.Fatalf("expected default PendingCleanupInterval, got %s", cfg.PendingCleanupInterval)
	}
	if cfg.PendingCleanupBatchSize != 100 {
		t.Fatalf("expected default PendingCleanupBatchSize, got %d", cfg.PendingCleanupBatchSize)
	}
}

func TestLoadRejectsInvalidBool(t *testing.T) {
	t.Setenv("DEV_ALLOW_PRIVATE_UPSTREAMS", "not-a-bool")

	if _, err := Load(); err == nil {
		t.Fatal("expected invalid bool env to fail")
	}
}

func TestLoadRejectsInvalidConnectionPoolConfig(t *testing.T) {
	t.Setenv("MYSQL_MAX_OPEN_CONNS", "5")
	t.Setenv("MYSQL_MAX_IDLE_CONNS", "6")

	if _, err := Load(); err == nil {
		t.Fatal("expected invalid pool config to fail")
	}
}
