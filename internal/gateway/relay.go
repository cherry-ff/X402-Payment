package gateway

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/captain/x402-payment/internal/audit"
	"github.com/captain/x402-payment/internal/ledger"
	"github.com/captain/x402-payment/internal/provider"
	"github.com/captain/x402-payment/internal/registry"
	x402facade "github.com/captain/x402-payment/internal/x402"
	"github.com/gin-gonic/gin"
)

const (
	headerUpstreamIdempotencyKey = "Idempotency-Key"
	headerUpstreamPaymentID      = "X-X402-Payment-Id"
	headerUpstreamRequestDigest  = "X-X402-Request-Digest"
)

func (h *Handler) relay(c *gin.Context) {
	if h.matcher == nil || h.payments == nil || h.providers == nil {
		JSONError(c, http.StatusNotImplemented, "relay_not_wired", "relay dependencies are not fully wired")
		return
	}
	if c.Request.Method == http.MethodGet {
		if _, ok := extractResultPaymentID(c.Request.URL.Path); ok {
			h.getPaymentResult(c)
			return
		}
	}

	route, err := h.matcher.Match(c.Request.Context(), c.Request.Method, c.Request.URL.Path)
	if errors.Is(err, registry.ErrRouteNotFound) {
		JSONError(c, http.StatusNotFound, "route_not_found", "no published route matched the request")
		return
	}
	if err != nil {
		JSONError(c, http.StatusInternalServerError, "route_lookup_failed", err.Error())
		return
	}

	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		JSONError(c, http.StatusBadRequest, "body_read_failed", err.Error())
		return
	}

	reqCtx := x402facade.RequestContext{
		Method:  c.Request.Method,
		Path:    c.Request.URL.Path,
		Headers: c.Request.Header.Clone(),
		Body:    body,
	}
	buyerRequestDigest := computeRequestDigest(c.Request.Method, c.Request.URL.Path, c.Request.URL.RawQuery, body)
	providerRequestDigest := computeUpstreamRequestDigest(c.Request.Method, route.UpstreamTarget, body)

	if c.GetHeader(x402facade.HeaderPaymentSignature) == "" {
		challenge, err := h.payments.CreateChallenge(c.Request.Context(), route, reqCtx)
		if err != nil {
			JSONError(c, http.StatusInternalServerError, "challenge_failed", err.Error())
			return
		}
		reportNonCritical(c, h.appendAudit(c.Request.Context(), audit.EventChallengeIssued, route, "", map[string]any{
			"buyer_request_digest":    buyerRequestDigest,
			"provider_request_digest": providerRequestDigest,
			"path":                    c.Request.URL.Path,
		}))
		writeHeaders(c.Writer.Header(), challenge.Headers)
		c.JSON(http.StatusPaymentRequired, challenge.Body)
		return
	}

	verifyResult, err := h.payments.Verify(c.Request.Context(), route, reqCtx)
	if err != nil {
		if errors.Is(err, x402facade.ErrNotImplemented) {
			JSONError(c, http.StatusNotImplemented, "payment_verify_failed", err.Error())
			return
		}
		reportNonCritical(c, h.appendAudit(c.Request.Context(), audit.EventPaymentVerifyFailed, route, "", map[string]any{
			"buyer_request_digest":    buyerRequestDigest,
			"provider_request_digest": providerRequestDigest,
			"error":                   err.Error(),
		}))

		challenge, challengeErr := h.payments.CreateChallengeWithError(c.Request.Context(), route, reqCtx, err.Error())
		if challengeErr != nil {
			JSONError(c, http.StatusInternalServerError, "challenge_failed", challengeErr.Error())
			return
		}
		reportNonCritical(c, h.appendAudit(c.Request.Context(), audit.EventChallengeIssued, route, "", map[string]any{
			"buyer_request_digest":    buyerRequestDigest,
			"provider_request_digest": providerRequestDigest,
			"error":                   err.Error(),
			"path":                    c.Request.URL.Path,
		}))
		writeHeaders(c.Writer.Header(), challenge.Headers)
		c.JSON(http.StatusPaymentRequired, challenge.Body)
		return
	}
	reportNonCritical(c, h.appendAudit(c.Request.Context(), audit.EventPaymentVerified, route, verifyResult.PaymentID, map[string]any{
		"buyer_request_digest":    buyerRequestDigest,
		"provider_request_digest": providerRequestDigest,
		"payer":                   verifyResult.Payer,
	}))
	recoveryKeyHash := computeRecoveryKey(c.GetHeader(x402facade.HeaderPaymentSignature))

	pendingSettlement := ledger.SettlementLedgerEntry{
		LedgerID:          route.RouteID + ":" + verifyResult.PaymentID,
		PaymentID:         verifyResult.PaymentID,
		ProviderID:        route.ProviderID,
		InterfaceID:       route.InterfaceID,
		RequestDigest:     buyerRequestDigest,
		RecoveryKeyHash:   recoveryKeyHash,
		SettlementStatus:  "pending",
		FulfillmentStatus: "not_started",
		Payer:             verifyResult.Payer,
		PayTo:             route.PayTo,
		Amount:            route.Price,
		Asset:             route.Asset,
		Network:           route.Network,
		RequestedAt:       time.Now().UTC(),
	}
	if h.ledger != nil {
		reserve, err := h.ledger.ReserveSettlement(c.Request.Context(), pendingSettlement)
		if err != nil {
			JSONError(c, http.StatusInternalServerError, "settlement_reserve_failed", err.Error())
			return
		}
		if !reserve.Reserved {
			if reserve.Existing.RequestDigest != "" && reserve.Existing.RequestDigest != buyerRequestDigest {
				JSONError(c, http.StatusConflict, "payment_id_conflict", "payment_id was already used for a different request")
				return
			}
			switch reserve.Existing.SettlementStatus {
			case "pending":
				JSONError(c, http.StatusConflict, "payment_in_progress", "payment is already being processed")
			case "unknown":
				JSONError(c, http.StatusServiceUnavailable, "settlement_unknown", "payment has an unresolved settlement state")
			case "settled":
				if err := h.replayExistingResult(c, verifyResult.PaymentID, buyerRequestDigest); err != nil {
					JSONError(c, http.StatusServiceUnavailable, "payment_result_unavailable", err.Error())
					return
				}
			default:
				JSONError(c, http.StatusConflict, "payment_already_processed", "payment_id has already been processed")
				return
			}
			return
		}
	}

	if route.IsProviderManagedExecution() {
		h.handleProviderManaged(c, route, reqCtx, verifyResult, buyerRequestDigest, providerRequestDigest, pendingSettlement, body)
		return
	}

	invocationID := newInvocationID()
	invocationCreatedAt := time.Now().UTC()
	reportNonCritical(c, h.appendAudit(c.Request.Context(), audit.EventProviderInvocationStart, route, verifyResult.PaymentID, map[string]any{
		"invocation_id":           invocationID,
		"buyer_request_digest":    buyerRequestDigest,
		"provider_request_digest": providerRequestDigest,
	}))

	invokeCtx := c.Request.Context()
	cancel := func() {}
	if route.TimeoutMS > 0 {
		invokeCtx, cancel = context.WithTimeout(c.Request.Context(), time.Duration(route.TimeoutMS)*time.Millisecond)
	}
	defer cancel()

	providerHeaders := c.Request.Header.Clone()
	if route.RequiresUpstreamIdempotency() {
		providerHeaders.Set(headerUpstreamIdempotencyKey, verifyResult.PaymentID)
		providerHeaders.Set(headerUpstreamPaymentID, verifyResult.PaymentID)
		providerHeaders.Set(headerUpstreamRequestDigest, buyerRequestDigest)
	}

	upstreamResp, err := h.providers.Invoke(invokeCtx, route, provider.Request{
		Method:  c.Request.Method,
		URL:     route.UpstreamTarget,
		Headers: providerHeaders,
		Body:    body,
	})
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, provider.ErrNotImplemented) {
			status = http.StatusNotImplemented
		}
		if err := h.recordSettlement(c.Request.Context(), ledger.SettlementLedgerEntry{
			LedgerID:          pendingSettlement.LedgerID,
			PaymentID:         verifyResult.PaymentID,
			ProviderID:        route.ProviderID,
			InterfaceID:       route.InterfaceID,
			RequestDigest:     buyerRequestDigest,
			RecoveryKeyHash:   recoveryKeyHash,
			SettlementStatus:  "not_started",
			FulfillmentStatus: "failed",
			Payer:             verifyResult.Payer,
			PayTo:             route.PayTo,
			Amount:            route.Price,
			Asset:             route.Asset,
			Network:           route.Network,
			RequestedAt:       pendingSettlement.RequestedAt,
			ResolvedAt:        time.Now().UTC(),
			ErrorDetail:       err.Error(),
		}); err != nil {
			respondPersistenceFailure(c, "record provider failure settlement", err)
			return
		}
		if err := h.recordInvocation(c.Request.Context(), ledger.InvocationRecord{
			InvocationID:      invocationID,
			PaymentID:         verifyResult.PaymentID,
			ProviderID:        route.ProviderID,
			InterfaceID:       route.InterfaceID,
			RequestDigest:     buyerRequestDigest,
			SettlementStatus:  "not_started",
			FulfillmentStatus: "failed",
			BuyerHTTPStatus:   status,
			ErrorCode:         "provider_invoke_failed",
			ErrorDetail:       err.Error(),
			CreatedAt:         invocationCreatedAt,
			UpdatedAt:         time.Now().UTC(),
		}); err != nil {
			respondPersistenceFailure(c, "record provider failure invocation", err)
			return
		}
		if err := h.appendAudit(c.Request.Context(), audit.EventProviderInvocationFailed, route, verifyResult.PaymentID, map[string]any{
			"invocation_id": invocationID,
			"error":         err.Error(),
		}); err != nil {
			respondPersistenceFailure(c, "record provider failure audit", err)
			return
		}
		JSONError(c, status, "provider_invoke_failed", err.Error())
		return
	}

	if upstreamResp.StatusCode >= http.StatusBadRequest {
		upstreamError := fmt.Sprintf("provider returned status %d", upstreamResp.StatusCode)
		if err := h.recordSettlement(c.Request.Context(), ledger.SettlementLedgerEntry{
			LedgerID:          pendingSettlement.LedgerID,
			PaymentID:         verifyResult.PaymentID,
			ProviderID:        route.ProviderID,
			InterfaceID:       route.InterfaceID,
			RequestDigest:     buyerRequestDigest,
			RecoveryKeyHash:   recoveryKeyHash,
			SettlementStatus:  "not_started",
			FulfillmentStatus: "failed",
			Payer:             verifyResult.Payer,
			PayTo:             route.PayTo,
			Amount:            route.Price,
			Asset:             route.Asset,
			Network:           route.Network,
			RequestedAt:       pendingSettlement.RequestedAt,
			ResolvedAt:        time.Now().UTC(),
			ErrorDetail:       upstreamError,
		}); err != nil {
			respondPersistenceFailure(c, "record upstream failure settlement", err)
			return
		}
		if err := h.recordInvocation(c.Request.Context(), ledger.InvocationRecord{
			InvocationID:       invocationID,
			PaymentID:          verifyResult.PaymentID,
			ProviderID:         route.ProviderID,
			InterfaceID:        route.InterfaceID,
			RequestDigest:      buyerRequestDigest,
			SettlementStatus:   "not_started",
			FulfillmentStatus:  "failed",
			UpstreamHTTPStatus: upstreamResp.StatusCode,
			BuyerHTTPStatus:    upstreamResp.StatusCode,
			ErrorCode:          "provider_http_error",
			ErrorDetail:        upstreamError,
			CreatedAt:          invocationCreatedAt,
			UpdatedAt:          time.Now().UTC(),
		}); err != nil {
			respondPersistenceFailure(c, "record upstream failure invocation", err)
			return
		}
		if err := h.appendAudit(c.Request.Context(), audit.EventProviderInvocationFailed, route, verifyResult.PaymentID, map[string]any{
			"invocation_id":        invocationID,
			"upstream_http_status": upstreamResp.StatusCode,
		}); err != nil {
			respondPersistenceFailure(c, "record upstream failure audit", err)
			return
		}
		writeHeaders(c.Writer.Header(), upstreamResp.Headers)
		c.Data(upstreamResp.StatusCode, "", upstreamResp.Body)
		return
	}
	reportNonCritical(c, h.appendAudit(c.Request.Context(), audit.EventProviderInvocationOK, route, verifyResult.PaymentID, map[string]any{
		"invocation_id":        invocationID,
		"upstream_http_status": upstreamResp.StatusCode,
	}))

	settleResult, err := h.payments.Settle(c.Request.Context(), route, reqCtx, verifyResult)
	if err != nil {
		if errors.Is(err, x402facade.ErrNotImplemented) {
			JSONError(c, http.StatusNotImplemented, "payment_settle_failed", err.Error())
			return
		}

		failure := h.payments.BuildSettlementFailure(c.Request.Context(), verifyResult, err)
		entry := failure.ToUnknownLedgerEntry(route)
		entry.RequestDigest = buyerRequestDigest
		entry.RecoveryKeyHash = recoveryKeyHash
		if err := h.recordSettlement(c.Request.Context(), entry); err != nil {
			respondPersistenceFailure(c, "record unknown settlement", err, failure.Headers)
			return
		}
		if err := h.recordInvocation(c.Request.Context(), ledger.InvocationRecord{
			InvocationID:       invocationID,
			PaymentID:          verifyResult.PaymentID,
			ProviderID:         route.ProviderID,
			InterfaceID:        route.InterfaceID,
			RequestDigest:      buyerRequestDigest,
			SettlementStatus:   "unknown",
			FulfillmentStatus:  "succeeded",
			UpstreamHTTPStatus: upstreamResp.StatusCode,
			BuyerHTTPStatus:    http.StatusServiceUnavailable,
			TxHash:             failure.TxHash,
			ErrorCode:          "settlement_unknown",
			ErrorDetail:        failure.ErrorDetail,
			CreatedAt:          invocationCreatedAt,
			UpdatedAt:          time.Now().UTC(),
		}); err != nil {
			respondPersistenceFailure(c, "record unknown settlement invocation", err, failure.Headers)
			return
		}
		if err := h.appendAudit(c.Request.Context(), audit.EventSettlementUnknown, route, verifyResult.PaymentID, map[string]any{
			"invocation_id":           invocationID,
			"buyer_request_digest":    buyerRequestDigest,
			"provider_request_digest": providerRequestDigest,
			"tx_hash":                 failure.TxHash,
			"error":                   failure.ErrorDetail,
		}); err != nil {
			respondPersistenceFailure(c, "record unknown settlement audit", err, failure.Headers)
			return
		}
		writeHeaders(c.Writer.Header(), failure.Headers)
		JSONError(c, http.StatusServiceUnavailable, "settlement_unknown", failure.ErrorDetail)
		return
	}

	entry := settleResult.ToLedgerEntry(route)
	entry.RequestDigest = buyerRequestDigest
	entry.RecoveryKeyHash = recoveryKeyHash
	responseHeaders := make(http.Header)
	writeHeaders(responseHeaders, settleResult.Headers)
	writeHeaders(responseHeaders, upstreamResp.Headers)
	responseHeaders.Set(headerResultPayment, verifyResult.PaymentID)
	recordedResult := ledger.PaymentResult{
		PaymentID:       verifyResult.PaymentID,
		ProviderID:      route.ProviderID,
		InterfaceID:     route.InterfaceID,
		RequestDigest:   buyerRequestDigest,
		BuyerHTTPStatus: upstreamResp.StatusCode,
		ResponseHeaders: responseHeaders,
		ResponseBody:    append([]byte(nil), upstreamResp.Body...),
		CreatedAt:       invocationCreatedAt,
		UpdatedAt:       time.Now().UTC(),
	}
	h.applyResultRetention(route, &recordedResult)
	if err := h.recordSettlementWithResult(c.Request.Context(), entry, recordedResult); err != nil {
		respondPersistenceFailure(c, "record settled payment result", err, settleResult.Headers)
		return
	}
	if err := h.recordInvocation(c.Request.Context(), ledger.InvocationRecord{
		InvocationID:       invocationID,
		PaymentID:          verifyResult.PaymentID,
		ProviderID:         route.ProviderID,
		InterfaceID:        route.InterfaceID,
		RequestDigest:      buyerRequestDigest,
		SettlementStatus:   "settled",
		FulfillmentStatus:  "succeeded",
		UpstreamHTTPStatus: upstreamResp.StatusCode,
		BuyerHTTPStatus:    upstreamResp.StatusCode,
		TxHash:             settleResult.TxHash,
		CreatedAt:          invocationCreatedAt,
		UpdatedAt:          time.Now().UTC(),
	}); err != nil {
		respondPersistenceFailure(c, "record settled invocation", err, settleResult.Headers)
		return
	}
	if err := h.appendAudit(c.Request.Context(), audit.EventSettlementSucceeded, route, verifyResult.PaymentID, map[string]any{
		"invocation_id":           invocationID,
		"buyer_request_digest":    buyerRequestDigest,
		"provider_request_digest": providerRequestDigest,
		"tx_hash":                 settleResult.TxHash,
	}); err != nil {
		respondPersistenceFailure(c, "record settled audit", err, settleResult.Headers)
		return
	}

	writeRecordedResult(c, ledger.PaymentResult{
		PaymentID:       verifyResult.PaymentID,
		BuyerHTTPStatus: upstreamResp.StatusCode,
		ResponseHeaders: responseHeaders,
		ResponseBody:    upstreamResp.Body,
	}, false)
}

