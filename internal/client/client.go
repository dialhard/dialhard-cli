package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dialhard/dialhard-cli/internal/config"
	"github.com/dialhard/dialhard-cli/internal/version"
)

const (
	publicTimeout    = 8 * time.Second
	authTimeout      = 28 * time.Second
	maxBodyBytes     = 16 * 1024
	maxResponseBytes = 2 * 1024 * 1024
	maxKBBytes       = 256 * 1024
)

// APIError represents an HTTP or validation error from Dialhard or local parameter checks.
type APIError struct {
	Status     int    `json:"status"`
	Code       string `json:"error"`
	Message    string `json:"message"`
	RetryAfter string `json:"retry_after,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

func (e *APIError) Error() string {
	if e.RetryAfter != "" {
		return fmt.Sprintf("%s: %s (retry after %ss)", e.Code, e.Message, e.RetryAfter)
	}
	if e.Code != "" && e.Message != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	}
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("HTTP %d", e.Status)
}

// TokenRefresher exchanges an expired OAuth access token for a fresh one.
type TokenRefresher func(ctx context.Context) (string, error)

// Client speaks directly to Dialhard's REST endpoints without MCP JSON-RPC envelopes or sessions.
type Client struct {
	BaseURL      string
	RatesBaseURL string
	Token        string
	HTTPClient   *http.Client
	Refresher    TokenRefresher
	UserAgent    string
}

func noRedirect(_ *http.Request, _ []*http.Request) error {
	return http.ErrUseLastResponse
}

// New constructs a direct Dialhard REST client with redirects disabled.
func New(baseURL, ratesBaseURL, token string) *Client {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = config.DefaultBaseURL
	}
	if strings.TrimSpace(ratesBaseURL) == "" {
		ratesBaseURL = config.DefaultRatesURL
	}
	return &Client{
		BaseURL:      strings.TrimRight(baseURL, "/"),
		RatesBaseURL: strings.TrimRight(ratesBaseURL, "/"),
		Token:        strings.TrimSpace(token),
		HTTPClient:   &http.Client{CheckRedirect: noRedirect},
		UserAgent:    version.UserAgent(),
	}
}

// SharedCountryEntry identifies countries sharing a dialing prefix (e.g. +1 US/Canada).
type SharedCountryEntry struct {
	Country  string `json:"country"`
	ISOCode  string `json:"iso_code"`
	DialCode string `json:"dial_code,omitempty"`
}

// RateResult matches Dialhard's lookup_calling_rate output shape.
type RateResult struct {
	Supported                bool                 `json:"supported"`
	InputType                string               `json:"input_type,omitempty"`
	RateType                 string               `json:"rate_type,omitempty"`
	Destination              string               `json:"destination"`
	Country                  string               `json:"country,omitempty"`
	ISOCode                  *string              `json:"iso_code,omitempty"`
	DialCode                 string               `json:"dial_code,omitempty"`
	Region                   string               `json:"region,omitempty"`
	OriginCountry            string               `json:"origin_country"`
	Currency                 string               `json:"currency"`
	RatePerMinute            *float64             `json:"rate_per_minute,omitempty"`
	MinRatePerMinute         float64              `json:"min_rate_per_minute,omitempty"`
	MaxRatePerMinute         float64              `json:"max_rate_per_minute,omitempty"`
	RateDisplay              string               `json:"rate_display,omitempty"`
	NumberType               string               `json:"number_type,omitempty"`
	RateCalculatorURL        string               `json:"rate_calculator_url,omitempty"`
	SharedDialCodeCountries  []SharedCountryEntry `json:"shared_dial_code_countries,omitempty"`
	Reason                   string               `json:"reason,omitempty"`
}

// SupportResult matches Dialhard's check_destination_support output shape.
type SupportResult struct {
	Callable          bool                 `json:"callable"`
	Query             string               `json:"query,omitempty"`
	Country           *string              `json:"country"`
	ISOCode           *string              `json:"iso_code"`
	DialCode          *string              `json:"dial_code"`
	Region            string               `json:"region,omitempty"`
	RateDisplay       string               `json:"rate_display,omitempty"`
	Currency          string               `json:"currency,omitempty"`
	MatchingCountries []SharedCountryEntry `json:"matching_countries,omitempty"`
	Reason            string               `json:"reason,omitempty"`
}

// DialerLinkResult matches Dialhard's get_dialer_link output shape.
type DialerLinkResult struct {
	PhoneNumber  string `json:"phone_number"`
	DialerURL    string `json:"dialer_url"`
	AutoDial     bool   `json:"auto_dial"`
	Instructions string `json:"instructions"`
}

// KBResult matches Dialhard's search_dialhard_kb output shape.
type KBResult struct {
	Query       string   `json:"query"`
	Source      string   `json:"source"`
	ResultCount int      `json:"result_count"`
	Results     []string `json:"results"`
	Sources     []string `json:"sources"`
}

// ToolDefinition describes an authenticated Dialhard tool from GET /api/mcp/v1/tools.
type ToolDefinition struct {
	Name         string         `json:"name"`
	Title        string         `json:"title,omitempty"`
	Description  string         `json:"description,omitempty"`
	InputSchema  map[string]any `json:"inputSchema,omitempty"`
	OutputSchema map[string]any `json:"outputSchema,omitempty"`
	Annotations  map[string]any `json:"annotations,omitempty"`
}

// ToolsCatalogResponse is returned by GET /api/mcp/v1/tools.
type ToolsCatalogResponse struct {
	Enabled bool             `json:"enabled"`
	Scopes  []string         `json:"scopes"`
	Tools   []ToolDefinition `json:"tools"`
}

// EventDefinition describes a subscribable session event from GET /api/mcp/v1/events.
type EventDefinition struct {
	Name          string         `json:"name"`
	Description   string         `json:"description"`
	Delivery      []string       `json:"delivery"`
	InputSchema   map[string]any `json:"inputSchema,omitempty"`
	PayloadSchema map[string]any `json:"payloadSchema,omitempty"`
}

// LookupCallingRate queries Dialhard's public calling rate endpoints directly (no auth required).
func (c *Client) LookupCallingRate(ctx context.Context, destination, originCountry, currency string) (*RateResult, error) {
	rawDest := strings.TrimSpace(destination)
	isISO := IsValidISO(rawDest)
	isE164 := IsValidE164(rawDest)
	if !isISO && !isE164 {
		return nil, &APIError{
			Status:  400,
			Code:    "invalid_params",
			Message: "destination must be a 2-letter ISO country code (e.g. 'JP') or strict E.164 phone number (e.g. '+81312345678').",
		}
	}

	origin := "US"
	if strings.TrimSpace(originCountry) != "" {
		if !IsValidISO(strings.TrimSpace(originCountry)) {
			return nil, &APIError{Status: 400, Code: "invalid_params", Message: "origin_country must be a 2-letter ISO country code."}
		}
		origin = strings.ToUpper(strings.TrimSpace(originCountry))
	}

	cur := "USD"
	if strings.TrimSpace(currency) != "" {
		if !IsSupportedCurrency(currency) {
			return nil, &APIError{
				Status:  400,
				Code:    "invalid_params",
				Message: "currency must be one of: " + strings.Join(SupportedCurrencies, ", ") + ".",
			}
		}
		cur = strings.ToUpper(strings.TrimSpace(currency))
	}

	if isE164 {
		quote, err := c.fetchPublicNumberQuote(ctx, rawDest, origin, cur)
		if err != nil {
			var apiErr *APIError
			if errors.As(err, &apiErr) && apiErr.Status == 400 {
				return nil, apiErr
			}
			// Fall back to country range catalog on transient quote endpoint issues.
		} else if quote != nil {
			return quote, nil
		}
	}

	catalog, err := c.fetchPublicRates(ctx, origin, cur)
	if err != nil {
		return nil, err
	}

	var matches []rateCatalogEntry
	if isISO {
		iso := strings.ToUpper(rawDest)
		for _, entry := range catalog.Countries {
			if strings.EqualFold(entry.ISOCode, iso) {
				matches = append(matches, entry)
			}
		}
	} else {
		matches = matchByLongestPhoneCode(catalog.Countries, rawDest[1:])
	}

	resolvedOrigin := origin
	if catalog.From != "" {
		resolvedOrigin = catalog.From
	}
	resolvedCur := cur
	if catalog.Currency != "" {
		resolvedCur = catalog.Currency
	}

	primary := pickPrimaryMatch(matches)
	if primary == nil {
		return &RateResult{
			Supported:     false,
			Destination:   rawDest,
			OriginCountry: resolvedOrigin,
			Currency:      resolvedCur,
			Reason:        "Destination is not currently in Dialhard's callable rate catalog.",
		}, nil
	}

	calcURL, _ := url.Parse(c.BaseURL + "/rate-calculator")
	q := calcURL.Query()
	if isE164 {
		q.Set("phone_number", rawDest)
	} else {
		q.Set("country", primary.ISOCode)
	}
	calcURL.RawQuery = q.Encode()

	isSharedE164 := isE164 && len(matches) > 1
	minRate := matches[0].MinRate
	maxRate := matches[0].MaxRate
	countryNames := make([]string, 0, len(matches))
	shared := make([]SharedCountryEntry, 0, len(matches))
	for _, m := range matches {
		if m.MinRate < minRate {
			minRate = m.MinRate
		}
		if m.MaxRate > maxRate {
			maxRate = m.MaxRate
		}
		countryNames = append(countryNames, m.Country)
		shared = append(shared, SharedCountryEntry{Country: m.Country, ISOCode: m.ISOCode})
	}

	res := &RateResult{
		Supported:         true,
		InputType:         "iso_code",
		RateType:          "country_range",
		Destination:       primary.ISOCode,
		Country:           primary.Country,
		DialCode:          "+" + primary.PhoneCode,
		Region:            primary.Region,
		OriginCountry:     resolvedOrigin,
		Currency:          resolvedCur,
		MinRatePerMinute:  minRate,
		MaxRatePerMinute:  maxRate,
		RateDisplay:       formatRateDisplay(primary.RateDisplay),
		RateCalculatorURL: calcURL.String(),
	}
	if isE164 {
		res.InputType = "e164"
		res.Destination = rawDest
	}
	if isSharedE164 {
		res.Country = strings.Join(countryNames, " / ")
		res.ISOCode = nil
	} else {
		iso := primary.ISOCode
		res.ISOCode = &iso
	}
	if len(matches) > 1 {
		res.SharedDialCodeCountries = shared
	}
	return res, nil
}

// CheckDestinationSupport checks whether Dialhard supports calling a country by name, ISO, or prefix.
func (c *Client) CheckDestinationSupport(ctx context.Context, destination string) (*SupportResult, error) {
	raw := strings.TrimSpace(destination)
	if len(raw) < 1 || len(raw) > 64 || !destinationQueryRe.MatchString(raw) {
		return nil, &APIError{
			Status:  400,
			Code:    "invalid_params",
			Message: "destination must be a country name, 2-letter ISO code, or dialing prefix.",
		}
	}

	catalog, err := c.fetchPublicRates(ctx, "US", "USD")
	if err != nil {
		return nil, err
	}

	var matches []rateCatalogEntry
	if IsValidISO(raw) {
		iso := strings.ToUpper(raw)
		for _, entry := range catalog.Countries {
			if strings.EqualFold(entry.ISOCode, iso) {
				matches = append(matches, entry)
			}
		}
	}

	if len(matches) == 0 && dialingPrefixRe.MatchString(raw) {
		digits := strings.TrimPrefix(raw, "+")
		for _, entry := range catalog.Countries {
			if entry.PhoneCode == digits {
				matches = append(matches, entry)
			}
		}
		if len(matches) == 0 {
			matches = matchByLongestPhoneCode(catalog.Countries, digits)
		}
	}

	if len(matches) == 0 {
		needle := normalizeCountryName(raw)
		for _, entry := range catalog.Countries {
			if normalizeCountryName(entry.Country) == needle {
				matches = append(matches, entry)
			}
		}
		if len(matches) == 0 {
			for _, entry := range catalog.Countries {
				if strings.HasPrefix(normalizeCountryName(entry.Country), needle) {
					matches = append(matches, entry)
				}
			}
		}
		if len(matches) == 0 && len(needle) >= 3 {
			for _, entry := range catalog.Countries {
				if strings.Contains(normalizeCountryName(entry.Country), needle) {
					matches = append(matches, entry)
				}
			}
		}
	}

	primary := pickPrimaryMatch(matches)
	if primary == nil {
		return &SupportResult{
			Callable: false,
			Query:    raw,
			Reason:   "Destination not found in Dialhard's callable destinations catalog.",
		}, nil
	}

	country := primary.Country
	iso := primary.ISOCode
	dialCode := "+" + primary.PhoneCode
	cur := catalog.Currency
	if cur == "" {
		cur = "USD"
	}
	res := &SupportResult{
		Callable:    true,
		Country:     &country,
		ISOCode:     &iso,
		DialCode:    &dialCode,
		Region:      primary.Region,
		RateDisplay: formatRateDisplay(primary.RateDisplay),
		Currency:    cur,
	}
	if len(matches) > 1 {
		res.MatchingCountries = make([]SharedCountryEntry, 0, len(matches))
		for _, m := range matches {
			res.MatchingCountries = append(res.MatchingCountries, SharedCountryEntry{
				Country:  m.Country,
				ISOCode:  m.ISOCode,
				DialCode: "+" + m.PhoneCode,
			})
		}
	}
	return res, nil
}

// GetDialerLink constructs a prefilled browser dialer link locally without triggering automatic calling.
func (c *Client) GetDialerLink(phoneNumber string) (*DialerLinkResult, error) {
	if !IsValidE164(phoneNumber) {
		return nil, &APIError{
			Status:  400,
			Code:    "invalid_params",
			Message: "phone_number must be a valid E.164 phone number (e.g. '+81312345678') with no spaces or extra parameters.",
		}
	}
	baseURL, err := config.ValidateBaseURL(c.BaseURL)
	if err != nil {
		return nil, &APIError{Status: 400, Code: "invalid_base_url", Message: err.Error()}
	}
	u, err := url.Parse(baseURL + "/calls")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("phone_number", phoneNumber)
	u.RawQuery = q.Encode()

	return &DialerLinkResult{
		PhoneNumber:  phoneNumber,
		DialerURL:    u.String(),
		AutoDial:     false,
		Instructions: "Open this link in your browser to review the prefilled number and place the call manually in Dialhard.",
	}, nil
}

// SearchKB searches Dialhard's public product knowledge base directly via POST /api/mcp/v1/product_knowledge.
func (c *Client) SearchKB(ctx context.Context, query string, maxResults int) (*KBResult, error) {
	trimmed := strings.TrimSpace(query)
	runeLen := utf8.RuneCountInString(trimmed)
	if runeLen < 2 || runeLen > 500 || strings.ContainsRune(trimmed, '\x00') {
		return nil, &APIError{
			Status:  400,
			Code:    "invalid_params",
			Message: "query must be between 2 and 500 characters without null bytes.",
		}
	}
	if maxResults == 0 {
		maxResults = 5
	}
	if maxResults < 1 || maxResults > 10 {
		return nil, &APIError{
			Status:  400,
			Code:    "invalid_params",
			Message: "max_results must be an integer between 1 and 10.",
		}
	}

	bodyBytes, err := json.Marshal(map[string]any{
		"query":       trimmed,
		"max_results": maxResults,
	})
	if err != nil {
		return nil, err
	}

	baseURL, err := config.ValidateBaseURL(c.BaseURL)
	if err != nil {
		return nil, &APIError{Status: 400, Code: "invalid_base_url", Message: err.Error()}
	}

	reqCtx, cancel := context.WithTimeout(ctx, publicTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, baseURL+"/api/mcp/v1/product_knowledge", bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", c.UserAgent)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, &APIError{Status: 502, Code: "upstream_error", Message: "Unable to reach Dialhard knowledge base search upstream."}
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, &APIError{
			Status:     429,
			Code:       "rate_limited",
			Message:    "Too many searches. Please retry later.",
			RetryAfter: resp.Header.Get("Retry-After"),
		}
	}

	raw, err := readBounded(resp.Body, maxKBBytes)
	if err != nil {
		return nil, &APIError{Status: 502, Code: "upstream_error", Message: "Dialhard knowledge base response exceeded size limit."}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, parseUpstreamError(resp.StatusCode, resp.Header, raw, "Dialhard knowledge base search failed.")
	}

	var payload struct {
		Chunks []struct {
			Key  string `json:"key"`
			Text string `json:"text"`
		} `json:"chunks"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, &APIError{Status: 502, Code: "upstream_error", Message: "Dialhard knowledge base search returned invalid JSON."}
	}

	chunks := payload.Chunks
	if len(chunks) > maxResults {
		chunks = chunks[:maxResults]
	}
	results := make([]string, 0, len(chunks))
	sources := make([]string, 0, len(chunks))
	for _, ch := range chunks {
		results = append(results, ch.Text)
		sources = append(sources, ch.Key)
	}

	return &KBResult{
		Query:       trimmed,
		Source:      "workspace-kb",
		ResultCount: len(chunks),
		Results:     results,
		Sources:     sources,
	}, nil
}

