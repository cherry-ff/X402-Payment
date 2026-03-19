package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

func main() {
	addr := envOrDefault("DEMO_UPSTREAM_ADDR", ":8090")
	var (
		orderMu sync.Mutex
		orders  = make(map[string]map[string]any)
	)

	mux := http.NewServeMux()
	mux.HandleFunc("/weather/current", func(w http.ResponseWriter, r *http.Request) {
		if failCode := strings.TrimSpace(r.Header.Get("X-Demo-Upstream-Fail")); failCode != "" {
			status, err := strconv.Atoi(failCode)
			if err == nil && status >= 400 {
				writeJSON(w, status, map[string]any{
					"ok":     false,
					"reason": "forced by X-Demo-Upstream-Fail header",
				})
				return
			}
		}

		city := strings.TrimSpace(r.URL.Query().Get("city"))
		if city == "" {
			city = "hangzhou"
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"city":        city,
			"temperature": 22,
			"condition":   "sunny",
			"served_at":   time.Now().UTC().Format(time.RFC3339Nano),
		})
	})
	mux.HandleFunc("/checkout/create", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{
				"ok":     false,
				"reason": "method not allowed",
			})
			return
		}

		type createRequest struct {
			SKU      string `json:"sku"`
			Quantity int    `json:"quantity"`
		}
		var payload createRequest
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"reason": "invalid json body",
			})
			return
		}
		if strings.TrimSpace(payload.SKU) == "" || payload.Quantity <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"reason": "sku and quantity are required",
			})
			return
		}

		idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if idempotencyKey == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"reason": "missing Idempotency-Key",
			})
			return
		}

		orderMu.Lock()
		defer orderMu.Unlock()
		if existing, ok := orders[idempotencyKey]; ok {
			writeJSON(w, http.StatusOK, existing)
			return
		}

		order := map[string]any{
			"ok":                true,
			"order_id":          "ord_" + strings.ReplaceAll(idempotencyKey, "pay_", ""),
			"sku":               payload.SKU,
			"quantity":          payload.Quantity,
			"idempotency_key":   idempotencyKey,
			"payment_id":        r.Header.Get("X-X402-Payment-Id"),
			"request_digest":    r.Header.Get("X-X402-Request-Digest"),
			"created_at":        time.Now().UTC().Format(time.RFC3339Nano),
			"provider_received": true,
		}
		orders[idempotencyKey] = order
		writeJSON(w, http.StatusOK, order)
	})
	mux.HandleFunc("/checkout/charge", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{
				"ok":     false,
				"reason": "method not allowed",
			})
			return
		}

		type chargeRequest struct {
			OrderID string `json:"order_id"`
			Amount  string `json:"amount"`
		}
		var payload chargeRequest
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"reason": "invalid json body",
			})
			return
		}
		if strings.TrimSpace(payload.OrderID) == "" || strings.TrimSpace(payload.Amount) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"reason": "order_id and amount are required",
			})
			return
		}

		idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if idempotencyKey == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"reason": "missing Idempotency-Key",
			})
			return
		}

		orderMu.Lock()
		defer orderMu.Unlock()
		if existing, ok := orders["charge:"+idempotencyKey]; ok {
			writeJSON(w, http.StatusOK, existing)
			return
		}

		charge := map[string]any{
			"ok":                true,
			"charge_id":         "chg_" + strings.ReplaceAll(idempotencyKey, "pay_", ""),
			"order_id":          payload.OrderID,
			"amount":            payload.Amount,
			"idempotency_key":   idempotencyKey,
			"payment_id":        r.Header.Get("X-X402-Payment-Id"),
			"request_digest":    r.Header.Get("X-X402-Request-Digest"),
			"charged_at":        time.Now().UTC().Format(time.RFC3339Nano),
			"provider_received": true,
		}
		orders["charge:"+idempotencyKey] = charge
		w.Header().Set("X-X402-Operation-Id", "op_"+idempotencyKey)
		if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Demo-Lose-Response")), "once") {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"ok":     false,
				"reason": "charge succeeded but response delivery failed",
			})
			return
		}
		writeJSON(w, http.StatusOK, charge)
	})
	mux.HandleFunc("/checkout/charge/status/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{
				"ok":     false,
				"reason": "method not allowed",
			})
			return
		}
		prefix := "/checkout/charge/status/"
		paymentID := strings.TrimPrefix(r.URL.Path, prefix)
		paymentID = strings.TrimSpace(paymentID)
		if paymentID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"reason": "payment_id is required",
			})
			return
		}

		orderMu.Lock()
		defer orderMu.Unlock()
		charge, ok := findChargeByPaymentID(orders, paymentID)
		if !ok {
			w.Header().Set("X-X402-Operation-Id", "op_"+paymentID)
			writeJSON(w, http.StatusAccepted, map[string]any{
				"state":        "pending",
				"operation_id": "op_" + paymentID,
			})
			return
		}
		w.Header().Set("X-X402-Operation-Id", "op_"+paymentID)
		writeJSON(w, http.StatusOK, map[string]any{
			"state":              "succeeded",
			"operation_id":       "op_" + paymentID,
			"result_http_status": http.StatusOK,
			"result_headers": map[string]string{
				"Content-Type": "application/json",
			},
			"result_body": charge,
		})
	})

	log.Printf("demo upstream listening on %s", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatalf("listen: %v", err)
	}
}

func envOrDefault(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func findChargeByPaymentID(orders map[string]map[string]any, paymentID string) (map[string]any, bool) {
	if charge, ok := orders["charge:"+paymentID]; ok {
		return charge, true
	}
	for key, charge := range orders {
		if !strings.HasPrefix(key, "charge:") {
			continue
		}
		if strings.TrimSpace(asString(charge["payment_id"])) == paymentID {
			return charge, true
		}
	}
	return nil, false
}

func asString(value any) string {
	text, _ := value.(string)
	return text
}
