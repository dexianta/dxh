# dxh Detailed Feature & Troubleshooting Guide

This reference supplements [SKILL.md](../SKILL.md) with deeper behavior details for answering user questions about `dxh`.

## 0. Installing `dxh`

Quick install for macOS & Linux (`arm64` / `amd64`, SHA-256 verified against `checksums.txt`):

```bash
curl -fsSL https://raw.githubusercontent.com/dexianta/dxh/main/install.sh | sh
```

Optional version pin or custom install directory:

```bash
curl -fsSL https://raw.githubusercontent.com/dexianta/dxh/main/install.sh | sh -s -- --version v0.1.14 --dir /usr/local/bin
# or via environment variables:
DXH_VERSION=v0.1.14 DXH_INSTALL_DIR=/usr/local/bin curl -fsSL https://raw.githubusercontent.com/dexianta/dxh/main/install.sh | sh
```

## 1. Chat Timeline, Turn Brackets & Footer Status

- **Full-Turn Left Bracket Rail**: Each user turn is visually grouped by a left-margin rail so you can scan multi-turn exchanges at a glance:
  - `╭─ You · <relative> (<HH:MM>)` opens the turn and highlights your question on a subtle dim background block (`colorPillBg`, themed per palette) inside the rail.
  - `│` runs uniformly down the left margin connecting your prompt, thoughts, grouped tool bursts (`● Explored` / `● Edited`), step checklists, system/error notes, and the assistant reply.
  - **Active vs. Completed**: The rail stays accented blue (`╭─` → `│` → `╰· ✦ <harness> is working…`) while the turn is running or waiting on your input, then settles to a calm gray (`╭─` → `│` → `╰─`) once finished.
- **Chat Footer**: Displays the session name, shortened working directory, git `(branch@shortHash*)` (7-char commit SHA with `*` when dirty, or `(HEAD@shortHash*)` when detached), active harness, elapsed timer, permission mode, explicit model/effort, and context usage meter.
- **Background Tasks & Subagents**: Active subagents, background terminals, timers, and crons across `agy`, `claude`, and `codex` appear directly below the composer and in Catalog/Peek, and automatically protect running work from accidental `/update` reloads.
- **Smooth Scrolling**: Timeline and Markdown rendering use a two-tier render cache so mouse-wheel and `PgUp`/`PgDn` scrolling stay instant even on long sessions; leaked SGR mouse escape fragments are automatically guarded from entering the composer.

- **Floating sessions box**: At 140+ columns the top-right box (sessions, then Parked & Notes) sits beside the conversation and never covers a pending permission/question box. Below 140 columns it collapses to a one-line badge in the top divider (`≡ dxh (3) ▲1 ✦1 ●1 ❖2 · →`); press `→` on an empty composer or click the badge to expand it while focused. `Ctrl+\` (or `/sidebar`) hides it entirely.
- **Tip card**: The `✦ Tip` card under the box rotates hints. It is hidden while you're needed (permission prompt, question, `/btw` or shell card, background-task dock, inline panel). `/tips off` hides it for good (stored in settings); `/tips on` brings it back.
- **Wide-screen gutter & sticky question**: At 150+ columns, a left margin gutter shows per-turn marginalia (`#N · HH:MM`, edited filenames, test/build/commit/error badges, context %, duration). While scrolling through long replies, the turn's question pins to the top of the viewport — click it to jump back, click `[✕]` to dismiss, or toggle with `/sticky`.
- **Mobile / iPad PWA**: Installable Home Screen app with in-app `📷 Scan QR` camera pairing (`/scan`, bundled offline `jsQR` + photo fallback), GFM tables, tap-to-copy file links, sticky question header, `/` command palette + `?` help sheet, Notes & Parked sheet, queued `Send now`, and 1-tap `↻ Reload App` (`/reload`).
- **Help & messages**: `?` (empty composer in Chat, anywhere in Catalog) opens the keys for the current screen as a scrollable sheet (`↑`/`↓`, `PgUp`/`PgDn`, `Home`/`End`; `Esc` closes). The Catalog footer hints come from the same keymap table. Toasts that report failures are red with `✗` and stay 8s; `/log` (or `L` in Catalog, or `Tab` inside the help sheet) lists the recent ones, newest first.

## 2. Ephemeral `/btw` Side Questions

`/btw <question>` lets you ask a quick side question about your current session across **`agy`**, **`codex`**, and **`claude`** without polluting the main conversation or interrupting an in-flight turn:

