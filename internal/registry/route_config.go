package registry

import (
	"encoding/json"
	"net/url"
	"strings"
)

type ProviderManagedConfig struct {
	StatusTarget string `json:"status_target"`
	StatusMethod string `json:"status_method"`
}

type CompiledRouteConfig struct {
	InterfaceType             InterfaceType          `json:"interface_type"`
	PaymentIdentifierRequired bool                   `json:"payment_identifier_required"`
	Extensions                string                 `json:"extensions"`
	ProviderManaged           *ProviderManagedConfig `json:"provider_managed,omitempty"`
}

func buildRouteConfig(manifest PaidInterfaceManifest) string {
	var extensionConfig struct {
		ProviderManaged *ProviderManagedConfig `json:"provider_managed"`
	}
	if strings.TrimSpace(manifest.Extensions) != "" {
		_ = json.Unmarshal([]byte(manifest.Extensions), &extensionConfig)
	}
	config := CompiledRouteConfig{
		InterfaceType:             manifest.InterfaceType,
		PaymentIdentifierRequired: manifest.PaymentIdentifierRequired,
		Extensions:                manifest.Extensions,
		ProviderManaged:           extensionConfig.ProviderManaged,
	}
	encoded, err := json.Marshal(config)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

func (r PublishedRoute) CompiledConfig() CompiledRouteConfig {
	config := CompiledRouteConfig{
		InterfaceType:             InterfaceTypeReadOnly,
		PaymentIdentifierRequired: true,
		Extensions:                "{}",
	}
	if strings.TrimSpace(r.RouteConfig) == "" {
		return config
	}
	if err := json.Unmarshal([]byte(r.RouteConfig), &config); err != nil {
		return config
	}
	if config.InterfaceType == "" {
		config.InterfaceType = InterfaceTypeReadOnly
	}
	if strings.TrimSpace(config.Extensions) == "" {
		config.Extensions = "{}"
	}
	return config
}

func (r PublishedRoute) InterfaceTypeValue() InterfaceType {
	return r.CompiledConfig().InterfaceType
}

func (r PublishedRoute) RequiresUpstreamIdempotency() bool {
	return r.InterfaceTypeValue() == InterfaceTypeIdempotentWrite || r.IsProviderManagedExecution()
}

func (r PublishedRoute) IsProviderManagedExecution() bool {
	return strings.EqualFold(r.ExecutionPolicy, string(ExecutionModeProviderManaged))
}

func (r PublishedRoute) ProviderManagedConfig() *ProviderManagedConfig {
	return r.CompiledConfig().ProviderManaged
}

func (r PublishedRoute) ProviderManagedStatusRequest(paymentID, requestDigest string) (string, string, bool) {
	config := r.ProviderManagedConfig()
	if config == nil || strings.TrimSpace(config.StatusTarget) == "" {
		return "", "", false
	}
	replacer := strings.NewReplacer(
		"{payment_id}", url.PathEscape(strings.TrimSpace(paymentID)),
		"{request_digest}", url.QueryEscape(strings.TrimSpace(requestDigest)),
	)
	method := strings.ToUpper(strings.TrimSpace(config.StatusMethod))
	if method == "" {
		method = "GET"
	}
	return method, replacer.Replace(config.StatusTarget), true
}

func (r PublishedRoute) HasProviderManagedStatusPlaceholder() bool {
	config := r.ProviderManagedConfig()
	if config == nil {
		return false
	}
	target := strings.TrimSpace(config.StatusTarget)
	return strings.Contains(target, "{payment_id}")
}

func (r PublishedRoute) ProviderManagedStatusMethod() string {
	config := r.ProviderManagedConfig()
	if config == nil {
		return ""
	}
	method := strings.ToUpper(strings.TrimSpace(config.StatusMethod))
	if method == "" {
		method = "GET"
	}
	return method
}
