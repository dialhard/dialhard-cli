package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dialhard/dialhard-cli/internal/config"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestOAuthDiscoverRegisterPKCERefreshAndRevoke(t *testing.T) {
	verifier, challenge, err := GeneratePKCE()
	if err != nil {
		t.Fatalf("GeneratePKCE: %v", err)
	}
	revoked := map[string]string{}

	base := "https://dialhard.test"
	oauthClient := NewOAuthClient(base)
	oauthClient.HTTPClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			switch r.URL.Path {
			case "/.well-known/oauth-authorization-server":
				_ = json.NewEncoder(rec).Encode(ServerMetadata{
					Issuer:                base,
					AuthorizationEndpoint: base + "/oauth/authorize",
					TokenEndpoint:         base + "/oauth/token",
					RegistrationEndpoint:  base + "/oauth/register",
					RevocationEndpoint:    base + "/oauth/revoke",
					ScopesSupported:       []string{"account:read", "sessions:write"},
				})
			case "/oauth/register":
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				if body["token_endpoint_auth_method"] != "none" {
					rec.WriteHeader(http.StatusBadRequest)
					return rec.Result(), nil
				}
				rec.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(rec).Encode(map[string]any{
					"client_id": "cli_client_123",
					"scope":     body["scope"],
				})
			case "/oauth/token":
				_ = r.ParseForm()
				switch r.Form.Get("grant_type") {
				case "authorization_code":
					sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
					gotChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
					if gotChallenge != challenge {
						rec.WriteHeader(http.StatusBadRequest)
						_ = json.NewEncoder(rec).Encode(map[string]string{"error": "invalid_grant"})
						return rec.Result(), nil
					}
					_ = json.NewEncoder(rec).Encode(map[string]any{
						"access_token":  "oa_access_1",
						"refresh_token": "oa_refresh_1",
						"token_type":    "Bearer",
						"expires_in":    3600,
						"scope":         "account:read sessions:write",
					})
				case "refresh_token":
					if r.Form.Get("refresh_token") != "oa_refresh_1" {
						rec.WriteHeader(http.StatusBadRequest)
						return rec.Result(), nil
					}
					_ = json.NewEncoder(rec).Encode(map[string]any{
						"access_token":  "oa_access_2",
						"refresh_token": "oa_refresh_2",
						"token_type":    "Bearer",
						"expires_in":    3600,
						"scope":         "account:read sessions:write",
					})
				}
			case "/oauth/revoke":
				_ = r.ParseForm()
				revoked[r.Form.Get("token_type_hint")] = r.Form.Get("token")
				rec.WriteHeader(http.StatusOK)
			default:
				rec.WriteHeader(http.StatusNotFound)
			}
			return rec.Result(), nil
		}),
	}

	ctx := context.Background()
	meta, err := oauthClient.Discover(ctx)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}

	// Discover should accept equivalent uppercase host / explicit default port :443.
	upperClient := NewOAuthClient("https://DIALHARD.TEST:443/")
	upperClient.HTTPClient = oauthClient.HTTPClient
	if _, err := upperClient.Discover(ctx); err != nil {
		t.Fatalf("Discover with uppercase host and :443 failed: %v", err)
	}
	clientID, scope, err := oauthClient.registerClient(ctx, meta.RegistrationEndpoint, "http://127.0.0.1:43210/callback", "account:read sessions:write")
	if err != nil || clientID != "cli_client_123" || scope != "account:read sessions:write" {
		t.Fatalf("registerClient failed: id=%q scope=%q err=%v", clientID, scope, err)
	}

	authURL, err := buildAuthorizeURL(meta.AuthorizationEndpoint, clientID, "http://127.0.0.1:43210/callback", scope, "state123", challenge)
	if err != nil {
		t.Fatalf("buildAuthorizeURL: %v", err)
	}
	parsed, _ := url.Parse(authURL)
	if parsed.Query().Get("code_challenge_method") != "S256" || parsed.Query().Get("state") != "state123" {
		t.Fatalf("unexpected authorize URL: %s", authURL)
	}

	tok, err := oauthClient.exchangeToken(ctx, meta.TokenEndpoint, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {"auth_code_xyz"},
		"redirect_uri":  {"http://127.0.0.1:43210/callback"},
		"code_verifier": {verifier},
	})
	if err != nil || tok.AccessToken != "oa_access_1" {
		t.Fatalf("exchangeToken failed: tok=%+v err=%v", tok, err)
	}

	creds := &config.Credentials{
		AuthKind:           config.AuthKindOAuth,
		BaseURL:            base,
		AccessToken:        tok.AccessToken,
		RefreshToken:       tok.RefreshToken,
		ClientID:           clientID,
		TokenEndpoint:      meta.TokenEndpoint,
		RevocationEndpoint: meta.RevocationEndpoint,
	}

	refreshed, err := oauthClient.Refresh(ctx, creds)
	if err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}
	if refreshed.AccessToken != "oa_access_2" || refreshed.RefreshToken != "oa_refresh_2" {
		t.Fatalf("unexpected refreshed creds: %+v", refreshed)
	}

	if err := oauthClient.Revoke(ctx, refreshed); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if revoked["refresh_token"] != "oa_refresh_2" || revoked["access_token"] != "oa_access_2" {
		t.Fatalf("expected both refresh_token and access_token revoked, got %+v", revoked)
	}
}

