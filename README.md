<p align="center">
  <img src="internal/remote/web/icons/icon-512.png" width="96" height="96" alt="DXH icon">
</p>

<h1 align="center">DXH</h1>

<p align="center">
  A unified terminal interface and mobile remote control for
  <a href="https://antigravity.google">Antigravity</a>,
  <a href="https://docs.anthropic.com/en/docs/claude-code">Claude Code</a>, and
  <a href="https://github.com/openai/codex">Codex</a>.<br>
  Runs on macOS and Linux with the agent CLIs you already use.
</p>

<p align="center">
  <a href="https://github.com/dexianta/dxh/actions/workflows/ci.yml"><img src="https://github.com/dexianta/dxh/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/dexianta/dxh/releases/latest"><img src="https://img.shields.io/github/v/release/dexianta/dxh" alt="Release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue.svg" alt="License: MIT"></a>
</p>

<p align="center">
  <a href="#highlights">Highlights</a> ·
  <a href="#install">Install</a> ·
  <a href="#unified-session-catalog">Catalog</a> ·
  <a href="#chat-side-sub-agents--workflow">Chat</a> ·
  <a href="#remote-control-from-your-phone-or-ipad">Phone &amp; iPad PWA</a> ·
  <a href="#cross-harness-delegation-cli--mcp">CLI &amp; MCP</a> ·
  <a href="#shortcuts--commands">Shortcuts</a>
</p>

---

## Highlights

