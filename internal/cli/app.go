package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/dialhard/dialhard-cli/internal/auth"
	"github.com/dialhard/dialhard-cli/internal/client"
	"github.com/dialhard/dialhard-cli/internal/config"
	"github.com/dialhard/dialhard-cli/internal/version"
)

// App holds CLI I/O streams and injectable dependencies for testing.
type App struct {
	Stdin       io.Reader
	Stdout      io.Writer
	Stderr      io.Writer
	Store       *config.Store
	OpenBrowser func(string) error
	NewClient   func(baseURL, ratesURL, token string) *client.Client
	NewOAuth    func(baseURL string) *auth.OAuthClient
}

// NewApp creates a production CLI app bound to standard streams and XDG config storage.
func NewApp() *App {
	store, _ := config.DefaultStore()
	return &App{
		Stdin:       os.Stdin,
		Stdout:      os.Stdout,
		Stderr:      os.Stderr,
		Store:       store,
		OpenBrowser: auth.OpenBrowser,
		NewClient:   client.New,
		NewOAuth:    auth.NewOAuthClient,
	}
}

type globalOptions struct {
	JSON     bool
	BaseURL  string
	RatesURL string
	Version  bool
	Help     bool
}

// Run parses global flags, dispatches the subcommand, and returns the process exit code.
func (a *App) Run(ctx context.Context, args []string) int {
	opts, rest, err := extractGlobalFlags(args)
	if err != nil {
		return a.fail(opts.JSON, err)
	}

	if opts.Version {
		if opts.JSON {
			_ = a.printJSON(map[string]string{
				"version": version.Version,
				"commit":  version.Commit,
				"date":    version.Date,
			})
		} else {
			fmt.Fprintf(a.Stdout, "dialhard %s (%s, %s)\n", version.Version, version.Commit, version.Date)
		}
		return 0
	}

	if len(rest) == 0 || (opts.Help && len(rest) == 0) {
		a.printRootHelp()
		return 0
	}

	cmd := rest[0]
	subArgs := rest[1:]
	if cmd == "help" {
		if len(subArgs) == 0 {
			a.printRootHelp()
			return 0
		}
		a.printCommandHelp(subArgs[0])
		return 0
	}
	if opts.Help || hasHelpFlag(subArgs) {
		a.printCommandHelp(cmd)
		return 0
	}

	var runErr error
	switch cmd {
	case "rate":
		runErr = a.cmdRate(ctx, opts, subArgs)
	case "support":
		runErr = a.cmdSupport(ctx, opts, subArgs)
	case "link":
		runErr = a.cmdLink(ctx, opts, subArgs)
	case "kb":
		runErr = a.cmdKB(ctx, opts, subArgs)
	case "auth":
		runErr = a.cmdAuth(ctx, opts, subArgs)
	case "tools":
		runErr = a.cmdTools(ctx, opts, subArgs)
	case "call":
		runErr = a.cmdCall(ctx, opts, subArgs)
	case "account":
		runErr = a.cmdAccount(ctx, opts, subArgs)
	case "dial":
		runErr = a.cmdDial(ctx, opts, subArgs)
	case "session":
		runErr = a.cmdSession(ctx, opts, subArgs)
	case "numbers":
		runErr = a.cmdNumbers(ctx, opts, subArgs)
	case "calls":
		runErr = a.cmdCalls(ctx, opts, subArgs)
	case "voicemails":
		runErr = a.cmdVoicemails(ctx, opts, subArgs)
	case "callbacks":
		runErr = a.cmdCallbacks(ctx, opts, subArgs)
	case "followups":
		runErr = a.cmdFollowups(ctx, opts, subArgs)
	case "sms":
		runErr = a.cmdSMS(ctx, opts, subArgs)
	case "contacts":
		runErr = a.cmdContacts(ctx, opts, subArgs)
	case "routing":
		runErr = a.cmdRouting(ctx, opts, subArgs)
	case "lifecycle":
		runErr = a.cmdLifecycle(ctx, opts, subArgs)
	case "briefing":
		runErr = a.cmdBriefing(ctx, opts, subArgs)
	case "automations":
		runErr = a.cmdAutomations(ctx, opts, subArgs)
	case "events":
		runErr = a.cmdEvents(ctx, opts, subArgs)
	default:
		runErr = fmt.Errorf("unknown command %q (run `dialhard --help` to see available commands)", cmd)
	}

	if runErr != nil {
		return a.fail(opts.JSON, runErr)
	}
	return 0
}

