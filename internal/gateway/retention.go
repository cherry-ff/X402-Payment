package gateway

import (
	"time"

	"github.com/captain/x402-payment/internal/ledger"
	"github.com/captain/x402-payment/internal/registry"
)

func (h *Handler) applyResultRetention(route registry.PublishedRoute, result *ledger.PaymentResult) {
	if h == nil || result == nil {
		return
	}
	now := result.CreatedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	switch route.InterfaceTypeValue() {
	case registry.InterfaceTypeEffectfulWrite:
		result.RetentionClass = ledger.ResultRetentionDurable
		result.RetainUntil = nil
	case registry.InterfaceTypeIdempotentWrite:
		result.RetentionClass = ledger.ResultRetentionEphemeral
		if h.idempotentWriteResultTTL > 0 {
			retainUntil := now.Add(h.idempotentWriteResultTTL)
			result.RetainUntil = &retainUntil
		}
	default:
		result.RetentionClass = ledger.ResultRetentionEphemeral
		if h.readOnlyResultTTL > 0 {
			retainUntil := now.Add(h.readOnlyResultTTL)
			result.RetainUntil = &retainUntil
		}
	}
}
