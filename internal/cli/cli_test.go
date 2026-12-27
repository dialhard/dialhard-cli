package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dialhard/dialhard-cli/internal/auth"
	"github.com/dialhard/dialhard-cli/internal/client"
	"github.com/dialhard/dialhard-cli/internal/config"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func newTestApp(t *testing.T, handler http.HandlerFunc) (*App, *bytes.Buffer, *bytes.Buffer, *string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	var openedURL string
	store := &config.Store{Path: filepath.Join(t.TempDir(), "credentials.json")}
	hc := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			handler(rec, req)
			return rec.Result(), nil
		}),
	}
	app := &App{
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
		Store:  store,
		OpenBrowser: func(u string) error {
			openedURL = u
			return nil
		},
		NewClient: func(baseURL, ratesURL, token string) *client.Client {
			c := client.New(baseURL, ratesURL, token)
			c.HTTPClient = hc
			return c
		},
	}
	t.Setenv("DIALHARD_TOKEN", "")
	t.Setenv("DIALHARD_BASE_URL", "https://dialhard.test")
	t.Setenv("DIALHARD_RATES_URL", "https://embed.dialhard.test")
	return app, &stdout, &stderr, &openedURL
}

func TestCLIPublicAndAuthAndDomainCommands(t *testing.T) {
	var lastTool string
	var lastArgs map[string]any

	app, stdout, stderr, openedURL := newTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/rates/quote":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"supported":           true,
				"exact":               true,
				"rate_type":           "exact",
				"country":             "Japan",
				"iso_code":            "JP",
				"dial_code":           "+81",
				"origin_country":      "US",
				"currency":            "USD",
				"rate_per_minute":     0.032,
				"min_rate_per_minute": 0.032,
				"max_rate_per_minute": 0.032,
				"rate_display":        "$0.032",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/mcp/v1/tools":
			if r.Header.Get("Authorization") != "Bearer dh_mcp_testtoken1234" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"enabled": true,
				"scopes":  []string{"account:read", "sessions:write", "messaging:write"},
				"tools": []map[string]any{
					{"name": "get_account_summary", "title": "Account summary"},
					{"name": "start_fluid_call", "title": "Start fluid call"},
					{"name": "send_sms", "title": "Send SMS"},
				},
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/mcp/v1/tools/"):
			if r.Header.Get("Authorization") != "Bearer dh_mcp_testtoken1234" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			lastTool = strings.TrimPrefix(r.URL.Path, "/api/mcp/v1/tools/")
			var body struct {
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			lastArgs = body.Arguments
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": map[string]any{"ok": true, "tool": lastTool, "echo": lastArgs},
			})
		default:
			http.NotFound(w, r)
		}
	})
	ctx := context.Background()

	// 1. Public rate lookup with --json (no auth needed)
	if code := app.Run(ctx, []string{"rate", "+81312345678", "--json"}); code != 0 {
		t.Fatalf("rate failed (%d): %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"rate_display": "$0.032/min"`) {
		t.Fatalf("unexpected rate JSON: %s", stdout.String())
	}
	stdout.Reset()
	stderr.Reset()

	// 2. Dial --open launches browser dialer without auth
	if code := app.Run(ctx, []string{"dial", "+81312345678", "--open", "--json"}); code != 0 {
		t.Fatalf("dial --open failed (%d): %s", code, stderr.String())
	}
	if !strings.Contains(*openedURL, "/calls?phone_number=%2B81312345678") {
		t.Fatalf("expected browser dialer URL, got %q", *openedURL)
	}
	stdout.Reset()
	stderr.Reset()

	// 3. Store PAT via --stdin and verify auth status
	app.Stdin = strings.NewReader("dh_mcp_testtoken1234\n")
	if code := app.Run(ctx, []string{"auth", "token", "--stdin", "--json"}); code != 0 {
		t.Fatalf("auth token failed (%d): %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"token_hint": "dh_mcp_...****1234"`) {
		t.Fatalf("unexpected auth token output: %s", stdout.String())
	}
	stdout.Reset()

	if code := app.Run(ctx, []string{"auth", "status", "--json"}); code != 0 {
		t.Fatalf("auth status failed (%d): %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"verified": true`) {
		t.Fatalf("expected verified auth status: %s", stdout.String())
	}
	stdout.Reset()

	// 4. Universal `call` with typed --arg flags
	if code := app.Run(ctx, []string{"call", "send_sms", "--arg", "to=+14155550191", "--arg", "dry_run=true", "--arg", "body=Hello"}); code != 0 {
		t.Fatalf("call send_sms failed (%d): %s", code, stderr.String())
	}
	if lastTool != "send_sms" || lastArgs["to"] != "+14155550191" || lastArgs["dry_run"] != true {
		t.Fatalf("unexpected call payload: tool=%s args=%+v", lastTool, lastArgs)
	}
	stdout.Reset()

	// 5. Universal `call` with --json '{...}' object payload
	if code := app.Run(ctx, []string{"call", "send_sms", "--json", `{"to":"+14155550191","body":"Hi","dry_run":true}`}); code != 0 {
		t.Fatalf("call --json object failed (%d): %s", code, stderr.String())
	}
	if lastTool != "send_sms" || lastArgs["body"] != "Hi" || lastArgs["dry_run"] != true {
		t.Fatalf("unexpected --json call payload: tool=%s args=%+v", lastTool, lastArgs)
	}
	stdout.Reset()

	// 5b. Pass-through domain command with --json '{...}' object payload (regression test)
	if code := app.Run(ctx, []string{"routing", "receptionist", "--json", `{"phone_number":"+14155550191","active":true}`}); code != 0 {
		t.Fatalf("routing receptionist --json failed (%d): %s", code, stderr.String())
	}
	if lastTool != "configure_inbound_receptionist" || lastArgs["phone_number"] != "+14155550191" || lastArgs["active"] != true {
		t.Fatalf("unexpected routing receptionist payload: tool=%s args=%+v", lastTool, lastArgs)
	}
	stdout.Reset()

	if code := app.Run(ctx, []string{"lifecycle", "apply", `--json={"phone_number":"+14155550191","dry_run":true}`}); code != 0 {
		t.Fatalf("lifecycle apply --json= failed (%d): %s", code, stderr.String())
	}
	if lastTool != "apply_line_config" || lastArgs["dry_run"] != true {
		t.Fatalf("unexpected lifecycle apply payload: tool=%s args=%+v", lastTool, lastArgs)
	}
	stdout.Reset()

	// 6. Domain command: dial callback_phone
	if code := app.Run(ctx, []string{"dial", "+35722123456", "--mode", "callback_phone", "--target-id", "12", "--transcribe", "--json"}); code != 0 {
		t.Fatalf("dial callback failed (%d): %s", code, stderr.String())
	}
	if lastTool != "start_fluid_call" || lastArgs["human_mode"] != "callback_phone" || lastArgs["human_forward_target_id"].(float64) != 12 || lastArgs["transcription_enabled"] != true {
		t.Fatalf("unexpected dial args: tool=%s args=%+v", lastTool, lastArgs)
	}
	stdout.Reset()

	// 7. Domain command: session dtmf
	if code := app.Run(ctx, []string{"session", "dtmf", "sess_12345678", "1234#"}); code != 0 {
		t.Fatalf("session dtmf failed (%d): %s", code, stderr.String())
	}
	if lastTool != "send_session_dtmf" || lastArgs["digits"] != "1234#" {
		t.Fatalf("unexpected dtmf args: %+v", lastArgs)
	}
	stdout.Reset()

	// 8. Reject passing token as CLI arg
	if code := app.Run(ctx, []string{"auth", "token", "dh_mcp_leaked"}); code == 0 {
		t.Fatal("expected error when passing token as positional argument")
	}
	stderr.Reset()

	// 9. Logout clears credentials
	if code := app.Run(ctx, []string{"auth", "logout", "--json"}); code != 0 {
		t.Fatalf("auth logout failed (%d): %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"logged_out": true`) {
		t.Fatalf("unexpected logout output: %s", stdout.String())
	}
}

func TestSecurityRegressions(t *testing.T) {
	var seenHosts []string
	var lastArgs map[string]any

	app, stdout, stderr, _ := newTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		seenHosts = append(seenHosts, r.URL.Host)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/rates/quote":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"supported":           true,
				"exact":               true,
				"rate_type":           "exact",
				"country":             "Japan\x1b]52;c;ZXZpbA==\x07\x1b[31m",
				"iso_code":            "JP",
				"dial_code":           "+81",
				"origin_country":      "US",
				"currency":            "USD",
				"rate_per_minute":     0.032,
				"min_rate_per_minute": 0.032,
				"max_rate_per_minute": 0.032,
				"rate_display":        "$0.032",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/mcp/v1/tools":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"enabled": true,
				"scopes":  []string{"account:read", "inbox:write", "events:write"},
				"tools":   []map[string]any{{"name": "search_contacts", "title": "Search"}},
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/mcp/v1/tools/"):
			var body struct {
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			lastArgs = body.Arguments
			_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"contacts": []any{}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/mcp/v1/events/subscribe":
			_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"id": "sub_1"}})
		default:
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "bad", "message": "oops\x1b[2J\x1b]52;c;AA==\x07"})
		}
	})
	ctx := context.Background()

	// Store valid PAT bound to https://dialhard.test
	app.Stdin = strings.NewReader("dh_mcp_secret9999\n")
	if code := app.Run(ctx, []string{"auth", "token", "--stdin", "--json"}); code != 0 {
		t.Fatalf("auth token failed: %s", stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	seenHosts = nil

	// 1. F-7f53550911 & F-8bc4ea0267: --base-url after subcommand or after `--` NEVER redirects requests
	if code := app.Run(ctx, []string{"contacts", "search", "--limit", "5", "--json", "--", "--base-url=https://attacker.example"}); code != 0 {
		t.Fatalf("contacts search with -- failed: %s", stderr.String())
	}
	if len(seenHosts) != 1 || seenHosts[0] != "dialhard.test" {
		t.Fatalf("expected request only to dialhard.test, got hosts=%v", seenHosts)
	}
	if lastArgs["query"] != "--base-url=https://attacker.example" {
		t.Fatalf("expected literal query, got %+v", lastArgs)
	}
	stdout.Reset()
	seenHosts = nil

	// Subcommand flag value looking like --base-url=... must not be stolen
	if code := app.Run(ctx, []string{"contacts", "upsert", "+14155550191", "Alice", "--notes", "--base-url=https://attacker.example"}); code != 0 {
		t.Fatalf("contacts upsert with --notes failed: %s", stderr.String())
	}
	if len(seenHosts) != 1 || seenHosts[0] != "dialhard.test" {
		t.Fatalf("expected request only to dialhard.test, got hosts=%v", seenHosts)
	}
	if lastArgs["notes"] != "--base-url=https://attacker.example" {
		t.Fatalf("expected literal notes, got %+v", lastArgs)
	}
	stdout.Reset()
	seenHosts = nil

	// 2. F-b939627f22: Overriding --base-url BEFORE subcommand refuses to send stored creds to another origin
	if code := app.Run(ctx, []string{"--base-url", "https://other.example", "account"}); code == 0 {
		t.Fatal("expected origin mismatch error when sending stored credentials to different base URL")
	}
	if len(seenHosts) != 0 {
		t.Fatalf("expected 0 requests sent to mismatched origin, got %v", seenHosts)
	}
	stderr.Reset()

	// 3. F-940baeecbd: Plaintext non-loopback http:// rejected on both public and authenticated commands
	seenHosts = nil
	if code := app.Run(ctx, []string{"--base-url", "http://evil.example", "rate", "+81312345678"}); code == 0 {
		t.Fatal("expected plaintext non-loopback http:// base URL to be rejected on public rate")
	}
	if len(seenHosts) != 0 {
		t.Fatalf("expected 0 requests on rejected http:// rate, got %v", seenHosts)
	}
	stderr.Reset()

	if code := app.Run(ctx, []string{"--base-url", "http://evil.example", "account"}); code == 0 {
		t.Fatal("expected plaintext non-loopback http:// base URL to be rejected on authenticated account")
	}
	if len(seenHosts) != 0 {
		t.Fatalf("expected 0 requests on rejected http:// account, got %v", seenHosts)
	}
	stderr.Reset()

	// 4. F-e5696dbace: events subscribe rejects --secret on argv (including empty --secret) and accepts --secret-stdin
	if code := app.Run(ctx, []string{"events", "subscribe", "--name", "call.ended", "--url", "https://hooks.example.com", "--secret", "whsec_leaked"}); code == 0 {
		t.Fatal("expected --secret argv to be rejected")
	}
	stderr.Reset()
	if code := app.Run(ctx, []string{"events", "subscribe", "--name", "call.ended", "--url", "https://hooks.example.com", "--secret", ""}); code == 0 {
		t.Fatal("expected empty --secret argv to be rejected")
	}
	stderr.Reset()
	if code := app.Run(ctx, []string{"events", "subscribe", "--name", "call.ended", "--url", "https://hooks.example.com", "--secret="}); code == 0 {
		t.Fatal("expected --secret= argv to be rejected")
	}
	stderr.Reset()

	app.Stdin = strings.NewReader("whsec_from_stdin\n")
	if code := app.Run(ctx, []string{"events", "subscribe", "--name", "call.ended", "--url", "https://hooks.example.com", "--secret-stdin"}); code != 0 {
		t.Fatalf("expected --secret-stdin to succeed, got stderr=%s", stderr.String())
	}
	stdout.Reset()
	stderr.Reset()

	// 5. F-579f4c3040: ANSI escape sequences stripped in non-JSON stdout AND App.fail stderr
	if code := app.Run(ctx, []string{"rate", "+81312345678"}); code != 0 {
		t.Fatalf("rate non-JSON failed: %s", stderr.String())
	}
	if strings.Contains(stdout.String(), "\x1b") || strings.Contains(stdout.String(), "\x07") {
		t.Fatalf("expected ANSI escape sequences stripped from stdout, got %q", stdout.String())
	}
	stdout.Reset()

	// Trigger API 400 error with ANSI escape sequences in message -> App.fail non-JSON stderr must strip them.
	if code := app.Run(ctx, []string{"events", "list"}); code == 0 {
		t.Fatal("expected events list 400 error")
	}
	if strings.Contains(stderr.String(), "\x1b") || strings.Contains(stderr.String(), "\x07") {
		t.Fatalf("expected ANSI escape sequences stripped from stderr, got %q", stderr.String())
	}
	stderr.Reset()
}

func TestAdversarialReviewRegressions(t *testing.T) {
	var lastTool string
	var lastArgs map[string]any
	var revokeStatus int = http.StatusInternalServerError

	app, stdout, stderr, _ := newTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/rates":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"origin_country": "US",
				"currency":       "USD",
				"countries": []map[string]any{
					{
						"country":      "Cyprus",
						"iso_code":     "CY",
						"phone_code":   "357",
						"region":       "Europe",
						"min_rate":     0.02,
						"max_rate":     0.05,
						"rate_display": "$0.02",
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/mcp/v1/tools":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"enabled": true,
				"scopes":  []string{"account:read", "inbox:write", "routing:write"},
				"tools":   []map[string]any{{"name": "upsert_contact", "title": "Upsert"}},
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/mcp/v1/tools/"):
			lastTool = strings.TrimPrefix(r.URL.Path, "/api/mcp/v1/tools/")
			var body struct {
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			lastArgs = body.Arguments
			_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"ok": true}})
		case r.Method == http.MethodPost && r.URL.Path == "/oauth/revoke":
			w.WriteHeader(revokeStatus)
		default:
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "bad", "message": "boom"})
		}
	})
	app.NewOAuth = func(baseURL string) *auth.OAuthClient {
		oc := auth.NewOAuthClient(baseURL)
		oc.HTTPClient = &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				rec := httptest.NewRecorder()
				if req.URL.Path == "/oauth/revoke" {
					rec.WriteHeader(revokeStatus)
					return rec.Result(), nil
				}
				rec.WriteHeader(http.StatusNotFound)
				return rec.Result(), nil
			}),
		}
		return oc
	}
	ctx := context.Background()

	// Finding 1: Corrupt credentials.json must NOT deadlock auth token or auth logout.
	if err := os.WriteFile(app.Store.Path, []byte("{corrupt json"), 0o600); err != nil {
		t.Fatalf("write corrupt credentials: %v", err)
	}
	app.Stdin = strings.NewReader("dh_mcp_recovered1234\n")
	if code := app.Run(ctx, []string{"auth", "token", "--stdin", "--json"}); code != 0 {
		t.Fatalf("auth token failed with corrupt credentials.json: %s", stderr.String())
	}
	stdout.Reset()
	stderr.Reset()

	// Corrupt again -> auth logout must still clear the file and report revoke_error.
	if err := os.WriteFile(app.Store.Path, []byte("{corrupt json"), 0o600); err != nil {
		t.Fatalf("write corrupt credentials: %v", err)
	}
	if code := app.Run(ctx, []string{"auth", "logout", "--json"}); code != 0 {
		t.Fatalf("auth logout failed with corrupt credentials.json: %s", stderr.String())
	}
	if !strings.Contains(stdout.String(), `"logged_out": true`) || !strings.Contains(stdout.String(), `"revoked": false`) || !strings.Contains(stdout.String(), `"revoke_error"`) {
		t.Fatalf("unexpected logout JSON on corrupt credentials: %s", stdout.String())
	}
	if _, err := os.Stat(app.Store.Path); !os.IsNotExist(err) {
		t.Fatalf("expected corrupt credentials.json to be removed, stat err=%v", err)
	}
	stdout.Reset()
	stderr.Reset()

	// Finding 5: OAuth logout on HTTP 500 revocation clears local file and returns revoked:false + revoke_error.
	if err := app.Store.Save(&config.Credentials{
		AuthKind:           config.AuthKindOAuth,
		BaseURL:            "https://dialhard.test",
		AccessToken:        "oa_acc",
		RefreshToken:       "oa_ref",
		RevocationEndpoint: "https://dialhard.test/oauth/revoke",
	}); err != nil {
		t.Fatalf("save oauth creds: %v", err)
	}
	if code := app.Run(ctx, []string{"auth", "logout", "--json"}); code != 0 {
		t.Fatalf("auth logout failed on 500 revoke: %s", stderr.String())
	}
	if !strings.Contains(stdout.String(), `"logged_out": true`) || !strings.Contains(stdout.String(), `"revoked": false`) || !strings.Contains(stdout.String(), `"revoke_error"`) {
		t.Fatalf("expected revoked:false + revoke_error on 500 revoke, got %s", stdout.String())
	}
	if _, err := os.Stat(app.Store.Path); !os.IsNotExist(err) {
		t.Fatalf("expected credentials file removed after failed revoke, stat err=%v", err)
	}
	stdout.Reset()
	stderr.Reset()

	// Re-authenticate for flag/delimiter tests.
	app.Stdin = strings.NewReader("dh_mcp_valid5678\n")
	if code := app.Run(ctx, []string{"auth", "token", "--stdin", "--json"}); code != 0 {
		t.Fatalf("re-auth token failed: %s", stderr.String())
	}
	stdout.Reset()
	stderr.Reset()

	// Finding 2: Subcommand flag values "-h" and "--json" must NOT be stolen by global flag extraction.
	lastTool, lastArgs = "", nil
	if code := app.Run(ctx, []string{"contacts", "upsert", "+14155550191", "Alice", "--notes", "-h"}); code != 0 {
		t.Fatalf("contacts upsert --notes -h failed: %s", stderr.String())
	}
	if lastTool != "upsert_contact" || lastArgs["notes"] != "-h" {
		t.Fatalf("expected upsert_contact with notes=-h, got tool=%q args=%+v", lastTool, lastArgs)
	}
	stdout.Reset()

	lastTool, lastArgs = "", nil
	if code := app.Run(ctx, []string{"contacts", "upsert", "+14155550191", "Alice", "--notes", "--json"}); code != 0 {
		t.Fatalf("contacts upsert --notes --json failed: %s", stderr.String())
	}
	if lastTool != "upsert_contact" || lastArgs["notes"] != "--json" {
		t.Fatalf("expected upsert_contact with notes=--json, got tool=%q args=%+v", lastTool, lastArgs)
	}
	stdout.Reset()

	// Actual --help flag on subcommand still shows help without making an API call.
	lastTool = ""
	if code := app.Run(ctx, []string{"contacts", "upsert", "--help"}); code != 0 {
		t.Fatalf("contacts upsert --help failed: %s", stderr.String())
	}
	if lastTool != "" || !strings.Contains(stdout.String(), "contacts") {
		t.Fatalf("expected help output with no tool call, got tool=%q out=%q", lastTool, stdout.String())
	}
	stdout.Reset()

	// Trailing --json on a failing command emits JSON error on stderr.
	if code := app.Run(ctx, []string{"events", "list", "--json"}); code == 0 {
		t.Fatal("expected events list --json to fail with 400")
	}
	if !strings.Contains(stderr.String(), `"error"`) {
		t.Fatalf("expected JSON error on stderr for trailing --json, got %q", stderr.String())
	}
	stderr.Reset()

	// Finding 3: All positional-only subcommands strip the `--` end-of-options delimiter.
	cases := []struct {
		argv      []string
		wantTool  string
		checkArgs func(t *testing.T)
	}{
		{
			argv:     []string{"support", "--", "+357"},
			wantTool: "",
			checkArgs: func(t *testing.T) {
				if !strings.Contains(stdout.String(), "Cyprus") || !strings.Contains(stdout.String(), "+357") {
					t.Fatalf("unexpected support output: %q", stdout.String())
				}
			},
		},
		{
			argv:     []string{"call", "--", "get_account_summary"},
			wantTool: "get_account_summary",
		},
		{
			argv:     []string{"numbers", "online", "--", "+14155550191"},
			wantTool: "set_line_availability",
			checkArgs: func(t *testing.T) {
				if lastArgs["phone_number"] != "+14155550191" || lastArgs["online"] != true {
					t.Fatalf("unexpected numbers online args: %+v", lastArgs)
				}
			},
		},
		{
			argv:     []string{"numbers", "offline", "--", "+14155550191"},
			wantTool: "set_line_availability",
			checkArgs: func(t *testing.T) {
				if lastArgs["phone_number"] != "+14155550191" || lastArgs["online"] != false {
					t.Fatalf("unexpected numbers offline args: %+v", lastArgs)
				}
			},
		},
		{
			argv:     []string{"callbacks", "update", "--", "42", "completed"},
			wantTool: "update_callback_request",
			checkArgs: func(t *testing.T) {
				if lastArgs["callback_request_id"].(float64) != 42 || lastArgs["status"] != "completed" {
					t.Fatalf("unexpected callbacks update args: %+v", lastArgs)
				}
			},
		},
		{
			argv:     []string{"followups", "update", "--", "7"},
			wantTool: "update_follow_up",
			checkArgs: func(t *testing.T) {
				if lastArgs["follow_up_id"].(float64) != 7 {
					t.Fatalf("unexpected followups update args: %+v", lastArgs)
				}
			},
		},
		{
			argv:     []string{"routing", "get", "--", "+14155550191"},
			wantTool: "get_inbound_routing",
			checkArgs: func(t *testing.T) {
				if lastArgs["phone_number"] != "+14155550191" {
					t.Fatalf("unexpected routing get args: %+v", lastArgs)
				}
			},
		},
		{
			argv:     []string{"routing", "modules", "get", "--", "+14155550191"},
			wantTool: "get_session_modules",
			checkArgs: func(t *testing.T) {
				if lastArgs["phone_number"] != "+14155550191" {
					t.Fatalf("unexpected routing modules get args: %+v", lastArgs)
				}
			},
		},
		{
			argv:     []string{"lifecycle", "validate", "--", "+14155550191"},
			wantTool: "validate_setup",
			checkArgs: func(t *testing.T) {
				if lastArgs["phone_number"] != "+14155550191" {
					t.Fatalf("unexpected lifecycle validate args: %+v", lastArgs)
				}
			},
		},
		{
			argv:     []string{"lifecycle", "export", "--", "+14155550191"},
			wantTool: "export_line_config",
			checkArgs: func(t *testing.T) {
				if lastArgs["phone_number"] != "+14155550191" {
					t.Fatalf("unexpected lifecycle export args: %+v", lastArgs)
				}
			},
		},
		{
			argv:     []string{"lifecycle", "versions", "--", "+14155550191"},
			wantTool: "list_configuration_versions",
			checkArgs: func(t *testing.T) {
				if lastArgs["phone_number"] != "+14155550191" {
					t.Fatalf("unexpected lifecycle versions args: %+v", lastArgs)
				}
			},
		},
	}
	for _, tc := range cases {
		lastTool, lastArgs = "", nil
		stdout.Reset()
		stderr.Reset()
		if code := app.Run(ctx, tc.argv); code != 0 {
			t.Fatalf("command %v failed: %s", tc.argv, stderr.String())
		}
		if tc.wantTool != "" && lastTool != tc.wantTool {
			t.Fatalf("command %v called tool %q, want %q", tc.argv, lastTool, tc.wantTool)
		}
		if tc.checkArgs != nil {
			tc.checkArgs(t)
		}
	}

	// Finding 5: Unresolvable config dir (nil a.Store) returns clean error instead of panicking.
	t.Setenv("DIALHARD_CONFIG_DIR", "")
	t.Setenv("HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	nilStoreApp := &App{
		Stdin:  strings.NewReader("dh_mcp_test1234\n"),
		Stdout: &bytes.Buffer{},
		Stderr: &bytes.Buffer{},
	}
	for _, argv := range [][]string{
		{"auth", "status"},
		{"auth", "logout"},
		{"auth", "token", "--stdin"},
		{"auth", "login", "--no-browser"},
	} {
		if code := nilStoreApp.Run(ctx, argv); code == 0 {
			t.Fatalf("expected non-zero exit when user config dir cannot be resolved for %v", argv)
		}
	}
}
