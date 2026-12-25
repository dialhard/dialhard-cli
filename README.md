# Dialhard CLI & Omarchy Dialer Plugin

Direct command-line interface for **Dialhard** telephony (full parity with Dialhard MCP, zero MCP ceremonies) paired with an **Omarchy** top-bar dialer composer plugin (`io.github.dialhard.dialer`).

- **No MCP boilerplate:** Calls Dialhard's REST endpoints directly (`embed.dialhard.com/v1/rates*` and `dialhard.com/api/mcp/v1/*`) without JSON-RPC envelopes, `initialize` handshakes, SSE streams, or upfront schema bloat in LLM context windows.
- **100% tool parity:** Supports all 4 public zero-auth tools (`rate`, `support`, `link`, `kb`), all 49+ authenticated Assistant tools (both via ergonomic domain subcommands and universal `dialhard call <tool>`), and session event subscriptions.
- **Omarchy top-bar composer:** Drop-in Quickshell bar widget (`BarWidget.qml` + `Panel.qml`) with a clean dialer composer, live E.164 per-minute rate preview, contact lookup, prefilled browser dialer launch, and human-in-the-loop callback calls with live DTMF.

---

## Requirements & External Dependencies

- **For the CLI (`dialhard`):**
  - Prebuilt static binary (Linux amd64/arm64, macOS arm64/amd64) **or** Go 1.26+ to build from source (zero third-party Go dependencies — standard library only).
  - Optional: `xdg-open` (Linux) or `open` (macOS) for browser OAuth login and `--open` dialer launch.
- **For the Omarchy plugin (`io.github.dialhard.dialer`):**
  - Omarchy 4.5+ (`omarchy-shell` / Quickshell with `qs.Commons` and `qs.Ui`).
  - The `dialhard` CLI binary installed on `$PATH` (external dependency; the plugin invokes `dialhard` via explicit argv arrays and never downloads or installs binaries automatically).
- **License:** MIT (see [LICENSE](LICENSE)).

---

## Installation

### 1. Install the `dialhard` CLI

**From source with Go (recommended on Omarchy / Arch Linux):**

```bash
go install github.com/dialhard/dialhard-cli/cmd/dialhard@latest
```

Ensure `$(go env GOPATH)/bin` (usually `~/go/bin`) is in your `$PATH`.

**Or build locally:**

```bash
git clone https://github.com/dialhard/dialhard-cli.git
cd dialhard-cli
make install PREFIX="$HOME/.local"
```

**Or on Arch Linux / Omarchy with the included `PKGBUILD`:**

```bash
cd packaging/aur
makepkg -si
```

### 2. Install the Omarchy Plugin

Install directly from GitHub with the Omarchy CLI:

```bash
omarchy plugin add https://github.com/dialhard/dialhard-cli --enable
```

Or validate a local checkout first:

```bash
omarchy plugin validate ./dialhard-cli
omarchy plugin add ./dialhard-cli --enable
```

If your active shell session caches the previous panel component, reload the shell:

```bash
omarchy restart shell
```

---

## Authentication

Public tools (`rate`, `support`, `link`, `kb`) and the Omarchy plugin's **Browser Dialer** mode work immediately with **no login required**.

To unlock authenticated account tools, SMS, contacts, inbound AI receptionists, and **Callback Call** mode:

**Option A: OAuth 2.1 + PKCE in your browser**

```bash
dialhard auth login
```

**Option B: Scoped Personal Access Token (`dh_mcp_...`)**

Mint a token at `https://dialhard.com/assistant?tab=connections`, then store it securely (`0600` in `~/.config/dialhard/credentials.json`):

```bash
dialhard auth token
# or pipe from a password manager / stdin:
dialhard auth token --stdin < token.txt
```

You can also pass a token per-process via `DIALHARD_TOKEN` without writing to disk.

Check active credentials and scopes:

```bash
dialhard auth status
```

---

## CLI Usage

Every command supports `--json` for clean machine-readable output (ideal for shell scripts, Omarchy widgets, and AI coding agents).

