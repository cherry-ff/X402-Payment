package registry

import "testing"

func TestValidatePhase1AcceptsValidManifest(t *testing.T) {
	validator := NewValidator("eip155:84532")
	provider := Provider{
		ProviderID:            "prov_1",
		DefaultPayTo:          "0x1111111111111111111111111111111111111111",
		AllowedPayToAddresses: []string{"0x1111111111111111111111111111111111111111", "0x2222222222222222222222222222222222222222"},
		PayoutMode:            PayoutModeDirect,
	}
	manifest := PaidInterfaceManifest{
		InterfaceID:               "weather.v1.current",
		PublicMethod:              "GET",
		PublicPath:                "/relay/providers/weather/v1/current",
		UpstreamTarget:            "https://api.example.com/weather",
		Network:                   "eip155:84532",
		Asset:                     "0x036CbD53842c5426634e7929541eC2318f3dCF7e",
		PayTo:                     "0x1111111111111111111111111111111111111111",
		InterfaceType:             InterfaceTypeReadOnly,
		ExecutionMode:             ExecutionModeProxyAfterVerify,
		AuthMode:                  AuthModeNone,
		PaymentIdentifierRequired: true,
	}

	if err := validator.ValidatePhase1(provider, manifest); err != nil {
		t.Fatalf("expected manifest to be valid, got %v", err)
	}
}

func TestValidatePhase1AcceptsIdempotentWriteManifest(t *testing.T) {
	validator := NewValidator("eip155:84532")
	provider := Provider{
		ProviderID:            "prov_1",
		DefaultPayTo:          "0x1111111111111111111111111111111111111111",
		AllowedPayToAddresses: []string{"0x1111111111111111111111111111111111111111"},
		PayoutMode:            PayoutModeDirect,
	}
	manifest := PaidInterfaceManifest{
		InterfaceID:               "checkout.v1.create",
		PublicMethod:              "POST",
		PublicPath:                "/relay/providers/checkout/v1/create",
		UpstreamTarget:            "https://api.example.com/checkout",
		Network:                   "eip155:84532",
		Asset:                     "0x036CbD53842c5426634e7929541eC2318f3dCF7e",
		PayTo:                     "0x1111111111111111111111111111111111111111",
		InterfaceType:             InterfaceTypeIdempotentWrite,
		ExecutionMode:             ExecutionModeProxyAfterVerify,
		AuthMode:                  AuthModeNone,
		PaymentIdentifierRequired: true,
	}

	if err := validator.ValidatePhase1(provider, manifest); err != nil {
		t.Fatalf("expected idempotent_write manifest to be valid, got %v", err)
	}
}

func TestValidatePhase1AcceptsEffectfulWriteProviderManagedManifest(t *testing.T) {
	validator := NewValidator("eip155:84532")
	provider := Provider{
		ProviderID:            "prov_1",
		DefaultPayTo:          "0x1111111111111111111111111111111111111111",
		AllowedPayToAddresses: []string{"0x1111111111111111111111111111111111111111"},
		PayoutMode:            PayoutModeDirect,
	}
	manifest := PaidInterfaceManifest{
		InterfaceID:               "checkout.v1.charge",
		PublicMethod:              "POST",
		PublicPath:                "/relay/providers/checkout/v1/charge",
		UpstreamTarget:            "https://api.example.com/charge",
		Network:                   "eip155:84532",
		Asset:                     "0x036CbD53842c5426634e7929541eC2318f3dCF7e",
		PayTo:                     "0x1111111111111111111111111111111111111111",
		InterfaceType:             InterfaceTypeEffectfulWrite,
		ExecutionMode:             ExecutionModeProviderManaged,
		AuthMode:                  AuthModeNone,
		PaymentIdentifierRequired: true,
		Extensions:                `{"provider_managed":{"status_target":"https://api.example.com/charge/status/{payment_id}","status_method":"GET"}}`,
	}

	if err := validator.ValidatePhase1(provider, manifest); err != nil {
		t.Fatalf("expected effectful provider_managed manifest to be valid, got %v", err)
	}
}