func computeRequestDigest(method, path, rawQuery string, body []byte) string {
	bodyDigest := sha256.Sum256(body)
	canonical := strings.ToUpper(strings.TrimSpace(method)) + "\n" +
		strings.TrimSpace(path) + "\n" +
		strings.TrimSpace(rawQuery) + "\n" +
		hex.EncodeToString(bodyDigest[:])
	requestDigest := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(requestDigest[:])
}

func computeUpstreamRequestDigest(method, upstreamTarget string, body []byte) string {
	parsed, err := url.Parse(upstreamTarget)
	if err != nil {
		return ""
	}
	return computeRequestDigest(method, parsed.Path, parsed.RawQuery, body)
}

func newInvocationID() string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("inv_%d", time.Now().UTC().UnixNano())
	}
	return "inv_" + hex.EncodeToString(buf[:])
}

func (h *Handler) appendAudit(ctx context.Context, eventType string, route registry.PublishedRoute, paymentID string, payload any) error {
	if h.audit == nil {
		return nil
	}
	return h.audit.Append(ctx, audit.Event{
		Type:        eventType,
		ProviderID:  route.ProviderID,
		InterfaceID: route.InterfaceID,
		PaymentID:   paymentID,
		Payload:     auditPayload(payload),
		CreatedAt:   time.Now().UTC(),
	})
}

