# Dialhard CLI and Omarchy dialer plugin

This repository holds two things: `dialhard`, a Go command-line client for Dialhard telephony, and an Omarchy top-bar dialer plugin (`io.github.dialhard.dialer`) at the repo root.

Dialhard's MCP server works fine for hosted clients, but if you live in a terminal or drive tools from a coding agent, MCP adds a lot of ceremony for simple calls. You end up paying for JSON-RPC envelopes, an `initialize` handshake, SSE plumbing, and dozens of tool schemas sitting in context before you even look up a calling rate. `dialhard` skips all of that. It hits Dialhard's REST endpoints directly (`embed.dialhard.com/v1/rates*` and `dialhard.com/api/mcp/v1/*`) and prints plain text or JSON.

Everything Dialhard's MCP server does works here. The four public tools (`rate`, `support`, `link`, `kb`) work with no login. Once signed in, you get all 49+ Assistant tools either through typed subcommands (`dial`, `sms`, `calls`, `routing`, and friends) or through `dialhard call <tool_name>`, plus webhook event subscriptions.

The root of the repo is also a Quickshell plugin for Omarchy (`BarWidget.qml`, `Panel.qml`, `Model.js`). Clicking the bar widget opens a dialer composer with a 3x4 keypad, live per-minute rate previews as you type an E.164 number, contact search, browser dialer launch, and callback calls with DTMF controls.

## Requirements and external dependencies

