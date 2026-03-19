package x402

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/captain/x402-payment/internal/ledger"
	"github.com/captain/x402-payment/internal/registry"
	officialx402 "github.com/coinbase/x402/go"
	paymentidentifier "github.com/coinbase/x402/go/extensions/paymentidentifier"
	x402http "github.com/coinbase/x402/go/http"
	exactevmserver "github.com/coinbase/x402/go/mechanisms/evm/exact/server"
	officialtypes "github.com/coinbase/x402/go/types"
)

const (
	HeaderPaymentRequired  = "PAYMENT-REQUIRED"
	HeaderPaymentResponse  = "PAYMENT-RESPONSE"
	HeaderPaymentSignature = "PAYMENT-SIGNATURE"
	defaultNetwork         = "eip155:84532"
	defaultMainnetNetwork  = "eip155:8453"
	defaultMaxTimeout      = 300
)

var ErrNotImplemented = errors.New("x402 sdk integration is not wired yet")

type RequestContext struct {
	Method  string
	Path    string
	Headers http.Header
	Body    []byte
}

type ChallengeResult struct {
	Headers http.Header
	Body    any
}

type SettlementFailureResult struct {
	PaymentID      string
	Payer          string
	TxHash         string
	FacilitatorURL string
	ErrorDetail    string
	Headers        http.Header
}

type VerifyResult struct {
	PaymentID string
	Payer     string

	payload      officialtypes.PaymentPayload
	requirements officialtypes.PaymentRequirements
}

type SettleResult struct {
	PaymentID      string
	Payer          string
	TxHash         string
	FacilitatorURL string
	Headers        http.Header
}

type Service struct {
	server          *officialx402.X402ResourceServer
	facilitatorURL  string
	mu              sync.Mutex
	initialized     bool
	initializeError error
}

func NewService() *Service {
	return NewServiceWithConfig(defaultNetwork, "")
}

func NewServiceWithConfig(network, facilitatorURL string) *Service {
	normalizedNetwork := normalizeNetwork(network)
	if normalizedNetwork == "" {
		normalizedNetwork = defaultNetwork
	}

	client := x402http.NewHTTPFacilitatorClient(&x402http.FacilitatorConfig{
		URL: strings.TrimSpace(facilitatorURL),
	})
	server := officialx402.Newx402ResourceServer(
		officialx402.WithSchemeServer(officialx402.Network(normalizedNetwork), exactevmserver.NewExactEvmScheme()),
		officialx402.WithFacilitatorClient(client),
	)
	server.RegisterExtension(paymentidentifier.PaymentIdentifierResourceServerExtension)

	return &Service{
		server:         server,
		facilitatorURL: client.URL(),
	}
}