func (h *Handler) recordInvocation(ctx context.Context, record ledger.InvocationRecord) error {
	if h.ledger == nil {
		return nil
	}
	return h.ledger.RecordInvocation(ctx, record)
}

func (h *Handler) recordSettlement(ctx context.Context, entry ledger.SettlementLedgerEntry) error {
	if h.ledger == nil {
		return nil
	}
	return h.ledger.RecordSettlement(ctx, entry)
}

func (h *Handler) recordPaymentResult(ctx context.Context, result ledger.PaymentResult) error {
	if h.ledger == nil {
		return nil
	}
	return h.ledger.RecordPaymentResult(ctx, result)
}

func (h *Handler) recordSettlementWithResult(ctx context.Context, entry ledger.SettlementLedgerEntry, result ledger.PaymentResult) error {
	if h.ledger == nil {
		return nil
	}
	return h.ledger.RecordSettlementWithResult(ctx, entry, result)
}

func (h *Handler) replayExistingResult(c *gin.Context, paymentID, requestDigest string) error {
	if h.ledger == nil {
		return ledger.ErrPaymentResultNotFound
	}
	result, err := h.ledger.GetPaymentResult(c.Request.Context(), paymentID)
	if err != nil {
		return err
	}
	if result.RequestDigest != requestDigest {
		return errors.New("payment_id was already used for a different request")
	}
	writeRecordedResult(c, result, true)
	return nil
}

