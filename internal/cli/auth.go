package cli

import (
	"bufio"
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

func (a *App) cmdAuth(ctx context.Context, opts globalOptions, args []string) error {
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
		return a.cmdAuthStatus(ctx, opts)
	case "refresh":
		return a.cmdAuthRefresh(ctx, opts)
	case "logout":
		return a.cmdAuthLogout(ctx, opts)
	default:
		return fmt.Errorf("unknown auth subcommand %q (expected: login, token, status, refresh, logout)", args[0])
	}
}

func (a *App) cmdAuthLogin(ctx context.Context, opts globalOptions, args []string) error {
	fs := flag.NewFlagSet("auth login", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	scopes := fs.String("scopes", "", "Space-separated scopes to request (defaults to all offered)")
	noBrowser := fs.Bool("no-browser", false, "Print authorization URL instead of opening a browser")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		return err
	}

	creds, err := a.loadCredentials()
	if err != nil {
		return err
	}
	baseURL := config.ResolveBaseURL(opts.BaseURL, creds)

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
			if *noBrowser {
				fmt.Fprintf(a.Stderr, "Open this URL to authorize Dialhard CLI:\n%s\n", authURL)
			} else {
				fmt.Fprintf(a.Stderr, "Opening browser for Dialhard authorization...\nIf it does not open, visit:\n%s\n", authURL)
			}
		},
	})
	if err != nil {
		return err
	}
	if err := a.Store.Save(newCreds); err != nil {
		return err
	}

	summary := map[string]any{
		"authenticated": true,
		"auth_kind":     string(newCreds.AuthKind),
		"base_url":      newCreds.BaseURL,
		"scope":         newCreds.Scope,
		"token_hint":    config.TokenHint(newCreds.AccessToken),
		"config_path":   a.Store.Path,
	}
	if !newCreds.ExpiresAt.IsZero() {
		summary["expires_at"] = newCreds.ExpiresAt.UTC().Format(time.RFC3339)
	}
	if opts.JSON {
		return a.printJSON(summary)
	}
	fmt.Fprintf(a.Stdout, "Signed in via OAuth 2.1 (%s)\nScopes: %s\nSaved to: %s\n", newCreds.BaseURL, newCreds.Scope, a.Store.Path)
	return nil
}

func (a *App) cmdAuthToken(ctx context.Context, opts globalOptions, args []string) error {
	fs := flag.NewFlagSet("auth token", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fromStdin := fs.Bool("stdin", false, "Read token from standard input")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return errors.New("do not pass tokens as command-line arguments; pipe via --stdin or enter when prompted")
	}

	var token string
	if *fromStdin {
		raw, err := io.ReadAll(io.LimitReader(a.Stdin, 4096))
		if err != nil {
			return err
		}
		token = strings.TrimSpace(string(raw))
	} else {
		fmt.Fprint(a.Stderr, "Paste Dialhard Personal Access Token (dh_mcp_...): ")
		reader := bufio.NewReader(a.Stdin)
		line, err := reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		token = strings.TrimSpace(line)
	}
	if token == "" {
		return errors.New("token cannot be empty")
	}
	if strings.ContainsAny(token, " \t\r\n") {
		return errors.New("token must not contain whitespace")
	}

	existing, err := a.loadCredentials()
	if err != nil {
		return err
	}
	baseURL := config.ResolveBaseURL(opts.BaseURL, existing)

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
	c := cFactory(baseURL, config.ResolveRatesURL(opts.RatesURL), token)
	catalog, err := c.ListTools(ctx)
	if err != nil {
		return fmt.Errorf("token verification failed: %w", err)
	}
	creds.Scope = strings.Join(catalog.Scopes, " ")

	if err := a.Store.Save(creds); err != nil {
		return err
	}
	out := map[string]any{
		"authenticated": true,
		"auth_kind":     string(creds.AuthKind),
		"base_url":      baseURL,
		"scopes":        catalog.Scopes,
		"tool_count":    len(catalog.Tools),
		"token_hint":    config.TokenHint(token),
		"config_path":   a.Store.Path,
	}
	if opts.JSON {
		return a.printJSON(out)
	}
	fmt.Fprintf(a.Stdout, "Saved verified token (%s)\nScopes: %s (%d tools)\nConfig: %s\n",
		config.TokenHint(token), strings.Join(catalog.Scopes, ", "), len(catalog.Tools), a.Store.Path)
	return nil
}

