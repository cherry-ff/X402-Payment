package x402

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/captain/x402-payment/internal/registry"
	officialx402 "github.com/coinbase/x402/go"
)

func (s *Service) Settle(ctx context.Context, route registry.PublishedRoute, req RequestContext, verify VerifyResult) (SettleResult, error) {
	_ = route
	_ = req

	if err := s.Initialize(ctx); err != nil {
		return SettleResult{}, fmt.Errorf("initialize x402 server: %w", err)
	}
	if verify.requirements.Scheme == "" {
		return SettleResult{}, fmt.Errorf("verify result is missing matched payment requirements")
	}

	settleResult, err := s.server.SettlePayment(ctx, verify.payload, verify.requirements)
	if err != nil {
		return SettleResult{}, err
	}
	if settleResult == nil {
		return SettleResult{}, fmt.Errorf("settle returned no result")
	}
	if !settleResult.Success {
		return SettleResult{}, fmt.Errorf("payment settlement failed: %s", strings.TrimSpace(firstNonEmpty(settleResult.ErrorMessage, settleResult.ErrorReason)))
	}

	encodedHeader, err := encodeBase64JSON(*settleResult)
	if err != nil {
		return SettleResult{}, err
	}

	headers := make(http.Header)
	headers.Set(HeaderPaymentResponse, encodedHeader)

	return SettleResult{
		PaymentID:      verify.PaymentID,
		Payer:          firstNonEmpty(settleResult.Payer, verify.Payer),
		TxHash:         settleResult.Transaction,
		FacilitatorURL: s.facilitatorURL,
		Headers:        headers,
	}, nil
}

func (s *Service) BuildSettlementFailure(_ context.Context, verify VerifyResult, settleErr error) SettlementFailureResult {
	response := officialx402.SettleResponse{
		Success:      false,
		ErrorReason:  "settlement_failed",
		ErrorMessage: strings.TrimSpace(settleErr.Error()),
		Payer:        verify.Payer,
		Network:      officialx402.Network(verify.requirements.Network),
	}

	var typedErr *officialx402.SettleError
	if errors.As(settleErr, &typedErr) {
		response.ErrorReason = firstNonEmpty(typedErr.ErrorReason, response.ErrorReason)
		response.ErrorMessage = firstNonEmpty(typedErr.ErrorMessage, response.ErrorMessage)
		response.Payer = firstNonEmpty(typedErr.Payer, response.Payer)
		if typedErr.Network != "" {
			response.Network = typedErr.Network
		}
		response.Transaction = typedErr.Transaction
	}

	headers := make(http.Header)
	if encodedHeader, err := encodeBase64JSON(response); err == nil {
		headers.Set(HeaderPaymentResponse, encodedHeader)
	}

	return SettlementFailureResult{
		PaymentID:      verify.PaymentID,
		Payer:          firstNonEmpty(response.Payer, verify.Payer),
		TxHash:         response.Transaction,
		FacilitatorURL: s.facilitatorURL,
		ErrorDetail:    firstNonEmpty(response.ErrorMessage, response.ErrorReason, settleErr.Error()),
		Headers:        headers,
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
