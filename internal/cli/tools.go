package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/dialhard/dialhard-cli/internal/client"
)

// PublicToolCatalog lists the 4 zero-auth public tools for `dialhard tools`.
var PublicToolCatalog = []client.ToolDefinition{
	{Name: "lookup_calling_rate", Title: "Lookup Dialhard calling rate", Description: "Look up per-minute calling rates by 2-letter ISO code or E.164 phone number."},
	{Name: "check_destination_support", Title: "Check destination support", Description: "Check whether Dialhard supports calling a country by name, ISO code, or prefix."},
	{Name: "get_dialer_link", Title: "Get browser dialer link", Description: "Build a prefilled https://dialhard.com/calls?phone_number=... link without auto-dialing."},
	{Name: "search_dialhard_kb", Title: "Search Dialhard KB", Description: "Search Dialhard product documentation, caller ID rules, captions coverage, and policies."},
}

func (a *App) cmdTools(ctx context.Context, opts *globalOptions, args []string) error {
	fs := flag.NewFlagSet("tools", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	schemaName := fs.String("schema", "", "Show full JSON input/output schema for a specific tool")
	if _, err := parseFlags(fs, opts, args); err != nil {
		return err
	}

	c, _, err := a.buildClient(ctx, opts)
	if err != nil {
		return err
	}

	var allTools []client.ToolDefinition
	allTools = append(allTools, PublicToolCatalog...)
	var scopes []string
	authenticated := false
	enabled := false

	if c.Token != "" {
		cat, err := c.ListTools(ctx)
		if err != nil {
			return err
		}
		authenticated = true
		enabled = cat.Enabled
		scopes = cat.Scopes
		allTools = append(allTools, cat.Tools...)
	}

	if *schemaName != "" {
		for _, t := range allTools {
			if t.Name == *schemaName {
				return a.printJSON(t)
			}
		}
		return fmt.Errorf("tool %q not found in available catalog", *schemaName)
	}

	if opts.JSON {
		return a.printJSON(map[string]any{
			"authenticated": authenticated,
			"enabled":       enabled,
			"scopes":        scopes,
			"count":         len(allTools),
			"tools":         allTools,
		})
	}

	tw := tabwriter.NewWriter(a.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "TOOL\tTITLE")
	for _, t := range allTools {
		fmt.Fprintf(tw, "%s\t%s\n", sanitizeLine(t.Name), sanitizeLine(t.Title))
	}
	_ = tw.Flush()
	if !authenticated {
		fmt.Fprintln(a.Stdout, "\nShowing 4 public tools. Sign in (`dialhard auth login` or `dialhard auth token`) to unlock Assistant tools.")
	} else {
		fmt.Fprintf(a.Stdout, "\n%d tools available (scopes: %s). Run `dialhard tools --schema <name>` for parameters.\n",
			len(allTools), sanitizeLine(strings.Join(scopes, ", ")))
	}
	return nil
}

func (a *App) cmdCall(ctx context.Context, opts *globalOptions, args []string) error {
	toolArgs, pos, err := parseToolArgumentsPositional(opts, args, a.Stdin)
	if err != nil {
		return err
	}
	if len(pos) < 1 {
		return errors.New("usage: dialhard call <tool_name> [--arg key=value ...] [--json '{...}'] [--stdin]")
	}
	if len(pos) > 1 {
		return fmt.Errorf("unexpected positional arguments: %s (use --arg key=value or --json '{...}')", strings.Join(pos[1:], " "))
	}
	return a.invokeTool(ctx, opts, pos[0], toolArgs)
}

func (a *App) invokeTool(ctx context.Context, opts *globalOptions, toolName string, toolArgs map[string]any) error {
	// Route the 4 public tools directly to their zero-auth endpoints without loading stored credentials.
	switch toolName {
	case "lookup_calling_rate":
		c, err := a.buildPublicClient(opts)
		if err != nil {
			return err
		}
		dest, _ := toolArgs["destination"].(string)
		origin, _ := toolArgs["origin_country"].(string)
		cur, _ := toolArgs["currency"].(string)
		res, err := c.LookupCallingRate(ctx, dest, origin, cur)
		if err != nil {
			return err
		}
		return a.printJSON(res)
	case "check_destination_support":
		c, err := a.buildPublicClient(opts)
		if err != nil {
			return err
		}
		dest, _ := toolArgs["destination"].(string)
		res, err := c.CheckDestinationSupport(ctx, dest)
		if err != nil {
			return err
		}
		return a.printJSON(res)
	case "get_dialer_link":
		c, err := a.buildPublicClient(opts)
		if err != nil {
			return err
		}
		num, _ := toolArgs["phone_number"].(string)
		res, err := c.GetDialerLink(num)
		if err != nil {
			return err
		}
		return a.printJSON(res)
	case "search_dialhard_kb":
		c, err := a.buildPublicClient(opts)
		if err != nil {
			return err
		}
		q, _ := toolArgs["query"].(string)
		maxRes := 5
		if v, ok := toolArgs["max_results"]; ok {
			switch n := v.(type) {
			case float64:
				maxRes = int(n)
			case int64:
				maxRes = int(n)
			case int:
				maxRes = n
			}
		}
		res, err := c.SearchKB(ctx, q, maxRes)
		if err != nil {
			return err
		}
		return a.printJSON(res)
	}

	c, _, err := a.buildClient(ctx, opts)
	if err != nil {
		return err
	}
	res, err := c.CallTool(ctx, toolName, toolArgs)
	if err != nil {
		return err
	}
	return a.printJSON(res)
}

type stringListFlag []string

func (s *stringListFlag) String() string { return strings.Join(*s, ",") }
func (s *stringListFlag) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func parseToolArguments(opts *globalOptions, args []string, stdin io.Reader) (map[string]any, error) {
	result, pos, err := parseToolArgumentsPositional(opts, args, stdin)
	if err != nil {
		return nil, err
	}
	if len(pos) > 0 {
		return nil, fmt.Errorf("unexpected positional arguments: %s (use --arg key=value or --json '{...}')", strings.Join(pos, " "))
	}
	return result, nil
}

func parseToolArgumentsPositional(opts *globalOptions, args []string, stdin io.Reader) (map[string]any, []string, error) {
	fs := flag.NewFlagSet("tool-args", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var kvFlags stringListFlag
	fs.Var(&kvFlags, "arg", "Tool argument as key=value (repeatable)")
	jsonPayload := fs.String("json", "", "Raw JSON object of tool arguments")
	useStdin := fs.Bool("stdin", false, "Read JSON object of tool arguments from stdin")

	// Disambiguate bare boolean `--json` output mode from `--json '{...}'` payload flag
	// without stealing values that belong to `--arg` or `--json`.
	filtered := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			filtered = append(filtered, args[i:]...)
			break
		}
		if arg == "--arg" || arg == "-arg" {
			filtered = append(filtered, arg)
			if i+1 < len(args) {
				i++
				filtered = append(filtered, args[i])
			}
			continue
		}
		if arg == "--json" {
			if i+1 >= len(args) || !strings.HasPrefix(strings.TrimSpace(args[i+1]), "{") {
				if opts != nil {
					opts.JSON = true
				}
				continue
			}
			filtered = append(filtered, arg, args[i+1])
			i++
			continue
		}
		filtered = append(filtered, arg)
	}

	pos, err := parseFlagsInterspersed(fs, filtered)
	if err != nil {
		return nil, nil, err
	}

	result := map[string]any{}

	if *useStdin {
		raw, err := io.ReadAll(io.LimitReader(stdin, 64*1024))
		if err != nil {
			return nil, nil, fmt.Errorf("read stdin: %w", err)
		}
		trimmed := strings.TrimSpace(string(raw))
		if trimmed != "" {
			if err := json.Unmarshal([]byte(trimmed), &result); err != nil {
				return nil, nil, fmt.Errorf("parse stdin JSON object: %w", err)
			}
		}
	}

	if strings.TrimSpace(*jsonPayload) != "" {
		var overlay map[string]any
		if err := json.Unmarshal([]byte(*jsonPayload), &overlay); err != nil {
			return nil, nil, fmt.Errorf("parse --json object: %w", err)
		}
		for k, v := range overlay {
			result[k] = v
		}
	}

	for _, kv := range kvFlags {
		key, rawVal, ok := strings.Cut(kv, "=")
		if !ok || strings.TrimSpace(key) == "" {
			return nil, nil, fmt.Errorf("invalid --arg %q: expected key=value", kv)
		}
		result[strings.TrimSpace(key)] = parseTypedValue(rawVal)
	}
	return result, pos, nil
}

