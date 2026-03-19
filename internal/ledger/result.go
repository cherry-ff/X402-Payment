package ledger

import (
	"errors"
	"net/http"
	"time"
)

var ErrPaymentResultNotFound = errors.New("payment result not found")
var ErrSettlementNotFound = errors.New("settlement not found")

const (
	ResultRetentionEphemeral = "ephemeral"
	ResultRetentionDurable   = "durable"
)

type PaymentResult struct {
	PaymentID       string      `json:"payment_id"`
	ProviderID      string      `json:"provider_id"`
	InterfaceID     string      `json:"interface_id"`
	RequestDigest   string      `json:"request_digest"`
	BuyerHTTPStatus int         `json:"buyer_http_status"`
	ResponseHeaders http.Header `json:"response_headers"`
	ResponseBody    []byte      `json:"response_body"`
	RetentionClass  string      `json:"retention_class"`
	RetainUntil     *time.Time  `json:"retain_until,omitempty"`
	CreatedAt       time.Time   `json:"created_at"`
	UpdatedAt       time.Time   `json:"updated_at"`
}