func (s *Service) Initialize(ctx context.Context) error {
	if s == nil || s.server == nil {
		return ErrNotImplemented
	}
	if ctx == nil {
		ctx = context.Background()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.initialized {
		return nil
	}
	s.initializeError = s.server.Initialize(ctx)
	if s.initializeError == nil {
		s.initialized = true
	}
	return s.initializeError
}

func (s *Service) LastInitializeError() error {
	if s == nil {
		return ErrNotImplemented
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.initializeError
}

func (s *Service) IsInitialized() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.initialized
}

func (s *Service) CreateChallenge(ctx context.Context, route registry.PublishedRoute, req RequestContext) (ChallengeResult, error) {
	return s.CreateChallengeWithError(ctx, route, req, "")
}

func (s *Service) CreateChallengeWithError(ctx context.Context, route registry.PublishedRoute, req RequestContext, errorMessage string) (ChallengeResult, error) {
	requirements, err := s.requirementsForRoute(ctx, route)
	if err != nil {
		return ChallengeResult{}, err
	}

	paymentRequired := s.server.CreatePaymentRequiredResponse(
		requirements,
		buildResourceInfo(route, req),
		strings.TrimSpace(errorMessage),
		map[string]interface{}{
			paymentidentifier.PAYMENT_IDENTIFIER: paymentidentifier.DeclarePaymentIdentifierExtension(true),
		},
	)
	encodedHeader, err := encodeBase64JSON(paymentRequired)
	if err != nil {
		return ChallengeResult{}, err
	}

	headers := make(http.Header)
	headers.Set(HeaderPaymentRequired, encodedHeader)

	return ChallengeResult{
		Headers: headers,
		Body:    paymentRequired,
	}, nil
}

func (r SettleResult) ToLedgerEntry(route registry.PublishedRoute) ledger.SettlementLedgerEntry {
	now := time.Now().UTC()
	return ledger.SettlementLedgerEntry{
		LedgerID:          route.RouteID + ":" + r.PaymentID,
		PaymentID:         r.PaymentID,
		ProviderID:        route.ProviderID,
		InterfaceID:       route.InterfaceID,
		SettlementStatus:  "settled",
		FulfillmentStatus: "succeeded",
		Payer:             r.Payer,
		PayTo:             route.PayTo,
		Amount:            route.Price,
		Asset:             route.Asset,
		Network:           normalizeNetwork(route.Network),
		FacilitatorURL:    r.FacilitatorURL,
		TxHash:            r.TxHash,
		RequestedAt:       now,
		ResolvedAt:        now,
	}
}

func (r SettlementFailureResult) ToUnknownLedgerEntry(route registry.PublishedRoute) ledger.SettlementLedgerEntry {
	now := time.Now().UTC()
	return ledger.SettlementLedgerEntry{
		LedgerID:          route.RouteID + ":" + r.PaymentID,
		PaymentID:         r.PaymentID,
		ProviderID:        route.ProviderID,
		InterfaceID:       route.InterfaceID,
		SettlementStatus:  "unknown",
		FulfillmentStatus: "succeeded",
		Payer:             r.Payer,
		PayTo:             route.PayTo,
		Amount:            route.Price,
		Asset:             route.Asset,
		Network:           normalizeNetwork(route.Network),
		FacilitatorURL:    r.FacilitatorURL,
		TxHash:            r.TxHash,
		RequestedAt:       now,
		ResolvedAt:        now,
		ErrorDetail:       r.ErrorDetail,
	}
}

func (s *Service) requirementsForRoute(ctx context.Context, route registry.PublishedRoute) ([]officialtypes.PaymentRequirements, error) {
	if s == nil || s.server == nil {
		return nil, ErrNotImplemented
	}

	resourceConfig, err := buildResourceConfig(route)
	if err != nil {
		return nil, err
	}

	return s.server.BuildPaymentRequirementsFromConfig(ctx, resourceConfig)
}

func buildResourceConfig(route registry.PublishedRoute) (officialx402.ResourceConfig, error) {
	if strings.TrimSpace(route.PayTo) == "" {
		return officialx402.ResourceConfig{}, fmt.Errorf("published route pay_to must not be empty")
	}
	if strings.TrimSpace(route.Price) == "" {
		return officialx402.ResourceConfig{}, fmt.Errorf("published route price must not be empty")
	}

	price := officialx402.Price(route.Price)
	if strings.TrimSpace(route.Asset) != "" {
		price = map[string]interface{}{
			"amount": route.Price,
			"asset":  route.Asset,
		}
	}

	return officialx402.ResourceConfig{
		Scheme:            "exact",
		PayTo:             route.PayTo,
		Price:             price,
		Network:           officialx402.Network(normalizeNetwork(route.Network)),
		MaxTimeoutSeconds: defaultMaxTimeout,
	}, nil
}

func buildResourceInfo(route registry.PublishedRoute, req RequestContext) *officialtypes.ResourceInfo {
	url := strings.TrimSpace(req.Path)
	if url == "" {
		url = route.PathPattern
	}

	return &officialtypes.ResourceInfo{
		URL:         url,
		Description: route.InterfaceID,
		MimeType:    "application/json",
	}
}

func decodePaymentPayload(req RequestContext) (*officialtypes.PaymentPayload, []byte, error) {
	header := strings.TrimSpace(req.Headers.Get(HeaderPaymentSignature))
	if header == "" {
		header = strings.TrimSpace(req.Headers.Get(strings.ToLower(HeaderPaymentSignature)))
	}
	if header == "" {
		return nil, nil, fmt.Errorf("missing %s header", HeaderPaymentSignature)
	}

	payloadBytes, err := base64.StdEncoding.DecodeString(header)
	if err != nil {
		return nil, nil, fmt.Errorf("decode %s header: %w", HeaderPaymentSignature, err)
	}

	version, err := officialtypes.DetectVersion(payloadBytes)
	if err != nil {
		return nil, nil, fmt.Errorf("detect x402 payment version: %w", err)
	}
	if version != 2 {
		return nil, nil, fmt.Errorf("only x402 v2 is supported, got v%d", version)
	}

	payload, err := officialtypes.ToPaymentPayload(payloadBytes)
	if err != nil {
		return nil, nil, fmt.Errorf("unmarshal x402 payment payload: %w", err)
	}
	return payload, payloadBytes, nil
}

func paymentIDForPayload(payload officialtypes.PaymentPayload, raw []byte) string {
	if id, err := paymentidentifier.ExtractPaymentIdentifier(officialx402.PaymentPayload(payload), true); err == nil && strings.TrimSpace(id) != "" {
		return id
	}

	sum := sha256.Sum256(raw)
	return "pay_" + hex.EncodeToString(sum[:])
}

func encodeBase64JSON(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("marshal header payload: %w", err)
	}
	return base64.StdEncoding.EncodeToString(data), nil
}

func normalizeNetwork(network string) string {
	switch strings.ToLower(strings.TrimSpace(network)) {
	case "", "base-sepolia":
		return defaultNetwork
	case "base":
		return defaultMainnetNetwork
	default:
		return strings.TrimSpace(network)
	}
}