The `dialhard` CLI compiles with the Go 1.26+ standard library and zero third-party Go modules. You can grab a prebuilt static binary from [GitHub Releases](https://github.com/dialhard/dialhard-cli/releases) (Linux and macOS, `amd64` and `arm64`) or compile it yourself. Browser OAuth login and `--open` use `xdg-open` on Linux or `open` on macOS.

The Omarchy plugin (`io.github.dialhard.dialer`) requires Omarchy 4.5+ (`omarchy-shell` / Quickshell with `qs.Commons` and `qs.Ui`) and the `dialhard` binary on your `$PATH`. `dialhard` is an external dependency. The plugin invokes it through `Quickshell.Io.Process` with explicit argv arrays and never downloads or installs binaries on its own.

Licensed under the MIT License (see [LICENSE](LICENSE)).

## Installation

### Install the `dialhard` CLI

Download a tarball from the [latest release](https://github.com/dialhard/dialhard-cli/releases/latest) and put `dialhard` somewhere on your `$PATH`, or install from source with Go:

```bash
go install github.com/dialhard/dialhard-cli/cmd/dialhard@latest
```

Make sure `$(go env GOPATH)/bin` (usually `~/go/bin`) is on your `$PATH`.

To build from a local clone:

```bash
git clone https://github.com/dialhard/dialhard-cli.git
cd dialhard-cli
make install PREFIX="$HOME/.local"
```

On Arch Linux or Omarchy, you can also build a package from the included `PKGBUILD`:

```bash
cd packaging/aur
makepkg -si
```

### Install the Omarchy plugin

Add and enable the plugin directly from GitHub:

```bash
omarchy plugin add https://github.com/dialhard/dialhard-cli --enable
```

If you cloned the repo locally, validate it first:

```bash
omarchy plugin validate ./dialhard-cli
omarchy plugin add ./dialhard-cli --enable
```

If your running shell holds onto an older panel component, restart it:

```bash
omarchy restart shell
```

## Authentication

The four public commands (`rate`, `support`, `link`, `kb`) and the Omarchy plugin's Browser Dialer mode work with no account or token.

To use account summaries, SMS, contacts, inbound AI receptionists, or Callback Call mode, sign in with OAuth 2.1 + PKCE in your browser:

```bash
dialhard auth login
```

If you prefer a scoped Personal Access Token (`dh_mcp_...`), mint one at `https://dialhard.com/assistant?tab=connections` and save it. Credentials go to `~/.config/dialhard/credentials.json` with mode `0600`.

```bash
dialhard auth token
# or pipe from a password manager or file:
dialhard auth token --stdin < token.txt
```

For CI or one-off scripts, set `DIALHARD_TOKEN` in the environment instead of writing anything to disk.

Check what credentials and scopes are active:

```bash
dialhard auth status
```

## CLI usage

Pass `--json` to any command for JSON on stdout.

### Public commands

```bash
# Exact per-number quote or country rate range
dialhard rate +81312345678
dialhard rate JP --from GB --currency EUR --json

# Check destination support by country name, ISO code, or dialing prefix
dialhard support Japan
dialhard support +357

# Build or open a prefilled Dialhard browser dialer link (never auto-dials)
dialhard link +81312345678
dialhard link +81312345678 --open

# Search the Dialhard knowledge base
dialhard kb "live captions languages" --max 3
```

### Direct tool runner

When you want an exact Assistant tool without remembering a subcommand, inspect its schema on demand and call it directly over `POST /api/mcp/v1/tools/<name>`:

```bash
# List tools available to your current scopes
dialhard tools

# Print the JSON input/output schema for a single tool
dialhard tools --schema configure_inbound_receptionist

# Invoke any tool with typed flags or JSON on stdin
dialhard call get_account_summary
dialhard call list_calls --arg direction=inbound --arg limit=10
dialhard call send_sms --arg to=+14155550191 --arg body="On my way" --arg dry_run=true
dialhard call configure_phone_menu --stdin < menu.json
```

### Subcommands

```bash
# Account and phone numbers
dialhard account
dialhard numbers list
dialhard numbers online +14155550191
dialhard numbers offline +14155550191
dialhard numbers search US --area-code 415 --sms-required

# Dialing and active fluid sessions
dialhard dial +81312345678 --open
dialhard dial +35722123456 --mode callback_phone --target-id 12 --transcribe
dialhard session state <session_id>
dialhard session dtmf <session_id> 1234#
dialhard session add <session_id> --role pstn --to +14155550191
dialhard session handover <session_id> --from agent_1 --to member_1 --keep-listening
dialhard session end <session_id>

# Calls, voicemails, callbacks, and follow-ups
dialhard calls list --limit 10
dialhard calls transcript --session-id <session_id>
dialhard calls recording --call-id 9182
dialhard calls cost --call-id 9182
dialhard voicemails list --unheard-only
dialhard voicemails read 42 --mark-heard
dialhard callbacks list --status open
dialhard followups list --priority high

# SMS and contacts
dialhard sms list
dialhard sms read +14155550191 --mark-read
dialhard sms send +14155550191 "Checking in" --dry-run
dialhard contacts search "Sharpe"
dialhard contacts upsert +14155550191 "Sharpe Law" --category work

# Inbound routing, receptionist, IVR, modules, agents, and lifecycle
dialhard routing get +14155550191
dialhard routing targets
dialhard routing agents
dialhard routing modules get +14155550191
dialhard routing modules set +14155550191 --recording=true --transcription=true --lang multi
dialhard lifecycle validate +14155550191
dialhard lifecycle simulate +14155550191 --from +14155550199
dialhard lifecycle export +14155550191

# Session events
dialhard events list
printf '%s\n' "$WEBHOOK_SECRET" | dialhard events subscribe --name call.ended --url https://hooks.example.com/dh --secret-stdin
dialhard events unsubscribe --id sub_123
```

## Using the Omarchy composer

1. Click the Dial widget in your Omarchy top bar (right section by default) to open the popover.
2. Type an E.164 phone number like `+81312345678`, tap the 3x4 keypad, or type a contact name if you are signed in.
3. Check the calling rate pill that updates as you type.
4. Pick Browser Dialer to open `https://dialhard.com/calls?phone_number=...` without logging in or auto-dialing. Or pick Callback Call to ring your verified forwarding phone first, bridge the destination, send DTMF digits, and hang up from the popover.
5. Press `Enter` to run the primary action or `Esc` to close the popover.

## Security notes

The Omarchy plugin runs `dialhard` through `Quickshell.Io.Process` using explicit argv arrays with `--` before untrusted arguments, so nothing passes through a shell. Strings coming back from the CLI go through `Model.clean()` and render with `textFormat: Text.PlainText`. The plugin does not touch system config, never runs `sudo`, `pkexec`, or a package manager, and never spawns a second Quickshell instance.

On the CLI side, stored tokens live at `~/.config/dialhard/credentials.json` with `0600` permissions, and `dialhard` binds stored tokens to the origin that minted them. Non-loopback endpoints require HTTPS, the HTTP clients refuse redirects, and `events subscribe` rejects webhook signing secrets on command-line arguments so they stay out of process listings.

## Removal

### Remove the Omarchy plugin

```bash
omarchy plugin disable io.github.dialhard.dialer
omarchy plugin remove io.github.dialhard.dialer
omarchy restart shell
```

### Remove the `dialhard` CLI and stored credentials

```bash
dialhard auth logout
rm -f "$(command -v dialhard)"
rm -rf "${XDG_CONFIG_HOME:-$HOME/.config}/dialhard"
```

If you installed `dialhard-cli` as an Arch package, remove it with your package manager.

## Omarchy marketplace submission

See [docs/omarchy-submission.md](docs/omarchy-submission.md) for the pre-filled issue template and `gh issue create` command for `omacom/omarchy-plugin-marketplace`.
