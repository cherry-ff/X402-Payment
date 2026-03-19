package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/captain/x402-payment/internal/ledger"
	"github.com/captain/x402-payment/internal/provider"
	"github.com/gin-gonic/gin"
)

const (
	headerResultReplay  = "X-X402-Payment-Replay"
	headerResultPayment = "X-X402-Payment-Id"
	headerOperationID   = "X-X402-Operation-Id"
)

type providerManagedStatusEnvelope struct {
	State            string            `json:"state"`
	OperationID      string            `json:"operation_id,omitempty"`
	ResultHTTPStatus int               `json:"result_http_status,omitempty"`
	ResultHeaders    map[string]string `json:"result_headers,omitempty"`
	ResultBody       json.RawMessage   `json:"result_body,omitempty"`
	ErrorDetail      string            `json:"error_detail,omitempty"`
}

func (h *Handler) getPaymentResult(c *gin.Context) {
	if h.ledger == nil {
		JSONError(c, http.StatusNotImplemented, "result_lookup_not_wired", "payment result lookup is not configured")
		return
	}

	paymentID, ok := extractResultPaymentID(c.Request.URL.Path)
	if !ok {
		JSONError(c, http.StatusNotFound, "route_not_found", "no published route matched the request")
		return
	}
	if paymentID == "" {
		JSONError(c, http.StatusBadRequest, "payment_id_required", "payment_id is required")
		return
	}
	requestDigest := c.Query("request_digest")
	if requestDigest == "" {
		JSONError(c, http.StatusBadRequest, "request_digest_required", "request_digest query parameter is required")
		return
	}

	settlement, err := h.ledger.GetSettlement(c.Request.Context(), paymentID)
	if errors.Is(err, ledger.ErrSettlementNotFound) {
		JSONError(c, http.StatusNotFound, "payment_not_found", "no payment settlement record matched the payment_id")
		return
	}
	if err != nil {
		JSONError(c, http.StatusInternalServerError, "payment_lookup_failed", err.Error())
		return
	}
	if settlement.RequestDigest != requestDigest {
		JSONError(c, http.StatusConflict, "payment_id_conflict", "payment_id was used for a different request")
		return
	}
	if !recoveryKeyMatches(settlement.RecoveryKeyHash, c.GetHeader(headerRecoveryKey)) {
		JSONError(c, http.StatusForbidden, "recovery_key_invalid", "valid recovery key is required to query the payment result")
		return
	}

	switch settlement.SettlementStatus {
	case "pending":
		c.JSON(http.StatusAccepted, gin.H{
			"payment_id":         settlement.PaymentID,
			"settlement_status":  settlement.SettlementStatus,
			"fulfillment_status": settlement.FulfillmentStatus,
		})
		return
	case "unknown":
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"payment_id":         settlement.PaymentID,
			"settlement_status":  settlement.SettlementStatus,
			"fulfillment_status": settlement.FulfillmentStatus,
			"error_detail":       settlement.ErrorDetail,
		})
		return
	case "settled":
		result, err := h.ledger.GetPaymentResult(c.Request.Context(), paymentID)
		if errors.Is(err, ledger.ErrPaymentResultNotFound) {
			recovered, recoverErr := h.tryRecoverProviderManagedResult(c, settlement)
			if recoverErr == nil && recovered {
				return
			}
			if recoverErr == nil {
				JSONError(c, http.StatusServiceUnavailable, "payment_result_unavailable", "payment settled but cached result is unavailable")
				return
			}
			JSONError(c, http.StatusServiceUnavailable, "payment_result_unavailable", recoverErr.Error())
			return
		}
		if err != nil {
			JSONError(c, http.StatusInternalServerError, "payment_result_lookup_failed", err.Error())
			return
		}
		if result.RequestDigest != requestDigest {
			JSONError(c, http.StatusConflict, "payment_id_conflict", "payment_id was used for a different request")
			return
		}
		writeRecordedResult(c, result, true)
		return
	default:
		c.JSON(http.StatusConflict, gin.H{
			"payment_id":         settlement.PaymentID,
			"settlement_status":  settlement.SettlementStatus,
			"fulfillment_status": settlement.FulfillmentStatus,
			"error_detail":       settlement.ErrorDetail,
		})
	}
}

func writeRecordedResult(c *gin.Context, result ledger.PaymentResult, replay bool) {
	headers := make(http.Header)
	if result.ResponseHeaders != nil {
		headers = result.ResponseHeaders.Clone()
	}
	headers.Set(headerResultPayment, result.PaymentID)
	if replay {
		headers.Set(headerResultReplay, "true")
	}
	writeHeaders(c.Writer.Header(), headers)
	c.Status(result.BuyerHTTPStatus)
	_, _ = c.Writer.Write(result.ResponseBody)
}