func parseTypedValue(raw string) any {
	if strings.HasPrefix(raw, "string:") {
		return strings.TrimPrefix(raw, "string:")
	}
	if raw == "true" {
		return true
	}
	if raw == "false" {
		return false
	}
	if raw == "null" {
		return nil
	}
	// Preserve phone numbers (starting with '+') and leading-zero codes (e.g. "0123") as strings.
	if !strings.HasPrefix(raw, "+") && !(len(raw) > 1 && strings.HasPrefix(raw, "0")) {
		if i, err := strconv.ParseInt(raw, 10, 64); err == nil {
			return i
		}
	}
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		var parsed any
		if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
			return parsed
		}
	}
	return raw
}

// parseFlags registers the shared --json boolean flag on fs (unless already registered)
// and parses interspersed flags and positional arguments.
func parseFlags(fs *flag.FlagSet, opts *globalOptions, args []string) ([]string, error) {
	if opts != nil && fs.Lookup("json") == nil {
		fs.BoolVar(&opts.JSON, "json", opts.JSON, "Output machine-readable JSON")
	}
	return parseFlagsInterspersed(fs, args)
}

// parseNoFlags parses arguments for subcommands that only accept positional arguments
// (plus shared --json / --help flags and the `--` end-of-options delimiter).
func parseNoFlags(opts *globalOptions, args []string) ([]string, error) {
	fs := flag.NewFlagSet("args", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return parseFlags(fs, opts, args)
}

// parseFlagsInterspersed parses Go flag.FlagSet even when flags appear after positional arguments.
func parseFlagsInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	var flagArgs []string

	// Build lookup of known bool flags to avoid eating a positional argument as a bool flag value.
	boolFlags := map[string]bool{}
	fs.VisitAll(func(f *flag.Flag) {
		if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
			boolFlags[f.Name] = true
		}
	})

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && len(arg) > 1 {
			name := strings.TrimLeft(arg, "-")
			if eq := strings.IndexByte(name, '='); eq >= 0 {
				name = name[:eq]
			}
			if name == "h" || name == "help" {
				return nil, flag.ErrHelp
			}
			flagArgs = append(flagArgs, arg)
			if !strings.Contains(arg, "=") {
				if !boolFlags[name] && i+1 < len(args) {
					i++
					flagArgs = append(flagArgs, args[i])
				}
			}
		} else {
			positional = append(positional, arg)
		}
	}

	if err := fs.Parse(flagArgs); err != nil {
		return nil, err
	}
	positional = append(positional, fs.Args()...)
	return positional, nil
}