func extractGlobalFlags(args []string) (globalOptions, []string, error) {
	var opts globalOptions
	rest := make([]string, 0, len(args))
	passthrough := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if passthrough {
			rest = append(rest, arg)
			continue
		}
		if arg == "--" {
			passthrough = true
			rest = append(rest, arg)
			continue
		}
		switch {
		case arg == "--json":
			// Preserve `--json '{...}'` as a payload flag for commands that accept JSON arguments.
			if len(rest) > 0 && i+1 < len(args) && strings.HasPrefix(strings.TrimSpace(args[i+1]), "{") {
				rest = append(rest, arg)
			} else {
				opts.JSON = true
			}
		case strings.HasPrefix(arg, "--json={"):
			rest = append(rest, arg)
		case arg == "--version" || arg == "-v":
			if len(rest) == 0 {
				opts.Version = true
			} else {
				rest = append(rest, arg)
			}
		case arg == "--help" || arg == "-h":
			opts.Help = true
		case arg == "--base-url":
			if len(rest) == 0 {
				if i+1 >= len(args) {
					return opts, nil, errors.New("--base-url requires a value")
				}
				i++
				opts.BaseURL = args[i]
			} else {
				rest = append(rest, arg)
			}
		case strings.HasPrefix(arg, "--base-url="):
			if len(rest) == 0 {
				opts.BaseURL = strings.TrimPrefix(arg, "--base-url=")
			} else {
				rest = append(rest, arg)
			}
		case arg == "--rates-url":
			if len(rest) == 0 {
				if i+1 >= len(args) {
					return opts, nil, errors.New("--rates-url requires a value")
				}
				i++
				opts.RatesURL = args[i]
			} else {
				rest = append(rest, arg)
			}
		case strings.HasPrefix(arg, "--rates-url="):
			if len(rest) == 0 {
				opts.RatesURL = strings.TrimPrefix(arg, "--rates-url=")
			} else {
				rest = append(rest, arg)
			}
		default:
			rest = append(rest, arg)
		}
	}
	return opts, rest, nil
}

func hasHelpFlag(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "-h" || a == "--help" {
			return true
		}
	}
	return false
}

// buildPublicClient constructs a zero-auth client without loading or refreshing stored credentials.
func (a *App) buildPublicClient(opts globalOptions) (*client.Client, error) {
	baseURL, err := config.ValidateBaseURL(config.ResolveBaseURL(opts.BaseURL, nil))
	if err != nil {
		return nil, fmt.Errorf("invalid base URL: %w", err)
	}
	ratesURL, err := config.ValidateBaseURL(config.ResolveRatesURL(opts.RatesURL))
	if err != nil {
		return nil, fmt.Errorf("invalid rates URL: %w", err)
	}
	factory := a.NewClient
	if factory == nil {
		factory = client.New
	}
	return factory(baseURL, ratesURL, ""), nil
}

