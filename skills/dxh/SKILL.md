---
name: dxh
description: >-
  Guide, reference, UX playbook, and cross-harness CLI for dxh (Dexian Harness —
  the unified TUI, PWA, and multi-user gateway for agy, codex, and claude). Use when
  the user asks how to use dxh, its TUI shortcuts, slash commands (/btw, /topics,
  /agents, /cron, /schedule, /spinner, /preview, /clear, /restore, /park, /note,
  /usage, /skills, /diff, /compact, /permission, /model, /fork, /peer, /remote),
  PWA features (file reader, localhost preview tunnel, back/forward session history,
  gateway login), Catalog/Hosts navigation, data files, or troubleshooting — as well
  as when coordinating parallel agy, codex, and claude sessions, Topics, or
  scheduled jobs via the dxh CLI or MCP bridge.
---

# dxh — Dexian Harness Guide & Cross-Harness CLI

`dxh` is a unified, prose-first Bubble Tea TUI, mobile/tablet PWA, and session bridge for **`agy`**, **`codex`**, and **`claude`**.
For deeper subsystem details (PWA file reader & preview tunnel, multi-user Gateway, permissions & side-effect guard, `/park` & `/note`, `/btw`, `@file` & `#session`, `Ctrl+O` native escape hatch, multi-host `/peer`, and troubleshooting), read [references/guide.md](references/guide.md).

## 0. Agent UX Playbook (Give Users a Better Experience)

When running inside `dxh` (`DXH_TASK_ID` is set), follow these habits:
- **Topics (automatic in background):** `dxh` monitors and summarizes substantial work into project Topics automatically in the background (no need to nag the user or run `dxh topics set` manually in `ask` mode). Use `dxh topics search <query>` to pull older project context, or pass `--topic <slug>` on `dxh spawn` if linking to a known topic. Users can control the monitor via `/topics auto on|off|now` or `dxh topics auto`.
- **Persistent schedules (`/cron`):** Never use a harness-internal or in-session timer for recurring/deferred work — always use `dxh_cron_*` MCP tools or `dxh cron`. When the user types `/cron <plain sentence>`, look around read-only first, propose Name / Schedule / Timezone / `reuse` mode / Prompt, and wait for confirmation before creating it.
- **Dev servers & phone preview:** When you spin up a local web server, print `http://localhost:<port>` clearly so the PWA shows a 1-tap `🌐 Preview :<port>` chip (full HTTP, SSE & HMR WebSocket proxy); users can also open `/preview` in the PWA.
- **Phone-readable code references:** Link repo files with `file:///abs/path#L10-L40` or relative paths (`src/app.py#L10-L40`). In the PWA, tapping opens them directly in the syntax-highlighted File Reader (with folder tree, full-screen mode, Markdown navigation, and opt-in sandboxed HTML preview); typing `@file` in the PWA composer also quick-peeks files without sending a message.
- **Parallel delegation:** Prefer `dxh spawn` + automatic reply forwarding over polling `dxh read`. For quick side questions while a long build runs, users can run `/btw <question>` without blocking or interrupting the active turn.

## 1. Quick Orientation

