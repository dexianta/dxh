<div align="center">

# ◈ dxh — Dexian Harness

**One calm terminal UI — and mobile remote cockpit — for [`agy`](https://antigravity.google) (Antigravity), [`claude`](https://docs.anthropic.com/en/docs/claude-code) (Claude Code), and [`codex`](https://github.com/openai/codex) (OpenAI Codex).**

[![CI](https://github.com/dexianta/dxh/actions/workflows/ci.yml/badge.svg)](https://github.com/dexianta/dxh/actions/workflows/ci.yml)
[![Release](https://github.com/dexianta/dxh/releases)](https://github.com/dexianta/dxh/releases)
[![Go](https://img.shields.io/badge/Go-1.25%2B-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

[Install](#install) · [Unified Catalog](#unified-session-catalog) · [Chat & Productivity](#prose-first-chat--zero-interruption-flow) · [Phone Remote Control](#remote-control-from-your-phone) · [Cross-Harness Bridge](#cross-harness-delegation-cli--mcp) · [Shortcuts](#shortcuts--commands)

<br>

<img src="docs/images/chat.png" alt="dxh Prose-First Chat View" width="100%">

</div>

---

Running multiple coding agents across repos usually means juggling terminal tabs, losing track of which agent is waiting for approval, and walking back to your laptop just to click "Allow".

**`dxh`** pulls all of your `agy`, `claude`, and `codex` sessions into a single pure-Go binary with zero CGO, instant startup, prose-first readability, local shell escapes, cross-agent delegation, and one-tap remote control from your phone.

---

## Install

### Quick Install (macOS & Linux)

```bash
curl -fsSL https://raw.githubusercontent.com/dexianta/dxh/main/install.sh | sh
```

Detects your OS/architecture (`darwin`/`linux`, `arm64`/`amd64`), verifies the SHA-256 checksum, and installs `dxh` into `~/.local/bin/dxh`.

<details>
<summary>Pin a version, custom directory, or build from source</summary>

```bash
# Pin a release or choose an install directory
curl -fsSL https://raw.githubusercontent.com/dexianta/dxh/main/install.sh | sh -s -- --version v0.2.8 --dir /usr/local/bin

# Or build from source (Go 1.25+, zero CGO)
git clone https://github.com/dexianta/dxh.git && cd dxh
make install
```

Update anytime from inside `dxh` with **`/update`** (downloads, verifies SHA-256, and reloads in-place via `syscall.Exec`) or from the CLI with **`dxh update`**.

</details>

**Prerequisites**: install at least one of `agy`, `claude`, or `codex` in your `PATH`, then launch:

```bash
dxh
```

---

## Unified Session Catalog

Auto-discovers every local `agy`, `claude`, and `codex` session — no manual import required.

<p align="center">
  <img src="docs/images/catalog.png" alt="dxh Unified Session Catalog with Live Peek" width="100%">
</p>

- **Attention-first inbox**: sessions waiting on your approval (`▲ YOUR TURN`) and actively running (`✦ WORKING`) float straight to the top across all projects.
- **Project folder tabs**: group by folder (`Tab` / `←` to fuzzy-filter, `*` to pin favorites, `H` to archive quiet folders into `⊘ Archived`).
- **Zero-token live Peek**: inspect the last exchange, model, and pending prompt of any session on the right before opening it.
- **One-key native escape hatch**: press `Ctrl+O` from Catalog or Chat to drop directly into the native `agy` / `claude` / `codex` CLI — `dxh` restores mouse tracking and syncs your transcript automatically when you exit.

---

## Prose-First Chat & Zero-Interruption Flow

Designed to keep you in flow while multiple agents work in parallel:

| Feature | What it does |
| :--- | :--- |
| **Full-turn bracket rails** | Every turn is framed (`╭─ You` → neutral gray question block → `│` → `╰─`), lighting up in accent blue while active. |
| **Grouped tool bursts** | Noisy file reads/edits collapse cleanly into `● Explored N files` / `● Edited N files` (`/expand` toggles raw details). |
| **`!<cmd>` shell escape** | Run local commands (`!git status`, `!go test ./...`) in the session's folder right from the composer — zero tokens, scrollable output card, `/copy !`, `Esc` to cancel/dismiss. |
| **`/btw <question>`** | Ask an ephemeral side question mid-turn without interrupting the running agent or polluting chat history. |
| **`/draft` (`Ctrl+S`)** | Compose and persist per-session drafts without sending or queuing. |
| **Mid-turn queueing & recovery** | Queue follow-ups while the agent runs; press `Enter` on an empty composer to interrupt & send now (press again to force-restart). Includes transparent dead-pipe reconnect and Claude background-session recovery (**Stop**, **Fork**, or **Cancel**). |
| **Floating Sessions & Notes** | Top-right floating panel shows sibling sessions, live subagents, `/park` briefs, and `/note` items (with a left-side review card for long notes). |
| **`/switch` & `/parallel`** | Hand off a task across `agy` ↔ `claude` ↔ `codex` with automatic context + git summary, or spawn parallel child sessions with optional git worktree isolation. |
| **Built-in developer tools** | Inline `/diff`, `/usage` (5h & weekly limits), `/permission` (per-provider sandbox & side-effect guard), `/skills`, `/compact`, `/find`, `/copy`, clickable OSC 8 file/URL links, clipboard image paste (`Ctrl+V`), and 6 adaptive themes (`/theme`). |

---

## Remote Control from Your Phone

Walk away from your desk without pausing your agents. Run **`/remote-control`** inside `dxh` to get a one-tap link and scannable terminal QR code — **no login screen**, full control over your running `dxh` process, and revocable in one keystroke.

<p align="center">
  <img src="docs/images/remote-mobile.png" alt="dxh Mobile Remote Control UI — Live Chat, Permission Approvals, and Folder Drawer" width="100%">
</p>

- **Full `dxh` cockpit in your browser**: browse all live & discovered sessions with **Folder Tabs** and collapsible **Folders View**, spawn new sessions in any project, watch live streaming Markdown & tool bursts, tap **Allow once / Allow always / Deny** on permission prompts, answer agent questions, switch harnesses, change permissions/model, or stop a turn.
- **Capability URL security (no login friction)**: share links place a 192-bit random secret in the URL fragment (`/r/<id>#<secret>`), so reverse proxies never log it; up to 32 devices can view sessions independently, and `r` (rotate) or `x` (`/remote-control off`) kicks everyone instantly.
- **Single binary**: the self-hostable relay server (`dxh server`) and embedded mobile Web UI ship inside the exact same `dxh` binary (zero Node.js, zero database).

### Option A: Self-host a public relay (`dxh server`)

Run `dxh server` on any VPS, Fly.io app, or behind Caddy / Cloudflare Tunnel:

```bash
dxh server \
  --listen :8787 \
  --public-url https://dxh.example.com \
  --host-token auto
```

*(Also configurable via `DXH_SERVER_LISTEN`, `DXH_SERVER_PUBLIC_URL`, and `DXH_SERVER_HOST_TOKEN`.)*

Configure your local `dxh` once — it live-checks HTTP reachability, host auth code, and WebSocket upgrade before saving (rejecting typos or broken proxies cleanly):

```text
/remote-server https://dxh.example.com:your-host-code
```

Run `/remote-server` with no arguments to show the saved relay link. Press `c` to copy it. The link includes the host code when configured.

Then anytime you want your phone link + QR code:

```text
/remote-control
```

### Option B: Instant local mode (Wi-Fi / Tailscale)

No server setup needed — just run **`/remote-control`** (or press `R` in Catalog) and `dxh` starts an embedded relay bound to your LAN/Tailscale IP with a scannable QR code immediately.

---

## Cross-Harness Delegation (CLI & MCP)

While `dxh` is running, it exposes a local Unix socket bridge (`~/.dxh/bridge.sock`) and automatically injects `DXH_TASK_ID`, `DXH_SESSION_NAME`, and `DXH_BRIDGE_SOCK` into managed sessions — letting any `agy`, `claude`, or `codex` agent coordinate with sibling sessions:

```bash
dxh sessions [--json]                                  # List live sessions
dxh read <session> --limit 20                          # Read recent turns from another session
dxh send <session> "Review git diff for edge cases"    # Message another session (waits by default)
dxh spawn codex "Write table-driven tests" --wait      # Spawn a parallel child session on another harness
dxh mcp                                                # Same bridge over MCP stdio for sandboxed agents
```

Install the bundled agent skill so `agy`, `claude`, and `codex` know how to use `dxh` automatically:

```bash
dxh skill install
```

---

## Shortcuts & Commands

<details open>
<summary><strong>Essential Keyboard Shortcuts</strong></summary>

| Context | Shortcut | Action |
| :--- | :--- | :--- |
| **Catalog** | `↑`/`↓` or `j`/`k`, `Enter` | Navigate and open a session |
| | `Tab` / `←` / `t` | Focus top folder bar (type to fuzzy-filter, `*` to pin, `H` to archive) |
| | `0`–`3` / `g` / `v` / `/` | Filter harness / cycle grouping / toggle Peek / search all sessions |
| | `n` / `f` / `s` / `x` / `R` | New session / parallel child / switch harness / kill / remote control |
| | `Space` / `*` / `Alt+P` / `u` / `?` | Mark seen / pin / Parked & Notes / usage limits / help |
| **Chat** | `Esc` or `←` (empty) | Dismiss shell/`/btw` card or return to Catalog |
| | `Ctrl+\` or `→` (empty) | Toggle / focus top-right floating Sessions & Notes panel |
| | `Tab` / `Shift+Tab` (panel focused) | Cycle Sessions, Draft, and Parked & Notes. Press `Enter` on Draft to edit it in the composer |
| | `Alt+↑`/`Alt+↓` or `Alt+1..9` | Switch directly between sessions |
| | `Ctrl+A` / `Alt+A` | Jump to next session needing attention |
| | `Enter` (empty) / `Alt+S` | Interrupt turn & send queued message (press again to force-restart) |
| | `Ctrl+S` | Save composer text as draft, or toggle Draft Mode |
| | `Alt+Enter` / `Ctrl+J` | Insert newline in composer |
| | `Ctrl+V` / `Ctrl+X` | Paste clipboard screenshot / clear attachments, queued prompt, or draft |
| | `Ctrl+O` | Pop out to native `agy` / `claude` / `codex` CLI (auto-syncs on return) |
| | `Ctrl+Y` / `Ctrl+T` / `Ctrl+R` | Toggle `auto`/`ask` permissions / full thinking / reload history |
| | `Ctrl+C` / `Ctrl+Q` | Cancel running turn (press again to force-stop) / quit `dxh` |

</details>

<details>
<summary><strong>Slash Commands & Local Shell Escape</strong></summary>

Type `/` at the start of the composer to browse and autocomplete, or `!` to run a local shell command:

- `!<cmd>` — run a local shell command in the session's folder (zero tokens, scrollable card, `/copy !`, `Esc` to cancel/dismiss)
- `/remote-server [<url>[:code]|clear]` / `/remote-control [on|off|rotate|copy|local]` — configure relay host (with live probe) and toggle phone remote control
- `/btw <question>` — ephemeral side question without touching chat history
- `/draft [text|edit|send|clear|mode]` — manage persistent per-session drafts
- `/park [topic]` / `/note [text]` — shelf thread summaries as Markdown briefs or save quick folder notes
- `/new` / `/parallel` / `/switch` — create sessions, spawn parallel children (with optional git worktrees), or hand off across harnesses
- `/clear` — start a blank conversation with the same folder, harness, and model settings. The previous session stays in Catalog.
- `/model` / `/permission` / `/usage` / `/skills` / `/theme` — model & effort, permissions & safety guard, 5h/weekly limits, skills browser, or live color themes
- `/diff` / `/compact` / `/copy [code|N|!]` / `/find` / `/notify` — git diffs, context compaction, clipboard copy, chat search, and desktop alerts
- `/update [check|vX.Y.Z|force|reload]` / `/reload [force]` — self-update from GitHub Releases and reload `dxh` in-place

</details>

<details>
<summary><strong>tmux Status Bar & Architecture</strong></summary>

### tmux Integration

Add live attention badges (`▲1 ●2`) to your tmux status bar:

```tmux
set -g status-right '#(dxh status) | %H:%M'
```

### Architecture & Development

- `cmd/dxh` — CLI entrypoint, TUI bootstrap, `dxh server` relay command, bridge CLI, skill & self-update commands
- `internal/core` — normalized domain models (`Task`, `Run`, `Event`, `InputRequest`, `ParkedItem`)
- `internal/adapter` — subprocess JSON-RPC / streaming adapters for `agy` (ACP), `codex` (app-server), and `claude` (`stream-json`)
- `internal/discover` — local session discovery, transcript hydration, live peek, usage & skill scanning
- `internal/manager` — task supervisor, event bus, turn/queue recovery, handoff, worktrees, and pub-sub
- `internal/remote` — stateless WebSocket relay server, outbound host agent, terminal QR renderer, and embedded mobile Web UI
- `internal/bridge` — local Unix socket HTTP bridge & MCP stdio server
- `internal/store` — pure-Go SQLite persistence (`~/.dxh/dxh.db`, WAL mode)
- `internal/tui` — Bubble Tea + Lip Gloss Catalog, Chat, floating panels, `!cmd` shell escape, and inline drawers

```bash
make vet    # go vet ./...
make test   # go test -race -count=1 ./...
make build  # build ./dxh
```

</details>

---

## License

MIT
