package gateway

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/captain/x402-payment/internal/audit"
	"github.com/captain/x402-payment/internal/ledger"
	"github.com/captain/x402-payment/internal/provider"
	"github.com/captain/x402-payment/internal/registry"
	x402facade "github.com/captain/x402-payment/internal/x402"
	paymentidentifier "github.com/coinbase/x402/go/extensions/paymentidentifier"
	officialtypes "github.com/coinbase/x402/go/types"
	"github.com/gin-gonic/gin"
)

const (
	testGatewayNetwork   = "eip155:84532"
	testGatewayAsset     = "0x036CbD53842c5426634e7929541eC2318f3dCF7e"
	testGatewayPayTo     = "0x1111111111111111111111111111111111111111"
	testGatewayPaymentID = "pay_gateway_0000001"
	testGatewayPayer     = "0x2222222222222222222222222222222222222222"
)

func TestRelayReturns402WhenPublishedRouteNeedsPayment(t *testing.T) {
	gin.SetMode(gin.TestMode)
	index := registry.NewInMemoryRouteIndex()
	if err := index.Add(t.Context(), newTestRoute("https://api.example.com/weather")); err != nil {
		t.Fatalf("seed route index: %v", err)
	}

	router := gin.New()
	handler := NewHandler(index, x402facade.NewService(), provider.NewAdapter(nil, provider.Config{}), audit.NewMySQLSink(nil), ledger.NewMySQLStore(nil))
	group := router.Group("/relay")
	handler.RegisterRoutes(group)

	req := httptest.NewRequest(http.MethodGet, "/relay/providers/weather/v1/current", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("expected 402, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get(x402facade.HeaderPaymentRequired) == "" {
		t.Fatal("expected PAYMENT-REQUIRED header to be set")
	}

	rawHeader, err := base64.StdEncoding.DecodeString(rec.Header().Get(x402facade.HeaderPaymentRequired))
	if err != nil {
		t.Fatalf("decode PAYMENT-REQUIRED header: %v", err)
	}

	var paymentRequired officialtypes.PaymentRequired
	if err := json.Unmarshal(rawHeader, &paymentRequired); err != nil {
		t.Fatalf("unmarshal PAYMENT-REQUIRED header: %v", err)
	}

	if paymentRequired.X402Version != 2 {
		t.Fatalf("expected x402 version 2, got %d", paymentRequired.X402Version)
	}
	if len(paymentRequired.Accepts) != 1 {
		t.Fatalf("expected exactly one payment option, got %d", len(paymentRequired.Accepts))
	}
	if paymentRequired.Accepts[0].Network != testGatewayNetwork {
		t.Fatalf("expected CAIP-2 network, got %q", paymentRequired.Accepts[0].Network)
	}
}

func TestComputeRequestDigestFromURLPreservesEncodedQueryString(t *testing.T) {
	digest := computeRequestDigest(
		http.MethodPost,
		"/relay/providers/weather/v1/current",
		"city=shanghai&units=metric%2Fsi",
		[]byte(`{"city":"shanghai"}`),
	)
	if digest != "e60730bfa47887eb54573ae01c75bf3a02fd5b36f452d5fb923041b7a6585f99" {
		t.Fatalf("unexpected digest: %s", digest)
	}
}

func TestRelayInvalidPaymentReturnsRechallenge(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facilitator := newFakeFacilitator(t, false, false)
	defer facilitator.Close()

	index := registry.NewInMemoryRouteIndex()
	route := newTestRoute("https://api.example.com/weather")
	if err := index.Add(t.Context(), route); err != nil {
		t.Fatalf("seed route index: %v", err)
	}
	auditSink := &recordingAuditSink{}
	ledgerWriter := &recordingLedgerWriter{}

	router := gin.New()
	handler := NewHandler(
		index,
		x402facade.NewServiceWithConfig(testGatewayNetwork, facilitator.URL),
		provider.NewAdapter(nil, provider.Config{}),
		auditSink,
		ledgerWriter,
	)
	handler.RegisterRoutes(router.Group("/relay"))

	req := httptest.NewRequest(http.MethodGet, route.PathPattern, nil)
	req.Header.Set(x402facade.HeaderPaymentSignature, buildPaymentSignatureHeader(t, route, "bad-signature"))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("expected 402, got %d: %s", rec.Code, rec.Body.String())
	}

	required := decodePaymentRequiredHeaderValue(t, rec.Header().Get(x402facade.HeaderPaymentRequired))
	if required.Error == "" {
		t.Fatal("expected rechallenge error message")
	}
	if !hasAuditEvent(auditSink.events, audit.EventPaymentVerifyFailed) {
		t.Fatal("expected payment_verify_failed audit event")
	}
	if len(ledgerWriter.invocations) != 0 {
		t.Fatalf("expected no invocation ledger records on verify failure, got %d", len(ledgerWriter.invocations))
	}
}