func (a *App) buildClient(ctx context.Context, opts globalOptions) (*client.Client, *config.Credentials, error) {
	ratesURL, err := config.ValidateBaseURL(config.ResolveRatesURL(opts.RatesURL))
	if err != nil {
		return nil, nil, fmt.Errorf("invalid rates URL: %w", err)
	}

	envToken := strings.TrimSpace(os.Getenv("DIALHARD_TOKEN"))
	if envToken != "" {
		// Never inherit a previously stored credentials.json BaseURL when using DIALHARD_TOKEN.
		baseURL, err := config.ValidateBaseURL(config.ResolveBaseURL(opts.BaseURL, nil))
		if err != nil {
			return nil, nil, fmt.Errorf("invalid base URL: %w", err)
		}
		factory := a.NewClient
		if factory == nil {
			factory = client.New
		}
		return factory(baseURL, ratesURL, envToken), &config.Credentials{}, nil
	}

	creds, err := a.loadCredentials()
	if err != nil {
		return nil, nil, err
	}
	rawBase := config.ResolveBaseURL(opts.BaseURL, creds)
	baseURL, err := config.ValidateBaseURL(rawBase)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid base URL: %w", err)
	}

	var token string
	originMatches := creds != nil && creds.AccessToken != "" && creds.BaseURL != "" && config.SameOrigin(baseURL, creds.BaseURL)
	if creds != nil && creds.AccessToken != "" && !originMatches {
		return nil, nil, fmt.Errorf("refusing to send stored credentials for %s to different origin %s (set DIALHARD_TOKEN or re-authenticate for this host)", sanitizeLine(creds.BaseURL), sanitizeLine(baseURL))
	}

	if originMatches {
		if creds.AuthKind == config.AuthKindOAuth && creds.IsExpired(time.Now().UTC()) && creds.RefreshToken != "" {
			if refreshed, refErr := a.refreshCredentials(ctx, baseURL, creds); refErr == nil {
				creds = refreshed
			}
		}
		token = strings.TrimSpace(creds.AccessToken)
	}

	factory := a.NewClient
	if factory == nil {
		factory = client.New
	}
	c := factory(baseURL, ratesURL, token)

	if originMatches && creds.AuthKind == config.AuthKindOAuth && creds.RefreshToken != "" {
		currentCreds := creds
		c.Refresher = func(rctx context.Context) (string, error) {
			updated, refErr := a.refreshCredentials(rctx, baseURL, currentCreds)
			if refErr != nil {
				return "", refErr
			}
			currentCreds = updated
			return updated.AccessToken, nil
		}
	}
	return c, creds, nil
}

func (a *App) loadCredentials() (*config.Credentials, error) {
	if a.Store == nil {
		store, err := config.DefaultStore()
		if err != nil {
			return &config.Credentials{}, nil
		}
		a.Store = store
	}
	return a.Store.Load()
}

func (a *App) refreshCredentials(ctx context.Context, baseURL string, creds *config.Credentials) (*config.Credentials, error) {
	oauthFactory := a.NewOAuth
	if oauthFactory == nil {
		oauthFactory = auth.NewOAuthClient
	}
	oauthClient := oauthFactory(baseURL)
	updated, err := oauthClient.Refresh(ctx, creds)
	if err != nil {
		return nil, err
	}
	if a.Store != nil {
		_ = a.Store.Save(updated)
	}
	return updated, nil
}

