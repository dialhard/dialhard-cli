package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// IsLoopbackHost reports whether host (without port) is localhost, 127.0.0.0/8, or ::1.
func IsLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(strings.Trim(host, "[]")))
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// ValidateBaseURL parses and validates an API/OAuth base URL.
// Non-loopback hosts must use https://; opaque URLs, userinfo, queries, and fragments are rejected.
func ValidateBaseURL(raw string) (string, error) {
	u, err := parseStrictHTTPURL(raw)
	if err != nil {
		return "", err
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("base URL must not include a query string or fragment")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// ValidateBrowserURL validates a URL before handing it to a desktop URL opener.
// Rejects opaque URLs, missing hosts, userinfo, control characters, whitespace, and non-loopback http://.
func ValidateBrowserURL(raw string) (string, error) {
	u, err := parseStrictHTTPURL(raw)
	if err != nil {
		return "", err
	}
	canonical := u.String()
	if strings.ContainsAny(canonical, " \t\r\n\"'`\\") {
		return "", errors.New("URL contains disallowed characters for browser launch")
	}
	return canonical, nil
}

// ValidateEndpointForOrigin validates an RFC 8414 OAuth endpoint against baseURL's origin and HTTPS policy.
func ValidateEndpointForOrigin(rawEndpoint, baseURL string) (string, error) {
	base, err := parseStrictHTTPURL(baseURL)
	if err != nil {
		return "", fmt.Errorf("invalid base URL: %w", err)
	}
	ep, err := parseStrictHTTPURL(rawEndpoint)
	if err != nil {
		return "", fmt.Errorf("invalid OAuth endpoint URL: %w", err)
	}
	if ep.Fragment != "" {
		return "", errors.New("OAuth endpoint URL must not include a fragment")
	}
	if !sameParsedOrigin(base, ep) {
		return "", fmt.Errorf("OAuth endpoint origin %s does not match base origin %s", formatOrigin(ep), formatOrigin(base))
	}
	return ep.String(), nil
}

// NormalizedOrigin returns a canonical scheme://host[:port] origin for comparison.
func NormalizedOrigin(raw string) (string, error) {
	u, err := parseStrictHTTPURL(raw)
	if err != nil {
		return "", err
	}
	return formatOrigin(u), nil
}

// SameOrigin reports whether two valid HTTP(S) URLs share the exact same scheme, host, and effective port.
func SameOrigin(a, b string) bool {
	ua, errA := parseStrictHTTPURL(a)
	ub, errB := parseStrictHTTPURL(b)
	if errA != nil || errB != nil {
		return false
	}
	return sameParsedOrigin(ua, ub)
}

func parseStrictHTTPURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("URL cannot be empty")
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return nil, errors.New("URL must not contain control characters")
		}
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return nil, fmt.Errorf("unsupported URL scheme %q (must be https)", u.Scheme)
	}
	if u.Opaque != "" {
		return nil, errors.New("opaque URLs are not allowed")
	}
	if u.User != nil {
		return nil, errors.New("URL must not contain userinfo")
	}
	host := u.Hostname()
	if host == "" {
		return nil, errors.New("URL must include a host")
	}
	if scheme == "http" && !IsLoopbackHost(host) {
		return nil, fmt.Errorf("plaintext http:// is only allowed for loopback hosts, not %q", host)
	}
	u.Scheme = scheme
	u.Host = canonicalHostPort(scheme, host, u.Port())
	return u, nil
}

func sameParsedOrigin(a, b *url.URL) bool {
	return formatOrigin(a) == formatOrigin(b)
}

func formatOrigin(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	return scheme + "://" + canonicalHostPort(scheme, u.Hostname(), u.Port())
}

func canonicalHostPort(scheme, hostname, port string) string {
	host := strings.ToLower(hostname)
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		return host + ":" + port
	}
	return host
}
