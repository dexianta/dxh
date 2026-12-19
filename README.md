# <img src="internal/remote/web/icons/icon-180.png" width="36" height="36" alt=""> DXH

dxh is a terminal interface for [Antigravity](https://antigravity.google), [Claude Code](https://docs.anthropic.com/en/docs/claude-code), and [Codex](https://github.com/openai/codex). It runs on macOS and Linux with the agent CLIs you already use.

[![CI](https://github.com/dexianta/dxh/actions/workflows/ci.yml/badge.svg)](https://github.com/dexianta/dxh/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/dexianta/dxh)](https://github.com/dexianta/dxh/releases/latest)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

- **One session catalog.** Find existing sessions across projects, see what is running or waiting for you, and preview the latest exchange.
- **Switch or delegate across harnesses.** Carry context to another agent or start a parallel session, with an optional Git worktree. Agents can coordinate through the CLI or MCP.
- **Remote control from your phone or iPad.** Install the mobile PWA, scan a QR code right inside the app, and follow sessions, send prompts, or answer approvals from anywhere.
- **Work survives restarts.** `/reload`, self-updates, and even crashes pause what your agents were doing — running turns, background agents, and shells — and dxh picks it back up by itself.

[Install](#install) · [Catalog](#unified-session-catalog) · [Chat](#chat-and-workflow) · [Phone remote control](#remote-control-from-your-phone) · [CLI and MCP](#cross-harness-delegation-cli--mcp) · [Shortcuts](#shortcuts--commands)

## Install

```bash
curl -fsSL https://raw.githubusercontent.com/dexianta/dxh/main/install.sh | sh
```

The installer selects the build for your system, verifies its SHA-256 checksum, and installs it at `~/.local/bin/dxh`.

With at least one of `agy`, `claude`, or `codex` on your `PATH`, run `dxh` to open the Catalog. Use `/update` in the TUI or `dxh update` in the shell to upgrade.

If a harness misbehaves (the Catalog never finishes scanning it, or its models won't load), run `dxh doctor`. For agy, codex and claude it shows the version, how it was installed (npm, Homebrew or a binary) with the matching update command, and whether dxh's background calls to it answer and how fast.

<details>
<summary>Pin a version, custom directory, or build from source</summary>

```bash
# Pin a release or choose an install directory
curl -fsSL https://raw.githubusercontent.com/dexianta/dxh/main/install.sh | sh -s -- --version v0.2.18 --dir /usr/local/bin

# Or build from source (Go 1.25+)
git clone https://github.com/dexianta/dxh.git && cd dxh
make install
```

</details>

## Unified Session Catalog

<p align="center">
  <img src="docs/images/catalog.png" alt="Session Catalog with project tabs and a preview of the selected session" width="100%">
</p>

- **Inbox groups.** `WORKING` sorts alphabetically (with pinned sessions first) so streaming rows stay in place; `▲ NEEDS YOU`, `● UNREAD`, and `RECENT` sort by recency (with pinned sessions first). `▲ NEEDS YOU` lists approvals, questions, and unseen failures. Opening a session clears unread status. A question stays open until you reply, the session moves on, or you dismiss it with `Space`.
- **Sub-agents.** Sessions another session started (with `dxh spawn`, the MCP bridge or `/parallel`) sit in their own `SUB-AGENTS` section at the bottom, labelled `for <parent>`, in every grouping, and live in their parent's folder tab, so a sub-agent's worktree doesn't get a tab of its own. The section shows every working sub-agent and fills up to five rows with the newest others; the rest fold into a `▸ N more sub-agents` row: Enter on it lists them all, and Enter on `▾ Show fewer` folds them again. Their unread and working state don't light up badges. One that needs you still shows in `▲ NEEDS YOU`, and a search lists them where they match. A sub-agent idle for 24 hours (no message and no update) is killed & archived like `x` does, with a quiet toast; one that's working, needs you, is pinned, is open, or has a sub-agent of its own still active stays. Transcripts and worktrees stay on disk. `/subagents gc <hours>` changes the window, `/subagents gc off` turns it off.
- **Project tabs.** Filter by folder, pin favorites, and archive folders you want to hide from the main list.
- **Session previews.** Recent rows show the last prompt. The Peek pane shows the last exchange, model, and any pending input.
- **Brief pane.** Press `B` to open a brief under the session list for the folder tab you're on (every folder from All). It has three lists: **Dropped**, things you asked for that no reply picked up, with your own words; Enter opens the session at that message, and `f` opens it with a follow-up drafted in the composer, asking the agent to check it with a sub-agent (nothing is sent until you press Enter); **Doing**, what's under way and who's waiting on you; and **Done**, what sessions reported finishing in the last two days. It follows you as you switch tabs. `Esc` returns focus to the list. `B` focuses a visible brief or closes it when it's focused.
- **Topics.** Open the Topics tab or press `Alt+T` to group recent work across all folders by topic and status. Select a source and press `Enter` to open it. Topics updates when opened if sessions have new activity and persists across restarts. Press `r` to rebuild. A session's preview lists its topics, and the chat footer names its topic when there's room. Summaries use quick models: claude's Haiku, the others at low effort.
- **Ask Catalog.** Press `A` to open a panel alongside the session list and ask a question across projects and harnesses. Use `↑` and `↓` to select a source and `Enter` to open it. dxh searches session metadata and available transcript excerpts.
- **Native CLI.** Press `Ctrl+O` to open a session in its own CLI. dxh syncs the transcript when you return.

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

## Chat and workflow

<p align="center">
  <img src="docs/images/chat.png" alt="dxh chat with grouped tool output and the floating session panel" width="100%">
</p>

- **Chat view.** Follow streamed replies and tool progress inside full-turn bracket rails. File reads and edits are grouped, with details available through `/expand`. On wide terminals (`≥ 150` cols), a left margin gutter shows per-turn marginalia (turn index & time, edited filenames, test/build/commit/error badges, harness switches, context %, and duration). While you scroll a long turn, when it was asked stays at the top of the gutter and its elapsed time at the bottom.
- **Keep talking while claude works.** A claude session queues your new messages until its turn ends, so dxh asks claude to run long work (builds, test suites, long searches) in the background and end its turn: your next message goes straight in, and claude carries on when the work finishes. `/background off` lets it work in the foreground again. Sessions another agent spawned aren't asked, since that agent is waiting on their answer; codex takes new messages mid-turn anyway.
- **Smooth reading & sticky question header.** Scrolling up pins your viewport while new output streams in (showing a clickable `↓ New content` divider) and persists your scroll spot per session. Reaching the top of a long conversation loads older history turns on demand without losing your place. On long replies, the turn's question pins to the top of the viewport — click it to jump back, click `[✕]` to hide it, or toggle with `/sticky`.
- **Background work.** See when subagents and shell tasks are active. Send a follow-up when the main agent is ready, even if a subagent is still running, and steer or interrupt a turn without cancelling active subagents or background shells.
- **Work survives restarts.** dxh keeps a journal of what each agent it runs is doing. `/reload` and self-updates pause running turns, background agents, and shells, then resume them once dxh is back. If dxh crashes or its terminal closes, the next start picks that work back up. Sessions only waiting on you (no background work) are never woken. A deliberate quit stops background work and marks the session `⏸` until the next `/reload`.
- **Notes.** Save composer text with `Ctrl+S` or write a thought with `/note <text>`. Open Notes to preview, edit, or insert any note into the composer. Inserting a note keeps the saved copy.
- **Side questions and parked discussions.** Use `/btw` to ask a side question without adding it to the conversation. Use `/park` for a discussion you want to pick up later.
- **Fork a session, here or on another machine.** `/fork` (or `f`) branches the session into a new, independent one in its own git worktree at `~/.dxh/worktrees/<repo>-<id>/<name>` on branch `dxh/fork-<name>`, carrying the conversation and your uncommitted work; nothing is created inside your project folder and your checkout is never touched. If `<name>` or its branch already exists, both get the same suffix (`-2`, `-3`, …). `/fork @mini` does the same on another machine: hosts connected to the same `--host-token` `dxh server` automatically discover each other and tunnel `/fork`, `/fork pull`, and `/peer` over on-demand WSS bridges with no open ports (direct `/peer share` / `/peer add` remains available as a fallback when not running a relay). When the peer has its own clone matching both root commit and origin URL (most recently used first), the fork attaches to that clone while still placing the worktree outside it under `~/.dxh/worktrees/`; if the clone is behind, the peer first runs `git fetch --no-tags --no-write-fetch-head` from its matching remote so only unpushed commits and work in progress travel. A clone matching only by root commit (different origin) is offered in the modal but never chosen silently — without an origin match, the fork attaches to an isolated bare mirror under `~/.dxh/repos/` (shown in the `⑂ Remote` tab); `--isolated` asks for that explicitly. Forks attached to a project clone stay under that project's Catalog tab on both machines, and `/fork gc [--force]` cleans up both new and legacy worktree locations along with their `dxh/fork-*` branches. See [docs/fork-and-peers.md](docs/fork-and-peers.md).
- **Local commands and Git.** Run commands in the session folder with `!git status` or `!go test ./...`. Use `/diff` to review changes and `/copy !` to copy shell output.
- **Copy a reply.** Click the `⧉` on a reply's header line to copy the reply as it was written: no line breaks where the screen wrapped it, no indentation, Markdown intact. `/copy` copies the last reply.
- **Select to copy.** Drag over chat text (a plain drag, no modifier key) and dxh highlights it and copies it when you let go: the text as you see it, without the scene, gutter, rail, code or quote bars, with lines the screen wrapped joined back up. A click still opens links and `⧉` when you let go. Option/Shift-drag is still your terminal's own selection.
- **Context controls.** Use `/clear` to start a blank conversation with the same settings while keeping the previous session in Catalog. Use `/compact` to start a fresh thread with a summary.
- **Everyday controls.** Search with `/find`, paste a screenshot with `Ctrl+V`, check usage with `/usage`, or change models, permissions, and themes from the command menu.
- **Updates.** dxh checks GitHub Releases about once an hour and installs and reloads when idle. Use `/update` to check and install manually. A minute or two after start it also checks codex and claude against their newest releases (npm or Homebrew, whichever installed them; claude updates itself, so it's only mentioned after two days behind). Anything out of date shows as a dim note on the rule above the input, e.g. `↑ codex 0.172.0 → 0.175.0 · /update codex`. `/update codex` fills the input with the matching `!npm install -g @openai/codex@latest` (or `brew upgrade codex`); dxh never runs it on its own, you press Enter. Release lookups are cached in `~/.dxh` and send only the package name. When sessions are mid-turn, `/reload` asks first: `y` reloads now (their work resumes afterwards), `w` reloads once they finish, `n` cancels.
- **Ambient pixel art.** `/pixel` draws colour braille art into the empty space around the chat — never over text — and your typing is the throttle: type faster to go faster, press `Enter` to set off an event. Scenes include a warp-speed starfield with hyperspace streaks, a centered ray-traced black hole at its iconic edge-on angle, fed by a companion red giant's tidal gas stream, with a lensed galactic dust band and Einstein-arc galaxy behind it, an orbiting crescent world with a moon, faint polar jets that pulse on infall, and passing comets, asteroids, satellites, and slingshot ships, a quasar you zoom out from (its disk, its galaxy, then jets a million light-years long), a red supergiant that collapses and explodes as a supernova (Enter sets it off), a pulsar sweeping its beams, twin stars spiralling in to a merger, two black holes merging as LIGO heard them in 2015 (gravitational waves rippling space, the strain trace scrolling below; Enter overlays the two detectors), a comet rounding the sun, Saturn and its rings, Jupiter with the Great Red Spot and its four big moons, Earth from orbit, a star-forming nebula, two galaxies colliding (a real N-body simulation), a planet hunter's transit light curve, the Europa Clipper mission tour, a galaxy, aurora, rain, a night shore whose breaking waves glow blue with bioluminescence on `Enter`, rain on a still pond where each drop sends out a ring (on `Enter` a carp rises), a campfire of tall, curling flames over a loose pile of charred logs and a glowing bed of coals, with embers drifting up and now and then a cat walking in out of the dark to sit and nap by the fire (typing feeds it; on `Enter` a gust leans the flames and blows embers downwind), an Inuit fisher seen from behind, jigging through the sea ice beside his snow-block igloo on an Arctic night, its doorway glowing and a lantern beside him, a husky now and then trotting out to sit with him, and sometimes a faint aurora overhead (typing blows the snow up to a squall; on `Enter` he lands a fish), a Saturn V climbing to orbit on Apollo 11's timeline (about 12 minutes: a living kerosene plume with shock diamonds, the gravity turn, staging, Earth's curve and an orbital sunset; typing speeds the clock, `Enter` flares the engines), currents, neon, snow, fireflies, and starlings in a murmuration (a real flocking simulation; Enter sends a falcon). Biology too: a big DNA double helix turning and reading along its sequence (Enter is UV damage and its repair), a neuron firing node to node down its axon to a synapse, a fruit-fly cell dividing as a fluorescence micrograph, a slime mould networking oat flakes, Turing's reaction–diffusion patterns morphing from leopard spots to mazes and coral, an ant colony finding the short way round a twig, and the deep sea with jellyfish and an Atolla's burglar alarm. Molecules, physics and maths as well: a flight from the DNA helix out to a whole chromosome, the hydrogen atom's electron clouds with quantum beats and photons, a dipole antenna shedding loops of light, the Lorenz attractor and the butterfly effect, and an endless dive into the Mandelbrot set. And pure maths: Julia sets morphing as c walks the Mandelbrot set's edge, an Apollonian gasket of integer kissing circles, a Penrose tiling zooming by the golden ratio, Ulam's prime spiral, a sunflower's golden-angle Fibonacci spirals, Fourier epicycles drawing pictures and chaotic random doodles, the Riemann zeta function looping through its zeros, the Hopf fibration's linked circles, and a tesseract turning in four dimensions. `/pixel <scene>` picks one (browsing the `/pixel` menu previews each scene live), `/pixel mono` drops the colour, `/pixel off` hides it. A short note above the scene's corner caption explains what you're seeing, such as the black hole's hot spot when you press `Enter` or a falcon among the starlings, and now and then one of the scene's always-visible features. `/pixel trivia` hides or shows the notes. No two showings are quite alike: each launch and each `/pixel` switch varies the small details (a new star field, where `Enter`'s flash lands, how each loop plays out), never the facts a note states. While a scene is on screen and the terminal has focus, it's drawn at 20 frames a second so it glides. The same scenes run in a web browser too: `make pixel-web DEST=<dir>` exports a static gallery (WebAssembly, built from the same Go code) with a reusable `pixel.js` renderer for your own pages.

## Remote Control from Your Phone

Run `/remote-control` in chat or press `R` in Catalog to show a link and QR code. Install the **PWA** from [DXH on GitHub Pages](https://dexianta.github.io/dxh/) on iPhone, iPad, or Android (`Share → Add to Home Screen` / `Install app`) for fullscreen access with saved multi-host switching:

- **Sessions.** The drawer sorts **Running** by session name (so active rows don't jump while streaming) and **Needs you** / **Recent** by recency, even when showing several hosts together, and remembers your active thread, folder, and host filter across reloads. Long-press (or right-click) any session row to **Mark seen**, **Mark unread**, or **Kill & archive** without leaving the drawer.
- **Phone themes.** Open **Sessions → Theme** or type `/theme` to [compare the six palettes](docs/images/mobile-themes.png). Use `/theme ember` to switch directly or `/theme system` to follow the device again. The PWA saves your choice on this device for all hosts.
- **In-app QR camera scanner:** Tap **`📷 Scan QR`** (or run `/scan`) to open your device camera right inside the PWA — uses a bundled offline decoder (`jsQR` + photo fallback) so pairing works reliably on iPadOS/iOS Safari & Chrome as well as Android, automatically connecting in-place.
- **Full mobile workflow:** Clean Markdown replies, scrollable GFM tables, tap-to-copy syntax-colored file links, an expandable running bar to inspect active sub-agents, background tasks, and steps, dismissible sticky question bar, `/` slash command palette + `?` quick help sheet, queued `Send now`, Notes & Parked sheet, scroll-up pinning, photo attachments with draft previews (pick from your library or paste), and **`Reload app`** in the top-right `⋯` menu (or `/reload`).

<p align="center">
  <img src="docs/images/remote-mobile.png" alt="Mobile views for chat, a permission prompt, and the folder list" width="100%">
</p>

The phone link grants access to your dxh host and stays the same across `/reload`, `/update` and restarts: if remote control was on, dxh turns it back on with the same link, and the phone reconnects on its own (it shows "dxh is offline — reconnecting automatically…" meanwhile). Press `r` in the remote panel to replace the link, or run `/remote-control off` to revoke it — off stays off across restarts, and turning it on again issues a new link.

### Install DXH from GitHub Pages

1. Open [DXH on GitHub Pages](https://dexianta.github.io/dxh/) in Chrome on Android or Safari on iPhone. Choose **Install DXH** or **Share → Add to Home Screen**.
2. Launch **dxh** from your home screen. Run `/remote-control` on your computer.
3. Tap **Scan QR code** inside DXH, or paste the full HTTPS phone link. A workspace code pairs all enrolled computers. Use a single host code for just that computer.

Pages serves the static app. Your phone saves the pairing locally and uses the relay address from the code. Use an HTTPS relay running **v0.2.102 or newer** for workspace discovery and host status (`dxh server` relays act as API/WebSocket relays only and do not serve the PWA). If the relay changes address, scan a fresh code.

Treat phone links like passwords. Only scan codes from your own DXH. The Pages app shares its browser [storage origin](https://developer.mozilla.org/en-US/docs/Web/Security/Same-origin_policy) with other sites on `dexianta.github.io`. For an isolated origin, self-host the release [PWA bundle](#download-the-pwa-files-from-github) on your own domain.

### Dictate a message on your phone

Open an online session in the HTTPS app, tap the microphone and speak. Tap **Stop** to send the clip to the computer shown next to the timer. DXH adds the transcript to your current draft. Edit it and tap **Send** when ready. **×** cancels dictation. At one minute the microphone stops and the clip waits for your confirmation.

Set up each computer you want to use for dictation. The relay needs no speech software.

1. Install FFmpeg and [whisper.cpp](https://github.com/ggml-org/whisper.cpp) on the host. On macOS, run `brew install ffmpeg whisper-cpp`. Both `ffmpeg` and `whisper-cli` must be on the PATH used by DXH.
2. Save a multilingual [whisper.cpp model](https://huggingface.co/ggerganov/whisper.cpp/tree/main) such as `ggml-large-v3-turbo.bin` as `~/.dxh/models/whisper.bin`. To reuse a model elsewhere, set `DXH_WHISPER_MODEL` to its absolute path before starting DXH.
3. Reconnect the phone so it picks up the host's dictation support. If you changed the host environment, restart DXH first.

The phone records audio only. Clips (up to 1 MiB) and replies use DXH's end-to-end encrypted relay connection or direct Tailscale TLS. The host processes audio in memory with local tools. DXH writes no recording files and calls no cloud speech service. Once you send the text, it follows the same path as a typed message.

### Download the PWA files from GitHub

For self-hosting, download [dxh-pwa.zip](https://github.com/dexianta/dxh/releases/latest/download/dxh-pwa.zip) and verify it against [checksums.txt](https://github.com/dexianta/dxh/releases/latest/download/checksums.txt) from the same release. The ZIP contains the web files only. Serve them at the root of your DXH HTTPS site, serve `index.html` for `/r/*`, and proxy `/api/*`, `/ws/*` (including WebSocket upgrades), and `/healthz` to the matching relay. Use the same public address for pairing. Opening the ZIP on a phone or putting it on a separate static site won't connect it to your relay.

### Local network or Tailscale

With no relay configured, `/remote-control` starts a relay on your local network or Tailscale address. It listens only on loopback and that one address (Tailscale preferred). Local mode is plain HTTP, so on a shared LAN anyone on the network could read the link secret; the remote panel warns about this. Use Tailscale or a TLS relay on networks you don't trust.

### Pair one phone with all your computers

Use a workspace for **one person**. Each computer needs the same personal setup key. The PWA gets a separate link that lets it control current and future computers in that workspace. Existing host codes and single-computer links still work independently.

On the relay, create one entry per person. Save each printed key privately and keep track of which file line belongs to whom. Start or restart the relay after changing the file.

```bash
dxh server --workspace-file ./workspaces --new-workspace
dxh server --workspace-file ./workspaces --public-url https://dxh.example.com --listen 127.0.0.1:8787
```

Use a stable HTTPS reverse proxy. The workspace file contains sensitive bearer credentials. Keep it private. To also accept older host codes, keep the existing `--host-token` option. Those hosts stay in a separate peer group.

On each of your computers, substitute the complete printed key and run both commands inside an updated dxh client.

```text
/remote-server https://dxh.example.com#dxw1_YOUR_KEY
/remote-control
```

Scan the **workspace QR** once on any enrolled computer. **All hosts** groups sessions under **Needs you**, **Running**, and **Recent**. Tap a host to filter the list. Opening a session connects to its computer. The PWA keeps up to eight unsent message drafts, including images, in memory while switching sessions. Reloading or closing the app clears them.

Open **Hosts** to check each computer, refresh its status, or switch the active connection. The foreground PWA checks the relay every 10 seconds. Previously seen hosts stay listed offline. **Unknown** means the phone cannot confirm status. The relay holds encrypted session summaries in memory. Large lists may be shortened in the combined view. Connect to that host for its full list.

In **New Session**, changing hosts keeps the name and first prompt. Choose a project folder on the destination computer.

- `/remote-control single` copies a link to only the current computer. `/remote-control rotate` replaces that single link. Workspace phones retain access.
- `/remote-control off` stops sharing that computer. **Hosts → Workspace settings → Forget workspace on this phone** removes the local workspace pairing and keeps separately saved links.
- All phones paired to one workspace share access. To revoke a lost phone or compromised key, remove the old entry, create a replacement, restart the relay and reconfigure the remaining computers. Stop remote control on each computer first to invalidate its old direct link. Then scan the new QR. A workspace key change creates new host identities.
- Keep the relay URL stable. If its origin changes, scan the workspace QR at the new address. The PWA remembers one workspace per origin.

### Self-hosted relay

Run `dxh server` behind a public HTTPS endpoint. `dxh server` runs as an API/WebSocket relay only — phones install and load the mobile PWA from [DXH on GitHub Pages](https://dexianta.github.io/dxh/).

```bash
dxh server \
  --listen :8787 \
  --public-url https://dxh.example.com \
  --host-token auto
```

The same settings can be supplied through `DXH_SERVER_LISTEN`, `DXH_SERVER_PUBLIC_URL`, and `DXH_SERVER_HOST_TOKEN`.

Paste the relay URL and host code into your local dxh. It checks the connection before saving it.

```text
/remote-server https://dxh.example.com:your-host-code
```

Run `/remote-server` with no arguments to view the saved setup link, then press `c` to copy it. Run `/remote-control` to create the separate phone link. When `--host-token` is set on `dxh server`, every `dxh` host connected to that server also auto-discovers its peers for `/fork @<peer>` and `/peer` (tunneled over WSS with no inbound ports), and the Phone PWA shows live online/offline status for your saved hosts before you switch.

The phone link survives restarts, `/reload`, dxh updates on either side, and relay moves. dxh keeps one link for every relay. When `/remote-server` switches to a new address while remote control is on, phones that are connected are told the new address and follow it. A phone that reaches dxh directly over Tailscale is offered the new address too.

Give the relay an address that doesn't change, because a phone's home-screen app belongs to the address it was opened from:

- **Tailscale Funnel** on the relay machine: `tailscale funnel --bg 8787` serves it at `https://<machine>.<tailnet>.ts.net`.
- **A named Cloudflare tunnel** on your own domain.

Avoid a `trycloudflare.com` quick tunnel: it gets a new random address every time it restarts. Run `dxh server` under launchd or systemd with KeepAlive, so it comes back after a crash or reboot.

dxh refuses `http://` relays on other machines, because the host code and phone link secret would travel unencrypted. To accept that risk, for example on a trusted Tailscale network, add `insecure`: `/remote-server http://100.64.0.5:8787:your-host-code insecure`. You can also set `DXH_REMOTE_ALLOW_INSECURE=1`.

## Cross-Harness Delegation (CLI & MCP)

While dxh is running, agents can use these commands to find sessions, exchange messages, and start work on another harness. The commands use the local bridge at `~/.dxh/bridge.sock`.

```bash
dxh sessions --json                               # List live sessions
dxh read reviewer --limit 20                      # Read the reviewer session
dxh send reviewer "Review this diff"              # Message another session and wait for its reply
dxh spawn codex "Write tests for this fix" --wait  # Start a parallel Codex session and wait for its reply
dxh mcp                                           # Access the bridge over MCP stdio
```

When a session (rather than you) calls the bridge, dxh recognises it by a per-session `DXH_TASK_TOKEN` and the caller's process tree, so its messages carry its real name and ID and a session in `ask` mode spawns `ask`-mode children. Target agents are told whether the sender is waiting synchronously (reply directly) or messaging asynchronously (`dxh send <id> "..." --no-wait`); if an async target finishes without messaging back — or a `--wait` call times out — dxh automatically delivers its final reply once as `[Reply from <agent>]` without ping-pong loops. Requests that can't be tied to a session are treated as you; the socket is only accessible to your OS user.

Install the bundled skill to make these commands available in the agent’s instructions.

```bash
dxh skill install
```

## Shortcuts & Commands

<details open>
<summary><strong>Essential Keyboard Shortcuts</strong></summary>

| Context | Shortcut | Action |
| :--- | :--- | :--- |
| **Catalog** | `↑`/`↓` or `j`/`k`, `Enter` | Navigate and open a session |
| | `Tab` / `Shift+Tab` | Next / previous folder tab |
| | `←` / `t` | Focus the folder bar (type to fuzzy-filter, `*` to pin, `-` to archive) |
| | `0`–`3` / `g` / `v` / `/` | Filter harness / cycle grouping / toggle Peek / search all sessions (Enter opens the match, Esc clears; the search resets when you come back) |
| | `n` / `f` / `s` / `x` / `R` | New session / parallel child / switch harness / kill / remote control |
| | `Space` / `*` / `Alt+P` / `u` | Mark seen / pin / Parked & Notes / usage limits |
| | `?` / `L` | Keys for this screen (scroll with `↑`/`↓`, `PgUp`/`PgDn`; `Tab` switches to messages) / message log |
| **Chat** | `Esc` or `←` (empty) | Dismiss shell/`/btw` card or return to Catalog |
| | `Ctrl+\` or `→` (empty) | Toggle / focus top-right floating Sessions & Notes panel. Below 140 columns it collapses to a one-line `≡ project (N) ▲1` badge in the top divider so it never covers the conversation; `→` or a click expands it while focused |
| | `Tab` / `Shift+Tab` (panel focused) | Switch between Sessions and Parked & Notes. Use `v` to preview a note, `e` to edit it, or `Enter` to insert it |
| | `Alt+↑`/`Alt+↓` or `Alt+1..9` | Switch directly between sessions |
| | `Alt+A` / `Ctrl+]` | Jump to next session needing attention |
| | `Enter` (empty) / `Alt+S` | Interrupt turn & send queued message (press again to force-restart) |
| | `Ctrl+S` | Save composer text as a note or open Notes when the composer is empty |
| | `Alt+Enter` / `Ctrl+J` | Insert newline in composer |
| | `Ctrl+V` / `Ctrl+X` | Paste clipboard screenshot / clear attachments or remove a queued prompt |
| | `Ctrl+O` | Pop out to native `agy` / `claude` / `codex` CLI (auto-syncs on return) |
| | `Ctrl+Y` / `Ctrl+T` / `Ctrl+R` | Toggle `auto`/`ask` permissions / full thinking / reload this chat's history (`/reload` restarts dxh) |
| | `?` (empty) | Keys for Chat (scrollable). The Catalog footer hints and both `?` sheets come from one keymap table |
| | `Ctrl+C` / `Ctrl+Q` | Cancel running turn (press again to force-stop); when idle, Ctrl+C clears typed input; quitting `dxh` needs a second Ctrl+C / Ctrl+Q within 2s (the prompt says how many running sessions it would stop) |

</details>

<details>
<summary><strong>Slash Commands & Local Shell Escape</strong></summary>

Type `/` at the start of the composer to see available commands.

- `!<cmd>` — run a command in the session folder. Use `/copy !` to copy its output or `Esc` to stop it.
- `/remote-server [<url>[:code] [insecure]|clear]` / `/remote-control [on|off|rotate|copy|single|local]` — configure relay host (with live probe) and toggle phone remote control
- `/btw <question>` — ask a side question without adding it to chat history
- `/park [topic]` / `/note [text]` — shelf thread summaries as Markdown briefs or save quick folder notes
- `/new` / `/parallel` / `/switch` — create sessions, spawn parallel children (with optional git worktrees), or hand off across harnesses
- `/fork [@peer [--isolated]] [--harness h] [--auto|--ask] [--no-context] [prompt]` / `/fork pull @peer <id>` / `/fork gc` — fork into a new worktree, locally or into a peer's own clone (fetching only what it lacks), pull a remote fork's work back, or clean up old fork worktrees
- `/clear` — start a blank conversation with the same folder, harness, and model settings. The previous session stays in Catalog.
- `/model` / `/permission` / `/usage` / `/skills` / `/theme` — model & effort, permissions & safety guard, 5h/weekly limits, skills browser, or live color themes
- `/diff` / `/compact` / `/copy [code|N|!]` / `/find` / `/notify` — git diffs, context compaction, clipboard copy, chat search, and desktop alerts
- `/log` — recent toasts and errors (errors show in red for 8s, then stay here). `L` in Catalog.
- `/subagents gc [<hours>|off]` — archive sub-agents idle longer than this (24 hours by default; `off` keeps them)
- `/background [on|off]` — ask claude to run long work in the background so you can keep talking (on by default; applies to sessions started or resumed from then on)
- `/sticky [on|off]` — show or hide the pinned question header while scrolling through long answers (clicking `[✕]` hides it too).
- `/pixel [on|off|color|mono|trivia|<scene>]` — ambient braille art in the blank space around the chat, driven by your typing, with notes on what it shows (remembered across restarts)
- `/tips [on|off]` — show or hide the ✦ tip card in Chat (remembered across restarts). Tips never show while a permission prompt, question, `/btw` or shell card, or the background-task dock is up.
- `/update codex|claude` — fill the input with the `!` command that updates that harness as installed here (Enter runs it; dxh re-checks the version when it finishes)
- `/update [check|vX.Y.Z|force|reload]` / `/reload` — self-update from GitHub Releases and reload `dxh` in-place; work in progress (running turns, background agents/shells) is paused and picked back up automatically after the reload, along with any background work a quit stopped (affected sessions get a `⏸` timeline note and sit under NEEDS YOU until then); after a crash, dxh picks running work back up on its next start. While sessions are mid-turn, `/reload` asks first (`y` now / `w` once they finish / `n` cancel)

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
- `internal/manager` — task supervisor, event bus, turn/queue recovery, in-flight work journal & resume after reload/crash, handoff, worktrees, and pub-sub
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
