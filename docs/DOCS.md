# fyc

`fyc` is an interactive AI coding assistant for the terminal, written in Go. This document is the full reference; for a quick overview and install one-liners see the [README](../README.md).

The Go module, the default binary name and the application-owned directories are all `fyc`.

## Contents

- Setup: [Requirements](#requirements) · [Build](#build) · [Install](#install) · [Configuration](#configuration) · [OpenAI Codex (OAuth)](#openai-codex-oauth)
- Using it: [Usage](#usage) · [Rewinding a turn](#rewinding-a-turn) · [Multiple workspace roots](#multiple-workspace-roots-cd) · [Reasoning / thinking](#reasoning--thinking) · [Prompt caching](#prompt-caching) · [Auto-compaction](#auto-compaction) · [Modes](#modes)
- Customisation: [Tool hooks](#tool-hooks-prepost) · [Status bar hook](#status-bar-hook) · [System prompt](#system-prompt-persona) · [Project instructions (AGENTS.md)](#project-instructions-agentsmd)
- Tools & integrations: [Built-in tools](#built-in-tools) · [LSP servers](#lsp-servers) · [Git tools](#git-tools) · [MCP servers](#mcp-servers) · [Plugins](#plugins-fyc-add) · [AG-UI backend](#ag-ui-backend)
- Internals: [Runtime files](#runtime-files) · [Architecture](#architecture) · [Security model](#security-model) ([Windows sandbox](#windows-sandbox)) · [Development](#development)

## Requirements

- Go `1.25.0` or newer, matching `go.mod`.
- A C toolchain for the default build: the `context_snapshot` symbol extractor links `tree-sitter` through cgo on Linux and macOS. Builds where cgo is unavailable — every Windows build, and anything compiled with `CGO_ENABLED=0` — fall back to a dependency-free extractor: full fidelity for Go files, regex approximation for the other languages (see [Build](#build)).
- At least one configured provider:
  - a Google Gemini API key,
  - an OpenAI-compatible Chat Completions endpoint, for example Ollama at `http://localhost:11434/v1`,
  - an OpenAI Responses API-compatible endpoint,
  - an Anthropic Messages API-compatible endpoint,
  - OpenAI Codex OAuth authentication.
- For the git tools: `git` 2.23 or newer on `PATH`. The workspace must be inside a repository, except for `git_init` and `git_clone`, which stay available to bootstrap one.
- For `web_search`: no browser is required for HTTP search, static pages, JSON, raw text/Markdown or text-based PDFs. JavaScript rendering uses an optional local Chromium-based browser, discovered through `FYC_BROWSER_PATH`, `browser_paths`, system locations and then the Playwright browser cache. Add custom executables under **CLI Settings → Browser Paths**. Set `FYC_CRAWL_MAX_CHARS` for the per-window budget (default `24000`, clamped `2000`–`200000`). Browser locale inherits `LC_ALL`/`LC_MESSAGES`/`LANG`, timezone inherits `TZ` or the local IANA zone; `FYC_CRAWL_LOCALE` and `FYC_CRAWL_TIMEZONE` override them (invalid explicit overrides use `en-US`/`UTC`). Browser UA/client hints stay native, including Edge/Brave/Opera brands.
- For sandboxed `sh` on Linux: `bwrap` / `bubblewrap` available on `PATH`.
- For the optional `computer` tool (disabled by default): Linux/X11, Linux/Wayland (through the XDG desktop portals, with a one-time compositor consent dialog), Windows, or macOS with Accessibility + Screen Recording permissions granted, plus a provider that accepts images in tool results (Anthropic, Gemini 3, or a Responses-compatible endpoint).
- On Windows, the sandboxed `sh` needs a one-time elevated `fyc sandbox setup` (without it, `sh` falls back to the older restricted-token engine). Command syntax and limitations (including the unavailable system TLS stack) are in [**Windows sandbox**](#windows-sandbox).
- For the optional `read_media` tool (disabled by default): a provider that accepts images in tool results (Anthropic, Gemini 3, or a Responses-compatible endpoint). No extra system dependency.
- For system-wide installation into `/usr/local/bin`: `sudo`.

## Build

```bash
./build.sh
```

The script reads the fyc `version` file and resolves the latest stable Codex compatibility version over HTTP (npm registry, then GitHub Releases). Both are injected through `-ldflags`; no Node, `npx`, or installed Codex is required. If HTTP fails, the tracked `codexversion/VERSION` is used. Build scripts do not modify that file; `release.sh` refreshes it atomically before committing/tagging, keeping it unchanged on network failure. Release CI also resolves the version without modifying tracked files. The binary is written to:

```text
build/fyc
```

Manual equivalent:

```bash
CODEX_VERSION=$(go run -buildvcs=false ./cmd/update-codex-version)
go build -buildvcs=false -ldflags="-X main.version=$(tr -d '[:space:]' < version) -X fyc/codexversion.BuildVersion=$CODEX_VERSION" -o build/fyc .
```

A plain `go build` embeds `codexversion/VERSION`, so the installed binary never needs a version file alongside it. For a pinned/reproducible build, resolve with `go run -buildvcs=false ./cmd/update-codex-version -offline`. Build/release resolution rejects missing or malformed fallback files; tests also validate the tracked embedded version. Running GoReleaser directly without `CODEX_VERSION` uses the embedded fallback.

Build matrix (the symbol extractor used by `context_snapshot` depends on cgo):

| GOOS | GOARCH | cgo | Symbol extractor |
| --- | --- | --- | --- |
| linux | amd64, arm64 | yes | tree-sitter (18 languages) + Go AST |
| darwin | amd64, arm64 | yes | tree-sitter + Go AST |
| windows | amd64, arm64 | no | Go AST + regex fallback |

`tree-sitter` is cgo-only and has no Windows grammar support, so the pure-Go fallback is selected automatically whenever cgo is unavailable. The fallback keeps full Go fidelity (`go/parser`) and approximates the remaining languages line by line; its tests live behind the same build tag and run with:

```bash
CGO_ENABLED=0 go test ./tools/
```

Cross-compilation checks (no C toolchain required for the fallback variants):

```bash
GOOS=windows GOARCH=amd64 go build -buildvcs=false ./...   # fallback
GOOS=windows GOARCH=arm64 go build -buildvcs=false ./...   # fallback
CGO_ENABLED=0 go build -buildvcs=false ./...               # fallback (any OS)
GOOS=darwin  GOARCH=arm64 go build -buildvcs=false ./...   # cgo off during cross builds → fallback
```

To keep the tree-sitter extractor in a cross-compiled binary, provide a matching C toolchain (`CGO_ENABLED=1 CC=<target>-gcc`); that path is currently wired for Linux and macOS only.

## Install

### Prebuilt binary (no toolchain needed)

Linux / macOS:

```bash
curl -fsSL https://raw.githubusercontent.com/eduardogiraudi/fyc/master/setup.sh | sh
```

Windows (PowerShell):

```powershell
irm https://raw.githubusercontent.com/eduardogiraudi/fyc/master/setup.ps1 | iex
```

`setup.sh` and `setup.ps1` resolve the latest GitHub release, download the archive for the current OS/architecture, verify its SHA-256 against the release `checksums.txt`, extract it and install the binary — no Go toolchain and no build step. The default install directory is `/usr/local/bin` (Linux/macOS, using `sudo` only when it is not writable — the same target as `install.sh`) and `%LOCALAPPDATA%\Programs\fyc` (Windows); on Windows it is appended to the user `PATH`, on Linux/macOS the script prints the line to add to your shell profile when the directory is not in `PATH` yet. Pass `--user` to install into `~/.local/bin` instead, without `sudo`.

Options: `-v`/`--version <tag>` for a specific release, `-d`/`--dir <path>` for the install directory, `--system` to force the system-wide `/usr/local/bin` (the default; `-SystemInstall` installs into `%ProgramFiles%` and needs an elevated shell), `--user` for the per-user `~/.local/bin` without `sudo`, `-f`/`--force` to reinstall, `-n`/`--dry-run` to only print what would happen. When `setup.ps1` is piped into `iex` the same settings come from the environment: `FYC_VERSION`, `FYC_INSTALL_DIR`, `FYC_SYSTEM_INSTALL=1`, `FYC_FORCE=1`.

Both scripts then do the same post-install configuration as the source installers: the bundled skills (e.g. `make-skill`) are copied to `<config dir>/skills` (see [Runtime Files](#runtime-files)), the shell completion is installed (bash on Linux, zsh on macOS — registered in `~/.zshrc` — and PowerShell on Windows, activated in `$PROFILE`), and on Windows `fyc sandbox setup` runs once (one UAC prompt). On Linux, Ubuntu 24+ also gets the AppArmor profile for `bwrap` (required by the sandboxed `sh`; it needs `sudo`). Optional steps can be skipped with `--no-skills` / `--no-completion` and, on Windows, `-NoSkills` / `-NoCompletion` / `-NoPathUpdate` / `-NoProfileUpdate` / `-SkipSandboxSetup`. All installers honour `FYC_CONFIG_DIR`; Linux installers also honour an absolute `XDG_CONFIG_HOME`.

### From source (Linux / macOS)

```bash
./install.sh      # Linux
./install_mac.sh  # macOS
```

The installer builds as the current user, then uses `sudo` to copy the binary to `/usr/local/bin/fyc`. It also copies bundled skills (e.g. `make-skill`) to:

```text
Linux: ~/.config/fyc/skills
macOS: ~/Library/Application Support/fyc/skills
```

On Ubuntu 24+ it attempts to create an AppArmor profile for `bwrap`.

### Windows (from source)

```powershell
.\install.ps1
```

It builds as the current user (no administrator rights) and installs to `%LOCALAPPDATA%\Programs\fyc`, adding it to the user `PATH`. It also copies bundled skills (e.g. `make-skill`) to `%APPDATA%\fyc\skills` (or `<FYC_CONFIG_DIR>\skills`), writes a PowerShell completion script to `<install dir>\completions\fyc.ps1`, and wires it into your `$PROFILE` (creating the file when needed) so tab completion works out of the box. Because a `$PROFILE` is itself subject to the execution policy, when the *persistent* policy is `Restricted`/`AllSigned` the installer **asks** whether to set `RemoteSigned` at the current-user scope — stating clearly that the change is user-wide — and only does so if you accept (declining leaves the policy untouched and the completion simply stays unloaded; the `Bypass` used to launch the installer is intentionally ignored, since it would mask the persisted value). Overrides: `-InstallDir <path>` (or `$env:FYC_INSTALL_DIR`), `-SkipBuild`, `-NoPathUpdate`, `-NoProfileUpdate`. At the end it also runs `fyc sandbox setup` once (skip with `-SkipSandboxSetup`) to create the dedicated sandbox account and the `%ProgramData%` runner copy; the first run raises UAC. If script execution is blocked:

```powershell
powershell -ExecutionPolicy Bypass -File .\install.ps1
```

Note: on Windows the `sh` tool runs commands through `cmd.exe`, so command syntax follows `cmd`, not POSIX.

After installation:

```bash
fyc
```

For local development without installing:

```bash
./build/fyc
```

## Configuration

Start the interactive configuration UI:

```bash
fyc config
```

On a fresh install (no `config.json` yet, or one without any provider) **both `fyc` and `fyc config` open the same first-run prompt: pick a provider** — there is no built-in default model — and then ask whether to **start chatting**, open the **configuration** menu, or exit. Once a provider is configured, `fyc` goes straight to chat and `fyc config` opens the menu below.

Configuration is stored in the platform configuration directory:

```text
Linux:   ~/.config/fyc/config.json
macOS:   ~/Library/Application Support/fyc/config.json
Windows: %APPDATA%\fyc\config.json
```

`FYC_CONFIG_DIR` overrides the directory for all configuration files, fyc skills, preferences and persona. On Linux, `XDG_CONFIG_HOME` also overrides the default configuration root.

The configuration file and its directory are created with restricted permissions (0600 and 0700 respectively) to protect API keys and tokens.

The startup banner defaults to a compact **FYC** logo with the initial information on its right. Set `"compact_banner": false` in `config.json` to restore the full banner and the information below it. Existing configurations are migrated automatically; an explicit `false` is preserved.

### Chat rendering: inline REPL or alt screen

The chat runs in the terminal's alternate screen by default: the transcript is drawn inside it and scrolled with the mouse wheel, `PgUp`/`PgDn`, `Shift+↑`/`Shift+↓` (one row), `Ctrl+Home` (top) and `Ctrl+End` (back to the live output); submitting a message returns to the live output. The wheel moves the transcript instead of the input history, because the terminal no longer translates it into arrow keys. Set `"alt_screen": false` in `config.json` (or **CLI Settings → Chat TUI: alt screen**) to go back to the inline REPL, whose output is printed line by line into the terminal scrollback so an `exit` leaves the whole conversation in the history. The choice takes effect on the next chat start. Because the alternate screen has no scrollback, nothing of the conversation is left in the terminal after exiting — the session is still saved and resumable with `/sessions`, and a resumed conversation is replayed into the transcript itself (at start-up it is seeded into the frame, since anything printed before the alternate screen would be hidden).

Because fyc reports mouse events in this mode, the terminal's own selection is bypassed: drag with the left button to select transcript rows (the selection is highlighted) and releasing the mouse writes it to the system clipboard — through `wl-copy`, `xclip`, `xsel`, `pbcopy` or `clip.exe` when one is on `PATH`, otherwise through the OSC 52 escape, which also works over ssh. The input bar is selectable the same way: a drag that starts on the typed text selects and copies that, instead of the transcript row behind it, and a drag that starts in the transcript stays there. A double click on the prompt bar selects the word under the pointer, like a classic terminal: the run of letters and digits the pointer is on, or the run of separators when it lands on punctuation, cut at the row's wrap. A third click in the same spot grows that to the whole line under the pointer — every row it was wrapped into, and nothing of the line under it. Either selection is copied on release like a drag's, and stays highlighted for the next key. Unlike a transcript selection, the one in the prompt bar stays highlighted after the release, so the next key acts on it: typing replaces the selected text and `Backspace`/`Delete` (or `Ctrl+K`/`Ctrl+U`) removes it in one go, while arrow keys, `Tab` and `Enter` only drop the highlight. A confirmation line under the status bar reports how many lines were copied, or why the copy failed. `Shift`+drag still hands the mouse back to the terminal for its own selection.

The machine work of a turn is folded into one row per run, not into one row per call: consecutive tool calls and finished reasoning traces are collected into a group that ends where the model writes text again, and its collapsed row says what the run did — `❖ edited 2 files, ran 1 command, thought · click to expand`, with the failures counted (`1 failed`). Clicking it lists the individual calls and traces, each one clickable in turn: a call unfolds its own result (the `… N more lines hidden` marker, `⋯ show changed lines`, or the whole reasoning trace), and the group row folds everything back at once. The row also announces what the model is doing right now, so nothing of the run is ever drawn outside its group: a short phrase follows the counts — `❖ edited 2 files, ran 1 command · running command · click to expand`, `· patching file`, `· reasoning` — never the call itself, whose arguments stay folded away. The unfolded list, on the other hand, shows the work in progress as its last entry: the label the call announced (arguments included, spinner glyph in front, patch counters alongside), so an open group answers what is running right now and not only what it already did. A reasoning trace still being produced unfolds inside the list, under its `I am thinking...` row, and becomes that run's `thought` when it ends. The inline REPL keeps printing every call and every trace summary into the scrollback, one block at a time.

Confirmations and menus opened from the chat are handled differently in the two modes. The inline REPL runs them as separate prompts below the conversation, so their output stays in the scrollback. In alt-screen mode the same screen — a permission request, `/tools`, `/sessions`, `/settings`, the hooks and status-bar settings — is drawn **inside the frame**, replacing the input until it is answered, with exactly the keys it has in the REPL (`↑`/`↓` navigate, `Enter` confirms, `Esc`/`q` denies, typed rows confirm with `Enter`). The component that asked waits while the chat keeps the terminal, so nothing of this ever drops you out of the full-screen UI or clears the transcript: dismissing the prompt answers it (a dismissed permission is a denial) and the turn keeps running. Only the full-screen details and diff viewers remain programs of their own, which do pause the TUI.

### Secrets and `${VAR}` placeholders

Credentials are never stored in `config.json` in plain text. Every secret field holds a `${VAR}` (or `${VAR:-default}`) placeholder, and the concrete value lives in a sibling `auth.json` (mode 0600) or in the process environment:

- **`config.json`** keeps `${VAR}` / `${VAR:-default}` placeholders for `gemini_api_key`, `codex_access_token`, `codex_refresh_token`, every provider `api_key`, and — for MCP servers — the `endpoint`, each `args` entry, and every `headers`/`env` value.
- **`auth.json`** is a flat `{"VAR": "secret"}` store written next to `config.json` (override the location with `FYC_AUTH_FILE`).
- **Resolution precedence is `auth.json` first, then the environment**: the file is the source of truth and an env var is only a fallback when the file does not define that variable. The default of `${VAR:-default}` applies when the name is unset anywhere (or resolves to the empty string). Substituted text is never rescanned, and no shell is ever invoked. A `${VAR}` without a default that resolves to nothing is reported **once at startup**, naming the variable and the field it appears in.
- **Unreadable `auth.json`.** A store that cannot be parsed is reported once and **left untouched** — a save never overwrites it. In that state the save keeps the on-disk expressions and holds any changed or inline value directly in `config.json` (a *frozen* pass that writes nothing to `auth.json`), so no secret is silently lost; the value migrates into `auth.json` on the next load once the file is repaired.
- **Migration is automatic.** On the first load after the update, any secret still inline is moved to `auth.json` under a generated name (`FYC_GEMINI_API_KEY`, `FYC_OPENAI_<NAME>_API_KEY`, `FYC_MCP_<SERVER>_<KEY>`, …) and `config.json` is rewritten with the matching placeholder. A name chosen by hand is preserved verbatim as long as the field is not edited. A value that came from the environment is **never** copied into `auth.json` (the one exception is a rotated Codex token, which must be persisted).
- **Defensive ignore files.** On first use a `.gitignore` and a `.fycignore` are dropped into the config directory (only when they don't exist yet) listing `auth.json`, `auth.json.bak` and `config.json.bak`, so a `~/.config` copied to a git remote never leaks a secret.

The configuration flow can manage:

- active provider and model
- Gemini API key and model
- one or more OpenAI-compatible Chat Completions providers with name, base URL, optional API key, and default model
- one or more OpenAI Responses API-compatible providers
- one or more Anthropic Messages API providers
- an optional `models_url` on every provider entry: the full URL of its model list, for providers that do not publish it under the chat base URL (Azure deployments, GitHub Models, a separate catalog host, or a list that needs a query string). It is used verbatim, query string included, so a bearer key still authenticates the same way. Without it the list is fetched from `<base_url>/models`, and a base URL that already carries the chat endpoint (`…/chat/completions`, `…/responses`, `…/messages`) has that suffix swapped. Edit it under **Manage Providers → Edit → Models URL** (a single `-` resets it); it is also asked when creating a provider in the setup wizard.
- OpenAI Codex OAuth tokens and model
- global temperature (`temperature`). Negative means omitted: requests carry no temperature at all and the provider's own default applies (the built-in default in a fresh install)
- reasoning / thinking settings
- MCP server definitions, including enable/disable state
- built-in tool enable/disable state (`tool_states`)
- git permissions (`git.allow_write`, `git.allow_network`, `git.allow_destructive`, `git.allow_force_push`, `git.default_remote`), under **Git Permissions**
- language-server discovery overrides (`lsp.search_paths`, `lsp.binaries`, `lsp.disabled`). JSON only — see [**LSP servers**](#lsp-servers)
- extra browser executables for `web_search` (`browser_paths`), under **CLI Settings → Browser Paths (web_search)**
- recent image attachments sent to the model (`max_media`, default `10`), under **CLI Settings → Max Media**. The limit counts individual images from computer use and `read_media`; older images become text placeholders in requests, without changing saved history. Missing, zero or negative values use the default. Token estimation and compaction planning use the same limit.
- optional delay between requests
- chat rendering (`alt_screen`: full-screen TUI by default, inline REPL when false), under **CLI Settings → Chat TUI: alt screen**
- auto-compaction settings (enable/disable, estimated-token threshold, the model that writes the summary and its failure policy), under **CLI Settings** / **CLI Settings → Compaction Model**
- sub-agent profiles: named model/provider presets with an ordered fallback chain (`subagent_profiles`, `subagent_default_profile`, `subagent_on_failure`), under **CLI Settings → Sub-agent Profiles**
- pre/post tool-execution hooks (enable/disable + command), under **CLI Settings → Hooks**
- status-bar hook (per provider: on/off, command, include API keys/tokens, refresh interval, refresh on turn), under **CLI Settings → Status Bar Hook**
- base system prompt (persona), stored in `SYSTEM_PROMPT.txt` with `${VAR}` placeholders, under **CLI Settings**

Example OpenAI-compatible local provider:

```json
{
  "compact_banner": true,
  "provider": "openai_compatible",
  "model": "gemma4:31b-cloud",
  "openai_compatible_providers": [
    {
      "name": "Ollama",
      "base_url": "http://localhost:11434/v1",
      "model": "gemma4:31b-cloud"
    }
  ],
  "temperature": -1,
  "max_media": 10,
  "reasoning": {"mode": "effort", "effort": "high"},
  "compaction_enabled": true,
  "compaction_threshold": 32000,
  "compaction_mid_turn": false,
  "compaction_model": {"kind": "anthropic", "provider": "Claude", "model": "claude-haiku-4.5"},
  "compaction_on_failure": "fallback_current",
  "subagent_profiles": {
    "explore": {
      "kind": "anthropic", "provider": "Claude", "model": "claude-haiku-4.5",
      "description": "cheap and fast: read-only exploration and search",
      "fallback": [{"kind": "openai", "provider": "Cheap", "model": "cheap-model"}]
    }
  },
  "subagent_default_profile": "",
  "subagent_on_failure": "fallback_current",
  "agents_md_enabled": true,
  "agents_md_max_bytes": 32768,
  "agents_md_fallback_filenames": ["CLAUDE.md", "GEMINI.md"],
  "hooks": {
    "pre_tool": {
      "enabled": true,
      "command": "echo \"$FYC_TOOL_NAME $FYC_TOOL_ARGS\" >> ~/.cache/fyc-hooks.log"
    },
    "post_tool": {
      "enabled": false,
      "command": ""
    },
    "status_bar": {
      "enabled": true,
      "command": "curl -s http://localhost:11434/api/show -d '{\"model\":\"gemma4:31b-cloud\"}' | jq -r '[.model_info | to_entries[] | select(.key | endswith(\".context_length\")) | .value][0] | \"ctx max: \\(.)\"'",
      "refresh_on_turn": true,
      "include_secrets": false
    }
  },
  "git": {
    "allow_write": false,
    "allow_network": false,
    "allow_destructive": false,
    "allow_force_push": false,
    "default_remote": "origin"
  },
  "lsp": {
    "search_paths": ["~/.local/bin"],
    "binaries": {"gopls": "/usr/local/go/bin/gopls"},
    "disabled": ["jdtls"]
  },
  "browser_paths": ["/opt/chromium/chrome"],
  "tool_states": {
    "web_search": true,
    "get_anchors": true,
    "git_status": true,
    "git_commit": false,
    "replace_anchors": true,
    "spawn_subagents": false,
    "lsp_active_servers": true,
    "lsp_hover": true,
    "lsp_definition": true,
    "lsp_references": true,
    "lsp_diagnostics": true,
    "lsp_workspace_symbols": true
  }
}
```

## OpenAI Codex (OAuth)

Codex authentication uses the OpenAI device flow and stores `codex_token_expires_at` in `config.json`; the `codex_access_token` and `codex_refresh_token` are kept as `${VAR}` placeholders backed by `auth.json` (see [**Secrets and `${VAR}` placeholders**](#secrets-and-var-placeholders)).

- **Mid-session refresh:** the token is checked before every request — main agent and each sub-agent — and refreshed proactively when it is expired or within 60 s of expiry, then persisted atomically. Refreshes are serialized, because Codex refresh tokens are single-use and parallel sub-agents would otherwise invalidate each other.
- **Reactive retry:** if the Responses API still answers `401` (a turn outliving the token), the provider refreshes once and retries instead of aborting the turn; a failed refresh is reported together with the original `401`.
- A refresh response that omits `refresh_token` never wipes the stored one.
- **Compatibility version:** model discovery resolves the latest stable Codex version using HTTP only, with a four-second total deadline. A successful lookup is cached for 24 hours; failures retry after five minutes. Offline/error fallback uses the last valid cached version, then the version injected at build time, then the embedded `codexversion/VERSION`; a version older than the build fallback is never selected. Cache failures are non-fatal. This version is shared by the model request's `client_version` query and `codex-cli/` User-Agent, and is distinct from fyc's release version.

## Usage

```bash
fyc              # start chat
fyc auto         # start chat with confirmation prompts disabled for this session
fyc config       # configure providers, models, and MCP servers
fyc --help       # show help
fyc --version    # show version and short binary SHA-256
fyc --hash       # print the full binary SHA-256
fyc serve        # start the AG-UI HTTP backend
fyc sandbox      # Windows: setup|status|reset the dedicated-user command sandbox
fyc status       # check for a newer public release
fyc update       # download, verify (SHA-256) and install the latest release
fyc models       # show the model catalog; 'models update' refreshes it from models.dev, 'models list' shows the configured providers
fyc sessions     # saved conversations: 'sessions list' | 'sessions show <id>' (--json for clients)
fyc add <src>    # install an Agent Plugin (skills + MCP) for this project
```

`--hash` prints only the running executable's SHA-256: 64 lowercase hexadecimal characters followed by a newline, suitable for copying or scripts. It does not load configuration, start chat, or show a banner. If the executable cannot be read, it reports an error on stderr and exits with status 1 instead of printing a checksum.

The startup banner and `--version` keep their existing 16-character `sha:`; this is a binary hash, not a Git commit. Different builds from the same commit can have different hashes. Release `checksums.txt` covers the downloaded archives, so those checksums are not the value reported by `--hash` for the extracted binary.

Inside the chat:

| Command | Purpose |
| --- | --- |
| `/help` | Show available commands. |
| `/auto [on\|off]` | Toggle autonomous execution for the current session. |
| `Ctrl+C` | Stop the current generation (on macOS it is `Ctrl`, not `Cmd`). |
| `Ctrl+O` | Toggle autonomous execution without typing a command. |
| `Ctrl+R` | Open a search bar for prompt history, case-insensitively, starting with the current draft. Results are listed newest first; ↑/↓ selects a result. ←/→ and Home/End move the search cursor, Backspace/Delete edits the query and `Ctrl+U` clears it. Enter/Tab recalls the whole prompt without sending it; Esc or `Ctrl+C` closes the search and preserves the draft and cursor, without quitting or interrupting a generation. In alt-screen mode, the mouse wheel scrolls the results and clicking one recalls it. Works in both inline and alt-screen modes. |
| Mouse wheel, `PgUp` / `PgDn`, `Shift+↑` / `Shift+↓`, `Ctrl+Home`, `Ctrl+End` | Scroll the transcript in the alt-screen TUI (the default); `Ctrl+End` returns to the live output. Outside input popups, the wheel scrolls the transcript instead of the input history. No effect in the inline REPL (`alt_screen: false`), where the terminal scrolls. |
| Left-drag, release | Select transcript rows — or the typed text, when the drag starts on the input bar — in alt-screen mode and copy them to the clipboard on release (`Shift`+drag selects with the terminal instead). A prompt-bar selection stays highlighted so the next key replaces or deletes it. |
| Double click, triple click on the prompt bar | Select the word under the pointer, or the whole line from the third click on, and copy it on release like a classic terminal. |
| `/airplane [on\|off]` | Toggle `web_search` and web-dependent commands. Equivalent to disabling/enabling `web_search` in tool settings. |
| `/undo [n]` | Rewind to before a turn: discard that turn and every later one, and put the conversation, the transcript, the files it changed (in every allowed root) and the anchor cache back to that boundary. See [Rewinding a turn](#rewinding-a-turn). |
| `/cd [path\|list\|remove <path>\|clear\|save [name]]` | Manage the workspace roots the session may touch: add a folder (directory picker or typed path), remove one, or save the whole set so a later run started in any of those folders can offer it again. Session-only unless saved. See [Multiple workspace roots](#multiple-workspace-roots-cd). |
| `/clear` | Clear chat context while keeping system messages. |
| `/retry` | Repeat the last failed provider request without rerunning completed tools. |
| `/delay <seconds>` | Persistently set delay before model requests. |
| `/temp [value\|omit]` | Show or set the global temperature. `/temp omit` (also `off`, `default`) sends no temperature at all, leaving the provider's own default in place; a number between 0.0 and 2.0 is sent as is. |
| `/reasoning` | Auto wizard for thinking/reasoning: it resolves the active model's profile and lists only what that model can express — Default, Off, Adaptive (when supported) and one row per graded level (Minimal → Max), each showing the concrete request fields it sends. Custom effort, `extra_body` and the per-provider wire fields live under **Advanced**. Warns when the model is not recognised (the default sends nothing). |
| `/sub on\|off` | Temporarily enable or disable the `spawn_subagents` tool for the current session. Disabled by default. |
| `/tools` | Open the Enable/Disable Tools menu from chat, then return to chat. |
| `/hooks` | Open the pre/post tool-execution hooks editor from chat. |
| `/sysprompt` | Edit the base system prompt (persona) from chat. |
| `/compact` | Summarize the conversation into a structured handoff and replace the history with it. |
| `/usage` | Show token usage as a table: requests, input, output, cache hit rate and cache writes for all time, the current calendar month and the current session (its sub-agents and compaction requests listed separately when present). Tokens only: no cost is estimated, since prices vary by provider and endpoint. Input is the whole prompt, cached tokens included. All time counts requests since the first one recorded (shown under the table); requests logged before `/usage` existed are counted only while their conversation logs are still on disk. |
| `/model` | Switch model for the current provider. |
| `/provider` | Switch provider and model. |
| `/mode [name]` | List modes or activate a persistent mode. Use `/mode chat` to return to normal chat. |
| `/skills <name> <prompt>` | Inject a local skill into a one-off prompt. |
| `/init [specification]` | Generate or refresh the repository `AGENTS.md` (the open [agents.md](https://agents.md) format). `/init` hands the model a constrained task: it explores the repository, documents only commands it verified in the manifests, CI workflows and task-runner configuration, and writes the file with the normal tools — creating it with `write`, or extending an existing one with `get_anchors`/`replace_anchors`. The optional argument is a specification: it decides the sections, the style and what to document or ignore. `/init help` shows the usage. See [Project instructions (AGENTS.md)](#project-instructions-agentsmd). |
| `/sessions` | Manage saved chat sessions for this workspace through an interactive menu: switch, new chat, rename, and delete (multi-select with a confirmation step). |
| `/plan ...` | One-shot planning mode. |
| `/debug ...` | One-shot debugging mode. |
| `/deep ...` | One-shot deep research mode. Hidden/disabled when `web_search` is disabled. |
| `/tutorial <question>` | Answer a question about using fyc with embedded documentation and no agent tools. Use `/mode tutorial` for a persistent tutorial conversation. |
| `exit` or `/exit` | Exit and save chat history. |

### Commands while the model is generating

A running turn does not lock the input. The commands that only read or change display and behaviour state — `/help`, `/auto`, `/airplane`, `/sub`, `/tools`, `/hooks`, `/sysprompt`, `/delay`, `/temp`, `/reasoning` and `/usage` — still run while the model works, and the turn keeps going. Their output is not written into the conversation, which the turn is writing at that moment: it appears as a transient notice right above the input bar (in both the alt-screen TUI and the inline REPL) for ten seconds, and nothing of it is added to the session. An interactive menu opened that way (`/tools`, `/reasoning`, `/hooks`, `/sysprompt`) behaves exactly as it does when idle.

## Status rows

The input bar (prompt `>`) is bracketed by two rules and keeps two rows of height by default, so the frame does not jump when a line wraps. The upper rule carries the provider values at its right end, where it is interrupted — `provider [type] (model) temp:x [mode:auto|manual]`, with the `temp:` segment drawn only when a temperature is actually sent, so an omitted one never shows, and with a label too wide for the terminal reduced to `[mode:…]` alone instead of a cut provider name. The lower rule is whole; on the row under it the status-bar hook line and the token stats of the last request sit on the left, the context gauge on the right — drawn only when the models.dev catalog documents the active model's context window:

```
⎇ main · git  prompt 3.2k · completion 1.1k · total 4.3k      ████░░░░ 62% 79.4k/128k
```

The figure is the same context size the compaction trigger uses (the provider's own prompt count extended with the local estimate, see [Auto-compaction](#auto-compaction)), against the `limit.context` of the catalog entry for the model that would actually be sent. The entry is picked for the active connection, not by model name alone: first the catalog provider that owns the provider's base URL (by host), then, for Ollama endpoints and `-cloud` models, `ollama-cloud`, then the model's first-party provider (`deepseek-*` → `deepseek`, `mistral-*` → `mistral`…), and only then any provider that lists the model. A step that finds the provider but no window falls through to the next. So a DeepSeek model reached through a Mistral key or a gateway still shows DeepSeek's own window, while a host that documents its own (smaller) window for the model wins when the base URL matches it. The bar turns yellow from 60% and red from 85%. It is re-measured after every turn and whenever the provider values change (`/model`, `/provider`, `/temp`, `Ctrl+O`); a model the catalog does not describe — or a catalog that is missing entirely — draws no row at all, never a gauge without a maximum the user could trust.

## Automatic retry

Two layers retry automatically, both bounded and both visible on the spinner as `retrying ... (n/N) in ...`:

- **HTTP request** (`providers/http_client.go`): `429`/`503`/`529` (rate limit, overload) are retried up to 40 attempts; `500`/`502`/`504`/`408` and transient connection errors up to 4, since those are more often a real failure than load shedding; "no such host" gets one retry. Backoff is exponential (1s → 2s → 4s … capped at 30s) with ±25% jitter, so parallel sessions and sub-agents do not retry in lockstep. A server-advertised wait (`Retry-After`, `retry-after-ms`, `x-ratelimit-reset-*`) wins over the computed backoff and is only ever lengthened (by up to 10%, at most 2s). Failures a wait cannot fix are returned immediately instead: a server wait over 60s, an exhausted billing quota (`insufficient_quota`) and permanent connection errors (bad certificate, malformed URL); the provider's own error is shown and `/retry` is available. Each attempt replays the request body and a failed connection pool is retired, so a retry never rides a dead socket. The spinner counts the wait down every second; Ctrl+C aborts it immediately.
- **Sampling request** (`providers.MaxStreamResends`, 3 resends): if a request fails before producing any visible output — the provider goes idle for its inactivity budget (120–240s, renewed by response body bytes), the connection drops mid-response, the provider reports an in-band overload/internal error (e.g. Anthropic `overloaded_error` on a `200` stream) or the stream ends without its terminal event — the same request is resent with the same jittered backoff. History is untouched and no tool has run at that point, so nothing is duplicated. This applies to the chat loop and to sub-agents (which have no manual `/retry`); compaction keeps its own fallback policy.

In the **alt-screen TUI**, transient sampling failures are also retried after text, reasoning or a provisional diff has appeared. The running frame snapshots the transcript at the sampling boundary, retracts only the failed request's completed and live output, and shows the retry countdown. Earlier completed tool batches and their effects remain untouched, even if the partial output caused the transcript cap to trim old rows. The retry budget is unchanged; when it is exhausted, the last attempt stays visible and `/retry` is offered.

In the **inline REPL, AG-UI and sub-agent panels**, visible output cannot be retracted, so a partially consumed stream is never replayed automatically. Request/authentication errors and user cancellation are never resent in either UI. The error is surfaced and the manual retry below takes over.

## Manual retry

After a provider error, `/retry` starts a fresh request from the last sampling boundary, not from the start of the user turn or the last streamed event. The original user prompt and all completed tool calls/results remain in context; `/retry` is not sent as a new user message. Tools already executed are not replayed, but the model can request new tools after the retry succeeds.

A manual retry regenerates that provider response from scratch. Partial text from the last failed attempt stays visible but is not added to the model history; partial tool calls are never executed. In alt-screen mode transient failures first use the bounded automatic retry above; `/retry` is the fallback after exhaustion or a non-retryable error.

Manual retry is available for any provider error, including endpoints that report rate limiting as HTTP 400. It uses the currently selected provider/model and settings, so you can adjust `/model`, `/provider` or `/reasoning` first. The failed turn's mode instructions and tool restrictions are retained, including when switching away from Gemini. Tool calls and results keep stable matching IDs even when Gemini did not supply them. The first retry request skips auto-compaction to preserve its sampling boundary; later tool batches follow the usual compaction policy. If a later batch triggers compaction, mode instructions remain present exactly once and persistent modes keep their injection state, so the next prompt does not add the same instructions again.

The checkpoint is runtime-only: restarting fyc, clearing or switching chats, sending a new prompt, or rewriting the conversation (for example with `/compact`) makes it unavailable. A successful response or user cancellation is not retryable. If the retry fails again, `/retry` remains available.

## Rewinding a turn

`/undo` returns the whole session — not just the messages — to the moment before a
turn's prompt was sent. The menu lists the turns newest first (the last exchange
is one key away); `/undo 3` picks a turn directly. A turn is discarded together
with every later one, and everything the discarded turns produced is rolled back:

- **Conversation**: the messages, the injected mode instructions of the discarded
  turns and the retry checkpoint go away; rewinding before the first prompt leaves
  an empty conversation in the same session.
- **Transcript** (alt-screen TUI only): the rows of the discarded turns are
  retracted. The inline REPL has no scrollback to retract, so it keeps them on
  screen and says so.
- **Files**: fyc keeps a journal of the workspace, refreshed at every turn
  boundary and after every tool that can write (`write`, `replace_anchors`,
  `delete`, `rename`, `move`, `copy`, `make_dir`, the mutating git tools and `sh`
  — a shell command is as much a model change as a patch). Rewinding restores the
  pre-turn bytes, recreates deleted files and removes the ones the turns created.
  The journal is copy-on-write: starting a turn only records the fingerprint
  (size, mtime) of every file, and the bytes are stored just before a call that
  names its target (`write`, `delete`, `copy`, …); a tool that can write anywhere
  (`sh`, a git rewrite, an MCP server) gets the whole workspace copied as its
  pre-image, once per file and in parallel. A file that changed without any pass
  capturing it is reported as not restorable instead of being overwritten.
- **Anchors**: the anchor cache is restored to the boundary, invalidations
  included, so the model can keep patching without re-reading a file.

Files changed *by you* after a turn are never overwritten silently: fyc compares
the content, asks once whether to restore them or keep your version, and drops the
anchor cache of every file it keeps. The journal itself is stored with the
session, so a resumed chat can still revert its files; the anchor cache is
runtime-only, and after a restart the model simply re-reads what it needs.

Limits keep a snapshot from copying a large tree: files above 8 MiB, more than
2,000 files or 64 MiB of new content in one turn are not captured, and the recap
lists them instead of pretending they were reverted. Ignored files, `~/.` paths
and anything outside the workspace are out of scope, as are the changes a
detached `sh` process (`persistence: true`) makes after the call returned.

## Multiple workspace roots (/cd)

A session normally has exactly one root: the folder `fyc` was started
in. `/cd` adds more, so a task can span a library, a shared checkout or a second
project without leaving the session.

```text
┌ Workspace roots (/cd) ─────────────────────────────────────────┐
│ Allowed roots (2):                                             │
│   /home/me/api (primary, relative paths resolve here)          │
│   /home/me/shared-lib (absolute paths only)                    │
│ > Add a folder…                                                │
│   Remove a folder…                                             │
│   Save this set for next time…                                 │
│   Done                                                         │
└────────────────────────────────────────────────────────────────┘
```

- **Adding** opens a directory picker (Enter opens a folder, `space` selects the
  one you are in, `h` goes up, `esc` cancels) and then asks whether the set is
  **only for this session** or should be **saved**. You can skip the picker with
  `/cd /path/to/folder`.
- **The primary root never moves.** Relative paths keep resolving against the
  folder fyc was started in and `sh` runs there; the extra roots are addressed
  by absolute path only. That is what the system prompt tells the model, and the
  startup header lists them under `roots:`.
- **Everything follows the root set**: the file tools, `grep`,
  `context_snapshot`, `@file` attachments (the suggestion list browses the
  primary root, but a typed absolute path resolves in any root), the `sh`
  sandbox (every root is bound
  read-write and every `.git` stays masked), the ignore rules (the `.fycignore`
  and `.gitignore` of each root, scoped to its own tree), the git tools, the LSP
  tools, sub-agents and `/undo`.
- **`AGENTS.md`**: each root gets its own chain, injected as a separate
  `<project_context>` block labelled with the root it belongs to (`# /path`), so
  the model always knows which project an instruction comes from. The byte
  budget applies per root.
- **Sub-agents** may be spawned in any allowed root: `subdirectory` is relative
  to the primary root, or an absolute path inside any allowed root. The sub-agent
  is then confined to that folder, exactly like a single-root session.
- **Git tools**: a read-only call without a path answers for every allowed root
  that is a repository, each section prefixed by its root (`## /path`); a call
  that names a path runs in the root that owns it, and mutating calls use that
  same root (the primary one when no path is given).
- **`/undo`** covers every root: the journal is keyed by root and relative path,
  so a turn that wrote in an extra root is reverted there too. A record whose
  root is no longer allowed is never restored.
- **Saving**: the set is stored as `workspaces` in `config.json` (name, roots,
  last use). Starting fyc **inside any of those folders** asks whether to load
  the set again, showing each candidate with the folders it would allow. Answer
  "Start with only this folder" to ignore it, or remove the entry with
  `/cd`… (saving again replaces it). Closing the question itself (`q`, `esc` or
  `Ctrl+C`) quits, exactly like the chat picker on startup.
- **Refused folders**: the filesystem root, your whole home directory and fyc's
  own configuration directory — and anything that **contains** them (`/home`,
  `/Users`, `~/.config`), because a parent grants the child just as well and
  would expose `~/.ssh` or the API keys in `auth.json`. A folder that contains
  an *allowed root* is a different case and is accepted with a warning, since it
  grants strictly more than what was already there.
- **Not covered**: `fyc serve` (the AG-UI backend), `/init` and the
  `@file` suggestions stay on the primary root; `/sessions` keeps keying the
  saved chats by it.

## Reasoning / thinking

`/reasoning` is a wizard over the **resolved profile** of the active model. It prints the detection (family, confidence, whether the models.dev catalog knows the model), the wire controls that profile exposes, and the exact fields the current selection sends now; then it offers one list: Default, Off, Adaptive when the model supports it, plus a row per graded level (`Minimal` → `Max`). A level is translated to whatever the model actually speaks — `reasoning_effort`, `output_config.effort`, a token budget or an adaptive toggle — and the row shows the concrete field it produces. Custom effort, `extra_body` and the raw per-provider wire fields are grouped under **Advanced**.

- A **local host** (`localhost`, `127.0.0.1`, …) is treated as a tolerant local inference server: it selects the *Local* profile even when the model name matches a known family (e.g. Ollama serving `qwen3:8b`), so the request sends `reasoning_effort` / `reasoning.effort` instead of a vendor-specific field the endpoint may ignore, and never asks for `reasoning.encrypted_content`.
- When a local endpoint sits in front of a proxy (LiteLLM, a gateway) that expects the *upstream* vendor's fields, the automatic choice is not enough: declare the placement per provider from `/reasoning → Advanced → Wire fields`. That override wins over both the built-in table and the catalog.

## Prompt caching

Anthropic requests ask for prompt caching in **two layers**. The **static prefix** — tool schemas and system prompt — is pinned with explicit `cache_control` breakpoints on the last tool and on the last system block, so it stays cached even when the tail diverges (a pruned screenshot image, a mode switch, compaction). The **growing conversation** is left to the server: a top-level `cache_control` enables automatic caching, where the API places the breakpoint on the last cacheable block and moves it forward as the conversation grows. Either way the marked prefix is written once and read at a fraction of the input price (and with less prefill latency) on every later turn.

- **Always on, no configuration.** Every Anthropic provider gets the breakpoints, custom `base_url` included. The request carries at most three of the API's four allowed breakpoints (last tool, last system block, automatic tail), and the `system` prompt is sent as a block list with one block per system message so its tail can be marked. A thinking block, an empty text block and a `tool_result` with no content are never marked. The breakpoint only pays off above the model's minimum cacheable length (1024 tokens on most current models, 4096 on Haiku 4.5); below it the request simply stays uncached, with no error.
- **Graceful three-level fallback.** An Anthropic-compatible endpoint with an older schema may refuse the field. Each refusal is remembered for the rest of the process and steps the request down one level: automatic + static breakpoints → explicit breakpoints only (the conversation tail is pinned explicitly instead, for a gateway with no top-level field) → no `cache_control` at all. The body is rebuilt and retried at each step, and any `cache_control` typed through `/reasoning → Advanced → Extra body` is dropped too, so a refusal never costs the turn. A refusal that does not name the field is reported as a normal API error. `FYC_ANTHROPIC_NO_CACHE=1` opts out up front.
- **Visible in the stats.** The status row shows `cache miss: 3.2k/48k` right after the context gauge: how many tokens of the last prompt were billed at full price, over the whole prompt (cache reads are the difference). It is left out when the provider reports nothing about caching, since its whole prompt is then uncached rather than a miss; conversation logs still record the read and write counts (`cached_tokens`, `cache_write_tokens`).
- Compaction rewrites the history, which invalidates the cached conversation prefix; the next turn writes it again.

## Sub-agent profiles

By default a sub-agent runs on the model active in the chat. A **profile** pins a different model (and provider) for a sub-agent, so cheap exploration can run on a small model while the main agent keeps the strong one.

- **Definition:** `subagent_profiles` in `config.json`, or **CLI Settings → Sub-agent Profiles**. A profile has `kind`/`provider`/`model` (same shape and meaning as `compaction_model`: `kind` is one of `gemini`, `codex`, `openai`, `responses`, `anthropic`; an empty `model` inherits the entry's model), an optional `description` and an ordered `fallback` list of further selections. Profile names cannot contain spaces.
- **Choosing one:** the main agent passes `"profile": "<name>"` per sub-agent in `spawn_subagents`. The configured names and their descriptions are listed in that tool's definition, so the model knows when to use each. An unknown name fails the whole call with the list of valid ones, instead of silently running the agent on another model. Without `profile`, the sub-agent uses `subagent_default_profile`, or the active model when none is set.
- **Fallback chain:** the profile's own model, then its `fallback` entries in order, then the model active at that moment. A model is skipped to the next one when its request fails, including a deleted provider entry or a revoked key. `subagent_on_failure` set to `abort` removes the last step (the active model), so the sub-agent fails with the list of errors instead. Entries that no longer resolve are skipped and reported, never fatal on their own, and duplicates are dropped. A stale `subagent_default_profile` degrades to the active model.
- **Stickiness:** once a model of the chain answers, the rest of that sub-agent's requests start from it, so a failing primary is not retried on every iteration. When the model changes, earlier reasoning content and signatures are dropped from the sub-agent's history, since they are only valid for the model that produced them. The final result carries a short note saying which model failed and which one finished.
- **Never writes the configuration:** profiles build providers from the entries' own credentials through the same path as the chat and the compactor. Switching with `/models` does not change profiles, and a profile never changes the active provider.

### Sub-agent budget

A sub-agent has an iteration budget and a wall-clock deadline. Defaults: 250 iterations unless `max_iterations` is passed in `spawn_subagents`, and 20 minutes. They are set with `subagent_default_iterations` (`0` = default) and `subagent_timeout_seconds` (minimum 30 s, `0` = default), or under **CLI Settings → Sub-agent Profiles → Limits**, where each value is a numeric field adjusted with ◀/▶ (PgUp/PgDn jump ten steps, `↵` confirms) instead of a text field. **There is no upper bound on either budget**: a hard task may legitimately need far more iterations, and the deadline is what actually stops an agent that goes nowhere.

Running out of budget never discards the work done. When the iterations or the time run out, one last request **without tool use** asks the model to report what it completed and what remains, and the main agent receives that as a `Status: partial` result introduced by a `⚠ Sub-agent stopped early` line. If that request fails too, the main agent gets a deterministic digest instead: the steps that ran (up to the last 40) and the sub-agent's last message. The same digest is appended when a model error ends a sub-agent after some tools already ran. The wrap-up has its own 90 s deadline; a user interruption (ctrl+c) never triggers it.

## Auto-compaction

Long sessions can grow past the model's context window. Auto-compaction summarizes the conversation into a structured handoff. By default it runs only before the first model request of each user turn, preserving the historical replacement format (system prompt, summary and acknowledgement).

Configure it under **CLI Settings → Auto Compaction**:

- **Auto Compaction:** toggles `compaction_enabled` (default `false`).
- **Compaction threshold:** adjusted with ◀/▶ (step `1000` tokens, range `1000`–`1000000`), persisted as `compaction_threshold` (default `32000`). The size is measured the way the provider measures it: the prompt tokens reported by the last request (including the cached part, which Anthropic reports separately as cache reads and cache writes), extended with the local estimate of the messages added since. The local estimate is a fallback only: it is used when no provider measurement exists, and whenever the reported figure is implausible next to it (an order-of-magnitude gap, e.g. a gateway that echoes a per-request delta while the history is hundreds of thousands of tokens).
- **Mid-turn compaction:** separate opt-in switch, `compaction_mid_turn` (default `false`, including migrated configurations). Requires **Auto Compaction** to be enabled. Checks before subsequent model requests too, only after every result in a tool batch has been recorded; never while streaming, executing tools or awaiting an AG-UI interrupt resume.
- **Compaction model:** which model writes the summary, under **CLI Settings → Compaction Model** (`compaction_model`). The default is **current**: the model active *at compaction time*, resolved again on every attempt, so a `/models` switch mid-session is followed. A dedicated model can be pinned by provider entry and model id (`{"kind": "anthropic", "provider": "Claude", "model": "claude-haiku-4.5"}`); `kind` is one of `gemini`, `codex`, `openai`, `responses`, `anthropic` and disambiguates provider entries that share a name across lists. An empty `model` inherits the entry's model. Pinning never changes the active provider: the compaction path builds a provider from the entry's credentials and never writes `config.json`.
- **Failure policy:** `compaction_on_failure`, also under **Compaction Model**. `fallback_current` (default) retries the summary **once** with the model active at that moment, without touching the configuration; `abort` interrupts compaction and leaves the history untouched. An interruption (ctrl+c, a cancelled run) is never retried, and the fallback is skipped when it would address the same provider entry and model that just failed.
- **Back** saves all settings; `q`/`esc` discards changes.

With mid-turn compaction enabled, automatic compaction keeps permanent system/developer instructions, the latest user request verbatim, active mode instructions and a recent suffix of complete exchanges. The recent suffix has a soft budget of one quarter of the configured threshold, capped at `8000` estimated tokens; a tool-call/result group is never split. An oversized group can be summarized as a whole, so a long active turn need not be retained in full. The replacement has no synthetic acknowledgement and the active task continues immediately.

The compactor is re-read from `config.Get()` on every attempt (a value copy of the configuration; provider entries are read from the live configuration), so a pinned provider entry that was deleted or renamed, a model the endpoint no longer serves, or a revoked key are indistinguishable from an API error: they follow the same failure policy. The fallback re-reads the configuration (the active model may have changed in the meantime) and compares the resolved provider entry and model, so a compactor pinned to the active model never repeats the request that just failed.

Before the summary is requested, the transcript handed to the compactor is pruned of duplicates: when a read-only snapshot tool (`read`, `get_anchors`, `ls`, `grep`, `context_snapshot`) was called again later with the same target, the earlier results become a one-line note and only the latest one is kept. Error results and short outputs are never replaced, and every result keeps its role, name and `tool_call_id`, so the call/result pairings stay valid. The pruning applies **only** to the summarization request: the live history and the saved session are untouched, so nothing is lost that compaction was not already replacing.

The context size is **always estimated locally** (`tokens.go`: characters/4 for text, area-based image cost, tool schemas included). Provider token counts are informational only. The threshold is an input-context safety margin, **not** the model's hard context limit: configure it low enough to reserve output tokens and provider framing overhead.

Compaction uses the active turn's cancellation context and commits history only after a nonempty summary with no tools, interruption, provider error or explicit unsuccessful finish reason. Compatible backends may omit `finish_reason` / `stop_reason`; missing metadata alone does not reject a summary, but explicit truncation or failure does. Failed or canceled summaries leave history untouched. Active mode instructions are restored before the next model request. In-turn candidates that do not reduce context are rejected; a target below 75% of the threshold and at most two attempts per user turn prevent immediate repeated compaction. Failures or insufficient summaries suspend automatic retries for the current context until its estimated size falls below the reset target.

`/compact` remains available manually and keeps the historical full-history replacement format; it does not enable mid-turn compaction.

## Tool Hooks (pre/post)

Tool hooks are user-configured shell commands executed around **every** tool call (built-in tools, MCP tools, and sub-agent tool calls).

Configure them from the config UI under **CLI Settings → Hooks**, or from chat with `/hooks`. Both hooks have an `enabled` switch and a `command` string.

- **Pre-tool hook** runs before the tool. If it exits with a non-zero status (or times out), the tool is **not executed** and its combined output is returned to the model as an error, so the model can react. On success its output is discarded.
- **Post-tool hook** runs after the tool, for side effects only (logging, notifications, dashboards…). Its exit status and output are deliberately ignored: they are neither added to the model context nor written to the CLI output.

Contract passed to each hook:

- Environment: `FYC_HOOK` (`pre_tool`/`post_tool`), `FYC_TOOL_NAME`, `FYC_TOOL_ARGS` (raw JSON arguments). The parent environment is inherited.
- stdin: a JSON payload `{"hook":"pre_tool","tool":"sh","arguments":{...}}`; the post hook additionally includes `"result"` with the tool output.
- Working directory: the project root (the restricted root).
- Timeout: 30 s per invocation; captured output is capped at 10 KB.

Hooks run through the platform shell (`sh -c` on Unix, `cmd /C` on Windows) **outside** the `sh` tool sandbox to give the user total control: treat them as code you trust. Hooks are completely inaccessible to the agent, as is the `config.json` that contains them; they cannot be reached or modified from the agent's process. Disable a hook (or leave its command empty) to make it a no-op.

## Status bar hook

The status-bar hook renders a custom line under the token stats, so you can keep an eye on your provider balance ("credits: $4.82") or any other number — customised **per provider**.

Configure it from the config UI under **CLI Settings → Status Bar Hook**: pick a provider (or **All providers (default)**), then edit its hook. The editor exposes:

- **Enabled:** the on/off switch for the selected hook.
- **Command:** the shell command to run.
- **Include API keys/tokens:** when on, the active API key/token is exported to the command as `FYC_API_KEY`. Off by default — a secret is never handed to a command unless you ask.
- **Refresh interval (s):** background refresh period; `0` disables it.
- **Refresh on every turn:** re-run the command after each assistant turn.
- **← Back:** applies the changes and returns to the provider selector.

Contract passed to the command:

- Environment: `FYC_HOOK=status_bar`, `FYC_PROVIDER` (human-readable), `FYC_PROVIDER_KEY` (the key used to select the hook), `FYC_PROVIDER_TYPE`, `FYC_MODEL`, `FYC_BASE_URL`, plus `FYC_API_KEY` when **Include API keys/tokens** is on. The parent environment is inherited.
- stdin: a JSON payload with the same provider information (never the secret).
- Working directory: the project root (the restricted root).
- Timeout: 8 s per invocation; only the **first non-empty stdout line** is shown (capped at 200 runes).

Error handling is deliberate: a failing command (non-zero exit), a timeout or an empty result is **silent**. The last successful value stays on screen; when there is no previous value (e.g. the first turn fails) nothing is shown. Switching provider drops the remembered value, so a value produced for one provider is never attributed to another. Errors are never rendered in the bar — a command that wants feedback can log to a file itself.

JSON fields: `hooks.status_bar` (the hook that applies to every provider without an override, i.e. **All providers (default)**) and `hooks.status_by_provider` (per-provider overrides, keyed by the active provider name or, as a fallback, its type). Each hook is `{"enabled", "command", "interval_seconds", "refresh_on_turn", "include_secrets"}`; the `enabled` flag of the selected entry is its on/off switch. There is no slash command: configure it from `fyc config` or by editing `config.json` directly.

## System prompt (persona)

The top of the system prompt — the "persona" preamble (identity line, current date/working directory/OS, and the user-preferences header) — is user-editable. Everything else stays dynamic: the tool-derived `<rules>` block is still rebuilt from the enabled tools, and preferences are still loaded from disk.

Edit it from the config UI under **CLI Settings → System Prompt (persona)**, or from chat with `/sysprompt`. The stored template lives at `SYSTEM_PROMPT.txt` (see [**Runtime Files**](#runtime-files)); when the file does not exist the built-in default is used, so behaviour is unchanged out of the box. The submenu offers **Edit in &lt;editor&gt;** — the label names the editor that will actually be launched (honours `FYC_EDITOR`, `$VISUAL`, `$EDITOR`, then falls back to `nano`/`vim`/`vi`, and shows `$EDITOR` only when nothing resolves) — **Preview rendered prompt**, and **Reset to default**.

Placeholders use the `${VAR}` form:

- **Only environment variables are substituted — no shell invoked.** The value of `VAR` is written verbatim and the substituted text is never re-processed.
- Built-in variables provided by the CLI: `${FYC_TODAY}` (formatted current date), `${FYC_CWD}` (working directory), `${FYC_ROOTS}` (the additional workspace roots allowed with `/cd`, comma-separated; empty in a normal single-root session), `${FYC_OS}`, `${FYC_SHELL}` (the OS-specific shell note — `cmd.exe`/PowerShell/Schannel on Windows, the tmpfs sandbox elsewhere) and `${FYC_PREFERENCES}` (the contents of `PREFERENCES.txt`).
- Any other `${VAR}` is read from the process environment; **if the variable is unset the placeholder becomes an empty string**.
- **This template never reads `auth.json`.** The persona lookup is the process environment only; the secret store is deliberately kept out of it, so a `${VAR}` here can never pull a credential out of `auth.json`.
- Example: `You are a graphic designer. Today is ${FYC_TODAY}.`

The default template is:

```text
You are an agentic CLI assistant. You operate directly on the filesystem inside a restricted sandbox. You act, verify, and report — you do not explain unless asked.

Today: ${FYC_TODAY} | Working directory: ${FYC_CWD} (writes restricted here) | OS: ${FYC_OS} | ${FYC_SHELL}

User Preferences:
${FYC_PREFERENCES}
```

## Project instructions (AGENTS.md)

`fyc` reads repository instruction files and injects them into the system prompt as a single `<project_context>` block, so a repo's conventions reach the model automatically.

- **Chain, repo root → cwd:** it walks from the repository root (the first ancestor containing a VCS marker, `.git`/`.hg`) down to the working directory, taking **at most one file per level**. Shallow files come first, deeper ones are appended. When no VCS marker exists only the working directory is scanned, so directories above the project are never injected.
- **Precedence per directory:** `AGENTS.override.md` > `AGENTS.md` > the fallbacks (`CLAUDE.md`, then `GEMINI.md` by default). Empty files are skipped and the next candidate is tried.
- **Byte budget:** the combined content is capped (default `32768` bytes). The file crossing the budget is truncated and marked `(truncated)`; deeper levels are dropped entirely.
- **Rendering:** the chain becomes one `<project_context>` block whose header states it is *context only* — the user's prompt and the dynamic `<rules>` block keep precedence. The block is omitted when no instruction file is found, leaving the prompt unchanged.

Enabled by default. It is not exposed in the config UI; the JSON fields are `agents_md_enabled`, `agents_md_max_bytes`, and `agents_md_fallback_filenames`.

The chain is re-read once at the start of every turn and the system prompt is re-rendered only when the content actually changed, so a file written by `/init` — or edited outside fyc — is in effect from the next turn, without restarting the session. The change never invalidates a `/retry` checkpoint: the retry fingerprint deliberately ignores system messages.

`/init` is the generator: it does not write the file itself, it hands the model a task that keeps the standard's rules (plain Markdown, no required fields, the closest file wins, living documentation) and the quality bar (only verified commands, high-signal non-obvious facts, no generic or task-scoped advice, well under the byte budget). The optional argument is a specification that overrides the default structure; an existing `AGENTS.md` is extended in place instead of being overwritten, and `AGENTS.override.md` is reported because it outranks the generated file.
## Modes

`fyc` includes dedicated prompt modes in `modes/`:

- **Plan** (`/plan`): inspect the project and propose an implementation plan before changing files.
- **Debug** (`/debug`): investigate a bug, explain the root cause, and propose a fix.
- **Deep Research** (`/deep`): perform multi-step web research with source verification. It requires `web_search`; disabling it through `/airplane` or `/tools` hides/blocks `/deep`. No browser is needed for HTTP research. When sub-agents are enabled, this mode adds a stricter multi-round sub-agent research protocol.
- **Tutorial** (`/tutorial`): answer questions about using fyc from its embedded product documentation. It exposes no tools, so it cannot inspect, execute, or modify the workspace.

Modes can be used one-shot with their prefix or made persistent with `/mode`. For example, `/tutorial How do I configure reasoning?` answers one question in tutorial mode; `/mode tutorial` keeps it active for follow-up questions, and `/mode chat` returns to normal chat.

Each mode also carries its **own tool set**, applied on top of the tools enabled in the settings:

- **Plan** and **Debug** hide the tools that mutate the workspace (`write`, `replace_anchors`, `str_replace`, `delete`, `make_dir`, `copy`, `move`, `rename`); read-only tools and `sh` stay available. These modes are not truly read-only because `sh` is kept as a multi-purpose tool for advanced investigation and planning — for instance, to run an inline Python script to verify the schema of a large JSON — before proposing formal changes. Note that any tool (including `sh`) can be disabled via `/tools`, and in any conflict between a mode's tool set and the user's configuration, the user's setting always wins.
- **Deep Research** exposes only `web_search` and `spawn_subagents`.
- **Tutorial** exposes no tools and is conversational only.

The mode tool set is **idempotent with respect to the settings**: it only ever *narrows* the configured tools. A tool disabled in `tool_states` (or through `/tools`, `/sub`, `/airplane`) is **never re-enabled** by a mode — the user setting always wins. Leaving a persistent mode (`/mode chat`) or reaching the end of a one-shot turn restores the normal tool set.

## Built-in Tools

The model receives built-in tools declared in `globals.go` and executed by `tools.ExecuteTool`. MCP tools are appended at startup after configured servers initialize.

Main groups:

- **Web**: `web_search` tries bounded HTTP fetching first, negotiating `text/markdown`, and uses Playwright only for blocked/JavaScript-dependent pages. Rendering waits best-effort for DOM stability and retries short JS shells with a longer wait. HTML extraction prefers semantic main content, falls back to a cleaned body when Readability loses too much, and converts tables to Markdown. JSON, plain text, raw files and text-based PDFs use dedicated paths; scanned PDFs need OCR. Payloads include final `url`, `title` when present, HTTP `status` and `content_type`; blocked/CAPTCHA/error pages return explicit errors with response metadata, not fake content.
  - Searches use Startpage by default, falling back to DuckDuckGo and Brave on errors, challenges or unrecognized/empty results. Results are extracted with engine-specific selectors as `{title, url, snippet}`. `search_page` (1–10) selects the engine page independently of `page`; DuckDuckGo follows the server-issued POST cursor rather than guessing GET offsets (a missing/blocked cursor is an explicit error). `region` and `language` are best-effort engine preferences. Structured results on document page 1 have their own bounded budget; `results_truncated`/`results_total` announce omissions, and the full result text remains windowed.
  - **Document windows** retain `page`, `pages`, `total_chars`, `truncated`, `next_page`, `outline` and case-insensitive `find`. `max_chars` defaults to `24000`. Out-of-range windows are explicit errors. The 32-entry cache preserves metadata for 10 minutes, deduplicates concurrent requests and caches definitive blocks briefly (30 seconds); non-routing URL fragments/tracking keys do not split cache entries, but SPA hash routes, trailing slashes and functional query parameters remain distinct. At most four fetches run concurrently within a 60-second fetch budget; cancellation stops queued requests, HTTP and browser pages without cancelling another subscriber. Raw documents are limited to 8 MiB/100,000 DOM nodes and extracted text to 4 MiB; PDFs have a 2,000-page limit.
  - Tracker subresources are blocked, browser cookie banners are accepted, and screenshots/media are not downloaded. Private/loopback/link-local/metadata destinations are blocked by default, including redirects and subresources; HTTP connections are pinned to validated DNS addresses and the browser uses a validating proxy. For trusted local development only, set `"crawl": {"allow_private_networks": true}` in config. Browser web security/site isolation stay enabled; Chromium sandboxing is enabled except for Linux root or the explicit container opt-in `crawl.disable_sandbox`. The browser still runs outside the shell sandbox.
- **Project inspection**: `context_snapshot`, `ls`, `read`, `grep`. For `grep`, `path` selects a directory (searched recursively) or a single literal file (only that file is searched). `include_glob` and `exclude_glob` further filter the selected scope; they never broaden a single-file search.
- **Output caps**: the tools that can read an unbounded amount of content are bounded so a single answer cannot swamp the model context. `read` and `get_anchors` return at most 2000 lines / 100 KB per call (`offset` is the 1-based first line, `limit` the max lines; the file is still cached whole for anchored edits), `grep` returns at most 200 matches / 64 KB (`head_limit` up to 1000), on top of the existing caps of `sh` (32 KB), `sniff` (16 KiB), git (200 KB), `context_snapshot` (30 KB) and `web_search` (paged). Every cut is announced on the **first line** of the result with the totals (`[read: lines 1-2000 of 51234 …]`, `[grep: showing 200 of 1832 matches …]`), so a truncated answer is never mistaken for a complete one.
- **Editing/filesystem**: `get_anchors` (read file with anchors), `replace_anchors` (apply changes via anchors), `str_replace` (replace an exact string, no anchors needed), `write`, `make_dir`, `delete`, `copy`, `rename`, `move`.
- **Anchored Editing Workflow**: The system prioritizes `get_anchors` to establish line anchors: each line is returned as `anchor§content`, where `anchor` is a short opaque token such as `k7fwd`: a 3+ character id (from an alphabet without look-alikes; ids are scrambled, never sequential, and never reused within a session) followed by 2 check characters derived from it, and `§` only separates it from the content. `replace_anchors` takes the whole anchor as `start_anchor`/`end_anchor`; an anchor with missing or wrong check characters is refused without writing, which catches a mistyped anchor that happens to spell another line's id (about 1 wrong token in 961 would still pass). If the file was changed outside the edit flow, the snapshot is reconciled with a Myers diff: patches on untouched lines keep working, while a patch that targets a changed line is refused without writing, with `expected "…" but got "…"` and the line's new anchor. Lines bordering a change get a one-time warning, and a range cannot replace lines added on disk that the model has not been shown. A change that only touches line endings or the final newline drops the cache and requires `get_anchors` again. After a patch, every line outside the replaced range keeps its anchor by position, even when identical lines sit next to each other, so an anchor you already hold for an untouched line stays valid.
- **Execution**: `sh` returns as soon as a command finishes, with its output and exit status. With `persistence:false` (default), it waits for completion, cancellation or a timeout: `timeout_seconds` defaults to `120` and accepts integers from `1` to `300`; timeout/cancellation terminates the process and returns an explicit error with the collected output, never a background PID. With `persistence:true`, the timeout parameter is ignored: a command still running after 10 seconds is registered and kept alive across turns for `sniff`/`kill`; a command that finishes earlier returns immediately without registration. A persistent process keeps writing into a bounded in-memory tail buffer (last 512 KiB), and `sniff` reads it back as a log tail: it **never returns the whole log** — `last_n` (default `50`, max `500` lines), `max_bytes` (default `16 KiB`, max `64 KiB`) and an optional `pattern` regex (keeps only matching lines, each prefixed with its line number) are always enforced together.
- **MCP**: `list_mcp_resources`, `list_mcp_resource_templates`, `read_mcp_resource`, plus dynamically loaded MCP tools named as `<server>__<tool>`.
- **Skills**: `skills_discovery`, `read_skill`. The tool searches for skills in the following order (project-level takes priority): `<config dir>/skills` (see [Runtime Files](#runtime-files)), `~/.agents/skills`, `~/.claude/skills` (global), `[root]/.claude/skills`, `[root]/.fyc/skills`, and `[root]/.agents/skills`.
  - Skills in `<config dir>/skills` are intended for fyc-specific workflows, whereas those in shared directories (like `~/.agents/skills` or `~/.claude/skills`) are meant to be harness-agnostic and shared across different AI agents. Shared directories use the user home (`%USERPROFILE%` on Windows); they do not require `HOME` to be set on Windows.
- **Interaction**: `questionary`.
- **Preferences**: `read_user_preferences`, `update_user_preferences`.
- **LSP**: `lsp_active_servers`, `lsp_hover`, `lsp_definition`, `lsp_references`, `lsp_diagnostics`, `lsp_workspace_symbols`. These are runtime-auto-disabled when the workspace has no compatible language server available; a 30-second heartbeat keeps rescanning and re-enables them if supported servers/languages appear. See [**LSP servers**](#lsp-servers) for discovery and the `lsp.*` configuration.
- **Git**: `git_status`, `git_diff`, `git_log`, `git_show`, `git_blame`, `git_ls_files`, `git_config`, `git_add`, `git_commit`, `git_switch`, `git_restore`, `git_stash`, `git_init`, `git_branch`, `git_remote`, `git_fetch`, `git_pull`, `git_push`, `git_clone`, `git_reset`, `git_merge`, `git_rebase`, `git_cherry_pick`, `git_revert`, `git_tag`. Only the read-only ones are enabled by default; see **Git tools** below.
- **Delegation**: `spawn_subagents`, disabled by default and exposed only when enabled persistently through `/tools`/config or temporarily with `/sub on`.
- **Computer use**: `computer` (screenshot, mouse, keyboard on the real desktop), implemented natively in Go on Linux, Windows and macOS (no external tools, no cgo), disabled by default; on Linux it works on X11 as well as on Wayland through the XDG desktop portals. It is hidden automatically when the active provider cannot receive images inside tool results (OpenAI Chat Completions, Gemini < 3) and a notice explains how to switch provider. Sub-agents never receive it.
- **Media**: `read_media` reads an image file (PNG, JPEG, GIF) from the workspace and attaches it to the tool result so the model can see it; large images are downscaled automatically. Disabled by default; hidden automatically when the active provider cannot receive images inside tool results (OpenAI Chat Completions, Gemini < 3).

Tool state is persisted in `tool_states` inside `config.json` and can be managed via the config UI or directly from chat using `/tools`. Missing entries use defaults: enabled for every built-in tool except `spawn_subagents`, `computer`, `read_media` and every git tool that can mutate the repository (only read-only git tools are enabled). Disabling `get_anchors` also disables `replace_anchors`. Disabling `web_search` activates the same restrictions as `/airplane on` and removes web-search instructions from the crafted system prompt.

LSP tools have an additional runtime availability layer: even if enabled in `tool_states`, they are hidden from the model when no relevant LSP server is discovered for the current workspace. The app rescans every 30 seconds and exposes them automatically when compatible servers/languages become available. If all LSP tools are manually disabled in `/tools`/config, this heartbeat stops.

`web_search` remains available without a browser through its HTTP path. Installing/configuring a browser enables JavaScript fallback on subsequent requests; `/airplane` and `tool_states.web_search` still control whether the tool is exposed.

The system prompt is crafted dynamically from enabled tools: web, skills, and anchored-edit rules are included only when the related tools are available. User preferences are still loaded into the prompt when present, and the `read_user_preferences`/`update_user_preferences` guidance (including the "pre-loaded, do not call it early" note) is emitted only while that tool is enabled. The base "persona" preamble is user-editable (see **System prompt (persona)**).

Most file mutations, command execution, MCP tool calls, and other sensitive actions ask for confirmation unless auto mode is active.

## LSP servers

When a workspace contains a supported language, the LSP tools start the matching language server and expose it to the model. Servers are discovered automatically, and the resolution order is **user configuration first** — anything you set in `config.json` wins over the auto-detected sources:

1. `lsp.binaries` — an explicit executable per server name.
2. `lsp.search_paths` — extra directories scanned for the server binary.
3. the system `PATH`.
4. Neovim Mason (`~/.local/share/nvim/mason`, `%LOCALAPPDATA%\nvim-data\mason`).
5. VS Code extensions.
6. Zed's languages cache (Linux `$XDG_DATA_HOME/zed/languages`, macOS `~/Library/Application Support/Zed/languages`, Windows `%LOCALAPPDATA%\Zed\languages`).

`lsp.disabled` lists server names that must never be started (e.g. a heavy server you do not want in this project). Names are canonical (the key of the table in `lsp/discovery.go`, e.g. `gopls`, `rust-analyzer`, `pyright`, `tsserver`, `jdtls`).

Example:

```json
"lsp": {
  "search_paths": ["~/.local/bin"],
  "binaries": {"gopls": "/usr/local/go/bin/gopls"},
  "disabled": ["jdtls"]
}
```

A leading `~` in `search_paths` and `binaries` is expanded to the user home. These fields are **not** exposed in the config UI yet: edit `config.json` directly. A bad path is ignored rather than fatal, so a typo simply falls through to the next source. On Windows the launcher extension is optional: a `binaries` entry written without `.exe`/`.cmd`/`.bat` is resolved like the search paths.

## Git tools

`fyc` ships dedicated `git_*` tools instead of shelling out through `sh` (the command sandbox masks `.git`), so the model gets real version control with explicit, per-tier permissions.

### Permission tiers

| Tier | Tools | Default | Permission |
| --- | --- | --- | --- |
| Read-only | `git_status`, `git_diff`, `git_log`, `git_show`, `git_blame`, `git_ls_files`, `git_config` | enabled | none (no prompt) |
| Local write | `git_add`, `git_commit`, `git_switch`, `git_restore`, `git_stash`, `git_init`, `git_branch`, `git_remote` | disabled | `git.allow_write` |
| Network | `git_fetch`, `git_pull`, `git_push`, `git_clone` | disabled | `git.allow_network` |
| Destructive | `git_reset`, `git_merge`, `git_rebase`, `git_cherry_pick`, `git_revert`, `git_tag` | disabled | `git.allow_destructive` |

- **Every tool that can mutate the repository starts disabled**, because a tool that is not in the model's tool list cannot be reached through `/auto` either. Enable the ones you want from `/tools` (or the config UI); the read-only group is already on.
- When a mutating tool is enabled but its tier is not yet granted, the app asks with **Allow / Deny / Allow always / Deny with suggestion**; "Allow always" persists the tier in `git.allow_*`. Destructive prompts put **Cancel** first, so a bare Enter refuses the operation. Every tier prompt also offers **See details**, listing the tier, the action and the exact `git` command (argv) that will run, plus the workspace root.
- `git reset --hard` additionally asks for a typed confirmation (`RESET`) outside auto mode because it discards working-tree changes.
- **Force push:** `git_push` accepts `force_with_lease` only when `git.allow_force_push` is `true`. Plain `--force` is never offered, and this rule holds even in auto mode.
- Mixed tools report the tier of the single action: `git_branch`, `git_remote`, `git_stash` and `git_tag` with `action=list` are read-only (no prompt), while create/delete/rename need the write tier (`git_tag` create/delete and a forced branch delete need the destructive one).
- The remote used by `git_fetch`/`git_pull`/`git_push` defaults to `git.default_remote` (fallback `origin`).

### Execution model

- With several allowed roots, a read-only git call without a path answers for each root that is a repository (sections prefixed by `## /path`); a call that names a path, and every mutating call, runs in the root that owns it (the primary root when no path is given). `git` is invoked directly with an argv (no shell), from that root, with a sanitized environment: `GIT_TERMINAL_PROMPT=0` (never blocks asking for credentials), no pager, no editor (`GIT_EDITOR=true`, `GIT_SEQUENCE_EDITOR=:`), `GIT_MERGE_AUTOEDIT=no`, `LC_ALL=C`, and `GIT_DIR`/`GIT_WORK_TREE`/`GIT_CONFIG_*` stripped so the parent environment cannot redirect git elsewhere.
- Timeouts: 30 s for local operations, 5 minutes for network ones. Output is capped (200 KB / 2000 lines) and credentials are redacted (URL userinfo, `token=`/`password=` pairs, `Authorization` headers).
- Paths supplied by the model must resolve inside the workspace (traversal, absolute paths outside it and `.git` internals are rejected) and are always passed after `--`; revisions, branch names and `stash@{n}` references are validated against a conservative character set, so an argument can never be mistaken for an option.
- Commit messages are piped through stdin (`git commit --file -`): no shell, no temporary files.
- Git tools are hidden when `git` is not installed. Outside a repository only `git_init` and `git_clone` stay visible, so the model can bootstrap one. Availability is refreshed at startup, on `/tools` and every 30 seconds.
- **Sub-agents never receive git tools:** `tools/subagents_policy.go` filters them out of the tool list handed to a sub-agent and blocks them again at dispatch time, so repository-wide operations always stay under the main agent's permission prompts.

## MCP Servers

MCP servers are configured through:

```bash
fyc config
```

Supported transports:

- `stdio`: command, arguments, and environment variables
- `sse`: HTTP SSE endpoint with optional headers
- `streamableHttp`: streamable HTTP endpoint with optional headers

Configured MCP servers can be enabled/disabled from the config UI. MCP resource tools can also be hidden from the AI through the global Enable/Disable Tools menu. On startup, the app initializes enabled MCP servers, loads their tools, prefixes each tool name with the server name, and retries once on EOF / client-closing errors by reconnecting the session.

## Plugins (`fyc add`)

`fyc add <source>` installs a portable [Agent Plugins 1.0.0](https://agent-plugins.org/) package: a root `plugin.json`, `skills/<name>/SKILL.md` directories and an optional `mcp.json`. Sources: a local plugin directory, `owner/repo`, a GitHub repository URL, or an HTTPS ZIP with `plugin.json` at its root. Options: `--project` (default) or `--global` scope, `--ref` (GitHub branch/tag/commit, default `HEAD`), `--subdir` (plugin directory inside the source), `--replace` (review and replace an existing installation), `--yes` (approve without the prompt).

```bash
fyc add ./my-plugin
fyc add owner/repo --subdir plugins/my-plugin --ref v1.0.0
fyc add owner/repo --global
fyc add ./my-plugin --replace
```

- **Scopes.** Project scope installs into `<root>/.fyc/plugins/<name>` and applies only to sessions started in that directory; `--global` installs into `<config dir>/plugins/<name>` for every project. A project plugin overrides a global plugin with the same name. Skills and MCP servers are namespaced `<plugin>--<component>`.
- **Approval and integrity.** The installer snapshots the package, previews its skills and MCP commands (credential values hidden) and asks for confirmation. The approval record — including a SHA-256 digest of every installed file — lives in `<config dir>/plugins.json`, never in the repository: cloning someone else's `.fyc/plugins` does not approve their MCP processes. At startup every installed file is re-hashed; a bundle that changed or cannot be read is disabled with a notice until you review it again with `add --replace`. Update the source and reinstall rather than editing the installed copy; delete the installed directory to uninstall.
- **What is read from a local source.** Repository metadata (`.git`, including a linked-worktree pointer file) and dependency/cache directories (`.venv`, `venv`, `node_modules`, `__pycache__`, `.pytest_cache`, `.ruff_cache`, `.mypy_cache`, `.tox`, `.nox`) are skipped: they embed machine-specific paths and can never be portable plugin content. Symlinks and special files anywhere else are refused, as are unsafe archive paths, escaped destinations and oversized packages (8 MB per file, 64 MB total, 4096 files).
- **Runtime.** No install scripts or hooks run. MCP servers start in the next session; **local MCP commands run on the host, outside the tool sandbox**, with their working directory set to the plugin root. fyc exports `PLUGIN_ROOT` (the installed bundle) and `PLUGIN_DATA` (`<config dir>/plugin-data/<scope>/<name>`, the mutable data directory) to stdio servers, and points `PYTHONPYCACHEPREFIX` and `UV_PROJECT_ENVIRONMENT` at `PLUGIN_DATA` so Python bytecode caches and uv environments stay out of the integrity-checked bundle; a plugin can override either through its own `env`. Keep every file the server writes under `${PLUGIN_DATA}`: anything left in the plugin root changes the digest and disables the plugin at the next start.
- **Credentials.** Use `${VARIABLE}` placeholders, never literal secrets. Missing values can be entered at install time with a masked prompt (skipped with `--yes`) and are stored in `auth.json`; the environment is the fallback. A plugin whose credentials are missing stays installed but its MCP servers stay disabled until configured. HTTP servers needing OAuth use an explicit login: `fyc mcp login <plugin>--<server>` (see [MCP servers](#mcp-servers)).
- **Not supported:** installation scripts, hooks, host-specific MCP extensions, legacy Codex/Claude manifests and marketplace catalogs.

## Runtime Files

`<config dir>` is `store.ConfigDir()`: `~/.config/fyc` on Linux, `~/Library/Application Support/fyc` on macOS, and `%APPDATA%\fyc` on Windows. `FYC_CONFIG_DIR` overrides it on every platform; Linux also honours an absolute `XDG_CONFIG_HOME`. Configuration, secrets, the model catalog, fyc skills, preferences and the persona all use this directory.

| File | Purpose |
| --- | --- |
| `<config dir>/config.json` | Persistent app configuration, versioned (`schema` field). Secrets are stored as `${VAR}` placeholders. |
| `<config dir>/auth.json` | Secret store: `{"VAR": "secret"}` values backing the `${VAR}` placeholders in `config.json` (0600). |
| `<config dir>/.gitignore` · `.fycignore` | Auto-created (only when absent) ignore files listing `auth.json` and the `.bak` copies, so a backup of the configuration directory never commits a secret. |
| `<config dir>/PREFERENCES.txt` | Global user preferences loaded into the system prompt. |
| `<config dir>/SYSTEM_PROMPT.txt` | User-editable base system prompt (persona) with `${VAR}` placeholders. |
| `<config dir>/skills/`, `~/.agents/skills/`, `~/.claude/skills/`, `[root]/.claude/skills/`, `[root]/.fyc/skills/`, `[root]/.agents/skills/` | Installed skills. `[root]` is every allowed root, the primary one first. |
| `<config dir>/models.json` | The models.dev catalog. `fyc models update` overwrites the installed copy; `./update_catalog.sh` refreshes the bundled `models/catalog.json` for releases. The installers copy the bundled catalog here. Missing/empty is fine: `/reasoning` simply shows no catalog line. |
| `<config dir>/plugins.json` | Approval records for installed plugins (scope, path, SHA-256 digest of every file). Written by `fyc add`; see [Plugins](#plugins-fyc-add). |
| `<config dir>/plugins/` · `[root]/.fyc/plugins/` | Installed plugin bundles (global and project scope). Integrity-checked at startup; never edited in place. |
| `<config dir>/plugin-data/<scope>/<name>/` | Mutable per-plugin data (`PLUGIN_DATA`): credentials-adjacent state, redirected Python bytecode caches and uv environments. Outside the integrity-checked bundle. |
| `${XDG_CACHE_HOME:-~/.cache}/fyc/codex-version.json` | Stable upstream Codex compatibility version and last successful check; uses the platform cache directory (`FYC_CACHE_DIR` override), with atomic writes and `.bak` recovery. |
| `~/.fyc_history` | Prompt history, capped at the most recent 500 entries with consecutive duplicates collapsed. |
| `${XDG_CACHE_HOME:-~/.cache}/fyc/<cwd-hash>/index.json` | Per-workspace session index: one entry per chat (id, title, timestamps, message count). |
| `${XDG_CACHE_HOME:-~/.cache}/fyc/<cwd-hash>/sessions/<id>.json` | One versioned file per chat session; the most recent 50 are kept. |
| `${XDG_CACHE_HOME:-~/.cache}/fyc/<cwd-hash>/blobs/<sha256>` | Content-addressed image payloads referenced by messages (garbage-collected when unreferenced). |
| `${XDG_CACHE_HOME:-~/.cache}/fyc/<cwd-hash>/undo/<id>/journal.json` | The undo journal of a session: what each turn changed on disk, in every allowed root (each record carries its root), so `/undo` can put the files back (removed with the session). |
| `${XDG_CACHE_HOME:-~/.cache}/fyc/<cwd-hash>/undo/<id>/blobs/<sha256>` | Content-addressed pre-images referenced by the undo journal. |
| `${XDG_CACHE_HOME:-~/.cache}/fyc/<cwd-hash>/chat.json` | Legacy single-file chat history: migrated into `sessions/` on first read, then renamed `chat.json.migrated`. |
| `${XDG_CACHE_HOME:-~/.cache}/fyc/logs/<session-id>/events.jsonl` | One diagnostic stream per conversation, shared by its main agent, sub-agents and compaction requests. Resuming appends to the same stream. |
| `${XDG_CACHE_HOME:-~/.cache}/fyc/usage.json` | Per-day token totals behind `/usage` (requests, input, output, cache read/write; never prompts, responses or cost). It lives outside the conversation logs so the all-time and monthly figures survive log pruning and deleted sessions; when missing or corrupt it is rebuilt from the logs still on disk. |
| `${XDG_CACHE_HOME:-~/.cache}/fyc/logs/<session-id>/responses/<request-id>.json` | Normalized response dumps, only when `FYC_LOG_DEBUG=1`; not raw HTTP payloads. |
| `%ProgramData%\fyc\runner\fyc.exe` *(Windows)* | Read+execute copy of the binary the sandbox runs as its runner; installed by `fyc sandbox setup`, removed by `fyc sandbox reset`. |
| `%USERPROFILE%\.fyc\.sandbox\` *(Windows)* | Sandbox setup marker (`setup.json`) and setup log; `%USERPROFILE%\.fyc\.sandbox-secrets\sandbox_users.json` holds the DPAPI-protected credentials. |

Application cache directories also use `fyc`: `~/.cache/fyc` on Linux, `~/Library/Caches/fyc` on macOS and `%LOCALAPPDATA%\fyc` on Windows. `FYC_CACHE_DIR` overrides the cache directory on every platform; Linux also honours an absolute `XDG_CACHE_HOME`. Shared skills and prompt history remain home-relative.

Versioned session/configuration state is written atomically (temp file + `fsync` + `rename`), with `.bak` recovery. Diagnostic events are appended under an advisory lock and flushed; an unfinished last line left by a crash is discarded before the next append.

### Conversation logs

Every provider round trip emits `request_started` and `request_finished` or `request_failed`, correlated by a unique `request_id`. HTTP attempt events carry status codes, retry delays and a request-scoped attempt number that stays continuous across Codex authentication refreshes. Records include `session_id`, provider type/name, model, agent role (`main`, `subagent`, `compaction`), duration, tokens, finish reason and interruption status. Errors are classified: original provider errors can contain authenticated URLs or response bodies, so their text is never persisted.

The session identity is allocated before the first request. A resumed TUI conversation keeps that identity; a new chat gets a new directory. AG-UI uses a stable, filesystem-safe identity derived from the workspace and thread ID, including after server restarts. Sub-agents inherit their parent's conversation and add their own agent ID.

By default no prompt, response text, reasoning, tool arguments, HTTP headers or URLs are written to diagnostic logs. For troubleshooting, start with `FYC_LOG_DEBUG=1 fyc` (PowerShell: `$env:FYC_LOG_DEBUG='1'`). Debug dumps contain normalized response text/reasoning/tool calls, not requests or HTTP frames; opaque reasoning state/signatures are excluded. Active provider credentials and sensitive argument keys are redacted, but **arbitrary secrets in free text cannot be reliably detected**: review dumps before sharing them. Log directories/files are created with owner-only permissions (0700/0600 on Unix).

Retention prunes entire inactive conversation directories, oldest first: 30 days since the last activity or 100 MiB total. Scans run after provider requests, at most once every five minutes per log root; `logs/.retention` stores the timestamp shared across processes and restarts. The size limit can temporarily be exceeded between scans or while provider requests are active; live requests are protected across processes. Deleting/pruning a saved TUI session also removes its log set (best effort; an active set is preserved). Logging failures are reported without aborting provider calls; root-lock contention waits are capped at two seconds per acquisition. Historical flat `response_*.json` files are left untouched: their conversation cannot be reconstructed reliably, and they are not counted by the new retention policy; remove them manually if no longer needed.

## AG-UI backend

`fyc serve` exposes the agent over HTTP as an [AG-UI](https://docs.ag-ui.com/introduction) backend: a `POST` with a `RunAgentInput` body returns a `text/event-stream` of AG-UI events (`RUN_STARTED → TEXT_MESSAGE_* → TOOL_CALL_* → TOOL_CALL_RESULT → RUN_FINISHED`/`RUN_ERROR`). The provider/tool loop, the system prompt, and the tool set are the same as the interactive CLI — only the output sink changes (SSE instead of the terminal UI). 

```bash
fyc serve --addr 127.0.0.1:8787 --token <secret>
# or, preferred (the token does not show up in `ps`):
FYC_AGUI_TOKEN=<secret> fyc serve
```

| Flag | Default | Purpose |
| --- | --- | --- |
| `--addr` | `127.0.0.1:8787` | Listen address. Bind to `localhost` unless you have a proxy/TLS in front. |
| `--token` | — (`FYC_AGUI_TOKEN`) | Mandatory bearer token, compared in constant time. Required. |
| `--permissions` | `deny` | Headless approval policy for tools that would prompt: `deny` refuses, `auto` approves. |
| `--cors` | none | Allowed CORS origin (`*` allows any). |
| `--max-threads` | `64` | Maximum number of in-memory threads. |
| `--hitl` | `true` | Human-in-the-loop: a tool that would prompt asks the client instead of being denied. `--hitl=false` restores the deterministic `--permissions` policy. |
| `--interrupts` | `false` | Use the **level-2** lifecycle (standard AG-UI interrupts) instead of the level-1 round trip: the run ends with `RUN_FINISHED` carrying `outcome:{type:"interrupt"}`, and the client answers by starting a new run with `RunAgentInput.resume`. Requires `--hitl=true`. |
| `--interaction-timeout` | `5m` | Level 1: how long a parked interaction waits for the client answer before it is denied. Level 2: the per-interrupt TTL (`expiresAt`); a resume past it fails with `RUN_ERROR`. |
| `--state-dir` | none | Persist AG-UI threads (conversation + open interrupts) under this directory, one versioned JSON file per thread. Empty keeps the historical in-memory-only behaviour. |
| `--model` | CLI configuration | Model this process samples with. Never written back to `config.json`; a run may still override it through `forwardedProps`. |
| `--provider` | CLI configuration | Provider this process samples with, by entry name or by kind (`gemini`, `codex`, `openai`, `responses`, `anthropic`). An unknown or ambiguous name fails the start instead of being guessed. |

Endpoints:

- `POST /` — run a thread. Body is a `RunAgentInput` (`threadId`, `runId`, `messages`; with `--interrupts` also `resume`; `tools`/`state`/`context` are accepted and ignored). The response is an SSE stream of AG-UI events. `threadId`/`runId` are generated when omitted. `forwardedProps` carries the run's provider/model choice (see **Per-run model selection**).
- `POST /runs/{runId}/interactions/{interactionId}` — answer a pending tool approval/question (`{"choice":0,"text":"","answers":[],"remember":false}`). Responds `204`; the parked tool resumes immediately. See **Human-in-the-loop** below.
- `GET /healthz` — liveness probe.

Behaviour notes:

- The **fyc system prompt is authoritative**: `system`/`developer` messages from the client are ignored. On the first run of a thread the conversation is seeded from `messages`; afterwards only the latest user message is appended, so fyc's in-memory history is never duplicated.
- `questionary` is hidden from the model in server sessions, and `computer`/`spawn_subagents` stay disabled by default. With `--hitl=false` nothing that requires a confirmation is executed under the default `--permissions deny`; with the default `--hitl=true` the client is asked first (see below).
- Tool hooks, if configured, run on **every** HTTP request's tool calls.
- Every event carries the ids the AG-UI schemas require: `messageId` on text and reasoning events (`REASONING_START`/`REASONING_END` included) and on `TOOL_CALL_RESULT`, `toolCallId` on the `TOOL_CALL_*` events, `id` + `content` on every `MESSAGES_SNAPSHOT` message. A client that validates the stream with `@ag-ui/core` rejects the whole run when one of them is missing.
- Every run autosaves the conversation into the workspace chat store — the same `sessions/` documents `/sessions` lists — so a conversation started over HTTP is visible in the terminal and vice versa. The thread id doubles as the session id when it already has that shape (timestamp, dash, hex); any other id is mapped to one, so a client that knows a session id can resume it by using it as `threadId`: the history is rebuilt from the store and the next message continues the same document. `fyc sessions list --json` and `sessions show <id> --json` expose that store to a client.
- A run may ask for a **retry** through `forwardedProps:{"retry":true}`: it carries no messages, and the backend samples the turn that is already in the history again instead of appending anything, so a failed turn is never duplicated and no completed tool runs twice.
- Threads live in memory by default; pass `--state-dir <dir>` to persist each thread (conversation, `seeded` flag, open interrupts and "remember" grants) as one versioned, atomically-written JSON file per thread. With a state directory, a thread suspended by an interrupt can be resumed after a `fyc serve` restart: its open interrupts are reloaded on the next run of that thread, and interrupts whose TTL elapsed while the process was down are dropped.

Per-run model selection (`forwardedProps`):

- AG-UI has no `model` field, and its `forwardedProps` is the standard channel for application-specific parameters ("passed through to the agent untouched"). fyc reads `{"kind","provider","model"}` from it: `kind` is the provider list (`gemini`, `codex`, `openai`, `responses`, `anthropic`), `provider` the entry name inside it, `model` the model id. The same object carries `retry:true` for a run that re-samples the conversation instead of taking new input.
- The choice is resolved against the same lists the CLI uses and applied to **that run only**: concurrent threads keep their own model, and the next run without `forwardedProps` is back on the process default. Nothing is written to `config.json`.
- A model alone keeps the provider that is active now; a provider that is not configured (or a name that appears in more than one list) fails the run with `RUN_ERROR` instead of reaching the provider. An unknown model id is the provider's own error.
- `fyc models list --json` prints the configured pairs (`{"active":{…},"providers":[{kind,provider,model}]}`), so a client can offer exactly what the backend can resolve without reading `config.json`. `models list --kind <kind> --provider <name> --json` prints the models that one provider offers (`{"models":[…]}`), fetched from its endpoint and falling back to the configured model when it cannot be reached.

Token accounting (`usage`):

- `RUN_FINISHED` and `RUN_ERROR` carry the protocol's `usage` array, one entry per provider and model the run invoked (entries with the same pair are summed). `inputTokens` is the **whole** prompt — the cached and cache-write parts included, which is why Anthropic's uncached `input_tokens` is not used directly — and `cachedInputTokens`/`cacheWriteInputTokens` are parts of it, never additions. `totalTokens` is `inputTokens + outputTokens`.
- The rendered `metadata.tokenStats` line is still there for clients that want the CLI's own wording; `usage` is the machine-readable form.

Human-in-the-loop (level 1, `--hitl`, default on):

- A tool that would open a prompt (`write`, `replace_anchors`, `str_replace`, `sh`, `delete`, `copy`, `rename`, `move`, `make_dir`, MCP calls, git tiers, `computer`) parks and the server emits `CUSTOM {"name":"fyc.interaction_required","value":{interactionId, runId, threadId, kind, title, options, allowIndex, denyIndex, suggestionIndex, seeChanges, diff, diffStats, diffFilename, seeDetails, detailsTitle, details, expect, questions, timeoutMs}}` on that run's SSE stream. `title` is always the complete, authoritative prompt; `seeDetails`/`detailsTitle`/`details` are an **additive** payload a client may show on demand (the full command, the sandbox envelope, the exact `git` invocation) — clients that ignore them behave exactly as before.
- The client answers with `POST /runs/{runId}/interactions/{interactionId}`. `kind` is `approval` (answer `choice`, `remember`), `typed_confirm` (answer `text`) or `question` (answer `answers`), and a `deny with suggestion` answer travels back as `text`.
- `remember: true` (or picking the `Allow always` option) auto-approves later requests of the same kind for that thread; for file tools the memory is keyed on the target path. **Nothing is written to `config.json`**: the server never persists permissions, and per-thread memory is dropped with the thread.
- If nobody answers within `--interaction-timeout`, or the client disconnects, the interaction is denied (the tool returns "denied", exactly like `--permissions deny`); the server also emits `CUSTOM {"name":"fyc.interaction_resolved","value":{"interactionId":…,"status":"timeout|canceled|server_shutdown"}}`.
- While an interaction is parked the global tool mutex is released, so other threads keep making progress.

Human-in-the-loop (level 2, `--interrupts`):

- The run is **suspended** instead of parked: the server emits `MESSAGES_SNAPSHOT` (the conversation state at the boundary, as the protocol requires) and then `RUN_FINISHED` with `outcome:{"type":"interrupt","interrupts":[{"id","reason","message","toolCallId","responseSchema","expiresAt","metadata":{"fyc":…}}]}`, where `metadata.fyc` carries exactly the level-1 payload (kind, title, options, indices, diff, seeDetails/details, questions, …) so a level-1 rendering can be reused.
- `reason` is `tool_call` (an approval bound to a tool call: `toolCallId` is set), `input_required` (questionary) or `confirmation` (typed confirmations, and approvals without a tool call).
- The client answers with a **new run on the same thread** carrying `resume:[{"interruptId","status":"resolved"|"cancelled","payload":{…}}]`. The resumed run replays the tool calls the interrupted run left pending, emits only their `TOOL_CALL_RESULT` (never a second `TOOL_CALL_START`/`ARGS`/`END`, per the protocol's audit rule) and then continues until `RUN_FINISHED` with `outcome:{"type":"success"}`.
- `payload` shapes (declared by each interrupt's `responseSchema`): `{"approved":true|false}` for approvals, plus optional `choice` (index into `metadata.fyc.options`), `text` (denial suggestion) and `remember`; `{"text":"RESET"}` for typed confirmations; `{"answers":[…]}` for questionary. `status:"cancelled"` means the user abandoned: approvals and typed confirmations are denied, a questionary reports the error to the model.
- Contract rules enforced by the server: a thread with open interrupts accepts **only** runs that carry `resume`; every open interrupt must be addressed (a partial resume is a `RUN_ERROR`); `interruptId` must belong to that thread; a resume past `expiresAt` is a `RUN_ERROR`; replaying the same `(interruptId, status, payload)` is a no-op (idempotency).
- Interrupted tool calls are **replayed**, not restored mid-stack: the replayed request is matched to its answer by tool-call id (with the request identity as a fallback for providers that do not expose ids), so it never asks twice and never runs twice. A tool call that raises a second decision (e.g. a git tier followed by a typed confirmation) interrupts again after the first answer was applied.
- Interrupt records and "remember" grants live in memory per thread by default; with `--state-dir` they are persisted with the thread, so an open interrupt survives a restart until its TTL (`--interaction-timeout`) elapses, after which it is dropped.

Example:

```bash
curl -N http://127.0.0.1:8787/ \
  -H 'Authorization: Bearer <secret>' -H 'Content-Type: application/json' \
  -d '{"threadId":"t1","runId":"r1","messages":[{"role":"user","content":"list the files"}]}'
```

## Architecture

| Path | Role |
| --- | --- |
| `main.go` | Startup, CLI argument handling, interactive loop, slash commands, modes, `/tools`, `/airplane`, `/sub`, signal handling. |
| `globals.go` | Shared globals, restricted root initialization, tool enablement helpers, LSP/git/`web_search` runtime heartbeat and auto-hide logic, tool declarations. |
| `helpers.go` | Startup session selector, dynamic system prompt assembly (editable persona + dynamic rules), UI helpers, command suggestions, generation lifecycle helpers. |
| `store/` | Persistence foundation: single source of on-disk paths, atomic writes (temp + `fsync` + `rename`), versioned JSON envelopes with migrations and `.bak` recovery, advisory file locks (`flock`/`LockFileEx`). |
| `sessionstore.go` | Per-workspace multi-session chat store: `index.json` + `sessions/<id>.json` + `blobs/<sha256>`, per-turn autosave, image blobs, legacy `chat.json` migration, session pruning and orphan-blob GC. |
| `sessionui.go` | Session manager behind `/sessions`, plus the startup selector: switch, new, rename, bulk delete (multi-select) and relative-time labels. |
| `statusbar.go` | Status-bar hook wiring: the per-turn and periodic refresh, and pushing the line to the status bar through the optional `types.StatusLineSink`. |
| `updater/`, `update_cmd.go` | `fyc status` / `fyc update`: public release lookup and asset download through the GitHub API without authentication, SHA-256 verification against `checksums.txt`, and in-place binary replacement. |
| `streaming.go` | Provider dispatch and streaming/tool-call loops. |
| `tokens.go` | Local token estimation (text, messages, images, tool schemas) used for the compaction threshold. |
| `usage_cmd.go` | `/usage`: all-time, monthly and session token usage (no cost), read from `logger`'s usage ledger and the conversation's event stream. |
| `compaction.go` | `/compact` implementation (`compactContext`) and the auto-compaction trigger with its anti-loop guard (`maybeAutoCompact`). |
| `compaction_responder.go` | The compaction request itself: resolves the compactor from `config.Get()` on every attempt, applies the failure policy (retry once with the active model, or abort) and reports which model wrote the summary. |
| `config/` | Persistent config, tool state, provider/model switching, provider setup, MCP setup. |
| `config/git.go` | Git tool registry (names, tiers, default-disabled set) and the git permission model. |
| `config/secrets.go` | Secret placeholders (`${VAR}` / `${VAR:-default}`) and the `auth.json` store: resolution at load, migration of inline secrets on save, generated (collision-free) variable names, the defensive `.gitignore`/`.fycignore` next to the config, and a *frozen* collapse (writes nothing to `auth.json`) when the store is unreadable or unwritable. |
| `config/system_prompt.go` | Editable base system prompt: `SYSTEM_PROMPT.txt` storage and `${VAR}` rendering (environment variables only, no shell). |
| `config/agentsmd.go` | AGENTS.md settings: enable flag, byte budget, and fallback filenames (with defaults). |
| `config/subagent_profiles.go` | Sub-agent profiles (`subagent_profiles`, `subagent_default_profile`, `subagent_on_failure`): resolution of the ordered model chain (profile, fallbacks, active model) on top of `ResolveSelection`. |
| `config/subagent_limits.go` | Sub-agent iteration and time budget (`subagent_default_iterations`, `subagent_timeout_seconds`): defaults and the fixed hard iteration bound. |
| `tools/subagent_partial.go` | Partial result of a sub-agent that ran out of budget: the wrap-up request without tool use, and the deterministic digest used when it fails. |
| `subagent_provider.go` | Wires `tools.SubagentProviderFactory` to `newProvider` and lists the configured profiles in the `spawn_subagents` definition. |
| `config/compaction_model.go` | Compaction model selection (`compaction_model`) and failure policy (`compaction_on_failure`): provider-kind resolution against the live provider lists, “current” as the default, UI labels, and the per-provider reasoning key used by the compactor. |
| `config/lsp.go` | LSP discovery overrides: search paths, per-server binaries, and the disabled list (accessed via `config.Get().LSP`). |
| `config/sandbox.go` | `sandbox.gpu` switch (default on) for GPU passthrough into the Linux `sh` sandbox. |
| `config/browser.go`, `config/crawl.go` | Optional browser paths (config UI → **CLI Settings → Browser Paths**) and explicit crawler network/sandbox exceptions (`crawl.allow_private_networks`, `crawl.disable_sandbox`). |
| `lsp/` | Language-server discovery (PATH, Mason, VS Code, Zed — Linux/macOS/Windows) and the LSP client/manager used by the `lsp_*` tools. |
| `tools/agentsmd.go` | Resolves the AGENTS.md instruction chain (root→cwd, per-level precedence, byte budget) and renders the `<project_context>` block injected into the system prompt. |
| `providers/` | Gemini, OpenAI-compatible Chat Completions, OpenAI Responses-compatible, Anthropic, and Codex provider clients. |
| `reasoning/` | Provider-independent thinking intent and its translation into per-transport wire fields (built-in tables + host/name heuristics), plus the wizard helpers that decide which modes a resolved profile can express and preview the resulting request fields. |
| `models/` | models.dev catalog, stored as a standalone JSON file (`<config dir>/models.json`, never embedded); installed copy refreshed with `fyc models update`, bundled copy with `./update_catalog.sh`; informational, shown by `/reasoning`. |
| `tools/` | Tool execution, pre/post tool hooks, path validation, ignore handling, sandboxing, anchored edits, grep, skills, sub-agents, LSP, file operations. |
| `tools/status_hook.go` | Status-bar hook runner: runs the configured command, keeps the last useful value on failure, and opts secrets in through `FYC_API_KEY`. |
| `tools/git_*.go` | Git tools: executor (argv/env/timeout/redaction), repository detection, pathspec/ref validation, read/write/network/destructive tools, permission prompts, sub-agent policy (`subagents_policy.go`). |
| `tools/sandbox_users_windows.go`, `tools/sandbox_runner_windows.go` | Windows dedicated-user sandbox: the elevated setup (`fyc sandbox setup` — the `FycSandbox` account, DPAPI credentials, and the read+execute runner copy under `%ProgramData%`) and the runtime half (launcher + `__sandbox-runner` + named-pipe IPC). |
| `mcp/` | MCP manager, transports, tools, resources, reconnect handling. |
| `crawl/` | HTTP-first bounded document fetching (`fetch.go`), dedicated HTML/Markdown and PDF extraction (`extract.go`, `pdf.go`), structured engine-specific SERPs (`search.go`), cancellable/coalesced cache (`resultcache.go`), browser lifecycle/rendering (`browser.go`), DNS-pinned policy and browser proxy (`security.go`, `proxy.go`), document windows/outline/find (`paging.go`), link cleanup (`markdown.go`) and browser discovery/profile (`crawl.go`, `profile.go`). |
| `modes/` | Plan, Debug, Deep Research, and Tutorial mode definitions. |
| `ui/` | Bubble Tea input, hotkeys, selectors, styles, diff viewer, scrollable text viewer (`textviewer.go`), terminal rendering, Markdown streaming. |
| `agui/` | AG-UI backend: typed events + SSE (`events.go`, `sink.go`), input↔message mapping (`messages.go`), bearer-token auth/CORS (`auth.go`), HTTP/SSE server (`server.go`). |
| `agui/hitl.go` | Level-1 human-in-the-loop broker: parks a tool goroutine, emits `fyc.interaction_required`, waits for the client answer with a timeout/cancellation fallback, and remembers approvals per thread. |
| `agui/interrupts.go` | Level-2 human-in-the-loop: standard AG-UI interrupts. Records the interrupt, suspends the run (`InterruptError` as the run context's cancellation cause), applies `RunAgentInput.resume` answers (idempotency, expiry, thread ownership) and matches a replayed tool call to its answer. |
| `agui/threadstore.go`, `agui/interrupts_store.go` | Opt-in AG-UI thread persistence (`serve --state-dir`): `ThreadStore` interface, `MemoryStore` (default) and `FileStore` (one versioned file per thread); `Broker.SnapshotThread`/`RestoreThread` carry the open interrupts and "remember" grants across a restart. |
| `agui_serve.go` | `serve` command (`runServe`) and the `aguiRunner` that maps each HTTP run onto a per-thread `ChatSession` + `streamChat`. |
| `agui_interactor.go` | The `tools.Interactor` implementation that adapts tool prompts to the broker payloads and falls back to the deterministic headless policy. |
| `tools/interact.go` | The `Interactor` abstraction that routes tool prompts (approvals, typed confirmations, questionary) to the TUI or to the headless server policy. |
| `logger/` | Conversation-scoped provider diagnostics, opt-in normalized response dumps, redaction and whole-session retention, plus the per-day usage ledger (`usage.go`) behind `/usage`. |
| `types/` | Shared tool, message, provider, stream, and MCP types. |
| `tests/`, `tools/*_test.go` | Test coverage. |

## Security Model

`fyc` is designed to reduce accidental damage while still allowing useful automation:

- Built-in file tools validate paths against the startup working directory and, when `/cd` added more, against every allowed root. Relative paths always resolve against the startup directory: an extra root is reachable by absolute path only.
- Traversal outside the allowed roots is rejected. The filesystem root, the whole home directory, fyc's own configuration directory and any folder that contains them (`/home`, `/Users`, `~/.config`) are refused as extra roots.
- Built-in reads/searches/edits respect scoped `.fycignore` and `.gitignore` rules. A `.fycignore` file, even empty, replaces all applicable `.gitignore` rules within its directory and descendants, whether or not a root `.fycignore` exists; outside that subtree, git rules still apply. Nested fyc exclusions remain cumulative. Scans can traverse git-ignored directories to reach a nested fyc override without exposing ignored files in neighbouring branches. Sub-agents retain the parent's scopes and honour local overrides. `.dockerignore` and `.ignore` are not interpreted. `.git` and the `.gitignore`/`.fycignore` rule files themselves remain blocked.
- Tool availability is explicit and persisted in `tool_states`; disabled tools are not sent to the model.
- LSP tools are additionally hidden at runtime unless compatible language servers are discovered for the workspace.
- Git tools run `git` directly with an argv (never through a shell), a sanitized non-interactive environment (`GIT_TERMINAL_PROMPT=0`, no editor, no pager), a hard timeout, credential redaction on all output, and validation of every path/revision supplied by the model (workspace-bounded, `.git` internals unreachable).
- **Existing-file edits should use anchored reads and anchored diffs when those tools are enabled.** Unlike string replacement, which is prone to ambiguity (multiple occurrences) and fragility (slight context shifts, whitespace discrepancies, or padding issues), anchors provide a unique identifier for each line. They eliminate the risk of failure due to micro-inaccuracies in text reproduction or indentation changes, and they stay valid even when unrelated lines shift. Consequently, edits don't rely on line numbers or exact-text matching, and the model cites a short anchor instead of reproducing the surrounding text (fewer tokens); the mechanism also refuses edits that target lines modified externally since the last read, reducing data corruption risk. Inspired by [Hash Anchored Edits](https://dirac.run/posts/hash-anchors-myers-diff-single-token).
- File changes are previewed and require approval unless auto mode is enabled. Approval prompts offer **See changes** for edits and commits (diff viewer) and **See details** for `sh` and the git tier prompts: a scrollable pane with the full command (never cut off by the terminal) plus the sandbox envelope or the exact `git` invocation being approved.
- Shell commands run from the restricted root with filtered environment variables; every allowed root is bind-mounted read-write and every `.git` (of every root) is masked.
- The sandboxed `sh` injects `GOFLAGS=-buildvcs=false` automatically — the sandbox masks `.git`, so Go's VCS stamping would otherwise fail — but only when the system Go is 1.18 or newer; it is skipped for older Go (which has no such flag).
- Values loaded from the project `.env` are redacted from tool output.
- `web_search` blocks non-public/metadata destinations by default in both its DNS-pinned HTTP path and the browser's validating proxy, including redirect hops and subresources. Only trusted local-development users should opt in to `crawl.allow_private_networks`. Browser web security/site isolation remain enabled; Chromium sandboxing is enabled except for Linux root or the explicit `crawl.disable_sandbox` container override. The browser remains outside the `sh` sandbox. HTTP research stays available without a browser.
- Linux command sandboxing uses `bwrap`; macOS uses `sandbox-exec`. Network egress control is currently unavailable on all platforms, including Linux and macOS, but is planned for future releases. On Windows the sandbox runs every command as a **dedicated local account** (`FycSandbox` in `FycSandboxUsers`) created by a one-time elevated `fyc sandbox setup`: a launcher starts a runner as that account (`CreateProcessWithLogonW`), which mints the `WRITE_RESTRICTED` restricted token (`CreateRestrictedToken`) and runs `cmd.exe` with a workspace-scoped allow-list. Reads of the real user's profile are denied by **identity** (no ACE is planted), and the runner is a read+execute copy of the binary under `%ProgramData%\fyc\runner` whose hash the setup records. The AppContainer engine was removed. See [**Windows sandbox**](#windows-sandbox) below for the full rationale and measurements.
- **GPU in the Linux sandbox (default on).** The `bwrap` sandbox binds the host GPU nodes (`/dev/dri/renderD*`, `/dev/nvidia*`, `/dev/kfd`) so CUDA, Vulkan, OpenCL and ROCm work inside `sh`; display nodes (`/dev/dri/card*`) and `/sys` are never exposed. This widens the kernel attack surface (GPU driver ioctls) reachable by sandboxed commands. For the strictest isolation set `"sandbox": {"gpu": false}` in `config.json` (or CLI Settings → *Sandbox GPU*). The *See details* pane of the `sh` prompt lists the GPU nodes actually exposed. No effect on macOS (IOKit is already allowed) and Windows.
- **Tool hooks run unsandboxed** on the host: only configure commands you trust.
- **The status-bar hook runs unsandboxed** too and is likewise inaccessible to the agent; the active API key/token reaches its command **only** when *Include API keys/tokens* is enabled for that hook; by default the secret is never exported.
- MCP tool calls require confirmation unless auto mode is enabled.
- **`fyc serve` requires a bearer token** (constant-time comparison), binds to `localhost` by default, and never grants anything on its own: with the default `--permissions deny` and no answer to a human-in-the-loop request (timeout, disconnect, or an interrupt that is never resumed) the tool is denied. The server never writes permission grants to `config.json` — "remember" decisions live in the broker, per thread. The restricted root is still the server's working directory.

Auto mode (`fyc auto`, `/auto on`, or `Ctrl+O`) disables confirmation prompts for the session. Use it only in trusted directories with trusted providers.

### Windows sandbox

The dedicated-user engine is implemented and active by default once the one-time setup has run (`fyc sandbox setup`, which raises UAC); without it `sh` keeps the older restricted-token engine. Measured state:

| | Status |
| --- | --- |
| `go build ./...` / `go test ./...` inside the sandbox | ✅ works |
| `dir`, `vol`, `>nul`, `type`, `ping`, console/colors | ✅ work |
| PowerShell (`powershell -NoProfile -Command "…"`) | ✅ works (runs as the dedicated account) |
| Writes outside the workspace | ✅ denied (`> C:\…` → Access denied; workspace/cache → ok) |
| Reads of the real user's profile (`.git`, `%APPDATA%\fyc`, DPAPI, other profiles) | ✅ denied by **identity** (default-deny) |
| System TLS (Schannel: `curl.exe`, `Invoke-WebRequest`, `git` HTTPS) | ❌ unavailable under the restricted token → use a client with its own TLS (Go, OpenSSL `curl`, Python) |
| Outbound network | ❌ not fail-closed yet — WFP + a local proxy is a future step |

What the sandbox isolates: **writes** (workspace-scoped allow-list) and **reads** (a foreign identity, so the real user's profile is default-deny), plus DPAPI/window/device scope the old restricted-token engine did not give. What it does **not** do yet: fail-closed network egress — planned as WFP + a local proxy on the same SID. The system TLS stack (Schannel) cannot work under the restricted token (a platform limitation), mitigated by using clients that bring their own TLS. 

Command syntax: `sh` runs commands through `cmd.exe` (no `;`, `printf`, `ls` or `uname` — chain with `&&`). PowerShell starts inside the sandbox but must be invoked explicitly (`powershell -NoProfile -Command "..."`).

## Development

Build a local check binary:

```bash
go build -buildvcs=false -o /tmp/fyc-check .
```

Run tests:

```bash
go test ./...
```