func (a *App) printJSON(v any) error {
	enc := json.NewEncoder(a.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func (a *App) fail(asJSON bool, err error) int {
	var apiErr *client.APIError
	if asJSON {
		payload := map[string]any{"error": "cli_error", "message": err.Error()}
		if errors.As(err, &apiErr) {
			payload["status"] = apiErr.Status
			payload["error"] = apiErr.Code
			payload["message"] = apiErr.Message
			if apiErr.RetryAfter != "" {
				payload["retry_after"] = apiErr.RetryAfter
			}
			if apiErr.Reason != "" {
				payload["reason"] = apiErr.Reason
			}
		}
		enc := json.NewEncoder(a.Stderr)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(payload)
		return 1
	}
	fmt.Fprintf(a.Stderr, "error: %s\n", sanitizeLine(err.Error()))
	return 1
}

func (a *App) printRootHelp() {
	fmt.Fprint(a.Stdout, `dialhard — Direct CLI for Dialhard telephony (zero MCP ceremony)

Usage:
  dialhard <command> [subcommand] [flags]

Public commands (no login required):
  rate <ISO|E164>         Look up calling rates (--from US --currency USD)
  support <destination>   Check whether a country/prefix is callable
  link <+E164>            Build a prefilled browser dialer link (--open to launch)
  kb <query>              Search Dialhard product knowledge base (--max 5)

Authentication:
  auth login              Sign in with OAuth 2.1 + PKCE in your browser
  auth token              Store a dh_mcp_... Personal Access Token
  auth status             Show active credentials and granted scopes
  auth refresh            Refresh stored OAuth access token
  auth logout             Revoke and clear stored credentials

Direct tool execution (all 49+ Assistant tools):
  tools                   List available tools and scopes (--schema <name>)
  call <tool> [flags]     Call any tool directly via REST (--arg k=v, --json '{...}', --stdin)

Domain commands:
  account                 Inspect balance, lines, and unread counts
  dial <+E164>            Start a fluid call or open browser dialer (--open)
  session <action>        Control live calls (state, dtmf, add, handover, route, end)
  numbers <action>        Manage numbers (list, online, offline, search, release)
  calls <action>          Inspect calls (list, transcript, recording, cost, delete)
  voicemails <action>     List or read voicemails (list, read)
  callbacks <action>      Manage callback requests (list, update)
  followups <action>      Manage actionable follow-ups (list, update)
  sms <action>            List, read, quote, or send SMS (list, read, send)
  contacts <action>       Search or upsert contacts (search, upsert)
  routing <action>        Inbound routing, receptionist, IVR, targets, blocks, modules, agents
  lifecycle <action>      Validate, simulate, export, apply, versions, rollback, eval
  briefing <action>       Configure scheduled owner briefings
  automations <action>    Manage post-call automations
  events <action>         List, subscribe, unsubscribe session events

Global flags (pass --base-url and --rates-url before the subcommand):
  --json                  Print machine-readable JSON output
  --base-url <url>        Override Dialhard API base URL (default: https://dialhard.com)
  --rates-url <url>       Override public rates API base URL (default: https://embed.dialhard.com)
  -v, --version           Print version information
  -h, --help              Show help for a command

Run 'dialhard help <command>' for detailed usage.
`)
}

func (a *App) printCommandHelp(cmd string) {
	switch cmd {
	case "rate":
		fmt.Fprint(a.Stdout, "Usage: dialhard rate <ISO|E164> [--from US] [--currency USD] [--json]\n")
	case "support":
		fmt.Fprint(a.Stdout, "Usage: dialhard support <country|ISO|+prefix> [--json]\n")
	case "link":
		fmt.Fprint(a.Stdout, "Usage: dialhard link <+E164> [--open] [--json]\n")
	case "kb":
		fmt.Fprint(a.Stdout, "Usage: dialhard kb <query> [--max 5] [--json]\n")
	case "auth":
		fmt.Fprint(a.Stdout, `Usage:
  dialhard auth login [--scopes "account:read ..."] [--no-browser]
  dialhard auth token [--stdin]
  dialhard auth status [--json]
  dialhard auth refresh [--json]
  dialhard auth logout [--json]
`)
	case "tools":
		fmt.Fprint(a.Stdout, "Usage: dialhard tools [--schema <tool_name>] [--json]\n")
	case "call":
		fmt.Fprint(a.Stdout, `Usage: dialhard call <tool_name> [--arg key=value ...] [--json '{"key":"value"}'] [--stdin]

Invoke any Dialhard Assistant tool directly via POST /api/mcp/v1/tools/<tool_name>.
Flag values in --arg are auto-typed (true/false, integers, JSON objects/arrays, or strings).
Prefix with string: to force string typing (e.g. --arg digits=string:1234).
`)
	case "dial":
		fmt.Fprint(a.Stdout, `Usage:
  dialhard dial <+E164> --open
  dialhard dial <+E164> [--mode callback_phone|devices] [--target-id N] [--from +E164]
                        [--human-label LABEL] [--dest-label LABEL]
                        [--balance-source user|team] [--team-id N]
                        [--transcribe] [--lang multi] [--json]
`)
	case "session":
		fmt.Fprint(a.Stdout, `Usage:
  dialhard session state <session_id> [--after-seq N]
  dialhard session dtmf <session_id> <digits> [--participant-id ID]
  dialhard session add <session_id> --role pstn|agent|recorder|transcriber [--to +E164] [--agent-key KEY] [--prompt TEXT] [--greeting TEXT] [--lang CODE] [--label LABEL] [--max-seconds N] [--beep=true|false]
  dialhard session handover <session_id> --from ID --to ID [--keep-listening]
  dialhard session route <session_id> --listener ID --hears id1,id2
  dialhard session end <session_id> [--participant-id ID] [--reason REASON]
`)
	case "sms":
		fmt.Fprint(a.Stdout, `Usage:
  dialhard sms list [--limit 20]
  dialhard sms read <+E164> [--limit 30] [--mark-read]
  dialhard sms send <+E164> <message> [--from +E164] [--idempotency-key KEY] [--dry-run]
`)
	case "contacts":
		fmt.Fprint(a.Stdout, `Usage:
  dialhard contacts search [query] [--category work|family|friends|other] [--limit 25]
  dialhard contacts upsert <+E164> <name> [--category CAT] [--label TEXT] [--notes TEXT]
`)
	case "numbers":
		fmt.Fprint(a.Stdout, `Usage:
  dialhard numbers list
  dialhard numbers online <phone_number_or_id>
  dialhard numbers offline <phone_number_or_id>
  dialhard numbers search <country_code> [--type local|mobile|toll_free] [--area-code CODE] [--locality CITY] [--sms-required] [--limit N]
  dialhard numbers release <phone_number> --confirmed
`)
	case "calls":
		fmt.Fprint(a.Stdout, `Usage:
  dialhard calls list [--direction inbound|outbound] [--status STATUS] [--caller +E164] [--outcome NAME] [--since ISO8601] [--limit N]
  dialhard calls transcript [--session-id UUID | --call-id ID]
  dialhard calls recording [--session-id UUID | --call-id ID]
  dialhard calls cost [--session-id UUID | --call-id ID]
  dialhard calls delete [--session-id UUID | --call-id ID] --targets t1,t2
`)
	case "voicemails":
		fmt.Fprint(a.Stdout, `Usage:
  dialhard voicemails list [--unheard-only] [--phone-number-id ID] [--query Q] [--limit N]
  dialhard voicemails read <voicemail_id> [--mark-heard]
`)
	case "callbacks":
		fmt.Fprint(a.Stdout, `Usage:
  dialhard callbacks list [--status STATUS] [--limit N]
  dialhard callbacks update <callback_request_id> <status>
`)
	case "followups":
		fmt.Fprint(a.Stdout, `Usage:
  dialhard followups list [--status STATUS] [--priority P] [--outcome NAME] [--phone-number NUM] [--caller NUM] [--since ISO8601] [--limit N]
  dialhard followups update <follow_up_id> [--arg key=value ...] [--json '{...}']
`)
	case "routing":
		fmt.Fprint(a.Stdout, `Usage:
  dialhard routing get <phone_number>
  dialhard routing receptionist [--arg key=value ...] [--json '{...}'] [--stdin]
  dialhard routing menu [--arg key=value ...] [--json '{...}'] [--stdin]
  dialhard routing targets [--phone-number NUM]
  dialhard routing block [--arg key=value ...] [--json '{...}']
  dialhard routing knowledge [--arg key=value ...] [--json '{...}'] [--stdin]
  dialhard routing calendar [--arg key=value ...] [--json '{...}'] [--stdin]
  dialhard routing modules get <phone_number>
  dialhard routing modules set <phone_number> [--recording=true|false] [--transcription=true|false] [--lang multi]
  dialhard routing tools [--arg key=value ...] [--json '{...}'] [--stdin]
  dialhard routing agents
`)
	case "lifecycle":
		fmt.Fprint(a.Stdout, `Usage:
  dialhard lifecycle validate <phone_number>
  dialhard lifecycle simulate <phone_number> [--from +E164] [--at ISO8601] [--dtmf DIGIT]
  dialhard lifecycle export <phone_number>
  dialhard lifecycle apply [--arg key=value ...] [--json '{...}'] [--stdin]
  dialhard lifecycle versions <phone_number>
  dialhard lifecycle rollback <phone_number> <version_id> [--dry-run]
  dialhard lifecycle eval [--arg key=value ...] [--json '{...}'] [--stdin]
  dialhard lifecycle emergency-disable [--phone-number NUM | --all-lines] --confirmed [--fallback DISP] [--pause-webhook-tools] [--reason TEXT]
`)
	case "briefing":
		fmt.Fprint(a.Stdout, "Usage: dialhard briefing configure [--arg key=value ...] [--json '{...}'] [--stdin]\n")
	case "automations":
		fmt.Fprint(a.Stdout, "Usage: dialhard automations manage [--arg key=value ...] [--json '{...}'] [--stdin]\n")
	case "events":
		fmt.Fprint(a.Stdout, `Usage:
  dialhard events list
  dialhard events subscribe --name EVENT --url HTTPS_URL [--secret-stdin | --secret-file PATH] [--phone-number NUM] [--ttl-ms N]
  dialhard events unsubscribe [--id SUB_ID | --name EVENT --url HTTPS_URL [--phone-number NUM]]
  dialhard events subscriptions [--arg key=value ...] [--json '{...}']
`)
	default:
		a.printRootHelp()
	}
}
