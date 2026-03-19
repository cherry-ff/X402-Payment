package control

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/captain/x402-payment/internal/audit"
	"github.com/captain/x402-payment/internal/ledger"
	"github.com/captain/x402-payment/internal/registry"
	"github.com/gin-gonic/gin"
)

func TestProtectedRoutesRequireBearerToken(t *testing.T) {
	gin.SetMode(gin.TestMode)
	index := registry.NewInMemoryRouteIndex()
	publisher := registry.NewPublisher(registry.NewValidator("eip155:84532"), index)
	auditSink := audit.NewMemorySink()
	ledgerStore := ledger.NewMemoryStore()
	service := registry.NewMemoryService(publisher, auditSink, auditSink, ledgerStore)

	router := gin.New()
	handler := NewHandler(service, service, service, service, service)
	group := router.Group("/platform")
	handler.RegisterRoutes(group)

	req := httptest.NewRequest(http.MethodGet, "/platform/providers/prov_1/manifests", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}
}

func TestCreateProviderThenSubmitAndPublishManifest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	index := registry.NewInMemoryRouteIndex()
	publisher := registry.NewPublisher(registry.NewValidator("eip155:84532"), index)
	auditSink := audit.NewMemorySink()
	ledgerStore := ledger.NewMemoryStore()
	service := registry.NewMemoryService(publisher, auditSink, auditSink, ledgerStore)

	router := gin.New()
	handler := NewHandler(service, service, service, service, service)
	group := router.Group("/platform")
	handler.RegisterRoutes(group)

	createBody := bytes.NewBufferString(`{
		"display_name":"Weather Inc",
		"default_network":"eip155:84532",
		"default_asset":"usdc",
		"default_pay_to":"0x1111111111111111111111111111111111111111",
		"allowed_pay_to_addresses":["0x1111111111111111111111111111111111111111"]
	}`)
	createReq := httptest.NewRequest(http.MethodPost, "/platform/providers", createBody)
	createReq.Header.Set("Content-Type", "application/json")
	createRec := httptest.NewRecorder()
	router.ServeHTTP(createRec, createReq)

	if createRec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", createRec.Code, createRec.Body.String())
	}

	var created struct {
		Provider registry.Provider `json:"provider"`
		APIKey   string            `json:"api_key"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal create response: %v", err)
	}

	manifestBody := bytes.NewBufferString(`{
		"interface_id":"weather.v1.current",
		"version":"v1",
		"title":"Current Weather",
		"description":"Returns current weather",
		"public_method":"GET",
		"public_path":"/relay/providers/weather/v1/current",
		"upstream_mode":"http",
		"upstream_target":"https://api.example.com/weather",
		"price":"1000",
		"network":"eip155:84532",
		"asset":"0x036CbD53842c5426634e7929541eC2318f3dCF7e",
		"pay_to":"0x1111111111111111111111111111111111111111",
		"scheme":"exact",
		"payment_identifier_required":true,
		"interface_type":"read_only",
		"execution_mode":"proxy_after_verify",
		"auth_mode":"none",
		"timeout_ms":8000,
		"request_schema":"{}",
		"response_schema":"{}",
		"extensions":"{}"
	}`)
	manifestReq := httptest.NewRequest(http.MethodPost, "/platform/providers/"+created.Provider.ProviderID+"/manifests", manifestBody)
	manifestReq.Header.Set("Content-Type", "application/json")
	manifestReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	manifestRec := httptest.NewRecorder()
	router.ServeHTTP(manifestRec, manifestReq)

	if manifestRec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", manifestRec.Code, manifestRec.Body.String())
	}

	publishReq := httptest.NewRequest(http.MethodPost, "/platform/providers/"+created.Provider.ProviderID+"/manifests/weather.v1.current/publish", nil)
	publishReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	publishRec := httptest.NewRecorder()
	router.ServeHTTP(publishRec, publishReq)

	if publishRec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", publishRec.Code, publishRec.Body.String())
	}

	if _, err := index.Match(t.Context(), "GET", "/relay/providers/weather/v1/current"); err != nil {
		t.Fatalf("expected published route in index, got %v", err)
	}

	auditReq := httptest.NewRequest(http.MethodGet, "/platform/providers/"+created.Provider.ProviderID+"/audit", nil)
	auditReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	auditRec := httptest.NewRecorder()
	router.ServeHTTP(auditRec, auditReq)

	if auditRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on audit query, got %d: %s", auditRec.Code, auditRec.Body.String())
	}

	var auditBody struct {
		ProviderID string        `json:"provider_id"`
		NextCursor string        `json:"next_cursor"`
		Events     []audit.Event `json:"events"`
		Meta       QueryMeta     `json:"meta"`
	}
	if err := json.Unmarshal(auditRec.Body.Bytes(), &auditBody); err != nil {
		t.Fatalf("unmarshal audit response: %v", err)
	}
	if len(auditBody.Events) == 0 {
		t.Fatal("expected audit events to be returned")
	}
	if auditBody.Events[0].EventID == 0 {
		t.Fatal("expected audit events to include event_id")
	}

	limitedAuditReq := httptest.NewRequest(http.MethodGet, "/platform/providers/"+created.Provider.ProviderID+"/audit?limit=1", nil)
	limitedAuditReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	limitedAuditRec := httptest.NewRecorder()
	router.ServeHTTP(limitedAuditRec, limitedAuditReq)
	if limitedAuditRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on limited audit query, got %d: %s", limitedAuditRec.Code, limitedAuditRec.Body.String())
	}
	var limitedAuditBody struct {
		NextCursor string        `json:"next_cursor"`
		Events     []audit.Event `json:"events"`
		Meta       QueryMeta     `json:"meta"`
	}
	if err := json.Unmarshal(limitedAuditRec.Body.Bytes(), &limitedAuditBody); err != nil {
		t.Fatalf("unmarshal limited audit response: %v", err)
	}
	if len(limitedAuditBody.Events) != 1 {
		t.Fatalf("expected 1 audit event on limited page, got %d", len(limitedAuditBody.Events))
	}
	if limitedAuditBody.NextCursor == "" {
		t.Fatal("expected next_cursor on limited audit query")
	}
	if limitedAuditBody.Meta.Limit != 1 || limitedAuditBody.Meta.NextCursor != limitedAuditBody.NextCursor {
		t.Fatalf("expected audit meta to mirror limit/next_cursor, got %+v", limitedAuditBody.Meta)
	}

	cursorAuditReq := httptest.NewRequest(http.MethodGet, "/platform/providers/"+created.Provider.ProviderID+"/audit?limit=1&cursor="+limitedAuditBody.NextCursor, nil)
	cursorAuditReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	cursorAuditRec := httptest.NewRecorder()
	router.ServeHTTP(cursorAuditRec, cursorAuditReq)
	if cursorAuditRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on cursor audit query, got %d: %s", cursorAuditRec.Code, cursorAuditRec.Body.String())
	}
	var cursorAuditBody struct {
		Events []audit.Event `json:"events"`
	}
	if err := json.Unmarshal(cursorAuditRec.Body.Bytes(), &cursorAuditBody); err != nil {
		t.Fatalf("unmarshal cursor audit response: %v", err)
	}
	if len(cursorAuditBody.Events) != 1 {
		t.Fatalf("expected 1 audit event on cursor page, got %d", len(cursorAuditBody.Events))
	}
	if cursorAuditBody.Events[0].EventID == limitedAuditBody.Events[0].EventID {
		t.Fatal("expected cursor audit page to advance")
	}

	filteredAuditReq := httptest.NewRequest(http.MethodGet, "/platform/providers/"+created.Provider.ProviderID+"/audit?event_type=manifest_published&limit=1", nil)
	filteredAuditReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	filteredAuditRec := httptest.NewRecorder()
	router.ServeHTTP(filteredAuditRec, filteredAuditReq)

	if filteredAuditRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on filtered audit query, got %d: %s", filteredAuditRec.Code, filteredAuditRec.Body.String())
	}

	var filteredAuditBody struct {
		EventType  string        `json:"event_type"`
		Limit      int           `json:"limit"`
		NextCursor string        `json:"next_cursor"`
		Events     []audit.Event `json:"events"`
		Meta       QueryMeta     `json:"meta"`
	}
	if err := json.Unmarshal(filteredAuditRec.Body.Bytes(), &filteredAuditBody); err != nil {
		t.Fatalf("unmarshal filtered audit response: %v", err)
	}
	if filteredAuditBody.EventType != audit.EventManifestPublished {
		t.Fatalf("expected event_type manifest_published, got %q", filteredAuditBody.EventType)
	}
	if filteredAuditBody.Limit != 1 || len(filteredAuditBody.Events) != 1 {
		t.Fatalf("expected limit 1 and 1 event, got limit=%d events=%d", filteredAuditBody.Limit, len(filteredAuditBody.Events))
	}
	if filteredAuditBody.Meta.Limit != filteredAuditBody.Limit || filteredAuditBody.Meta.NextCursor != filteredAuditBody.NextCursor {
		t.Fatalf("expected filtered audit meta to mirror top-level pagination, got %+v", filteredAuditBody.Meta)
	}

	providerReq := httptest.NewRequest(http.MethodGet, "/platform/providers/"+created.Provider.ProviderID, nil)
	providerReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	providerRec := httptest.NewRecorder()
	router.ServeHTTP(providerRec, providerReq)

	if providerRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on provider query, got %d: %s", providerRec.Code, providerRec.Body.String())
	}

	routesReq := httptest.NewRequest(http.MethodGet, "/platform/providers/"+created.Provider.ProviderID+"/routes", nil)
	routesReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	routesRec := httptest.NewRecorder()
	router.ServeHTTP(routesRec, routesReq)

	if routesRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on routes query, got %d: %s", routesRec.Code, routesRec.Body.String())
	}

	var routesBody struct {
		Items []registry.PublishedRoute `json:"items"`
	}
	if err := json.Unmarshal(routesRec.Body.Bytes(), &routesBody); err != nil {
		t.Fatalf("unmarshal routes response: %v", err)
	}
	if len(routesBody.Items) != 1 {
		t.Fatalf("expected 1 published route, got %d", len(routesBody.Items))
	}

	unpublishReq := httptest.NewRequest(http.MethodPost, "/platform/providers/"+created.Provider.ProviderID+"/manifests/weather.v1.current/unpublish", nil)
	unpublishReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	unpublishRec := httptest.NewRecorder()
	router.ServeHTTP(unpublishRec, unpublishReq)

	if unpublishRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on manifest unpublish, got %d: %s", unpublishRec.Code, unpublishRec.Body.String())
	}

	if _, err := index.Match(t.Context(), "GET", "/relay/providers/weather/v1/current"); err != registry.ErrRouteNotFound {
		t.Fatalf("expected route to be removed after unpublish, got %v", err)
	}

	rotateReq := httptest.NewRequest(http.MethodPost, "/platform/providers/"+created.Provider.ProviderID+"/api-key/rotate", nil)
	rotateReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	rotateRec := httptest.NewRecorder()
	router.ServeHTTP(rotateRec, rotateReq)

	if rotateRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on api key rotate, got %d: %s", rotateRec.Code, rotateRec.Body.String())
	}

	var rotateBody struct {
		APIKey string `json:"api_key"`
	}
	if err := json.Unmarshal(rotateRec.Body.Bytes(), &rotateBody); err != nil {
		t.Fatalf("unmarshal rotate response: %v", err)
	}
	if rotateBody.APIKey == "" || rotateBody.APIKey == created.APIKey {
		t.Fatal("expected a new api key to be returned")
	}

	oldKeyReq := httptest.NewRequest(http.MethodGet, "/platform/providers/"+created.Provider.ProviderID, nil)
	oldKeyReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	oldKeyRec := httptest.NewRecorder()
	router.ServeHTTP(oldKeyRec, oldKeyReq)
	if oldKeyRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected old api key to be rejected, got %d: %s", oldKeyRec.Code, oldKeyRec.Body.String())
	}

	newKeyReq := httptest.NewRequest(http.MethodGet, "/platform/providers/"+created.Provider.ProviderID, nil)
	newKeyReq.Header.Set("Authorization", "Bearer "+rotateBody.APIKey)
	newKeyRec := httptest.NewRecorder()
	router.ServeHTTP(newKeyRec, newKeyReq)
	if newKeyRec.Code != http.StatusOK {
		t.Fatalf("expected rotated api key to work, got %d: %s", newKeyRec.Code, newKeyRec.Body.String())
	}
}

func TestCreateProviderRequiresRegistrationTokenWhenConfigured(t *testing.T) {
	gin.SetMode(gin.TestMode)
	index := registry.NewInMemoryRouteIndex()
	publisher := registry.NewPublisher(registry.NewValidator("eip155:84532"), index)
	auditSink := audit.NewMemorySink()
	ledgerStore := ledger.NewMemoryStore()
	service := registry.NewMemoryService(publisher, auditSink, auditSink, ledgerStore)

	router := gin.New()
	handler := NewHandler(service, service, service, service, service).WithProviderRegistrationToken("secret-token")
	handler.RegisterRoutes(router.Group("/platform"))

	createPayload := `{
		"display_name":"Weather Inc",
		"default_network":"eip155:84532",
		"default_asset":"usdc",
		"default_pay_to":"0x1111111111111111111111111111111111111111",
		"allowed_pay_to_addresses":["0x1111111111111111111111111111111111111111"]
	}`
	createBody := bytes.NewBufferString(createPayload)
	req := httptest.NewRequest(http.MethodPost, "/platform/providers", createBody)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/platform/providers", bytes.NewBufferString(createPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Provider-Registration-Token", "secret-token")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestLedgerQueryReturnsMemoryRecords(t *testing.T) {
	gin.SetMode(gin.TestMode)
	index := registry.NewInMemoryRouteIndex()
	publisher := registry.NewPublisher(registry.NewValidator("eip155:84532"), index)
	auditSink := audit.NewMemorySink()
	ledgerStore := ledger.NewMemoryStore()
	service := registry.NewMemoryService(publisher, auditSink, auditSink, ledgerStore)

	router := gin.New()
	handler := NewHandler(service, service, service, service, service)
	handler.RegisterRoutes(router.Group("/platform"))

	createBody := bytes.NewBufferString(`{
		"display_name":"Weather Inc",
		"default_network":"eip155:84532",
		"default_asset":"usdc",
		"default_pay_to":"0x1111111111111111111111111111111111111111",
		"allowed_pay_to_addresses":["0x1111111111111111111111111111111111111111"]
	}`)
	createReq := httptest.NewRequest(http.MethodPost, "/platform/providers", createBody)
	createReq.Header.Set("Content-Type", "application/json")
	createRec := httptest.NewRecorder()
	router.ServeHTTP(createRec, createReq)

	var created struct {
		Provider registry.Provider `json:"provider"`
		APIKey   string            `json:"api_key"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal create response: %v", err)
	}

	now := time.Now().UTC()
	if err := ledgerStore.RecordInvocation(t.Context(), ledger.InvocationRecord{
		InvocationID:      "inv_1",
		PaymentID:         "pay_1",
		ProviderID:        created.Provider.ProviderID,
		InterfaceID:       "weather.v1.current",
		RequestDigest:     "req_1",
		SettlementStatus:  "settled",
		FulfillmentStatus: "succeeded",
		CreatedAt:         now,
		UpdatedAt:         now,
	}); err != nil {
		t.Fatalf("seed invocation: %v", err)
	}
	if err := ledgerStore.RecordSettlement(t.Context(), ledger.SettlementLedgerEntry{
		LedgerID:            "led_1",
		PaymentID:           "pay_1",
		ProviderID:          created.Provider.ProviderID,
		InterfaceID:         "weather.v1.current",
		RequestDigest:       "req_1",
		ProviderOperationID: "op_pay_1",
		SettlementStatus:    "settled",
		FulfillmentStatus:   "succeeded",
		Amount:              "1000",
		RequestedAt:         now,
		ResolvedAt:          now,
	}); err != nil {
		t.Fatalf("seed settlement: %v", err)
	}
	if err := ledgerStore.RecordPaymentResult(t.Context(), ledger.PaymentResult{
		PaymentID:       "pay_1",
		ProviderID:      created.Provider.ProviderID,
		InterfaceID:     "weather.v1.current",
		RequestDigest:   "req_1",
		BuyerHTTPStatus: http.StatusOK,
		RetentionClass:  ledger.ResultRetentionEphemeral,
		RetainUntil:     ptrTime(now.Add(24 * time.Hour)),
		CreatedAt:       now,
		UpdatedAt:       now,
	}); err != nil {
		t.Fatalf("seed payment result: %v", err)
	}
	if err := ledgerStore.RecordInvocation(t.Context(), ledger.InvocationRecord{
		InvocationID:      "inv_2",
		PaymentID:         "pay_2",
		ProviderID:        created.Provider.ProviderID,
		InterfaceID:       "weather.v1.daily",
		RequestDigest:     "req_2",
		SettlementStatus:  "unknown",
		FulfillmentStatus: "succeeded",
		CreatedAt:         now.Add(time.Second),
		UpdatedAt:         now.Add(time.Second),
	}); err != nil {
		t.Fatalf("seed invocation 2: %v", err)
	}
	if err := ledgerStore.RecordSettlement(t.Context(), ledger.SettlementLedgerEntry{
		LedgerID:          "led_2",
		PaymentID:         "pay_2",
		ProviderID:        created.Provider.ProviderID,
		InterfaceID:       "weather.v1.daily",
		RequestDigest:     "req_2",
		SettlementStatus:  "unknown",
		FulfillmentStatus: "succeeded",
		Amount:            "2000",
		RequestedAt:       now.Add(time.Second),
		ResolvedAt:        now.Add(time.Second),
	}); err != nil {
		t.Fatalf("seed settlement 2: %v", err)
	}

	ledgerReq := httptest.NewRequest(http.MethodGet, "/platform/providers/"+created.Provider.ProviderID+"/ledger", nil)
	ledgerReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	ledgerRec := httptest.NewRecorder()
	router.ServeHTTP(ledgerRec, ledgerReq)

	if ledgerRec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", ledgerRec.Code, ledgerRec.Body.String())
	}

	var ledgerBody struct {
		ProviderID  string                         `json:"provider_id"`
		Invocations []ledger.InvocationRecord      `json:"invocations"`
		Settlements []ledger.SettlementLedgerEntry `json:"settlements"`
		Results     []registry.PaymentResultView   `json:"results"`
	}
	if err := json.Unmarshal(ledgerRec.Body.Bytes(), &ledgerBody); err != nil {
		t.Fatalf("unmarshal ledger response: %v", err)
	}
	if len(ledgerBody.Invocations) != 2 {
		t.Fatalf("expected 2 invocations, got %d", len(ledgerBody.Invocations))
	}
	if len(ledgerBody.Settlements) != 2 {
		t.Fatalf("expected 2 settlements, got %d", len(ledgerBody.Settlements))
	}
	if len(ledgerBody.Results) != 1 {
		t.Fatalf("expected 1 payment result, got %d", len(ledgerBody.Results))
	}
	if ledgerBody.Settlements[1].ProviderOperationID != "op_pay_1" && ledgerBody.Settlements[0].ProviderOperationID != "op_pay_1" {
		t.Fatalf("expected provider_operation_id to be returned in ledger response: %#v", ledgerBody.Settlements)
	}
	if ledgerBody.Results[0].RetentionClass != ledger.ResultRetentionEphemeral {
		t.Fatalf("expected payment result retention class in ledger response, got %q", ledgerBody.Results[0].RetentionClass)
	}

	filteredReq := httptest.NewRequest(http.MethodGet, "/platform/providers/"+created.Provider.ProviderID+"/ledger?settlement_status=settled", nil)
	filteredReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	filteredRec := httptest.NewRecorder()
	router.ServeHTTP(filteredRec, filteredReq)

	if filteredRec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", filteredRec.Code, filteredRec.Body.String())
	}

	var filteredBody struct {
		SettlementStatus string                         `json:"settlement_status"`
		Invocations      []ledger.InvocationRecord      `json:"invocations"`
		Settlements      []ledger.SettlementLedgerEntry `json:"settlements"`
		Results          []registry.PaymentResultView   `json:"results"`
	}
	if err := json.Unmarshal(filteredRec.Body.Bytes(), &filteredBody); err != nil {
		t.Fatalf("unmarshal filtered ledger response: %v", err)
	}
	if filteredBody.SettlementStatus != "settled" {
		t.Fatalf("expected settlement_status settled, got %q", filteredBody.SettlementStatus)
	}
	if len(filteredBody.Invocations) != 1 || len(filteredBody.Settlements) != 1 || len(filteredBody.Results) != 1 {
		t.Fatalf("expected filtered result to keep 1 invocation, 1 settlement and 1 result, got %d / %d / %d", len(filteredBody.Invocations), len(filteredBody.Settlements), len(filteredBody.Results))
	}

	timeFilteredReq := httptest.NewRequest(http.MethodGet, "/platform/providers/"+created.Provider.ProviderID+"/ledger?requested_after="+now.Add(time.Second).Format(time.RFC3339), nil)
	timeFilteredReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	timeFilteredRec := httptest.NewRecorder()
	router.ServeHTTP(timeFilteredRec, timeFilteredReq)

	if timeFilteredRec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", timeFilteredRec.Code, timeFilteredRec.Body.String())
	}

	var timeFilteredBody struct {
		Invocations []ledger.InvocationRecord      `json:"invocations"`
		Settlements []ledger.SettlementLedgerEntry `json:"settlements"`
		Results     []registry.PaymentResultView   `json:"results"`
	}
	if err := json.Unmarshal(timeFilteredRec.Body.Bytes(), &timeFilteredBody); err != nil {
		t.Fatalf("unmarshal time-filtered ledger response: %v", err)
	}
	if len(timeFilteredBody.Invocations) != 1 || len(timeFilteredBody.Settlements) != 1 || len(timeFilteredBody.Results) != 0 {
		t.Fatalf("expected time-filtered result to keep 1 invocation, 1 settlement and 0 results, got %d / %d / %d", len(timeFilteredBody.Invocations), len(timeFilteredBody.Settlements), len(timeFilteredBody.Results))
	}
	if timeFilteredBody.Settlements[0].PaymentID != "pay_2" {
		t.Fatalf("expected payment_id pay_2 after requested_after filter, got %q", timeFilteredBody.Settlements[0].PaymentID)
	}

	paymentReq := httptest.NewRequest(http.MethodGet, "/platform/providers/"+created.Provider.ProviderID+"/payments/pay_1", nil)
	paymentReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	paymentRec := httptest.NewRecorder()
	router.ServeHTTP(paymentRec, paymentReq)

	if paymentRec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", paymentRec.Code, paymentRec.Body.String())
	}

	var paymentBody struct {
		PaymentID   string                         `json:"payment_id"`
		Invocations []ledger.InvocationRecord      `json:"invocations"`
		Settlements []ledger.SettlementLedgerEntry `json:"settlements"`
		Results     []registry.PaymentResultView   `json:"results"`
	}
	if err := json.Unmarshal(paymentRec.Body.Bytes(), &paymentBody); err != nil {
		t.Fatalf("unmarshal payment response: %v", err)
	}
	if paymentBody.PaymentID != "pay_1" {
		t.Fatalf("expected payment_id pay_1, got %q", paymentBody.PaymentID)
	}
	if len(paymentBody.Invocations) != 1 || len(paymentBody.Settlements) != 1 || len(paymentBody.Results) != 1 {
		t.Fatalf("expected 1 invocation, 1 settlement and 1 result, got %d / %d / %d", len(paymentBody.Invocations), len(paymentBody.Settlements), len(paymentBody.Results))
	}
	if paymentBody.Settlements[0].ProviderOperationID != "op_pay_1" {
		t.Fatalf("expected payment lookup to include provider_operation_id, got %q", paymentBody.Settlements[0].ProviderOperationID)
	}
	if paymentBody.Results[0].RetentionClass != ledger.ResultRetentionEphemeral {
		t.Fatalf("expected payment lookup to include retention class, got %q", paymentBody.Results[0].RetentionClass)
	}

	narrowReq := httptest.NewRequest(http.MethodGet, "/platform/providers/"+created.Provider.ProviderID+"/ledger?payment_id=pay_1&interface_id=weather.v1.current&limit=1", nil)
	narrowReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	narrowRec := httptest.NewRecorder()
	router.ServeHTTP(narrowRec, narrowReq)
	if narrowRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on narrowed ledger query, got %d: %s", narrowRec.Code, narrowRec.Body.String())
	}

	var narrowBody struct {
		PaymentID   string                         `json:"payment_id"`
		InterfaceID string                         `json:"interface_id"`
		Limit       int                            `json:"limit"`
		NextCursor  string                         `json:"next_cursor"`
		Invocations []ledger.InvocationRecord      `json:"invocations"`
		Settlements []ledger.SettlementLedgerEntry `json:"settlements"`
		Results     []registry.PaymentResultView   `json:"results"`
		Meta        QueryMeta                      `json:"meta"`
	}
	if err := json.Unmarshal(narrowRec.Body.Bytes(), &narrowBody); err != nil {
		t.Fatalf("unmarshal narrowed ledger response: %v", err)
	}
	if narrowBody.PaymentID != "pay_1" || narrowBody.InterfaceID != "weather.v1.current" || narrowBody.Limit != 1 {
		t.Fatalf("unexpected narrowed ledger metadata: %#v", narrowBody)
	}
	if len(narrowBody.Invocations) != 1 || len(narrowBody.Settlements) != 1 || len(narrowBody.Results) != 1 {
		t.Fatalf("expected narrowed ledger result to keep 1 invocation, 1 settlement and 1 result, got %d / %d / %d", len(narrowBody.Invocations), len(narrowBody.Settlements), len(narrowBody.Results))
	}
	if narrowBody.NextCursor != "" {
		t.Fatalf("expected no next_cursor on single-payment narrowed query, got %q", narrowBody.NextCursor)
	}
	if narrowBody.Meta.Limit != narrowBody.Limit || narrowBody.Meta.NextCursor != narrowBody.NextCursor {
		t.Fatalf("expected narrowed ledger meta to mirror top-level pagination, got %+v", narrowBody.Meta)
	}

	cursorReq := httptest.NewRequest(http.MethodGet, "/platform/providers/"+created.Provider.ProviderID+"/ledger?limit=1", nil)
	cursorReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	cursorRec := httptest.NewRecorder()
	router.ServeHTTP(cursorRec, cursorReq)
	if cursorRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on paged ledger query, got %d: %s", cursorRec.Code, cursorRec.Body.String())
	}

	var cursorBody struct {
		Limit       int                            `json:"limit"`
		NextCursor  string                         `json:"next_cursor"`
		Invocations []ledger.InvocationRecord      `json:"invocations"`
		Settlements []ledger.SettlementLedgerEntry `json:"settlements"`
		Results     []registry.PaymentResultView   `json:"results"`
		Meta        QueryMeta                      `json:"meta"`
	}
	if err := json.Unmarshal(cursorRec.Body.Bytes(), &cursorBody); err != nil {
		t.Fatalf("unmarshal paged ledger response: %v", err)
	}
	if cursorBody.Limit != 1 || len(cursorBody.Settlements) != 1 {
		t.Fatalf("expected paged ledger to keep limit=1 and 1 settlement, got limit=%d settlements=%d", cursorBody.Limit, len(cursorBody.Settlements))
	}
	if cursorBody.NextCursor == "" {
		t.Fatal("expected next_cursor on paged ledger response")
	}
	if cursorBody.Meta.Limit != cursorBody.Limit || cursorBody.Meta.NextCursor != cursorBody.NextCursor {
		t.Fatalf("expected ledger meta to mirror top-level pagination, got %+v", cursorBody.Meta)
	}
	if len(cursorBody.Invocations) != 1 || len(cursorBody.Results) != 0 {
		t.Fatalf("expected paged ledger first page to keep 1 invocation and 0 results for pay_2, got %d / %d", len(cursorBody.Invocations), len(cursorBody.Results))
	}
	if cursorBody.Settlements[0].PaymentID != "pay_2" {
		t.Fatalf("expected first ledger page to start from pay_2, got %q", cursorBody.Settlements[0].PaymentID)
	}

	nextCursorReq := httptest.NewRequest(http.MethodGet, "/platform/providers/"+created.Provider.ProviderID+"/ledger?limit=1&cursor="+cursorBody.NextCursor, nil)
	nextCursorReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	nextCursorRec := httptest.NewRecorder()
	router.ServeHTTP(nextCursorRec, nextCursorReq)
	if nextCursorRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on cursor ledger query, got %d: %s", nextCursorRec.Code, nextCursorRec.Body.String())
	}

	var nextCursorBody struct {
		Invocations []ledger.InvocationRecord      `json:"invocations"`
		Settlements []ledger.SettlementLedgerEntry `json:"settlements"`
		Results     []registry.PaymentResultView   `json:"results"`
	}
	if err := json.Unmarshal(nextCursorRec.Body.Bytes(), &nextCursorBody); err != nil {
		t.Fatalf("unmarshal cursor ledger response: %v", err)
	}
	if len(nextCursorBody.Settlements) != 1 || nextCursorBody.Settlements[0].PaymentID != "pay_1" {
		t.Fatalf("expected cursor ledger page to advance to pay_1, got %#v", nextCursorBody.Settlements)
	}
	if len(nextCursorBody.Invocations) != 1 || nextCursorBody.Invocations[0].PaymentID != "pay_1" {
		t.Fatalf("expected cursor ledger page invocations to follow pay_1, got %#v", nextCursorBody.Invocations)
	}
	if len(nextCursorBody.Results) != 1 || nextCursorBody.Results[0].PaymentID != "pay_1" {
		t.Fatalf("expected cursor ledger page results to follow pay_1, got %#v", nextCursorBody.Results)
	}
}