func TestRelaySettleFailureReturns503WithPaymentResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facilitator := newFakeFacilitator(t, true, false)
	defer facilitator.Close()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()

	index := registry.NewInMemoryRouteIndex()
	route := newTestRoute(upstream.URL)
	if err := index.Add(t.Context(), route); err != nil {
		t.Fatalf("seed route index: %v", err)
	}
	auditSink := &recordingAuditSink{}
	ledgerWriter := &recordingLedgerWriter{}

	router := gin.New()
	handler := NewHandler(
		index,
		x402facade.NewServiceWithConfig(testGatewayNetwork, facilitator.URL),
		provider.NewAdapter(nil, provider.Config{
			AllowPrivateUpstreams: true,
			AllowHTTPUpstreams:    true,
		}),
		auditSink,
		ledgerWriter,
	)
	handler.RegisterRoutes(router.Group("/relay"))

	signatureHeader := buildPaymentSignatureHeader(t, route, "good-signature")
	req := httptest.NewRequest(http.MethodGet, route.PathPattern, nil)
	req.Header.Set(x402facade.HeaderPaymentSignature, signatureHeader)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get(x402facade.HeaderPaymentResponse) == "" {
		t.Fatal("expected PAYMENT-RESPONSE header on settlement failure")
	}
	if len(ledgerWriter.settlements) != 1 {
		t.Fatalf("expected one settlement ledger entry, got %d", len(ledgerWriter.settlements))
	}
	if ledgerWriter.settlements[0].SettlementStatus != "unknown" {
		t.Fatalf("expected unknown settlement status, got %q", ledgerWriter.settlements[0].SettlementStatus)
	}
	if len(ledgerWriter.invocations) != 1 {
		t.Fatalf("expected one invocation ledger entry, got %d", len(ledgerWriter.invocations))
	}
	if ledgerWriter.invocations[0].SettlementStatus != "unknown" {
		t.Fatalf("expected invocation settlement status unknown, got %q", ledgerWriter.invocations[0].SettlementStatus)
	}
	if !hasAuditEvent(auditSink.events, audit.EventSettlementUnknown) {
		t.Fatal("expected settlement_unknown audit event")
	}
}

func TestRelayRespectsPublishedRouteTimeout(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facilitator := newFakeFacilitator(t, true, true)
	defer facilitator.Close()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()

	index := registry.NewInMemoryRouteIndex()
	route := newTestRoute(upstream.URL)
	route.TimeoutMS = 10
	if err := index.Add(t.Context(), route); err != nil {
		t.Fatalf("seed route index: %v", err)
	}
	auditSink := &recordingAuditSink{}
	ledgerWriter := &recordingLedgerWriter{}

	router := gin.New()
	handler := NewHandler(
		index,
		x402facade.NewServiceWithConfig(testGatewayNetwork, facilitator.URL),
		provider.NewAdapter(nil, provider.Config{
			AllowPrivateUpstreams: true,
			AllowHTTPUpstreams:    true,
		}),
		auditSink,
		ledgerWriter,
	)
	handler.RegisterRoutes(router.Group("/relay"))

	signatureHeader := buildPaymentSignatureHeader(t, route, "good-signature")
	req := httptest.NewRequest(http.MethodGet, route.PathPattern, nil)
	req.Header.Set(x402facade.HeaderPaymentSignature, signatureHeader)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d: %s", rec.Code, rec.Body.String())
	}
	if len(ledgerWriter.invocations) != 1 {
		t.Fatalf("expected one invocation ledger entry, got %d", len(ledgerWriter.invocations))
	}
	if ledgerWriter.invocations[0].SettlementStatus != "not_started" {
		t.Fatalf("expected not_started settlement status, got %q", ledgerWriter.invocations[0].SettlementStatus)
	}
	if !hasAuditEvent(auditSink.events, audit.EventProviderInvocationFailed) {
		t.Fatal("expected provider_invocation_failed audit event")
	}
}

func TestRelayRejectsDuplicateSettledPayment(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facilitator := newFakeFacilitator(t, true, true)
	defer facilitator.Close()

	var upstreamCalls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()

	index := registry.NewInMemoryRouteIndex()
	route := newTestRoute(upstream.URL)
	if err := index.Add(t.Context(), route); err != nil {
		t.Fatalf("seed route index: %v", err)
	}
	ledgerStore := ledger.NewMemoryStore()

	router := gin.New()
	handler := NewHandler(
		index,
		x402facade.NewServiceWithConfig(testGatewayNetwork, facilitator.URL),
		provider.NewAdapter(nil, provider.Config{
			AllowPrivateUpstreams: true,
			AllowHTTPUpstreams:    true,
		}),
		audit.NewMemorySink(),
		ledgerStore,
	)
	handler.RegisterRoutes(router.Group("/relay"))

	req1 := httptest.NewRequest(http.MethodGet, route.PathPattern, nil)
	req1.Header.Set(x402facade.HeaderPaymentSignature, buildPaymentSignatureHeader(t, route, "good-signature"))
	rec1 := httptest.NewRecorder()
	router.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected first request 200, got %d: %s", rec1.Code, rec1.Body.String())
	}

	req2 := httptest.NewRequest(http.MethodGet, route.PathPattern, nil)
	req2.Header.Set(x402facade.HeaderPaymentSignature, buildPaymentSignatureHeader(t, route, "good-signature"))
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected second request 200 replay, got %d: %s", rec2.Code, rec2.Body.String())
	}
	if rec2.Header().Get(headerResultReplay) != "true" {
		t.Fatal("expected second request to be marked as replayed")
	}
	if upstreamCalls != 1 {
		t.Fatalf("expected one upstream invocation, got %d", upstreamCalls)
	}
}

