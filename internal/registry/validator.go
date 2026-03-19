package registry

import (
	"errors"
	"fmt"
	"strings"
)

var (
	ErrUnsupportedInterfaceType   = errors.New("unsupported interface_type in phase1")
	ErrUnsupportedExecutionMode   = errors.New("unsupported execution_mode in phase1")
	ErrUnsupportedAuthMode        = errors.New("unsupported auth_mode in phase1")
	ErrPayToNotAllowed            = errors.New("manifest pay_to must be in provider whitelist")
	ErrDefaultPayToNotAllowed     = errors.New("provider default_pay_to must be in provider whitelist")
	ErrInvalidPublicPath          = errors.New("public_path must be under /relay/")
	ErrNetworkMismatch            = errors.New("manifest network does not match platform network")
	ErrPaymentIdentifierMissing   = errors.New("payment_identifier_required must be true in phase1")
	ErrUnsupportedPayoutMode      = errors.New("provider payout_mode must be direct in phase1")
	ErrProviderManagedConfig      = errors.New("provider_managed effectful_write requires provider_managed.status_target in extensions")
	ErrProviderManagedMethod      = errors.New("provider_managed.status_method must be GET in phase1")
	ErrProviderManagedPlaceholder = errors.New("provider_managed.status_target must contain {payment_id} in phase1")
	ErrReservedRelayPath          = errors.New("public_path uses a platform-reserved relay prefix")
)

// Validator enforces the Phase 1 manifest and provider constraints.
type Validator struct {
	platformNetwork string
}

func NewValidator(platformNetwork string) *Validator {
	return &Validator{platformNetwork: platformNetwork}
}

func (v *Validator) ValidatePhase1(provider Provider, manifest PaidInterfaceManifest) error {
	if provider.PayoutMode != PayoutModeDirect {
		return ErrUnsupportedPayoutMode
	}
	if !contains(provider.AllowedPayToAddresses, provider.DefaultPayTo) {
		return ErrDefaultPayToNotAllowed
	}
	if !strings.HasPrefix(manifest.PublicPath, "/relay/") {
		return ErrInvalidPublicPath
	}
	if strings.HasPrefix(manifest.PublicPath, "/relay/payments/") {
		return ErrReservedRelayPath
	}
	switch manifest.ExecutionMode {
	case ExecutionModeProxyAfterVerify:
		if manifest.InterfaceType != InterfaceTypeReadOnly && manifest.InterfaceType != InterfaceTypeIdempotentWrite {
			return ErrUnsupportedInterfaceType
		}
	case ExecutionModeProviderManaged:
		if manifest.InterfaceType != InterfaceTypeEffectfulWrite {
			return ErrUnsupportedInterfaceType
		}
		compiled := buildRouteConfig(manifest)
		route := PublishedRoute{RouteConfig: compiled, ExecutionPolicy: string(manifest.ExecutionMode)}
		if _, _, ok := route.ProviderManagedStatusRequest("pay_demo", "digest_demo"); !ok {
			return ErrProviderManagedConfig
		}
		if !route.HasProviderManagedStatusPlaceholder() {
			return ErrProviderManagedPlaceholder
		}
		if route.ProviderManagedStatusMethod() != "GET" {
			return ErrProviderManagedMethod
		}
	default:
		return ErrUnsupportedExecutionMode
	}
	if manifest.AuthMode != AuthModeNone {
		return ErrUnsupportedAuthMode
	}
	if strings.TrimSpace(manifest.Network) != strings.TrimSpace(v.platformNetwork) {
		return ErrNetworkMismatch
	}
	if !manifest.PaymentIdentifierRequired {
		return ErrPaymentIdentifierMissing
	}
	if !contains(provider.AllowedPayToAddresses, manifest.PayTo) {
		return ErrPayToNotAllowed
	}
	if strings.TrimSpace(manifest.PublicMethod) == "" {
		return fmt.Errorf("public_method must not be empty")
	}
	if strings.TrimSpace(manifest.InterfaceID) == "" {
		return fmt.Errorf("interface_id must not be empty")
	}
	if strings.TrimSpace(manifest.UpstreamTarget) == "" {
		return fmt.Errorf("upstream_target must not be empty")
	}
	return nil
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), strings.TrimSpace(want)) {
			return true
		}
	}
	return false
}