func TestOAuthSecurityHardening(t *testing.T) {
	base := "https://dialhard.test"
	ctx := context.Background()

	// 1. Discover rejects issuer mismatch and cross-origin endpoints
	badMetas := []ServerMetadata{
		{
			Issuer:                "https://evil.example",
			AuthorizationEndpoint: base + "/oauth/authorize",
			TokenEndpoint:         base + "/oauth/token",
			RegistrationEndpoint:  base + "/oauth/register",
		},
		{
			Issuer:                base,
			AuthorizationEndpoint: base + "/oauth/authorize",
			TokenEndpoint:         "https://evil.example/oauth/token",
			RegistrationEndpoint:  base + "/oauth/register",
		},
		{
			Issuer:                base,
			AuthorizationEndpoint: "http://dialhard.test/oauth/authorize",
			TokenEndpoint:         base + "/oauth/token",
			RegistrationEndpoint:  base + "/oauth/register",
		},
	}
	for i, bad := range badMetas {
		oc := NewOAuthClient(base)
		oc.HTTPClient = &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				rec := httptest.NewRecorder()
				_ = json.NewEncoder(rec).Encode(bad)
				return rec.Result(), nil
			}),
		}
		if _, err := oc.Discover(ctx); err == nil {
			t.Fatalf("case %d: expected Discover to reject invalid metadata %+v", i, bad)
		}
	}

	// 2. OAuth HTTP client does not follow 307 redirects
	var hops atomic.Int32
	redirClient := NewOAuthClient(base)
	redirClient.HTTPClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			hops.Add(1)
			rec := httptest.NewRecorder()
			rec.Header().Set("Location", "https://attacker.example/steal")
			rec.WriteHeader(http.StatusTemporaryRedirect)
			return rec.Result(), nil
		}),
	}
	if _, err := redirClient.exchangeToken(ctx, base+"/oauth/token", url.Values{"grant_type": {"refresh_token"}}); err == nil {
		t.Fatal("expected 307 redirect on token endpoint to fail")
	}
	if hops.Load() != 1 {
		t.Fatalf("expected 1 hop without following redirect, got %d", hops.Load())
	}

	// 3. Revoke checks HTTP status AND revokes refresh token even when AccessToken is empty
	var revokedOnlyRefresh string
	revClient := NewOAuthClient(base)
	revClient.HTTPClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			_ = r.ParseForm()
			rec := httptest.NewRecorder()
			if r.Form.Get("token") == "fail_tok" {
				rec.WriteHeader(http.StatusInternalServerError)
				return rec.Result(), nil
			}
			revokedOnlyRefresh = r.Form.Get("token")
			rec.WriteHeader(http.StatusOK)
			return rec.Result(), nil
		}),
	}
	if err := revClient.Revoke(ctx, &config.Credentials{
		AuthKind:           config.AuthKindOAuth,
		BaseURL:            base,
		RefreshToken:       "only_refresh_tok",
		RevocationEndpoint: base + "/oauth/revoke",
	}); err != nil || revokedOnlyRefresh != "only_refresh_tok" {
		t.Fatalf("expected refresh-only revocation to succeed, err=%v got=%q", err, revokedOnlyRefresh)
	}
	if err := revClient.Revoke(ctx, &config.Credentials{
		AuthKind:           config.AuthKindOAuth,
		BaseURL:            base,
		AccessToken:        "fail_tok",
		RevocationEndpoint: base + "/oauth/revoke",
	}); err == nil {
		t.Fatal("expected HTTP 500 on revocation endpoint to return an error")
	}

	// 4. Loopback /callback ignores unauthenticated/invalid requests and validates state before error
	resultCh := make(chan callbackResult, 1)
	h := callbackHandler("secret-state-123", resultCh)

	// Unauthenticated error without state must NOT abort login
	rec1 := httptest.NewRecorder()
	h(rec1, httptest.NewRequest(http.MethodGet, "/callback?error=access_denied&error_description=%1B%5B31mhijack", nil))
	if rec1.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on missing state, got %d", rec1.Code)
	}
	select {
	case res := <-resultCh:
		t.Fatalf("invalid request must not write to resultCh: %+v", res)
	default:
	}

	// POST method must be ignored with 405
	rec2 := httptest.NewRecorder()
	h(rec2, httptest.NewRequest(http.MethodPost, "/callback?state=secret-state-123&code=abc", nil))
	if rec2.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 on POST, got %d", rec2.Code)
	}
	select {
	case res := <-resultCh:
		t.Fatalf("POST must not write to resultCh: %+v", res)
	default:
	}

	// Valid state + code succeeds even after prior attack probes
	rec3 := httptest.NewRecorder()
	h(rec3, httptest.NewRequest(http.MethodGet, "/callback?state=secret-state-123&code=good_code", nil))
	if rec3.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid callback, got %d", rec3.Code)
	}
	res := <-resultCh
	if res.err != nil || res.code != "good_code" {
		t.Fatalf("expected good_code, got %+v", res)
	}

	// Valid state + error strips control characters
	errCh := make(chan callbackResult, 1)
	hErr := callbackHandler("st2", errCh)
	rec4 := httptest.NewRecorder()
	hErr(rec4, httptest.NewRequest(http.MethodGet, "/callback?state=st2&error=denied&error_description=bad%1b%5b31m", nil))
	errRes := <-errCh
	if errRes.err == nil || strings.Contains(errRes.err.Error(), "\x1b") {
		t.Fatalf("expected sanitized error without ESC, got %v", errRes.err)
	}

	// 5. OpenBrowser rejects opaque, hostless, and plaintext non-loopback URLs
	for _, badURL := range []string{"https:opaque", "https://", "http://dialhard.com/calls", "https://u:p@dialhard.com"} {
		if err := OpenBrowser(badURL); err == nil {
			t.Errorf("expected OpenBrowser(%q) to fail", badURL)
		}
	}
}