func TestRelayPaymentResultEndpointReplaysSettledResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facilitator := newFakeFacilitator(t, true, true)
	defer facilitator.Close()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true,"source":"upstream"}`)
	}))
	defer upstream.Close()

	index := registry.NewInMemoryRouteIndex()
	route := newTestRoute(upstream.URL)
	if err := index.Add(t.Context(), route); err != nil {
		t.Fatalf("seed route index: %v", err)
	}
	ledgerStore := ledger.NewMemoryStore()

	router := gin.New()
	handler := NewHandler(
		index,
		x402facade.NewServiceWithConfig(testGatewayNetwork, facilitator.URL),
		provider.NewAdapter(nil, provider.Config{
			AllowPrivateUpstreams: true,
			AllowHTTPUpstreams:    true,
		}),
		audit.NewMemorySink(),
		ledgerStore,
	)
	handler.RegisterRoutes(router.Group("/relay"))

	signatureHeader := buildPaymentSignatureHeader(t, route, "good-signature")
	req := httptest.NewRequest(http.MethodGet, route.PathPattern, nil)
	req.Header.Set(x402facade.HeaderPaymentSignature, signatureHeader)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected initial request 200, got %d: %s", rec.Code, rec.Body.String())
	}
	settlement, err := ledgerStore.GetSettlement(t.Context(), testGatewayPaymentID)
	if err != nil {
		t.Fatalf("expected settlement to be recorded: %v", err)
	}
	if settlement.RecoveryKeyHash != computeRecoveryKey(signatureHeader) {
		t.Fatalf("unexpected recovery key hash: got %q want %q", settlement.RecoveryKeyHash, computeRecoveryKey(signatureHeader))
	}

	requestDigest := computeRequestDigest(http.MethodGet, route.PathPattern, "", nil)
	resultReq := httptest.NewRequest(http.MethodGet, "/relay/payments/"+testGatewayPaymentID+"/result?request_digest="+requestDigest, nil)
	resultReq.Header.Set(headerRecoveryKey, computeRecoveryKey(signatureHeader))
	resultRec := httptest.NewRecorder()
	router.ServeHTTP(resultRec, resultReq)

	if resultRec.Code != http.StatusOK {
		t.Fatalf("expected result query 200, got %d: %s", resultRec.Code, resultRec.Body.String())
	}
	if resultRec.Header().Get(headerResultReplay) != "true" {
		t.Fatal("expected result query to be marked as replay")
	}
	if resultRec.Body.String() != `{"ok":true,"source":"upstream"}` {
		t.Fatalf("unexpected replay body: %s", resultRec.Body.String())
	}
	recordedResult, err := ledgerStore.GetPaymentResult(t.Context(), testGatewayPaymentID)
	if err != nil {
		t.Fatalf("load recorded result: %v", err)
	}
	if recordedResult.RetentionClass != ledger.ResultRetentionEphemeral {
		t.Fatalf("expected read_only result to be ephemeral, got %q", recordedResult.RetentionClass)
	}
	if recordedResult.RetainUntil == nil {
		t.Fatal("expected read_only result to have retain_until")
	}
}

func TestRelayPaymentResultEndpointRequiresRecoveryKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facilitator := newFakeFacilitator(t, true, true)
	defer facilitator.Close()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()

	index := registry.NewInMemoryRouteIndex()
	route := newTestRoute(upstream.URL)
	if err := index.Add(t.Context(), route); err != nil {
		t.Fatalf("seed route index: %v", err)
	}
	ledgerStore := ledger.NewMemoryStore()

	router := gin.New()
	handler := NewHandler(
		index,
		x402facade.NewServiceWithConfig(testGatewayNetwork, facilitator.URL),
		provider.NewAdapter(nil, provider.Config{
			AllowPrivateUpstreams: true,
			AllowHTTPUpstreams:    true,
		}),
		audit.NewMemorySink(),
		ledgerStore,
	)
	handler.RegisterRoutes(router.Group("/relay"))

	signatureHeader := buildPaymentSignatureHeader(t, route, "good-signature")
	req := httptest.NewRequest(http.MethodGet, route.PathPattern, nil)
	req.Header.Set(x402facade.HeaderPaymentSignature, signatureHeader)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected initial request 200, got %d: %s", rec.Code, rec.Body.String())
	}

	requestDigest := computeRequestDigest(http.MethodGet, route.PathPattern, "", nil)
	resultReq := httptest.NewRequest(http.MethodGet, "/relay/payments/"+testGatewayPaymentID+"/result?request_digest="+requestDigest, nil)
	resultRec := httptest.NewRecorder()
	router.ServeHTTP(resultRec, resultReq)

	if resultRec.Code != http.StatusForbidden {
		t.Fatalf("expected missing recovery key to return 403, got %d: %s", resultRec.Code, resultRec.Body.String())
	}
}

func TestRelayAllowsRetryAfterProviderFailureWithoutSettlement(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facilitator := newFakeFacilitator(t, true, true)
	defer facilitator.Close()

	var upstreamCalls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		if upstreamCalls == 1 {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, `{"ok":false}`)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()

	index := registry.NewInMemoryRouteIndex()
	route := newTestRoute(upstream.URL)
	if err := index.Add(t.Context(), route); err != nil {
		t.Fatalf("seed route index: %v", err)
	}
	ledgerStore := ledger.NewMemoryStore()

	router := gin.New()
	handler := NewHandler(
		index,
		x402facade.NewServiceWithConfig(testGatewayNetwork, facilitator.URL),
		provider.NewAdapter(nil, provider.Config{
			AllowPrivateUpstreams: true,
			AllowHTTPUpstreams:    true,
		}),
		audit.NewMemorySink(),
		ledgerStore,
	)
	handler.RegisterRoutes(router.Group("/relay"))

	req1 := httptest.NewRequest(http.MethodGet, route.PathPattern, nil)
	req1.Header.Set(x402facade.HeaderPaymentSignature, buildPaymentSignatureHeader(t, route, "good-signature"))
	rec1 := httptest.NewRecorder()
	router.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusBadGateway {
		t.Fatalf("expected first request 502, got %d: %s", rec1.Code, rec1.Body.String())
	}

	req2 := httptest.NewRequest(http.MethodGet, route.PathPattern, nil)
	req2.Header.Set(x402facade.HeaderPaymentSignature, buildPaymentSignatureHeader(t, route, "good-signature"))
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected second request 200, got %d: %s", rec2.Code, rec2.Body.String())
	}
	if upstreamCalls != 2 {
		t.Fatalf("expected two upstream invocations, got %d", upstreamCalls)
	}
}

func TestRelayReturns503WhenSettledPaymentCannotBeRecorded(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facilitator := newFakeFacilitator(t, true, true)
	defer facilitator.Close()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()

	index := registry.NewInMemoryRouteIndex()
	route := newTestRoute(upstream.URL)
	if err := index.Add(t.Context(), route); err != nil {
		t.Fatalf("seed route index: %v", err)
	}

	router := gin.New()
	handler := NewHandler(
		index,
		x402facade.NewServiceWithConfig(testGatewayNetwork, facilitator.URL),
		provider.NewAdapter(nil, provider.Config{
			AllowPrivateUpstreams: true,
			AllowHTTPUpstreams:    true,
		}),
		&recordingAuditSink{},
		&failingLedgerWriter{recordSettlementErr: errors.New("ledger unavailable")},
	)
	handler.RegisterRoutes(router.Group("/relay"))

	req := httptest.NewRequest(http.MethodGet, route.PathPattern, nil)
	req.Header.Set(x402facade.HeaderPaymentSignature, buildPaymentSignatureHeader(t, route, "good-signature"))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get(x402facade.HeaderPaymentResponse) == "" {
		t.Fatal("expected PAYMENT-RESPONSE header to be preserved on persistence failure")
	}
}

func TestRelayInjectsIdempotencyHeadersForIdempotentWrite(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facilitator := newFakeFacilitator(t, true, true)
	defer facilitator.Close()

	var seenIdempotencyKey string
	var seenPaymentID string
	var seenRequestDigest string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenIdempotencyKey = r.Header.Get(headerUpstreamIdempotencyKey)
		seenPaymentID = r.Header.Get(headerUpstreamPaymentID)
		seenRequestDigest = r.Header.Get(headerUpstreamRequestDigest)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"ok":true,"created":true}`)
	}))
	defer upstream.Close()

	index := registry.NewInMemoryRouteIndex()
	route := newTestRoute(upstream.URL)
	route.Method = http.MethodPost
	route.PathPattern = "/relay/providers/checkout/v1/create"
	route.RouteID = "prov_1:checkout.v1.create:v1"
	route.InterfaceID = "checkout.v1.create"
	route.RouteConfig = `{"interface_type":"idempotent_write","payment_identifier_required":true,"extensions":"{}"}`
	if err := index.Add(t.Context(), route); err != nil {
		t.Fatalf("seed route index: %v", err)
	}

	router := gin.New()
	handler := NewHandler(
		index,
		x402facade.NewServiceWithConfig(testGatewayNetwork, facilitator.URL),
		provider.NewAdapter(nil, provider.Config{
			AllowPrivateUpstreams: true,
			AllowHTTPUpstreams:    true,
		}),
		audit.NewMemorySink(),
		ledger.NewMemoryStore(),
	)
	handler.RegisterRoutes(router.Group("/relay"))

	body := []byte(`{"sku":"book_1","quantity":1}`)
	req := httptest.NewRequest(http.MethodPost, route.PathPattern, io.NopCloser(strings.NewReader(string(body))))
	req.Header.Set(x402facade.HeaderPaymentSignature, buildPaymentSignatureHeader(t, route, "good-signature"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if seenIdempotencyKey != testGatewayPaymentID {
		t.Fatalf("expected Idempotency-Key %q, got %q", testGatewayPaymentID, seenIdempotencyKey)
	}
	if seenPaymentID != testGatewayPaymentID {
		t.Fatalf("expected X-X402-Payment-Id %q, got %q", testGatewayPaymentID, seenPaymentID)
	}
	if seenRequestDigest == "" {
		t.Fatal("expected X-X402-Request-Digest header")
	}
}

func TestRelayProviderManagedRetryDoesNotReinvokeProvider(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facilitator := newFakeFacilitator(t, true, true)
	defer facilitator.Close()

	var upstreamCalls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		if upstreamCalls == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"ok":false,"reason":"temporary failure"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"ok":true,"charged":true}`)
	}))
	defer upstream.Close()

	index := registry.NewInMemoryRouteIndex()
	route := newTestRoute(upstream.URL)
	route.Method = http.MethodPost
	route.PathPattern = "/relay/providers/checkout/v1/charge"
	route.RouteID = "prov_1:checkout.v1.charge:v1"
	route.InterfaceID = "checkout.v1.charge"
	route.ExecutionPolicy = string(registry.ExecutionModeProviderManaged)
	route.RouteConfig = `{"interface_type":"effectful_write","payment_identifier_required":true,"extensions":"{}"}`
	if err := index.Add(t.Context(), route); err != nil {
		t.Fatalf("seed route index: %v", err)
	}
	ledgerStore := ledger.NewMemoryStore()

	router := gin.New()
	handler := NewHandler(
		index,
		x402facade.NewServiceWithConfig(testGatewayNetwork, facilitator.URL),
		provider.NewAdapter(nil, provider.Config{
			AllowPrivateUpstreams: true,
			AllowHTTPUpstreams:    true,
		}),
		audit.NewMemorySink(),
		ledgerStore,
	)
	handler.RegisterRoutes(router.Group("/relay"))

	body := []byte(`{"sku":"book_1","quantity":1}`)
	req1 := httptest.NewRequest(http.MethodPost, route.PathPattern, io.NopCloser(strings.NewReader(string(body))))
	req1.Header.Set(x402facade.HeaderPaymentSignature, buildPaymentSignatureHeader(t, route, "good-signature"))
	req1.Header.Set("Content-Type", "application/json")
	rec1 := httptest.NewRecorder()
	router.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected first request 503, got %d: %s", rec1.Code, rec1.Body.String())
	}
	if rec1.Header().Get(x402facade.HeaderPaymentResponse) == "" {
		t.Fatal("expected PAYMENT-RESPONSE on provider-managed failure after settlement")
	}

	req2 := httptest.NewRequest(http.MethodPost, route.PathPattern, io.NopCloser(strings.NewReader(string(body))))
	req2.Header.Set(x402facade.HeaderPaymentSignature, buildPaymentSignatureHeader(t, route, "good-signature"))
	req2.Header.Set("Content-Type", "application/json")
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected second request 503, got %d: %s", rec2.Code, rec2.Body.String())
	}
	if upstreamCalls != 1 {
		t.Fatalf("expected one upstream call, got %d", upstreamCalls)
	}
}

func TestRelayPaymentResultEndpointRecoversProviderManagedResultFromStatusEndpoint(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facilitator := newFakeFacilitator(t, true, true)
	defer facilitator.Close()

	var chargeStored []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/checkout/charge":
			chargeStored = []byte(`{"ok":true,"charge_id":"chg_recovered"}`)
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"ok":false,"reason":"response lost"}`)
		case "/checkout/charge/status/" + testGatewayPaymentID:
			if len(chargeStored) == 0 {
				w.WriteHeader(http.StatusAccepted)
				_, _ = io.WriteString(w, `{"state":"pending","operation_id":"op_pay_gateway_0000001"}`)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"state":"succeeded","operation_id":"op_pay_gateway_0000001","result_http_status":200,"result_headers":{"Content-Type":"application/json"},"result_body":{"ok":true,"charge_id":"chg_recovered"}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	index := registry.NewInMemoryRouteIndex()
	route := newTestRoute(upstream.URL + "/checkout/charge")
	route.Method = http.MethodPost
	route.PathPattern = "/relay/providers/checkout/v1/charge"
	route.RouteID = "prov_1:checkout.v1.charge:v1"
	route.InterfaceID = "checkout.v1.charge"
	route.ExecutionPolicy = string(registry.ExecutionModeProviderManaged)
	route.RouteConfig = `{"interface_type":"effectful_write","payment_identifier_required":true,"extensions":"{\"provider_managed\":{\"status_target\":\"` + upstream.URL + `/checkout/charge/status/{payment_id}\",\"status_method\":\"GET\"}}","provider_managed":{"status_target":"` + upstream.URL + `/checkout/charge/status/{payment_id}","status_method":"GET"}}`
	if err := index.Add(t.Context(), route); err != nil {
		t.Fatalf("seed route index: %v", err)
	}
	ledgerStore := ledger.NewMemoryStore()

	router := gin.New()
	handler := NewHandler(
		index,
		x402facade.NewServiceWithConfig(testGatewayNetwork, facilitator.URL),
		provider.NewAdapter(nil, provider.Config{
			AllowPrivateUpstreams: true,
			AllowHTTPUpstreams:    true,
		}),
		audit.NewMemorySink(),
		ledgerStore,
	)
	handler.RegisterRoutes(router.Group("/relay"))

	body := []byte(`{"order_id":"ord_1","amount":"1000"}`)
	signatureHeader := buildPaymentSignatureHeader(t, route, "good-signature")
	req := httptest.NewRequest(http.MethodPost, route.PathPattern, io.NopCloser(strings.NewReader(string(body))))
	req.Header.Set(x402facade.HeaderPaymentSignature, signatureHeader)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected first request 503, got %d: %s", rec.Code, rec.Body.String())
	}

	requestDigest := computeRequestDigest(http.MethodPost, route.PathPattern, "", body)
	resultReq := httptest.NewRequest(http.MethodGet, "/relay/payments/"+testGatewayPaymentID+"/result?request_digest="+requestDigest, nil)
	resultReq.Header.Set(headerRecoveryKey, computeRecoveryKey(signatureHeader))
	resultRec := httptest.NewRecorder()
	router.ServeHTTP(resultRec, resultReq)
	if resultRec.Code != http.StatusOK {
		t.Fatalf("expected recovered result 200, got %d: %s", resultRec.Code, resultRec.Body.String())
	}
	if resultRec.Header().Get(headerResultReplay) != "true" {
		t.Fatal("expected recovered result to be marked as replay")
	}
	if resultRec.Header().Get(headerOperationID) != "op_pay_gateway_0000001" {
		t.Fatalf("expected operation id header, got %q", resultRec.Header().Get(headerOperationID))
	}
	if resultRec.Body.String() != `{"ok":true,"charge_id":"chg_recovered"}` {
		t.Fatalf("unexpected recovered body: %s", resultRec.Body.String())
	}
	settlement, err := ledgerStore.GetSettlement(t.Context(), testGatewayPaymentID)
	if err != nil {
		t.Fatalf("load settlement: %v", err)
	}
	if settlement.ProviderOperationID != "op_pay_gateway_0000001" {
		t.Fatalf("expected provider operation id to be recorded, got %q", settlement.ProviderOperationID)
	}
	recordedResult, err := ledgerStore.GetPaymentResult(t.Context(), testGatewayPaymentID)
	if err != nil {
		t.Fatalf("load recorded result: %v", err)
	}
	if recordedResult.RetentionClass != ledger.ResultRetentionDurable {
		t.Fatalf("expected effectful_write result to be durable, got %q", recordedResult.RetentionClass)
	}
	if recordedResult.RetainUntil != nil {
		t.Fatalf("expected durable result to have no retain_until, got %#v", recordedResult.RetainUntil)
	}
}