- **Startup (`dxh`)**: Opens the unified **Session Catalog** (`❯ DXH`, with **Hosts** as the top-level screen when multiple machines are paired via `/peer`), auto-scanning local `agy`, `codex`, and `claude` sessions grouped by project folder tabs (with pinning, archiving into `⊘ Archived`, and live type-to-filter) and a zero-token live Peek pane.
- **Chat View**: Prose timeline with full-turn left bracket rails (`╭─ You` → `│` thoughts, grouped tool bursts, steps, and reply → `╰─`), relative + local-clock timestamps, clickable OSC 8 links, git `(branch@shortHash*)` footer, live sub-agent/background-task indicators, inline Question/Permission drawers, ephemeral `/btw` card, unified icon/spinner packs (`/spinner`), and an auto-hidden top-right floating panel (**Topics & Agents · Notes · Cron**) navigated spatially with `←`/`→`.
- **Mobile / Tablet PWA**: One distributed PWA (GitHub Pages or self-hosted) works with both **personal relays** (QR pairing + E2E encryption, direct Tailscale TLS) and **multi-user Gateways** (Google / email OTP / magic link login, multiple hosts). Includes the Repo File Reader (`@file` quick-peek, expandable folder tree, syntax highlighting, full-screen reader, opt-in sandboxed HTML preview), authenticated Localhost Web UI Preview (`🌐 Preview :<port>`), floating top-right **Topics & Agents** / **Needs you** chips, and browser-style **back / forward** arrows (`←` `→`, `⌘[` `⌘]`) through the sessions you opened.
- **Install**: `curl -fsSL https://raw.githubusercontent.com/dexianta/dxh/main/install.sh | sh` (macOS & Linux, SHA-256 verified; supports `--version` and `--dir`).
- **Local State**:
  - `~/.dxh/dxh.db` — SQLite store for tasks, normalized events, Topics & FTS5 search ledger, scheduled cron jobs/runs, parked briefs, notes, and pinned sessions/folders.
  - `~/.dxh/server.sock` — session server that owns sessions, cron scheduler, and harness processes (`dxh server status|stop|restart`). Stays up while any window is attached or any cron job is enabled (otherwise exits after 10 idle minutes).
  - `~/.dxh/bridge.sock` (or `$DXH_BRIDGE_SOCK`) — local Unix socket bridge served by the dxh server.
  - `~/.dxh/spinners/*.json` — optional custom runtime icon/spinner packs loaded by `/spinner reload`.
  - `~/.dxh/status.txt` — live attention summary string (for `dxh status` / tmux status bar).

## 2. Chat Slash Commands

Type `/` at the start of the composer to filter and autocomplete:

| Command | Arguments | Purpose |
| :--- | :--- | :--- |
| `/btw` | `[question\|copy\|close]` | Ephemeral side question across `agy`/`codex`/`claude` — non-blocking, zero chat history pollution. Bare `/btw` toggles the last side answer. |
| `/topics` | `[add <slug> [title]\|auto [on\|off\|now]\|refresh\|history [query]\|clear [--fresh]\|restore]` | Open **Topics & Agents**, control the background Topic Monitor, search project history, or add/clear topics (alias `/hq`). |
| `/agents` | — | Open **Topics & Agents** panel, or jump back from a child sub-agent chat to **Main**. |
| `/clear` | `[--fresh]` | Hide completed work in this window (reversible via `/restore`), or `--fresh` to archive completed work and start a clean thread keeping settings & surviving workers. |
| `/restore` | — | Restore thread history hidden by `/clear`. |
| `/cron` | `[<sentence>\|add [sentence]\|run\|pause\|enable\|rm <name>]` | Plain sentence asks the agent to inspect first and propose a cron job; `add` opens the form directly (with natural-language schedule & timezone parsing); subcommands manage jobs (alias `/schedule`). |
| `/park` | `[topic / note]` | Summarize & shelf a thread into a self-contained Markdown brief, or open the Parked drawer. |
| `/note` | `[idea / note]` | Save a folder-linked note or open Notes to preview (`v`), edit (`e`), or insert (`Enter`). |
| `/new` | `[agy\|codex\|claude] [name]` | Create a new session in the current folder. |
| `/supervise` | `[instruction] \| off \| on` | Then pick an agent and model. That supervisor checks this session's work after each turn, may fix things itself, and sends it back until it is done, needs the user, or has had 10 rounds. Without an instruction it sees that the last request gets done. |
| `/fork` | `[@peer] [agy\|codex\|claude] [-w\|--shared] [prompt]` | Continue this conversation in a new session (or on another paired host). Smart worktree default: shares folder if git is clean, or creates an isolated worktree when dirty (confirm unless `-w`/`--shared`). Same-harness shared forks keep native history; empty 0-turn sessions switch harness in-place. |
| `/peer` | `[view <host>\|hosts\|...]` | Attach seamlessly to another paired host's sessions over `/api/peer/window` (return with `/local`). |
| `/remote` | — | Open phone/PWA Remote Control panel (personal relay QR, direct Tailscale TLS, or Gateway status). |
| `/preview` | `[port\|url\|stop]` | *(PWA)* Manage authenticated localhost web UI preview tunnels (HTTP, SSE, WebSocket HMR) and view listening ports. |
| `/model` | `[model-id] [effort]` | View or change active model and reasoning/thinking effort mid-session. |
| `/permission` | `[agy\|codex\|claude\|auto\|ask]` | Tune per-provider permissions, sandbox policy, and side-effect safety guard. |
| `/auto` / `/ask` | — | Quick-toggle auto-approve (with side-effect guard) vs. ask before every tool call. |
| `/usage` | — | View 5-hour and weekly quota usage limits across `agy`, `codex`, and `claude`. |
| `/skills` | `[query\|agy\|codex\|claude\|project]` | Browse, filter, and insert discovered skills across project and `~/.agents`, `~/.claude`, `~/.codex`. |
| `/spinner` | `[<name>\|reload]` | Open live-animated icon/spinner gallery (8 built-in packs + `~/.dxh/spinners/*.json`; alias `/icon`). Unifies working spinners and status icons everywhere. |
| `/theme` | `[midnight\|tokyo\|synthwave\|catppuccin\|ember\|emerald]` | Open live-preview color theme picker (also `T` in Catalog) or apply a theme directly. |
| `/pixel` | `[scene\|off\|halfblock\|braille]` | Pick ambient pixel-art scene or turn it off; solid half-block pixels by default, `braille` for classic dots. |
| `/diff` | — | Inspect git working-tree changes & file diffs inline. |
| `/voice` | `[send]` | Dictate into the composer using local Whisper (`Alt+M`; `Enter` stops, `Alt+S` sends immediately, `Esc` cancels). |
| `/compact` | `[focus]` | Compact conversation context into a fresh thread on the same harness. |
| `/copy` | `[code\|N]` | Copy last assistant reply (or fenced code block `#N`) to clipboard. |
| `/grep` | `[query]` | Search this chat: words in any order, close spellings when nothing matches exactly. `Enter`/`↑` older, `↓` newer (also `Ctrl+F`; `⌘F` in the PWA; alias `/find`). |
| `/notify` | `[on\|off]` | Toggle unfocused desktop/bell notifications on turn finish or prompt. |
| `/sessions` | — | Return to the unified Session Catalog. |
| `/rename` | `<new-name>` | Rename the current session. |
| `/send` | `<session> <message>` | Relay a message directly to another live session. |
| `/sidebar` | — | Toggle the top-right floating **Topics & Agents / Notes / Cron** panel (`Ctrl+\`). |
| `/subagents` | `gc [<hours>\|off]` | Archive sub-agent sessions idle longer than this (default 24h; `off` keeps them). Never touches working, needs-you, pinned, or open ones. |
| `/sticky` | `[on\|off]` | Toggle the pinned question header while scrolling long replies. |
| `/expand` | — | Toggle grouped vs. expanded raw tool calls. |
| `/thinking` | — | Toggle compact vs. full thinking prose (`Ctrl+T`). |
| `/history` | — | Reload conversation history from the native harness store (`Ctrl+R`). |
| `/native` | — | Pop out to the native harness CLI (`Ctrl+O`); auto-syncs history on return. |
| `/term` | — | Full-screen shell for this session; `Ctrl+]` returns to chat while it keeps running, `/term` goes back. Ends with the session. |
| `/cancel` | — | Cancel the currently running turn (`Ctrl+C`). |
| `/kill` | — | Kill & archive the current session. |
| `/update` | `[check\|vX.Y.Z\|force\|reload\|codex\|claude]` | Install a verified GitHub Release and reload `dxh` in-place (work in progress is paused and resumed), or prefill the `!` update command for `codex`/`claude`. |
| `/reload` | — | Restart `dxh` in-place via `exec` and reopen the active session, picking up any running or interrupted work. |
| `/quit` | — | Exit `dxh` cleanly (or `Ctrl+Q` / `Ctrl+C` twice within 2s). |

## 3. Essential TUI Shortcuts

### Session Catalog & Hosts
- **`↑`/`↓`** (or `j`/`k`) move · **`Enter`** open · **`v`** live Peek · **`/`** search across folders · **`g`** cycle grouping (`inbox` / `folder` / `provider`) · **`0`–`3`** filter harness (`0` All, `1` agy, `2` codex, `3` claude) · **`Esc`** / **`M`** go up to **Hosts** when paired.
- **Top Folder Bar**: press **`←`**, **`t`**, or **`↑`** at top of list:
  - **`←`/`→`** or **`Tab`/`Shift+Tab`** cycle folders · **type letters** to live-filter folders · **`*`** pin/unpin folder (`★`, fixed leftmost order) · **`-`** archive folder to `⊘ Archived` · **`0`** All · **`Enter`/`↓`** drop into sessions · **`Esc`** clear filter.
  - From anywhere in Catalog: **`Shift+P`** (or right-click tab) pins/unpins the active folder; **`H`/`-`** archives/restores a folder.
- **Inbox triage**: **`Space`** mark seen · **`*`** (or `b`) pin/unpin session · **`n`** new session · **`f`** fork · **`r`** rename · **`p`** toggle permissions · **`x`/`d`** kill managed session · **`Ctrl+O`** open in native CLI · **`Ctrl+R`** rescan · **`Alt+P`** Notes & Parked · **`T`** theme · **`u`** usage · **`m`** load/hide >3d sessions · **`?`** keys · **`L`** message log.

### Chat View
- **Spatial Left/Right Navigation** (when composer is empty):
  - **`←`** returns to **Catalog** (or steps left across floating panel tabs: `Cron → Notes → Topics & Agents → Composer → Catalog`).
  - **`→`** focuses the top-right floating panel and steps right across tabs (`Composer → Topics & Agents → Notes → Cron`; `Tab` also cycles tabs; `Esc` returns to composer; `q` hides).
  - **`Ctrl+\`** toggles the floating panel (auto-hidden on plain chats with no relevant topics/agents/notes/cron; collapses to a compact badge below 140 cols until focused).
  - **`Alt+↑`/`Alt+↓`** (or `Alt+1..9`) switch sessions · **`Alt+A`** / **`Ctrl+]`** jump to next session needing attention.
- **Composer & Mentions**: **`@file`** fuzzy-pick repo files anywhere in your prompt · **`#session`** tag/reference another live session anywhere in your prompt (use `/send` for direct relay) · **`Alt+Enter`** / **`Ctrl+J`** newline · **`↑`/`↓`** prompt history · **`Option+←`/`→`** word jump · **`Ctrl+W`** / **`Alt+D`** delete word · **`Ctrl+S`** save note / open Notes · **`Ctrl+V`** paste screenshot (shows clickable **`📎`** chip(s) above the composer: click **`📎`** or **`Alt+O`** to pop up full-res native preview, click **`[×]`** to remove one) · **`Alt+M`** dictate via local mic & Whisper (`/voice`; `Enter` stops, `Alt+S` sends immediately, `Esc` cancels) · **`Ctrl+X`** clear attachments or cancel queued prompts (newest first) · **`Enter`** (empty composer) or **`Alt+S`** interrupt & send queued prompt (press again after 1.5s to force-restart a hung turn).
- **Drawers & Views**: **`Ctrl+O`** native CLI · **`Ctrl+Y`** toggle `auto`/`ask` · **`Ctrl+T`** toggle full thinking · **`Ctrl+R`** reload history · **`?`** keys · **`/log`** recent toasts/errors · **`/tips off`** hide tips · **`Alt+P`** Parked drawer · **`PgUp`/`PgDn`** or wheel scroll · **`Ctrl+↑`/`Ctrl+↓`** scroll `/btw` · **`Esc`** dismiss `/btw`.
- **Question / Permission Drawer**: **`↑`/`↓`** select · **`Space`** toggle multi-select · **`Enter`** confirm · **`1`–`9`** quick-pick · **`←`/`Shift+Tab`** previous question · **`y`/`a a`/`n`** allow once / always (press `a` twice) / deny.

