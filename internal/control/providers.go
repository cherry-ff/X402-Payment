package control

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/captain/x402-payment/internal/audit"
	"github.com/captain/x402-payment/internal/registry"
	"github.com/gin-gonic/gin"
)

type updatePayToAddressesRequest struct {
	Addresses []string `json:"addresses"`
}

type createAPIKeyRequest struct {
	Label  string   `json:"label"`
	Scopes []string `json:"scopes"`
}

func (h *Handler) createProvider(c *gin.Context) {
	if h.providers == nil {
		respondNotImplemented(c, "provider creation")
		return
	}
	if strings.TrimSpace(h.registrationToken) != "" {
		token := strings.TrimSpace(c.GetHeader("X-Provider-Registration-Token"))
		if token == "" {
			respondJSONError(c, http.StatusUnauthorized, "missing_registration_token", "X-Provider-Registration-Token header is required")
			return
		}
		if token != h.registrationToken {
			respondJSONError(c, http.StatusForbidden, "invalid_registration_token", "provider registration token is invalid")
			return
		}
	}

	var input registry.Provider
	if err := c.ShouldBindJSON(&input); err != nil {
		respondJSONError(c, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	provider, apiKey, err := h.providers.CreateProvider(c.Request.Context(), input)
	if err != nil {
		respondServiceError(c, "provider_create_failed", err)
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"provider": provider,
		"api_key":  apiKey,
	})
}

func (h *Handler) listAPIKeys(c *gin.Context) {
	if h.providers == nil {
		respondNotImplemented(c, "api key query")
		return
	}

	items, err := h.providers.ListAPIKeys(c.Request.Context(), c.Param("providerID"))
	if err != nil {
		respondServiceError(c, "api_key_list_failed", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"provider_id": c.Param("providerID"),
		"items":       items,
	})
}

func (h *Handler) createAPIKey(c *gin.Context) {
	if h.providers == nil {
		respondNotImplemented(c, "api key creation")
		return
	}

	var req createAPIKeyRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		respondJSONError(c, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	key, rawKey, err := h.providers.CreateAPIKey(c.Request.Context(), c.Param("providerID"), registry.CreateAPIKeyInput{
		Label:  req.Label,
		Scopes: req.Scopes,
	})
	if err != nil {
		respondServiceError(c, "api_key_create_failed", err)
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"provider_id": c.Param("providerID"),
		"api_key":     rawKey,
		"key":         key,
		"status":      "created",
	})
}

func (h *Handler) updatePayToAddresses(c *gin.Context) {
	if h.providers == nil {
		respondNotImplemented(c, "pay-to address update")
		return
	}

	var req updatePayToAddressesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondJSONError(c, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	if err := h.providers.UpdatePayToAddresses(c.Request.Context(), c.Param("providerID"), req.Addresses); err != nil {
		respondServiceError(c, "pay_to_update_failed", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"provider_id": c.Param("providerID"),
		"addresses":   req.Addresses,
		"status":      "updated",
	})
}

func (h *Handler) getProvider(c *gin.Context) {
	if h.providers == nil {
		respondNotImplemented(c, "provider query")
		return
	}

	provider, err := h.providers.GetProvider(c.Request.Context(), c.Param("providerID"))
	if err != nil {
		respondServiceError(c, "provider_query_failed", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"provider": provider})
}

func (h *Handler) rotateAPIKey(c *gin.Context) {
	if h.providers == nil {
		respondNotImplemented(c, "api key rotation")
		return
	}

	authn, ok := currentProviderAuth(c)
	if !ok {
		respondJSONError(c, http.StatusInternalServerError, "missing_provider_auth", "provider auth context is missing")
		return
	}

	key, apiKey, err := h.providers.RotateAPIKey(c.Request.Context(), c.Param("providerID"), authn.KeyID)
	if err != nil {
		respondServiceError(c, "api_key_rotate_failed", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"provider_id": c.Param("providerID"),
		"api_key":     apiKey,
		"key":         key,
		"status":      "rotated",
	})
}

func (h *Handler) revokeAPIKey(c *gin.Context) {
	if h.providers == nil {
		respondNotImplemented(c, "api key revocation")
		return
	}

	if err := h.providers.RevokeAPIKey(c.Request.Context(), c.Param("providerID"), c.Param("keyID"), c.Query("reason")); err != nil {
		respondServiceError(c, "api_key_revoke_failed", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"provider_id": c.Param("providerID"),
		"key_id":      c.Param("keyID"),
		"status":      "revoked",
	})
}

func (h *Handler) getAudit(c *gin.Context) {
	if h.audit == nil {
		respondNotImplemented(c, "provider audit query")
		return
	}

	limit, err := parseListLimit(c)
	if err != nil {
		respondJSONError(c, http.StatusBadRequest, "invalid_limit", err.Error())
		return
	}
	createdAfter, err := parseOptionalTimeQuery(c, "created_after")
	if err != nil {
		respondJSONError(c, http.StatusBadRequest, "invalid_created_after", err.Error())
		return
	}
	createdBefore, err := parseOptionalTimeQuery(c, "created_before")
	if err != nil {
		respondJSONError(c, http.StatusBadRequest, "invalid_created_before", err.Error())
		return
	}

	result, err := h.audit.ListProviderAudit(c.Request.Context(), c.Param("providerID"), registry.AuditQuery{
		EventType:     c.Query("event_type"),
		InterfaceID:   c.Query("interface_id"),
		PaymentID:     c.Query("payment_id"),
		Limit:         limit + 1,
		Cursor:        c.Query("cursor"),
		CreatedAfter:  createdAfter,
		CreatedBefore: createdBefore,
	})
	if err != nil {
		respondServiceError(c, "audit_query_failed", err)
		return
	}

	if body, ok := result.(map[string]any); ok {
		events, _ := body["events"].([]audit.Event)
		nextCursor := ""
		if len(events) > limit {
			nextCursor = registry.EncodeAuditCursor(events[limit-1])
			events = events[:limit]
		}
		result = AuditListResponse{
			ProviderID:  c.Param("providerID"),
			EventType:   c.Query("event_type"),
			InterfaceID: c.Query("interface_id"),
			PaymentID:   c.Query("payment_id"),
			Events:      events,
			Limit:       limit,
			NextCursor:  nextCursor,
			Meta: QueryMeta{
				Limit:      limit,
				NextCursor: nextCursor,
			},
		}
	}

	c.JSON(http.StatusOK, result)
}

func currentProviderAuth(c *gin.Context) (registry.ProviderAuth, bool) {
	value, ok := c.Get("provider_auth")
	if !ok {
		return registry.ProviderAuth{}, false
	}
	authn, ok := value.(registry.ProviderAuth)
	return authn, ok
}