func TestRelayPaymentResultEndpointSurfacesProviderManagedFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facilitator := newFakeFacilitator(t, true, true)
	defer facilitator.Close()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/checkout/charge":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"ok":false,"reason":"response lost"}`)
		case "/checkout/charge/status/" + testGatewayPaymentID:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"state":"failed","operation_id":"op_pay_gateway_0000001","error_detail":"provider rejected the charge"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	index := registry.NewInMemoryRouteIndex()
	route := newTestRoute(upstream.URL + "/checkout/charge")
	route.Method = http.MethodPost
	route.PathPattern = "/relay/providers/checkout/v1/charge"
	route.RouteID = "prov_1:checkout.v1.charge:v1"
	route.InterfaceID = "checkout.v1.charge"
	route.ExecutionPolicy = string(registry.ExecutionModeProviderManaged)
	route.RouteConfig = `{"interface_type":"effectful_write","payment_identifier_required":true,"extensions":"{\"provider_managed\":{\"status_target\":\"` + upstream.URL + `/checkout/charge/status/{payment_id}\",\"status_method\":\"GET\"}}","provider_managed":{"status_target":"` + upstream.URL + `/checkout/charge/status/{payment_id}","status_method":"GET"}}`
	if err := index.Add(t.Context(), route); err != nil {
		t.Fatalf("seed route index: %v", err)
	}
	auditSink := &recordingAuditSink{}
	ledgerStore := ledger.NewMemoryStore()

	router := gin.New()
	handler := NewHandler(
		index,
		x402facade.NewServiceWithConfig(testGatewayNetwork, facilitator.URL),
		provider.NewAdapter(nil, provider.Config{
			AllowPrivateUpstreams: true,
			AllowHTTPUpstreams:    true,
		}),
		auditSink,
		ledgerStore,
	)
	handler.RegisterRoutes(router.Group("/relay"))

	body := []byte(`{"order_id":"ord_1","amount":"1000"}`)
	signatureHeader := buildPaymentSignatureHeader(t, route, "good-signature")
	req := httptest.NewRequest(http.MethodPost, route.PathPattern, io.NopCloser(strings.NewReader(string(body))))
	req.Header.Set(x402facade.HeaderPaymentSignature, signatureHeader)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected first request 503, got %d: %s", rec.Code, rec.Body.String())
	}

	requestDigest := computeRequestDigest(http.MethodPost, route.PathPattern, "", body)
	resultReq := httptest.NewRequest(http.MethodGet, "/relay/payments/"+testGatewayPaymentID+"/result?request_digest="+requestDigest, nil)
	resultReq.Header.Set(headerRecoveryKey, computeRecoveryKey(signatureHeader))
	resultRec := httptest.NewRecorder()
	router.ServeHTTP(resultRec, resultReq)
	if resultRec.Code != http.StatusBadGateway {
		t.Fatalf("expected failed recovery 502, got %d: %s", resultRec.Code, resultRec.Body.String())
	}
	if !strings.Contains(resultRec.Body.String(), "provider rejected the charge") {
		t.Fatalf("expected provider error detail, got %s", resultRec.Body.String())
	}
	if !hasAuditEvent(auditSink.events, audit.EventProviderResultFailed) {
		t.Fatal("expected provider_result_failed audit event")
	}

	settlement, err := ledgerStore.GetSettlement(t.Context(), testGatewayPaymentID)
	if err != nil {
		t.Fatalf("load settlement: %v", err)
	}
	if settlement.FulfillmentStatus != "failed" {
		t.Fatalf("expected failed fulfillment status, got %q", settlement.FulfillmentStatus)
	}
	if settlement.ProviderOperationID != "op_pay_gateway_0000001" {
		t.Fatalf("expected provider operation id to be recorded, got %q", settlement.ProviderOperationID)
	}
}

