# dxh Detailed Feature & Troubleshooting Guide

This reference supplements [SKILL.md](../SKILL.md) with deeper behavior details for answering user questions about `dxh`.

## 0. Installing `dxh`

Quick install for macOS & Linux (`arm64` / `amd64`, SHA-256 verified against `checksums.txt`):

```bash
curl -fsSL https://raw.githubusercontent.com/dexianta/dxh/main/install.sh | sh
```

Optional version pin or custom install directory:

```bash
curl -fsSL https://raw.githubusercontent.com/dexianta/dxh/main/install.sh | sh -s -- --version v0.6.21 --dir /usr/local/bin
# or via environment variables:
DXH_VERSION=v0.6.21 DXH_INSTALL_DIR=/usr/local/bin curl -fsSL https://raw.githubusercontent.com/dexianta/dxh/main/install.sh | sh
```

## 1. Chat Timeline, Floating Panel & Unified Spinners

- **Full-Turn Left Bracket Rail**: Each user turn is grouped by a left-margin rail (`╭─ You · <relative> (<HH:MM>)` → `│` thoughts, grouped tool bursts `● Explored`/`● Edited`, steps, reply → `╰─` when done, accented blue while active).
- **Chat Footer**: Shows session name, shortened working directory, git `(branch@shortHash*)`, active harness, elapsed timer, permission mode, explicit model/effort, and context usage meter.
- **Auto-Hidden Floating Panel (`Topics & Agents | Notes | Cron`)**:
  - Automatically appears on the top-right when the current thread has relevant topics, sub-agents (both DXH workers and native sub-agents), folder notes, or project cron jobs — plain chats stay full-width.
  - **Spatial navigation:** From an empty composer, `←` goes to Catalog and `→` enters the panel and steps rightward across tabs (`Composer → Topics & Agents → Notes → Cron`; `←` steps back left; `Tab` also cycles tabs; `Ctrl+\` or `/sidebar` toggles visibility).
  - Below 140 columns, collapses to a compact top-divider badge until focused.
  - Focusing a long note or parked brief opens a clean left-side review card with full untruncated text.
- **Unified Icon & Spinner Gallery (`/spinner` / `/icon`)**:
  - 8 built-in packs (`braille`, `pixel`, `pulse`, `equalizer`, `orbit`, `dna`, `spark`, etc.) plus runtime JSON packs in `~/.dxh/spinners/*.json` (`/spinner reload`).
  - Unifies working spinners *and* status icons (`unread`, `idle`, `needs-you`, `error`, `done`, `paused`) at a fixed 2-column width across Chat, floating panel, Catalog, Cron, and top bar so titles never shift.
- **Wide-screen gutter & sticky question**: At 150+ columns, a left margin gutter shows per-turn marginalia (`#N · HH:MM`, edited files, test/build/commit/error badges, context %, duration). Scrolling long replies pins the turn's question at the top (`/sticky`).
- **Help & messages**: `?` opens the scrollable screen-specific keymap sheet. Failure toasts are red with `✗` for 8s; `/log` (or `L` in Catalog) lists recent toasts newest-first. `/tips off|on` toggles the `✦ Tip` card.

## 2. Project Topics, Thread Clearing & Sub-Agents

- **Universal Topics & Automatic Background Monitor (`dxh topics` / `/topics`)**: The `dxh` server watches completed turns and sub-agent spawns in the background (debounced and fingerprinted so unchanged projects make zero LLM calls) and summarizes substantial work into `~/.dxh/dxh.db` (scoped by git/project root, shared across worktrees) using your configured fast LLM provider (`catalog_assistant_connection`, e.g. DeepSeek, or private zero-history `claude haiku`/`codex`/`agy` fallback). Topics sync live into Chat's floating **Topics & Agents** box, the PWA, FTS5 search (`/topics history`), and `/peer`. Control anytime via `/topics auto on|off|now` or `dxh topics auto [status|on|off|run]`.
- **DXH & Native Sub-Agents**: The **Topics & Agents** tab shows both DXH child sessions (`Enter` opens their chat; `/agents` or **Main** returns to the parent) and native harness sub-agents (`Enter` opens the dock inspector), deduplicated without repeating rows below the composer.
- **Reversible Clear & Fresh Rollover**:
  - `/clear` hides completed turns in the current window and saves a reversible snapshot (`/restore` brings them back).
  - `/clear --fresh` archives completed workers and the old thread into history, starts a clean thread preserving session name/settings, and carries surviving live workers and pending replies forward seamlessly.

## 3. Scheduled Work (`/cron` / `dxh cron`)

- **Agent-Assisted `/cron <sentence>`**: Typing `/cron check CI every weekday at 9am Madrid time` (without `add`) asks the active agent to inspect the repo/sessions read-only first and present a proposed job (Name, Schedule + human cadence, Timezone, `reuse` vs. `fresh`, Topic, full Prompt) for confirmation before creating it via `dxh_cron_add` / `dxh cron add`.
- **Direct Form Fast-Path (`/cron add [sentence]`)**: Parses natural-language schedules and timezones (e.g. `Barcelona time` → `Europe/Madrid`) directly into the TUI or PWA cron editor for instant review & save.
- **Cron Tab Shortcuts (TUI)**: `Enter`/`o` open last run's session · `r` run now · `Space` pause/enable · `a`/`+` add · `e` edit · `d` then `d`/`y` delete.
- **Server Persistence**: The `dxh` server stays running while any cron job is enabled (`dxh server stop` / `restart` still returns immediately when no run is in flight). Missed times during sleep/shutdown are recorded as `missed` in history (not retroactively fired); DST clock changes run fixed-hour jobs once.
- **Default `reuse` Mode**: Reuses one session across runs so context carries forward (switch to `fresh` for stateless runs). Changing harness, cwd, model, effort, or permission automatically starts a fresh session on the next run.

## 4. Mobile / Tablet PWA (File Reader, Preview Tunnel, Back/Forward & Gateway)

The same distributed PWA (hosted on GitHub Pages or served by a `dxh` relay/gateway) supports both **personal relay hosts** and **multi-user Gateway accounts**:

- **Repo File Reader**: Tap the folder pill in the chat header, any file link in chat (`file:///...#L10-L40` or relative links), or type `@file` in the composer (pick a file to insert `@path` OR tap quick-peek to read it without sending a message).
  - Expandable folder tree (collapsible left rail on tablet/desktop, slide-over drawer on phone) + instant fuzzy file filter.
  - Zero-dependency syntax highlighting (Python docstrings vs. comments vs. code, Go, JS/TS, JSON, HTML/CSS, Bash) with `#L` line-range highlight, auto-scroll, and soft-wrap toggle.
  - Full-screen reading mode (`⤢`), clickable relative Markdown links with Back history, and opt-in sandboxed **`Run scripts`** preview (default OFF, isolated opaque-origin `sandbox="allow-scripts"`) for interactive `viz/*.html`.
- **Authenticated Localhost Web UI Preview Tunnel**:
  - When an agent prints `http://localhost:<port>` or `127.0.0.1:<port>`, the PWA renders an auto-detected `🌐 Preview :<port>` chip; `/preview` (and the `⋮ → Preview localhost` menu item) also lists listening ports and active tunnels.
  - Proxies full HTTP, SSE, and WebSocket HMR traffic to loopback only, over direct Tailscale TLS (ephemeral TLS port + per-preview `_dxh_pv_<id>` host-only `HttpOnly` cookie), local LAN, or `dxh relay` / `dxh gateway --preview-domain`. Closing a preview or revoking a Gateway host immediately terminates active WebSockets.
- **Floating Top-Right Widgets & Back/Forward**:
  - **Topics & Agents** and **Needs you** float cleanly over the top-right corner of the chat timeline without eating a full header row. While agents work, the Topics button shows a moving light and how many are running.
  - Inside a sub-agent's chat, the input box says `↳ sub-agent of <main chat>` (the terminal shows the same on the line above its input box). **← Main** beside the Topics button goes back.
  - **`←` / `→`** in the header go back and forward through the sessions you opened, like a browser (`⌘[` / `⌘]` on a Mac), however you opened them and across paired hosts. Closed sessions and offline hosts are skipped. On phones an arrow shows only when it leads somewhere.
  - **Enter** sends the message and **Shift+Enter** starts a new line (`⌘/Ctrl+Enter` also sends). On phones the keyboard's Enter starts a new line and the button sends.
- **Offline Camera QR Pairing & Reload**: In-app `📷 Scan QR` (`/scan`), GFM tables, sticky question header, `/` command palette, Notes & Parked, Cron tab, and `⋮ → Reload app` to pull new PWA versions.

## 5. Multi-User Gateway (`dxh gateway` & `dxh relay --config`)

- **Shared Portal + Per-User OS Isolation**: Deploy one `dxh gateway serve` (or run `dxh relay --config gateway.json`) for a team. Users sign in via **Google OAuth (PKCE)**, **email OTP**, or prefetch-safe **magic links** — either from the gateway's own domain or dynamically inside the standard GitHub Pages PWA (multi-account switcher alongside personal hosts, with full document reset on sign-out/host switch).
- **Decoupled Registration & Host Enrollment**: Users can sign in before a machine is ready (seeing a clean waiting screen that polls automatically); admins enroll an OS user's `dxh` host at any time via `dxh gateway host token <email>` and `dxh gateway join <token>` on the target machine.
- **Security**: Per-user host isolation, hashed credentials in `gateway.db`, CORS + first-frame WebSocket Bearer auth for cross-origin PWA, personal share links / Peer Hub disabled in gateway mode, and live WebSocket disconnection on user/host revocation.

## 6. Ephemeral `/btw` Side Questions

`/btw <question>` asks a quick side question about your current session across **`agy`**, **`codex`**, and **`claude`** without polluting main chat history or interrupting a running turn:

- **Non-blocking & session-aware**: Passes a bounded snapshot of folder, harness, state, and recent turns; works even while a long build is running.
- **Zero history pollution**: Runs ephemeral one-shot invocations (`agy --print` + cleanup, `claude -p --no-session-persistence`, `codex exec --ephemeral -s read-only`).
- **Controls**: bare `/btw` toggles the last card · `/btw copy` copies to clipboard · `/btw close` or `Esc` dismisses · `Ctrl+↑`/`Ctrl+↓` or wheel scrolls.

## 7. Multi-Host Unified TUI (`/peer` & Hosts Screen)

- When paired with remote machines (`dxh peer`), **Hosts** acts as the top-level screen (`Esc` / `M` from Catalog) showing all hosts and their live status.
- Opening a remote host (or running `/peer view <host>`) attaches directly to that host's `/api/peer/window` stream with full chat parity: streaming, Topics & Agents, Notes, Cron, permissions/questions, queue controls, image upload, and `/fork @peer`. Return anytime with `/local`.

## 8. Folder Tabs, Pinning, and Type-to-Filter

The Catalog inbox (`g` cycles inbox / folder / provider grouping) puts attention first:
- **`NEEDS YOU`**: sessions blocked on you (`✗` unseen failure > approval > question).
- **`UNREAD`**: turns finished since you last looked (unseen count expires after 2h).
- **`WORKING`**, then **`RECENT`**. Pinned sessions (`*`) rank first inside their group without counting as "needs you".
- **Top Folder Bar**: Pinned folders (`Shift+P`, `*`, or right-click) stay fixed leftmost in pinned order. Archive/restore folders with `H` or `-` into `⊘ Archived` (blocked sessions still surface in **All**). Focus the bar (`←`, `t`, or `↑` at top) and type to live-filter folders.

## 9. Permissions, Sandbox & Side-Effect Guard

Use `/permission` (or `Ctrl+Y` for quick `auto`/`ask` toggle):
- **Auto mode (`auto`)**: Auto-approves routine read/coding tools while pausing with a **`Side-effect guard`** prompt before risky external actions (sending emails, deleting records, force-pushing, etc.).
- **Ask mode (`ask`)**: Prompts `[y] Allow once / [a a] Allow always / [n] Deny` before every tool call.

## 10. Queued Prompts, Mid-Turn Steering & Auto-Recovery

- On sequential-turn harnesses (`agy` and `claude`; `codex` steers natively via `turn/steer`), typing and pressing `Enter` mid-turn queues follow-ups visibly above the composer.
- While a turn is running, a quiet **`Ctrl+C cancel`** hint stays pinned on the composer bottom rule (alongside `Enter queue` when typing) so interrupting is always visible. Press `Ctrl+C` (or `Enter` on an empty composer with a queued prompt) a second time after 1.5s to force-restart a hung subprocess; the watchdog auto-escalates after 8s.
- `Backspace` on an empty composer pulls the last queued prompt back to edit; `Ctrl+X` cancels queued prompts one by one.
- **Note on mid-turn steering in `agy`:** Steering injects your message into the active turn without cancelling the current build, so the model may finish its remaining tool steps before writing a visible reply. Use `/btw <question>` for instant answers during long builds.
- **Transparent dead-pipe reconnect**: If a warm idle subprocess pipe dies between turns, `dxh` resumes the same native session ID and retries automatically.

## 11. Native CLI Escape Hatch (`Ctrl+O` / `/native`), `/park`, `/note`, Links & Copy

- **`Ctrl+O` / `/native`**: Detaches the live adapter, drops into native `agy`/`codex`/`claude` CLI, and resyncs transcript history on exit.
- **`/park <topic>` & `/note <text>`**: Summarize threads into Markdown briefs (`dxh parked`, `Alt+P`) or save folder-linked notes (`Ctrl+S` in composer).
- **Links, Images & Copy**: OSC 8 clickable links (hand pointer on hover via OSC 22); `Ctrl+V` pastes clipboard screenshots and auto-shows an inline true-color half-block preview card right below the composer (`Alt+I` or click attachment line toggles, `Alt+O` or click opens full-res in Preview, `Alt+[/]` switches multiple images, `[✕]` removes one, `Ctrl+X` clears all); click `⧉` on any reply or use `/copy [code|N]` and `/find <query>`.

## 12. Self-Updating, Server Lifecycle & Skill Installation

- **Windows & Server**: The `dxh` server owns sessions, cron jobs, and harness processes; closing/reloading windows never kills running turns.
- **In-Place `/update` & `/reload`**: Verifies SHA-256 checksums from GitHub Releases, replaces the binary atomically, refreshes non-symlink skill copies, and re-execs the window. The server follows to the new binary once idle; interrupted work from a crash or `--now` restart is journaled and automatically resumed.
- **Installing/Refreshing the Skill**:
  ```bash
  dxh skill install                  # Install to ~/.agents, ~/.claude, ~/.codex (keeps symlinks)
  dxh skill install --force          # Replace symlinks with fresh bundled copies
  dxh skill path                     # Inspect install/symlink status across harnesses
  dxh skill show                     # Print bundled SKILL.md
  ```

## 13. Troubleshooting

- **`<harness> isn't installed on this machine`**: Use `/fork <harness> --shared` to continue on an installed harness, or install the CLI.
- **`<harness> can't use the model X on this account`**: `dxh` automatically clears the rejected model and retries once; pick a supported model with `/model`.
- **`cannot reach the dxh bridge`**: No `dxh` server is running (`~/.dxh/bridge.sock`). Open a `dxh` window or run `dxh server status`; check `~/.dxh/server.log`.
- **`unknown DXH_TASK_TOKEN` / `caller identity mismatch`**: Token belongs to a killed session, a previous server run, or a different process.
- **`operation not permitted` on `~/.dxh/bridge.sock`**: Sandbox blocks Unix sockets outside the workspace — run outside the sandbox or use `dxh mcp`.
- **Stale skill in one harness**: Run `dxh skill path` — if a harness directory is symlinked to an older repo checkout, `git pull` that checkout or run `dxh skill install --target <harness> --force`.
- **Link hover cursor inside tmux**: Enable `set -g allow-passthrough on` in `~/.tmux.conf`.
- **Hung turn or silent exit**: Press `Ctrl+C` (or `Enter` on queued prompt) a second time after 1.5s to force-restart; `/history` (`Ctrl+R`) resyncs from native transcripts.