- **One cockpit for every agent, project, and computer.** Browse every `agy`, `claude`, and `codex` session in one inbox (`▲ NEEDS YOU`, `● UNREAD`, `WORKING`, `RECENT`), switch smoothly between paired Mac and Linux hosts right inside the same TUI (via the top-level **Hosts** page, backed by a non-blocking stale-while-revalidate remote cache), preview the latest exchange without burning tokens, pull up a **Brief** (`B`: Dropped / Doing / Done), group recent work by **Topics** (`Alt+T`), or **Ask Catalog** (`A`) across projects and harnesses.
- **Control all your computers from your phone or iPad.** Install the [DXH mobile PWA](https://dexianta.github.io/dxh/), run `/remote <relay>` on your machine, and scan the QR code right inside the app. Browse paired hosts with live online/offline status, a **folder list** per host that says what needs you, and grouped **Folders + Sessions** search, dictate prompts privately with a live WhatsApp-style **voice waveform** (transcribed locally on your Mac via `whisper.cpp`, with Screen Wake Lock while recording), inspect **live sub-agents & background tasks**, open **sandboxed HTML/SVG live previews**, and long-press any session to mark seen, mark unread, pin, or kill & archive.
- **One harness per session, smart `/fork`, parallel sub-agents & real terminal shells.** Each session stays on one harness (empty 0-turn sessions switch harness in-place); `/fork` shares the current folder when clean and isolates a git worktree when local changes exist (confirming before forking unless `-w` or `--shared` is passed). Local same-harness shared forks keep full native history (`claude --fork-session`, `codex thread/fork`, `agy session/fork`); cross-harness forks carry multi-line context plus the full transcript path. Spin off inline side sub-agents (`Ctrl+G` / `/sub`), run read-only multi-harness reviews (`/review`), delegate via `dxh spawn` / `dxh send` or MCP, run interactive commands inline with `!cmd` (passwords & prompts work), or open a persistent full-screen shell for any session with `/term`.
- **Work survives restarts, steering, and long threads.** Running turns live on the local dxh server, so closing or reloading a window never touches them; self-updates wait for a quiet moment, reloads keep earlier conversation history, and a server crash pauses running turns, sub-agents, and background shells and picks them right back up automatically. Mid-turn steering keeps active sub-agents and background shells alive. Scrolling up loads older history turns on demand with O(1) typing/scroll performance.
- **Live ambient pixel art (`/pixel`).** Twenty quiet, real-time pixel-art scenes, in solid half-block pixels, drawn strictly into the blank space around your chat — powered by your typing — from a ray-traced black hole with an orbiting companion red giant, to a campfire with a visiting cat, a green local train and an old steam locomotive running through the snow past far-off mountains, a red vending machine whose weather changes with the day, a few hens and a rooster pecking about in their yard, sheep with their dog, sparrows on a wire, ducks with a line of ducklings, a claw machine with a cat watching it, and a corner diner after Hopper.

## Install

```bash
curl -fsSL https://raw.githubusercontent.com/dexianta/dxh/main/install.sh | sh
```

The installer selects the build for your system, verifies its SHA-256 checksum, and installs it at `~/.local/bin/dxh`.

With at least one of `agy`, `claude`, or `codex` on your `PATH`, run `dxh` to open the Catalog — or run `dxh .` / `dxh --dir [path]` to open a window scoped to just that folder and its worktrees (sharing the same local `dxh server` so it runs cleanly alongside your global windows). Use `/update` in the TUI or `dxh update` in the shell to upgrade.

If a harness misbehaves (the Catalog never finishes scanning it, or its models won't load), run `dxh doctor`. For `agy`, `codex`, and `claude` it shows the version, how it was installed (npm, Homebrew, or a binary) with the matching update command, and whether dxh's background calls to it answer and how fast.

<details>
<summary>Pin a version, custom directory, or build from source</summary>

```bash
# Pin a release or choose an install directory
curl -fsSL https://raw.githubusercontent.com/dexianta/dxh/main/install.sh | sh -s -- --version v0.6.20 --dir /usr/local/bin

# Or build from source (Go 1.27+)
git clone https://github.com/dexianta/dxh.git && cd dxh
make install
```

</details>

## Windows and the dxh server

See [Server architecture](docs/server.md) for the window protocol, recovery guarantees and diagnostics.

Every `dxh` you open is a window on one local `dxh server`, which the first window starts for you. The server owns the database and every harness process, so:

- **Open as many windows as you like**, side by side in tmux panes. They show the same sessions, and a model or setting changed in one shows in all.
- **Turns outlive windows.** Close a window mid-turn and the turn carries on; open another to watch it. The phone works with every window closed.
- **`dxh .`** opens a window showing only that folder and its worktrees. (Before 0.3.0 it kept a database of its own; the server brings those over once.)
- **Your shell's environment applies.** A session's harness runs with the environment of the window that last drove it: its `PATH`, API keys and proxy settings.
- **It looks after itself.** The server leaves after 10 idle minutes (`DXH_SERVER_IDLE`), and after `dxh update` it moves to the new version once its current work is done. `dxh status` (or `dxh server status`), `dxh server stop` and `dxh server restart` (`--now` to interrupt) control it; `dxh tmux-status` outputs the compact attention badge for status bars. Server logs live at `~/.dxh/server.log`.

## Unified Session Catalog

<p align="center">
  <img src="docs/images/catalog.png" alt="Session Catalog with project tabs, unread/working/sub-agent groups, and live session peek" width="100%">
</p>

- **Unified multi-host TUI & Hosts page (`M`).** When paired with other computers (through a relay workspace or direct peer pairing), **Hosts** is the top-level screen: it shows this computer, each paired host's online status, session count, and `dxh server` version, plus **All hosts** for a combined inbox. Press `→` or `Enter` to open any host's full live Catalog and Chat over `/api/peer/window` — the exact same UI, kept snappy on WAN/relay links via bulk catalog reads, non-blocking stale-while-revalidate caching, and async reconnect. Manage hosts inline right from the Hosts page (`a` add invite, `s` share 10m invite, `u` update host, `x` remove direct peer, `r` refresh); press `Esc` or `M` from Catalog to return to Hosts.
- **Inbox groups.** `WORKING` sorts alphabetically (with pinned sessions first) so streaming rows stay in place; `▲ NEEDS YOU`, `● UNREAD`, `RECENT`, and `SUB-AGENTS` sort newest-first (with pinned sessions first in `UNREAD` and `RECENT`). `▲ NEEDS YOU` lists approvals, questions, and unseen failures. Sessions older than 3 days stay collapsed in active folders (`m` loads or hides them). Opening a session clears unread status. A question stays open until you reply, the session moves on, or you dismiss it with `Space`.
- **Sub-agents.** Sessions another session started (with `dxh spawn`, the MCP bridge, `/sub`, or `/parallel`) sit in their own `SUB-AGENTS` section at the bottom, labelled `for <parent>`, in every grouping, and live in their parent's folder tab, so a sub-agent's worktree doesn't get a tab of its own. The section shows every working sub-agent and fills up to five rows with the newest others; the rest fold into a `▸ N more sub-agents` row (`Enter` expands/collapses). Their unread and working state don't light up badges; one that needs you still shows in `▲ NEEDS YOU`, and a search lists them where they match. Sub-agents idle for 24 hours are archived like `x` does (transcripts and worktrees stay on disk); `/subagents gc <hours>` changes the window, `/subagents gc off` turns it off.
- **Project tabs.** Filter by folder, pin favorites (`*`), and archive folders (`-` / `H`) you want to hide from the main list.
- **Session previews.** Recent rows show the last prompt. The Peek pane shows the last exchange, model, and any pending input.
- **Brief pane.** Press `B` to open a brief under the session list for the folder tab you're on (every folder from All). It has three lists: **Dropped** (things you asked for that no reply picked up; `Enter` opens the session at that message, `f` drafts a follow-up), **Doing** (what's under way and who's waiting on you), and **Done** (what sessions reported finishing in the last two days). It follows you as you switch tabs. `Esc` returns focus to the list; `B` focuses or closes it.
- **Topics.** Open the Topics tab or press `Alt+T` to group recent work across all folders by topic and status. Select a source and press `Enter` to open it. Topics updates when opened if sessions have new activity and persists across restarts (`r` rebuilds). Summaries use quick models: claude's Haiku, the others at low effort.
- **Ask Catalog.** Press `A` to open a panel alongside the session list and ask a question across projects and harnesses. Use `↑` and `↓` to select a source and `Enter` to open it.
- **Native CLI.** Press `Ctrl+O` to pop out to a session's own CLI. dxh syncs the transcript when you return.

<details>
<summary>Choose an LLM provider for Catalog and side questions</summary>

Press `c` in Topics, a Brief, or an answer, or `Ctrl+L` while typing a question, to choose Auto, a named installed harness, or a saved API endpoint. Harness requests use private one-shot calls. Press `n` to add an OpenAI-compatible API connection. In chat, `/btw connection` opens the same picker with a separate default for side questions.

Ask Catalog keeps working when you close its panel. Reopen it with `A` to read the result, then press `A` again to ask a follow-up. It uses recent questions, answers, and session sources as context.

Connections are saved in `~/.dxh/connections.json`, which you can also edit directly.

```json
[
  {"name": "Local", "base_url": "http://127.0.0.1:11434/v1", "model": "your-local-model", "reasoning_effort": "none"}
]
```

For an endpoint with authentication, paste its API key in the form. dxh saves it in its database (`~/.dxh/dxh.db`), not in `connections.json`, so it works however dxh is started. To read the key from an environment variable instead, enter `$NAME` in the form or set `"api_key_env"` in `connections.json`; a set variable wins over a saved key. `reasoning_effort` is optional and is sent as is. For a thinking model, `none` or `low` answers Catalog requests several times faster.

</details>

### Topics, Sub-agents & Scheduled Work (`dxh cron`)

Every conversation stays plain and full-width until it has topics, sub-agents, notes, or scheduled jobs—then a top-right floating box (`◈ Topics & Agents │ Notes │ Cron`) appears automatically (or a clickable badge below 110 cols). Press `→` from an empty composer to enter it, `←`/`→` (or `Tab`) to step across tabs and back to the composer, and `Enter` to jump into any sub-agent or cron session (`←`/`Esc` returns).

- **`/cron <sentence>`** (alias `/schedule`, CLI `dxh cron`, MCP `dxh_cron_*`) — asks the active agent to inspect the project read-only, propose a concrete prompt, schedule, and IANA timezone in chat, and create it once you confirm. Use **`/cron add [sentence]`** to open the form directly (with natural-language schedule & timezone pre-fill) or **`/cron run|pause|enable|rm <name>`** for direct control. Jobs **reuse one session by default** so context carries over across runs (`fresh` available per job), support 5-field cron, `@macros`, `every <dur>`, and one-shots, and keep `dxh server` alive while enabled.
- **`/topics [history [query] | add <slug> [title]]`** and **`/agents`** — manage project-wide Topics and search the FTS5 history ledger (`dxh topics`, `dxh spawn ... --topic <slug>`).
- **`/clear`** / **`/restore`** / **`/clear --fresh`** — reversibly clear the view, or start a fresh thread while migrating still-running sub-agents and their pending replies forward.
- **Web & mobile PWA (`v108`):** floating top-right pills (`◈ Topics & Agents`, `Needs you`) on phones and an inset side card on desktop (`≥ 980px`), with full Topics, Notes, and Cron management.

## Chat, Side Sub-Agents & Workflow

<p align="center">
  <img src="docs/images/chat.png" alt="dxh chat with left-margin gutter marginalia, inline side sub-agent, ambient /pixel black hole scene, and floating Notes panel" width="100%">
</p>

- **Chat view.** Follow streamed replies and tool progress inside full-turn bracket rails — identically on local and paired remote hosts (including queues, side sub-agents, notes/parked editing, inline diffs, images, and history paging). File reads and edits are grouped, with details available through `/expand` (`Ctrl+E`). On wide terminals (`≥ 150` cols), a left margin gutter shows per-turn marginalia (turn index & time, edited filenames, test/build/commit/error badges, attachments, context %, and duration). While you scroll a long turn, when it was asked stays at the top of the gutter and its elapsed time at the bottom.
- **Inline side sub-agents (`Ctrl+G` / `/sub`) & multi-harness reviews (`/review`).** Spin off a side task to `agy`, `claude`, or `codex` without distracting your main conversation; it receives your parent thread's context, runs in parallel with inline progress right in your chat, and hands off quietly when finished. Or run `/review` to spawn one read-only reviewer sub-agent per installed harness carrying your current work and git context.
- **Keep talking while claude works.** A claude session queues your new messages until its turn ends, so dxh asks claude to run long work (builds, test suites, long searches) in the background and end its turn: your next message goes straight in, and claude carries on when the work finishes. `/background off` lets it work in the foreground again. Steering or interrupting a turn on `claude`, `codex`, or `agy` preserves active sub-agents and background shells.
- **Smooth reading, full history & sticky question header.** Scrolling up pins your viewport while new output streams in (showing a clickable `↓ New content` divider) and persists your scroll spot per session. Reaching the top of a long conversation loads older history turns on demand without losing your place, backed by O(1) typing/scroll rendering and a sliding RAM window; reloading keeps earlier conversation history intact. On long replies, the turn's question pins to the top of the viewport — click it to jump back, click `[✕]` to hide it, or toggle with `/sticky`.
- **Work survives restarts.** The dxh server keeps a journal of what each agent it runs is doing. Windows come and go without touching it, and the server moves to a new version only once no work is in flight. If the server crashes or is killed, the next one picks that work back up. Sessions only waiting on you (no background work) are never woken. `dxh server stop --now` stops background work and marks the session `⏸` until the next `/reload`.
- **Notes, Parked & Side Questions.** Save composer text with `Ctrl+S` or `/note <text>`, focus the top-right floating **Notes & Parked** panel (`Ctrl+\` or `→`) to preview, edit, insert, or quick-delete notes (with a floating confirmation popover). Use `/btw` for an ephemeral frameless side question, `/brief` for an in-chat catch-up summary, and `/park` to shelf a thread into a Markdown brief.
- **One harness per session & smart `/fork` anywhere.** Each session stays on one harness (`agy`, `codex`, or `claude`), while empty 0-turn sessions switch harness in-place without forking. Local `/fork` (or `f`) uses a smart worktree default: sharing the current folder when clean (keeping full native history on the same harness via `claude --fork-session`, `codex thread/fork`, or `agy session/fork`) and creating an isolated git worktree at `~/.dxh/worktrees/<repo>-<id>/<name>` on branch `dxh/fork-<name>` when local changes exist (confirming before forking unless `-w` or `--shared` is passed). Pass another harness (`/fork codex`) to continue with a rich multi-line handoff plus the full transcript path. `/fork @mini` does the same on another machine over on-demand WSS bridges (when peers share a workspace or `--peer-hub` relay, or via direct `/peer share` / `/peer add`). When the peer has its own clone matching root commit and origin URL, the fork attaches to it and fetches only what's missing; otherwise it uses an isolated bare mirror under `~/.dxh/repos/` (shown in the `⑂ Remote` tab). `/fork gc [--force]` cleans up old fork worktrees and branches. See [docs/fork-and-peers.md](docs/fork-and-peers.md).
- **Local commands, `/term`, copy & Git.** Run shell commands in the session folder with `!git status` or `!go test ./...` on a real terminal (prompts, passwords, and `y/n` work inline; `Esc` returns to chat while it runs), open a persistent full-screen shell for the session with `/term` (`Ctrl+]` returns to chat), review diffs with `/diff`, and copy shell output with `/copy !`. Click `⧉` on any reply header (or `/copy`) to copy clean Markdown, or plain-drag over chat text to select and auto-copy with wrapped lines joined cleanly.
- **Session images.** When an assistant links a PNG, JPEG, or GIF from the project or a private temporary directory, dxh saves a copy with the session. Open the link in the paired PWA to zoom or download it. In the TUI, click it or press `F6` to browse images, including over SSH. `O` opens the original locally, or uses `kitten icat` over SSH when available. `S` saves it to Downloads on the machine running the TUI. Images up to 1,500 KiB and 16 megapixels are retained.
- **Context & everyday controls.** `/clear` starts a blank conversation with the same settings; `/compact` summarizes into a fresh thread; `/grep` searches chat; `Ctrl+V` pastes screenshots; `/usage` shows 5h/weekly limits; `/model`, `/permission`, `/skills`, and `/theme` adjust session settings live.
- **Updates.** dxh checks GitHub Releases roughly hourly and installs/reloads when idle (`/update` checks manually). It also checks `codex` and `claude` versions and offers `/update codex|claude` (filling in the matching `!npm` / `!brew` command for you to confirm with Enter). When sessions are mid-turn, `/reload` and `/update` ask first (`y` now / `w` once they finish / `n` cancel).
- **Unified spinner & icon gallery (`/spinner` / `/icon`).** Choose from 8 built-in 2-column animated packs (`braille`, `pixel`, `pulse`, `equalizer`, `orbit`, `dna`, `spark`, `classic`)—or drop custom JSON packs into `~/.dxh/spinners/*.json` to load dynamically at runtime. Every status icon (running, unread, idle, blocked, error, paused) across Catalog, Chat, sub-agents, and Cron follows the active pack cleanly.
- **Ambient pixel art (`/pixel`).** Real-time 20 fps pixel art, in solid blocks and fine dots, drawn into the empty space around the chat — never over text — throttled by your typing, with `Enter` firing scene events. The 20 scenes: `blackhole` (ray-traced, with a companion red giant, gas stream, lensed galaxy and passing comets), `embers` (a campfire with a visiting cat), `icefish` (an Arctic igloo, a fisher and a husky), `pond`, `shore` (a bioluminescent surf), `aurora`, `rain`, `fireflies`, `snow`, `vending` (a red vending machine at night in rain, snow or cherry blossom, one weather per day, with a cat that now and then jumps up on it), `train` (a local train in the snow, mountains falling slowly back into the distance, driven faster by typing), `steam` (the same line with an old coal-fired steam locomotive), `abyss` (deep-sea jellyfish), `jupiter` (the turning planet with its Red Spot and moons; `Enter` drops a comet), `chickens` (hens and a rooster in a fenced yard; `Enter` throws them a handful of corn), `sheep` (grazing on a hillside; `Enter` whistles for the dog, which gathers them), `sparrows` (on a long wire; `Enter` claps and they burst off, circle and land again), `ducks` (with ducklings in line behind their mother; `Enter` throws them oats), `claw` (a claw machine with new toys each day and a cat watching; `Enter` plays it, and now and then wins), and `diner` (a corner diner late at night, after Hopper's *Nighthawks*; `Enter` has a coffee poured). `/pixel <scene>` previews live as you browse; `/pixel mono`, `/pixel trivia`, and `/pixel off` customize display. `make pixel-web DEST=<dir>` exports a standalone WebAssembly browser gallery.

## Remote Control from Your Phone or iPad

Run `/remote` (or `/remote dxh.example.com` to configure a relay and open the QR in one step, or press `R` in Catalog). Install the **PWA** from [DXH on GitHub Pages](https://dexianta.github.io/dxh/) on iPhone, iPad, or Android (`Share → Add to Home Screen` / `Install app`) for fullscreen access across all your computers:

- **Host catalog & grouped search.** With multiple paired hosts, the phone drawer opens to **Hosts** showing live online/offline status on each host card, with a switch for whether your other computers can reach it. Pick a host to browse its folders (tap one to open its sessions in place; each says what needs you, is new or is running), search across the whole host with results grouped into **Folders** first and **Sessions** second, or start a session there. **All hosts** opens the combined inbox. Use **‹ Hosts** to switch, or **Hosts** in the drawer for pairing and connection settings. A single host opens directly to sessions.
- **File transfers.** Choose **+**, drop files into chat, or paste them into the composer. Attach up to four files per prompt. Documents such as PDFs upload on send to `~/.dxh/remote-uploads` on the host. The agent receives their paths. Photos still use the compressed image flow. To download an original file, open a link in chat or choose **⋯ → Browse files** in the session and select **Download**. Document uploads and file downloads support up to 32 MiB per file.
- **Localhost web UI preview (`/preview`).** Open local dev servers (`localhost:5173`, `127.0.0.1:3000`, etc.) right on your phone with full HTTP, SSE, cookies, and WebSocket HMR support. Auto-detects `localhost:<port>` links in chat as clickable **`🌐 Preview :<port>`** chips, or browse listening host ports via **`⋯ → Preview localhost`** / `/preview`. Works over **Tailscale direct TLS** (zero DNS setup, isolated ephemeral TLS port per preview) or over `dxh relay` / `dxh gateway` on 4G/5G via `--preview-domain preview.example.com` (wildcard `*.preview.example.com` routed over the host’s existing WebSocket with single-use ticket → host-only `HttpOnly` cookie auth and loopback-only SSRF protection).
- **Repo file reader, syntax highlighting & interactive HTML previews.** Tap the folder pill in the PWA topbar, click any `file://` or relative file link (with `#L10-L40` line highlight & scroll), or type `@` in the composer for instant `@file` quick-peek. Browse an expandable folder tree + fuzzy filter (left rail on desktop/tablet, slide-over drawer on phone), read code with zero-dependency syntax highlighting (Python docstrings/comments/code, Go, JS/TS, JSON, HTML/CSS, Bash), expand into edge-to-edge full-screen reading mode, follow relative links across rendered Markdown chapters with Back history, and opt in to sandboxed **`Run scripts`** previews for interactive HTML visualizations (`sandbox="allow-scripts"` inside an opaque-origin launcher).
- **Live voice dictation with waveform.** Tap the microphone in the composer, speak with a real-time WhatsApp-style loudness waveform (accent color on speech, red on clipping, Screen Wake Lock active while recording, safe chunked capture), and tap **■ Stop** to transcribe privately on your connected Mac via local `whisper.cpp`.
- **Full mobile workflow.** Clean Markdown replies, scrollable GFM tables, tap-to-copy syntax-colored file links, an expandable running bar to inspect active sub-agents, background tasks, and steps, dismissible sticky question bar, `/` slash command palette + `?` quick help sheet, queued `Send now`, Notes & Parked sheet, scroll-up pinning, photo attachments with draft previews, six themes (`/theme`, [preview](docs/images/mobile-themes.png)), in-app high-res QR scanner (`/scan`, offline `jsQR` + photo fallback), PWA version badge, and **`Reload app`** in the top-right `⋯` menu.

<p align="center">
  <img src="docs/images/remote-mobile.png" alt="Mobile PWA views showing live chat with one-tap approvals, expandable sub-agent dock with live voice waveform, and multi-host drawer with long-press triage" width="100%">
</p>

The phone link grants access to your dxh host and survives `/reload`, `/update`, and restarts — if remote control was on, dxh reconnects with the same link and notifies you when a phone connects. Press `r` in the remote panel (or `/remote rotate`) to replace the link, or run `/remote off` to revoke it.

### Install DXH from GitHub Pages

1. Open [DXH on GitHub Pages](https://dexianta.github.io/dxh/) in Chrome on Android or Safari on iPhone/iPad. Choose **Install DXH** or **Share → Add to Home Screen**.
2. Launch **dxh** from your home screen. Run `/remote` (or `/remote <relay-host>`) on your computer.
3. Tap **Scan QR code** inside DXH, or paste the full HTTPS phone link. A workspace QR pairs all enrolled computers; a single-host QR pairs just that computer.

GitHub Pages serves the static app; your phone saves pairings locally and connects directly to the relay from the QR code (or directly over Tailscale TLS when reachable). `dxh relay` relays act as API/WebSocket relays only and do not serve the PWA. Treat phone links like passwords and only scan codes from your own DXH. For an isolated browser origin, self-host the release [PWA bundle](#self-hosted-relay--workspaces) on your own domain.

### Dictate a message on your phone

Open an online session in the HTTPS app, tap the microphone, and speak. Watch the live sound wave to check levels, then tap **Stop** to send the clip to the computer shown next to the timer. DXH adds the transcript to your current draft so you can edit and tap **Send** (or **×** to cancel). At one minute recording pauses and waits for confirmation.

Set up each computer you want to use for dictation (the relay needs no speech software):

1. Install FFmpeg and [whisper.cpp](https://github.com/ggml-org/whisper.cpp) on the host (`brew install ffmpeg whisper-cpp` on macOS). Both `ffmpeg` and `whisper-cli` must be on DXH's `PATH`.
2. Save a multilingual [whisper.cpp model](https://huggingface.co/ggerganov/whisper.cpp/tree/main) such as `ggml-large-v3-turbo.bin` as `~/.dxh/models/whisper.bin` (or set `DXH_WHISPER_MODEL` to its absolute path).
3. Restart DXH if you changed the host environment, then reconnect the phone.

Clips (up to 1 MiB) travel over DXH's E2E-encrypted relay channel or direct Tailscale TLS. The host transcribes in memory with local tools — no recording files written and no cloud speech service called.

### Multi-User Gateway (`dxh gateway`)

For team or multi-user deployments where each user has their own isolated OS account and `dxh server`, run `dxh gateway serve` (or pass `--gateway-config` / `DXH_GATEWAY_CONFIG` to an existing `dxh relay` service—see [docs/gateway.example.json](docs/gateway.example.json)):

- **Passwordless account portal:** supports **Resend** email login (sending both a prefetch-safe magic link and a 6-digit verification code for installed iOS/Android PWAs) and **Google OAuth2 / OIDC** (PKCE + RS256 JWKS verification). Users can register/sign in before a server is linked (`--registration open|domain|invite`, `--allow-domains`) and land on a **Waiting for a server** screen with zero machine access until an administrator hooks up their host.
- **Per-host enrollment & live revocation:** run `dxh gateway host token <email> --name <label>` to mint a single-use join token (`dxgj_…`), then run `dxh gateway join <gateway-url> --token <tok>` under that OS user's account (`DXH_SERVER_IDLE=0 dxh server`). All secrets and tokens are stored SHA-256 hashed in SQLite; disabling a user or revoking a host/session terminates active WebSockets immediately.
- **One common PWA or standalone portal:** users can sign into one or more gateways dynamically right inside the standard [GitHub Pages PWA](https://dexianta.github.io/dxh/) (`Sign in to gateway` or `#gateway=https://dxh.example.com`) alongside their personal machines, or visit the gateway's own HTTPS origin directly for a standalone cookie-authenticated portal.

```bash
# Validate config offline, then serve (keep RESEND_API_KEY / GOOGLE_CLIENT_SECRET in env)
dxh gateway serve --config /etc/dxh/gateway.json --check
dxh gateway serve --config /etc/dxh/gateway.json

# Manage users and enroll an OS user's dxh server
dxh gateway user list
dxh gateway host token alice@example.com --name alice-box
# (as OS user alice)
dxh gateway join https://dxh.example.com --token dxgj_...
```

### Self-hosted relay & workspaces

Run `dxh relay` behind a stable HTTPS endpoint (such as a named Cloudflare tunnel or `tailscale funnel --bg 8787`). `dxh relay` runs as an API/WebSocket relay only — phones load the PWA from [GitHub Pages](https://dexianta.github.io/dxh/).

```bash
# Simple isolated relay (each machine protected by its own QR; per-IP caps & rate limits active)
dxh relay \
  --listen 127.0.0.1:8787 \
  --public-url https://dxh.example.com \
  --open-relay
```

(Before 0.3.0 this was `dxh server`, which still runs the relay when given relay flags, with a warning. `dxh server` itself is now the local [session server](#windows-and-the-dxh-server).)

Then connect any computer in one step:

```text
/remote https://dxh.example.com
```

#### Link your computers by scanning them

Computers you scan with the same phone app can open each other’s sessions. To allow this, add `--device-file` to an open relay. Use a private, persistent path writable by a single relay process.

```bash
dxh relay --listen 127.0.0.1:8787 --public-url https://dxh.example.com \
  --open-relay --device-file ./devices.json
```

1. Connect each computer to the same HTTPS relay with `/remote https://dxh.example.com`. Use the updated relay, desktop and PWA together.
2. Scan each host’s QR in the same phone app. Each one is linked with the computers you scanned before (tap **Undo** in the note, or turn off **Reachable from my other computers** on its card in **Hosts**, to keep it to itself; that choice sticks if you scan it again). Computers paired before this was automatic are not linked silently: **Hosts** asks about them once.
3. Open **Sessions** on the phone or **Catalog** in the TUI and choose a host. Open a session from its folder, or choose **All hosts** for the combined inbox. In the TUI, use **↑/↓** to choose a host and **→** or **Enter** to open it; in the Catalog, **Esc** or **M** goes back to Hosts. The phone can go offline after enrollment.
4. Turn off **Reachable from my other computers** on a host’s card to end peer access, including for an offline host; the phone stays paired with it. Forgetting a host (✕) unlinks it too. A linked computer this phone isn’t paired with is listed as *Not paired on this phone*, with **Unlink**. A computer linked from another phone is managed there, or freed with `/remote off` on the computer itself.

Linked computers can open and control each other’s sessions, so only scan computers you trust, or turn the switch off for the rest. The relay authenticates membership, sends roster updates within that workspace and carries peer traffic on demand. Use a trusted relay. No direct listener or VPN is required.

Each PWA installation keeps a management key per relay in browser storage. Clearing that storage loses management access. Each computer keeps its own credential. The relay file stores credential digests, tunnel IDs, names and workspace revisions. The relay supports up to 32 computers per phone workspace and 4,096 enrolled computers in total. Phone workspaces are separate from workspaces provisioned with `--workspace-file`. The `--isolate-hosts` flag disables peer access and cannot be combined with `--device-file`.

<details>
<summary>Host codes, multi-Mac workspaces, peer hub, and self-hosting the PWA bundle</summary>

- **Admission code (`--host-token`):** Pass `--host-token auto` (or `DXH_SERVER_HOST_TOKEN`) to require a shared admission code (`/remote https://dxh.example.com:your-code`). Hosts are **isolated by default**; pass `--peer-hub` to allow hosts sharing that `--host-token` to auto-discover each other for `/fork @<peer>` and `/peer` (or `--isolate-hosts` to disable peer hub for all hosts including workspaces).
- **Multi-Mac personal workspace (`--workspace-file`):** Use one entry per person so one workspace QR pairs all of a user's computers:
  ```bash
  dxh relay --workspace-file ./workspaces --new-workspace
  dxh relay --workspace-file ./workspaces --public-url https://dxh.example.com --listen 127.0.0.1:8787
  ```
  On each of your computers, run `/remote https://dxh.example.com#dxw1_YOUR_KEY`, then scan the workspace QR once on your phone. (`/remote single` copies a link to just the current machine; `/remote rotate` rotates it.)
- **Local network or Tailscale:** With no relay configured (`/remote local` or `/remote clear`), `/remote` starts a local relay on your Tailscale or LAN address. Local mode is plain HTTP; use Tailscale or an HTTPS relay on untrusted networks (plain `http://` relays on non-Tailscale hosts require adding `insecure` or `DXH_REMOTE_ALLOW_INSECURE=1`).
- **Self-hosting the PWA files:** Download [dxh-pwa.zip](https://github.com/dexianta/dxh/releases/latest/download/dxh-pwa.zip) and verify it against [checksums.txt](https://github.com/dexianta/dxh/releases/latest/download/checksums.txt). Serve the static files at your HTTPS root, serve `index.html` for `/r/*`, and proxy `/api/*`, `/ws/*`, and `/healthz` to `dxh relay`.

</details>

## Cross-Harness Delegation (CLI & MCP)

While dxh is running, agents can use these commands to find sessions, exchange messages, and start work on another harness over the local Unix socket bridge (`~/.dxh/bridge.sock`).

```bash
dxh sessions --json                               # List live sessions
dxh read reviewer --limit 20                      # Read the reviewer session
dxh send reviewer "Review this diff"              # Message another session and wait for its reply
dxh spawn codex "Write tests for this fix" --wait # Start a parallel Codex session and wait for its reply
dxh mcp                                           # Access the bridge over MCP stdio
```

When a session (rather than you) calls the bridge, dxh recognises it by a per-session `DXH_TASK_TOKEN` and the caller's process tree, so its messages carry its real name and ID and a session in `ask` mode spawns `ask`-mode children. Target agents are told whether the sender is waiting synchronously (reply directly, waiting through queued turns and active background tasks) or messaging asynchronously (`dxh send <id> "..." --no-wait`); if an async target finishes without messaging back — or a `--wait` call times out — dxh automatically delivers its final reply once as `[Reply from <agent>]` without ping-pong loops. The sender also hears when a request doesn't finish (failed, cancelled, closed, crashed, removed from the queue), with whatever was written so far, and is told once when the target is stuck waiting on you. Open requests and replies survive a dxh restart; after a deliberate stop they wait in the session's queue for you. Requests that can't be tied to a session are treated as you; the socket is `0600` (same-user only).

Install the bundled skill to make these commands available in your agents' instructions:

```bash
dxh skill install
```

## Shortcuts & Commands

<details open>
<summary><strong>Essential Keyboard Shortcuts</strong></summary>

| Context | Shortcut | Action |
| :--- | :--- | :--- |
| **Hosts** | `↑`/`↓` or `j`/`k`, `→` / `Enter` | Choose and open a host (or **All hosts**) |
| | `a` / `s` / `u` / `x` / `r` | Add invite / share 10m invite / update host / remove direct peer / refresh |
| **Catalog** | `↑`/`↓` or `j`/`k`, `Enter` | Navigate and open a session |
| | `M` / `Esc` | Open Hosts page / clear search or filter, then return to Hosts (or chat) |
| | `Tab` / `Shift+Tab` | Next / previous folder tab |
| | `←` / `t` | Focus the folder bar (type to fuzzy-filter, `*` to pin, `-` to archive) |
| | `0`–`3` / `g` / `v` / `/` | Filter harness / cycle grouping / toggle Peek / search sessions (`Enter` opens, `Esc` clears) |
| | `B` / `A` / `Alt+T` | Toggle Brief pane / Ask Catalog / Topics view |
| | `n` / `f` / `r` / `p` / `x` / `R` | New session / fork / rename / auto-ask / kill & archive / remote control |
| | `Space` / `*` / `m` / `Alt+P` / `u` | Mark seen / pin / load or hide >3d sessions / Parked & Notes / usage limits |
| | `?` / `L` | Keys for this screen (`Tab` switches to messages) / message log |
| **Chat** | `Esc` or `←` (empty) | Dismiss shell/`/btw`/`/brief` card or return to Catalog (`Ctrl+P` also jumps to Catalog) |
| | `Ctrl+\` or `→` (empty) | Toggle / focus top-right floating box (`←`/`→` or `Tab` switches tabs, `←` returns to composer) |
| | `Ctrl+G` | Spin off a side sub-agent (`/sub`) without distracting the main thread |
| | `Alt+↑`/`Alt+↓` or `Alt+1..9` | Switch directly between sessions |
| | `Alt+A` / `Ctrl+]` | Jump to next session needing attention (or return from `/term`) |
| | `Enter` (empty) / `Alt+S` | Interrupt turn & send queued message (press again to force-restart) |
| | `Ctrl+S` | Save composer text as a note or open Notes when the composer is empty |
| | `Alt+Enter` / `Ctrl+J` | Insert newline in composer |
| | `F6` | Browse image attachments in the current conversation, including on a paired host |
| | `Ctrl+V` / `Ctrl+X` | Paste clipboard screenshot / clear attachments or remove a queued prompt |
| | `Ctrl+O` | Pop out to native `agy` / `claude` / `codex` CLI (auto-syncs on return) |
| | `Ctrl+Y` / `Ctrl+T` / `Ctrl+E` / `Ctrl+R` | Toggle `auto`/`ask` permissions / full thinking / expand tools / reload this chat's history (`/reload` restarts dxh) |
| | `?` (empty) | Keys for Chat (scrollable) |
| | `Ctrl+C` / `Ctrl+Q` | Cancel running turn (press again to force-stop); press twice within 2s when idle to quit |

</details>

<details>
<summary><strong>Slash Commands & Local Shell Escape</strong></summary>

Type `/` at the start of the composer to see available commands.

- `!<cmd>` — run a command in the session folder on a real terminal. Its output streams into a card below the input, which takes your keys while it runs, so password prompts, `y/n` questions and `read` work; `Ctrl+C` interrupts it. `Esc` hands the keys back to the chat while it keeps running (`!` + `Enter` or a click goes back to it); `Esc` again stops it. Use `/copy !` to copy its output.
- `/term` — a full-screen shell for this session, in its folder. `Ctrl+]` takes you back to the chat while it keeps running (a `▸ terminal` row shows below the input); `/term` returns to it with its screen as you left it. It ends when you exit it or kill the session.
- `/remote [<host>[:code]|off|rotate|copy|local|clear]` — connect to a relay and open the live QR panel in one step, rotate/revoke phone links, or switch back to local mode
- `/sub [agy|codex|claude] <prompt>` — spin off an inline side sub-agent (`Ctrl+G`; alias `/side`) with parent context without distracting the main thread
- `/review [agy|codex|claude...] [focus]` — spawn one read-only reviewer sub-agent per installed harness carrying this session's context and git diff
- `/supervise [instruction]` / `/supervise off` — pick an agent and model that checks this session's work after each turn, fixing small things itself or sending it back, until it's done or needs you (terminal and PWA)
- `/btw <question>` / `/brief [focus]` — ask an ephemeral side question or get an in-chat catch-up summary without adding to chat history
- `/park [topic]` / `/note [text]` — shelf thread summaries as Markdown briefs or save quick folder notes
- `/new` / `/parallel` — create sessions or spawn parallel children (with optional git worktrees)
- `/fork [@peer [--isolated]] [agy|codex|claude] [-w|--worktree|--shared] [--auto|--ask] [--no-context] [prompt]` / `/fork pull @peer <id>` / `/fork gc` — smart local fork (shares folder when clean, isolated worktree when dirty, confirms unless `-w`/`--shared` is given; same-harness shared forks use native session forking; empty sessions switch harness in-place), remote fork to a peer, pull remote work back, or clean up old fork worktrees
- `/peer [view <name>|list|listen [addr|off]|share|add <uri>|ping [name]|tasks <name>|update <name>|remove <name>]` — pair, inspect, stream, update, and manage peer hosts (also available inline on the Hosts page via `M`)
- `/clear [--fresh]` / `/restore` — reversibly hide the view, or start a fresh thread migrating active sub-agents and pending replies forward
- `/model` / `/permission` / `/usage` / `/skills` / `/theme` — model & effort, permissions & safety guard, 5h/weekly limits, skills browser, or live color themes
- `/diff` / `/compact` / `/copy [code|N|!]` / `/grep` / `/notify` — git diffs, context compaction, clipboard copy, chat search, and desktop alerts
- `/log` — recent toasts and errors (`L` in Catalog)
- `/subagents gc [<hours>|off]` — archive sub-agents idle longer than this (24 hours by default; `off` keeps them)
- `/background [on|off]` — ask claude to run long work in the background so you can keep talking (on by default)
- `/sticky [on|off]` — show or hide the pinned question header while scrolling long replies
- `/topics [history [query]|add <slug> [title]]` / `/agents` — open Topics & Agents, add a topic, or search project history
- `/preview [port[/path]|stop <port>]` — preview a host `localhost:<port>` dev server on your phone (PWA; works over Tailscale direct TLS or `--preview-domain`)
- `/cron [<prompt>|add [prompt]|run|pause|enable|rm <name>]` — ask the agent to inspect & propose a scheduled job, open the form directly (`add`), or manage jobs (alias `/schedule`, CLI `dxh cron`, MCP `dxh_cron_*`; reuses one session by default)
- `/spinner [<name>|reload]` — live-animated picker for 8 built-in 2-column icon packs and custom `~/.dxh/spinners/*.json` runtime packs (alias `/icon`)
- `/pixel [<scene>|color|mono|trivia|on|off]` — ambient pixel art in the blank space around the chat, driven by your typing
- `/tips [on|off]` — show or hide the `✦` tip card in Chat
- `/update [check|vX.Y.Z|force|reload|codex|claude]` / `/reload` — self-update from GitHub Releases and reload `dxh` in-place (or fill the `!` update command for `codex`/`claude`), preserving and resuming work in progress

</details>

<details>
<summary><strong>tmux Status Bar & Architecture</strong></summary>

### tmux Integration

Add live attention badges (`▲1 ●2`) to your tmux status bar:

```tmux
set -g status-right '#(dxh tmux-status) | %H:%M'
```

### Architecture & Development

- `cmd/dxh` — CLI entrypoint, window bootstrap, `dxh server` (start, idle exit, status/stop/restart, upgrades), `dxh relay`, `dxh gateway`, `dxh cron`, bridge CLI, skill & self-update commands
- `internal/cron` — pure-Go 5-field cron, macro, interval, and one-shot schedule parser & human-readable formatter
- `internal/gateway` — SQLite-backed multi-user login portal (Resend email OTP/magic links, Google OIDC + PKCE/JWKS), host enrollment, CORS/Bearer + cookie auth, and live-revocation WebSocket broker
- `internal/backend` — the window-to-server & `/api/peer/window` protocol over Unix sockets and remote peer WebSockets: generated client, non-blocking SWR read cache, reconnect, controls
- `internal/host` — the server's side: one database, manager, bridge, peer-scoped remote backends, and phone link behind per-window connections
- `internal/core` — normalized domain models (`Task`, `Run`, `Event`, `InputRequest`, `ParkedItem`)
- `internal/adapter` — subprocess JSON-RPC / streaming adapters for `agy` (ACP), `codex` (app-server), and `claude` (`stream-json`)
- `internal/discover` — local session discovery, transcript hydration, live peek, usage & skill scanning
- `internal/manager` — task supervisor, event bus, turn/queue recovery, in-flight work journal & resume after reload/crash, side sub-agents, hybrid agent-to-agent routing, handoff, worktrees, and pub-sub
- `internal/remote` — stateless WebSocket relay server, outbound host agent, terminal QR renderer, and mobile Web UI
- `internal/pixel` — real-time 20 fps ambient scenes, in half-block pixels or color braille (shared with the WebAssembly browser gallery)
- `internal/bridge` — local Unix socket HTTP bridge & MCP stdio server
- `internal/store` — pure-Go SQLite persistence (`~/.dxh/dxh.db`, WAL mode)
- `internal/tui` — Bubble Tea + Lip Gloss multi-host Catalog, Chat, floating panels, interactive `!cmd` shell & `/term`, and inline drawers

```bash
make vet    # go vet ./...
make test   # go test -race -count=1 ./...
make build  # build ./dxh
```

</details>

---

## License

MIT
