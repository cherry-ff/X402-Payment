package provider

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

// HTTPClient mirrors the standard library Do method for upstream requests.
type HTTPClient interface {
	Do(req *http.Request) (*http.Response, error)
}

type ipResolver interface {
	LookupIP(ctx context.Context, network, host string) ([]net.IP, error)
}

func defaultHTTPClient(cfg Config) HTTPClient {
	resolver := net.DefaultResolver
	dialer := &net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialAddr, err := resolveDialAddr(ctx, resolver, cfg, addr)
		if err != nil {
			return nil, err
		}
		return dialer.DialContext(ctx, network, dialAddr)
	}

	return &http.Client{
		Timeout:   15 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func resolveDialAddr(ctx context.Context, resolver ipResolver, cfg Config, addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return "", fmt.Errorf("%w: missing dial host", ErrUpstreamRejected)
	}

	if strings.EqualFold(host, "localhost") {
		if !cfg.AllowPrivateUpstreams {
			return "", fmt.Errorf("%w: localhost is not allowed", ErrUpstreamRejected)
		}
		return net.JoinHostPort(host, port), nil
	}

	if ip := net.ParseIP(host); ip != nil {
		if !cfg.AllowPrivateUpstreams && isPrivateOrLocalIP(ip) {
			return "", fmt.Errorf("%w: private or local IP %s is not allowed", ErrUpstreamRejected, ip.String())
		}
		return net.JoinHostPort(ip.String(), port), nil
	}

	ips, err := resolver.LookupIP(ctx, "ip", host)
	if err != nil {
		return "", fmt.Errorf("%w: dns lookup failed for %q: %v", ErrUpstreamRejected, host, err)
	}
	for _, ip := range ips {
		if !cfg.AllowPrivateUpstreams && isPrivateOrLocalIP(ip) {
			return "", fmt.Errorf("%w: resolved IP %s is not allowed", ErrUpstreamRejected, ip.String())
		}
	}
	if len(ips) == 0 {
		return "", fmt.Errorf("%w: dns lookup returned no addresses for %q", ErrUpstreamRejected, host)
	}
	return net.JoinHostPort(ips[0].String(), port), nil
}
