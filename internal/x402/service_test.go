package x402

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/captain/x402-payment/internal/registry"
	paymentidentifier "github.com/coinbase/x402/go/extensions/paymentidentifier"
	officialtypes "github.com/coinbase/x402/go/types"
)

const (
	testNetwork       = "eip155:84532"
	testAsset         = "0x036CbD53842c5426634e7929541eC2318f3dCF7e"
	testPayTo         = "0x1111111111111111111111111111111111111111"
	testPayer         = "0x2222222222222222222222222222222222222222"
	testPaymentID     = "pay_weather_001_0001"
	testTransactionID = "0xtx123"
)

func TestServiceChallengeVerifyAndSettleWithFakeFacilitator(t *testing.T) {
	t.Parallel()

	facilitator := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/supported":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"kinds": []map[string]any{
					{
						"x402Version": 2,
						"scheme":      "exact",
						"network":     testNetwork,
						"extra":       map[string]any{},
					},
				},
				"extensions": []string{},
				"signers":    map[string][]string{},
			})
		case "/verify":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"isValid": true,
				"payer":   testPayer,
			})
		case "/settle":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success":     true,
				"transaction": testTransactionID,
				"network":     testNetwork,
				"payer":       testPayer,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer facilitator.Close()

	service := NewServiceWithConfig(testNetwork, facilitator.URL)
	if err := service.Initialize(context.Background()); err != nil {
		t.Fatalf("initialize service: %v", err)
	}

	route := registry.PublishedRoute{
		RouteID:        "prov_1:weather.v1.current:v1",
		ProviderID:     "prov_1",
		InterfaceID:    "weather.v1.current",
		Version:        "v1",
		Method:         "GET",
		PathPattern:    "/relay/providers/weather/v1/current",
		Price:          "1000",
		Network:        testNetwork,
		Asset:          testAsset,
		PayTo:          testPayTo,
		UpstreamTarget: "https://api.example.com/weather",
	}
	req := RequestContext{
		Method:  http.MethodGet,
		Path:    route.PathPattern,
		Headers: make(http.Header),
	}

	challenge, err := service.CreateChallenge(context.Background(), route, req)
	if err != nil {
		t.Fatalf("create challenge: %v", err)
	}

	required := decodePaymentRequiredHeader(t, challenge.Headers.Get(HeaderPaymentRequired))
	if len(required.Accepts) != 1 {
		t.Fatalf("expected one payment requirement, got %d", len(required.Accepts))
	}

	payload := officialtypes.PaymentPayload{
		X402Version: 2,
		Payload: map[string]any{
			"signature": "test-signature",
		},
		Accepted: required.Accepts[0],
		Extensions: map[string]any{
			paymentidentifier.PAYMENT_IDENTIFIER: map[string]any{
				"info": map[string]any{
					"required": true,
					"id":       testPaymentID,
				},
			},
		},
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	req.Headers.Set(HeaderPaymentSignature, base64.StdEncoding.EncodeToString(payloadBytes))

	verifyResult, err := service.Verify(context.Background(), route, req)
	if err != nil {
		t.Fatalf("verify payment: %v", err)
	}
	if verifyResult.PaymentID != testPaymentID {
		t.Fatalf("expected payment id %q, got %q", testPaymentID, verifyResult.PaymentID)
	}
	if verifyResult.Payer != testPayer {
		t.Fatalf("expected payer %q, got %q", testPayer, verifyResult.Payer)
	}

	settleResult, err := service.Settle(context.Background(), route, req, verifyResult)
	if err != nil {
		t.Fatalf("settle payment: %v", err)
	}
	if settleResult.TxHash != testTransactionID {
		t.Fatalf("expected tx hash %q, got %q", testTransactionID, settleResult.TxHash)
	}
	if settleResult.Headers.Get(HeaderPaymentResponse) == "" {
		t.Fatal("expected PAYMENT-RESPONSE header")
	}
}

func TestServiceInitializeRetriesAfterFailure(t *testing.T) {
	t.Parallel()

	var supportedCalls int
	facilitator := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/supported":
			supportedCalls++
			if supportedCalls == 1 {
				http.Error(w, "temporary unavailable", http.StatusBadGateway)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"kinds": []map[string]any{
					{
						"x402Version": 2,
						"scheme":      "exact",
						"network":     testNetwork,
						"extra":       map[string]any{},
					},
				},
				"extensions": []string{},
				"signers":    map[string][]string{},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer facilitator.Close()

	service := NewServiceWithConfig(testNetwork, facilitator.URL)
	if err := service.Initialize(context.Background()); err == nil {
		t.Fatal("expected first initialize to fail")
	}
	if service.IsInitialized() {
		t.Fatal("expected service to remain uninitialized after failed warmup")
	}
	if err := service.Initialize(context.Background()); err != nil {
		t.Fatalf("expected second initialize to succeed, got %v", err)
	}
	if !service.IsInitialized() {
		t.Fatal("expected service to be initialized after retry")
	}
	if got := service.LastInitializeError(); got != nil {
		t.Fatalf("expected no last initialize error after retry, got %v", got)
	}
	if supportedCalls != 2 {
		t.Fatalf("expected 2 supported calls, got %d", supportedCalls)
	}
}

func decodePaymentRequiredHeader(t *testing.T, header string) officialtypes.PaymentRequired {
	t.Helper()

	decoded, err := base64.StdEncoding.DecodeString(header)
	if err != nil {
		t.Fatalf("decode PAYMENT-REQUIRED header: %v", err)
	}

	var required officialtypes.PaymentRequired
	if err := json.Unmarshal(decoded, &required); err != nil {
		t.Fatalf("unmarshal PAYMENT-REQUIRED header: %v", err)
	}
	return required
}
