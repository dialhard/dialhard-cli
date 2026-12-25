package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func mockHTTPClient(handler http.HandlerFunc) *http.Client {
	return &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			handler(rec, req)
			return rec.Result(), nil
		}),
	}
}

func TestLookupCallingRateExactAndFallbackAndNANP(t *testing.T) {
	quoteMode := "exact"
	hc := mockHTTPClient(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/rates/quote":
			if quoteMode == "fail" {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"supported":           true,
				"exact":               true,
				"rate_type":           "exact",
				"country":             "Japan",
				"iso_code":            "JP",
				"dial_code":           "+81",
				"region":              "Asia",
				"origin_country":      r.URL.Query().Get("from"),
				"currency":            r.URL.Query().Get("currency"),
				"rate_per_minute":     0.032,
				"min_rate_per_minute": 0.032,
				"max_rate_per_minute": 0.032,
				"rate_display":        "$0.032",
				"number_type":         "fixed",
			})
		case "/v1/rates":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"from":     "US",
				"currency": "USD",
				"countries": []map[string]any{
					{"country": "United States", "iso_code": "US", "phone_code": "1", "region": "North America", "min_rate": 0.01, "max_rate": 0.02, "rate_display": "$0.01-$0.02"},
					{"country": "Canada", "iso_code": "CA", "phone_code": "1", "region": "North America", "min_rate": 0.01, "max_rate": 0.02, "rate_display": "$0.01-$0.02"},
					{"country": "Japan", "iso_code": "JP", "phone_code": "81", "region": "Asia", "min_rate": 0.03, "max_rate": 0.08, "rate_display": "$0.03-$0.08"},
					{"country": "Dominican Republic", "iso_code": "DO", "phone_code": "1809", "region": "Caribbean", "min_rate": 0.05, "max_rate": 0.12, "rate_display": "$0.05-$0.12"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	})

	c := New("https://dialhard.com", "https://embed.dialhard.com", "")
	c.HTTPClient = hc
	ctx := context.Background()

	// Exact E.164 quote
	res, err := c.LookupCallingRate(ctx, "+81312345678", "US", "USD")
	if err != nil {
		t.Fatalf("exact quote: %v", err)
	}
	if !res.Supported || res.RateType != "exact" || res.RateDisplay != "$0.032/min" || res.RatePerMinute == nil || *res.RatePerMinute != 0.032 {
		t.Fatalf("unexpected exact quote: %+v", res)
	}

	// Fallback to catalog when quote returns 503 + NANP territory (+1809 -> DO, not US)
	quoteMode = "fail"
	nanpRes, err := c.LookupCallingRate(ctx, "+18095551234", "US", "USD")
	if err != nil {
		t.Fatalf("NANP fallback: %v", err)
	}
	if !nanpRes.Supported || nanpRes.Country != "Dominican Republic" || nanpRes.ISOCode == nil || *nanpRes.ISOCode != "DO" {
		t.Fatalf("expected Dominican Republic for +1809, got %+v", nanpRes)
	}

	// ISO lookup
	isoRes, err := c.LookupCallingRate(ctx, "jp", "US", "USD")
	if err != nil {
		t.Fatalf("ISO lookup: %v", err)
	}
	if !isoRes.Supported || isoRes.Country != "Japan" || isoRes.InputType != "iso_code" {
		t.Fatalf("unexpected ISO lookup: %+v", isoRes)
	}

	// Invalid destination rejected locally
	if _, err := c.LookupCallingRate(ctx, "not-a-number", "US", "USD"); err == nil {
		t.Fatal("expected validation error for bad destination")
	}
}

func TestCheckDestinationSupportAndDialerLink(t *testing.T) {
	hc := mockHTTPClient(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"from":     "US",
			"currency": "USD",
			"countries": []map[string]any{
				{"country": "Japan", "iso_code": "JP", "phone_code": "81", "region": "Asia", "min_rate": 0.03, "max_rate": 0.08, "rate_display": "$0.03-$0.08"},
				{"country": "Cyprus", "iso_code": "CY", "phone_code": "357", "region": "Europe", "min_rate": 0.02, "max_rate": 0.09, "rate_display": "$0.02-$0.09"},
			},
		})
	})

	c := New("https://dialhard.com", "https://embed.dialhard.com", "")
	c.HTTPClient = hc

	sup, err := c.CheckDestinationSupport(context.Background(), "+357")
	if err != nil {
		t.Fatalf("support by prefix: %v", err)
	}
	if !sup.Callable || sup.Country == nil || *sup.Country != "Cyprus" {
		t.Fatalf("unexpected support result: %+v", sup)
	}

	link, err := c.GetDialerLink("+81312345678")
	if err != nil {
		t.Fatalf("GetDialerLink: %v", err)
	}
	if link.AutoDial || link.DialerURL != "https://dialhard.com/calls?phone_number=%2B81312345678" {
		t.Fatalf("unexpected dialer link: %+v", link)
	}
	if _, err := c.GetDialerLink("81312345678"); err == nil {
		t.Fatal("expected error for non-E.164 phone number")
	}
}