func (a *App) cmdAuthStatus(ctx context.Context, opts globalOptions) error {
	creds, err := a.loadCredentials()
	if err != nil {
		return err
	}
	baseURL := config.ResolveBaseURL(opts.BaseURL, creds)
	envTok := strings.TrimSpace(os.Getenv("DIALHARD_TOKEN"))

	status := map[string]any{
		"authenticated": false,
		"source":        "none",
		"base_url":      baseURL,
		"config_path":   a.Store.Path,
	}

	var activeToken string
	if envTok != "" {
		activeToken = envTok
		status["authenticated"] = true
		status["source"] = "env:DIALHARD_TOKEN"
		status["token_hint"] = config.TokenHint(envTok)
	} else if creds != nil && creds.AccessToken != "" {
		activeToken = creds.AccessToken
		status["authenticated"] = true
		status["source"] = "credentials_file"
		status["auth_kind"] = string(creds.AuthKind)
		status["token_hint"] = config.TokenHint(creds.AccessToken)
		if creds.Scope != "" {
			status["scope"] = creds.Scope
		}
		if !creds.ExpiresAt.IsZero() {
			status["expires_at"] = creds.ExpiresAt.UTC().Format(time.RFC3339)
			status["expired"] = creds.IsExpired(time.Now().UTC())
		}
	}

	if activeToken != "" {
		c, _, err := a.buildClient(ctx, opts)
		if err == nil {
			if cat, listErr := c.ListTools(ctx); listErr == nil {
				status["verified"] = true
				status["enabled"] = cat.Enabled
				status["scopes"] = cat.Scopes
				status["tool_count"] = len(cat.Tools)
			} else {
				status["verified"] = false
				status["verify_error"] = listErr.Error()
			}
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
		status["source"], baseURL, status["token_hint"])
	if scopes, ok := status["scopes"].([]string); ok {
		fmt.Fprintf(a.Stdout, "Scopes:        %s (%v tools)\n", strings.Join(scopes, ", "), status["tool_count"])
	} else if scope, ok := status["scope"].(string); ok && scope != "" {
		fmt.Fprintf(a.Stdout, "Scopes:        %s\n", scope)
	}
	if vErr, ok := status["verify_error"].(string); ok {
		fmt.Fprintf(a.Stdout, "Verification:  failed (%s)\n", vErr)
	}
	return nil
}

func (a *App) cmdAuthRefresh(ctx context.Context, opts globalOptions) error {
	creds, err := a.loadCredentials()
	if err != nil {
		return err
	}
	if creds == nil || creds.AuthKind != config.AuthKindOAuth || creds.RefreshToken == "" {
		return errors.New("no refreshable OAuth token stored; run `dialhard auth login`")
	}
	baseURL := config.ResolveBaseURL(opts.BaseURL, creds)
	updated, err := a.refreshCredentials(ctx, baseURL, creds)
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

func (a *App) cmdAuthLogout(ctx context.Context, opts globalOptions) error {
	creds, err := a.loadCredentials()
	if err != nil {
		return err
	}
	revoked := false
	if creds != nil && creds.AuthKind == config.AuthKindOAuth && creds.AccessToken != "" {
		baseURL := config.ResolveBaseURL(opts.BaseURL, creds)
		oauthFactory := a.NewOAuth
		if oauthFactory == nil {
			oauthFactory = auth.NewOAuthClient
		}
		if err := oauthFactory(baseURL).Revoke(ctx, creds); err == nil {
			revoked = true
		}
	}
	if err := a.Store.Clear(); err != nil {
		return err
	}
	if opts.JSON {
		return a.printJSON(map[string]any{"logged_out": true, "revoked": revoked})
	}
	fmt.Fprintln(a.Stdout, "Cleared stored Dialhard credentials.")
	return nil
}

var defaultClientFactory = func(baseURL, ratesURL, token string) *client.Client {
	return client.New(baseURL, ratesURL, token)
}