func TestRelayPaymentResultEndpointPersistsPendingProviderManagedOperationID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facilitator := newFakeFacilitator(t, true, true)
	defer facilitator.Close()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/checkout/charge":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"ok":false,"reason":"response lost"}`)
		case "/checkout/charge/status/" + testGatewayPaymentID:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"state":"pending","operation_id":"op_pay_gateway_pending_1"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	index := registry.NewInMemoryRouteIndex()
	route := newTestRoute(upstream.URL + "/checkout/charge")
	route.Method = http.MethodPost
	route.PathPattern = "/relay/providers/checkout/v1/charge"
	route.RouteID = "prov_1:checkout.v1.charge:v1"
	route.InterfaceID = "checkout.v1.charge"
	route.ExecutionPolicy = string(registry.ExecutionModeProviderManaged)
	route.RouteConfig = `{"interface_type":"effectful_write","payment_identifier_required":true,"extensions":"{\"provider_managed\":{\"status_target\":\"` + upstream.URL + `/checkout/charge/status/{payment_id}\",\"status_method\":\"GET\"}}","provider_managed":{"status_target":"` + upstream.URL + `/checkout/charge/status/{payment_id}","status_method":"GET"}}`
	if err := index.Add(t.Context(), route); err != nil {
		t.Fatalf("seed route index: %v", err)
	}
	ledgerStore := ledger.NewMemoryStore()

	router := gin.New()
	handler := NewHandler(
		index,
		x402facade.NewServiceWithConfig(testGatewayNetwork, facilitator.URL),
		provider.NewAdapter(nil, provider.Config{
			AllowPrivateUpstreams: true,
			AllowHTTPUpstreams:    true,
		}),
		audit.NewMemorySink(),
		ledgerStore,
	)
	handler.RegisterRoutes(router.Group("/relay"))

	body := []byte(`{"order_id":"ord_1","amount":"1000"}`)
	signatureHeader := buildPaymentSignatureHeader(t, route, "good-signature")
	req := httptest.NewRequest(http.MethodPost, route.PathPattern, io.NopCloser(strings.NewReader(string(body))))
	req.Header.Set(x402facade.HeaderPaymentSignature, signatureHeader)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected first request 503, got %d: %s", rec.Code, rec.Body.String())
	}

	requestDigest := computeRequestDigest(http.MethodPost, route.PathPattern, "", body)
	resultReq := httptest.NewRequest(http.MethodGet, "/relay/payments/"+testGatewayPaymentID+"/result?request_digest="+requestDigest, nil)
	resultReq.Header.Set(headerRecoveryKey, computeRecoveryKey(signatureHeader))
	resultRec := httptest.NewRecorder()
	router.ServeHTTP(resultRec, resultReq)
	if resultRec.Code != http.StatusAccepted {
		t.Fatalf("expected pending recovery 202, got %d: %s", resultRec.Code, resultRec.Body.String())
	}

	settlement, err := ledgerStore.GetSettlement(t.Context(), testGatewayPaymentID)
	if err != nil {
		t.Fatalf("load settlement: %v", err)
	}
	if settlement.ProviderOperationID != "op_pay_gateway_pending_1" {
		t.Fatalf("expected pending operation id to be persisted, got %q", settlement.ProviderOperationID)
	}
}

