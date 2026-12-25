package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/dialhard/dialhard-cli/internal/auth"
	"github.com/dialhard/dialhard-cli/internal/client"
	"github.com/dialhard/dialhard-cli/internal/config"
)

func (a *App) cmdAuth(ctx context.Context, opts *globalOptions, args []string) error {
	if len(args) == 0 {
		a.printCommandHelp("auth")
		return nil
	}
	switch args[0] {
	case "login":
		return a.cmdAuthLogin(ctx, opts, args[1:])
	case "token":
		return a.cmdAuthToken(ctx, opts, args[1:])
	case "status":
		return a.cmdAuthStatus(ctx, opts, args[1:])
	case "refresh":
		return a.cmdAuthRefresh(ctx, opts, args[1:])
	case "logout":
		return a.cmdAuthLogout(ctx, opts, args[1:])
	default:
		return fmt.Errorf("unknown auth subcommand %q (expected: login, token, status, refresh, logout)", args[0])
	}
}

func (a *App) cmdAuthLogin(ctx context.Context, opts *globalOptions, args []string) error {
	fs := flag.NewFlagSet("auth login", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	scopes := fs.String("scopes", "", "Space-separated scopes to request (defaults to all offered)")
	noBrowser := fs.Bool("no-browser", false, "Print authorization URL instead of opening a browser")
	if _, err := parseFlags(fs, opts, args); err != nil {
		return err
	}

	store, err := a.ensureStore()
	if err != nil {
		return err
	}
	baseURL, err := config.ValidateBaseURL(config.ResolveBaseURL(opts.BaseURL, nil))
	if err != nil {
		return fmt.Errorf("invalid base URL: %w", err)
	}

	oauthFactory := a.NewOAuth
	if oauthFactory == nil {
		oauthFactory = auth.NewOAuthClient
	}
	oauthClient := oauthFactory(baseURL)
	if a.OpenBrowser != nil {
		oauthClient.OpenURL = a.OpenBrowser
	}

	newCreds, err := oauthClient.Login(ctx, auth.LoginOptions{
		Scopes:    *scopes,
		NoBrowser: *noBrowser,
		OnAuthorize: func(authURL string) {
			safeURL := sanitizeLine(authURL)
			if *noBrowser {
				fmt.Fprintf(a.Stderr, "Open this URL to authorize Dialhard CLI:\n%s\n", safeURL)
			} else {
				fmt.Fprintf(a.Stderr, "Opening browser for Dialhard authorization...\nIf it does not open, visit:\n%s\n", safeURL)
			}
		},
	})
	if err != nil {
		return err
	}
	if err := store.Save(newCreds); err != nil {
		return err
	}

	summary := map[string]any{
		"authenticated": true,
		"auth_kind":     string(newCreds.AuthKind),
		"base_url":      newCreds.BaseURL,
		"scope":         newCreds.Scope,
		"token_hint":    config.TokenHint(newCreds.AccessToken),
		"config_path":   store.Path,
	}
	if !newCreds.ExpiresAt.IsZero() {
		summary["expires_at"] = newCreds.ExpiresAt.UTC().Format(time.RFC3339)
	}
	if opts.JSON {
		return a.printJSON(summary)
	}
	fmt.Fprintf(a.Stdout, "Signed in via OAuth 2.1 (%s)\nScopes: %s\nSaved to: %s\n",
		sanitizeLine(newCreds.BaseURL), sanitizeLine(newCreds.Scope), sanitizeLine(store.Path))
	return nil
}

func (a *App) cmdAuthToken(ctx context.Context, opts *globalOptions, args []string) error {
	fs := flag.NewFlagSet("auth token", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fromStdin := fs.Bool("stdin", false, "Read token from standard input")
	pos, err := parseFlags(fs, opts, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return errors.New("do not pass tokens as command-line arguments; pipe via --stdin or enter when prompted")
	}

	store, err := a.ensureStore()
	if err != nil {
		return err
	}

	var token string
	if *fromStdin {
		raw, err := io.ReadAll(io.LimitReader(a.Stdin, 4096))
		if err != nil {
			return err
		}
		token = strings.TrimSpace(string(raw))
	} else {
		token, err = readSecretLine(a.Stdin, a.Stderr, "Paste Dialhard Personal Access Token (dh_mcp_...): ")
		if err != nil {
			return err
		}
	}
	if token == "" {
		return errors.New("token cannot be empty")
	}
	if strings.ContainsAny(token, " \t\r\n") {
		return errors.New("token must not contain whitespace")
	}

	// Do not inherit a stale creds.BaseURL when saving a new PAT.
	baseURL, err := config.ValidateBaseURL(config.ResolveBaseURL(opts.BaseURL, nil))
	if err != nil {
		return fmt.Errorf("invalid base URL: %w", err)
	}
	ratesURL, err := config.ValidateBaseURL(config.ResolveRatesURL(opts.RatesURL))
	if err != nil {
		return fmt.Errorf("invalid rates URL: %w", err)
	}

	creds := &config.Credentials{
		AuthKind:    config.AuthKindPAT,
		BaseURL:     baseURL,
		AccessToken: token,
		TokenType:   "Bearer",
	}

	// Verify the token directly against GET /api/mcp/v1/tools before saving.
	cFactory := a.NewClient
	if cFactory == nil {
		cFactory = defaultClientFactory
	}
	c := cFactory(baseURL, ratesURL, token)
	catalog, err := c.ListTools(ctx)
	if err != nil {
		return fmt.Errorf("token verification failed: %w", err)
	}
	creds.Scope = strings.Join(catalog.Scopes, " ")

	if err := store.Save(creds); err != nil {
		return err
	}
	out := map[string]any{
		"authenticated": true,
		"auth_kind":     string(creds.AuthKind),
		"base_url":      baseURL,
		"scopes":        catalog.Scopes,
		"tool_count":    len(catalog.Tools),
		"token_hint":    config.TokenHint(token),
		"config_path":   store.Path,
	}
	if opts.JSON {
		return a.printJSON(out)
	}
	fmt.Fprintf(a.Stdout, "Saved verified token (%s)\nScopes: %s (%d tools)\nConfig: %s\n",
		config.TokenHint(token), sanitizeLine(strings.Join(catalog.Scopes, ", ")), len(catalog.Tools), sanitizeLine(store.Path))
	return nil
}

func (a *App) cmdAuthStatus(ctx context.Context, opts *globalOptions, args []string) error {
	if _, err := parseNoFlags(opts, args); err != nil {
		return err
	}
	envTok := strings.TrimSpace(os.Getenv("DIALHARD_TOKEN"))
	var creds *config.Credentials
	var configPath string
	if envTok != "" {
		if store, err := a.ensureStore(); err == nil {
			configPath = store.Path
		}
	} else {
		store, err := a.ensureStore()
		if err != nil {
			return err
		}
		configPath = store.Path
		creds, err = store.Load()
		if err != nil {
			return err
		}
	}
	rawBase := config.ResolveBaseURL(opts.BaseURL, creds)
	if envTok != "" {
		rawBase = config.ResolveBaseURL(opts.BaseURL, nil)
	}
	baseURL, err := config.ValidateBaseURL(rawBase)
	if err != nil {
		return fmt.Errorf("invalid base URL: %w", err)
	}

	status := map[string]any{
		"authenticated": false,
		"source":        "none",
		"base_url":      baseURL,
		"config_path":   configPath,
	}

	var canVerify bool
	if envTok != "" {
		canVerify = true
		status["authenticated"] = true
		status["source"] = "env:DIALHARD_TOKEN"
		status["token_hint"] = config.TokenHint(envTok)
	} else if creds != nil && creds.AccessToken != "" {
		status["authenticated"] = true
		status["source"] = "credentials_file"
		status["auth_kind"] = string(creds.AuthKind)
		status["token_hint"] = config.TokenHint(creds.AccessToken)
		if creds.BaseURL != "" {
			status["credential_base_url"] = creds.BaseURL
		}
		if creds.Scope != "" {
			status["scope"] = creds.Scope
		}
		if !creds.ExpiresAt.IsZero() {
			status["expires_at"] = creds.ExpiresAt.UTC().Format(time.RFC3339)
			status["expired"] = creds.IsExpired(time.Now().UTC())
		}
		canVerify = creds.BaseURL != "" && config.SameOrigin(baseURL, creds.BaseURL)
		if !canVerify {
			status["verified"] = false
			status["verify_error"] = fmt.Sprintf("stored credentials belong to %s, not %s", creds.BaseURL, baseURL)
		}
	}

	if canVerify {
		c, _, buildErr := a.buildClient(ctx, opts)
		if buildErr == nil {
			if cat, listErr := c.ListTools(ctx); listErr == nil {
				status["verified"] = true
				status["enabled"] = cat.Enabled
				status["scopes"] = cat.Scopes
				status["tool_count"] = len(cat.Tools)
			} else {
				status["verified"] = false
				status["verify_error"] = listErr.Error()
			}
		} else {
			status["verified"] = false
			status["verify_error"] = buildErr.Error()
		}
	}

	if opts.JSON {
		return a.printJSON(status)
	}
	if status["authenticated"] != true {
		fmt.Fprintf(a.Stdout, "Not signed in (public tools still work: rate, support, link, kb).\nRun `dialhard auth login` or `dialhard auth token`.\n")
		return nil
	}
	fmt.Fprintf(a.Stdout, "Authenticated: yes (%s)\nBase URL:      %s\nToken:         %s\n",
		sanitizeLine(fmt.Sprint(status["source"])), sanitizeLine(baseURL), sanitizeLine(fmt.Sprint(status["token_hint"])))
	if scopes, ok := status["scopes"].([]string); ok {
		fmt.Fprintf(a.Stdout, "Scopes:        %s (%v tools)\n", sanitizeLine(strings.Join(scopes, ", ")), status["tool_count"])
	} else if scope, ok := status["scope"].(string); ok && scope != "" {
		fmt.Fprintf(a.Stdout, "Scopes:        %s\n", sanitizeLine(scope))
	}
	if vErr, ok := status["verify_error"].(string); ok {
		fmt.Fprintf(a.Stdout, "Verification:  failed (%s)\n", sanitizeLine(vErr))
	}
	return nil
}

func (a *App) cmdAuthRefresh(ctx context.Context, opts *globalOptions, args []string) error {
	if _, err := parseNoFlags(opts, args); err != nil {
		return err
	}
	store, err := a.ensureStore()
	if err != nil {
		return err
	}
	creds, err := store.Load()
	if err != nil {
		return err
	}
	if creds == nil || creds.AuthKind != config.AuthKindOAuth || creds.RefreshToken == "" {
		return errors.New("no refreshable OAuth token stored; run `dialhard auth login`")
	}
	baseURL, err := config.ValidateBaseURL(config.ResolveBaseURL(opts.BaseURL, creds))
	if err != nil {
		return fmt.Errorf("invalid base URL: %w", err)
	}
	if creds.BaseURL == "" || !config.SameOrigin(baseURL, creds.BaseURL) {
		return fmt.Errorf("refusing to refresh credentials for %s against different origin %s", sanitizeLine(creds.BaseURL), sanitizeLine(baseURL))
	}
	updated, err := a.refreshCredentials(ctx, creds.BaseURL, creds)
	if err != nil {
		return err
	}
	out := map[string]any{
		"refreshed":  true,
		"token_hint": config.TokenHint(updated.AccessToken),
		"scope":      updated.Scope,
	}
	if !updated.ExpiresAt.IsZero() {
		out["expires_at"] = updated.ExpiresAt.UTC().Format(time.RFC3339)
	}
	if opts.JSON {
		return a.printJSON(out)
	}
	fmt.Fprintf(a.Stdout, "Refreshed OAuth access token (%s).\n", config.TokenHint(updated.AccessToken))
	return nil
}

func (a *App) cmdAuthLogout(ctx context.Context, opts *globalOptions, args []string) error {
	if _, err := parseNoFlags(opts, args); err != nil {
		return err
	}
	store, err := a.ensureStore()
	if err != nil {
		return err
	}
	creds, loadErr := store.Load()
	revoked := false
	var revokeErr error
	if loadErr != nil {
		revokeErr = loadErr
	} else if creds != nil && creds.AuthKind == config.AuthKindOAuth && (creds.AccessToken != "" || creds.RefreshToken != "") {
		baseURL, err := config.ValidateBaseURL(config.ResolveBaseURL(opts.BaseURL, creds))
		if err != nil {
			revokeErr = err
		} else if creds.BaseURL == "" || !config.SameOrigin(baseURL, creds.BaseURL) {
			revokeErr = fmt.Errorf("stored credentials belong to %s, not %s", creds.BaseURL, baseURL)
		} else {
			oauthFactory := a.NewOAuth
			if oauthFactory == nil {
				oauthFactory = auth.NewOAuthClient
			}
			if err := oauthFactory(creds.BaseURL).Revoke(ctx, creds); err == nil {
				revoked = true
			} else {
				revokeErr = err
			}
		}
	}
	if err := store.Clear(); err != nil {
		return err
	}
	if opts.JSON {
		out := map[string]any{"logged_out": true, "revoked": revoked}
		if revokeErr != nil {
			out["revoke_error"] = revokeErr.Error()
		}
		return a.printJSON(out)
	}
	if revokeErr != nil {
		fmt.Fprintf(a.Stdout, "Cleared local Dialhard credentials (server revocation failed: %s).\n", sanitizeLine(revokeErr.Error()))
		return nil
	}
	fmt.Fprintln(a.Stdout, "Cleared stored Dialhard credentials.")
	return nil
}

var defaultClientFactory = func(baseURL, ratesURL, token string) *client.Client {
	return client.New(baseURL, ratesURL, token)
}
