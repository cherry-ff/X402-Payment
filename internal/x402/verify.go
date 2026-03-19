package x402

import (
	"context"
	"fmt"
	"strings"

	"github.com/captain/x402-payment/internal/registry"
)

func (s *Service) Verify(ctx context.Context, route registry.PublishedRoute, req RequestContext) (VerifyResult, error) {
	if err := s.Initialize(ctx); err != nil {
		return VerifyResult{}, fmt.Errorf("initialize x402 server: %w", err)
	}

	requirements, err := s.requirementsForRoute(ctx, route)
	if err != nil {
		return VerifyResult{}, err
	}

	payload, rawPayload, err := decodePaymentPayload(req)
	if err != nil {
		return VerifyResult{}, err
	}

	matchingRequirements := s.server.FindMatchingRequirements(requirements, *payload)
	if matchingRequirements == nil {
		return VerifyResult{}, fmt.Errorf("payment does not match published route requirements")
	}

	verifyResult, err := s.server.VerifyPayment(ctx, *payload, *matchingRequirements)
	if err != nil {
		return VerifyResult{}, err
	}
	if verifyResult == nil {
		return VerifyResult{}, fmt.Errorf("verify returned no result")
	}
	if !verifyResult.IsValid {
		return VerifyResult{}, fmt.Errorf("payment invalid: %s", strings.TrimSpace(firstNonEmpty(verifyResult.InvalidMessage, verifyResult.InvalidReason)))
	}

	return VerifyResult{
		PaymentID:    paymentIDForPayload(*payload, rawPayload),
		Payer:        verifyResult.Payer,
		payload:      *payload,
		requirements: *matchingRequirements,
	}, nil
}
