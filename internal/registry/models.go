package registry

import "time"

type ProviderStatus string

const (
	ProviderStatusDraft     ProviderStatus = "draft"
	ProviderStatusActive    ProviderStatus = "active"
	ProviderStatusSuspended ProviderStatus = "suspended"
	ProviderStatusDisabled  ProviderStatus = "disabled"
)

type PayoutMode string

const (
	PayoutModeDirect PayoutMode = "direct"
)

type Provider struct {
	ProviderID            string         `json:"provider_id"`
	OwnerID               string         `json:"owner_id"`
	DisplayName           string         `json:"display_name"`
	Status                ProviderStatus `json:"status"`
	DefaultNetwork        string         `json:"default_network"`
	DefaultAsset          string         `json:"default_asset"`
	DefaultPayTo          string         `json:"default_pay_to"`
	AllowedPayToAddresses []string       `json:"allowed_pay_to_addresses"`
	PayoutMode            PayoutMode     `json:"payout_mode"`
	Metadata              string         `json:"metadata"`
	CreatedAt             time.Time      `json:"created_at"`
	UpdatedAt             time.Time      `json:"updated_at"`
}

type ManifestStatus string

const (
	ManifestStatusDraft     ManifestStatus = "draft"
	ManifestStatusValidated ManifestStatus = "validated"
	ManifestStatusPublished ManifestStatus = "published"
	ManifestStatusSuspended ManifestStatus = "suspended"
)

type InterfaceType string

const (
	InterfaceTypeReadOnly        InterfaceType = "read_only"
	InterfaceTypeIdempotentWrite InterfaceType = "idempotent_write"
	InterfaceTypeEffectfulWrite  InterfaceType = "effectful_write"
)

type ExecutionMode string

const (
	ExecutionModeProxyAfterVerify ExecutionMode = "proxy_after_verify"
	ExecutionModeTwoPhase         ExecutionMode = "two_phase"
	ExecutionModeProviderManaged  ExecutionMode = "provider_managed"
)

type AuthMode string

const (
	AuthModeNone          AuthMode = "none"
	AuthModeCredentialRef AuthMode = "credential_ref"
)

type PaidInterfaceManifest struct {
	InterfaceID               string         `json:"interface_id"`
	ProviderID                string         `json:"provider_id"`
	Version                   string         `json:"version"`
	Title                     string         `json:"title"`
	Description               string         `json:"description"`
	PublicMethod              string         `json:"public_method"`
	PublicPath                string         `json:"public_path"`
	UpstreamMode              string         `json:"upstream_mode"`
	UpstreamTarget            string         `json:"upstream_target"`
	Price                     string         `json:"price"`
	Network                   string         `json:"network"`
	Asset                     string         `json:"asset"`
	PayTo                     string         `json:"pay_to"`
	Scheme                    string         `json:"scheme"`
	PaymentIdentifierRequired bool           `json:"payment_identifier_required"`
	InterfaceType             InterfaceType  `json:"interface_type"`
	ExecutionMode             ExecutionMode  `json:"execution_mode"`
	AuthMode                  AuthMode       `json:"auth_mode"`
	TimeoutMS                 int            `json:"timeout_ms"`
	RequestSchema             string         `json:"request_schema"`
	ResponseSchema            string         `json:"response_schema"`
	Status                    ManifestStatus `json:"status"`
	Extensions                string         `json:"extensions"`
	CreatedAt                 time.Time      `json:"created_at"`
	UpdatedAt                 time.Time      `json:"updated_at"`
}

type PublishedRoute struct {
	RouteID         string    `json:"route_id"`
	ProviderID      string    `json:"provider_id"`
	InterfaceID     string    `json:"interface_id"`
	Version         string    `json:"version"`
	Method          string    `json:"method"`
	PathPattern     string    `json:"path_pattern"`
	RouteConfig     string    `json:"route_config"`
	AdapterType     string    `json:"adapter_type"`
	ExecutionPolicy string    `json:"execution_policy"`
	Price           string    `json:"price"`
	Network         string    `json:"network"`
	Asset           string    `json:"asset"`
	PayTo           string    `json:"pay_to"`
	UpstreamTarget  string    `json:"upstream_target"`
	TimeoutMS       int       `json:"timeout_ms"`
	CompiledAt      time.Time `json:"compiled_at"`
}

type LedgerQuery struct {
	SettlementStatus string     `json:"settlement_status"`
	InterfaceID      string     `json:"interface_id"`
	PaymentID        string     `json:"payment_id"`
	Limit            int        `json:"limit"`
	Cursor           string     `json:"cursor,omitempty"`
	RequestedAfter   *time.Time `json:"requested_after,omitempty"`
	RequestedBefore  *time.Time `json:"requested_before,omitempty"`
}

type ProviderQuery struct {
	Status        string     `json:"status"`
	Limit         int        `json:"limit"`
	Cursor        string     `json:"cursor,omitempty"`
	CreatedAfter  *time.Time `json:"created_after,omitempty"`
	CreatedBefore *time.Time `json:"created_before,omitempty"`
}

type AuditQuery struct {
	EventType     string     `json:"event_type"`
	InterfaceID   string     `json:"interface_id"`
	PaymentID     string     `json:"payment_id"`
	Limit         int        `json:"limit"`
	Cursor        string     `json:"cursor,omitempty"`
	CreatedAfter  *time.Time `json:"created_after,omitempty"`
	CreatedBefore *time.Time `json:"created_before,omitempty"`
}

type PaymentResultView struct {
	PaymentID       string     `json:"payment_id"`
	ProviderID      string     `json:"provider_id"`
	InterfaceID     string     `json:"interface_id"`
	RequestDigest   string     `json:"request_digest"`
	BuyerHTTPStatus int        `json:"buyer_http_status"`
	RetentionClass  string     `json:"retention_class"`
	RetainUntil     *time.Time `json:"retain_until,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type AdminMetrics struct {
	GeneratedAt time.Time         `json:"generated_at"`
	Providers   ProviderMetrics   `json:"providers"`
	Settlements SettlementMetrics `json:"settlements"`
}

type ProviderMetrics struct {
	Total     int `json:"total"`
	Active    int `json:"active"`
	Suspended int `json:"suspended"`
	Disabled  int `json:"disabled"`
	Draft     int `json:"draft"`
}

type SettlementMetrics struct {
	PendingReservations          int `json:"pending_reservations"`
	UnknownSettlements           int `json:"unknown_settlements"`
	ProviderManagedPendingResult int `json:"provider_managed_pending_result"`
}