func TestRelayPaymentResultEndpointRejectsMalformedProviderManagedEnvelope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facilitator := newFakeFacilitator(t, true, true)
	defer facilitator.Close()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/checkout/charge":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"ok":false,"reason":"response lost"}`)
		case "/checkout/charge/status/" + testGatewayPaymentID:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"state":"succeeded","result_http_status":200,"result_body":{"ok":true}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	index := registry.NewInMemoryRouteIndex()
	route := newTestRoute(upstream.URL + "/checkout/charge")
	route.Method = http.MethodPost
	route.PathPattern = "/relay/providers/checkout/v1/charge"
	route.RouteID = "prov_1:checkout.v1.charge:v1"
	route.InterfaceID = "checkout.v1.charge"
	route.ExecutionPolicy = string(registry.ExecutionModeProviderManaged)
	route.RouteConfig = `{"interface_type":"effectful_write","payment_identifier_required":true,"extensions":"{\"provider_managed\":{\"status_target\":\"` + upstream.URL + `/checkout/charge/status/{payment_id}\",\"status_method\":\"GET\"}}","provider_managed":{"status_target":"` + upstream.URL + `/checkout/charge/status/{payment_id}","status_method":"GET"}}`
	if err := index.Add(t.Context(), route); err != nil {
		t.Fatalf("seed route index: %v", err)
	}
	ledgerStore := ledger.NewMemoryStore()

	router := gin.New()
	handler := NewHandler(
		index,
		x402facade.NewServiceWithConfig(testGatewayNetwork, facilitator.URL),
		provider.NewAdapter(nil, provider.Config{
			AllowPrivateUpstreams: true,
			AllowHTTPUpstreams:    true,
		}),
		audit.NewMemorySink(),
		ledgerStore,
	)
	handler.RegisterRoutes(router.Group("/relay"))

	body := []byte(`{"order_id":"ord_1","amount":"1000"}`)
	signatureHeader := buildPaymentSignatureHeader(t, route, "good-signature")
	req := httptest.NewRequest(http.MethodPost, route.PathPattern, io.NopCloser(strings.NewReader(string(body))))
	req.Header.Set(x402facade.HeaderPaymentSignature, signatureHeader)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected first request 503, got %d: %s", rec.Code, rec.Body.String())
	}

	requestDigest := computeRequestDigest(http.MethodPost, route.PathPattern, "", body)
	resultReq := httptest.NewRequest(http.MethodGet, "/relay/payments/"+testGatewayPaymentID+"/result?request_digest="+requestDigest, nil)
	resultReq.Header.Set(headerRecoveryKey, computeRecoveryKey(signatureHeader))
	resultRec := httptest.NewRecorder()
	router.ServeHTTP(resultRec, resultReq)
	if resultRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected malformed recovery contract to return 503, got %d: %s", resultRec.Code, resultRec.Body.String())
	}
	if !strings.Contains(resultRec.Body.String(), "operation_id") {
		t.Fatalf("expected malformed contract detail, got %s", resultRec.Body.String())
	}
}

