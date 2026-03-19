package audit

import "time"

const (
	EventProviderRegistered        = "provider_registered"
	EventProviderStatusUpdated     = "provider_status_updated"
	EventProviderAPIKeyCreated     = "provider_api_key_created"
	EventProviderAPIKeyRotated     = "provider_api_key_rotated"
	EventProviderAPIKeyRevoked     = "provider_api_key_revoked"
	EventPayToAddressesUpdated     = "pay_to_addresses_updated"
	EventManifestSubmitted         = "manifest_submitted"
	EventManifestValidated         = "manifest_validated"
	EventManifestPublished         = "manifest_published"
	EventManifestUnpublished       = "manifest_unpublished"
	EventChallengeIssued           = "challenge_issued"
	EventPaymentVerified           = "payment_verified"
	EventPaymentVerifyFailed       = "payment_verify_failed"
	EventProviderInvocationStart   = "provider_invocation_started"
	EventProviderInvocationOK      = "provider_invocation_succeeded"
	EventProviderInvocationFailed  = "provider_invocation_failed"
	EventProviderResultRecovered   = "provider_result_recovered"
	EventProviderResultFailed      = "provider_result_failed"
	EventSettlementSucceeded       = "settlement_succeeded"
	EventSettlementFailed          = "settlement_failed"
	EventSettlementUnknown         = "settlement_unknown"
	EventSettlementReconciled      = "settlement_reconciled"
	EventPendingReservationExpired = "pending_reservation_expired"
)

type Event struct {
	EventID     int64     `json:"event_id,omitempty"`
	Type        string    `json:"type"`
	ProviderID  string    `json:"provider_id,omitempty"`
	InterfaceID string    `json:"interface_id,omitempty"`
	PaymentID   string    `json:"payment_id,omitempty"`
	Payload     string    `json:"payload"`
	CreatedAt   time.Time `json:"created_at"`
}