// ListTools fetches the authenticated tool catalog directly from GET /api/mcp/v1/tools.
func (c *Client) ListTools(ctx context.Context) (*ToolsCatalogResponse, error) {
	raw, err := c.doAuthenticated(ctx, http.MethodGet, "/api/mcp/v1/tools", nil, publicTimeout)
	if err != nil {
		return nil, err
	}
	var out ToolsCatalogResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, &APIError{Status: 502, Code: "upstream_error", Message: "Dialhard tool catalog returned invalid JSON."}
	}
	return &out, nil
}

// CallTool invokes any Dialhard Assistant tool directly via POST /api/mcp/v1/tools/{name}.
func (c *Client) CallTool(ctx context.Context, name string, args map[string]any) (any, error) {
	if !toolNameRe.MatchString(name) {
		return nil, &APIError{Status: 400, Code: "unknown_tool", Message: fmt.Sprintf("Unknown tool '%s'.", name)}
	}
	if args == nil {
		args = map[string]any{}
	}
	payload := map[string]any{"arguments": args}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	if len(bodyBytes) > maxBodyBytes {
		return nil, &APIError{
			Status:  413,
			Code:    "payload_too_large",
			Message: fmt.Sprintf("Request body exceeds %d bytes.", maxBodyBytes),
		}
	}

	raw, err := c.doAuthenticated(ctx, http.MethodPost, "/api/mcp/v1/tools/"+url.PathEscape(name), bodyBytes, authTimeout)
	if err != nil {
		return nil, err
	}
	var envelope struct {
		Result any `json:"result"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, &APIError{Status: 502, Code: "upstream_error", Message: "Dialhard tool response returned invalid JSON."}
	}
	return envelope.Result, nil
}

// ListEvents fetches subscribable session events via GET /api/mcp/v1/events.
func (c *Client) ListEvents(ctx context.Context) ([]EventDefinition, error) {
	raw, err := c.doAuthenticated(ctx, http.MethodGet, "/api/mcp/v1/events", nil, publicTimeout)
	if err != nil {
		return nil, err
	}
	var out struct {
		Events []EventDefinition `json:"events"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, &APIError{Status: 502, Code: "upstream_error", Message: "Dialhard events catalog returned invalid JSON."}
	}
	return out.Events, nil
}