func TestAPIKeyScopesAndRevocation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	index := registry.NewInMemoryRouteIndex()
	publisher := registry.NewPublisher(registry.NewValidator("eip155:84532"), index)
	auditSink := audit.NewMemorySink()
	ledgerStore := ledger.NewMemoryStore()
	service := registry.NewMemoryService(publisher, auditSink, auditSink, ledgerStore)

	router := gin.New()
	handler := NewHandler(service, service, service, service, service)
	handler.RegisterRoutes(router.Group("/platform"))

	createReq := httptest.NewRequest(http.MethodPost, "/platform/providers", bytes.NewBufferString(`{
		"display_name":"Weather Inc",
		"default_network":"eip155:84532",
		"default_asset":"usdc",
		"default_pay_to":"0x1111111111111111111111111111111111111111",
		"allowed_pay_to_addresses":["0x1111111111111111111111111111111111111111"]
	}`))
	createReq.Header.Set("Content-Type", "application/json")
	createRec := httptest.NewRecorder()
	router.ServeHTTP(createRec, createReq)

	var created struct {
		Provider registry.Provider `json:"provider"`
		APIKey   string            `json:"api_key"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal create response: %v", err)
	}

	createKeyReq := httptest.NewRequest(http.MethodPost, "/platform/providers/"+created.Provider.ProviderID+"/api-keys", bytes.NewBufferString(`{
		"label":"observer",
		"scopes":["read"]
	}`))
	createKeyReq.Header.Set("Content-Type", "application/json")
	createKeyReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	createKeyRec := httptest.NewRecorder()
	router.ServeHTTP(createKeyRec, createKeyReq)

	if createKeyRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 on api key create, got %d: %s", createKeyRec.Code, createKeyRec.Body.String())
	}

	var createdKey struct {
		APIKey string                  `json:"api_key"`
		Key    registry.ProviderAPIKey `json:"key"`
	}
	if err := json.Unmarshal(createKeyRec.Body.Bytes(), &createdKey); err != nil {
		t.Fatalf("unmarshal api key response: %v", err)
	}
	if createdKey.APIKey == "" || createdKey.Key.KeyID == "" {
		t.Fatal("expected api key and key metadata")
	}
	if len(createdKey.Key.Scopes) != 1 || createdKey.Key.Scopes[0] != string(registry.APIKeyScopeRead) {
		t.Fatalf("expected read scope, got %#v", createdKey.Key.Scopes)
	}

	listReq := httptest.NewRequest(http.MethodGet, "/platform/providers/"+created.Provider.ProviderID+"/api-keys", nil)
	listReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	listRec := httptest.NewRecorder()
	router.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on api key list, got %d: %s", listRec.Code, listRec.Body.String())
	}

	readProviderReq := httptest.NewRequest(http.MethodGet, "/platform/providers/"+created.Provider.ProviderID, nil)
	readProviderReq.Header.Set("Authorization", "Bearer "+createdKey.APIKey)
	readProviderRec := httptest.NewRecorder()
	router.ServeHTTP(readProviderRec, readProviderReq)
	if readProviderRec.Code != http.StatusOK {
		t.Fatalf("expected read-only key to query provider, got %d: %s", readProviderRec.Code, readProviderRec.Body.String())
	}

	readKeysReq := httptest.NewRequest(http.MethodGet, "/platform/providers/"+created.Provider.ProviderID+"/api-keys", nil)
	readKeysReq.Header.Set("Authorization", "Bearer "+createdKey.APIKey)
	readKeysRec := httptest.NewRecorder()
	router.ServeHTTP(readKeysRec, readKeysReq)
	if readKeysRec.Code != http.StatusForbidden {
		t.Fatalf("expected read-only key to be forbidden on api key list, got %d: %s", readKeysRec.Code, readKeysRec.Body.String())
	}

	writeReq := httptest.NewRequest(http.MethodPost, "/platform/providers/"+created.Provider.ProviderID+"/manifests", bytes.NewBufferString(`{
		"interface_id":"weather.v1.current",
		"version":"v1",
		"title":"Current Weather",
		"description":"Returns current weather",
		"public_method":"GET",
		"public_path":"/relay/providers/weather/v1/current",
		"upstream_mode":"http",
		"upstream_target":"https://api.example.com/weather",
		"price":"1000",
		"network":"eip155:84532",
		"asset":"0x036CbD53842c5426634e7929541eC2318f3dCF7e",
		"pay_to":"0x1111111111111111111111111111111111111111",
		"scheme":"exact",
		"payment_identifier_required":true,
		"interface_type":"read_only",
		"execution_mode":"proxy_after_verify",
		"auth_mode":"none",
		"timeout_ms":8000,
		"request_schema":"{}",
		"response_schema":"{}",
		"extensions":"{}"
	}`))
	writeReq.Header.Set("Content-Type", "application/json")
	writeReq.Header.Set("Authorization", "Bearer "+createdKey.APIKey)
	writeRec := httptest.NewRecorder()
	router.ServeHTTP(writeRec, writeReq)
	if writeRec.Code != http.StatusForbidden {
		t.Fatalf("expected read-only key to be forbidden on write path, got %d: %s", writeRec.Code, writeRec.Body.String())
	}

	revokeReq := httptest.NewRequest(http.MethodDelete, "/platform/providers/"+created.Provider.ProviderID+"/api-keys/"+createdKey.Key.KeyID+"?reason=test_revoke", nil)
	revokeReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	revokeRec := httptest.NewRecorder()
	router.ServeHTTP(revokeRec, revokeReq)
	if revokeRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on revoke, got %d: %s", revokeRec.Code, revokeRec.Body.String())
	}

	revokedReq := httptest.NewRequest(http.MethodGet, "/platform/providers/"+created.Provider.ProviderID, nil)
	revokedReq.Header.Set("Authorization", "Bearer "+createdKey.APIKey)
	revokedRec := httptest.NewRecorder()
	router.ServeHTTP(revokedRec, revokedReq)
	if revokedRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected revoked key to be rejected, got %d: %s", revokedRec.Code, revokedRec.Body.String())
	}
}

func TestCannotRevokeLastWriteAPIKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	index := registry.NewInMemoryRouteIndex()
	publisher := registry.NewPublisher(registry.NewValidator("eip155:84532"), index)
	auditSink := audit.NewMemorySink()
	ledgerStore := ledger.NewMemoryStore()
	service := registry.NewMemoryService(publisher, auditSink, auditSink, ledgerStore)

	router := gin.New()
	handler := NewHandler(service, service, service, service, service)
	handler.RegisterRoutes(router.Group("/platform"))

	createReq := httptest.NewRequest(http.MethodPost, "/platform/providers", bytes.NewBufferString(`{
		"display_name":"Weather Inc",
		"default_network":"eip155:84532",
		"default_asset":"usdc",
		"default_pay_to":"0x1111111111111111111111111111111111111111",
		"allowed_pay_to_addresses":["0x1111111111111111111111111111111111111111"]
	}`))
	createReq.Header.Set("Content-Type", "application/json")
	createRec := httptest.NewRecorder()
	router.ServeHTTP(createRec, createReq)

	var created struct {
		Provider registry.Provider `json:"provider"`
		APIKey   string            `json:"api_key"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal create response: %v", err)
	}

	listReq := httptest.NewRequest(http.MethodGet, "/platform/providers/"+created.Provider.ProviderID+"/api-keys", nil)
	listReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	listRec := httptest.NewRecorder()
	router.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on api key list, got %d: %s", listRec.Code, listRec.Body.String())
	}

	var listBody struct {
		Items []registry.ProviderAPIKey `json:"items"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listBody); err != nil {
		t.Fatalf("unmarshal api key list: %v", err)
	}
	if len(listBody.Items) != 1 {
		t.Fatalf("expected exactly 1 initial key, got %d", len(listBody.Items))
	}

	revokeReq := httptest.NewRequest(http.MethodDelete, "/platform/providers/"+created.Provider.ProviderID+"/api-keys/"+listBody.Items[0].KeyID, nil)
	revokeReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	revokeRec := httptest.NewRecorder()
	router.ServeHTTP(revokeRec, revokeReq)
	if revokeRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 when revoking last write key, got %d: %s", revokeRec.Code, revokeRec.Body.String())
	}
}

func TestAdminCanSuspendAndReactivateProvider(t *testing.T) {
	gin.SetMode(gin.TestMode)
	index := registry.NewInMemoryRouteIndex()
	publisher := registry.NewPublisher(registry.NewValidator("eip155:84532"), index)
	auditSink := audit.NewMemorySink()
	ledgerStore := ledger.NewMemoryStore()
	service := registry.NewMemoryService(publisher, auditSink, auditSink, ledgerStore)

	router := gin.New()
	handler := NewHandler(service, service, service, service, service)
	platform := router.Group("/platform")
	handler.RegisterRoutes(platform)
	handler.RegisterAdminRoutes(platform.Group("/admin"), "admin-secret")

	createBody := bytes.NewBufferString(`{
		"display_name":"Weather Inc",
		"default_network":"eip155:84532",
		"default_asset":"usdc",
		"default_pay_to":"0x1111111111111111111111111111111111111111",
		"allowed_pay_to_addresses":["0x1111111111111111111111111111111111111111"]
	}`)
	createReq := httptest.NewRequest(http.MethodPost, "/platform/providers", createBody)
	createReq.Header.Set("Content-Type", "application/json")
	createRec := httptest.NewRecorder()
	router.ServeHTTP(createRec, createReq)

	var created struct {
		Provider registry.Provider `json:"provider"`
		APIKey   string            `json:"api_key"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal create response: %v", err)
	}

	manifestBody := bytes.NewBufferString(`{
		"interface_id":"weather.v1.current",
		"version":"v1",
		"title":"Current Weather",
		"description":"Returns current weather",
		"public_method":"GET",
		"public_path":"/relay/providers/weather/v1/current",
		"upstream_mode":"http",
		"upstream_target":"https://api.example.com/weather",
		"price":"1000",
		"network":"eip155:84532",
		"asset":"0x036CbD53842c5426634e7929541eC2318f3dCF7e",
		"pay_to":"0x1111111111111111111111111111111111111111",
		"scheme":"exact",
		"payment_identifier_required":true,
		"interface_type":"read_only",
		"execution_mode":"proxy_after_verify",
		"auth_mode":"none",
		"timeout_ms":8000,
		"request_schema":"{}",
		"response_schema":"{}",
		"extensions":"{}"
	}`)
	manifestReq := httptest.NewRequest(http.MethodPost, "/platform/providers/"+created.Provider.ProviderID+"/manifests", manifestBody)
	manifestReq.Header.Set("Content-Type", "application/json")
	manifestReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	manifestRec := httptest.NewRecorder()
	router.ServeHTTP(manifestRec, manifestReq)
	if manifestRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 on manifest submit, got %d: %s", manifestRec.Code, manifestRec.Body.String())
	}

	publishReq := httptest.NewRequest(http.MethodPost, "/platform/providers/"+created.Provider.ProviderID+"/manifests/weather.v1.current/publish", nil)
	publishReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	publishRec := httptest.NewRecorder()
	router.ServeHTTP(publishRec, publishReq)
	if publishRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on publish, got %d: %s", publishRec.Code, publishRec.Body.String())
	}

	if _, err := index.Match(t.Context(), "GET", "/relay/providers/weather/v1/current"); err != nil {
		t.Fatalf("expected route to exist before suspension, got %v", err)
	}

	suspendReq := httptest.NewRequest(http.MethodPut, "/platform/admin/providers/"+created.Provider.ProviderID+"/status", bytes.NewBufferString(`{"status":"suspended"}`))
	suspendReq.Header.Set("Content-Type", "application/json")
	suspendReq.Header.Set("Authorization", "Bearer admin-secret")
	suspendRec := httptest.NewRecorder()
	router.ServeHTTP(suspendRec, suspendReq)
	if suspendRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on provider suspend, got %d: %s", suspendRec.Code, suspendRec.Body.String())
	}

	if _, err := index.Match(t.Context(), "GET", "/relay/providers/weather/v1/current"); err != registry.ErrRouteNotFound {
		t.Fatalf("expected route to be removed after suspension, got %v", err)
	}

	republishReq := httptest.NewRequest(http.MethodPost, "/platform/providers/"+created.Provider.ProviderID+"/manifests/weather.v1.current/publish", nil)
	republishReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	republishRec := httptest.NewRecorder()
	router.ServeHTTP(republishRec, republishReq)
	if republishRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 while provider is suspended, got %d: %s", republishRec.Code, republishRec.Body.String())
	}

	createKeyReq := httptest.NewRequest(http.MethodPost, "/platform/providers/"+created.Provider.ProviderID+"/api-keys", bytes.NewBufferString(`{"label":"frozen","scopes":["write"]}`))
	createKeyReq.Header.Set("Content-Type", "application/json")
	createKeyReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	createKeyRec := httptest.NewRecorder()
	router.ServeHTTP(createKeyRec, createKeyReq)
	if createKeyRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on api key create while provider is suspended, got %d: %s", createKeyRec.Code, createKeyRec.Body.String())
	}

	activateReq := httptest.NewRequest(http.MethodPut, "/platform/admin/providers/"+created.Provider.ProviderID+"/status", bytes.NewBufferString(`{"status":"active"}`))
	activateReq.Header.Set("Content-Type", "application/json")
	activateReq.Header.Set("Authorization", "Bearer admin-secret")
	activateRec := httptest.NewRecorder()
	router.ServeHTTP(activateRec, activateReq)
	if activateRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on provider activate, got %d: %s", activateRec.Code, activateRec.Body.String())
	}

	republishReq = httptest.NewRequest(http.MethodPost, "/platform/providers/"+created.Provider.ProviderID+"/manifests/weather.v1.current/publish", nil)
	republishReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	republishRec = httptest.NewRecorder()
	router.ServeHTTP(republishRec, republishReq)
	if republishRec.Code != http.StatusOK {
		t.Fatalf("expected 200 after provider reactivation, got %d: %s", republishRec.Code, republishRec.Body.String())
	}
}

