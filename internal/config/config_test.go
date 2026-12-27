package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestStoreSaveLoadClearPermissions(t *testing.T) {
	dir := t.TempDir()
	store := &Store{Path: filepath.Join(dir, "dialhard", "credentials.json")}

	// Missing file loads empty without error.
	empty, err := store.Load()
	if err != nil {
		t.Fatalf("Load missing file: %v", err)
	}
	if empty.AccessToken != "" {
		t.Fatalf("expected empty token, got %q", empty.AccessToken)
	}

	in := &Credentials{
		AuthKind:    AuthKindPAT,
		BaseURL:     "https://dialhard.com",
		AccessToken: "dh_mcp_secret_token_9876",
		Scope:       "account:read sessions:write",
	}
	if err := store.Save(in); err != nil {
		t.Fatalf("Save: %v", err)
	}

	if runtime.GOOS != "windows" {
		fi, err := os.Stat(store.Path)
		if err != nil {
			t.Fatalf("stat credentials: %v", err)
		}
		if mode := fi.Mode().Perm(); mode != 0o600 {
			t.Fatalf("expected mode 0600, got %o", mode)
		}
	}

	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load saved: %v", err)
	}
	if got.AccessToken != in.AccessToken || got.AuthKind != AuthKindPAT || got.Scope != in.Scope {
		t.Fatalf("loaded mismatch: %+v", got)
	}
	if got.UpdatedAt.IsZero() {
		t.Fatal("expected UpdatedAt to be populated")
	}

	if err := store.Clear(); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if err := store.Clear(); err != nil {
		t.Fatalf("second Clear should be idempotent: %v", err)
	}

	// Oversized credentials file must be rejected.
	big := make([]byte, maxCredentialsFileBytes+128)
	for i := range big {
		big[i] = ' '
	}
	if err := os.WriteFile(store.Path, big, 0o600); err != nil {
		t.Fatalf("write oversized credentials: %v", err)
	}
	if _, err := store.Load(); err == nil {
		t.Fatal("expected oversized credentials file to be rejected")
	}
}

func TestCredentialsIsExpired(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	pat := &Credentials{AuthKind: AuthKindPAT, ExpiresAt: now.Add(-time.Hour)}
	if pat.IsExpired(now) {
		t.Fatal("PAT should not expire via OAuth expiry check")
	}

	fresh := &Credentials{AuthKind: AuthKindOAuth, ExpiresAt: now.Add(5 * time.Minute)}
	if fresh.IsExpired(now) {
		t.Fatal("fresh OAuth token should not be expired")
	}

	soon := &Credentials{AuthKind: AuthKindOAuth, ExpiresAt: now.Add(20 * time.Second)}
	if !soon.IsExpired(now) {
		t.Fatal("OAuth token within 30s skew should count as expired")
	}
}

func TestTokenHint(t *testing.T) {
	if got := TokenHint("dh_mcp_1234567890abcd"); got != "dh_mcp_...****abcd" {
		t.Fatalf("unexpected PAT hint: %q", got)
	}
	if got := TokenHint("oauth_abcdef123456"); got != "oaut...****3456" {
		t.Fatalf("unexpected OAuth hint: %q", got)
	}
	if got := TokenHint("short"); got != "****" {
		t.Fatalf("unexpected short hint: %q", got)
	}
}

func TestURLValidationAndOriginBinding(t *testing.T) {
	validBase := []string{
		"https://dialhard.com",
		"https://dialhard.com/",
		"http://127.0.0.1:3000",
		"http://localhost:3000",
		"http://[::1]:3000",
	}
	for _, u := range validBase {
		if _, err := ValidateBaseURL(u); err != nil {
			t.Errorf("expected valid base URL %q, got %v", u, err)
		}
	}

	invalidBase := []string{
		"",
		"http://dialhard.com",
		"http://evil.example",
		"https:opaque.example",
		"https://",
		"https://user:pass@dialhard.com",
		"https://dialhard.com?foo=bar",
		"https://dialhard.com#frag",
		"javascript:alert(1)",
	}
	for _, u := range invalidBase {
		if _, err := ValidateBaseURL(u); err == nil {
			t.Errorf("expected invalid base URL %q to be rejected", u)
		}
	}

	if !SameOrigin("https://dialhard.com", "https://DIALHARD.COM:443/api") {
		t.Fatal("expected normalized same origin for default HTTPS port")
	}
	if got, err := ValidateBaseURL("https://DIALHARD.COM:443/"); err != nil || got != "https://dialhard.com" {
		t.Fatalf("expected canonical https://dialhard.com, got %q err=%v", got, err)
	}
	if got, err := ValidateBaseURL("http://LOCALHOST:80/"); err != nil || got != "http://localhost" {
		t.Fatalf("expected canonical http://localhost, got %q err=%v", got, err)
	}
	if SameOrigin("https://dialhard.com", "https://evil.dialhard.com") {
		t.Fatal("subdomain must not match origin")
	}
	if _, err := ValidateEndpointForOrigin("https://evil.example/oauth/token", "https://dialhard.com"); err == nil {
		t.Fatal("expected cross-origin OAuth endpoint to be rejected")
	}
	if _, err := ValidateEndpointForOrigin("https://dialhard.com/oauth/token", "https://dialhard.com"); err != nil {
		t.Fatalf("expected valid same-origin OAuth endpoint, got %v", err)
	}
	if _, err := ValidateBrowserURL("https:foo bar"); err == nil {
		t.Fatal("expected opaque URL rejected by ValidateBrowserURL")
	}
	if _, err := ValidateBrowserURL("https://dialhard.com/calls?phone_number=%2B81312345678"); err != nil {
		t.Fatalf("expected valid dialer URL accepted by ValidateBrowserURL, got %v", err)
	}
}
