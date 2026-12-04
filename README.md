# dxh — Dexian Harness

[![CI](https://github.com/dexianta/dxh/actions/workflows/ci.yml/badge.svg)](https://github.com/dexianta/dxh/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/dexianta/dxh)](https://github.com/dexianta/dxh/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

**`dxh`** is a unified, prose-first terminal UI (TUI) and cross-harness session bridge for **`agy`** (Antigravity CLI), **`claude`** (Claude Code), and **`codex`** (OpenAI Codex CLI).

Run and supervise multiple coding agents across projects from one calm terminal interface — with automatic session discovery, live streaming, mid-turn queuing & recovery, ephemeral `/btw` side questions, persistent per-session drafts, `/park` briefs, inline diffs, usage tracking, and agent-to-agent delegation over CLI or MCP.

---

## Highlights

- **One Session Catalog for all 3 harnesses**: Auto-discovers existing `agy`, `claude`, and `codex` sessions, groups them by project folder tabs (with stable pinned tabs and live type-to-filter), and shows a zero-token live Peek pane.
- **Prose-first Chat View**: Full-turn left bracket rails (`╭─ You` → dim-shaded question block → `│` → `╰─`, highlighted in blue while active), grouped tool bursts (`● Explored` / `● Edited`), fast cached timeline scrolling, clickable OSC 8 file/URL hyperlinks, git `(branch@shortHash*)` status footer, live subagent & background-task tracking across `agy`/`claude`/`codex`, inline Question & Permission drawers, top-right floating Sessions & Notes panel (with a left-side review card for long notes/briefs), and one-key `Ctrl+O` native CLI escape hatch.
- **Resilient Turn & Queue Loop**: Lossless event bus, mid-turn prompt queueing (`Enter` to interrupt & send now, press again to force-restart a hung turn), transparent dead-pipe reconnect with session resume, and a background watchdog across all 3 harnesses.
- **Zero-Interruption Productivity**:
  - **`!<cmd>`** — run local shell commands directly from the composer in the session's folder (zero tokens, scrollable output card, `/copy !`, `Esc` to cancel/dismiss).
  - **`/btw`** — ask an ephemeral side question mid-turn without polluting chat history.
  - **`/draft` (`Ctrl+S`)** — compose & persist per-session drafts without sending or queuing.
  - **`/park` & `/note`** — shelf thread summaries as Markdown briefs and save folder-linked notes.
  - **`/usage`**, **`/diff`**, **`/permission`**, **`/skills`**, **`/compact`**, **`/parallel`** (with optional git worktree isolation), and **`/switch`** (handoff across harnesses).
- **Cross-Harness Delegation (`dxh` CLI + `dxh mcp`)**: Let an `agy`, `claude`, or `codex` session list, read, message, or spawn parallel sibling sessions on any other harness.
- **Remote Phone Control (`dxh server` + `/remote-control`)**: Self-host a zero-DB WebSocket relay (`dxh server`) or use instant local LAN/Tailscale mode, configure it once with `/remote-server`, then run `/remote-control` to get a one-tap capability URL + terminal QR code for controlling your entire `dxh` instance from your phone (no login screen, revocable anytime).
- **Pure Go, single static binary**: Uses `modernc.org/sqlite` (zero CGO required).

---

## Prerequisites

Install at least one of the supported agent CLIs and make sure it is available in your `PATH`:

- **`agy`** (Antigravity CLI)
- **`claude`** (Claude Code CLI)
- **`codex`** (OpenAI Codex CLI)

For building from source, you also need **Go 1.25+**.

---

## Installation

### Option 1: Quick Install (macOS & Linux)

```bash
curl -fsSL https://raw.githubusercontent.com/dexianta/dxh/main/install.sh | sh
```

This detects your OS/architecture (`darwin`/`linux`, `arm64`/`amd64`), downloads the latest [GitHub Release](https://github.com/dexianta/dxh/releases), verifies its SHA-256 checksum, and installs `dxh` to `~/.local/bin/dxh`.

You can also pin a version or pick a custom install directory:

```bash
curl -fsSL https://raw.githubusercontent.com/dexianta/dxh/main/install.sh | sh -s -- --version v0.2.1 --dir /usr/local/bin
# or via environment variables:
DXH_VERSION=v0.2.1 DXH_INSTALL_DIR=/usr/local/bin curl -fsSL https://raw.githubusercontent.com/dexianta/dxh/main/install.sh | sh
```

Make sure `~/.local/bin` is in your `PATH` (or pass `--dir /usr/local/bin`).

### Option 2: `go install`

```bash
go install github.com/dexianta/dxh/cmd/dxh@latest
```

### Option 3: Build from Source

```bash
git clone https://github.com/dexianta/dxh.git
cd dxh
make install    # builds and installs to ~/.local/bin/dxh
```

Or run directly in the repo:

```bash
go build -o ./dxh ./cmd/dxh
./dxh
```

### Install the Bundled Agent Skill (Recommended)

`dxh` ships with a built-in agent skill teaching `agy`, `claude`, and `codex` how to use `dxh` shortcuts and cross-harness delegation commands (`dxh sessions`, `dxh read`, `dxh send`, `dxh spawn`):

```bash
dxh skill install                  # Installs to ~/.agents, ~/.claude, and ~/.codex skill dirs
dxh skill path                     # Verify install status across harnesses
```

### Updating `dxh`

Inside the TUI (in Chat), run **`/update`** to download the latest GitHub Release, verify its SHA-256 checksum, replace the binary atomically, and **reload `dxh` in-place** (automatically reopening your active session; if another agent session is mid-turn, `dxh` installs on disk and waits for `/reload` or `/reload force`, showing `→ vX.Y.Z · /reload` next to the version in the header until you do). A running `dxh` also notices when its binary is replaced by `dxh update` in another terminal or a local rebuild and shows the same hint.

You can also update from your shell:

```bash
dxh update                         # Download latest GitHub Release, verify SHA-256, replace binary
dxh update --check                 # Check for a newer release without installing
dxh update --version v0.2.0        # Install a specific release tag
```

If you previously installed the bundled agent skill (non-symlink), `dxh update` automatically refreshes those copies from the newly installed binary.

---

## Quick Start

Launch the interactive TUI:

```bash
dxh
```

### Essential Shortcuts

| Context | Shortcut | Action |
| :--- | :--- | :--- |
| **Catalog** | `↑`/`↓` or `j`/`k`, `Enter` | Navigate and open a session |
| | `Tab` / `←` / `t` | Focus top folder bar (type to fuzzy-filter, `*` or `Shift+P` to pin) |
| | `H` / `-` | Archive a folder: its tab moves into the `⊘ Archived` tab after Notes (`H` there restores it) |
| | `0`–`3` / `g` / `v` / `/` | Filter harness / cycle grouping / toggle Peek / search all sessions |
| | `n` / `f` / `s` / `x` | New session / parallel child / switch harness / kill session |
| | `Space` / `*` / `Alt+P` / `?` | Mark seen / pin session / Parked & Notes / help overlay |
| **Chat** | `Esc` or `←` (empty) | Return to Session Catalog (or dismiss `/btw` card) |
| | `Ctrl+\` or `→` (empty) | Toggle / focus top-right floating Sessions & Notes panel |
| | `Alt+↑`/`Alt+↓` or `Alt+1..9` | Switch directly between sessions |
| | `Ctrl+A` / `Alt+A` | Jump to next session needing attention |
| | `Enter` (empty) / `Alt+S` | Interrupt turn & send queued message (press again to force-restart) |
| | `Ctrl+S` | Quick-save composer text as draft, or toggle Draft Mode |
| | `Alt+Enter` / `Ctrl+J` | Insert newline in composer |
| | `Ctrl+V` / `Ctrl+X` | Paste clipboard screenshot / clear attachments, cancel last queued prompt one at a time, or clear draft |
| | `Ctrl+O` | Pop out to native `agy`/`claude`/`codex` CLI (auto-syncs on return) |
| | `Ctrl+Y` / `Ctrl+T` / `Ctrl+R` | Toggle `auto`/`ask` permissions / full thinking / reload history |
| | `Ctrl+C` / `Ctrl+Q` | Cancel running turn (press again to force-stop) / quit `dxh` |

### Key Slash Commands (in Chat)

Type `/` at the start of the composer to browse and autocomplete:

- `!<cmd>` — run a local shell command in the session's folder right from the composer (zero tokens, scrollable output card, `/copy !` to copy, `Esc` to cancel/dismiss)
- `/btw <question>` — non-blocking ephemeral side question (zero chat history pollution)
- `/draft [text|edit|send|clear|mode]` — toggle Draft Mode or manage persistent per-session drafts
- `/park [topic]` / `/note [text]` — summarize & shelf thread briefs or save quick folder notes
- `/new` / `/parallel` / `/switch` — create sessions, spawn parallel children (with optional git worktrees), or hand off across harnesses
- `/model` / `/permission` / `/usage` / `/skills` / `/theme` — switch model & effort, configure permissions & side-effect guard, check 5h/weekly limits, browse discovered skills, or switch color themes with live preview
- `/diff` / `/compact` / `/copy` / `/find` / `/notify` — inline git diff, context compaction, clipboard copy, chat search, and desktop notifications
- `/remote-server [<url>[:code]|clear]` / `/remote-control [on|off|rotate|copy|local]` — configure your remote relay server and start mobile/browser remote control with a one-tap share URL + QR code (aliases: `/server`, `/remote`)
- `/update [check|vX.Y.Z|force|reload]` / `/reload [force]` — self-update from GitHub Releases and reload `dxh` in-place while reopening the active session

---

## Remote Control from Phone (`dxh server` + `/remote-control`)

Continue supervising and controlling your entire local `dxh` instance — all sessions (with folder tabs & collapsible folder view), new sessions, live streaming timelines, permission/question approvals, harness switching, and turn cancellation — from your phone with zero login friction.

### Option A: Self-host a public relay server

Run `dxh server` on any VPS, Fly.io app, or reverse-proxied host (stateless, in-memory, embedded mobile UI):

```bash
dxh server \
  --listen :8787 \
  --public-url https://dxh.example.com \
  --host-token auto
```

(Or configure via env vars `DXH_SERVER_LISTEN`, `DXH_SERVER_PUBLIC_URL`, `DXH_SERVER_HOST_TOKEN`.)

Then inside your local `dxh` TUI, configure your server once:

```text
/remote-server https://dxh.example.com:your-host-code
# or space-separated:
/remote-server https://dxh.example.com your-host-code
```

From then on, simply run **`/remote-control`** (or press `R` in Catalog) to attach to that server and display the full phone URL including your host (`https://dxh.example.com/r/<id>#<secret>`) plus a scannable terminal QR code. Your phone opens directly without a login screen; the high-entropy secret stays in the URL fragment (`#`) so it is never logged by proxies, and `/remote-control rotate` or `/remote-control off` revokes it immediately.

### Option B: Instant local mode (Wi-Fi / Tailscale)

If you haven't configured a remote server yet, simply run `/remote-control` (or `/remote-control local`) — `dxh` starts an embedded relay bound to your LAN/Tailscale IP and displays the URL + QR code immediately.

---

## Cross-Harness Delegation (CLI & MCP)

While `dxh` is running, it serves a local Unix socket bridge (`~/.dxh/bridge.sock`) and automatically injects `DXH_TASK_ID`, `DXH_SESSION_NAME`, and `DXH_BRIDGE_SOCK` into managed sessions.

```bash
dxh sessions [--json]                                  # List live sessions
dxh read <session> --limit 20                          # Read recent turns from another session
dxh send <session> "Review git diff for edge cases"    # Message another session (waits by default)
dxh spawn codex "Write table-driven tests" --wait      # Spawn a parallel child session on another harness
```

You can also expose the same bridge over MCP stdio for sandboxed environments:

```bash
dxh mcp
```

---

## tmux Integration

Add live attention badges (`▲1 ●2`) to your tmux status bar:

```tmux
set -g status-right '#(dxh status) | %H:%M'
set -g allow-passthrough on   # Enables clickable link hover cursors (OSC 22)
```

---

## Local Data Files

All state is stored locally under `~/.dxh/`:

- `~/.dxh/dxh.db` — SQLite database for tasks, normalized timeline events, drafts, parked briefs, notes, and pinned tabs.
- `~/.dxh/bridge.sock` — Local Unix domain socket for the bridge CLI & MCP server while `dxh` is running.
- `~/.dxh/status.txt` — Live one-line attention summary read by `dxh status`.
- `~/.dxh/attachments/` — Pasted/attached images saved for multimodal prompts.

---

## Development

```bash
make vet      # go vet ./...
make test     # go test -race -count=1 ./...
make build    # builds ./dxh
```

## License

[MIT](LICENSE)
