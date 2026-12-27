package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

func (a *App) cmdAccount(ctx context.Context, opts *globalOptions, args []string) error {
	pos, err := parseNoFlags(opts, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return errors.New("usage: dialhard account [--json]")
	}
	return a.invokeTool(ctx, opts, "get_account_summary", map[string]any{})
}

func (a *App) cmdDial(ctx context.Context, opts *globalOptions, args []string) error {
	fs := flag.NewFlagSet("dial", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	openBrowser := fs.Bool("open", false, "Open prefilled browser dialer instead of starting a fluid session")
	mode := fs.String("mode", "", "Human join mode: callback_phone or devices")
	targetID := fs.Int("target-id", 0, "Verified ForwardTarget ID (required for callback_phone)")
	fromCallerID := fs.String("from", "", "Optional E.164 caller ID")
	humanLabel := fs.String("human-label", "", "Optional label for human participant")
	destLabel := fs.String("dest-label", "", "Optional label for far party")
	balanceSource := fs.String("balance-source", "", "Billing source: user or team")
	teamID := fs.Int("team-id", 0, "Team ID when balance-source is team")
	transcribe := fs.Bool("transcribe", false, "Attach server-side transcription module")
	lang := fs.String("lang", "", "Transcription language (default: multi)")

	pos, err := parseFlags(fs, opts, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 {
		return errors.New("usage: dialhard dial <+E164> [--open | --mode callback_phone --target-id N ...]")
	}
	toNumber := pos[0]

	if *openBrowser {
		c, err := a.buildPublicClient(opts)
		if err != nil {
			return err
		}
		linkRes, err := c.GetDialerLink(toNumber)
		if err != nil {
			return err
		}
		if a.OpenBrowser != nil {
			if err := a.OpenBrowser(linkRes.DialerURL); err != nil {
				return fmt.Errorf("open browser: %w", err)
			}
		}
		if opts.JSON {
			return a.printJSON(linkRes)
		}
		fmt.Fprintf(a.Stdout, "Opened Dialhard dialer for %s: %s\n", sanitizeLine(linkRes.PhoneNumber), sanitizeLine(linkRes.DialerURL))
		return nil
	}

	toolArgs := map[string]any{"to_number": toNumber}
	if *mode != "" {
		toolArgs["human_mode"] = *mode
	}
	if *targetID > 0 {
		toolArgs["human_forward_target_id"] = *targetID
	}
	if *fromCallerID != "" {
		toolArgs["from_caller_id"] = *fromCallerID
	}
	if *humanLabel != "" {
		toolArgs["human_label"] = *humanLabel
	}
	if *destLabel != "" {
		toolArgs["destination_label"] = *destLabel
	}
	if *balanceSource != "" {
		toolArgs["balance_source"] = *balanceSource
	}
	if *teamID > 0 {
		toolArgs["team_id"] = *teamID
	}
	if *transcribe {
		toolArgs["transcription_enabled"] = true
	}
	if *lang != "" {
		toolArgs["transcription_language"] = *lang
	}
	return a.invokeTool(ctx, opts, "start_fluid_call", toolArgs)
}

func (a *App) cmdSession(ctx context.Context, opts *globalOptions, args []string) error {
	if len(args) == 0 {
		a.printCommandHelp("session")
		return nil
	}
	switch args[0] {
	case "state":
		fs := flag.NewFlagSet("session state", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		afterSeq := fs.Int("after-seq", -1, "Return live transcript_events after this seq")
		pos, err := parseFlags(fs, opts, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 1 {
			return errors.New("usage: dialhard session state <session_id> [--after-seq N]")
		}
		toolArgs := map[string]any{"session_id": pos[0]}
		if *afterSeq >= 0 {
			toolArgs["after_transcript_seq"] = *afterSeq
		}
		return a.invokeTool(ctx, opts, "get_session_state", toolArgs)

	case "dtmf":
		fs := flag.NewFlagSet("session dtmf", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		participantID := fs.String("participant-id", "", "Optional target participant ID")
		pos, err := parseFlags(fs, opts, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 2 {
			return errors.New("usage: dialhard session dtmf <session_id> <digits> [--participant-id ID]")
		}
		toolArgs := map[string]any{"session_id": pos[0], "digits": pos[1]}
		if *participantID != "" {
			toolArgs["participant_id"] = *participantID
		}
		return a.invokeTool(ctx, opts, "send_session_dtmf", toolArgs)

	case "add":
		fs := flag.NewFlagSet("session add", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		role := fs.String("role", "", "Role: pstn, agent, recorder, transcriber")
		label := fs.String("label", "", "Participant label")
		toNum := fs.String("to", "", "E.164 destination (for role=pstn)")
		fromCID := fs.String("from", "", "Caller ID (for role=pstn)")
		agentKey := fs.String("agent-key", "", "Agent key (for role=agent)")
		prompt := fs.String("prompt", "", "Custom agent instructions")
		greeting := fs.String("greeting", "", "Spoken greeting")
		lang := fs.String("lang", "", "Language code")
		toolNames := fs.String("tools", "", "Comma-separated webhook tool names")
		hears := fs.String("hears", "", "Comma-separated participant IDs")
		maxSeconds := fs.Int("max-seconds", 0, "Max seconds for recorder/transcriber")
		beep := fs.String("beep", "", "Play recording beep (true|false)")
		pos, err := parseFlags(fs, opts, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 1 || *role == "" {
			return errors.New("usage: dialhard session add <session_id> --role pstn|agent|recorder|transcriber [flags]")
		}
		toolArgs := map[string]any{"session_id": pos[0], "role": *role}
		setIfNonEmpty(toolArgs, "label", *label)
		setIfNonEmpty(toolArgs, "to_number", *toNum)
		setIfNonEmpty(toolArgs, "from_caller_id", *fromCID)
		setIfNonEmpty(toolArgs, "agent_key", *agentKey)
		setIfNonEmpty(toolArgs, "prompt", *prompt)
		setIfNonEmpty(toolArgs, "greeting", *greeting)
		setIfNonEmpty(toolArgs, "language", *lang)
		if *toolNames != "" {
			toolArgs["tool_names"] = splitCSV(*toolNames)
		}
		if *hears != "" {
			toolArgs["hears"] = splitCSV(*hears)
		}
		if *maxSeconds > 0 {
			toolArgs["max_seconds"] = *maxSeconds
		}
		if *beep != "" {
			b, err := strconv.ParseBool(*beep)
			if err != nil {
				return fmt.Errorf("invalid --beep value %q", *beep)
			}
			toolArgs["beep"] = b
		}
		return a.invokeTool(ctx, opts, "add_session_participant", toolArgs)

	case "handover":
		fs := flag.NewFlagSet("session handover", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		from := fs.String("from", "", "Source participant ID")
		to := fs.String("to", "", "Target participant ID")
		keepListening := fs.Bool("keep-listening", false, "Stay muted as listener instead of disconnecting")
		pos, err := parseFlags(fs, opts, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 1 || *from == "" || *to == "" {
			return errors.New("usage: dialhard session handover <session_id> --from ID --to ID [--keep-listening]")
		}
		toolArgs := map[string]any{"session_id": pos[0], "from": *from, "to": *to}
		if *keepListening {
			toolArgs["keep_listening"] = true
		}
		return a.invokeTool(ctx, opts, "handover_session", toolArgs)

	case "route":
		fs := flag.NewFlagSet("session route", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		listener := fs.String("listener", "", "Listener participant ID")
		hears := fs.String("hears", "", "Comma-separated participant IDs listener should hear")
		pos, err := parseFlags(fs, opts, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 1 || *listener == "" {
			return errors.New("usage: dialhard session route <session_id> --listener ID --hears id1,id2")
		}
		return a.invokeTool(ctx, opts, "set_session_audio_route", map[string]any{
			"session_id": pos[0],
			"listener":   *listener,
			"hears":      splitCSV(*hears),
		})

	case "end":
		fs := flag.NewFlagSet("session end", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		participantID := fs.String("participant-id", "", "Remove single participant instead of ending session")
		reason := fs.String("reason", "", "Optional termination reason")
		pos, err := parseFlags(fs, opts, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 1 {
			return errors.New("usage: dialhard session end <session_id> [--participant-id ID] [--reason REASON]")
		}
		toolArgs := map[string]any{"session_id": pos[0]}
		setIfNonEmpty(toolArgs, "participant_id", *participantID)
		setIfNonEmpty(toolArgs, "reason", *reason)
		return a.invokeTool(ctx, opts, "end_session", toolArgs)

	default:
		return fmt.Errorf("unknown session subcommand %q (expected: state, dtmf, add, handover, route, end)", args[0])
	}
}

func (a *App) cmdNumbers(ctx context.Context, opts *globalOptions, args []string) error {
	if len(args) == 0 || args[0] == "list" || strings.HasPrefix(args[0], "-") {
		subArgs := args
		if len(args) > 0 && args[0] == "list" {
			subArgs = args[1:]
		}
		if _, err := parseNoFlags(opts, subArgs); err != nil {
			return err
		}
		return a.invokeTool(ctx, opts, "list_phone_numbers", map[string]any{})
	}
	switch args[0] {
	case "online":
		pos, err := parseNoFlags(opts, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 1 {
			return errors.New("usage: dialhard numbers online <phone_number_or_id>")
		}
		return a.invokeTool(ctx, opts, "set_line_availability", map[string]any{"phone_number": pos[0], "online": true})
	case "offline":
		pos, err := parseNoFlags(opts, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 1 {
			return errors.New("usage: dialhard numbers offline <phone_number_or_id>")
		}
		return a.invokeTool(ctx, opts, "set_line_availability", map[string]any{"phone_number": pos[0], "online": false})
	case "search":
		fs := flag.NewFlagSet("numbers search", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		numType := fs.String("type", "", "Number type")
		areaCode := fs.String("area-code", "", "Area code")
		locality := fs.String("locality", "", "City/locality")
		smsReq := fs.Bool("sms-required", false, "Require SMS capability")
		limit := fs.Int("limit", 0, "Max results")
		pos, err := parseFlags(fs, opts, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 1 {
			return errors.New("usage: dialhard numbers search <country_code> [flags]")
		}
		toolArgs := map[string]any{"country_code": strings.ToUpper(pos[0])}
		setIfNonEmpty(toolArgs, "number_type", *numType)
		setIfNonEmpty(toolArgs, "area_code", *areaCode)
		setIfNonEmpty(toolArgs, "locality", *locality)
		if *smsReq {
			toolArgs["sms_required"] = true
		}
		if *limit > 0 {
			toolArgs["limit"] = *limit
		}
		return a.invokeTool(ctx, opts, "search_available_numbers", toolArgs)
	case "release":
		fs := flag.NewFlagSet("numbers release", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		confirmed := fs.Bool("confirmed", false, "Confirm scheduled release")
		pos, err := parseFlags(fs, opts, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 1 {
			return errors.New("usage: dialhard numbers release <phone_number> --confirmed")
		}
		return a.invokeTool(ctx, opts, "schedule_number_release", map[string]any{
			"phone_number": pos[0],
			"confirmed":    *confirmed,
		})
	default:
		return fmt.Errorf("unknown numbers subcommand %q (expected: list, online, offline, search, release)", args[0])
	}
}

func (a *App) cmdCalls(ctx context.Context, opts *globalOptions, args []string) error {
	if len(args) == 0 || args[0] == "list" || strings.HasPrefix(args[0], "-") {
		subArgs := args
		if len(args) > 0 && args[0] == "list" {
			subArgs = args[1:]
		}
		fs := flag.NewFlagSet("calls list", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		direction := fs.String("direction", "", "inbound or outbound")
		status := fs.String("status", "", "Call status filter")
		caller := fs.String("caller", "", "Caller E.164 number")
		outcome := fs.String("outcome", "", "Outcome name filter")
		since := fs.String("since", "", "ISO-8601 start timestamp")
		limit := fs.Int("limit", 0, "Max rows")
		if _, err := parseFlags(fs, opts, subArgs); err != nil {
			return err
		}
		toolArgs := map[string]any{}
		setIfNonEmpty(toolArgs, "direction", *direction)
		setIfNonEmpty(toolArgs, "status", *status)
		setIfNonEmpty(toolArgs, "caller_number", *caller)
		setIfNonEmpty(toolArgs, "outcome_name", *outcome)
		setIfNonEmpty(toolArgs, "since", *since)
		if *limit > 0 {
			toolArgs["limit"] = *limit
		}
		return a.invokeTool(ctx, opts, "list_calls", toolArgs)
	}

	switch args[0] {
	case "transcript", "recording", "cost":
		toolName := map[string]string{
			"transcript": "get_call_transcript",
			"recording":  "get_call_recording",
			"cost":       "get_call_cost_breakdown",
		}[args[0]]
		toolArgs, err := parseCallRefFlags(opts, args[1:])
		if err != nil {
			return err
		}
		return a.invokeTool(ctx, opts, toolName, toolArgs)
	case "delete":
		fs := flag.NewFlagSet("calls delete", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		sessionID := fs.String("session-id", "", "Session UUID")
		callID := fs.Int("call-id", 0, "Call ID")
		targets := fs.String("targets", "", "Comma-separated artifact targets to delete")
		if _, err := parseFlags(fs, opts, args[1:]); err != nil {
			return err
		}
		toolArgs := map[string]any{}
		setIfNonEmpty(toolArgs, "session_id", *sessionID)
		if *callID > 0 {
			toolArgs["call_id"] = *callID
		}
		if *targets != "" {
			toolArgs["targets"] = splitCSV(*targets)
		}
		return a.invokeTool(ctx, opts, "delete_call_artifacts", toolArgs)
	default:
		return fmt.Errorf("unknown calls subcommand %q (expected: list, transcript, recording, cost, delete)", args[0])
	}
}

func (a *App) cmdVoicemails(ctx context.Context, opts *globalOptions, args []string) error {
	if len(args) == 0 || args[0] == "list" || strings.HasPrefix(args[0], "-") {
		subArgs := args
		if len(args) > 0 && args[0] == "list" {
			subArgs = args[1:]
		}
		fs := flag.NewFlagSet("voicemails list", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		unheard := fs.Bool("unheard-only", false, "Only unheard voicemails")
		phoneNumID := fs.Int("phone-number-id", 0, "Filter by phone number ID")
		query := fs.String("query", "", "Search transcript text")
		limit := fs.Int("limit", 0, "Max voicemails")
		if _, err := parseFlags(fs, opts, subArgs); err != nil {
			return err
		}
		toolArgs := map[string]any{}
		if *unheard {
			toolArgs["unheard_only"] = true
		}
		if *phoneNumID > 0 {
			toolArgs["phone_number_id"] = *phoneNumID
		}
		setIfNonEmpty(toolArgs, "query", *query)
		if *limit > 0 {
			toolArgs["limit"] = *limit
		}
		return a.invokeTool(ctx, opts, "list_voicemails", toolArgs)
	}
	if args[0] == "read" {
		fs := flag.NewFlagSet("voicemails read", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		markHeard := fs.Bool("mark-heard", false, "Mark voicemail as heard")
		pos, err := parseFlags(fs, opts, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 1 {
			return errors.New("usage: dialhard voicemails read <voicemail_id> [--mark-heard]")
		}
		id, err := strconv.Atoi(pos[0])
		if err != nil {
			return fmt.Errorf("voicemail_id must be an integer: %w", err)
		}
		toolArgs := map[string]any{"voicemail_id": id}
		if *markHeard {
			toolArgs["mark_heard"] = true
		}
		return a.invokeTool(ctx, opts, "read_voicemail", toolArgs)
	}
	return fmt.Errorf("unknown voicemails subcommand %q (expected: list, read)", args[0])
}

func (a *App) cmdCallbacks(ctx context.Context, opts *globalOptions, args []string) error {
	if len(args) == 0 || args[0] == "list" || strings.HasPrefix(args[0], "-") {
		subArgs := args
		if len(args) > 0 && args[0] == "list" {
			subArgs = args[1:]
		}
		fs := flag.NewFlagSet("callbacks list", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		status := fs.String("status", "", "Status filter")
		limit := fs.Int("limit", 0, "Max results")
		if _, err := parseFlags(fs, opts, subArgs); err != nil {
			return err
		}
		toolArgs := map[string]any{}
		setIfNonEmpty(toolArgs, "status", *status)
		if *limit > 0 {
			toolArgs["limit"] = *limit
		}
		return a.invokeTool(ctx, opts, "list_callback_requests", toolArgs)
	}
	if args[0] == "update" {
		pos, err := parseNoFlags(opts, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 2 {
			return errors.New("usage: dialhard callbacks update <callback_request_id> <status>")
		}
		id, err := strconv.Atoi(pos[0])
		if err != nil {
			return fmt.Errorf("callback_request_id must be an integer: %w", err)
		}
		return a.invokeTool(ctx, opts, "update_callback_request", map[string]any{
			"callback_request_id": id,
			"status":              pos[1],
		})
	}
	return fmt.Errorf("unknown callbacks subcommand %q (expected: list, update)", args[0])
}

func (a *App) cmdFollowups(ctx context.Context, opts *globalOptions, args []string) error {
	if len(args) == 0 || args[0] == "list" || strings.HasPrefix(args[0], "-") {
		subArgs := args
		if len(args) > 0 && args[0] == "list" {
			subArgs = args[1:]
		}
		fs := flag.NewFlagSet("followups list", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		status := fs.String("status", "", "Status filter")
		priority := fs.String("priority", "", "Priority filter")
		outcome := fs.String("outcome", "", "Outcome name")
		phone := fs.String("phone-number", "", "Line phone number")
		caller := fs.String("caller", "", "Caller phone number")
		since := fs.String("since", "", "ISO-8601 start timestamp")
		limit := fs.Int("limit", 0, "Max results")
		if _, err := parseFlags(fs, opts, subArgs); err != nil {
			return err
		}
		toolArgs := map[string]any{}
		setIfNonEmpty(toolArgs, "status", *status)
		setIfNonEmpty(toolArgs, "priority", *priority)
		setIfNonEmpty(toolArgs, "outcome_name", *outcome)
		setIfNonEmpty(toolArgs, "phone_number", *phone)
		setIfNonEmpty(toolArgs, "caller_number", *caller)
		setIfNonEmpty(toolArgs, "since", *since)
		if *limit > 0 {
			toolArgs["limit"] = *limit
		}
		return a.invokeTool(ctx, opts, "list_follow_ups", toolArgs)
	}
	if args[0] == "update" {
		toolArgs, pos, err := parseToolArgumentsPositional(opts, args[1:], a.Stdin)
		if err != nil {
			return err
		}
		if len(pos) < 1 {
			return errors.New("usage: dialhard followups update <follow_up_id> [--arg key=value ...] [--json '{...}']")
		}
		if len(pos) > 1 {
			return fmt.Errorf("unexpected positional arguments: %s (use --arg key=value or --json '{...}')", strings.Join(pos[1:], " "))
		}
		id, err := strconv.Atoi(pos[0])
		if err != nil {
			return fmt.Errorf("follow_up_id must be an integer: %w", err)
		}
		toolArgs["follow_up_id"] = id
		return a.invokeTool(ctx, opts, "update_follow_up", toolArgs)
	}
	return fmt.Errorf("unknown followups subcommand %q (expected: list, update)", args[0])
}

func (a *App) cmdSMS(ctx context.Context, opts *globalOptions, args []string) error {
	if len(args) == 0 || args[0] == "list" || strings.HasPrefix(args[0], "-") {
		subArgs := args
		if len(args) > 0 && args[0] == "list" {
			subArgs = args[1:]
		}
		fs := flag.NewFlagSet("sms list", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		limit := fs.Int("limit", 0, "Max conversations (1-50)")
		if _, err := parseFlags(fs, opts, subArgs); err != nil {
			return err
		}
		toolArgs := map[string]any{}
		if *limit > 0 {
			toolArgs["limit"] = *limit
		}
		return a.invokeTool(ctx, opts, "list_sms_conversations", toolArgs)
	}
	switch args[0] {
	case "read":
		fs := flag.NewFlagSet("sms read", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		limit := fs.Int("limit", 0, "Max messages (1-100)")
		markRead := fs.Bool("mark-read", false, "Mark unread inbound messages as read")
		pos, err := parseFlags(fs, opts, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 1 {
			return errors.New("usage: dialhard sms read <+E164> [--limit 30] [--mark-read]")
		}
		toolArgs := map[string]any{"to": pos[0]}
		if *limit > 0 {
			toolArgs["limit"] = *limit
		}
		if *markRead {
			toolArgs["mark_read"] = true
		}
		return a.invokeTool(ctx, opts, "read_sms_thread", toolArgs)
	case "send":
		fs := flag.NewFlagSet("sms send", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		fromNum := fs.String("from", "", "Optional E.164 sender number")
		idemKey := fs.String("idempotency-key", "", "Optional 48h deduplication key")
		dryRun := fs.Bool("dry-run", false, "Quote segments and price without sending")
		pos, err := parseFlags(fs, opts, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 2 {
			return errors.New("usage: dialhard sms send <+E164> <message> [--from +E164] [--dry-run]")
		}
		toolArgs := map[string]any{
			"to":   pos[0],
			"body": strings.Join(pos[1:], " "),
		}
		setIfNonEmpty(toolArgs, "from_number", *fromNum)
		setIfNonEmpty(toolArgs, "idempotency_key", *idemKey)
		if *dryRun {
			toolArgs["dry_run"] = true
		}
		return a.invokeTool(ctx, opts, "send_sms", toolArgs)
	default:
		return fmt.Errorf("unknown sms subcommand %q (expected: list, read, send)", args[0])
	}
}

func (a *App) cmdContacts(ctx context.Context, opts *globalOptions, args []string) error {
	if len(args) == 0 || args[0] == "search" || strings.HasPrefix(args[0], "-") {
		subArgs := args
		if len(args) > 0 && args[0] == "search" {
			subArgs = args[1:]
		}
		fs := flag.NewFlagSet("contacts search", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		category := fs.String("category", "", "Category: work, family, friends, other")
		limit := fs.Int("limit", 0, "Max results (1-100)")
		pos, err := parseFlags(fs, opts, subArgs)
		if err != nil {
			return err
		}
		toolArgs := map[string]any{}
		if len(pos) > 0 {
			toolArgs["query"] = strings.Join(pos, " ")
		}
		setIfNonEmpty(toolArgs, "category", *category)
		if *limit > 0 {
			toolArgs["limit"] = *limit
		}
		return a.invokeTool(ctx, opts, "search_contacts", toolArgs)
	}
	if args[0] == "upsert" {
		fs := flag.NewFlagSet("contacts upsert", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		category := fs.String("category", "", "Category: work, family, friends, other")
		label := fs.String("label", "", "Short label")
		notes := fs.String("notes", "", "Assistant notes")
		pos, err := parseFlags(fs, opts, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 2 {
			return errors.New("usage: dialhard contacts upsert <+E164> <name> [--category CAT] [--label TEXT] [--notes TEXT]")
		}
		toolArgs := map[string]any{
			"phone_number": pos[0],
			"name":         strings.Join(pos[1:], " "),
		}
		setIfNonEmpty(toolArgs, "category", *category)
		setIfNonEmpty(toolArgs, "label", *label)
		setIfNonEmpty(toolArgs, "notes", *notes)
		return a.invokeTool(ctx, opts, "upsert_contact", toolArgs)
	}
	return fmt.Errorf("unknown contacts subcommand %q (expected: search, upsert)", args[0])
}

func (a *App) cmdRouting(ctx context.Context, opts *globalOptions, args []string) error {
	if len(args) == 0 {
		a.printCommandHelp("routing")
		return nil
	}
	switch args[0] {
	case "get":
		pos, err := parseNoFlags(opts, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 1 {
			return errors.New("usage: dialhard routing get <phone_number>")
		}
		return a.invokeTool(ctx, opts, "get_inbound_routing", map[string]any{"phone_number": pos[0]})
	case "targets":
		fs := flag.NewFlagSet("routing targets", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		phoneNum := fs.String("phone-number", "", "Optional line filter")
		if _, err := parseFlags(fs, opts, args[1:]); err != nil {
			return err
		}
		toolArgs := map[string]any{}
		setIfNonEmpty(toolArgs, "phone_number", *phoneNum)
		return a.invokeTool(ctx, opts, "list_forward_targets", toolArgs)
	case "agents":
		if _, err := parseNoFlags(opts, args[1:]); err != nil {
			return err
		}
		return a.invokeTool(ctx, opts, "list_agent_definitions", map[string]any{})
	case "modules":
		if len(args) < 2 {
			return errors.New("usage: dialhard routing modules <get|set> <phone_number> [flags]")
		}
		if args[1] == "-h" || args[1] == "--help" {
			return flag.ErrHelp
		}
		if args[1] == "get" {
			pos, err := parseNoFlags(opts, args[2:])
			if err != nil {
				return err
			}
			if len(pos) < 1 {
				return errors.New("usage: dialhard routing modules get <phone_number>")
			}
			return a.invokeTool(ctx, opts, "get_session_modules", map[string]any{"phone_number": pos[0]})
		}
		if args[1] == "set" {
			fs := flag.NewFlagSet("routing modules set", flag.ContinueOnError)
			fs.SetOutput(io.Discard)
			rec := fs.String("recording", "", "true|false")
			trans := fs.String("transcription", "", "true|false")
			lang := fs.String("lang", "", "Transcription language (e.g. multi)")
			pos, err := parseFlags(fs, opts, args[2:])
			if err != nil {
				return err
			}
			if len(pos) < 1 {
				return errors.New("usage: dialhard routing modules set <phone_number> [--recording=true|false] [--transcription=true|false] [--lang multi]")
			}
			toolArgs := map[string]any{"phone_number": pos[0]}
			if *rec != "" {
				b, err := strconv.ParseBool(*rec)
				if err != nil {
					return err
				}
				toolArgs["recording_enabled"] = b
			}
			if *trans != "" {
				b, err := strconv.ParseBool(*trans)
				if err != nil {
					return err
				}
				toolArgs["transcription_enabled"] = b
			}
			setIfNonEmpty(toolArgs, "transcription_language", *lang)
			return a.invokeTool(ctx, opts, "configure_session_modules", toolArgs)
		}
		return fmt.Errorf("unknown routing modules action %q (expected: get, set)", args[1])
	case "receptionist":
		return a.passThroughTool(ctx, opts, "configure_inbound_receptionist", args[1:])
	case "menu":
		return a.passThroughTool(ctx, opts, "configure_phone_menu", args[1:])
	case "block":
		return a.passThroughTool(ctx, opts, "manage_blocked_numbers", args[1:])
	case "knowledge":
		return a.passThroughTool(ctx, opts, "manage_receptionist_knowledge", args[1:])
	case "calendar":
		return a.passThroughTool(ctx, opts, "manage_calendar_integration", args[1:])
	case "tools":
		return a.passThroughTool(ctx, opts, "manage_agent_tools", args[1:])
	default:
		return fmt.Errorf("unknown routing subcommand %q", args[0])
	}
}

func (a *App) cmdLifecycle(ctx context.Context, opts *globalOptions, args []string) error {
	if len(args) == 0 {
		a.printCommandHelp("lifecycle")
		return nil
	}
	switch args[0] {
	case "validate":
		pos, err := parseNoFlags(opts, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 1 {
			return errors.New("usage: dialhard lifecycle validate <phone_number>")
		}
		return a.invokeTool(ctx, opts, "validate_setup", map[string]any{"phone_number": pos[0]})
	case "simulate":
		fs := flag.NewFlagSet("lifecycle simulate", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		fromNum := fs.String("from", "", "Simulated caller E.164")
		at := fs.String("at", "", "Simulated ISO-8601 timestamp")
		dtmf := fs.String("dtmf", "", "Simulated IVR digit")
		pos, err := parseFlags(fs, opts, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 1 {
			return errors.New("usage: dialhard lifecycle simulate <phone_number> [--from +E164] [--at ISO8601] [--dtmf DIGIT]")
		}
		toolArgs := map[string]any{"phone_number": pos[0]}
		setIfNonEmpty(toolArgs, "from_number", *fromNum)
		setIfNonEmpty(toolArgs, "at", *at)
		setIfNonEmpty(toolArgs, "dtmf_digit", *dtmf)
		return a.invokeTool(ctx, opts, "simulate_inbound_call", toolArgs)
	case "export":
		pos, err := parseNoFlags(opts, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 1 {
			return errors.New("usage: dialhard lifecycle export <phone_number>")
		}
		return a.invokeTool(ctx, opts, "export_line_config", map[string]any{"phone_number": pos[0]})
	case "versions":
		pos, err := parseNoFlags(opts, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 1 {
			return errors.New("usage: dialhard lifecycle versions <phone_number>")
		}
		return a.invokeTool(ctx, opts, "list_configuration_versions", map[string]any{"phone_number": pos[0]})
	case "rollback":
		fs := flag.NewFlagSet("lifecycle rollback", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		dryRun := fs.Bool("dry-run", false, "Preview rollback without applying")
		pos, err := parseFlags(fs, opts, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 2 {
			return errors.New("usage: dialhard lifecycle rollback <phone_number> <version_id> [--dry-run]")
		}
		vid, err := strconv.Atoi(pos[1])
		if err != nil {
			return fmt.Errorf("version_id must be an integer: %w", err)
		}
		toolArgs := map[string]any{"phone_number": pos[0], "version_id": vid}
		if *dryRun {
			toolArgs["dry_run"] = true
		}
		return a.invokeTool(ctx, opts, "rollback_configuration", toolArgs)
	case "apply":
		return a.passThroughTool(ctx, opts, "apply_line_config", args[1:])
	case "eval":
		return a.passThroughTool(ctx, opts, "run_receptionist_eval", args[1:])
	case "emergency-disable":
		fs := flag.NewFlagSet("lifecycle emergency-disable", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		phone := fs.String("phone-number", "", "Line phone number")
		allLines := fs.Bool("all-lines", false, "Disable across all lines")
		confirmed := fs.Bool("confirmed", false, "Confirm emergency disable")
		fallback := fs.String("fallback", "", "Fallback disposition")
		pauseTools := fs.Bool("pause-webhook-tools", false, "Pause webhook tools too")
		reason := fs.String("reason", "", "Audit reason")
		if _, err := parseFlags(fs, opts, args[1:]); err != nil {
			return err
		}
		toolArgs := map[string]any{"confirmed": *confirmed}
		setIfNonEmpty(toolArgs, "phone_number", *phone)
		if *allLines {
			toolArgs["all_lines"] = true
		}
		setIfNonEmpty(toolArgs, "fallback_disposition", *fallback)
		if *pauseTools {
			toolArgs["pause_webhook_tools"] = true
		}
		setIfNonEmpty(toolArgs, "reason", *reason)
		return a.invokeTool(ctx, opts, "emergency_disable_receptionist", toolArgs)
	default:
		return fmt.Errorf("unknown lifecycle subcommand %q", args[0])
	}
}

func (a *App) cmdBriefing(ctx context.Context, opts *globalOptions, args []string) error {
	if len(args) > 0 && args[0] == "configure" {
		args = args[1:]
	}
	return a.passThroughTool(ctx, opts, "configure_owner_briefing", args)
}

func (a *App) cmdAutomations(ctx context.Context, opts *globalOptions, args []string) error {
	if len(args) > 0 && args[0] == "manage" {
		args = args[1:]
	}
	return a.passThroughTool(ctx, opts, "manage_post_call_automations", args)
}

func (a *App) cmdEvents(ctx context.Context, opts *globalOptions, args []string) error {
	if len(args) == 0 || args[0] == "list" || strings.HasPrefix(args[0], "-") {
		subArgs := args
		if len(args) > 0 && args[0] == "list" {
			subArgs = args[1:]
		}
		if _, err := parseNoFlags(opts, subArgs); err != nil {
			return err
		}
		c, _, err := a.buildClient(ctx, opts)
		if err != nil {
			return err
		}
		evts, err := c.ListEvents(ctx)
		if err != nil {
			return err
		}
		return a.printJSON(map[string]any{"events": evts})
	}
	switch args[0] {
	case "subscribe":
		fs := flag.NewFlagSet("events subscribe", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		name := fs.String("name", "", "Event type (e.g. call.ended)")
		urlVal := fs.String("url", "", "HTTPS webhook URL")
		secretArg := fs.String("secret", "", "Rejected: pass signing secret via --secret-stdin, --secret-file, or DIALHARD_WEBHOOK_SECRET")
		secretStdin := fs.Bool("secret-stdin", false, "Read Standard Webhooks whsec_... signing secret from stdin")
		secretFile := fs.String("secret-file", "", "Read Standard Webhooks whsec_... signing secret from a file")
		phone := fs.String("phone-number", "", "Optional line filter")
		ttlMs := fs.Int64("ttl-ms", 0, "Optional TTL in milliseconds")
		if _, err := parseFlags(fs, opts, args[1:]); err != nil {
			return err
		}
		secretFlagSet := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "secret" {
				secretFlagSet = true
			}
		})
		if secretFlagSet || *secretArg != "" {
			return errors.New("do not pass webhook signing secrets via --secret argv; use --secret-stdin, --secret-file, DIALHARD_WEBHOOK_SECRET, or the interactive prompt")
		}
		if *name == "" || *urlVal == "" {
			return errors.New("usage: dialhard events subscribe --name EVENT --url HTTPS_URL [--secret-stdin | --secret-file PATH] [--phone-number NUM] [--ttl-ms N]")
		}

		var secretVal string
		switch {
		case *secretStdin:
			raw, err := io.ReadAll(io.LimitReader(a.Stdin, 4096))
			if err != nil {
				return err
			}
			secretVal = strings.TrimSpace(string(raw))
		case *secretFile != "":
			f, err := os.Open(*secretFile)
			if err != nil {
				return fmt.Errorf("read secret file: %w", err)
			}
			raw, readErr := io.ReadAll(io.LimitReader(f, 4096))
			_ = f.Close()
			if readErr != nil {
				return fmt.Errorf("read secret file: %w", readErr)
			}
			secretVal = strings.TrimSpace(string(raw))
		case strings.TrimSpace(os.Getenv("DIALHARD_WEBHOOK_SECRET")) != "":
			secretVal = strings.TrimSpace(os.Getenv("DIALHARD_WEBHOOK_SECRET"))
		default:
			var err error
			secretVal, err = readSecretLine(a.Stdin, a.Stderr, "Enter Standard Webhooks signing secret (whsec_...): ")
			if err != nil {
				return err
			}
		}
		if secretVal == "" {
			return errors.New("webhook signing secret cannot be empty")
		}

		reqBody := map[string]any{
			"name": *name,
			"delivery": map[string]any{
				"mode":   "webhook",
				"url":    *urlVal,
				"secret": secretVal,
			},
		}
		if *phone != "" {
			reqBody["arguments"] = map[string]any{"phone_number": *phone}
		}
		if *ttlMs > 0 {
			reqBody["ttlMs"] = *ttlMs
		}
		c, _, err := a.buildClient(ctx, opts)
		if err != nil {
			return err
		}
		res, err := c.SubscribeEvent(ctx, reqBody)
		if err != nil {
			return err
		}
		return a.printJSON(res)

	case "unsubscribe":
		fs := flag.NewFlagSet("events unsubscribe", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		id := fs.String("id", "", "Subscription ID")
		name := fs.String("name", "", "Event type (if id omitted)")
		urlVal := fs.String("url", "", "Webhook URL (if id omitted)")
		phone := fs.String("phone-number", "", "Optional line filter")
		if _, err := parseFlags(fs, opts, args[1:]); err != nil {
			return err
		}
		reqBody := map[string]any{}
		if *id != "" {
			reqBody["id"] = *id
		} else {
			if *name == "" || *urlVal == "" {
				return errors.New("usage: dialhard events unsubscribe --id ID  OR  --name EVENT --url HTTPS_URL [--phone-number NUM]")
			}
			reqBody["name"] = *name
			reqBody["delivery"] = map[string]any{"url": *urlVal}
			if *phone != "" {
				reqBody["arguments"] = map[string]any{"phone_number": *phone}
			}
		}
		c, _, err := a.buildClient(ctx, opts)
		if err != nil {
			return err
		}
		if err := c.UnsubscribeEvent(ctx, reqBody); err != nil {
			return err
		}
		return a.printJSON(map[string]any{"unsubscribed": true})

	case "subscriptions":
		return a.passThroughTool(ctx, opts, "manage_event_subscriptions", args[1:])
	default:
		return fmt.Errorf("unknown events subcommand %q (expected: list, subscribe, unsubscribe, subscriptions)", args[0])
	}
}

func (a *App) passThroughTool(ctx context.Context, opts *globalOptions, toolName string, args []string) error {
	toolArgs, err := parseToolArguments(opts, args, a.Stdin)
	if err != nil {
		return err
	}
	return a.invokeTool(ctx, opts, toolName, toolArgs)
}

func parseCallRefFlags(opts *globalOptions, args []string) (map[string]any, error) {
	fs := flag.NewFlagSet("call-ref", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	sessionID := fs.String("session-id", "", "Session UUID")
	callID := fs.Int("call-id", 0, "Call ID")
	pos, err := parseFlags(fs, opts, args)
	if err != nil {
		return nil, err
	}
	toolArgs := map[string]any{}
	if *sessionID != "" {
		toolArgs["session_id"] = *sessionID
	}
	if *callID > 0 {
		toolArgs["call_id"] = *callID
	}
	if len(toolArgs) == 0 && len(pos) > 0 {
		if id, err := strconv.Atoi(pos[0]); err == nil && id > 0 {
			toolArgs["call_id"] = id
		} else {
			toolArgs["session_id"] = pos[0]
		}
	}
	if len(toolArgs) == 0 {
		return nil, errors.New("provide --session-id UUID, --call-id ID, or a positional call/session ID")
	}
	return toolArgs, nil
}

func setIfNonEmpty(m map[string]any, key, val string) {
	if strings.TrimSpace(val) != "" {
		m[key] = val
	}
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}