func TestAdminListProvidersSupportsStatusFilter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	index := registry.NewInMemoryRouteIndex()
	publisher := registry.NewPublisher(registry.NewValidator("eip155:84532"), index)
	auditSink := audit.NewMemorySink()
	ledgerStore := ledger.NewMemoryStore()
	service := registry.NewMemoryService(publisher, auditSink, auditSink, ledgerStore)

	router := gin.New()
	handler := NewHandler(service, service, service, service, service)
	platform := router.Group("/platform")
	handler.RegisterRoutes(platform)
	handler.RegisterAdminRoutes(platform.Group("/admin"), "admin-secret")

	for _, body := range []string{
		`{"display_name":"Alpha","default_network":"eip155:84532","default_asset":"usdc","default_pay_to":"0x1111111111111111111111111111111111111111","allowed_pay_to_addresses":["0x1111111111111111111111111111111111111111"]}`,
		`{"display_name":"Beta","default_network":"eip155:84532","default_asset":"usdc","default_pay_to":"0x2222222222222222222222222222222222222222","allowed_pay_to_addresses":["0x2222222222222222222222222222222222222222"]}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/platform/providers", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
		}
	}

	listReq := httptest.NewRequest(http.MethodGet, "/platform/admin/providers", nil)
	listReq.Header.Set("Authorization", "Bearer admin-secret")
	listRec := httptest.NewRecorder()
	router.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on provider list, got %d: %s", listRec.Code, listRec.Body.String())
	}

	var listBody struct {
		Items      []registry.Provider `json:"items"`
		NextCursor string              `json:"next_cursor"`
		Meta       QueryMeta           `json:"meta"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listBody); err != nil {
		t.Fatalf("unmarshal provider list: %v", err)
	}
	if len(listBody.Items) != 2 {
		t.Fatalf("expected 2 providers, got %d", len(listBody.Items))
	}

	limitedReq := httptest.NewRequest(http.MethodGet, "/platform/admin/providers?limit=1", nil)
	limitedReq.Header.Set("Authorization", "Bearer admin-secret")
	limitedRec := httptest.NewRecorder()
	router.ServeHTTP(limitedRec, limitedReq)
	if limitedRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on limited provider list, got %d: %s", limitedRec.Code, limitedRec.Body.String())
	}
	var limitedBody struct {
		Items      []registry.Provider `json:"items"`
		NextCursor string              `json:"next_cursor"`
		Limit      int                 `json:"limit"`
		Meta       QueryMeta           `json:"meta"`
	}
	if err := json.Unmarshal(limitedRec.Body.Bytes(), &limitedBody); err != nil {
		t.Fatalf("unmarshal limited provider list: %v", err)
	}
	if len(limitedBody.Items) != 1 {
		t.Fatalf("expected 1 provider with limit=1, got %d", len(limitedBody.Items))
	}
	if limitedBody.NextCursor == "" {
		t.Fatal("expected next_cursor on limited provider list")
	}
	if limitedBody.Limit != 1 || limitedBody.Meta.Limit != limitedBody.Limit || limitedBody.Meta.NextCursor != limitedBody.NextCursor {
		t.Fatalf("expected provider list meta to mirror top-level pagination, got limit=%d meta=%+v", limitedBody.Limit, limitedBody.Meta)
	}

	suspendReq := httptest.NewRequest(http.MethodPut, "/platform/admin/providers/"+listBody.Items[0].ProviderID+"/status", bytes.NewBufferString(`{"status":"suspended"}`))
	suspendReq.Header.Set("Content-Type", "application/json")
	suspendReq.Header.Set("Authorization", "Bearer admin-secret")
	suspendRec := httptest.NewRecorder()
	router.ServeHTTP(suspendRec, suspendReq)
	if suspendRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on status update, got %d: %s", suspendRec.Code, suspendRec.Body.String())
	}

	filteredReq := httptest.NewRequest(http.MethodGet, "/platform/admin/providers?status=suspended", nil)
	filteredReq.Header.Set("Authorization", "Bearer admin-secret")
	filteredRec := httptest.NewRecorder()
	router.ServeHTTP(filteredRec, filteredReq)
	if filteredRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on filtered provider list, got %d: %s", filteredRec.Code, filteredRec.Body.String())
	}

	var filteredBody struct {
		Items      []registry.Provider `json:"items"`
		NextCursor string              `json:"next_cursor"`
		Meta       QueryMeta           `json:"meta"`
	}
	if err := json.Unmarshal(filteredRec.Body.Bytes(), &filteredBody); err != nil {
		t.Fatalf("unmarshal filtered provider list: %v", err)
	}
	if len(filteredBody.Items) != 1 {
		t.Fatalf("expected 1 suspended provider, got %d", len(filteredBody.Items))
	}
	if filteredBody.Items[0].Status != registry.ProviderStatusSuspended {
		t.Fatalf("expected suspended status, got %q", filteredBody.Items[0].Status)
	}

	createdAfterReq := httptest.NewRequest(http.MethodGet, "/platform/admin/providers?created_after="+time.Now().UTC().Add(time.Minute).Format(time.RFC3339), nil)
	createdAfterReq.Header.Set("Authorization", "Bearer admin-secret")
	createdAfterRec := httptest.NewRecorder()
	router.ServeHTTP(createdAfterRec, createdAfterReq)
	if createdAfterRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on created_after provider list, got %d: %s", createdAfterRec.Code, createdAfterRec.Body.String())
	}
	var createdAfterBody struct {
		Items      []registry.Provider `json:"items"`
		NextCursor string              `json:"next_cursor"`
	}
	if err := json.Unmarshal(createdAfterRec.Body.Bytes(), &createdAfterBody); err != nil {
		t.Fatalf("unmarshal created_after provider list: %v", err)
	}
	if len(createdAfterBody.Items) != 0 {
		t.Fatalf("expected 0 providers after future created_after filter, got %d", len(createdAfterBody.Items))
	}

	nextPageReq := httptest.NewRequest(http.MethodGet, "/platform/admin/providers?limit=1&cursor="+limitedBody.NextCursor, nil)
	nextPageReq.Header.Set("Authorization", "Bearer admin-secret")
	nextPageRec := httptest.NewRecorder()
	router.ServeHTTP(nextPageRec, nextPageReq)
	if nextPageRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on cursor provider list, got %d: %s", nextPageRec.Code, nextPageRec.Body.String())
	}
	var nextPageBody struct {
		Items []registry.Provider `json:"items"`
	}
	if err := json.Unmarshal(nextPageRec.Body.Bytes(), &nextPageBody); err != nil {
		t.Fatalf("unmarshal cursor provider list: %v", err)
	}
	if len(nextPageBody.Items) != 1 {
		t.Fatalf("expected 1 provider on cursor page, got %d", len(nextPageBody.Items))
	}
}

