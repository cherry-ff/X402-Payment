package provider

import (
	"context"
	"net"
	"testing"
)

type fakeResolver struct {
	ips []net.IP
	err error
}

func (r fakeResolver) LookupIP(_ context.Context, _, _ string) ([]net.IP, error) {
	return r.ips, r.err
}

func TestResolveDialAddrRejectsPrivateResolvedAddress(t *testing.T) {
	_, err := resolveDialAddr(t.Context(), fakeResolver{
		ips: []net.IP{net.ParseIP("127.0.0.1")},
	}, Config{}, "api.example.com:443")
	if err == nil {
		t.Fatal("expected private resolved address to be rejected")
	}
}

func TestResolveDialAddrUsesResolvedPublicAddress(t *testing.T) {
	addr, err := resolveDialAddr(t.Context(), fakeResolver{
		ips: []net.IP{net.ParseIP("93.184.216.34")},
	}, Config{}, "api.example.com:443")
	if err != nil {
		t.Fatalf("resolveDialAddr: %v", err)
	}
	if addr != "93.184.216.34:443" {
		t.Fatalf("expected public resolved address, got %q", addr)
	}
}

func TestResolveDialAddrAllowsLocalhostInDevMode(t *testing.T) {
	addr, err := resolveDialAddr(t.Context(), fakeResolver{}, Config{
		AllowPrivateUpstreams: true,
	}, "localhost:8082")
	if err != nil {
		t.Fatalf("resolveDialAddr: %v", err)
	}
	if addr != "localhost:8082" {
		t.Fatalf("expected localhost dial target, got %q", addr)
	}
}
