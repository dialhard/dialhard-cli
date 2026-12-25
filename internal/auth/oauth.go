package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/dialhard/dialhard-cli/internal/config"
	"github.com/dialhard/dialhard-cli/internal/version"
)

// ServerMetadata reflects RFC 8414 /.well-known/oauth-authorization-server on dialhard.com.
type ServerMetadata struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	RegistrationEndpoint  string   `json:"registration_endpoint"`
	RevocationEndpoint    string   `json:"revocation_endpoint"`
	ScopesSupported       []string `json:"scopes_supported"`
}

// OAuthClient performs OAuth 2.1 + PKCE S256 dynamic client login, refresh, and revocation.
type OAuthClient struct {
	BaseURL    string
	HTTPClient *http.Client
	OpenURL    func(string) error
}

// NewOAuthClient returns an OAuthClient targeting baseURL.
func NewOAuthClient(baseURL string) *OAuthClient {
	return &OAuthClient{
		BaseURL:    strings.TrimRight(baseURL, "/"),
		HTTPClient: &http.Client{Timeout: 15 * time.Second},
		OpenURL:    OpenBrowser,
	}
}

// Discover fetches RFC 8414 server metadata.
func (o *OAuthClient) Discover(ctx context.Context) (*ServerMetadata, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.BaseURL+"/.well-known/oauth-authorization-server", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", version.UserAgent())

	resp, err := o.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch oauth metadata: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("oauth discovery returned HTTP %d", resp.StatusCode)
	}
	var meta ServerMetadata
	if err := json.Unmarshal(body, &meta); err != nil {
		return nil, fmt.Errorf("parse oauth metadata: %w", err)
	}
	if meta.AuthorizationEndpoint == "" || meta.TokenEndpoint == "" || meta.RegistrationEndpoint == "" {
		return nil, errors.New("oauth discovery metadata is missing required endpoints")
	}
	return &meta, nil
}

// LoginOptions controls interactive OAuth 2.1 PKCE login.
type LoginOptions struct {
	Scopes      string
	NoBrowser   bool
	OnAuthorize func(authURL string)
	Timeout     time.Duration
}

// Login runs RFC 7591 dynamic client registration + loopback PKCE S256 authorization flow.
func (o *OAuthClient) Login(ctx context.Context, opts LoginOptions) (*config.Credentials, error) {
	meta, err := o.Discover(ctx)
	if err != nil {
		return nil, err
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("bind loopback callback port: %w", err)
	}
	defer ln.Close()

	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		return nil, errors.New("unexpected loopback listener address")
	}
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/callback", addr.Port)

	requestedScope := strings.TrimSpace(opts.Scopes)
	if requestedScope == "" && len(meta.ScopesSupported) > 0 {
		requestedScope = strings.Join(meta.ScopesSupported, " ")
	}

	clientID, grantedScope, err := o.registerClient(ctx, meta.RegistrationEndpoint, redirectURI, requestedScope)
	if err != nil {
		return nil, err
	}

	verifier, challenge, err := GeneratePKCE()
	if err != nil {
		return nil, err
	}
	state, err := randomURLToken(24)
	if err != nil {
		return nil, err
	}

	authURL, err := buildAuthorizeURL(meta.AuthorizationEndpoint, clientID, redirectURI, grantedScope, state, challenge)
	if err != nil {
		return nil, err
	}

	type cbResult struct {
		code string
		err  error
	}
	resultCh := make(chan cbResult, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if errCode := q.Get("error"); errCode != "" {
			desc := q.Get("error_description")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, "<!doctype html><html><body><h2>Dialhard authorization declined</h2><p>You can close this tab and return to your terminal.</p></body></html>")
			select {
			case resultCh <- cbResult{err: fmt.Errorf("oauth error %s: %s", errCode, desc)}:
			default:
			}
			return
		}
		if q.Get("state") != state {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, "<!doctype html><html><body><h2>Invalid state parameter</h2><p>Please retry login from your terminal.</p></body></html>")
			select {
			case resultCh <- cbResult{err: errors.New("oauth state mismatch")}:
			default:
			}
			return
		}
		code := q.Get("code")
		if code == "" {
			w.WriteHeader(http.StatusBadRequest)
			select {
			case resultCh <- cbResult{err: errors.New("missing authorization code")}:
			default:
			}
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<!doctype html><html><body><h2>Dialhard CLI signed in</h2><p>You can close this tab and return to your terminal.</p></body></html>")
		select {
		case resultCh <- cbResult{code: code}:
		default:
		}
	})

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		_ = srv.Serve(ln)
	}()
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	if opts.OnAuthorize != nil {
		opts.OnAuthorize(authURL)
	}
	if !opts.NoBrowser && o.OpenURL != nil {
		_ = o.OpenURL(authURL)
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 3 * time.Minute
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	var code string
	select {
	case res := <-resultCh:
		if res.err != nil {
			return nil, res.err
		}
		code = res.code
	case <-timer.C:
		return nil, errors.New("timed out waiting for browser authorization callback")
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	tok, err := o.exchangeToken(ctx, meta.TokenEndpoint, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
	})
	if err != nil {
		return nil, err
	}

	creds := &config.Credentials{
		AuthKind:           config.AuthKindOAuth,
		BaseURL:            o.BaseURL,
		AccessToken:        tok.AccessToken,
		RefreshToken:       tok.RefreshToken,
		TokenType:          tok.TokenType,
		Scope:              firstNonEmpty(tok.Scope, grantedScope),
		ClientID:           clientID,
		TokenEndpoint:      meta.TokenEndpoint,
		RevocationEndpoint: meta.RevocationEndpoint,
	}
	if tok.ExpiresIn > 0 {
		creds.ExpiresAt = time.Now().UTC().Add(time.Duration(tok.ExpiresIn) * time.Second)
	}
	return creds, nil
}