func newTestRoute(upstream string) registry.PublishedRoute {
	return registry.PublishedRoute{
		RouteID:        "prov_1:weather.v1.current:v1",
		ProviderID:     "prov_1",
		InterfaceID:    "weather.v1.current",
		Version:        "v1",
		Method:         "GET",
		PathPattern:    "/relay/providers/weather/v1/current",
		Price:          "1000",
		Network:        testGatewayNetwork,
		Asset:          testGatewayAsset,
		PayTo:          testGatewayPayTo,
		UpstreamTarget: upstream,
		TimeoutMS:      8000,
	}
}

func buildPaymentSignatureHeader(t *testing.T, route registry.PublishedRoute, signature string) string {
	t.Helper()

	payload := officialtypes.PaymentPayload{
		X402Version: 2,
		Payload: map[string]any{
			"signature": signature,
		},
		Accepted: officialtypes.PaymentRequirements{
			Scheme:            "exact",
			Network:           route.Network,
			Asset:             route.Asset,
			Amount:            route.Price,
			PayTo:             route.PayTo,
			MaxTimeoutSeconds: 300,
		},
		Extensions: map[string]any{
			paymentidentifier.PAYMENT_IDENTIFIER: map[string]any{
				"info": map[string]any{
					"required": true,
					"id":       testGatewayPaymentID,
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

func decodePaymentRequiredHeaderValue(t *testing.T, header string) officialtypes.PaymentRequired {
	t.Helper()

	rawHeader, err := base64.StdEncoding.DecodeString(header)
	if err != nil {
		t.Fatalf("decode PAYMENT-REQUIRED header: %v", err)
	}

	var paymentRequired officialtypes.PaymentRequired
	if err := json.Unmarshal(rawHeader, &paymentRequired); err != nil {
		t.Fatalf("unmarshal PAYMENT-REQUIRED header: %v", err)
	}
	return paymentRequired
}

func newFakeFacilitator(t *testing.T, verifyOK bool, settleOK bool) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/supported":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"kinds": []map[string]any{
					{
						"x402Version": 2,
						"scheme":      "exact",
						"network":     testGatewayNetwork,
						"extra":       map[string]any{},
					},
				},
				"extensions": []string{},
				"signers":    map[string][]string{},
			})
		case "/verify":
			if !verifyOK {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"isValid":        false,
					"invalidReason":  "invalid_signature",
					"invalidMessage": "signature rejected by fake facilitator",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"isValid": true,
				"payer":   testGatewayPayer,
			})
		case "/settle":
			if !settleOK {
				w.WriteHeader(http.StatusBadGateway)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"success":      false,
					"errorReason":  "settlement_failed",
					"errorMessage": "fake facilitator could not settle",
					"network":      testGatewayNetwork,
					"payer":        testGatewayPayer,
					"transaction":  "0xfake",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success":     true,
				"transaction": "0xfake",
				"network":     testGatewayNetwork,
				"payer":       testGatewayPayer,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprintf(w, `{"error":"unknown path %s"}`, r.URL.Path)
		}
	}))
}

