package provider

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/captain/x402-payment/internal/registry"
)

var ErrNotImplemented = errors.New("provider adapter is not implemented yet")
var ErrUpstreamRejected = errors.New("upstream target rejected by provider security policy")

type Request struct {
	Method  string
	URL     string
	Headers http.Header
	Body    []byte
}

type Response struct {
	StatusCode int
	Headers    http.Header
	Body       []byte
}

type Config struct {
	AllowPrivateUpstreams bool
	AllowHTTPUpstreams    bool
}

// Adapter owns provider-specific outbound request logic.
type Adapter struct {
	client HTTPClient
	cfg    Config
}

func NewAdapter(client HTTPClient, cfg Config) *Adapter {
	if client == nil {
		client = defaultHTTPClient(cfg)
	}
	return &Adapter{client: client, cfg: cfg}
}

func (a *Adapter) Invoke(ctx context.Context, route registry.PublishedRoute, req Request) (Response, error) {
	target := strings.TrimSpace(route.UpstreamTarget)
	if strings.TrimSpace(req.URL) != "" {
		target = strings.TrimSpace(req.URL)
	}

	parsed, err := url.Parse(target)
	if err != nil {
		return Response{}, fmt.Errorf("parse upstream target: %w", err)
	}
	if err := a.validateUpstreamURL(parsed); err != nil {
		return Response{}, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, req.Method, parsed.String(), bytes.NewReader(req.Body))
	if err != nil {
		return Response{}, fmt.Errorf("build upstream request: %w", err)
	}
	httpReq.Header = filterRequestHeaders(req.Headers)

	resp, err := a.client.Do(httpReq)
	if err != nil {
		return Response{}, fmt.Errorf("call upstream: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return Response{}, fmt.Errorf("read upstream response: %w", err)
	}

	return Response{
		StatusCode: resp.StatusCode,
		Headers:    filterResponseHeaders(resp.Header),
		Body:       body,
	}, nil
}

func (a *Adapter) validateUpstreamURL(target *url.URL) error {
	if target == nil {
		return fmt.Errorf("%w: missing target", ErrUpstreamRejected)
	}
	if target.Scheme != "https" {
		if !(a.cfg.AllowHTTPUpstreams && target.Scheme == "http") {
			return fmt.Errorf("%w: scheme %q is not allowed", ErrUpstreamRejected, target.Scheme)
		}
	}
	host := strings.TrimSpace(target.Hostname())
	if host == "" {
		return fmt.Errorf("%w: host is required", ErrUpstreamRejected)
	}
	if strings.EqualFold(host, "localhost") {
		if !a.cfg.AllowPrivateUpstreams {
			return fmt.Errorf("%w: localhost is not allowed", ErrUpstreamRejected)
		}
		return nil
	}

	if ip := net.ParseIP(host); ip != nil {
		if !a.cfg.AllowPrivateUpstreams && isPrivateOrLocalIP(ip) {
			return fmt.Errorf("%w: private or local IP %s is not allowed", ErrUpstreamRejected, ip.String())
		}
		return nil
	}
	return nil
}

func isPrivateOrLocalIP(ip net.IP) bool {
	return ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified()
}

func filterRequestHeaders(src http.Header) http.Header {
	dst := make(http.Header)
	for key, values := range src {
		canonical := http.CanonicalHeaderKey(key)
		if shouldDropRequestHeader(canonical) {
			continue
		}
		for _, value := range values {
			dst.Add(canonical, value)
		}
	}
	return dst
}

func filterResponseHeaders(src http.Header) http.Header {
	dst := make(http.Header)
	for key, values := range src {
		canonical := http.CanonicalHeaderKey(key)
		if shouldDropResponseHeader(canonical) {
			continue
		}
		for _, value := range values {
			dst.Add(canonical, value)
		}
	}
	return dst
}

func shouldDropRequestHeader(key string) bool {
	switch key {
	case "Connection", "Keep-Alive", "Transfer-Encoding", "Te", "Trailers", "Upgrade",
		"Proxy-Authorization", "Proxy-Authenticate", "Authorization", "Payment-Signature",
		"Host", "Content-Length":
		return true
	default:
		return false
	}
}

func shouldDropResponseHeader(key string) bool {
	switch key {
	case "Connection", "Keep-Alive", "Transfer-Encoding", "Te", "Trailers", "Upgrade",
		"Proxy-Authorization", "Proxy-Authenticate", "Server", "X-Powered-By",
		"Payment-Required", "Payment-Response", "Payment-Signature":
		return true
	default:
		return false
	}
}
