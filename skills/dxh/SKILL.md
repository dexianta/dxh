---
name: dxh
description: >-
  Guide, reference, and cross-harness CLI for dxh (Dexian Harness — the unified TUI
  for agy, codex, and claude). Use when the user asks how to use dxh, its TUI shortcuts,
  slash commands (/btw, /park, /note, /usage, /skills, /diff, /compact,
  /permission, /model, /fork, /parallel), Catalog folder pinning/filtering, data files,
  or troubleshooting — as well as when coordinating or delegating across parallel agy,
  codex, and claude sessions using the dxh CLI (sessions, read, send, spawn).
---

# dxh — Dexian Harness Guide & Cross-Harness CLI

`dxh` is a unified, prose-first Bubble Tea TUI and session bridge for **`agy`**, **`codex`**, and **`claude`**.
For deeper subsystem details (permissions & side-effect guard, `/park` & `/note`, `/btw`, `@file` & `@session`, native `Ctrl+O` escape hatch, tmux status bar, and troubleshooting), read [references/guide.md](references/guide.md).

## 1. Quick Orientation

- **Startup (`dxh`)**: Opens the unified **Session Catalog** (`❯ DXH`) auto-scanning local `agy`, `codex`, and `claude` sessions, grouped by project folder tabs on top (with pinning, archiving into `⊘ Archived`, and live type-to-filter) and a zero-token live Peek pane on the right.
- **Chat View**: Clean prose timeline with full-turn left bracket rails (`╭─ You` → dim-shaded question block → `│` thoughts, tools, steps, and reply → `╰─` when done, or accented blue `│` / `╰·` while running), grouped tool bursts (`● Explored` / `● Edited`), relative + local-clock timestamps (`10 minutes ago (13:50)`), clickable OSC 8 links (with hand pointer cursor on hover), git `(branch@shortHash*)` status in the footer, live subagent/background-task indicators below the composer, inline bottom Question/Permission drawers, ephemeral `/btw` drawer, and top-right floating Sessions & Notes panel (with an automatic left-side review card for long notes/briefs and a rotating `✦ Tip` card below).
- **Install**: `curl -fsSL https://raw.githubusercontent.com/dexianta/dxh/main/install.sh | sh` (macOS & Linux, SHA-256 verified; supports `--version` and `--dir`).
- **Local State**:
  - `~/.dxh/dxh.db` — SQLite store for tasks, normalized events, parked briefs, notes, and pinned sessions/folders.
  - `~/.dxh/server.sock` — the dxh server that owns sessions and harness processes. The first `dxh` window starts it; every window attaches to it; it leaves after 10 idle minutes with no window (`dxh server status|stop|restart`).
  - `~/.dxh/bridge.sock` (or `$DXH_BRIDGE_SOCK`) — local Unix socket bridge, served by the dxh server.
  - `~/.dxh/status.txt` — live attention summary string (for `dxh status` / tmux status bar).

## 2. Chat Slash Commands

Type `/` at the start of the composer to filter and autocomplete:

