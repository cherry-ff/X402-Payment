package ledger

import "time"

const PendingReservationLease = 30 * time.Second

type SettlementLedgerEntry struct {
	LedgerID            string    `json:"ledger_id"`
	PaymentID           string    `json:"payment_id"`
	ProviderID          string    `json:"provider_id"`
	InterfaceID         string    `json:"interface_id"`
	RequestDigest       string    `json:"request_digest"`
	RecoveryKeyHash     string    `json:"-"`
	ProviderOperationID string    `json:"provider_operation_id,omitempty"`
	SettlementStatus    string    `json:"settlement_status"`
	FulfillmentStatus   string    `json:"fulfillment_status"`
	Payer               string    `json:"payer"`
	PayTo               string    `json:"pay_to"`
	Amount              string    `json:"amount"`
	Asset               string    `json:"asset"`
	Network             string    `json:"network"`
	FacilitatorURL      string    `json:"facilitator_url"`
	TxHash              string    `json:"tx_hash"`
	RequestedAt         time.Time `json:"requested_at"`
	ResolvedAt          time.Time `json:"resolved_at"`
	ErrorDetail         string    `json:"error_detail"`
}

func PendingReservationExpired(entry SettlementLedgerEntry, now time.Time) bool {
	if entry.SettlementStatus != "pending" {
		return false
	}
	if entry.RequestedAt.IsZero() {
		return true
	}
	return now.After(entry.RequestedAt.Add(PendingReservationLease))
}
