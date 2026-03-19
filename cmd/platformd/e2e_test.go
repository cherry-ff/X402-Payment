package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/captain/x402-payment/internal/audit"
	"github.com/captain/x402-payment/internal/control"
	"github.com/captain/x402-payment/internal/gateway"
	"github.com/captain/x402-payment/internal/ledger"
	"github.com/captain/x402-payment/internal/provider"
	"github.com/captain/x402-payment/internal/registry"
	x402facade "github.com/captain/x402-payment/internal/x402"
	paymentidentifier "github.com/coinbase/x402/go/extensions/paymentidentifier"
	officialtypes "github.com/coinbase/x402/go/types"
	"github.com/gin-gonic/gin"
)

const (
	e2eNetwork   = "eip155:84532"
	e2eAsset     = "0x036CbD53842c5426634e7929541eC2318f3dCF7e"
	e2ePayTo     = "0x1111111111111111111111111111111111111111"
	e2ePaymentID = "pay_e2e_0000000001"
)

func TestPlatformEndToEndInMemory(t *testing.T) {
	gin.SetMode(gin.TestMode)

	facilitator := newE2EFakeFacilitator(t)
	defer facilitator.Close()

	upstream := newLocalServerOrSkip(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true,"source":"demo-upstream"}`)
	}))
	defer upstream.Close()

	auditSink := audit.NewMemorySink()
	ledgerStore := ledger.NewMemoryStore()
	routeIndex := registry.NewInMemoryRouteIndex()
	validator := registry.NewValidator(e2eNetwork)
	publisher := registry.NewPublisher(validator, routeIndex)
	service := registry.NewMemoryService(publisher, auditSink, auditSink, ledgerStore)
	payments := x402facade.NewServiceWithConfig(e2eNetwork, facilitator.URL)
	if err := payments.Initialize(context.Background()); err != nil {
		t.Fatalf("initialize x402 service: %v", err)
	}

	router := gin.New()
	controlHandler := control.NewHandler(service, service, service, service, service)
	controlHandler.RegisterRoutes(router.Group("/platform"))
	relayHandler := gateway.NewHandler(
		routeIndex,
		payments,
		provider.NewAdapter(nil, provider.Config{
			AllowPrivateUpstreams: true,
			AllowHTTPUpstreams:    true,
		}),
		auditSink,
		ledgerStore,
	)
	relayHandler.RegisterRoutes(router.Group("/relay"))

	providerID, apiKey := createProviderE2E(t, router)
	submitManifestE2E(t, router, providerID, apiKey, upstream.URL)
	publishManifestE2E(t, router, providerID, apiKey)

	challengeReq := httptest.NewRequest(http.MethodGet, "/relay/providers/weather/v1/current", nil)
	challengeRec := httptest.NewRecorder()
	router.ServeHTTP(challengeRec, challengeReq)
	if challengeRec.Code != http.StatusPaymentRequired {
		t.Fatalf("expected 402, got %d: %s", challengeRec.Code, challengeRec.Body.String())
	}
	if challengeRec.Header().Get(x402facade.HeaderPaymentRequired) == "" {
		t.Fatal("expected PAYMENT-REQUIRED header")
	}

	payReq := httptest.NewRequest(http.MethodGet, "/relay/providers/weather/v1/current", nil)
	payReq.Header.Set(x402facade.HeaderPaymentSignature, buildE2EPaymentSignature(t))
	payRec := httptest.NewRecorder()
	router.ServeHTTP(payRec, payReq)
	if payRec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", payRec.Code, payRec.Body.String())
	}
	if got := payRec.Body.String(); got == "" || got == "{}" {
		t.Fatalf("expected upstream response body, got %q", got)
	}

	ledgerReq := httptest.NewRequest(http.MethodGet, "/platform/providers/"+providerID+"/ledger", nil)
	ledgerReq.Header.Set("Authorization", "Bearer "+apiKey)
	ledgerRec := httptest.NewRecorder()
	router.ServeHTTP(ledgerRec, ledgerReq)
	if ledgerRec.Code != http.StatusOK {
		t.Fatalf("expected ledger 200, got %d: %s", ledgerRec.Code, ledgerRec.Body.String())
	}
}

func createProviderE2E(t *testing.T, router http.Handler) (string, string) {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, "/platform/providers", mustJSONBody(t, map[string]any{
		"display_name":             "E2E Weather",
		"default_network":          e2eNetwork,
		"default_asset":            "usdc",
		"default_pay_to":           e2ePayTo,
		"allowed_pay_to_addresses": []string{e2ePayTo},
	}))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	var body struct {
		Provider registry.Provider `json:"provider"`
		APIKey   string            `json:"api_key"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal provider response: %v", err)
	}
	return body.Provider.ProviderID, body.APIKey
}