## 4. Cross-Harness Bridge CLI & MCP Tools

When launched by `dxh`, these env vars are set automatically:
- `DXH_TASK_ID` — your session's task ID (default `--parent` in `dxh spawn`)
- `DXH_SESSION_NAME` — your session's display name
- `DXH_BRIDGE_SOCK` — active bridge Unix socket path
- `DXH_TASK_TOKEN` — per-session auth token (sent automatically by `dxh` and `dxh mcp`; never share it)

Pass `--json` to any bridge command for machine-readable output. Flags may appear before or after positional arguments.

```bash
dxh sessions [--json]                                  # List live sessions (* = current)
dxh read <name|id> --limit 20                          # Read recent turns from another session
dxh send reviewer "Review git diff for races."         # Wait for reply by default (--no-wait for async)
dxh spawn codex "Write parser tests" --name parser-tests --topic parser
dxh spawn claude "Audit SQL" --name sql-audit --wait
```

Useful flags:
- `dxh send`: `--no-wait`, `--from <label>`, `--timeout 5m`, `--json`
- `dxh spawn`: `--name <name>`, `--parent <session>`, `--no-parent`, `--cwd <dir>`, `--model <m>`, `--effort <e>`, `--topic <slug>`, `--wait`, `--timeout 5m`, `--json`