// Refresh exchanges a stored refresh_token for a new access_token (and rotated refresh_token).
func (o *OAuthClient) Refresh(ctx context.Context, creds *config.Credentials) (*config.Credentials, error) {
	if creds == nil || creds.RefreshToken == "" || creds.ClientID == "" {
		return nil, errors.New("no refreshable OAuth credentials found")
	}
	tokenEndpoint := creds.TokenEndpoint
	if tokenEndpoint == "" {
		meta, err := o.Discover(ctx)
		if err != nil {
			return nil, err
		}
		tokenEndpoint = meta.TokenEndpoint
	}
	tok, err := o.exchangeToken(ctx, tokenEndpoint, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {creds.ClientID},
		"refresh_token": {creds.RefreshToken},
	})
	if err != nil {
		return nil, err
	}
	updated := *creds
	updated.AccessToken = tok.AccessToken
	if tok.RefreshToken != "" {
		updated.RefreshToken = tok.RefreshToken
	}
	if tok.Scope != "" {
		updated.Scope = tok.Scope
	}
	if tok.TokenType != "" {
		updated.TokenType = tok.TokenType
	}
	updated.TokenEndpoint = tokenEndpoint
	if tok.ExpiresIn > 0 {
		updated.ExpiresAt = time.Now().UTC().Add(time.Duration(tok.ExpiresIn) * time.Second)
	}
	return &updated, nil
}

// Revoke best-effort revokes an OAuth token at the server's revocation endpoint.
func (o *OAuthClient) Revoke(ctx context.Context, creds *config.Credentials) error {
	if creds == nil || creds.AuthKind != config.AuthKindOAuth || creds.AccessToken == "" {
		return nil
	}
	endpoint := creds.RevocationEndpoint
	if endpoint == "" {
		meta, err := o.Discover(ctx)
		if err != nil {
			return err
		}
		endpoint = meta.RevocationEndpoint
	}
	if endpoint == "" {
		return nil
	}
	form := url.Values{"token": {creds.AccessToken}}
	if creds.ClientID != "" {
		form.Set("client_id", creds.ClientID)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", version.UserAgent())
	resp, err := o.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16*1024))
	return nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`
}

func (o *OAuthClient) registerClient(ctx context.Context, regEndpoint, redirectURI, scope string) (string, string, error) {
	body := map[string]any{
		"client_name":                "Dialhard CLI",
		"redirect_uris":              []string{redirectURI},
		"token_endpoint_auth_method": "none",
	}
	if scope != "" {
		body["scope"] = scope
	}
	rawBody, err := json.Marshal(body)
	if err != nil {
		return "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, regEndpoint, bytes.NewReader(rawBody))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", version.UserAgent())

	resp, err := o.httpClient().Do(req)
	if err != nil {
		return "", "", fmt.Errorf("register oauth client: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return "", "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errResp struct {
			Error            string `json:"error"`
			ErrorDescription string `json:"error_description"`
		}
		_ = json.Unmarshal(raw, &errResp)
		return "", "", fmt.Errorf("oauth dynamic registration failed (HTTP %d): %s %s", resp.StatusCode, errResp.Error, errResp.ErrorDescription)
	}

	var reg struct {
		ClientID string `json:"client_id"`
		Scope    string `json:"scope"`
	}
	if err := json.Unmarshal(raw, &reg); err != nil || reg.ClientID == "" {
		return "", "", errors.New("oauth registration response missing client_id")
	}
	return reg.ClientID, firstNonEmpty(reg.Scope, scope), nil
}

func (o *OAuthClient) exchangeToken(ctx context.Context, tokenEndpoint string, form url.Values) (*tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", version.UserAgent())

	resp, err := o.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("token exchange: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errResp struct {
			Error            string `json:"error"`
			ErrorDescription string `json:"error_description"`
		}
		_ = json.Unmarshal(raw, &errResp)
		return nil, fmt.Errorf("token exchange failed (HTTP %d): %s %s", resp.StatusCode, errResp.Error, errResp.ErrorDescription)
	}
	var tok tokenResponse
	if err := json.Unmarshal(raw, &tok); err != nil || tok.AccessToken == "" {
		return nil, errors.New("token response missing access_token")
	}
	return &tok, nil
}

// GeneratePKCE creates a 43-char URL-safe verifier and its S256 challenge.
func GeneratePKCE() (verifier, challenge string, err error) {
	verifier, err = randomURLToken(32)
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge, nil
}

func randomURLToken(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func buildAuthorizeURL(endpoint, clientID, redirectURI, scope, state, challenge string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	if scope != "" {
		q.Set("scope", scope)
	}
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// OpenBrowser opens an HTTP(S) URL using the platform's default desktop handler.
func OpenBrowser(targetURL string) error {
	u, err := url.Parse(targetURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("refusing to open non-http(s) URL")
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", targetURL)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL)
	default:
		cmd = exec.Command("xdg-open", targetURL)
	}
	return cmd.Start()
}

func (o *OAuthClient) httpClient() *http.Client {
	if o.HTTPClient != nil {
		return o.HTTPClient
	}
	return http.DefaultClient
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
