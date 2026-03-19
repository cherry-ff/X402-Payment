package gateway

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/captain/x402-payment/internal/audit"
	"github.com/captain/x402-payment/internal/ledger"
	"github.com/captain/x402-payment/internal/provider"
	"github.com/captain/x402-payment/internal/registry"
)

type ProviderManagedRecoveryOutcome struct {
	Handled     bool
	State       string
	OperationID string
	ErrorDetail string
	Result      *ledger.PaymentResult
}

func (h *Handler) RecoverProviderManagedResult(ctx context.Context, settlement ledger.SettlementLedgerEntry) (ProviderManagedRecoveryOutcome, error) {
	var outcome ProviderManagedRecoveryOutcome
	if h.matcher == nil || h.providers == nil || h.ledger == nil {
		return outcome, nil
	}

	route, err := h.matcher.GetByProviderInterface(ctx, settlement.ProviderID, settlement.InterfaceID)
	if errors.Is(err, registry.ErrRouteNotFound) {
		return outcome, nil
	}
	if err != nil {
		return outcome, err
	}
	if !route.IsProviderManagedExecution() {
		return outcome, nil
	}

	method, target, ok := route.ProviderManagedStatusRequest(settlement.PaymentID, settlement.RequestDigest)
	if !ok {
		return outcome, nil
	}

	headers := make(http.Header)
	headers.Set(headerUpstreamIdempotencyKey, settlement.PaymentID)
	headers.Set(headerUpstreamPaymentID, settlement.PaymentID)
	headers.Set(headerUpstreamRequestDigest, settlement.RequestDigest)

	resp, err := h.providers.Invoke(ctx, route, provider.Request{
		Method:  method,
		URL:     target,
		Headers: headers,
	})
	if err != nil {
		return outcome, err
	}

	envelope, hasEnvelope, err := parseProviderManagedStatusEnvelope(resp)
	if err != nil {
		return outcome, err
	}
	if hasEnvelope {
		outcome.Handled = true
		outcome.State = envelope.State
		outcome.OperationID = strings.TrimSpace(envelope.OperationID)
		switch envelope.State {
		case "pending":
			if outcome.OperationID != "" && outcome.OperationID != settlement.ProviderOperationID {
				settlement.ProviderOperationID = outcome.OperationID
				if err := h.recordSettlement(ctx, settlement); err != nil {
					return outcome, err
				}
			}
			return outcome, nil
		case "failed":
			settlement.ProviderOperationID = outcome.OperationID
			settlement.FulfillmentStatus = "failed"
			settlement.ErrorDetail = strings.TrimSpace(envelope.ErrorDetail)
			settlement.ResolvedAt = time.Now().UTC()
			if err := h.recordSettlement(ctx, settlement); err != nil {
				return outcome, err
			}
			if err := h.recordInvocation(ctx, ledger.InvocationRecord{
				InvocationID:      newInvocationID(),
				PaymentID:         settlement.PaymentID,
				ProviderID:        settlement.ProviderID,
				InterfaceID:       settlement.InterfaceID,
				RequestDigest:     settlement.RequestDigest,
				SettlementStatus:  settlement.SettlementStatus,
				FulfillmentStatus: "failed",
				BuyerHTTPStatus:   http.StatusBadGateway,
				TxHash:            settlement.TxHash,
				ErrorCode:         "provider_result_failed",
				ErrorDetail:       settlement.ErrorDetail,
				CreatedAt:         time.Now().UTC(),
				UpdatedAt:         time.Now().UTC(),
			}); err != nil {
				return outcome, err
			}
			if err := h.appendAudit(ctx, audit.EventProviderResultFailed, route, settlement.PaymentID, map[string]any{
				"provider_managed": true,
				"status_target":    target,
				"operation_id":     outcome.OperationID,
				"error_detail":     settlement.ErrorDetail,
			}); err != nil {
				return outcome, err
			}
			outcome.ErrorDetail = settlement.ErrorDetail
			return outcome, nil
		case "succeeded":
			settlement.ProviderOperationID = outcome.OperationID
			recorded, err := buildRecoveredPaymentResult(settlement, resp, envelope)
			if err != nil {
				return outcome, err
			}
			h.applyResultRetention(route, &recorded)
			settlement.FulfillmentStatus = "succeeded"
			settlement.ErrorDetail = ""
			settlement.ResolvedAt = time.Now().UTC()
			if err := h.recordSettlementWithResult(ctx, settlement, recorded); err != nil {
				return outcome, err
			}
			if err := h.recordInvocation(ctx, ledger.InvocationRecord{
				InvocationID:       newInvocationID(),
				PaymentID:          settlement.PaymentID,
				ProviderID:         settlement.ProviderID,
				InterfaceID:        settlement.InterfaceID,
				RequestDigest:      settlement.RequestDigest,
				SettlementStatus:   settlement.SettlementStatus,
				FulfillmentStatus:  "succeeded",
				BuyerHTTPStatus:    recorded.BuyerHTTPStatus,
				UpstreamHTTPStatus: resp.StatusCode,
				TxHash:             settlement.TxHash,
				CreatedAt:          time.Now().UTC(),
				UpdatedAt:          time.Now().UTC(),
			}); err != nil {
				return outcome, err
			}
			if err := h.appendAudit(ctx, audit.EventProviderResultRecovered, route, settlement.PaymentID, map[string]any{
				"provider_managed": true,
				"status_target":    target,
				"operation_id":     outcome.OperationID,
			}); err != nil {
				return outcome, err
			}
			outcome.Result = &recorded
			return outcome, nil
		}
	}

	if resp.StatusCode == http.StatusAccepted {
		outcome.Handled = true
		outcome.State = "pending"
		return outcome, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return outcome, errors.New("provider status endpoint did not return a recoverable result")
	}

	recorded, err := buildRecoveredPaymentResult(settlement, resp, providerManagedStatusEnvelope{})
	if err != nil {
		return outcome, err
	}
	h.applyResultRetention(route, &recorded)
	settlement.FulfillmentStatus = "succeeded"
	settlement.ErrorDetail = ""
	settlement.ResolvedAt = time.Now().UTC()
	if err := h.recordSettlementWithResult(ctx, settlement, recorded); err != nil {
		return outcome, err
	}
	if err := h.appendAudit(ctx, audit.EventProviderResultRecovered, route, settlement.PaymentID, map[string]any{
		"provider_managed": true,
		"status_target":    target,
	}); err != nil {
		return outcome, err
	}
	outcome.Handled = true
	outcome.State = "succeeded"
	outcome.Result = &recorded
	return outcome, nil
}
