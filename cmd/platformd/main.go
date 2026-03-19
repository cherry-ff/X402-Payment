package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"os/signal"
	"syscall"

	"github.com/captain/x402-payment/internal/audit"
	"github.com/captain/x402-payment/internal/config"
	"github.com/captain/x402-payment/internal/control"
	"github.com/captain/x402-payment/internal/gateway"
	"github.com/captain/x402-payment/internal/ledger"
	"github.com/captain/x402-payment/internal/provider"
	"github.com/captain/x402-payment/internal/reconcile"
	"github.com/captain/x402-payment/internal/registry"
	x402facade "github.com/captain/x402-payment/internal/x402"
	appmigrations "github.com/captain/x402-payment/migrations"
	"github.com/gin-gonic/gin"
	_ "github.com/go-sql-driver/mysql"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	router := gin.New()
	router.Use(gin.Logger(), gin.Recovery())

	payments := x402facade.NewServiceWithConfig(cfg.X402Network, cfg.FacilitatorURL)
	if err := payments.Initialize(context.Background()); err != nil {
		log.Printf("x402 relay warmup unavailable: %v", err)
	}
	providers := provider.NewAdapter(nil, provider.Config{
		AllowPrivateUpstreams: cfg.DevAllowPrivateUpstreams,
		AllowHTTPUpstreams:    cfg.DevAllowPrivateUpstreams,
	})
	db, err := openMySQL(cfg)
	if err != nil {
		log.Fatalf("open mysql: %v", err)
	}
	if db != nil {
		defer db.Close()
		if err := appmigrations.Apply(context.Background(), db); err != nil {
			log.Fatalf("apply mysql migrations: %v", err)
		}
	}
	registerSystemRoutes(router, cfg, db, payments)

	var routeIndex registry.RouteIndex
	if db != nil {
		routeIndex = registry.NewMySQLRouteIndex(db)
	} else {
		routeIndex = registry.NewInMemoryRouteIndex()
	}
	validator := registry.NewValidator(cfg.X402Network)
	publisher := registry.NewPublisher(validator, routeIndex)
	var (
		ledgerWriter ledger.LedgerWriter
		auditSink    audit.AuditSink
	)
	if db != nil {
		ledgerWriter = ledger.NewMySQLStore(db)
		auditSink = audit.NewMySQLSink(db)
	} else {
		ledgerWriter = ledger.NewMemoryStore()
		auditSink = audit.NewMemorySink()
	}

	var (
		providerService control.ProviderService
		manifestService control.ManifestService
		ledgerService   control.LedgerService
		auditService    control.AuditQueryService
		authenticator   control.Authenticator
		controlHandler  *control.Handler
	)
	if db != nil {
		mysqlService := registry.NewMySQLService(db, publisher, auditSink)
		providerService = mysqlService
		manifestService = mysqlService
		ledgerService = mysqlService
		auditService = mysqlService
		authenticator = mysqlService
		controlHandler = control.NewHandler(providerService, manifestService, ledgerService, auditService, authenticator).
			WithProviderRegistrationToken(cfg.ProviderRegistrationToken).
			WithAdminMetricsProvider(func(ctx context.Context) (any, error) {
				return mysqlService.AdminMetrics(ctx)
			})
	} else {
		memoryAuditSink, _ := auditSink.(*audit.MemorySink)
		memoryLedgerStore, _ := ledgerWriter.(*ledger.MemoryStore)
		memoryService := registry.NewMemoryService(publisher, auditSink, memoryAuditSink, memoryLedgerStore)
		providerService = memoryService
		manifestService = memoryService
		ledgerService = memoryService
		auditService = memoryService
		authenticator = memoryService
		controlHandler = control.NewHandler(providerService, manifestService, ledgerService, auditService, authenticator).
			WithProviderRegistrationToken(cfg.ProviderRegistrationToken).
			WithAdminMetricsProvider(func(ctx context.Context) (any, error) {
				return memoryService.AdminMetrics(ctx)
			})
	}

	platform := router.Group("/platform")

	relayHandler := gateway.NewHandler(routeIndex, payments, providers, auditSink, ledgerWriter).
		WithResultRetention(cfg.ReadOnlyResultTTL, cfg.IdempotentWriteResultTTL)
	relay := router.Group("/relay")
	relayHandler.RegisterRoutes(relay)

	server := &http.Server{
		Addr:    cfg.HTTPAddr,
		Handler: router,
	}

	shutdownCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	var recoveryMonitor *providerManagedRecoveryMonitor
	var reconcileService *reconcile.Service
	if db != nil {
		reconcileService = reconcile.NewService(db, auditSink)
		recoveryMonitor = startProviderManagedRecoveryLoop(
			shutdownCtx,
			reconcileService,
			relayHandler,
			cfg.ProviderManagedRecoveryInterval,
			cfg.ProviderManagedRecoveryBatchSize,
		)
		startPendingReservationCleanupLoop(
			shutdownCtx,
			reconcileService,
			cfg.PendingCleanupInterval,
			cfg.PendingCleanupBatchSize,
		)
	}
	if recoveryMonitor != nil {
		controlHandler.WithProviderManagedRecoveryStatusProvider(recoveryMonitor.Snapshot)
	}
	controlHandler.RegisterRoutes(platform)
	controlHandler.RegisterAdminRoutes(platform.Group("/admin"), cfg.PlatformAdminToken)

	go func() {
		<-shutdownCtx.Done()
		ctx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			log.Printf("shutdown error: %v", err)
		}
	}()

	log.Printf("platformd listening on %s", cfg.HTTPAddr)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("run server: %v", err)
	}
}

func openMySQL(cfg config.Config) (*sql.DB, error) {
	dsn := cfg.MySQLDSN
	if dsn == "" {
		return nil, nil
	}

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(cfg.MySQLMaxOpenConns)
	db.SetMaxIdleConns(cfg.MySQLMaxIdleConns)
	db.SetConnMaxLifetime(cfg.MySQLConnMaxLifetime)
	db.SetConnMaxIdleTime(cfg.MySQLConnMaxIdleTime)
	if err := db.PingContext(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}