| Command | Arguments | Purpose |
| :--- | :--- | :--- |
| `/btw` | `[question\|copy\|close]` | Ephemeral side question across `agy`/`codex`/`claude` — non-blocking, zero chat history pollution. Bare `/btw` toggles the last side answer. |
| `/park` | `[topic / note]` | Summarize & shelf a thread into a self-contained Markdown brief, or open the Parked drawer below input. |
| `/note` | `[idea / note]` | Save a folder-linked note or open Notes to preview (`v`), edit (`e`), or insert (`Enter`). |
| `/new` | `[agy\|codex\|claude] [name]` | Create a new session in the current folder. |
| `/parallel` | `[agy\|codex\|claude] [name]` | Spawn a parallel child session (optionally in an isolated git worktree). |
| `/fork` | `[@peer] [agy\|codex\|claude] [-w\|--shared] [prompt]` | Continue this conversation in a new session. Smart worktree default: shares this folder when there are no local git changes, or creates an isolated worktree when local changes exist (prompts to confirm unless `-w` or `--shared` is passed). Same-harness shared forks keep full native history (`--fork-session` / `thread/fork` / `session/fork`); cross-harness forks carry rich multi-line context plus the path to the full transcript. Empty 0-turn sessions switch harness in-place without forking. Wait for or cancel a running turn first. |
| `/model` | `[model-id] [effort]` | View or change active model and reasoning/thinking effort mid-session. |
| `/permission` | `[agy\|codex\|claude\|auto\|ask]` | Tune per-provider permissions, sandbox policy, and side-effect safety guard. |
| `/auto` / `/ask` | — | Quick-toggle auto-approve (with side-effect guard) vs. ask before every tool call. |
| `/usage` | — | View 5-hour and weekly quota usage limits across `agy`, `codex`, and `claude`. |
| `/skills` | `[query\|agy\|codex\|claude\|project]` | Browse, filter, and insert discovered skills across project and `~/.agents`, `~/.claude`, `~/.codex`. |
| `/theme` | `[midnight\|tokyo\|synthwave\|catppuccin\|ember\|emerald]` | Open live-preview color theme picker (also `T` in Catalog) or apply a theme directly. |
| `/diff` | — | Inspect git working-tree changes & file diffs inline. |
| `/compact` | `[focus]` | Compact conversation context into a fresh thread on the same harness. |
| `/copy` | `[code\|N]` | Copy last assistant reply (or fenced code block `#N`) to clipboard. |
| `/find` | `[query]` | Search messages inside the current conversation. |
| `/notify` | `[on\|off]` | Toggle unfocused desktop/bell notifications on turn finish or prompt. |
| `/sessions` | — | Return to the unified Session Catalog. |
| `/rename` | `<new-name>` | Rename the current session. |
| `/send` | `<session> <message>` | Relay a message directly to another live session (same as `@session <msg>`). |
| `/sidebar` | — | Toggle the top-right floating Sessions & Notes panel (`Ctrl+\`). |
| `/cron` | `[add\|run\|pause\|enable\|rm]` | Open the Cron tab or manage scheduled jobs (alias `/schedule`). |
| `/spinner` | `[<name>\|reload]` | Open live-animated icon/spinner gallery (8 built-in packs + `~/.dxh/spinners/*.json`; alias `/icon`). |
| `/subagents` | `gc [<hours>\|off]` | Archive sub-agent sessions idle longer than this (default 24h; `off` keeps them). Never touches working, needs-you, pinned or open ones; transcripts stay on disk. |
| `/sticky` | `[on\|off]` | Toggle the pinned question header while scrolling long replies. |
| `/expand` | — | Toggle grouped vs. expanded raw tool calls. |
| `/thinking` | — | Toggle compact vs. full thinking prose (`Ctrl+T`). |
| `/history` | — | Reload conversation history from the native harness store (`Ctrl+R`). |
| `/native` | — | Pop out to the native harness CLI (`Ctrl+O`); auto-syncs history on return. |
| `/term` | — | Full-screen shell for this session, in its folder; `Ctrl+]` returns to the chat while it keeps running (a `▸ terminal` row shows below the input), `/term` goes back. Ends with the session. |
| `/cancel` | — | Cancel the currently running turn (`Ctrl+C`). |
| `/kill` | — | Kill & archive the current session. |
| `/update` | `[check\|vX.Y.Z\|force\|reload]` | Install a verified GitHub Release and reload `dxh` right away; work in progress is paused and picked back up after the reload. |
| `/update` | `codex\|claude` | Fill the input with the `!` command that updates that harness as installed here (npm, Homebrew or `claude update`); the user presses Enter. A dim `↑ … · /update codex` note on the rule above the input says when one is out of date. |
| `/reload` | | Restart `dxh` in-place via `exec` and reopen the active session. Work in progress (a running turn, background agents/shells) is paused and picked back up afterwards, along with any background work a quit stopped. After a crash dxh picks running work back up on its next start by itself. |
| `/quit` | — | Exit `dxh` cleanly (or press `Ctrl+Q` / `Ctrl+C` twice within 2s). |

## 3. Essential TUI Shortcuts

### Session Catalog
- **`↑`/`↓`** (or `j`/`k`) move selection · **`Enter`** open session · **`v`** toggle live Peek pane · **`/`** search sessions across all folders · **`g`** cycle grouping (`inbox` / `folder` / `provider`) · **`0`–`3`** filter harness (`0` All, `1` agy, `2` codex, `3` claude).
- **Top Folder Bar**: press **`←`**, **`t`**, or **`↑`** at top of list to focus the folder bar:
  - **`←`/`→`** or **`Tab`/`Shift+Tab`** cycle folders · **type any letters** to live-filter folders (prefix, substring, and fuzzy match) · **`*`** pin/unpin folder (`★`, fixed leftmost order so tabs never jump) · **`-`** archive folder to `⊘ Archived` · **`0`** All · **`Enter`/`↓`** drop into sessions · **`Esc`** clear filter.
  - From anywhere in Catalog: **`Shift+P`** pins/unpins the active folder tab, or **right-click** any folder tab; **`H`** or **`-`** archives the selected session's folder (`H` inside `⊘ Archived` restores it).
- **Inbox triage**: **`Space`** mark seen · **`*`** (or `b`) pin/unpin session (`★`) · **`H`/`-`** archive/restore folder · **`n`** new session · **`f`** fork (also onto another harness) · **`r`** rename · **`p`** toggle permissions · **`x`/`d`** kill managed session (stays excluded from rescans) · **`Ctrl+O`** open in native CLI · **`Ctrl+R`** rescan · **`Alt+P`** jump to Notes & Parked · **`T`** switch theme · **`u`** usage · **`m`** load/hide >3d sessions · **`Tab`/`Shift+Tab`** next/previous folder tab · **`?`** keys for this screen (scrollable; footer hints come from the same keymap) · **`L`** message log.
- **Inbox groups**: `▲ NEEDS YOU` = blocked on you (`✗` unseen failure > `▲` approval > `?` question); `● UNREAD` = finished since you looked; pins (`★`) rank first but are never "needs you".

### Chat View
- **Navigation**: **`←`** (empty composer) or **`Esc`** return to Catalog · **`→`** (empty composer) focus top-right floating Sessions & Notes (`Tab` switches sections, `q` hides) · **`Ctrl+\`** toggle floating panel (below 140 cols it is a one-line `≡` badge in the top divider until focused) · **`Alt+↑`/`Alt+↓`** (or `Alt+1..9`) switch sessions · **`Alt+A`** / **`Ctrl+]`** jump to next session needing attention.
- **Composer & Mentions**: **`@file`** fuzzy-pick repo files · **`@session <msg>`** relay to another session · **`Alt+Enter`** / **`Ctrl+J`** newline · **`↑`/`↓`** per-session prompt history · **`Option+←`/`→`** word jump · **`Ctrl+W`** / **`Alt+D`** delete word · **`Ctrl+S`** save composer text as a note or open Notes · **`Ctrl+V`** paste clipboard screenshot (or drag/drop image) · **`Ctrl+X`** clear attachments, or cancel queued prompts one at a time (most recent first) · **`Enter`** (empty composer) or **`Alt+S`** interrupt current turn & send queued prompt (press again after 1.5s to force-restart a hung turn).
- **Drawers & Views**: **`Ctrl+O`** native CLI escape hatch · **`Ctrl+Y`** toggle `auto`/`ask` permissions · **`Ctrl+T`** toggle full thinking · **`Ctrl+R`** reload this chat's history (`/reload` restarts dxh) · **`?`** keys for Chat · **`/log`** recent messages & errors · **`/tips off`** hide tip cards · **`Alt+P`** open Parked drawer · **`PgUp`/`PgDn`** or mouse wheel scroll chat · **`Ctrl+↑`/`Ctrl+↓`** (or wheel over `/btw` card) scroll `/btw` · **`Esc`** dismiss `/btw` card without leaving chat.
- **Question / Permission Drawer**: **`↑`/`↓`** select option · **`Space`** toggle multi-select checkbox · **`Enter`** confirm · **`1`–`9`** quick-pick · **`←`/`Shift+Tab`** previous question · **`y`/`a a`/`n`** allow once / always (press `a` twice) / deny permissions.

## 4. Cross-Harness Bridge CLI (Agent-to-Agent Delegation)

When launched by `dxh`, these env vars are set automatically:
- `DXH_TASK_ID` — your session's task ID (default `--parent` in `dxh spawn`)
- `DXH_SESSION_NAME` — your session's display name
- `DXH_BRIDGE_SOCK` — active bridge Unix socket path
- `DXH_TASK_TOKEN` — per-session secret that identifies your session to the bridge (sent automatically by `dxh` and `dxh mcp`; don't share it)

Pass `--json` to any bridge command for machine-readable output. Flags may appear before or after positional arguments.

```bash
# List live sessions (* marks current session)
dxh sessions
dxh sessions --json

# Read recent normalized turns from another session
dxh read <name|id> --limit 20

# Send a message (waits for reply by default; add --no-wait for fire-and-forget)
dxh send reviewer "Review git diff for race conditions and edge cases."
dxh send reviewer "Run go test -race ./..." --no-wait

# Spawn a parallel child session on another harness (inherits cwd & links under parent)
dxh spawn codex "Write table-driven tests for internal/parser" --name parser-tests
dxh spawn claude "Audit SQL queries in internal/store" --name sql-audit --wait
dxh spawn codex "Fix failing test" --model gpt-5.4 --effort high --cwd /path/to/repo
```

Useful flags:
- `dxh send`: `--no-wait`, `--from <label>`, `--timeout 5m`, `--json`
- `dxh spawn`: `--name <name>`, `--parent <session>`, `--no-parent`, `--cwd <dir>`, `--model <m>`, `--effort <e>`, `--topic <slug>`, `--wait`, `--timeout 5m`, `--json`

When **a session** (not the user) calls the bridge, it is recognised by `DXH_TASK_TOKEN` and by its process tree:
- **If you are in `ask` mode, children you spawn start in `ask` mode** (with or without `--parent`); the user can switch them like any session. Otherwise children get the provider's defaults.
- **Messages are labelled with your real session name and ID**; `--from` only applies when the user runs `dxh send` from a normal terminal.
- **Sync vs. async reply routing**:
  - With `--wait` (default for `dxh send`), the target is told you are waiting synchronously and `dxh` waits for that exact turn (including queued turns and background tasks). If your `--wait` times out, `dxh` automatically delivers the target's final reply back to you once it finishes.
  - With `--no-wait` (or `dxh spawn` without `--wait`), the target gets your session ID to reply via `dxh send <id> "..." --no-wait` — and if it finishes without messaging you back, `dxh` automatically forwards its final reply once as `[Reply from <target>]` (which never bounces back in a loop).
  - **You always hear how it ended.** If the target fails, is cancelled or closed, or exits, you get `[Reply from <target>]: (dxh) Didn't finish: <why>` (as the error with `--wait`) with what it had written so far. If the user cancelled it, don't start it again unless they ask.
  - **If the target is waiting on the user** (a permission or question) for more than about 20 seconds, you are told once: `(dxh) Not finished yet: …`. `--wait` returns with that instead of blocking. The result still arrives as a message, so tell the user and don't send the request again.
  - Open requests and replies survive a dxh restart; no need to poll or resend.
- **Ambiguous names are errors**: if two sessions share a name, `dxh send/read` fail with `session "x" is ambiguous … use one of the IDs: …` — retry with the ID from `dxh sessions`.
- **Unknown `--parent` is an error** (it no longer silently creates an unlinked session). If `$DXH_TASK_ID` is stale, pass `--parent <session>` or `--no-parent`.
- `unknown DXH_TASK_TOKEN` means your session was killed or dxh restarted.

### Project Topics

Topics are optional shared notes for substantial work in a project and its worktrees. Use them to keep track of the current status, next step, and decisions worth finding later.

```bash
dxh topics                                      # List project topics
dxh topics list --status blocked
dxh topics set auth --summary "OAuth review underway" --next "Check token expiry"
dxh topics set auth --task <session-id>          # Link an existing session
dxh spawn codex "Check token expiry" --name token-review --topic auth
dxh topics log auth "Use PKCE" --kind decision
dxh topics show auth
dxh topics search "token expiry" --limit 5
dxh topics index                                # Short overview of open work
```

`dxh spawn --topic <slug>` links the new session to the topic and creates the topic if needed. Topics commands accept `--cwd <dir>` and `--json`. Existing `dxh hq` commands remain available as aliases.

### Scheduled Jobs

A scheduled job sends a prompt to a session at set times. Add, change or delete one only when the user asks for it.

```bash
dxh cron                                        # This project's jobs (--all: every project's)
dxh cron add "0 9 * * 1-5" "Review yesterday's commits and list risky changes." --harness claude --name morning-review
dxh cron add "every 30m" "Check the deploy queue; report only problems." --harness codex --session reuse
dxh cron add "2026-01-31 18:00" "Draft the release notes." --harness claude   # Once
dxh cron edit morning-review --schedule "30 8 * * 1-5" --tz Europe/Berlin
dxh cron disable morning-review                 # enable turns it back on
dxh cron run morning-review                     # Now; returns once it has started
dxh cron history morning-review --limit 5       # How its runs went, and their session IDs for dxh read
dxh cron rm morning-review
```

- **Schedules** are 5-field cron (names, lists, ranges, `*/15`), `@hourly`/`@daily`/`@weekly`/`@monthly`/`@yearly`, `every <duration>` (at least `1m`), or one time (`YYYY-MM-DD HH:MM` or RFC 3339). Quote them. Times are the machine's local time unless `--tz` is given. `--once` runs a recurring schedule at its next time only.
- **Reuses one session by default.** Each scheduled job keeps one session so context carries over across runs. Pass `--session fresh` for a brand-new session each run, or `--session-id <id>` to attach to an existing session.
- **Overlap**: a run that comes up while the last one is still going is skipped. `--overlap queue` runs it anyway: behind the last one in a reused session, alongside it in fresh ones.
- Other settings: `--cwd`, `--project`, `--model`, `--effort`, `--permission auto|ask`, `--topic <slug>`, `--disabled`. From a dxh session, `--harness` and `--cwd` default to that session's. **If you are in `ask` mode, jobs you add or edit run in `ask` mode**.
- Jobs run in the dxh server, which stays up while any job is on. Times that pass while it isn't running are missed, not made up for (`history` shows it).
- `dxh schedule` is an alias of `dxh cron`. `--json` works everywhere, and the MCP bridge has the same as `dxh_cron_*` tools.

## 5. Standalone CLI Commands

```bash
dxh                                    # Open a window (starts the dxh server if none runs)
dxh .                                  # A window showing only this folder and its worktrees
dxh server [status|stop|restart [--now]]  # The session server windows attach to
dxh gateway serve|user|host|join       # Multi-user login portal & host enrollment
dxh cron [list|add|edit|enable|disable|run|history|rm]  # Scheduled jobs (alias: dxh schedule)
dxh relay [--listen :8787 ...]         # Self-hosted phone relay (was `dxh server` before 0.3.0)
dxh discover [--by provider|status|folder] [--harness agy|codex|claude] [--cwd <sub>]
dxh attach <agy|codex|claude> <id>     # Import an existing native session into dxh
dxh usage [--json]                     # Show 5h & weekly usage limits across harnesses
dxh parked [id|title]                  # List or print /park Markdown briefs
dxh ls                                 # List saved sessions from ~/.dxh/dxh.db
dxh doctor [--json]                    # Per harness: version, install method & update command, whether dxh's background calls answer
dxh status                             # One-line live attention summary (for tmux status bar)
dxh mcp                                # Serve the cross-harness MCP bridge over stdio
dxh probe <agy|codex|claude> [flags]   # Smoke-test a headless harness adapter
dxh skill install [--target all|agents|claude|codex]  # Install this dxh skill across harnesses
dxh skill show | path                  # Print bundled SKILL.md or check install paths
dxh update [--check] [--version <tag>] # Self-update dxh from GitHub Releases (SHA-256 verified)
dxh version                            # Print dxh version
```
