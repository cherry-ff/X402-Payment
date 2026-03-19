package ledger

import "time"

type InvocationRecord struct {
	InvocationID       string    `json:"invocation_id"`
	PaymentID          string    `json:"payment_id"`
	ProviderID         string    `json:"provider_id"`
	InterfaceID        string    `json:"interface_id"`
	RequestDigest      string    `json:"request_digest"`
	SettlementStatus   string    `json:"settlement_status"`
	FulfillmentStatus  string    `json:"fulfillment_status"`
	UpstreamHTTPStatus int       `json:"upstream_http_status"`
	BuyerHTTPStatus    int       `json:"buyer_http_status"`
	TxHash             string    `json:"tx_hash"`
	ErrorCode          string    `json:"error_code"`
	ErrorDetail        string    `json:"error_detail"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}
