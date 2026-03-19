package gateway

import (
	"context"
	"time"

	"github.com/captain/x402-payment/internal/audit"
	"github.com/captain/x402-payment/internal/ledger"
	"github.com/captain/x402-payment/internal/provider"
	"github.com/captain/x402-payment/internal/registry"
	x402facade "github.com/captain/x402-payment/internal/x402"
	"github.com/gin-gonic/gin"
)

// RouteMatcher resolves a published route from the external method/path pair.
type RouteMatcher interface {
	Match(ctx context.Context, method, path string) (registry.PublishedRoute, error)
	GetByProviderInterface(ctx context.Context, providerID, interfaceID string) (registry.PublishedRoute, error)
}

// Handler hosts the relay path and orchestrates x402 verification and settlement.
type Handler struct {
	matcher                  RouteMatcher
	payments                 *x402facade.Service
	providers                *provider.Adapter
	audit                    audit.AuditSink
	ledger                   ledger.LedgerWriter
	readOnlyResultTTL        time.Duration
	idempotentWriteResultTTL time.Duration
}

func NewHandler(matcher RouteMatcher, payments *x402facade.Service, providers *provider.Adapter, auditSink audit.AuditSink, ledgerWriter ledger.LedgerWriter) *Handler {
	return &Handler{
		matcher:                  matcher,
		payments:                 payments,
		providers:                providers,
		audit:                    auditSink,
		ledger:                   ledgerWriter,
		readOnlyResultTTL:        7 * 24 * time.Hour,
		idempotentWriteResultTTL: 30 * 24 * time.Hour,
	}
}

func (h *Handler) WithResultRetention(readOnlyTTL, idempotentWriteTTL time.Duration) *Handler {
	if readOnlyTTL >= 0 {
		h.readOnlyResultTTL = readOnlyTTL
	}
	if idempotentWriteTTL >= 0 {
		h.idempotentWriteResultTTL = idempotentWriteTTL
	}
	return h
}

func (h *Handler) RegisterRoutes(group *gin.RouterGroup) {
	group.Any("/*path", h.relay)
}
