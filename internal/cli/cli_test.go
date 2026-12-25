package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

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