type recordingAuditSink struct {
	events []audit.Event
}

func (s *recordingAuditSink) Append(_ context.Context, event audit.Event) error {
	s.events = append(s.events, event)
	return nil
}

type recordingLedgerWriter struct {
	invocations []ledger.InvocationRecord
	settlements []ledger.SettlementLedgerEntry
	results     []ledger.PaymentResult
}

func (w *recordingLedgerWriter) ReserveSettlement(_ context.Context, entry ledger.SettlementLedgerEntry) (ledger.ReserveSettlementResult, error) {
	for i := len(w.settlements) - 1; i >= 0; i-- {
		if w.settlements[i].PaymentID != entry.PaymentID {
			continue
		}
		existing := w.settlements[i]
		if existing.SettlementStatus == "not_started" && existing.FulfillmentStatus == "failed" {
			w.settlements = append(w.settlements, entry)
			return ledger.ReserveSettlementResult{Reserved: true}, nil
		}
		return ledger.ReserveSettlementResult{Reserved: false, Existing: existing}, nil
	}
	w.settlements = append(w.settlements, entry)
	return ledger.ReserveSettlementResult{Reserved: true}, nil
}

func (w *recordingLedgerWriter) RecordInvocation(_ context.Context, record ledger.InvocationRecord) error {
	w.invocations = append(w.invocations, record)
	return nil
}

func (w *recordingLedgerWriter) RecordSettlement(_ context.Context, entry ledger.SettlementLedgerEntry) error {
	for i := range w.settlements {
		if w.settlements[i].PaymentID == entry.PaymentID {
			w.settlements[i] = entry
			return nil
		}
	}
	w.settlements = append(w.settlements, entry)
	return nil
}

func (w *recordingLedgerWriter) RecordPaymentResult(_ context.Context, result ledger.PaymentResult) error {
	for i := range w.results {
		if w.results[i].PaymentID == result.PaymentID {
			w.results[i] = result
			return nil
		}
	}
	w.results = append(w.results, result)
	return nil
}

func (w *recordingLedgerWriter) RecordSettlementWithResult(ctx context.Context, entry ledger.SettlementLedgerEntry, result ledger.PaymentResult) error {
	if err := w.RecordSettlement(ctx, entry); err != nil {
		return err
	}
	return w.RecordPaymentResult(ctx, result)
}

func (w *recordingLedgerWriter) GetPaymentResult(_ context.Context, paymentID string) (ledger.PaymentResult, error) {
	for _, result := range w.results {
		if result.PaymentID == paymentID {
			return result, nil
		}
	}
	return ledger.PaymentResult{}, ledger.ErrPaymentResultNotFound
}

func (w *recordingLedgerWriter) GetSettlement(_ context.Context, paymentID string) (ledger.SettlementLedgerEntry, error) {
	for _, entry := range w.settlements {
		if entry.PaymentID == paymentID {
			return entry, nil
		}
	}
	return ledger.SettlementLedgerEntry{}, ledger.ErrSettlementNotFound
}

func (w *recordingLedgerWriter) PurgeExpiredPaymentResults(_ context.Context, _ time.Time, _ int) (int, error) {
	return 0, nil
}

type failingLedgerWriter struct {
	recordSettlementErr error
	recordInvocationErr error
}

func (w *failingLedgerWriter) ReserveSettlement(_ context.Context, _ ledger.SettlementLedgerEntry) (ledger.ReserveSettlementResult, error) {
	return ledger.ReserveSettlementResult{Reserved: true}, nil
}

func (w *failingLedgerWriter) RecordInvocation(_ context.Context, _ ledger.InvocationRecord) error {
	return w.recordInvocationErr
}

func (w *failingLedgerWriter) RecordSettlement(_ context.Context, _ ledger.SettlementLedgerEntry) error {
	return w.recordSettlementErr
}

func (w *failingLedgerWriter) RecordPaymentResult(_ context.Context, _ ledger.PaymentResult) error {
	return w.recordSettlementErr
}

func (w *failingLedgerWriter) RecordSettlementWithResult(_ context.Context, _ ledger.SettlementLedgerEntry, _ ledger.PaymentResult) error {
	return w.recordSettlementErr
}

func (w *failingLedgerWriter) GetPaymentResult(_ context.Context, _ string) (ledger.PaymentResult, error) {
	return ledger.PaymentResult{}, ledger.ErrPaymentResultNotFound
}

func (w *failingLedgerWriter) GetSettlement(_ context.Context, _ string) (ledger.SettlementLedgerEntry, error) {
	return ledger.SettlementLedgerEntry{}, ledger.ErrSettlementNotFound
}

func (w *failingLedgerWriter) PurgeExpiredPaymentResults(_ context.Context, _ time.Time, _ int) (int, error) {
	return 0, nil
}

func hasAuditEvent(events []audit.Event, want string) bool {
	for _, event := range events {
		if event.Type == want {
			return true
		}
	}
	return false
}