### Public commands (no login required)

```bash
# Exact per-number quote or country rate range
dialhard rate +81312345678
dialhard rate JP --from GB --currency EUR --json

# Check destination support by country name, ISO code, or dialing prefix
dialhard support Japan
dialhard support +357

# Generate or open a prefilled Dialhard browser dialer link (never auto-dials)
dialhard link +81312345678
dialhard link +81312345678 --open

# Search Dialhard product knowledge base
dialhard kb "live captions languages" --max 3
```

### Direct tool runner (all 49+ Assistant tools, zero MCP ceremony)

```bash
# List available tools for your token's scopes
dialhard tools

# Inspect exact JSON input/output schema for one tool on demand
dialhard tools --schema configure_inbound_receptionist

# Call any tool directly via POST /api/mcp/v1/tools/<name>
dialhard call get_account_summary
dialhard call list_calls --arg direction=inbound --arg limit=10
dialhard call send_sms --arg to=+14155550191 --arg body="On my way" --arg dry_run=true
dialhard call configure_phone_menu --stdin < menu.json
```

### Ergonomic domain commands

```bash
# Account & numbers
dialhard account
dialhard numbers list
dialhard numbers online +14155550191
dialhard numbers offline +14155550191
dialhard numbers search US --area-code 415 --sms-required

# Dialing & live fluid sessions
dialhard dial +81312345678 --open
dialhard dial +35722123456 --mode callback_phone --target-id 12 --transcribe
dialhard session state <session_id>
dialhard session dtmf <session_id> 1234#
dialhard session add <session_id> --role pstn --to +14155550191
dialhard session handover <session_id> --from agent_1 --to member_1 --keep-listening
dialhard session end <session_id>

# Calls, voicemails, callbacks, follow-ups
dialhard calls list --limit 10
dialhard calls transcript --session-id <session_id>
dialhard calls recording --call-id 9182
dialhard calls cost --call-id 9182
dialhard voicemails list --unheard-only
dialhard voicemails read 42 --mark-heard
dialhard callbacks list --status open
dialhard followups list --priority high

# SMS & contacts
dialhard sms list
dialhard sms read +14155550191 --mark-read
dialhard sms send +14155550191 "Checking in" --dry-run
dialhard contacts search "Sharpe"
dialhard contacts upsert +14155550191 "Sharpe Law" --category work

# Inbound routing, receptionist, IVR, modules, agents & lifecycle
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

---

## Omarchy Dialer Composer Usage

1. Click the **Dial** widget in your Omarchy top bar (right section by default) to open the composer popover.
2. Enter an E.164 phone number (e.g. `+81312345678`), tap keys on the 3x4 dialpad, or type a contact name when signed in.
3. Review the live calling rate pill as you type.
4. Choose **Browser Dialer** (works with zero login — opens `https://dialhard.com/calls?phone_number=...` without auto-dialing) or **Callback Call** (rings your verified forwarding phone first, then bridges the call, with live DTMF keypad support and one-click Hang Up).
5. Press `Enter` to trigger the primary action or `Esc` to close the popover.

---

## Security Notes

- The Omarchy plugin executes `dialhard` using explicit argument arrays (`Quickshell.Io.Process`) with zero shell interpolation.
- All CLI output rendered in QML is sanitized through `Model.clean()` and displayed with `textFormat: Text.PlainText`.
- The plugin does not modify system configuration, does not invoke `sudo`/`pkexec`/package managers, and never spawns a second Quickshell instance.
- Stored CLI credentials live at `~/.config/dialhard/credentials.json` with `0600` permissions.

---

## Removal

### Remove the Omarchy Plugin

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

If installed as an Arch Linux package, remove the `dialhard-cli` package using your system package manager.

---

## Omarchy Marketplace Submission

See [docs/omarchy-submission.md](docs/omarchy-submission.md) for the exact pre-filled submission checklist and `gh issue create` command for `omacom/omarchy-plugin-marketplace`.
