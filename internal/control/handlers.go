package control

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/captain/x402-payment/internal/registry"
	"github.com/gin-gonic/gin"
)

// ProviderService owns provider creation and pay-to whitelist updates.
type ProviderService interface {
	CreateProvider(ctx context.Context, input registry.Provider) (registry.Provider, string, error)
	ListProviders(ctx context.Context, query registry.ProviderQuery) ([]registry.Provider, error)
	GetProvider(ctx context.Context, providerID string) (registry.Provider, error)
	UpdateProviderStatus(ctx context.Context, providerID string, status registry.ProviderStatus) (registry.Provider, error)
	ListAPIKeys(ctx context.Context, providerID string) ([]registry.ProviderAPIKey, error)
	CreateAPIKey(ctx context.Context, providerID string, input registry.CreateAPIKeyInput) (registry.ProviderAPIKey, string, error)
	RotateAPIKey(ctx context.Context, providerID, currentKeyID string) (registry.ProviderAPIKey, string, error)
	RevokeAPIKey(ctx context.Context, providerID, keyID, reason string) error
	UpdatePayToAddresses(ctx context.Context, providerID string, addresses []string) error
}

// ManifestService owns manifest submission, listing, and publishing.
type ManifestService interface {
	SubmitManifest(ctx context.Context, manifest registry.PaidInterfaceManifest) (registry.PaidInterfaceManifest, error)
	ListManifests(ctx context.Context, providerID string) ([]registry.PaidInterfaceManifest, error)
	PublishManifest(ctx context.Context, providerID, interfaceID string) (registry.PublishedRoute, error)
	UnpublishManifest(ctx context.Context, providerID, interfaceID string) error
	ListPublishedRoutes(ctx context.Context, providerID string) ([]registry.PublishedRoute, error)
}

// LedgerService exposes provider-facing ledger queries.
type LedgerService interface {
	ListProviderLedger(ctx context.Context, providerID string, query registry.LedgerQuery) (any, error)
	GetProviderPayment(ctx context.Context, providerID, paymentID string) (any, error)
}

// AuditQueryService exposes provider-facing audit queries.
type AuditQueryService interface {
	ListProviderAudit(ctx context.Context, providerID string, query registry.AuditQuery) (any, error)
}

// Authenticator validates provider API keys for the control plane.
type Authenticator interface {
	AuthenticateProviderKey(ctx context.Context, rawKey string) (registry.ProviderAuth, error)
}

// Handler wires the control plane HTTP routes to the underlying services.
type Handler struct {
	providers         ProviderService
	manifests         ManifestService
	ledger            LedgerService
	audit             AuditQueryService
	auth              Authenticator
	registrationToken string
	recoveryStatus    func() any
	adminMetrics      func(context.Context) (any, error)
}

func NewHandler(providers ProviderService, manifests ManifestService, ledger LedgerService, auditQueries AuditQueryService, auth Authenticator) *Handler {
	return &Handler{
		providers: providers,
		manifests: manifests,
		ledger:    ledger,
		audit:     auditQueries,
		auth:      auth,
	}
}

func (h *Handler) WithProviderRegistrationToken(token string) *Handler {
	h.registrationToken = strings.TrimSpace(token)
	return h
}

func (h *Handler) WithProviderManagedRecoveryStatusProvider(provider func() any) *Handler {
	h.recoveryStatus = provider
	return h
}

func (h *Handler) WithAdminMetricsProvider(provider func(context.Context) (any, error)) *Handler {
	h.adminMetrics = provider
	return h
}

func (h *Handler) RegisterRoutes(group *gin.RouterGroup) {
	group.POST("/providers", h.createProvider)

	readProtected := group.Group("")
	readProtected.Use(h.requireProviderAuth(registry.APIKeyScopeRead))
	readProtected.GET("/providers/:providerID", h.getProvider)
	readProtected.GET("/providers/:providerID/manifests", h.listManifests)
	readProtected.GET("/providers/:providerID/routes", h.listRoutes)
	readProtected.GET("/providers/:providerID/ledger", h.getLedger)
	readProtected.GET("/providers/:providerID/payments/:paymentID", h.getPayment)
	readProtected.GET("/providers/:providerID/audit", h.getAudit)

	writeProtected := group.Group("")
	writeProtected.Use(h.requireProviderAuth(registry.APIKeyScopeWrite))
	writeProtected.POST("/providers/:providerID/manifests", h.submitManifest)
	writeProtected.POST("/providers/:providerID/manifests/:interfaceID/publish", h.publishManifest)
	writeProtected.POST("/providers/:providerID/manifests/:interfaceID/unpublish", h.unpublishManifest)
	writeProtected.GET("/providers/:providerID/api-keys", h.listAPIKeys)
	writeProtected.POST("/providers/:providerID/api-keys", h.createAPIKey)
	writeProtected.DELETE("/providers/:providerID/api-keys/:keyID", h.revokeAPIKey)
	writeProtected.POST("/providers/:providerID/api-key/rotate", h.rotateAPIKey)
	writeProtected.PUT("/providers/:providerID/pay-to-addresses", h.updatePayToAddresses)
}