func TestAdminCanReadProviderManagedRecoveryStatus(t *testing.T) {
	gin.SetMode(gin.TestMode)

	router := gin.New()
	handler := NewHandler(nil, nil, nil, nil, nil).WithProviderManagedRecoveryStatusProvider(func() any {
		return map[string]any{
			"enabled":            true,
			"interval_seconds":   30,
			"batch_size":         25,
			"last_run_scanned":   4,
			"last_run_succeeded": 2,
		}
	})
	handler.RegisterAdminRoutes(router.Group("/platform/admin"), "admin-secret")

	req := httptest.NewRequest(http.MethodGet, "/platform/admin/recovery/provider-managed", nil)
	req.Header.Set("Authorization", "Bearer admin-secret")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var body struct {
		Recovery map[string]any `json:"provider_managed_recovery"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal recovery status: %v", err)
	}
	if body.Recovery["enabled"] != true {
		t.Fatalf("expected enabled=true, got %#v", body.Recovery["enabled"])
	}
	if body.Recovery["last_run_scanned"] != float64(4) {
		t.Fatalf("expected last_run_scanned=4, got %#v", body.Recovery["last_run_scanned"])
	}
}

func TestAdminCanReadAdminMetrics(t *testing.T) {
	gin.SetMode(gin.TestMode)

	generatedAt := time.Date(2026, time.March, 15, 10, 0, 0, 0, time.UTC)
	router := gin.New()
	handler := NewHandler(nil, nil, nil, nil, nil).
		WithAdminMetricsProvider(func(ctx context.Context) (any, error) {
			return registry.AdminMetrics{
				GeneratedAt: generatedAt,
				Providers: registry.ProviderMetrics{
					Total:     3,
					Active:    2,
					Suspended: 1,
				},
				Settlements: registry.SettlementMetrics{
					PendingReservations:          4,
					UnknownSettlements:           1,
					ProviderManagedPendingResult: 2,
				},
			}, nil
		}).
		WithProviderManagedRecoveryStatusProvider(func() any {
			return map[string]any{
				"enabled":          true,
				"last_run_scanned": 6,
			}
		})
	handler.RegisterAdminRoutes(router.Group("/platform/admin"), "admin-secret")

	req := httptest.NewRequest(http.MethodGet, "/platform/admin/metrics", nil)
	req.Header.Set("Authorization", "Bearer admin-secret")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var body struct {
		Metrics  registry.AdminMetrics `json:"metrics"`
		Recovery map[string]any        `json:"provider_managed_recovery"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal admin metrics: %v", err)
	}
	if !body.Metrics.GeneratedAt.Equal(generatedAt) {
		t.Fatalf("expected generated_at=%s, got %s", generatedAt, body.Metrics.GeneratedAt)
	}
	if body.Metrics.Providers.Total != 3 || body.Metrics.Providers.Active != 2 || body.Metrics.Providers.Suspended != 1 {
		t.Fatalf("unexpected provider metrics: %+v", body.Metrics.Providers)
	}
	if body.Metrics.Settlements.PendingReservations != 4 || body.Metrics.Settlements.UnknownSettlements != 1 || body.Metrics.Settlements.ProviderManagedPendingResult != 2 {
		t.Fatalf("unexpected settlement metrics: %+v", body.Metrics.Settlements)
	}
	if body.Recovery["enabled"] != true {
		t.Fatalf("expected recovery enabled=true, got %#v", body.Recovery["enabled"])
	}
}