func submitManifestE2E(t *testing.T, router http.Handler, providerID, apiKey, upstreamURL string) {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, "/platform/providers/"+providerID+"/manifests", mustJSONBody(t, map[string]any{
		"interface_id":                "weather.v1.current",
		"version":                     "v1",
		"title":                       "Current Weather",
		"description":                 "Returns current weather",
		"public_method":               "GET",
		"public_path":                 "/relay/providers/weather/v1/current",
		"upstream_mode":               "http",
		"upstream_target":             upstreamURL,
		"price":                       "1000",
		"network":                     e2eNetwork,
		"asset":                       e2eAsset,
		"pay_to":                      e2ePayTo,
		"scheme":                      "exact",
		"payment_identifier_required": true,
		"interface_type":              "read_only",
		"execution_mode":              "proxy_after_verify",
		"auth_mode":                   "none",
		"timeout_ms":                  8000,
		"request_schema":              "{}",
		"response_schema":             "{}",
		"extensions":                  "{}",
	}))
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
}

func publishManifestE2E(t *testing.T, router http.Handler, providerID, apiKey string) {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, "/platform/providers/"+providerID+"/manifests/weather.v1.current/publish", nil)
	req.Header.Set("Authorization", "Bearer "+apiKey)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
}

func buildE2EPaymentSignature(t *testing.T) string {
	t.Helper()

	payload := officialtypes.PaymentPayload{
		X402Version: 2,
		Payload: map[string]any{
			"signature": "good-signature",
		},
		Accepted: officialtypes.PaymentRequirements{
			Scheme:            "exact",
			Network:           e2eNetwork,
			Asset:             e2eAsset,
			Amount:            "1000",
			PayTo:             e2ePayTo,
			MaxTimeoutSeconds: 300,
		},
		Extensions: map[string]any{
			paymentidentifier.PAYMENT_IDENTIFIER: map[string]any{
				"info": map[string]any{
					"required": true,
					"id":       e2ePaymentID,
				},
			},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payment payload: %v", err)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

func mustJSONBody(t *testing.T, payload map[string]any) *jsonBodyReader {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	return &jsonBodyReader{raw: raw}
}

type jsonBodyReader struct {
	raw []byte
}

func (r *jsonBodyReader) Read(p []byte) (int, error) {
	if len(r.raw) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.raw)
	r.raw = r.raw[n:]
	return n, nil
}

func (r *jsonBodyReader) Close() error {
	return nil
}

func newE2EFakeFacilitator(t *testing.T) *httptest.Server {
	t.Helper()

	return newLocalServerOrSkip(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/supported":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"kinds": []map[string]any{
					{
						"x402Version": 2,
						"scheme":      "exact",
						"network":     e2eNetwork,
						"extra":       map[string]any{},
					},
				},
				"extensions": []string{},
				"signers":    map[string][]string{},
			})
		case "/verify":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"isValid": true,
				"payer":   "0x2222222222222222222222222222222222222222",
			})
		case "/settle":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success":     true,
				"transaction": "0xfake_e2e",
				"network":     e2eNetwork,
				"payer":       "0x2222222222222222222222222222222222222222",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprintf(w, `{"error":"unknown path %s"}`, r.URL.Path)
		}
	}))
}

func newLocalServerOrSkip(t *testing.T, handler http.Handler) (server *httptest.Server) {
	t.Helper()

	defer func() {
		if recovered := recover(); recovered != nil {
			message := fmt.Sprint(recovered)
			if strings.Contains(strings.ToLower(message), "operation not permitted") || strings.Contains(strings.ToLower(message), "failed to listen on a port") {
				t.Skipf("skipping local listener test in restricted environment: %v", recovered)
			}
			panic(recovered)
		}
	}()

	server = httptest.NewServer(handler)
	return server
}