Bridge behavior when called from an agent session:
- **Permission inheritance:** If you are in `ask` mode, spawned children and created/edited cron jobs inherit `ask` mode.
- **Real sender identity:** Messages carry your real session name and ID (`--from` only applies from a user's shell).
- **Sync vs. async replies:**
  - `--wait` (default for `dxh send`) tells the target you are waiting synchronously and waits for that turn (including queued turns and background tasks). If `--wait` times out, `dxh` still forwards the final reply once it finishes.
  - `--no-wait` (or `dxh spawn` without `--wait`) passes your ID for replies and auto-forwards the target's final reply once as `[Reply from <target>]` if it finishes without calling `dxh send`.
  - **Completion & blocked notices:** Errors/cancels/exits deliver `[Reply from <target>]: (dxh) Didn't finish: <why>`. If a target waits on the user for >20s, you get `(dxh) Not finished yet: …` once — tell the user and don't resend. Open requests survive `dxh` restarts.
- **Strict resolution:** Ambiguous session names or unknown `--parent` return an explicit error with candidate IDs.

### Project Topics

Shared project ledger (across a repo and its worktrees) with full-text search (FTS5). Shown in the floating **Topics & Agents** panel in both TUI and PWA.

```bash
dxh topics                                             # List project topics
dxh topics list --status blocked
dxh topics set auth --summary "OAuth review underway" --next "Check token expiry"
dxh topics set auth --task <session-id>                # Link an existing session
dxh spawn codex "Check token expiry" --name token-review --topic auth
dxh topics log auth "Use PKCE" --kind decision
dxh topics show auth
dxh topics search "token expiry" --limit 5
dxh topics index                                       # Concise overview of open work
dxh topics auto [status|on|off|run]                    # Background Topic Monitor status / toggle / immediate pass
```

By default, the `dxh` server monitors active projects in the background and summarizes substantial sessions into Topics automatically using your configured fast LLM connection (or private harness fallback). Commands accept `--cwd <dir>` and `--json`. (`dxh hq` stays as an alias.)

### Scheduled Jobs (Cron)

Persistent schedules run in the `dxh` server (staying alive while any job is enabled). Add, change, or delete jobs only when the user asks.

```bash
dxh cron                                               # This project's jobs (--all: every project)
dxh cron add "0 9 * * 1-5" "Review yesterday's commits." --harness claude --name morning-review --tz Europe/Madrid
dxh cron add "every 30m" "Check deploy queue; report only problems." --harness codex
dxh cron add "2026-01-31 18:00" "Draft release notes." --harness claude   # One-shot
dxh cron edit morning-review --schedule "30 8 * * 1-5" --tz Europe/Berlin
dxh cron disable morning-review                        # enable turns it back on
dxh cron run morning-review                            # Run now (returns once started)
dxh cron history morning-review --limit 5              # Run history + session IDs for dxh read
dxh cron rm morning-review
```

- **Schedules:** 5-field cron, `@hourly`/`@daily`/`@weekly`/`@monthly`/`@yearly`, `every <duration>` (`>= 1m`), or one-shot (`YYYY-MM-DD HH:MM` or RFC 3339). Local machine time unless `--tz` is set. `--once` runs a recurring schedule once.
- **Session mode (`reuse` default):** Reuses one session so context carries over across runs. Use `--session fresh` for a clean session per run, or `--session-id <id>` to attach to an existing session.
- **Overlap:** Running overlap is skipped by default; `--overlap queue` queues behind a reused session or runs alongside fresh ones.
- **Other flags:** `--cwd`, `--project`, `--model`, `--effort`, `--permission auto|ask`, `--topic <slug>`, `--disabled`, `--json`. Alias: `dxh schedule`. MCP tools: `dxh_cron_list`, `dxh_cron_add`, `dxh_cron_update`, `dxh_cron_toggle`, `dxh_cron_run`, `dxh_cron_history`, `dxh_cron_delete`.

## 5. Standalone CLI Commands

```bash
dxh                                                    # Open a window (starts dxh server if needed)
dxh .                                                  # Window scoped to this folder and its worktrees
dxh server [status|stop|restart [--now]]               # Session server control (restart is non-blocking by default)
dxh gateway serve|user|host|join                       # Multi-user login portal & host enrollment
dxh relay [--listen :8787] [--config gateway.json]     # Personal phone relay (or Gateway via --config)
dxh peer [...]                                         # Multi-host peer pairing & status
dxh cron [list|add|edit|enable|disable|run|history|rm] # Scheduled jobs (alias: dxh schedule)
dxh topics [list|set|show|log|search|index|auto]       # Project Topics ledger & background monitor (alias: dxh hq)
dxh discover [--by provider|status|folder] [--harness agy|codex|claude] [--cwd <sub>]
dxh attach <agy|codex|claude> <id>                     # Import an existing native session into dxh
dxh usage [--json]                                     # 5h & weekly quota limits across harnesses
dxh parked [id|title]                                  # List or print /park Markdown briefs
dxh ls                                                 # List saved sessions from ~/.dxh/dxh.db
dxh doctor [--json]                                    # Harness versions, install method, health checks
dxh status                                             # Live attention summary (tmux status bar)
dxh mcp                                                # Cross-harness MCP bridge over stdio
dxh probe <agy|codex|claude> [flags]                   # Smoke-test a headless harness adapter
dxh skill install [--target all|agents|claude|codex] [--force]
dxh skill show | path                                  # Print bundled SKILL.md or check install paths
dxh update [--check] [--version <tag>]                 # Self-update from GitHub Releases (SHA-256)
dxh version                                            # Print dxh version
```