func TestAdminCanReadPrometheusMetrics(t *testing.T) {
	gin.SetMode(gin.TestMode)

	generatedAt := time.Date(2026, time.March, 15, 10, 0, 0, 0, time.UTC)
	startedAt := generatedAt.Add(-time.Minute)
	finishedAt := generatedAt

	router := gin.New()
	handler := NewHandler(nil, nil, nil, nil, nil).
		WithAdminMetricsProvider(func(ctx context.Context) (any, error) {
			return registry.AdminMetrics{
				GeneratedAt: generatedAt,
				Providers: registry.ProviderMetrics{
					Total:     3,
					Active:    2,
					Suspended: 1,
				},
				Settlements: registry.SettlementMetrics{
					PendingReservations:          4,
					UnknownSettlements:           1,
					ProviderManagedPendingResult: 2,
				},
			}, nil
		}).
		WithProviderManagedRecoveryStatusProvider(func() any {
			return map[string]any{
				"enabled":              true,
				"interval_seconds":     30,
				"batch_size":           25,
				"last_run_started_at":  startedAt,
				"last_run_finished_at": finishedAt,
				"last_run_scanned":     6,
				"last_run_succeeded":   2,
				"last_run_failed":      1,
				"last_run_pending":     3,
				"last_run_skipped":     0,
				"last_run_errored":     0,
				"total_runs":           4,
				"total_succeeded":      7,
				"total_failed":         1,
				"total_pending":        5,
				"total_skipped":        0,
				"total_errored":        0,
				"consecutive_errors":   0,
			}
		})
	handler.RegisterAdminRoutes(router.Group("/platform/admin"), "admin-secret")

	req := httptest.NewRequest(http.MethodGet, "/platform/admin/metrics/prometheus", nil)
	req.Header.Set("Authorization", "Bearer admin-secret")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "text/plain; version=0.0.4; charset=utf-8" {
		t.Fatalf("unexpected content-type: %q", got)
	}
	body := rec.Body.Bytes()
	if !bytes.Contains(body, []byte("x402_platform_providers_total 3\n")) {
		t.Fatalf("expected provider total metric, got %s", rec.Body.String())
	}
	if !bytes.Contains(body, []byte("x402_platform_settlements_pending_reservations 4\n")) {
		t.Fatalf("expected settlement pending metric, got %s", rec.Body.String())
	}
	if !bytes.Contains(body, []byte("x402_platform_provider_managed_recovery_enabled 1\n")) {
		t.Fatalf("expected recovery enabled metric, got %s", rec.Body.String())
	}
	if !bytes.Contains(body, []byte("x402_platform_provider_managed_recovery_total_runs 4\n")) {
		t.Fatalf("expected recovery total runs metric, got %s", rec.Body.String())
	}
}

