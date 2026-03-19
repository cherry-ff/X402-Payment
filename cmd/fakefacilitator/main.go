package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

func main() {
	addr := envOrDefault("FAKE_FACILITATOR_ADDR", ":8081")
	network := envOrDefault("FAKE_FACILITATOR_NETWORK", "eip155:84532")
	payer := envOrDefault("FAKE_FACILITATOR_PAYER", "0x2222222222222222222222222222222222222222")
	verifyMode := envOrDefault("FAKE_FACILITATOR_VERIFY_MODE", "accept")
	settleMode := envOrDefault("FAKE_FACILITATOR_SETTLE_MODE", "accept")

	mux := http.NewServeMux()
	mux.HandleFunc("/supported", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"kinds": []map[string]any{
				{
					"x402Version": 2,
					"scheme":      "exact",
					"network":     network,
					"extra":       map[string]any{},
				},
			},
			"extensions": []string{},
			"signers":    map[string][]string{},
		})
	})
	mux.HandleFunc("/verify", func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(verifyMode, "reject") {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"isValid":        false,
				"invalidReason":  "invalid_signature",
				"invalidMessage": "signature rejected by fake facilitator",
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"isValid": true,
			"payer":   payer,
		})
	})
	mux.HandleFunc("/settle", func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(settleMode, "reject") {
			writeJSON(w, http.StatusBadGateway, map[string]any{
				"success":      false,
				"errorReason":  "settlement_failed",
				"errorMessage": "fake facilitator could not settle",
				"network":      network,
				"payer":        payer,
				"transaction":  "0xfake",
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"success":     true,
			"transaction": "0xfake_" + time.Now().UTC().Format("20060102150405"),
			"network":     network,
			"payer":       payer,
		})
	})

	log.Printf("fake facilitator listening on %s", addr)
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