func respondJSONError(c *gin.Context, status int, code, detail string) {
	c.JSON(status, gin.H{
		"error": gin.H{
			"code":   code,
			"detail": detail,
		},
	})
}

func respondNotImplemented(c *gin.Context, feature string) {
	respondJSONError(c, http.StatusNotImplemented, "not_implemented", feature+" is not wired yet")
}

func respondServiceError(c *gin.Context, code string, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, registry.ErrProviderNotFound), errors.Is(err, registry.ErrManifestNotFound), errors.Is(err, registry.ErrPaymentNotFound), errors.Is(err, registry.ErrRouteNotFound):
		status = http.StatusNotFound
	case errors.Is(err, registry.ErrRouteConflict):
		status = http.StatusConflict
	case errors.Is(err, registry.ErrAPIKeyNotFound):
		status = http.StatusNotFound
	case errors.Is(err, registry.ErrAPIKeyAlreadyRevoked),
		errors.Is(err, registry.ErrCannotRevokeLastWriteKey):
		status = http.StatusConflict
	case errors.Is(err, registry.ErrProviderNotActive):
		status = http.StatusConflict
	case errors.Is(err, registry.ErrDefaultPayToNotAllowed),
		errors.Is(err, registry.ErrInvalidProviderInput),
		errors.Is(err, registry.ErrInvalidCursor),
		errors.Is(err, registry.ErrInvalidProviderStatus),
		errors.Is(err, registry.ErrInvalidAPIKeyScope),
		errors.Is(err, registry.ErrPayToNotAllowed),
		errors.Is(err, registry.ErrUnsupportedInterfaceType),
		errors.Is(err, registry.ErrUnsupportedExecutionMode),
		errors.Is(err, registry.ErrUnsupportedAuthMode),
		errors.Is(err, registry.ErrInvalidPublicPath),
		errors.Is(err, registry.ErrNetworkMismatch),
		errors.Is(err, registry.ErrPaymentIdentifierMissing),
		errors.Is(err, registry.ErrUnsupportedPayoutMode):
		status = http.StatusBadRequest
	}
	respondJSONError(c, status, code, err.Error())
}

func (h *Handler) requireProviderAuth(requiredScope registry.APIKeyScope) gin.HandlerFunc {
	return func(c *gin.Context) {
		if h.auth == nil {
			respondNotImplemented(c, "provider auth")
			c.Abort()
			return
		}

		header := strings.TrimSpace(c.GetHeader("Authorization"))
		if header == "" {
			respondJSONError(c, http.StatusUnauthorized, "missing_authorization", "Authorization header is required")
			c.Abort()
			return
		}
		if !strings.HasPrefix(strings.ToLower(header), "bearer ") {
			respondJSONError(c, http.StatusUnauthorized, "invalid_authorization", "Authorization must use Bearer token")
			c.Abort()
			return
		}

		token := strings.TrimSpace(header[len("Bearer "):])
		authn, err := h.auth.AuthenticateProviderKey(c.Request.Context(), token)
		if err != nil {
			status := http.StatusUnauthorized
			if errors.Is(err, registry.ErrProviderIDMismatch) {
				status = http.StatusForbidden
			}
			respondJSONError(c, status, "provider_auth_failed", err.Error())
			c.Abort()
			return
		}

		if !authn.Allows(requiredScope) {
			respondJSONError(c, http.StatusForbidden, "insufficient_scope", "api key does not have the required scope")
			c.Abort()
			return
		}

		providerID := authn.ProviderID
		if routeProviderID := c.Param("providerID"); routeProviderID != "" && routeProviderID != providerID {
			respondJSONError(c, http.StatusForbidden, "provider_mismatch", "api key cannot access another provider")
			c.Abort()
			return
		}

		c.Set("provider_id", providerID)
		c.Set("provider_auth", authn)
		c.Next()
	}
}