- **Non-blocking**: Works even while the main agent is actively running (`StateRunning`) or waiting for input (`StateNeedsInput`). It never queues behind or cancels the live turn.
- **Session-aware**: Automatically passes a bounded snapshot of the current session (folder, harness, state, and recent messages/tool summaries) into the side prompt.
- **Zero history pollution**:
  - `agy`: runs `agy --output-format json --disable-slash-commands --effort low --print <prompt>` and immediately cleans up the temporary conversation via `agy conversations clean -y <id>`.
  - `claude`: runs `claude -p --no-session-persistence --output-format text --tools "" --effort low`.
  - `codex`: runs `codex exec --ephemeral --skip-git-repo-check -s read-only -o <tmpfile>`.
- **Drawer controls**:
  - `/btw` (no args): toggle visibility of the last side answer for the current session.
  - `/btw copy`: copy the `/btw` answer to the OS clipboard.
  - `/btw close` or `Esc`: dismiss the purple `◈ /btw` card without leaving Chat view.
  - `Ctrl+↑`/`Ctrl+↓` or mouse wheel over the `/btw` card: scroll long answers.

## 3. Folder Tabs, Pinning, and Type-to-Filter

The Catalog inbox (`g` cycles inbox / folder / provider grouping) puts attention first:

- **`▲ NEEDS YOU`**: only sessions blocked on you. Glyph priority is `✗` failed turn you haven't seen > `▲` approval / input request > `?` the last reply asks you something. A failed turn leaves NEEDS YOU once seen (`Space` or opening it) and keeps its `✗` in RECENT.
- **`● UNREAD`**: turns that finished since you last looked (unseen sessions only count for 2h).
- **`WORKING`**, then **`RECENT`**. Pinned sessions (`★`, toggled with `*`) rank first inside their group but are never "needs you"; a pinned row whose glyph shows something louder keeps a small `★` before its title.
- Folder tabs show `▲N` (blocked) and `●N` (unread) badges.

In the Session Catalog, project folders appear along the top bar:

- **Stable Pinned Order**: Pinned folders (`★`) always stay leftmost in the exact order you pinned them (stored in SQLite `session_meta` as `folder:<cwd>`), so background activity in other projects never shifts your pinned tabs. Unpinned folders follow sorted deterministically by latest activity → session count → path.
- **Pin / Unpin**: Press `Shift+P` from anywhere in Catalog, press `*` while focused on the folder bar, or right-click any folder tab.
- **Archive / Restore a folder**: Press `-` while focused on the folder bar (archives the selected tab), or `H` / `-` in the session list (archives the selected session's folder). The folder's tab leaves the top bar and its sessions leave **All**, moving into a quiet `⊘ Archived` tab placed after Notes (grouped by folder, no badges). Sessions waiting on your input (`▲`) from an archived folder still show in **All**. In the `⊘ Archived` tab, press `H` on a session to restore its folder (pin state is kept). Stored in `session_meta` as `folder:<cwd>` with `archived_at`.
- **Type-to-Filter**: Focus the folder bar (`←`, `t`, or `↑` at the top of the list) and start typing any characters. Matches rank by **label prefix → label substring → path substring → fuzzy subsequence** (e.g., `as` → `api-server`, `dx` → `dxh`). Use `←`/`→` to cycle within matches, `Enter`/`↓` to jump into sessions, and `Esc` to clear the filter.

## 4. Permissions, Sandbox & Side-Effect Guard

Use `/permission` (or `Ctrl+Y` for quick `auto`/`ask` toggle):

- **Auto mode (`auto`)**: Automatically approves routine read/coding tool calls while still pausing with a **`Side-effect guard`** confirmation prompt before risky external actions (sending emails, deleting records, submitting forms, force-pushing, etc.).
- **Ask mode (`ask`)**: Prompts `[y] Allow once / [a] Allow always / [n] Deny` before every tool call.
- Per-provider permission/sandbox defaults can be tuned in `/permission`.

## 5. Saved Notes

- Press `Ctrl+S` to save the composer text as a new note, or write `/note <text>`. Notes are linked to the active folder and can be used in other sessions.
- Open `/note` or focus the floating panel with `→` from an empty composer and use `Tab` to reach Parked & Notes.
- Press `v` to preview a note, `e` to edit it, or `Enter` to insert it into the composer. The original note stays saved. Use `Alt+Enter` for a new line in the editor and `Enter` to save.
- Existing saved drafts move into Notes when you open dxh.

## 6. Queued Prompts, Mid-Turn Control & Auto-Recovery

When an agent is mid-turn on sequential-turn harnesses (`agy` over ACP v1 and `claude` over stream-json; `codex` steers natively via `turn/steer`):

- Typing and pressing `Enter` queues your follow-up cleanly (shown as a numbered list above the composer so every queued message is visible) and flushes it automatically as soon as the current turn completes.
- Press `Enter` on an **empty composer** (or `Alt+S`) to interrupt the current turn and send the queued message immediately. If the subprocess ignores cancel, pressing `Enter` again after 1.5s force-restarts the subprocess and dispatches the queued message on a fresh resumed session (a background watchdog also auto-escalates after 8s and auto-drains any stranded idle queue).
- Press `Backspace` on an empty composer to pull the last queued message back into the composer for editing.
- Press `Ctrl+X` to cancel queued messages one at a time (most recent first, after clearing any attached images).
- **Transparent dead-pipe reconnect**: Across `agy`, `claude`, and `codex`, if a warm idle subprocess pipe dies between turns, `dxh` closes it, resumes the same native session ID, and retries delivery automatically.

## 7. Native CLI Escape Hatch (`Ctrl+O` / `/native`)

Press `Ctrl+O` (or run `/native`) from Chat or Catalog to temporarily detach `dxh`'s adapter and drop straight into the native `agy`, `codex`, or `claude` interactive CLI for the exact same session:

- `dxh` cleanly cancels/detaches the live adapter before handing over the terminal.
- When you exit the native CLI, `dxh` automatically restores terminal mouse tracking (`EnableMouseAllMotion`) and syncs any new turns from the native transcript store back into `dxh`.

## 8. Parked Briefs (`/park`) & Quick Notes (`/note`)

- **`/park <topic>`**: When idle, asks the agent to summarize the current thread into a self-contained Markdown brief (stored in `~/.dxh/dxh.db` and browsable via `dxh parked` or the `❖ Notes & Parked` tab / `Alt+P`). When busy or empty, creates a quick parked item immediately without interrupting.
- **`/note <text>`**: Instantly saves a folder-linked note (visible in the top-right floating panel's Parked & Notes section and in Catalog).
- **Left-Side Review Card**: Focusing a long note or parked brief in the top-right floating panel automatically opens a clean left-side floating review card showing the full untruncated content; short single-line items stay compact.
- **Picking up**: Selecting a parked item lets you inject its brief into your active chat or delegate it to a new agent session.

## 9. Links, Images, and Copy/Find

- **Clickable links**: Markdown links (`[file.go](file:///...)`, `https://...`, image paths) emit OSC 8 hyperlinks. Hovering highlights the link and switches the terminal pointer to a hand cursor (OSC 22 with tmux DCS passthrough when `$TMUX` is set); single-clicking opens the target.
- **Images**: Press `Ctrl+V` to paste a screenshot from clipboard (macOS `pngpaste`/`osascript`, Linux `wl-paste`/`xclip`) or drag-and-drop an image file path into the composer.
- **Copy & Find**: click `⧉` on any reply's header to copy that reply as written (no wrap breaks); `/copy` copies the last assistant reply, `/copy code` copies the last fenced code block, `/copy 2` copies code block `#2`; `/find <query>` highlights and jumps between matches in the conversation.

## 10. Cross-Harness Delegation Patterns

1. **Synchronous second opinion**:
   ```bash
   dxh spawn codex "Review uncommitted git diff for bugs, races, and missing tests." --name diff-review --wait
   ```
2. **Parallel fan-out, then collect**:
   ```bash
   dxh spawn codex "Write unit tests for pkg/a" --name tests-a
   dxh spawn claude "Write unit tests for pkg/b" --name tests-b
   dxh sessions
   dxh read tests-a --limit 10
   dxh read tests-b --limit 10
   ```
3. **Follow up on a peer session**:
   ```bash
   dxh send tests-a "Also cover empty input edge cases."
   ```

**Bridge safety rules.** The bridge identifies the calling session from the per-session `DXH_TASK_TOKEN` env var (sent as a header by `dxh` and `dxh mcp`) and, on macOS/Linux, from the socket peer's process tree. A request that matches no session is treated as **the user** (the socket is `0600`, so only your own OS user can connect). When a session is the caller:
- A child spawned by an `ask`-mode session starts in `ask` mode (with or without `--parent`); the user can switch it any time. Native permission settings are the provider's, as for any session.
- The `from` label is the caller's real session name.
- An unknown or ambiguous `--parent` / session name is an error listing candidate IDs instead of a guess.

## 11. Self-Updating & In-Place Reload (`/update` & `/reload`)

- **Windows and the server**: since 0.3.0 the dxh server owns sessions and harness processes, and windows attach to it. Quitting, reloading or losing a window never touches running turns.
- **Automatic updates**. While a dxh window is open, it checks GitHub Releases about once an hour. It installs new versions and reopens the current chat once the window has no unsent input, running inline shell or `/btw` question, and the phone link is off. Running turns don't hold it back: they carry on on the server, which moves to the new version once they're done.
- **Inside a window**: Run `/update` to check GitHub Releases (`dexianta/dxh`), verify SHA-256 checksums, atomically replace the binary, refresh non-symlink skill copies, and reload the window in-place (`syscall.Exec`), reopening your active chat session with a confirmation toast.
- **Subcommands**: `/update check` checks without installing; `/update v0.2.0` pins a tag; `/update force` forces reinstall & immediate reload; `/reload` (or `/update reload`) restarts the window in-place.
- **The server follows the binary**: after `/update`, `dxh update` or `dxh update --rollback`, the server restarts into the new binary at its first moment with no work in flight; a window running a newer dxh asks an older server to do the same. Turns are never cut off for it. A binary replaced at the same version (a local build) needs `dxh server restart`. Replacing the binary from another terminal shows the pending reload indicator.
- **Work interrupted by a crash or a stop**: the server keeps a journal in its database of what each harness it runs is doing (a running turn, background agents/shells). If the server dies without shutting down (a crash, a kill), the next server finds the work still in the journal and picks it back up by itself. `dxh server stop --now` only records it: the session then shows a `⏸ … stopped …` timeline note and appears under NEEDS YOU with `⏸ Work stopped by restart · /reload`; run `/reload` to pick it back up. Sessions only waiting on you (a question or approval, no background work) are never woken. Picking work back up means dxh sends each affected agent a resume prompt (Claude gets each stopped agent's ID so it can continue it via `SendMessage`, plus the background commands to re-run). The record clears itself if the agent restarts the work on its own, and when the session is killed.

## 12. Installing / Updating the `dxh` Skill

The skill is bundled directly inside the `dxh` binary:

```bash
dxh skill install                  # Install to ~/.agents/skills/dxh, ~/.claude/skills/dxh, ~/.codex/skills/dxh
dxh skill install --target claude  # Install for a single harness target
dxh skill path                     # Show installation status across harness skill dirs
dxh skill show                     # Print bundled SKILL.md
```

## 13. Troubleshooting

- **`<harness> isn't installed on this machine`**: dxh couldn't find that CLI (`agy`, `codex` or `claude`), so nothing was sent and nothing is retried. Use `/fork <harness> --shared` to continue in a new session on one that is installed (New Session marks missing ones "not installed"), or install it and send again.
- **`<harness> can't use the model X on this account`**: the harness refused the session's model (e.g. a ChatGPT-plan Codex account). dxh dropped the model so the harness picks one this account can use, and sent your message again once. Choose a specific model with `/model`. When a harness hasn't confirmed its model list, the first model choice reads "chosen by <harness> for this account" and nothing is forced.
- **`cannot reach the dxh bridge`**: No dxh server is running, so `~/.dxh/bridge.sock` isn't listening. Open a `dxh` window to start one (it stays up while a window is open, and for 10 idle minutes after).
- **Several windows**: every `dxh` (and `dxh .`) window attaches to the same server, so they share live sessions, settings and running turns. A window opened inside a dxh session is just another window.
- **`an older dxh (pid N) has ~/.dxh/dxh.db open itself`**: a dxh from before 0.3.0 still runs with the database open in its own process. Quit it, or type `/reload` in it to switch it to the new dxh, then run `dxh` again. Older `dxh .` databases (`~/.dxh/scoped/`) are brought over into the main one when the server starts, after a backup in `~/.dxh/backups/`.
- **Server problems**: `dxh server status` shows the server's pid, version, windows and what keeps it up; its log is `~/.dxh/server.log`.
- **`unknown DXH_TASK_TOKEN`** / **`caller identity mismatch`**: The token in the environment belongs to a killed session, a previous dxh run, or a different session than the one whose process is calling.
- **`operation not permitted` on `~/.dxh/bridge.sock`**: The harness shell sandbox blocks Unix sockets outside the workspace. Re-run outside the sandbox or register `dxh mcp` as an MCP server.
- **Link hover pointer cursor doesn't change inside tmux**: Ensure `set -g allow-passthrough on` is enabled in `~/.tmux.conf` (and your terminal supports OSC 22, e.g. iTerm2, Ghostty, Kitty, WezTerm).
- **Hung turn or stuck interrupt**: Press `Ctrl+C` (or `Enter` on a queued message) a second time after 1.5s to force-restart the hung subprocess cleanly; the background watchdog also auto-escalates unresponsive cancels/interrupts after 8s.
- **Silent or dropped turn**: If a harness exits mid-turn or finishes with zero output, `dxh` inserts a clear system note in the timeline (`Agent finished with no response (…)` or `Agent process exited before finishing the turn.`) — send your prompt again or run `/history` to resync.
