package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	var revokedToken string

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
				revokedToken = r.Form.Get("token")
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
	if revokedToken != "oa_access_2" {
		t.Fatalf("expected revoked token oa_access_2, got %q", revokedToken)
	}
}
