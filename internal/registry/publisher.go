package registry

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

var ErrRouteNotFound = errors.New("published route not found")

type RouteIndex interface {
	Add(ctx context.Context, route PublishedRoute) error
	Remove(ctx context.Context, providerID, interfaceID string) error
	RemoveProvider(ctx context.Context, providerID string) error
	Match(ctx context.Context, method, path string) (PublishedRoute, error)
	GetByProviderInterface(ctx context.Context, providerID, interfaceID string) (PublishedRoute, error)
	ListByProvider(ctx context.Context, providerID string) ([]PublishedRoute, error)
}

// Publisher validates manifests and compiles them into published routes.
type Publisher struct {
	validator *Validator
	index     RouteIndex
}

func NewPublisher(validator *Validator, index RouteIndex) *Publisher {
	return &Publisher{
		validator: validator,
		index:     index,
	}
}

func (p *Publisher) Publish(ctx context.Context, provider Provider, manifest PaidInterfaceManifest) (PublishedRoute, error) {
	route, err := p.Compile(ctx, provider, manifest)
	if err != nil {
		return PublishedRoute{}, err
	}
	if p.index != nil {
		if err := p.index.Add(ctx, route); err != nil {
			return PublishedRoute{}, err
		}
	}
	return route, nil
}

func (p *Publisher) Compile(ctx context.Context, provider Provider, manifest PaidInterfaceManifest) (PublishedRoute, error) {
	_ = ctx
	if p.validator == nil {
		return PublishedRoute{}, fmt.Errorf("validator is required")
	}
	if err := p.validator.ValidatePhase1(provider, manifest); err != nil {
		return PublishedRoute{}, err
	}

	route := PublishedRoute{
		RouteID:         fmt.Sprintf("%s:%s:%s", provider.ProviderID, manifest.InterfaceID, manifest.Version),
		ProviderID:      provider.ProviderID,
		InterfaceID:     manifest.InterfaceID,
		Version:         manifest.Version,
		Method:          strings.ToUpper(manifest.PublicMethod),
		PathPattern:     manifest.PublicPath,
		RouteConfig:     buildRouteConfig(manifest),
		AdapterType:     "http_proxy",
		ExecutionPolicy: string(manifest.ExecutionMode),
		Price:           manifest.Price,
		Network:         manifest.Network,
		Asset:           manifest.Asset,
		PayTo:           manifest.PayTo,
		UpstreamTarget:  manifest.UpstreamTarget,
		TimeoutMS:       manifest.TimeoutMS,
		CompiledAt:      time.Now().UTC(),
	}
	return route, nil
}

// InMemoryRouteIndex is a dev-only matcher used before the MySQL-backed registry is implemented.
type InMemoryRouteIndex struct {
	mu     sync.RWMutex
	routes map[string]PublishedRoute
}

func NewInMemoryRouteIndex() *InMemoryRouteIndex {
	return &InMemoryRouteIndex{
		routes: make(map[string]PublishedRoute),
	}
}

func (i *InMemoryRouteIndex) Add(ctx context.Context, route PublishedRoute) error {
	_ = ctx
	i.mu.Lock()
	defer i.mu.Unlock()
	i.routes[routeKey(route.Method, route.PathPattern)] = route
	return nil
}

func (i *InMemoryRouteIndex) Remove(ctx context.Context, providerID, interfaceID string) error {
	_ = ctx
	i.mu.Lock()
	defer i.mu.Unlock()

	removed := false
	for key, route := range i.routes {
		if route.ProviderID == providerID && route.InterfaceID == interfaceID {
			delete(i.routes, key)
			removed = true
		}
	}
	if !removed {
		return ErrRouteNotFound
	}
	return nil
}

func (i *InMemoryRouteIndex) RemoveProvider(ctx context.Context, providerID string) error {
	_ = ctx
	i.mu.Lock()
	defer i.mu.Unlock()

	removed := false
	for key, route := range i.routes {
		if route.ProviderID == providerID {
			delete(i.routes, key)
			removed = true
		}
	}
	if !removed {
		return ErrRouteNotFound
	}
	return nil
}

func (i *InMemoryRouteIndex) Match(ctx context.Context, method, path string) (PublishedRoute, error) {
	_ = ctx
	i.mu.RLock()
	defer i.mu.RUnlock()

	route, ok := i.routes[routeKey(method, path)]
	if !ok {
		return PublishedRoute{}, ErrRouteNotFound
	}
	return route, nil
}

func (i *InMemoryRouteIndex) GetByProviderInterface(ctx context.Context, providerID, interfaceID string) (PublishedRoute, error) {
	_ = ctx
	i.mu.RLock()
	defer i.mu.RUnlock()

	for _, route := range i.routes {
		if route.ProviderID == providerID && route.InterfaceID == interfaceID {
			return route, nil
		}
	}
	return PublishedRoute{}, ErrRouteNotFound
}

func (i *InMemoryRouteIndex) ListByProvider(ctx context.Context, providerID string) ([]PublishedRoute, error) {
	_ = ctx
	i.mu.RLock()
	defer i.mu.RUnlock()

	items := make([]PublishedRoute, 0)
	for _, route := range i.routes {
		if route.ProviderID == providerID {
			items = append(items, route)
		}
	}
	slices.SortFunc(items, func(a, b PublishedRoute) int {
		if a.CompiledAt.Equal(b.CompiledAt) {
			return strings.Compare(a.RouteID, b.RouteID)
		}
		if a.CompiledAt.After(b.CompiledAt) {
			return -1
		}
		return 1
	})
	return items, nil
}

func routeKey(method, path string) string {
	return strings.ToUpper(strings.TrimSpace(method)) + ":" + strings.TrimSpace(path)
}
