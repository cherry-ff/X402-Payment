package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config contains the Phase 1 runtime configuration for the Go platform.
type Config struct {
	HTTPAddr                         string
	MySQLDSN                         string
	MySQLMaxOpenConns                int
	MySQLMaxIdleConns                int
	MySQLConnMaxLifetime             time.Duration
	MySQLConnMaxIdleTime             time.Duration
	X402Network                      string
	FacilitatorURL                   string
	PlatformAdminToken               string
	ProviderRegistrationToken        string
	DevAllowPrivateUpstreams         bool
	ReadOnlyResultTTL                time.Duration
	IdempotentWriteResultTTL         time.Duration
	ProviderManagedRecoveryInterval  time.Duration
	ProviderManagedRecoveryBatchSize int
	PendingCleanupInterval           time.Duration
	PendingCleanupBatchSize          int
	ShutdownTimeout                  time.Duration
}

// Load reads configuration from environment variables and applies sane defaults.
func Load() (Config, error) {
	cfg := Config{
		HTTPAddr:                         envOrDefault("HTTP_ADDR", ":8080"),
		MySQLDSN:                         envOrDefault("MYSQL_DSN", ""),
		X402Network:                      envOrDefault("X402_NETWORK", "eip155:84532"),
		FacilitatorURL:                   envOrDefault("X402_FACILITATOR_URL", ""),
		PlatformAdminToken:               envOrDefault("PLATFORM_ADMIN_TOKEN", ""),
		ProviderRegistrationToken:        envOrDefault("PROVIDER_REGISTRATION_TOKEN", ""),
		MySQLMaxOpenConns:                20,
		MySQLMaxIdleConns:                10,
		MySQLConnMaxLifetime:             5 * time.Minute,
		MySQLConnMaxIdleTime:             1 * time.Minute,
		ReadOnlyResultTTL:                7 * 24 * time.Hour,
		IdempotentWriteResultTTL:         30 * 24 * time.Hour,
		ProviderManagedRecoveryInterval:  30 * time.Second,
		ProviderManagedRecoveryBatchSize: 25,
		PendingCleanupInterval:           60 * time.Second,
		PendingCleanupBatchSize:          100,
		ShutdownTimeout:                  10 * time.Second,
	}

	allowPrivate, err := parseBoolEnv("DEV_ALLOW_PRIVATE_UPSTREAMS", false)
	if err != nil {
		return Config{}, err
	}
	cfg.DevAllowPrivateUpstreams = allowPrivate

	maxOpenConns, err := parseIntEnv("MYSQL_MAX_OPEN_CONNS", cfg.MySQLMaxOpenConns)
	if err != nil {
		return Config{}, err
	}
	maxIdleConns, err := parseIntEnv("MYSQL_MAX_IDLE_CONNS", cfg.MySQLMaxIdleConns)
	if err != nil {
		return Config{}, err
	}
	connMaxLifetimeSeconds, err := parseIntEnv("MYSQL_CONN_MAX_LIFETIME_SECONDS", int(cfg.MySQLConnMaxLifetime/time.Second))
	if err != nil {
		return Config{}, err
	}
	connMaxIdleTimeSeconds, err := parseIntEnv("MYSQL_CONN_MAX_IDLE_TIME_SECONDS", int(cfg.MySQLConnMaxIdleTime/time.Second))
	if err != nil {
		return Config{}, err
	}
	shutdownTimeoutSeconds, err := parseIntEnv("SHUTDOWN_TIMEOUT_SECONDS", int(cfg.ShutdownTimeout/time.Second))
	if err != nil {
		return Config{}, err
	}
	readOnlyResultTTLSeconds, err := parseIntEnv("RESULT_TTL_READ_ONLY_SECONDS", int(cfg.ReadOnlyResultTTL/time.Second))
	if err != nil {
		return Config{}, err
	}
	idempotentWriteResultTTLSeconds, err := parseIntEnv("RESULT_TTL_IDEMPOTENT_WRITE_SECONDS", int(cfg.IdempotentWriteResultTTL/time.Second))
	if err != nil {
		return Config{}, err
	}
	providerManagedRecoveryIntervalSeconds, err := parseIntEnv("PROVIDER_MANAGED_RECOVERY_INTERVAL_SECONDS", int(cfg.ProviderManagedRecoveryInterval/time.Second))
	if err != nil {
		return Config{}, err
	}
	providerManagedRecoveryBatchSize, err := parseIntEnv("PROVIDER_MANAGED_RECOVERY_BATCH_SIZE", cfg.ProviderManagedRecoveryBatchSize)
	if err != nil {
		return Config{}, err
	}
	pendingCleanupIntervalSeconds, err := parseIntEnv("PENDING_RESERVATION_CLEANUP_INTERVAL_SECONDS", int(cfg.PendingCleanupInterval/time.Second))
	if err != nil {
		return Config{}, err
	}
	pendingCleanupBatchSize, err := parseIntEnv("PENDING_RESERVATION_CLEANUP_BATCH_SIZE", cfg.PendingCleanupBatchSize)
	if err != nil {
		return Config{}, err
	}
	cfg.MySQLMaxOpenConns = maxOpenConns
	cfg.MySQLMaxIdleConns = maxIdleConns
	cfg.MySQLConnMaxLifetime = time.Duration(connMaxLifetimeSeconds) * time.Second
	cfg.MySQLConnMaxIdleTime = time.Duration(connMaxIdleTimeSeconds) * time.Second
	cfg.ReadOnlyResultTTL = time.Duration(readOnlyResultTTLSeconds) * time.Second
	cfg.IdempotentWriteResultTTL = time.Duration(idempotentWriteResultTTLSeconds) * time.Second
	cfg.ProviderManagedRecoveryInterval = time.Duration(providerManagedRecoveryIntervalSeconds) * time.Second
	cfg.ProviderManagedRecoveryBatchSize = providerManagedRecoveryBatchSize
	cfg.PendingCleanupInterval = time.Duration(pendingCleanupIntervalSeconds) * time.Second
	cfg.PendingCleanupBatchSize = pendingCleanupBatchSize
	cfg.ShutdownTimeout = time.Duration(shutdownTimeoutSeconds) * time.Second

	if strings.TrimSpace(cfg.HTTPAddr) == "" {
		return Config{}, fmt.Errorf("HTTP_ADDR must not be empty")
	}
	if strings.TrimSpace(cfg.X402Network) == "" {
		return Config{}, fmt.Errorf("X402_NETWORK must not be empty")
	}
	if cfg.MySQLMaxOpenConns <= 0 {
		return Config{}, fmt.Errorf("MYSQL_MAX_OPEN_CONNS must be greater than 0")
	}
	if cfg.MySQLMaxIdleConns < 0 {
		return Config{}, fmt.Errorf("MYSQL_MAX_IDLE_CONNS must be greater than or equal to 0")
	}
	if cfg.MySQLMaxIdleConns > cfg.MySQLMaxOpenConns {
		return Config{}, fmt.Errorf("MYSQL_MAX_IDLE_CONNS must be less than or equal to MYSQL_MAX_OPEN_CONNS")
	}
	if cfg.MySQLConnMaxLifetime < 0 {
		return Config{}, fmt.Errorf("MYSQL_CONN_MAX_LIFETIME_SECONDS must be greater than or equal to 0")
	}
	if cfg.MySQLConnMaxIdleTime < 0 {
		return Config{}, fmt.Errorf("MYSQL_CONN_MAX_IDLE_TIME_SECONDS must be greater than or equal to 0")
	}
	if cfg.ReadOnlyResultTTL < 0 {
		return Config{}, fmt.Errorf("RESULT_TTL_READ_ONLY_SECONDS must be greater than or equal to 0")
	}
	if cfg.IdempotentWriteResultTTL < 0 {
		return Config{}, fmt.Errorf("RESULT_TTL_IDEMPOTENT_WRITE_SECONDS must be greater than or equal to 0")
	}
	if cfg.ProviderManagedRecoveryInterval < 0 {
		return Config{}, fmt.Errorf("PROVIDER_MANAGED_RECOVERY_INTERVAL_SECONDS must be greater than or equal to 0")
	}
	if cfg.ProviderManagedRecoveryBatchSize <= 0 {
		return Config{}, fmt.Errorf("PROVIDER_MANAGED_RECOVERY_BATCH_SIZE must be greater than 0")
	}
	if cfg.PendingCleanupInterval < 0 {
		return Config{}, fmt.Errorf("PENDING_RESERVATION_CLEANUP_INTERVAL_SECONDS must be greater than or equal to 0")
	}
	if cfg.PendingCleanupBatchSize <= 0 {
		return Config{}, fmt.Errorf("PENDING_RESERVATION_CLEANUP_BATCH_SIZE must be greater than 0")
	}
	if cfg.ShutdownTimeout <= 0 {
		return Config{}, fmt.Errorf("SHUTDOWN_TIMEOUT_SECONDS must be greater than 0")
	}

	return cfg, nil
}

func envOrDefault(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return value
}

func parseBoolEnv(key string, fallback bool) (bool, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}

	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("%s must be a boolean: %w", key, err)
	}
	return parsed, nil
}

func parseIntEnv(key string, fallback int) (int, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}

	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer: %w", key, err)
	}
	return parsed, nil
}