func TestValidatePhase1RejectsProviderManagedWithoutPaymentIDPlaceholder(t *testing.T) {
	validator := NewValidator("eip155:84532")
	provider := Provider{
		ProviderID:            "prov_1",
		DefaultPayTo:          "0x1111111111111111111111111111111111111111",
		AllowedPayToAddresses: []string{"0x1111111111111111111111111111111111111111"},
		PayoutMode:            PayoutModeDirect,
	}
	manifest := PaidInterfaceManifest{
		InterfaceID:               "checkout.v1.charge",
		PublicMethod:              "POST",
		PublicPath:                "/relay/providers/checkout/v1/charge",
		UpstreamTarget:            "https://api.example.com/charge",
		Network:                   "eip155:84532",
		Asset:                     "0x036CbD53842c5426634e7929541eC2318f3dCF7e",
		PayTo:                     "0x1111111111111111111111111111111111111111",
		InterfaceType:             InterfaceTypeEffectfulWrite,
		ExecutionMode:             ExecutionModeProviderManaged,
		AuthMode:                  AuthModeNone,
		PaymentIdentifierRequired: true,
		Extensions:                `{"provider_managed":{"status_target":"https://api.example.com/charge/status","status_method":"GET"}}`,
	}

	err := validator.ValidatePhase1(provider, manifest)
	if err != ErrProviderManagedPlaceholder {
		t.Fatalf("expected ErrProviderManagedPlaceholder, got %v", err)
	}
}

func TestValidatePhase1RejectsProviderManagedNonGETStatusMethod(t *testing.T) {
	validator := NewValidator("eip155:84532")
	provider := Provider{
		ProviderID:            "prov_1",
		DefaultPayTo:          "0x1111111111111111111111111111111111111111",
		AllowedPayToAddresses: []string{"0x1111111111111111111111111111111111111111"},
		PayoutMode:            PayoutModeDirect,
	}
	manifest := PaidInterfaceManifest{
		InterfaceID:               "checkout.v1.charge",
		PublicMethod:              "POST",
		PublicPath:                "/relay/providers/checkout/v1/charge",
		UpstreamTarget:            "https://api.example.com/charge",
		Network:                   "eip155:84532",
		Asset:                     "0x036CbD53842c5426634e7929541eC2318f3dCF7e",
		PayTo:                     "0x1111111111111111111111111111111111111111",
		InterfaceType:             InterfaceTypeEffectfulWrite,
		ExecutionMode:             ExecutionModeProviderManaged,
		AuthMode:                  AuthModeNone,
		PaymentIdentifierRequired: true,
		Extensions:                `{"provider_managed":{"status_target":"https://api.example.com/charge/status/{payment_id}","status_method":"POST"}}`,
	}

	err := validator.ValidatePhase1(provider, manifest)
	if err != ErrProviderManagedMethod {
		t.Fatalf("expected ErrProviderManagedMethod, got %v", err)
	}
}

func TestValidatePhase1RejectsEffectfulWriteManifest(t *testing.T) {
	validator := NewValidator("eip155:84532")
	provider := Provider{
		ProviderID:            "prov_1",
		DefaultPayTo:          "0x1111111111111111111111111111111111111111",
		AllowedPayToAddresses: []string{"0x1111111111111111111111111111111111111111"},
		PayoutMode:            PayoutModeDirect,
	}
	manifest := PaidInterfaceManifest{
		InterfaceID:               "checkout.v1.capture",
		PublicMethod:              "POST",
		PublicPath:                "/relay/providers/checkout/v1/capture",
		UpstreamTarget:            "https://api.example.com/capture",
		Network:                   "eip155:84532",
		Asset:                     "0x036CbD53842c5426634e7929541eC2318f3dCF7e",
		PayTo:                     "0x1111111111111111111111111111111111111111",
		InterfaceType:             InterfaceTypeEffectfulWrite,
		ExecutionMode:             ExecutionModeProxyAfterVerify,
		AuthMode:                  AuthModeNone,
		PaymentIdentifierRequired: true,
	}

	err := validator.ValidatePhase1(provider, manifest)
	if err != ErrUnsupportedInterfaceType {
		t.Fatalf("expected ErrUnsupportedInterfaceType, got %v", err)
	}
}