// SubscribeEvent creates or refreshes a webhook event subscription via POST /api/mcp/v1/events/subscribe.
func (c *Client) SubscribeEvent(ctx context.Context, reqBody map[string]any) (any, error) {
	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}
	if len(bodyBytes) > maxBodyBytes {
		return nil, &APIError{Status: 413, Code: "payload_too_large", Message: fmt.Sprintf("Request body exceeds %d bytes.", maxBodyBytes)}
	}
	raw, err := c.doAuthenticated(ctx, http.MethodPost, "/api/mcp/v1/events/subscribe", bodyBytes, authTimeout)
	if err != nil {
		return nil, err
	}
	var envelope struct {
		Result any `json:"result"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, &APIError{Status: 502, Code: "upstream_error", Message: "Dialhard events backend returned invalid JSON."}
	}
	if envelope.Result != nil {
		return envelope.Result, nil
	}
	var generic any
	_ = json.Unmarshal(raw, &generic)
	return generic, nil
}

// UnsubscribeEvent removes an event subscription via POST /api/mcp/v1/events/unsubscribe.
func (c *Client) UnsubscribeEvent(ctx context.Context, reqBody map[string]any) error {
	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return err
	}
	_, err = c.doAuthenticated(ctx, http.MethodPost, "/api/mcp/v1/events/unsubscribe", bodyBytes, publicTimeout)
	return err
}

func (c *Client) doAuthenticated(ctx context.Context, method, path string, body []byte, timeout time.Duration) ([]byte, error) {
	if strings.TrimSpace(c.Token) == "" {
		return nil, &APIError{
			Status:  401,
			Code:    "unauthorized",
			Message: "Authentication required. Run `dialhard auth login`, `dialhard auth token`, or set DIALHARD_TOKEN.",
		}
	}

	raw, status, headers, err := c.sendAuthenticatedOnce(ctx, method, path, body, timeout)
	if err != nil {
		return nil, err
	}
	if status == http.StatusUnauthorized && c.Refresher != nil {
		newToken, refreshErr := c.Refresher(ctx)
		if refreshErr == nil && strings.TrimSpace(newToken) != "" {
			c.Token = strings.TrimSpace(newToken)
			raw, status, headers, err = c.sendAuthenticatedOnce(ctx, method, path, body, timeout)
			if err != nil {
				return nil, err
			}
		}
	}

	if status == http.StatusUnauthorized {
		return nil, parseUpstreamError(status, headers, raw, "Invalid or expired Dialhard Bearer token. Run `dialhard auth login` or update your token.")
	}
	if status < 200 || status >= 300 {
		return nil, parseUpstreamError(status, headers, raw, fmt.Sprintf("Dialhard API returned HTTP %d.", status))
	}
	return raw, nil
}

func (c *Client) sendAuthenticatedOnce(ctx context.Context, method, path string, body []byte, timeout time.Duration) ([]byte, int, http.Header, error) {
	baseURL, err := config.ValidateBaseURL(c.BaseURL)
	if err != nil {
		return nil, 0, nil, &APIError{Status: 400, Code: "invalid_base_url", Message: err.Error()}
	}

	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(reqCtx, method, baseURL+path, reader)
	if err != nil {
		return nil, 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("User-Agent", c.UserAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, 0, nil, &APIError{Status: 502, Code: "upstream_error", Message: "Unable to reach Dialhard API: " + err.Error()}
	}
	defer resp.Body.Close()

	raw, err := readBounded(resp.Body, maxResponseBytes)
	if err != nil {
		return nil, resp.StatusCode, resp.Header, &APIError{Status: 502, Code: "upstream_error", Message: "Dialhard API response exceeded size limit."}
	}
	return raw, resp.StatusCode, resp.Header, nil
}

func (c *Client) fetchPublicNumberQuote(ctx context.Context, phoneNumber, origin, currency string) (*RateResult, error) {
	ratesBase, err := config.ValidateBaseURL(c.RatesBaseURL)
	if err != nil {
		return nil, &APIError{Status: 400, Code: "invalid_rates_url", Message: err.Error()}
	}
	u, err := url.Parse(ratesBase + "/v1/rates/quote")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("phone_number", phoneNumber)
	q.Set("from", origin)
	q.Set("currency", currency)
	u.RawQuery = q.Encode()

	reqCtx, cancel := context.WithTimeout(ctx, publicTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.UserAgent)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := readBounded(resp.Body, maxResponseBytes)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode == http.StatusBadRequest {
		var errPayload struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &errPayload)
		switch errPayload.Error {
		case "invalid_origin":
			return nil, &APIError{Status: 400, Code: "invalid_origin", Message: fmt.Sprintf("Unsupported origin_country '%s'.", origin)}
		case "invalid_currency":
			return nil, &APIError{Status: 400, Code: "invalid_currency", Message: fmt.Sprintf("Unsupported currency '%s'.", currency)}
		case "invalid_phone_number":
			msg := errPayload.Message
			if msg == "" {
				msg = "Invalid E.164 phone number."
			}
			return nil, &APIError{Status: 400, Code: "invalid_phone_number", Message: msg}
		default:
			msg := errPayload.Message
			if msg == "" {
				msg = "Invalid rate lookup parameters."
			}
			return nil, &APIError{Status: 400, Code: "invalid_params", Message: msg}
		}
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil
	}

	var quote struct {
		Supported               *bool                `json:"supported"`
		Exact                   bool                 `json:"exact"`
		RateType                string               `json:"rate_type"`
		Country                 string               `json:"country"`
		ISOCode                 *string              `json:"iso_code"`
		DialCode                string               `json:"dial_code"`
		Region                  string               `json:"region"`
		OriginCountry           string               `json:"origin_country"`
		Currency                string               `json:"currency"`
		MinRatePerMinute        float64              `json:"min_rate_per_minute"`
		MaxRatePerMinute        float64              `json:"max_rate_per_minute"`
		RatePerMinute           *float64             `json:"rate_per_minute"`
		RateDisplay             string               `json:"rate_display"`
		NumberType              string               `json:"number_type"`
		SharedDialCodeCountries []SharedCountryEntry `json:"shared_dial_code_countries"`
		Reason                  string               `json:"reason"`
	}
	if err := json.Unmarshal(raw, &quote); err != nil || quote.Supported == nil {
		return nil, nil
	}

	resOrigin := quote.OriginCountry
	if resOrigin == "" {
		resOrigin = origin
	}
	resCur := quote.Currency
	if resCur == "" {
		resCur = currency
	}

	if !*quote.Supported {
		reason := quote.Reason
		if reason == "" {
			reason = "Destination is not currently in Dialhard's callable rate catalog."
		}
		return &RateResult{
			Supported:     false,
			Destination:   phoneNumber,
			OriginCountry: resOrigin,
			Currency:      resCur,
			Reason:        reason,
		}, nil
	}

	calcURL, _ := url.Parse(c.BaseURL + "/rate-calculator")
	cq := calcURL.Query()
	cq.Set("phone_number", phoneNumber)
	calcURL.RawQuery = cq.Encode()

	rateType := quote.RateType
	if rateType == "" {
		if quote.Exact {
			rateType = "exact"
		} else {
			rateType = "country_range"
		}
	}

	res := &RateResult{
		Supported:         true,
		InputType:         "e164",
		RateType:          rateType,
		Destination:       phoneNumber,
		Country:           quote.Country,
		ISOCode:           quote.ISOCode,
		DialCode:          quote.DialCode,
		Region:            quote.Region,
		OriginCountry:     resOrigin,
		Currency:          resCur,
		MinRatePerMinute:  quote.MinRatePerMinute,
		MaxRatePerMinute:  quote.MaxRatePerMinute,
		RateDisplay:       formatRateDisplay(quote.RateDisplay),
		NumberType:        quote.NumberType,
		RateCalculatorURL: calcURL.String(),
	}
	if quote.Exact && quote.RatePerMinute != nil {
		res.RatePerMinute = quote.RatePerMinute
	}
	if len(quote.SharedDialCodeCountries) > 1 {
		res.SharedDialCodeCountries = quote.SharedDialCodeCountries
	}
	return res, nil
}

func (c *Client) fetchPublicRates(ctx context.Context, origin, currency string) (*rateCatalogResponse, error) {
	ratesBase, err := config.ValidateBaseURL(c.RatesBaseURL)
	if err != nil {
		return nil, &APIError{Status: 400, Code: "invalid_rates_url", Message: err.Error()}
	}
	u, err := url.Parse(ratesBase + "/v1/rates")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("from", origin)
	q.Set("currency", currency)
	u.RawQuery = q.Encode()

	reqCtx, cancel := context.WithTimeout(ctx, publicTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.UserAgent)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, &APIError{Status: 502, Code: "upstream_error", Message: "Unable to reach Dialhard public rate catalog."}
	}
	defer resp.Body.Close()

	raw, err := readBounded(resp.Body, maxResponseBytes)
	if err != nil {
		return nil, &APIError{Status: 502, Code: "upstream_error", Message: "Dialhard public rate catalog response exceeded size limit."}
	}
	if resp.StatusCode == http.StatusBadRequest {
		return nil, parseUpstreamError(resp.StatusCode, resp.Header, raw, "Invalid rate lookup parameters.")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &APIError{
			Status:  resp.StatusCode,
			Code:    "upstream_error",
			Message: fmt.Sprintf("Dialhard public rate catalog returned HTTP %d.", resp.StatusCode),
		}
	}

	var data rateCatalogResponse
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, &APIError{Status: 502, Code: "upstream_error", Message: "Dialhard public rate catalog returned invalid JSON."}
	}
	if data.Countries == nil {
		return nil, &APIError{Status: 502, Code: "upstream_error", Message: "Dialhard public rate catalog returned an unexpected shape."}
	}
	return &data, nil
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient != nil {
		if c.HTTPClient.CheckRedirect == nil {
			cp := *c.HTTPClient
			cp.CheckRedirect = noRedirect
			return &cp
		}
		return c.HTTPClient
	}
	return &http.Client{CheckRedirect: noRedirect}
}

func readBounded(r io.Reader, limit int64) ([]byte, error) {
	limited := io.LimitReader(r, limit+1)
	b, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errors.New("response body too large")
	}
	return b, nil
}

func parseUpstreamError(status int, headers http.Header, raw []byte, fallback string) *APIError {
	var parsed struct {
		Error   string `json:"error"`
		Message string `json:"message"`
		Reason  string `json:"reason"`
	}
	_ = json.Unmarshal(raw, &parsed)
	code := parsed.Error
	if code == "" {
		switch status {
		case http.StatusUnauthorized:
			code = "unauthorized"
		case http.StatusForbidden:
			code = "forbidden"
		case http.StatusTooManyRequests:
			code = "rate_limited"
		case http.StatusBadRequest:
			code = "invalid_params"
		default:
			code = "api_error"
		}
	}
	msg := parsed.Message
	if msg == "" {
		msg = fallback
	}
	return &APIError{
		Status:     status,
		Code:       code,
		Message:    msg,
		RetryAfter: headers.Get("Retry-After"),
		Reason:     parsed.Reason,
	}
}
