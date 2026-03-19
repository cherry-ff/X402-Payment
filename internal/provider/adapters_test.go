package provider

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/captain/x402-payment/internal/registry"
)

func TestInvokeFiltersHeadersAndReturnsUpstreamResponse(t *testing.T) {
	var seenAuth string
	var seenPaymentSig string
	var seenCustom string

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		seenPaymentSig = r.Header.Get("Payment-Signature")
		seenCustom = r.Header.Get("X-Custom")
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Server", "upstream")
		w.Header().Set("X-Powered-By", "go")
		w.Header().Set("Payment-Required", "should-not-leak")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()

	adapter := NewAdapter(nil, Config{
		AllowPrivateUpstreams: true,
		AllowHTTPUpstreams:    true,
	})
	resp, err := adapter.Invoke(t.Context(), registry.PublishedRoute{
		UpstreamTarget: upstream.URL,
	}, Request{
		Method: "GET",
		Headers: http.Header{
			"Authorization":     []string{"Bearer secret"},
			"Payment-Signature": []string{"sig"},
			"X-Custom":          []string{"kept"},
		},
	})
	if err != nil {
		t.Fatalf("invoke failed: %v", err)
	}

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	if seenAuth != "" {
		t.Fatalf("expected Authorization to be stripped, got %q", seenAuth)
	}
	if seenPaymentSig != "" {
		t.Fatalf("expected PAYMENT-SIGNATURE to be stripped, got %q", seenPaymentSig)
	}
	if seenCustom != "kept" {
		t.Fatalf("expected X-Custom to survive, got %q", seenCustom)
	}
	if resp.Headers.Get("Server") != "" {
		t.Fatalf("expected Server header to be stripped, got %q", resp.Headers.Get("Server"))
	}
	if resp.Headers.Get("Payment-Required") != "" {
		t.Fatalf("expected PAYMENT-REQUIRED to be stripped, got %q", resp.Headers.Get("Payment-Required"))
	}
}

func TestInvokeRejectsPrivateUpstreamByDefault(t *testing.T) {
	adapter := NewAdapter(nil, Config{})
	_, err := adapter.Invoke(t.Context(), registry.PublishedRoute{
		UpstreamTarget: "http://127.0.0.1:8080/private",
	}, Request{
		Method: "GET",
	})
	if err == nil {
		t.Fatal("expected private upstream to be rejected")
	}
}

func TestValidateUpstreamURLAllowsHostnameWithoutRuntimeDNSLookup(t *testing.T) {
	adapter := NewAdapter(nil, Config{})
	target, err := url.Parse("https://unresolvable.invalid/resource")
	if err != nil {
		t.Fatalf("parse target: %v", err)
	}
	if err := adapter.validateUpstreamURL(target); err != nil {
		t.Fatalf("expected hostname validation to rely on dial-time DNS checks, got %v", err)
	}
}