func TestValidatePhase1RejectsPayToOutsideWhitelist(t *testing.T) {
	validator := NewValidator("eip155:84532")
	provider := Provider{
		ProviderID:            "prov_1",
		DefaultPayTo:          "0x1111111111111111111111111111111111111111",
		AllowedPayToAddresses: []string{"0x1111111111111111111111111111111111111111"},
		PayoutMode:            PayoutModeDirect,
	}
	manifest := PaidInterfaceManifest{
		InterfaceID:               "weather.v1.current",
		PublicMethod:              "GET",
		PublicPath:                "/relay/providers/weather/v1/current",
		UpstreamTarget:            "https://api.example.com/weather",
		Network:                   "eip155:84532",
		Asset:                     "0x036CbD53842c5426634e7929541eC2318f3dCF7e",
		PayTo:                     "0x2222222222222222222222222222222222222222",
		InterfaceType:             InterfaceTypeReadOnly,
		ExecutionMode:             ExecutionModeProxyAfterVerify,
		AuthMode:                  AuthModeNone,
		PaymentIdentifierRequired: true,
	}

	err := validator.ValidatePhase1(provider, manifest)
	if err != ErrPayToNotAllowed {
		t.Fatalf("expected ErrPayToNotAllowed, got %v", err)
	}
}

func TestValidatePhase1RejectsReservedRelayPaymentsPath(t *testing.T) {
	validator := NewValidator("eip155:84532")
	provider := Provider{
		ProviderID:            "prov_1",
		DefaultPayTo:          "0x1111111111111111111111111111111111111111",
		AllowedPayToAddresses: []string{"0x1111111111111111111111111111111111111111"},
		PayoutMode:            PayoutModeDirect,
	}
	manifest := PaidInterfaceManifest{
		InterfaceID:               "weather.v1.current",
		PublicMethod:              "GET",
		PublicPath:                "/relay/payments/result-shadow",
		UpstreamTarget:            "https://api.example.com/weather",
		Network:                   "eip155:84532",
		Asset:                     "0x036CbD53842c5426634e7929541eC2318f3dCF7e",
		PayTo:                     "0x1111111111111111111111111111111111111111",
		InterfaceType:             InterfaceTypeReadOnly,
		ExecutionMode:             ExecutionModeProxyAfterVerify,
		AuthMode:                  AuthModeNone,
		PaymentIdentifierRequired: true,
	}

	err := validator.ValidatePhase1(provider, manifest)
	if err != ErrReservedRelayPath {
		t.Fatalf("expected ErrReservedRelayPath, got %v", err)
	}
}

func TestPublisherPublishAddsRouteToIndex(t *testing.T) {
	validator := NewValidator("eip155:84532")
	index := NewInMemoryRouteIndex()
	publisher := NewPublisher(validator, index)

	provider := Provider{
		ProviderID:            "prov_1",
		DefaultPayTo:          "0x1111111111111111111111111111111111111111",
		AllowedPayToAddresses: []string{"0x1111111111111111111111111111111111111111"},
		PayoutMode:            PayoutModeDirect,
	}
	manifest := PaidInterfaceManifest{
		InterfaceID:               "weather.v1.current",
		Version:                   "v1",
		PublicMethod:              "GET",
		PublicPath:                "/relay/providers/weather/v1/current",
		UpstreamTarget:            "https://api.example.com/weather",
		Network:                   "eip155:84532",
		Asset:                     "0x036CbD53842c5426634e7929541eC2318f3dCF7e",
		PayTo:                     "0x1111111111111111111111111111111111111111",
		InterfaceType:             InterfaceTypeReadOnly,
		ExecutionMode:             ExecutionModeProxyAfterVerify,
		AuthMode:                  AuthModeNone,
		PaymentIdentifierRequired: true,
	}

	route, err := publisher.Publish(t.Context(), provider, manifest)
	if err != nil {
		t.Fatalf("publish failed: %v", err)
	}

	matched, err := index.Match(t.Context(), "GET", "/relay/providers/weather/v1/current")
	if err != nil {
		t.Fatalf("expected route to be indexed, got %v", err)
	}
	if matched.RouteID != route.RouteID {
		t.Fatalf("expected matched route %q, got %q", route.RouteID, matched.RouteID)
	}
}