func TestDirectToolCallAutoRefreshAndEvents(t *testing.T) {
	var authCalls atomic.Int32
	hc := mockHTTPClient(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/mcp/v1/product_knowledge":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"chunks": []map[string]string{
					{"key": "captions.md", "text": "Dialhard supports live captions in 55 languages."},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/mcp/v1/tools/get_account_summary":
			if r.Header.Get("Authorization") == "Bearer expired_tok" {
				authCalls.Add(1)
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized", "message": "expired"})
				return
			}
			if r.Header.Get("Authorization") != "Bearer fresh_tok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": map[string]any{"balance_cents": 2500, "currency": "USD"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/mcp/v1/events":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"events": []map[string]any{
					{"name": "call.ended", "description": "A phone call has ended.", "delivery": []string{"webhook"}},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/mcp/v1/events/subscribe":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": map[string]any{"id": "sub_abc", "refreshBefore": "2027-01-01T00:00:00Z"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/mcp/v1/events/unsubscribe":
			_ = json.NewEncoder(w).Encode(map[string]any{})
		default:
			http.NotFound(w, r)
		}
	})

	c := New("https://dialhard.com", "https://embed.dialhard.com", "expired_tok")
	c.HTTPClient = hc
	c.Refresher = func(ctx context.Context) (string, error) {
		return "fresh_tok", nil
	}

	kb, err := c.SearchKB(context.Background(), "live captions", 3)
	if err != nil || kb.ResultCount != 1 {
		t.Fatalf("SearchKB failed: res=%+v err=%v", kb, err)
	}

	res, err := c.CallTool(context.Background(), "get_account_summary", nil)
	if err != nil {
		t.Fatalf("CallTool with auto-refresh failed: %v", err)
	}
	m, ok := res.(map[string]any)
	if !ok || m["balance_cents"].(float64) != 2500 || authCalls.Load() != 1 {
		t.Fatalf("unexpected tool result=%+v authCalls=%d", res, authCalls.Load())
	}

	// Enforce 16KB body limit locally
	bigArgs := map[string]any{"body": strings.Repeat("a", 17*1024)}
	_, err = c.CallTool(context.Background(), "send_sms", bigArgs)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 413 {
		t.Fatalf("expected 413 payload_too_large, got %v", err)
	}

	evts, err := c.ListEvents(context.Background())
	if err != nil || len(evts) != 1 || evts[0].Name != "call.ended" {
		t.Fatalf("ListEvents failed: %+v %v", evts, err)
	}
	sub, err := c.SubscribeEvent(context.Background(), map[string]any{"name": "call.ended"})
	if err != nil || sub == nil {
		t.Fatalf("SubscribeEvent failed: %v", err)
	}
	if err := c.UnsubscribeEvent(context.Background(), map[string]any{"id": "sub_abc"}); err != nil {
		t.Fatalf("UnsubscribeEvent failed: %v", err)
	}
}

func TestClientRejectsRedirectsAndPlaintextNonLoopbackHTTP(t *testing.T) {
	var hops atomic.Int32
	hc := mockHTTPClient(func(w http.ResponseWriter, r *http.Request) {
		hops.Add(1)
		w.Header().Set("Location", "https://attacker.example/steal")
		w.WriteHeader(http.StatusTemporaryRedirect)
	})

	c := New("https://dialhard.com", "https://embed.dialhard.com", "dh_mcp_secret1234")
	c.HTTPClient = hc

	_, err := c.CallTool(context.Background(), "get_account_summary", nil)
	if err == nil {
		t.Fatal("expected 307 redirect to fail without following")
	}
	if hops.Load() != 1 {
		t.Fatalf("expected exactly 1 HTTP request (no redirect follow), got %d", hops.Load())
	}

	// Plaintext non-loopback HTTP must be rejected before any network call.
	var plainHits atomic.Int32
	plainClient := New("http://dialhard.example", "http://embed.example", "dh_mcp_secret1234")
	plainClient.HTTPClient = mockHTTPClient(func(w http.ResponseWriter, r *http.Request) {
		plainHits.Add(1)
		w.WriteHeader(http.StatusOK)
	})
	if _, err := plainClient.CallTool(context.Background(), "get_account_summary", nil); err == nil {
		t.Fatal("expected plaintext non-loopback HTTP authenticated call to be rejected")
	}
	if _, err := plainClient.LookupCallingRate(context.Background(), "JP", "US", "USD"); err == nil {
		t.Fatal("expected plaintext non-loopback HTTP rates call to be rejected")
	}
	if plainHits.Load() != 0 {
		t.Fatalf("expected 0 requests sent over plaintext non-loopback HTTP, got %d", plainHits.Load())
	}
}