func extractResultPaymentID(path string) (string, bool) {
	trimmed := strings.Trim(path, "/")
	parts := strings.Split(trimmed, "/")
	if len(parts) != 4 {
		return "", false
	}
	if parts[0] != "relay" || parts[1] != "payments" || parts[3] != "result" {
		return "", false
	}
	if strings.TrimSpace(parts[2]) == "" {
		return "", false
	}
	return parts[2], true
}

func (h *Handler) tryRecoverProviderManagedResult(c *gin.Context, settlement ledger.SettlementLedgerEntry) (bool, error) {
	outcome, err := h.RecoverProviderManagedResult(c.Request.Context(), settlement)
	if err != nil {
		return false, err
	}
	if !outcome.Handled {
		return false, nil
	}
	switch strings.ToLower(strings.TrimSpace(outcome.State)) {
	case "pending":
		c.JSON(http.StatusAccepted, gin.H{
			"payment_id":         settlement.PaymentID,
			"settlement_status":  settlement.SettlementStatus,
			"fulfillment_status": "pending",
			"operation_id":       outcome.OperationID,
		})
		return true, nil
	case "failed":
		JSONError(c, http.StatusBadGateway, "provider_fulfillment_failed", outcome.ErrorDetail)
		return true, nil
	case "succeeded":
		if outcome.Result == nil {
			return false, errors.New("provider recovery succeeded without a cached result")
		}
		writeRecordedResult(c, *outcome.Result, true)
		return true, nil
	default:
		return false, nil
	}
}

func parseProviderManagedStatusEnvelope(resp provider.Response) (providerManagedStatusEnvelope, bool, error) {
	var envelope providerManagedStatusEnvelope
	if len(resp.Body) == 0 {
		return envelope, false, nil
	}
	if err := json.Unmarshal(resp.Body, &envelope); err != nil {
		return envelope, false, nil
	}
	if strings.TrimSpace(envelope.State) == "" {
		return envelope, false, nil
	}
	envelope.State = strings.ToLower(strings.TrimSpace(envelope.State))
	envelope.OperationID = strings.TrimSpace(envelope.OperationID)
	switch envelope.State {
	case "pending":
		if envelope.OperationID == "" {
			return envelope, true, errors.New("provider managed status response is missing operation_id for pending state")
		}
	case "failed":
		if envelope.OperationID == "" {
			return envelope, true, errors.New("provider managed status response is missing operation_id for failed state")
		}
		if strings.TrimSpace(envelope.ErrorDetail) == "" {
			return envelope, true, errors.New("provider managed status response is missing error_detail for failed state")
		}
	case "succeeded":
		if envelope.OperationID == "" {
			return envelope, true, errors.New("provider managed status response is missing operation_id for succeeded state")
		}
		if envelope.ResultHTTPStatus < 200 || envelope.ResultHTTPStatus >= 300 {
			return envelope, true, errors.New("provider managed status response must include a 2xx result_http_status for succeeded state")
		}
		if len(envelope.ResultBody) == 0 {
			return envelope, true, errors.New("provider managed status response is missing result_body for succeeded state")
		}
	default:
		return envelope, true, errors.New("provider managed status response has unsupported state")
	}
	return envelope, true, nil
}

func buildRecoveredPaymentResult(settlement ledger.SettlementLedgerEntry, resp provider.Response, envelope providerManagedStatusEnvelope) (ledger.PaymentResult, error) {
	resultHeaders := resp.Headers.Clone()
	if resultHeaders == nil {
		resultHeaders = make(http.Header)
	}
	for key, value := range envelope.ResultHeaders {
		if strings.TrimSpace(key) == "" {
			continue
		}
		resultHeaders.Set(key, value)
	}
	if strings.TrimSpace(envelope.OperationID) != "" {
		resultHeaders.Set(headerOperationID, strings.TrimSpace(envelope.OperationID))
	}
	resultHeaders.Set(headerResultPayment, settlement.PaymentID)

	status := resp.StatusCode
	if envelope.ResultHTTPStatus > 0 {
		status = envelope.ResultHTTPStatus
	}
	body := append([]byte(nil), resp.Body...)
	if len(envelope.ResultBody) > 0 {
		body = append([]byte(nil), envelope.ResultBody...)
		if resultHeaders.Get("Content-Type") == "" {
			resultHeaders.Set("Content-Type", "application/json")
		}
	}

	return ledger.PaymentResult{
		PaymentID:       settlement.PaymentID,
		ProviderID:      settlement.ProviderID,
		InterfaceID:     settlement.InterfaceID,
		RequestDigest:   settlement.RequestDigest,
		BuyerHTTPStatus: status,
		ResponseHeaders: resultHeaders,
		ResponseBody:    body,
		CreatedAt:       time.Now().UTC(),
		UpdatedAt:       time.Now().UTC(),
	}, nil
}