func TestPublishManifestValidationErrorReturns400(t *testing.T) {
	gin.SetMode(gin.TestMode)
	index := registry.NewInMemoryRouteIndex()
	publisher := registry.NewPublisher(registry.NewValidator("eip155:84532"), index)
	auditSink := audit.NewMemorySink()
	ledgerStore := ledger.NewMemoryStore()
	service := registry.NewMemoryService(publisher, auditSink, auditSink, ledgerStore)

	router := gin.New()
	handler := NewHandler(service, service, service, service, service)
	handler.RegisterRoutes(router.Group("/platform"))

	createBody := bytes.NewBufferString(`{
		"display_name":"Weather Inc",
		"default_network":"eip155:84532",
		"default_asset":"usdc",
		"default_pay_to":"0x1111111111111111111111111111111111111111",
		"allowed_pay_to_addresses":["0x1111111111111111111111111111111111111111"]
	}`)
	createReq := httptest.NewRequest(http.MethodPost, "/platform/providers", createBody)
	createReq.Header.Set("Content-Type", "application/json")
	createRec := httptest.NewRecorder()
	router.ServeHTTP(createRec, createReq)

	var created struct {
		Provider registry.Provider `json:"provider"`
		APIKey   string            `json:"api_key"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal create response: %v", err)
	}

	manifestBody := bytes.NewBufferString(`{
		"interface_id":"weather.v1.current",
		"version":"v1",
		"title":"Current Weather",
		"description":"Returns current weather",
		"public_method":"GET",
		"public_path":"/not-relay/weather",
		"upstream_mode":"http",
		"upstream_target":"https://api.example.com/weather",
		"price":"1000",
		"network":"eip155:84532",
		"asset":"0x036CbD53842c5426634e7929541eC2318f3dCF7e",
		"pay_to":"0x1111111111111111111111111111111111111111",
		"scheme":"exact",
		"payment_identifier_required":true,
		"interface_type":"read_only",
		"execution_mode":"proxy_after_verify",
		"auth_mode":"none",
		"timeout_ms":8000,
		"request_schema":"{}",
		"response_schema":"{}",
		"extensions":"{}"
	}`)
	manifestReq := httptest.NewRequest(http.MethodPost, "/platform/providers/"+created.Provider.ProviderID+"/manifests", manifestBody)
	manifestReq.Header.Set("Content-Type", "application/json")
	manifestReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	manifestRec := httptest.NewRecorder()
	router.ServeHTTP(manifestRec, manifestReq)

	if manifestRec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", manifestRec.Code, manifestRec.Body.String())
	}

	publishReq := httptest.NewRequest(http.MethodPost, "/platform/providers/"+created.Provider.ProviderID+"/manifests/weather.v1.current/publish", nil)
	publishReq.Header.Set("Authorization", "Bearer "+created.APIKey)
	publishRec := httptest.NewRecorder()
	router.ServeHTTP(publishRec, publishReq)

	if publishRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", publishRec.Code, publishRec.Body.String())
	}
}

func TestCreateProviderValidationErrorReturns400(t *testing.T) {
	gin.SetMode(gin.TestMode)
	index := registry.NewInMemoryRouteIndex()
	publisher := registry.NewPublisher(registry.NewValidator("eip155:84532"), index)
	auditSink := audit.NewMemorySink()
	ledgerStore := ledger.NewMemoryStore()
	service := registry.NewMemoryService(publisher, auditSink, auditSink, ledgerStore)

	router := gin.New()
	handler := NewHandler(service, service, service, service, service)
	handler.RegisterRoutes(router.Group("/platform"))

	createBody := bytes.NewBufferString(`{
		"display_name":"Weather Inc",
		"default_network":"eip155:84532",
		"default_asset":"usdc",
		"allowed_pay_to_addresses":["0x1111111111111111111111111111111111111111"]
	}`)
	createReq := httptest.NewRequest(http.MethodPost, "/platform/providers", createBody)
	createReq.Header.Set("Content-Type", "application/json")
	createRec := httptest.NewRecorder()
	router.ServeHTTP(createRec, createReq)

	if createRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", createRec.Code, createRec.Body.String())
	}
}

func ptrTime(value time.Time) *time.Time {
	cloned := value
	return &cloned
}