func (h *Handler) handleProviderManaged(
	c *gin.Context,
	route registry.PublishedRoute,
	reqCtx x402facade.RequestContext,
	verifyResult x402facade.VerifyResult,
	buyerRequestDigest string,
	providerRequestDigest string,
	pendingSettlement ledger.SettlementLedgerEntry,
	body []byte,
) {
	invocationID := newInvocationID()
	invocationCreatedAt := time.Now().UTC()
	reportNonCritical(c, h.appendAudit(c.Request.Context(), audit.EventProviderInvocationStart, route, verifyResult.PaymentID, map[string]any{
		"invocation_id":           invocationID,
		"buyer_request_digest":    buyerRequestDigest,
		"provider_request_digest": providerRequestDigest,
		"provider_managed":        true,
	}))

	settlementEntry := pendingSettlement
	settlementHeaders := make(http.Header)
	settleResult, err := h.payments.Settle(c.Request.Context(), route, reqCtx, verifyResult)
	if err != nil {
		if errors.Is(err, x402facade.ErrNotImplemented) {
			JSONError(c, http.StatusNotImplemented, "payment_settle_failed", err.Error())
			return
		}

		failure := h.payments.BuildSettlementFailure(c.Request.Context(), verifyResult, err)
		entry := failure.ToUnknownLedgerEntry(route)
		entry.RequestDigest = buyerRequestDigest
		entry.RecoveryKeyHash = pendingSettlement.RecoveryKeyHash
		entry.FulfillmentStatus = "not_started"
		if err := h.recordSettlement(c.Request.Context(), entry); err != nil {
			respondPersistenceFailure(c, "record unknown settlement", err, failure.Headers)
			return
		}
		if err := h.recordInvocation(c.Request.Context(), ledger.InvocationRecord{
			InvocationID:      invocationID,
			PaymentID:         verifyResult.PaymentID,
			ProviderID:        route.ProviderID,
			InterfaceID:       route.InterfaceID,
			RequestDigest:     buyerRequestDigest,
			SettlementStatus:  "unknown",
			FulfillmentStatus: "not_started",
			BuyerHTTPStatus:   http.StatusServiceUnavailable,
			TxHash:            failure.TxHash,
			ErrorCode:         "settlement_unknown",
			ErrorDetail:       failure.ErrorDetail,
			CreatedAt:         invocationCreatedAt,
			UpdatedAt:         time.Now().UTC(),
		}); err != nil {
			respondPersistenceFailure(c, "record unknown settlement invocation", err, failure.Headers)
			return
		}
		if err := h.appendAudit(c.Request.Context(), audit.EventSettlementUnknown, route, verifyResult.PaymentID, map[string]any{
			"invocation_id":           invocationID,
			"buyer_request_digest":    buyerRequestDigest,
			"provider_request_digest": providerRequestDigest,
			"tx_hash":                 failure.TxHash,
			"error":                   failure.ErrorDetail,
			"provider_managed":        true,
		}); err != nil {
			respondPersistenceFailure(c, "record unknown settlement audit", err, failure.Headers)
			return
		}
		writeHeaders(c.Writer.Header(), failure.Headers)
		JSONError(c, http.StatusServiceUnavailable, "settlement_unknown", failure.ErrorDetail)
		return
	}

	settlementEntry = settleResult.ToLedgerEntry(route)
	settlementEntry.RequestDigest = buyerRequestDigest
	settlementEntry.RecoveryKeyHash = pendingSettlement.RecoveryKeyHash
	settlementEntry.FulfillmentStatus = "not_started"
	if err := h.recordSettlement(c.Request.Context(), settlementEntry); err != nil {
		respondPersistenceFailure(c, "record settled payment", err, settleResult.Headers)
		return
	}
	settlementHeaders = settleResult.Headers.Clone()

	invokeCtx := c.Request.Context()
	cancel := func() {}
	if route.TimeoutMS > 0 {
		invokeCtx, cancel = context.WithTimeout(c.Request.Context(), time.Duration(route.TimeoutMS)*time.Millisecond)
	}
	defer cancel()

	providerHeaders := c.Request.Header.Clone()
	providerHeaders.Set(headerUpstreamIdempotencyKey, verifyResult.PaymentID)
	providerHeaders.Set(headerUpstreamPaymentID, verifyResult.PaymentID)
	providerHeaders.Set(headerUpstreamRequestDigest, buyerRequestDigest)

	upstreamResp, err := h.providers.Invoke(invokeCtx, route, provider.Request{
		Method:  c.Request.Method,
		URL:     route.UpstreamTarget,
		Headers: providerHeaders,
		Body:    body,
	})
	if err != nil {
		if err := h.recordSettlement(c.Request.Context(), withFulfillmentStatus(settlementEntry, "unknown", err.Error())); err != nil {
			respondPersistenceFailure(c, "record provider managed settlement", err, settlementHeaders)
			return
		}
		if err := h.recordInvocation(c.Request.Context(), ledger.InvocationRecord{
			InvocationID:      invocationID,
			PaymentID:         verifyResult.PaymentID,
			ProviderID:        route.ProviderID,
			InterfaceID:       route.InterfaceID,
			RequestDigest:     buyerRequestDigest,
			SettlementStatus:  "settled",
			FulfillmentStatus: "unknown",
			BuyerHTTPStatus:   http.StatusServiceUnavailable,
			TxHash:            settlementEntry.TxHash,
			ErrorCode:         "provider_managed_unavailable",
			ErrorDetail:       err.Error(),
			CreatedAt:         invocationCreatedAt,
			UpdatedAt:         time.Now().UTC(),
		}); err != nil {
			respondPersistenceFailure(c, "record provider managed invocation", err, settlementHeaders)
			return
		}
		if err := h.appendAudit(c.Request.Context(), audit.EventProviderInvocationFailed, route, verifyResult.PaymentID, map[string]any{
			"invocation_id":           invocationID,
			"buyer_request_digest":    buyerRequestDigest,
			"provider_request_digest": providerRequestDigest,
			"error":                   err.Error(),
			"provider_managed":        true,
		}); err != nil {
			respondPersistenceFailure(c, "record provider managed audit", err, settlementHeaders)
			return
		}
		writeHeaders(c.Writer.Header(), settlementHeaders)
		JSONError(c, http.StatusServiceUnavailable, "provider_result_unavailable", err.Error())
		return
	}

	if upstreamResp.StatusCode >= http.StatusBadRequest {
		upstreamError := fmt.Sprintf("provider returned status %d", upstreamResp.StatusCode)
		if err := h.recordSettlement(c.Request.Context(), withFulfillmentStatus(settlementEntry, "unknown", upstreamError)); err != nil {
			respondPersistenceFailure(c, "record provider managed settlement", err, settlementHeaders)
			return
		}
		if err := h.recordInvocation(c.Request.Context(), ledger.InvocationRecord{
			InvocationID:       invocationID,
			PaymentID:          verifyResult.PaymentID,
			ProviderID:         route.ProviderID,
			InterfaceID:        route.InterfaceID,
			RequestDigest:      buyerRequestDigest,
			SettlementStatus:   "settled",
			FulfillmentStatus:  "unknown",
			UpstreamHTTPStatus: upstreamResp.StatusCode,
			BuyerHTTPStatus:    http.StatusServiceUnavailable,
			TxHash:             settlementEntry.TxHash,
			ErrorCode:          "provider_managed_http_error",
			ErrorDetail:        upstreamError,
			CreatedAt:          invocationCreatedAt,
			UpdatedAt:          time.Now().UTC(),
		}); err != nil {
			respondPersistenceFailure(c, "record provider managed invocation", err, settlementHeaders)
			return
		}
		if err := h.appendAudit(c.Request.Context(), audit.EventProviderInvocationFailed, route, verifyResult.PaymentID, map[string]any{
			"invocation_id":           invocationID,
			"buyer_request_digest":    buyerRequestDigest,
			"provider_request_digest": providerRequestDigest,
			"upstream_http_status":    upstreamResp.StatusCode,
			"provider_managed":        true,
		}); err != nil {
			respondPersistenceFailure(c, "record provider managed audit", err, settlementHeaders)
			return
		}
		writeHeaders(c.Writer.Header(), settlementHeaders)
		JSONError(c, http.StatusServiceUnavailable, "provider_result_unavailable", upstreamError)
		return
	}

	reportNonCritical(c, h.appendAudit(c.Request.Context(), audit.EventProviderInvocationOK, route, verifyResult.PaymentID, map[string]any{
		"invocation_id":           invocationID,
		"buyer_request_digest":    buyerRequestDigest,
		"provider_request_digest": providerRequestDigest,
		"upstream_http_status":    upstreamResp.StatusCode,
		"provider_managed":        true,
	}))
	settlementEntry.ProviderOperationID = strings.TrimSpace(upstreamResp.Headers.Get(headerOperationID))

	responseHeaders := make(http.Header)
	writeHeaders(responseHeaders, settlementHeaders)
	writeHeaders(responseHeaders, upstreamResp.Headers)
	responseHeaders.Set(headerResultPayment, verifyResult.PaymentID)
	recordedResult := ledger.PaymentResult{
		PaymentID:       verifyResult.PaymentID,
		ProviderID:      route.ProviderID,
		InterfaceID:     route.InterfaceID,
		RequestDigest:   buyerRequestDigest,
		BuyerHTTPStatus: upstreamResp.StatusCode,
		ResponseHeaders: responseHeaders,
		ResponseBody:    append([]byte(nil), upstreamResp.Body...),
		CreatedAt:       invocationCreatedAt,
		UpdatedAt:       time.Now().UTC(),
	}
	h.applyResultRetention(route, &recordedResult)
	settledEntry := withFulfillmentStatus(settlementEntry, "succeeded", "")
	if err := h.recordSettlementWithResult(c.Request.Context(), settledEntry, recordedResult); err != nil {
		respondPersistenceFailure(c, "record provider managed settled result", err, settlementHeaders)
		return
	}
	if err := h.recordInvocation(c.Request.Context(), ledger.InvocationRecord{
		InvocationID:       invocationID,
		PaymentID:          verifyResult.PaymentID,
		ProviderID:         route.ProviderID,
		InterfaceID:        route.InterfaceID,
		RequestDigest:      buyerRequestDigest,
		SettlementStatus:   "settled",
		FulfillmentStatus:  "succeeded",
		UpstreamHTTPStatus: upstreamResp.StatusCode,
		BuyerHTTPStatus:    upstreamResp.StatusCode,
		TxHash:             settlementEntry.TxHash,
		CreatedAt:          invocationCreatedAt,
		UpdatedAt:          time.Now().UTC(),
	}); err != nil {
		respondPersistenceFailure(c, "record settled invocation", err, settlementHeaders)
		return
	}

	writeRecordedResult(c, ledger.PaymentResult{
		PaymentID:       verifyResult.PaymentID,
		BuyerHTTPStatus: upstreamResp.StatusCode,
		ResponseHeaders: responseHeaders,
		ResponseBody:    upstreamResp.Body,
	}, false)
}

func withFulfillmentStatus(entry ledger.SettlementLedgerEntry, status, errDetail string) ledger.SettlementLedgerEntry {
	entry.FulfillmentStatus = status
	entry.ErrorDetail = errDetail
	entry.ResolvedAt = time.Now().UTC()
	return entry
}

func reportNonCritical(c *gin.Context, err error) {
	if err == nil {
		return
	}
	_ = c.Error(err)
}

func respondPersistenceFailure(c *gin.Context, stage string, err error, headers ...http.Header) {
	for _, header := range headers {
		writeHeaders(c.Writer.Header(), header)
	}
	reportNonCritical(c, fmt.Errorf("%s: %w", stage, err))
	JSONError(c, http.StatusServiceUnavailable, "internal_recording_failed", stage+": "+err.Error())
}

func auditPayload(payload any) string {
	if payload == nil {
		return "{}"
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}
