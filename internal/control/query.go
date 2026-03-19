package control

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/captain/x402-payment/internal/audit"
	"github.com/captain/x402-payment/internal/ledger"
	"github.com/captain/x402-payment/internal/registry"
	"github.com/gin-gonic/gin"
)

const (
	defaultListLimit = 100
	maxListLimit     = 500
)

type QueryMeta struct {
	Limit      int    `json:"limit"`
	NextCursor string `json:"next_cursor,omitempty"`
}

type ProviderListResponse struct {
	StatusFilter string              `json:"status_filter,omitempty"`
	Items        []registry.Provider `json:"items"`
	Limit        int                 `json:"limit"`
	NextCursor   string              `json:"next_cursor,omitempty"`
	Meta         QueryMeta           `json:"meta"`
}

type AuditListResponse struct {
	ProviderID  string        `json:"provider_id"`
	EventType   string        `json:"event_type,omitempty"`
	InterfaceID string        `json:"interface_id,omitempty"`
	PaymentID   string        `json:"payment_id,omitempty"`
	Events      []audit.Event `json:"events"`
	Limit       int           `json:"limit"`
	NextCursor  string        `json:"next_cursor,omitempty"`
	Meta        QueryMeta     `json:"meta"`
}

type LedgerListResponse struct {
	ProviderID       string                         `json:"provider_id"`
	SettlementStatus string                         `json:"settlement_status,omitempty"`
	InterfaceID      string                         `json:"interface_id,omitempty"`
	PaymentID        string                         `json:"payment_id,omitempty"`
	Invocations      []ledger.InvocationRecord      `json:"invocations"`
	Settlements      []ledger.SettlementLedgerEntry `json:"settlements"`
	Results          []registry.PaymentResultView   `json:"results"`
	Limit            int                            `json:"limit"`
	NextCursor       string                         `json:"next_cursor,omitempty"`
	Meta             QueryMeta                      `json:"meta"`
}

func parseListLimit(c *gin.Context) (int, error) {
	raw := strings.TrimSpace(c.Query("limit"))
	if raw == "" {
		return defaultListLimit, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("limit must be an integer")
	}
	if value <= 0 {
		return 0, fmt.Errorf("limit must be greater than 0")
	}
	if value > maxListLimit {
		return 0, fmt.Errorf("limit must be less than or equal to %d", maxListLimit)
	}
	return value, nil
}

func parseOptionalTimeQuery(c *gin.Context, name string) (*time.Time, error) {
	raw := strings.TrimSpace(c.Query(name))
	if raw == "" {
		return nil, nil
	}
	value, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, fmt.Errorf("%s must be RFC3339", name)
	}
	utc := value.UTC()
	return &utc, nil
}
