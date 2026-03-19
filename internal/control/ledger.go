package control

import (
	"net/http"

	"github.com/captain/x402-payment/internal/ledger"
	"github.com/captain/x402-payment/internal/registry"
	"github.com/gin-gonic/gin"
)

func (h *Handler) getLedger(c *gin.Context) {
	if h.ledger == nil {
		respondNotImplemented(c, "ledger query")
		return
	}

	limit, err := parseListLimit(c)
	if err != nil {
		respondJSONError(c, http.StatusBadRequest, "invalid_limit", err.Error())
		return
	}
	requestedAfter, err := parseOptionalTimeQuery(c, "requested_after")
	if err != nil {
		respondJSONError(c, http.StatusBadRequest, "invalid_requested_after", err.Error())
		return
	}
	requestedBefore, err := parseOptionalTimeQuery(c, "requested_before")
	if err != nil {
		respondJSONError(c, http.StatusBadRequest, "invalid_requested_before", err.Error())
		return
	}

	result, err := h.ledger.ListProviderLedger(c.Request.Context(), c.Param("providerID"), registry.LedgerQuery{
		SettlementStatus: c.Query("settlement_status"),
		InterfaceID:      c.Query("interface_id"),
		PaymentID:        c.Query("payment_id"),
		Limit:            limit + 1,
		Cursor:           c.Query("cursor"),
		RequestedAfter:   requestedAfter,
		RequestedBefore:  requestedBefore,
	})
	if err != nil {
		respondServiceError(c, "ledger_query_failed", err)
		return
	}

	if body, ok := result.(map[string]any); ok {
		settlements, _ := body["settlements"].([]ledger.SettlementLedgerEntry)
		invocations, _ := body["invocations"].([]ledger.InvocationRecord)
		results, _ := body["results"].([]registry.PaymentResultView)
		nextCursor := ""
		if len(settlements) > limit {
			nextCursor = registry.EncodeSettlementCursor(settlements[limit-1])
			paymentIDs := make(map[string]struct{}, limit)
			trimmed := settlements[:limit]
			for _, item := range trimmed {
				paymentIDs[item.PaymentID] = struct{}{}
			}
			settlements = trimmed
			filteredInvocations := make([]ledger.InvocationRecord, 0, len(invocations))
			for _, item := range invocations {
				if _, exists := paymentIDs[item.PaymentID]; exists {
					filteredInvocations = append(filteredInvocations, item)
				}
			}
			invocations = filteredInvocations
			filteredResults := make([]registry.PaymentResultView, 0, len(results))
			for _, item := range results {
				if _, exists := paymentIDs[item.PaymentID]; exists {
					filteredResults = append(filteredResults, item)
				}
			}
			results = filteredResults
		}
		result = LedgerListResponse{
			ProviderID:       c.Param("providerID"),
			SettlementStatus: c.Query("settlement_status"),
			InterfaceID:      c.Query("interface_id"),
			PaymentID:        c.Query("payment_id"),
			Invocations:      invocations,
			Settlements:      settlements,
			Results:          results,
			Limit:            limit,
			NextCursor:       nextCursor,
			Meta: QueryMeta{
				Limit:      limit,
				NextCursor: nextCursor,
			},
		}
	}

	c.JSON(http.StatusOK, result)
}

func (h *Handler) getPayment(c *gin.Context) {
	if h.ledger == nil {
		respondNotImplemented(c, "payment query")
		return
	}

	result, err := h.ledger.GetProviderPayment(c.Request.Context(), c.Param("providerID"), c.Param("paymentID"))
	if err != nil {
		respondServiceError(c, "payment_query_failed", err)
		return
	}

	c.JSON(http.StatusOK, result)
}
