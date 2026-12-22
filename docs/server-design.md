# `dxh server` — one owner for harness connections, many windows

Historical proposal and implementation notes for **v0.3.0**. See [the current architecture](server.md). Supersedes the "peer-to-peer, not
client/daemon" and "no headless daemon" points in [`fork-and-peers.md`](fork-and-peers.md)
(see §10).

## 1. Goal

Today every `dxh` process embeds its own `Manager`. It opens its own SQLite DB, and it launches
the harness CLIs as child processes over its own stdin/stdout pipes (`adapter/claude.go`,
`codex.go`, `agy.go`). Only the process that launched a harness can prompt it, answer its
permission prompts, stream it or interrupt it. Every other process sees only the transcript
file on disk.

That breaks down when you run two windows side by side. A typical case: an agent in one tmux
pane next to the code, and the main dxh in another, or `dxh .` in a project. The two processes
duplicate state and race each other. A model picked in one window snapped back to the other
window's (patched separately with `ModelPending`, not yet released), and the same native session
showed up as two tasks under two names.

The fix is to split the program at the line between UI and manager:

- **`dxh server`**: one process per machine. It owns the `Manager`, the SQLite DB, every
  harness connection, the bridge socket, the phone link and the peer endpoint.
- **`dxh` windows**: thin clients that hold only view state. Run as many as you like. They all
  attach to the same server and see the same live sessions.

Design the protocol from day one so it can later cross a network and tell users apart. That
way "a server on another machine" (0.4) and "team accounts" (later) extend this design rather
than redo it.

## 2. Principles

- **The file system is the only truth.** Harness transcripts and project folders on disk
  decide which sessions and work exist. The DB only holds dxh's annotations on top: names,
  notes, parked items, pins, model choice, unread state. Anything that can be rediscovered from
  disk is rediscovered, not migrated.
- **Work on the server, view in the window.** If two windows could disagree about it, it
  belongs on the server.
- **The server's file system is the one that counts.** Paths in the protocol are server paths.
  A client never assumes it can read them; file contents (diffs, file lists, attachments) go
  over the protocol. Locally this costs nothing, and it is what makes remote attach possible.
- **No locks between windows.** The server serializes per session: one turn at a time, and
  further prompts queue (the queue already lives in the manager: `PopQueuedPrompt`,
  `SendQueuedNow`).
- **Closing windows never stops work.** Harness processes are children of the server.
- **Sessions outlive processes.** Every harness can revive a session by its id (§8.6). The
  server keeps a harness process only while something lives inside it.

## 3. Non-goals for 0.3.0

- Attaching to a server on another machine. The protocol is ready for it; the transport, auth
  and UX ship in 0.4.
- Multiple users, accounts or permissions. Every connection carries an identity so this can be
  added (§7.2), but 0.3.0 accepts only the same OS user.
- Migrating live turns between servers, or between versions of the server (§8.4 drains instead).
- Changing the phone/PWA protocol. The phone keeps working; only where its link runs changes (§9).

## 4. Names and commands

| Command | What it is |
| --- | --- |
| `dxh` | A window. Connects to the local server, starting it if needed. |
| `dxh .` / `dxh <path>` / `dxh -C <path>` | A window filtered to that folder and its git worktrees; new sessions default to it. Same server, same sessions. |
| `dxh server` | **New.** Runs the server in the foreground. Rarely typed locally, because windows start it on demand. Useful under launchd/systemd, and on a remote box in 0.4. |
| `dxh server status` / `stop` / `restart` | Show the version, clients, running turns and socket; stop or restart (both drain first, `--now` interrupts). |
| `dxh relay` | **Renamed** from today's `dxh server` (the self-hosted phone/PWA API and WebSocket relay; `--listen`, `--public-url`, `--workspace-file`, `--host-token`). |
| `dxh server --listen …` | Deprecated alias for `dxh relay`, kept for one or two releases. When the relay flags appear, print a warning and run the relay. The relay can also start from its environment alone (any of its `DXH_SERVER_*` settings, `server_cli.go`, even with no `DXH_SERVER_LISTEN` on the default port), so that counts as a relay flag too. A bare `dxh server` (which ran the relay on `:8787` before 0.3.0) starts the session server and says where the relay went (`server_route.go`). |
| `dxh connect <host>` | 0.4: a window attached to a remote server. |
| `dxh attach <harness> <id>` | Unchanged (it imports a native session); unrelated to the server. |

The files that said "dxh server" for the relay now say `dxh relay`: `cmd/dxh/server_cli.go`,
`cmd/dxh/main.go` (usage text), `README.md` (the self-hosting section),
`docs/fork-and-peers.md`, `internal/remote/protocol.go`, `internal/remote/agent.go` and
`internal/tui/peer_cmd.go`.

## 5. What lives where

| On the server (shared by every window) | In each window |
| --- | --- |
| Tasks, timelines, transcripts, running turns | Which session is open, catalog tab, selection |
| Harness processes and pipes; `/btw` runs | Scroll position, open panels, layout |
| Model, effort, permission mode, harness switch | Input draft and its attachments before sending |
| Queue, notes, parked items, folder pins | Folder filter (`dxh .`) |
| Read/unread, questions waiting on you | `/pixel` scene, theme |
| Discovery (scanning `~/.claude`, `~/.codex`, …) | Clipboard, opening URLs, terminal bell |
| git status, diffs, file lists, `!` shell commands in the task folder | |
| Desktop notifications (sent once) | |
| Bridge socket (`dxh mcp`, `dxh sessions/read/send/spawn`) | |
| Phone link (remote agent), peer endpoint, usage polling | |

### 5.1 Code that has to move out of the TUI

An inventory of `internal/tui` beyond its ~79 `m.mgr.*` calls. This is what keeps phase 1 from
being a pure refactor:

| Today, in `internal/tui` | Moves to | Note |
| --- | --- | --- |
| `discover.*` in 16 files (catalog, insights, connection picker, usage, skills, permissions panels, …) | server | It reads harness stores on the server's disk. |
| `git` in `diff_panel.go`, `file_picker.go`, `git_status.go`, `review_cmd.go` | server | Runs in the task's folder. |
| `shell_cmd.go` (`!cmd`) | server | Runs in the task's folder; output streams back. |
| `adapter.RunBtw` in `btw.go`, `catalog_insights.go`, `catalog_topics.go`, `catalog_connection.go` | server | Private harness runs. |
| `notify.go` `checkTaskAlerts` → `sendDesktopNotification` | server | Otherwise every window notifies. Windows keep only the in-app alert, and skip it when already viewing that session. |
| `peer_cmd.go`, `peer_view.go`, `remote_panel.go` (and the `store.PeerRecord` uses in `app.go`) | server, with the panels as views | The peer endpoint and phone link must outlive windows. |
| `adapter.NativeResumeCommand` ("open in native CLI") | window | Runs `claude --resume` and the like in your terminal. Local servers only; remote is a 0.4 question. |
| `attachments.go` clipboard image paste (`pbpaste`, `osascript`, `sips`) | window, then upload | The window reads the clipboard and sends the bytes; the server stores the attachment. |
| `copy_find.go` clipboard copy, `markdown.go` open URL | window | |
| `update_cmd.go` | both | Version checks stay in the window; self-update must restart the server (§8.4). |

The manager's own update signal is a *poke*: `Update{TaskID, Kind}`. The TUI then pulls
`Snapshot` / `SortedSnapshots` synchronously during `Update`/`View`. Over a socket that pull
pattern turns into round-trips on every render, so the client keeps a cache (§7.3).

## 6. Multiple windows, case by case

- **Change the model in one window.** The server records it and pushes the change; every window
  shows it straight away. There is one copy, so nothing can snap it back. (`ModelPending` still
  matters when a plain `claude` running in a terminal shares the session.)
- **Ask in window A, move to window B mid-turn.** B shows the same turn streaming, because it is
  watching the same process. From B you can interrupt, answer a permission prompt, or type a
  follow-up, which queues.
- **Type in both windows at once.** Drafts are per window. The first send runs and the second
  queues behind it.
- **Permission prompt or question.** It shows in every window viewing that session. The first
  answer wins; the server's push closes the prompt everywhere else. `RespondInput` already
  answers exactly the request its `RequestID` names, and rejects one that is no longer pending.
  The window protocol makes that id **required**: today an empty id means "whatever is showing",
  which is unsafe when two windows answer at once.
- **Unread.** Shared. Reading a session in any window marks it seen (`MarkSessionSeen` already
  lives in the manager).
- **Notifications and the terminal bell.** A window alerts (bell plus desktop notification)
  only when its terminal is unfocused (`notify.go`), and with several windows only the one
  focused most recently does (`AlertsHere`; the newest until one reports focus). So an event
  (needs input, turn finished, error) rings once, in the window where you were, which is
  where tmux or your terminal will flag it; and a focused window means you're looking at dxh,
  so nothing rings. Each window reports focus (`SetFocused`, replayed after a reconnect).
  - Done in step 6. Not done, from the first sketch: an in-app alert in a focused window
    showing another session, and a `dxh .` window counting only sessions in its folder (the
    window that alerts alerts for every session, so no event goes unrung).
- **`dxh .` in a project next to the main window.** Both list the same tasks; the filtered
  window just shows fewer. A session started in either appears in both (if it is in the folder).
- **Second plain `dxh`.** Before 0.3.0 it mirrored the first one's tmux screen. With a server
  it is simply another independent window. The mirroring, and the exclusive TUI lock behind it,
  are gone; the lock moved to the server (§8.1), and `--no-attach` is accepted and does
  nothing.

## 7. Protocol

### 7.1 Transport

- **WebSocket with JSON messages**, using `github.com/coder/websocket`, which `internal/remote`
  already uses.
- Locally it runs over a Unix socket, `~/.dxh/server.sock` (mode 0600), served by `net/http`
  the same way the bridge serves HTTP on `bridge.sock` today. In 0.4 the same messages go over
  TCP with TLS or over Tailscale, so remote attach is a different dialer, not a different
  protocol.

**Why not extend an existing protocol as-is:**

- **The bridge** (`internal/bridge`) is request/response HTTP for agents calling `dxh mcp`. A
  window needs a long-lived stream with server push. The bridge stays as it is, but the server
  now serves it.
- **The phone protocol** (`internal/remote`) already makes the phone a thin client over about
  35 manager operations, including `send_prompt`, `respond_input`, `cancel_turn`,
  `send_queued_now`, `cancel_queued`, `set_model`, `set_permission`, `switch_harness`,
  `create_task`, `kill_task`, `mark_seen`, `mark_unread`, `quick_park`, `load_parked`,
  `save_note`, `toggle_folder_pin`, `get_usage`, `read_file` and `refresh`. It is wrapped in a
  relay envelope with end-to-end encryption, and it pushes phone-shaped summaries.
- **Decision (revised while building phase 1):** the window protocol names calls after the
  `backend.Backend` methods, with **named arguments** (the parameter names in `backend.go`).
  - The phone's action vocabulary stays the phone's. Mapping all 86 window calls onto it would
    add a translation table with no client that needs it yet.
  - Later the remote agent becomes a translator from this protocol to the phone's, instead of a
    second caller of the manager.
  - The connection is direct, without the relay envelope or encryption, and pushes
    full-fidelity state.

### 7.2 Handshake and identity

Every frame is one WebSocket message holding one JSON object with a `type`
(`internal/backend/socket.go`):

| `type` | Direction | Carries |
| --- | --- | --- |
| `hello` | window → server | first frame: protocol, client, dxh version, scope, and the window's `env` (§8.5) |
| `welcome` | server → window | protocol, dxh version, server id, identity, draining; or `refused` with the reason, then the server closes |
| `call` | window → server | `id`, `method`, named `args` (§7.3) |
| `result` | server → window | `id`, `results` or `error`; results come back in any order |
| `cancel` | window → server | `id` of a call the window gave up on; the server cancels its context |
| `update` | server → window | a batch of `{task_id, kind}` changes, coalesced |

Frames of a type the receiver doesn't know are ignored, so either side can grow.

Each connection starts with a hello exchange:

```json
→ {"type":"hello","protocol":1,"client":"window","dxh_version":"0.3.0","scope":"/Users/…/tllm"}
← {"type":"welcome","protocol":1,"dxh_version":"0.3.0","server_id":"…","identity":{"user":"local:501"}}
```

- Identity comes from the connection: locally, the peer's user id read from the Unix socket;
  only the server's own user (or root) is let in. Remotely in 0.4, a token or key.
- The server stamps the acting identity on every command it applies, and on the events it
  records. That gives later team accounts an audit trail from day one.
- `scope` is advisory. The server may use it to push less, but a client's filter is never a
  security boundary in 0.3.0.

### 7.3 State sync: pushed changes, a read cache in the window

- The server pushes **what** changed: an update per session and kind, coalesced, never dropped.
  The window keeps a cache of what it reads, and those updates invalidate it. The status of
  step 4 (§11.1) has the details and the measurements.
- The TUI reads synchronously, as it reads the manager today. A read the cache answers never
  touches the socket; a miss is one round trip over a Unix socket.
- **The session list** is kept by row. An update about a session marks its row, which the next
  read refreshes alone.
- **Timelines** can be long. A session the window reads whole is kept and patched: the window
  names the snapshot it holds by a token the server gave it, and the server sends what changed
  since. That is usually new items, plus the text added to the item being streamed. A token the
  server no longer has gets the whole timeline.
- A full mirror (the server pushing state, not just which state changed) wasn't needed: with
  the list by row and the open session patched, an attached window costs about what an
  in-process one does.
- **Calls** are request/response with an id (`internal/backend/wire.go`):
  `{"type":"call","id":7,"method":"SetTaskModelEffort","args":{"taskID":"t_1","model":"fable","effort":"xhigh"}}`,
  answered by `{"type":"result","id":7,"results":[…]}` or
  `{"type":"result","id":7,"error":{"code":"turn_running","message":"…"}}`.
  - Each call runs in its own goroutine on the server, so a slow one (a fork, a peer view
    waiting for its next frame) holds up nothing else.
  - A call's result goes out after every update added before the call returned: the writer
    takes the connection's queue synchronously (`UpdateQueue.Take`) before each result. A
    window that acts on a result, or caches what it read, has already heard of every change
    behind it.
  - Arguments are named so the protocol can grow. A missing argument is its zero value, so a
    method can gain a parameter without breaking older windows. An unknown argument is
    rejected, so a newer window's request is never half-applied.
  - Error codes keep the identity of the sentinels windows test with `errors.Is`.
  - Results of commands never carry state. The state arrives through the push, so every
    window, the sender included, follows one path.

### 7.4 Versioning

- `protocol` is an integer. The server accepts its own version and the previous one.
- `dxh_version` is informational, except that it drives the upgrade flow in §8.4.

## 8. Server lifecycle

### 8.1 Starting and the single owner

- The socket sits next to the DB: `<db dir>/server.sock` for a database named `dxh.db`, so
  `~/.dxh/server.sock` by default. A database with any other name gets
  `server-<hash of its name>.sock` (and its own `server-….log`), so two databases in one folder
  never share a server (0.3.1; 0.3.0 used `server.sock` for every database in a folder). A
  window started with `--db /tmp/x/dxh.db` (tests, real-run checks) therefore gets its own
  server and never touches the real one, as the isolated `bridge.sock` works today.
- The hello names the database the window wants, and a server refuses a window for another one
  ("this dxh server serves …"), so even a socket left over from 0.3.0 can't attach a window to
  the wrong database. A window or server before 0.3.1 checks nothing.
- A window dials the socket. If nothing answers, it runs `dxh _server --spawned`
  detached (new session, stdio to `server.log` next to the database), then retries the dial
  for up to 20 seconds. A window that loses its server runs the same connect-or-start.
- Since 0.3.0 every window attaches; no window opens the database itself, and windows take no
  lock. The server takes the lock file older dxh windows took, `<db>.lock` (flock,
  `acquireServerLock`), and holds it for its lifetime.
  - If two windows spawn servers at once, the loser fails the flock and exits, and both windows
    dial the winner.
  - Exactly one process ever owns the DB.
  - A pre-0.3 `dxh` started while a server runs fails the same flock. The server's lock record
    has no tmux pane, so the old binary can't mirror one, and it exits with its "already
    running" message instead of racing. (An old `dxh .` still runs on its own scoped DB, as it
    did; §9.)
  - The other way round, a window started while an older `dxh` holds the lock gets the
    spawned server's exit at once and names that dxh by pid and tmux session: quit it, or
    `/reload` it into this dxh (`spawnFailure`).
- The spawned server drops `TMUX` and `TMUX_PANE` from its environment before writing the lock
  record. Otherwise it would record the spawning window's pane (`currentTUILockOwner` reads
  both), and an old binary would `switch-client` into that window.
- A stale socket file (nobody accepting) is replaced, as `bridge.Start` does today.
- The server also serves `bridge.sock` and sets `DXH_BRIDGE_SOCK` for the harnesses it spawns,
  so `dxh sessions/read/send/spawn` and agent-to-agent messaging work with no window open.

### 8.2 Staying alive and exiting

- The server stays up while any window is connected, the phone link or the peer listener is
  on, any turn is running or starting, any prompt is queued or waiting on the user, any harness
  still has background work (`hasBackgroundWorkLocked`), paused work is being picked up, or a
  bridge call (`dxh send --wait`, say) is being served.
- With none of those, it exits after **10 minutes** (`DXH_SERVER_IDLE` or `--idle`; `0` means
  stay up for good, for always-on machines). Nothing is lost when it does: sessions revive by
  id (§8.6).
- `dxh server stop` drains first: it refuses new prompts, waits for the work in flight to
  finish, and tells windows the server stopped. `--now` interrupts. `restart` drains the same
  way and runs the server again. `status` says what it is doing. None of them starts a server.

| How it goes | Work in flight | Queued prompts | Windows |
| --- | --- | --- | --- |
| idle exit | none, by definition | none | none attached |
| `stop` | waits for it: turns, queues, answers owed to a harness, background work, bridge calls | run out | end ("stopped") |
| `stop --now` | recorded as stopped, for the user to pick back up (`/reload`), as a deliberate quit of the old TUI was | lost | end ("stopped") |
| `restart` | waits for it, as `stop` | run out | wait a moment, reconnect |
| `restart --now` | picked back up by the next server at once | lost | wait a moment, reconnect |
| upgrade | waits for the first idle moment (§8.4) | run out | start the newer server |
| SIGTERM, SIGINT | picked back up on the next start | lost | start a server at once |
| crash, `kill -9` | picked back up on the next start (the in-flight journal) | lost | start a server at once |

Queued prompts live in memory only, so the rows that interrupt lose them.

### 8.3 Crashes

- If the server dies, its harness children die with their pipes. The next window starts a new
  server.
- The existing interrupted-work machinery (`bg_interrupted.go`, `ResumeAfterReload`) resumes
  what was in flight, exactly as a dxh restart does today.
- Windows show "server restarting", reconnect, and keep their view state.

### 8.4 Upgrades without killing turns

When a window of a newer dxh finds an older server, it asks it (control `upgrade`) to leave
for the newer dxh at its first moment with no work in flight:

1. **Server idle:** it leaves at once, telling windows it is upgrading. The window that asked
   starts its own binary at once; the other windows give it the grace (3 s) and then reconnect
   to it, starting one themselves only if none came. Asking is enough to count as the one that
   asked: an idle server leaves before the window has read its answer.
2. **Server busy:** it refuses nothing meanwhile and leaves the same way once the work in
   flight is done (the drain gate closes with its last check, so no turn starts on the way
   out). The window that asked shows "update waiting" in its header.
3. **No window attached when the moment comes:** it runs the binary on disk again instead, so
   a server kept up for a phone isn't left gone.
4. **Protocol too old for the window:** not handled yet. There is only protocol 1, and a server
   accepts the protocol before its own. When protocol 2 comes, a refused window should ask the
   same way over the control endpoint (plain HTTP, protocol-free) and wait.

A window asks each server once, never a server as new or newer, and at most three servers in
all, so a newer window whose own server keeps losing the race to older windows' can't keep
asking.

`dxh update` (self-update), `dxh update --rollback` and a peer's update replace the binary at
the server's own path, so they ask it to restart (`restart`, when idle) instead: it runs that
binary again at its first idle moment, refusing nothing meanwhile. If the binary on disk is now
a dxh that doesn't run a server (a rollback past 0.3.0), it stops instead, and its windows
close with the stopped message; the old dxh then opens the database itself. A window that
installed the older dxh itself (`/update 0.2.x`) or reloads into one asks its server the same,
says it waits, and execs the old dxh once the server has gone and its lock is free (Ctrl-C
leaves it): started at once, the old dxh would find the lock held and exit.

A binary replaced at the same version (a local build, `go install`) looks no newer, so nothing
asks the server to move: run `dxh server restart` to switch to it.

`/reload` re-execs only the window, keeping its view state as today (`EnvReloadTaskID`). If
the binary on disk is now newer than the server, the reloaded window then runs the flow above.
`ResumeAfterReload` and `SetResumeAfterRestart` become server-restart concerns only.

### 8.5 Settings and the environment harnesses run with

Model, effort, permission mode and harness are per-session settings on the server. Any window
can change them, and the harness follows: live where the harness supports it, otherwise at its
next launch, which is how `SetTaskModelEffort` works today.


**Rule:** a harness runs with the environment of the window that last drove its session, as it
did when each window ran its own harnesses: that window's `PATH`, API keys and proxy settings.

- Each window sends its environment in the hello. The server drops the variables that name the
  window's own tmux pane or dxh session (`TMUX`, `TMUX_PANE`, `DXH_TASK_ID`,
  `DXH_SESSION_NAME`, `DXH_TASK_TOKEN`, `DXH_BRIDGE_SOCK`) and keeps the rest in memory only.
  It is never logged or written to the database.
- Creating, prompting, compacting, forking, switching harness or changing a session's model or
  permissions from a window records that window's environment on the session
  (`internal/host/launch_env.go`; a test keeps the list of such commands complete). An empty
  environment never replaces one.
- Launches with no window behind them reuse what the session has: the queue, a relaunch, the
  phone, a peer, a message from another session. A sub-agent or local fork without its own runs
  with its parent's or source's.
- The harness binary is looked up along that environment's `PATH` first, so a `claude` from
  nvm or a virtualenv is found. The server's own variables for the session (`DXH_TASK_ID`, the
  bridge socket and token) go on top, and `PWD` names the session's folder.
- It applies at the session's next launch: a harness already running keeps what it started
  with.
- What dxh itself reads from the environment stays the server's: discovery, usage and model
  lists, git, `DXH_REMOTE_URL` and the like. `dxh server restart` picks up a change. Native
  resume (Ctrl+O) and the "not installed" check run in the window, with the window's own.
- With nothing recorded, the harness gets the server's environment, which is that of the window
  that started the server. That covers sessions resumed automatically after a server restart,
  until a window drives them again.
- codex shares one app-server daemon across sessions (and with the native `codex`), which keeps
  the environment it started with; dxh's `codex app-server proxy` gets the window's.

### 8.6 What the server keeps alive

The server doesn't need to keep a harness running for a session to exist. All three harnesses
resume a session by its id:

| Harness | How dxh revives a session today |
| --- | --- |
| claude | `claude --resume <id>` (`claudeLaunchArgs`) |
| codex | `thread/resume` on the app-server (`codex.go`) |
| agy | `session/resume`, with `session/load` as the fallback (`agy.go`) |

dxh already relies on this: to apply a new model or permission flags, it closes an idle Claude
process and relaunches with `--resume` on the next prompt.

A harness process has to stay alive only while something lives inside it that the files don't
hold:

- **A running turn.** The model call, tool execution and streaming exist only inside that
  process and its pipes. Interrupting or answering it is only possible through them.
- **A pending permission prompt or question.**
- **Background work the harness started** (background shells, subagents).

That is the server's actual job: be the single owner of the live part of a session, so that any
window can watch, steer, answer or stop it, and so that two processes never resume the same
session at once and write two diverging histories into one transcript. Between turns, a warm
process is only an optimisation: the next prompt skips startup and MCP server launch.

**Not in 0.3.0:** closing a harness process once its session has been idle (no turn, prompt or
background work) for a while, say 30 minutes, and reviving it by id on the next prompt. That
would keep memory flat with many sessions open. For now a harness process lives as long as it
did in the old TUI: until something relaunches it or the server exits, and the server's own
idle exit (§8.2) bounds that.

Without a server, windows could revive sessions by id themselves and take turns with a lock on
each session. That fails the case that started this: the window that didn't start the turn
couldn't see it stream, answer its permission prompt or stop it, and closing the starting window
would kill the turn.

## 9. Folder scope and the old scoped databases

`dxh .` keeps its meaning: a window filtered to one folder and its worktrees, with new sessions
defaulting there. It stops having its own database (`~/.dxh/scoped/<slug>-<hash8>/dxh.db`).

What exists is decided by the file system, so migration is small. The server brings each
scoped DB into the main one once (`cmd/dxh/scoped_import.go`, `store.ImportScoped`):

1. **When:** at every start, before the manager reads the main DB (it reads it only then), and
   only by a server whose lock on the main DB the kernel confirmed. Only the default database
   takes them: an older `dxh .` derived its scoped DB from the default path, and a `--db` window
   never had any (0.3.1; 0.3.0 also imported them into a `--db` database in `~/.dxh`). A scoped DB marked as
   imported is skipped unless its files changed since (an older dxh, after a rollback, wrote to
   it); then it comes over again, which changes nothing already brought over.
2. **Still open:** each scoped DB's lock is held for its whole import. One an older dxh still
   has open is left byte for byte as it is, and the log names that window's pid. Once it is
   free (a window attaching checks, and the server looks every 30s by itself), the server
   restarts once idle and brings it over then.
3. **Safely:** the main DB is first backed up to `<db dir>/backups/` (only when there is
   something to import; if the backup fails, nothing is imported, and if nothing came over the
   backup is removed, so a scoped DB that keeps failing doesn't add one per start). The scoped DB is read
   through a read-only connection into a copy with `VACUUM INTO`, so what only its
   write-ahead log holds comes too. The copy is opened once to bring its schema up to date (an
   older dxh may have written it), merged in one transaction together with the mark, then
   deleted. A failure is logged, leaves the main DB as it was, and that DB waits for the next
   start.
4. **What comes over:** sessions are matched by any run's harness and native session id (or
   the same task id, when this runs again).
   - A session the main DB already has keeps everything there: name, model, settings,
     parent. When the user had named it differently in the scoped window, a note on it says
     so.
   - A session the main DB lacks comes over with its runs, its parent link mapped to whichever
     session it now is. Its events don't: opening it reads its transcript. A session that never
     started comes over only if it holds a handoff waiting for its first turn.
   - Seen and pinned marks merge by session key: the later seen time, and either pin.
   - Notes and parked discussions come over, pointing at the sessions here (saved drafts were
     notes already).
   - Work the scoped window paused (a `/reload`, a quit) or lost (a crash) joins the main DB's
     journals under the sessions' ids here, so the server picks it back up as its own. What the
     main DB already has for a session wins.
   - **Not:** other settings, the phone link, peers, usage.
5. The old scoped DB files are **left in place**. Nothing is deleted.
6. **A known rough edge:** an old `dxh .` that `/reload`s into this dxh passes its open session
   in `DXH_RELOAD_TASK_ID` under its scoped task id. If the import matched that session to one
   the main DB already had, the id is the scoped one, which the server doesn't know, so the
   window opens on the catalog instead of the session. Nothing is lost; the session is in the
   list.

## 10. Effects on existing pieces

- **`fork-and-peers.md`.** Peers stay peer-to-peer *between machines*. Each machine's peer is
  now its `dxh server` rather than whichever TUI holds the DB lock. Its non-goals "not
  client/daemon" and "not a headless daemon mode" are replaced by this document. An always-on
  Mac mini runs `dxh server` (launchd) instead of a TUI kept alive in tmux.
- **Phone / PWA.** The host side of the phone link (`internal/remote` agent) moves into the
  server, so the phone works with every window closed. The relay (`dxh relay`) is unchanged.
- **Bridge.** It is served by the server. `ErrBridgeInUse` and the private-socket fallback are
  still there, but with one owner per database they have nothing left to guard against.
- **tmux mirroring and the TUI lock.** Removed (§6); the flock moved to the server (§8.1).
- **`dxh status`** (for the tmux status bar). Unchanged: it reads the status file the manager
  writes (`DefaultStatusPath`), and now the server writes it.

## 11. Phases and versions

| Phase | Work | Release |
| --- | --- | --- |
| 1 | **Interface between TUI and manager.** Define a `Backend` interface covering the TUI's manager calls, with reads served from a cache in the window (§7.3). Move the server-side work out of `internal/tui` (§5.1) behind it. In-process implementation only; no behaviour change. | internal |
| 2 | **Socket transport.** Run `dxh server` and the protocol over `server.sock`, and give windows the socket-backed `Backend`. Hidden behind `DXH_SERVER=1` and dogfooded with two windows side by side. | internal / prerelease |
| 3 | **Default on.** Auto-start, lifecycle (§8), upgrade drain, scoped DB migration (§9), the `dxh relay` rename with the deprecated alias, and moving the phone link and peers into the server. Remove the TUI lock and tmux mirroring. | **0.3.0** |
| 4 | Remote attach: `dxh connect <host>`, TLS/Tailscale, token auth, remote "open in native CLI". | 0.4 |
| 5 | Team accounts: identities, per-user permissions, audit, isolation. | later |

**Decided:** 0.3.0 is the whole migration, phases 1–3, including moving the phone/PWA link and
peers into the server. No 0.3.0 without them.

### 11.1 Phase 1 in detail: the `Backend` contract

**Inventory.** Made by compiling `internal/tui` with `Model.mgr` turned into an empty interface,
not by grep. The TUI calls **86** distinct `Manager` methods (two more only in tests). Beyond
those calls:
- `NewModel`, `catalogAskSources` and `rankCatalogSources` take a `*manager.Manager` directly.
- `peer_cmd.go` and `remote_panel.go` hand it, or its `Store()`, to `peer.StartServer`,
  `peer.ForkToPeerWithClient` and `remote.StartAgent`.

Each method falls in one of five buckets:

| Bucket | Methods | Becomes |
| --- | --- | --- |
| **Mirror reads** | `Snapshot`, `SnapshotMeta`, `SnapshotIfTimelineChanged`, `SortedSnapshots`, `SessionMeta`, `Counts`, `FindTaskByNameOrID`, `BackgroundWork`, `OpenSessions`, `Setting`, `SettingKeysWithPrefix`, `Theme`, `BackgroundFirst`, `SubagentGCHours`, `RemoteConfig`, `ProviderPermissions`, `ProviderUsageSnapshot`, `ListParked`, `GetParked`, `PinnedFolders`, `ArchivedFolders`, `AllLinkedNativeKeys`, `IsKilledNative`, `SnapshotRows` | Answered from the window's cache, which the server's updates keep current (§7.3). |
| **Commands** | create: `CreateTask`, `CreateTaskWithOptions`, `CreateFreshTask`, `CreateTaskFromParked`, `SpawnSession`, `SpawnParallelInDir`, `SpawnSideSubagent`, `ForkTask`, `ImportSession`. turns: `SendPrompt`, `SendPromptWithAttachments`, `SendPromptNowWithAttachments`, `SendPromptForceWithAttachments`, `SendQueuedNow`, `PopQueuedPrompt`, `CancelTurn`, `RespondInput`, `CompactTask`, `SyncHistory`, `SendAgentMessage`. settings: `SetTaskModelEffort`, `SetPermissionMode`, `TogglePermissionMode`, `SwitchHarness`, `SaveSetting`, `SetTheme`, `SetBackgroundFirst`, `SetSubagentGCHours`, `SetProviderPermissions`, `SetRemoteConfig`. organising: `RenameTask`, `KillTask`, `SaveNote`, `UpdateNote`, `AddSystemNote`, `QuickPark`, `ParkTask`, `LoadParkedIntoTask`, `DeleteParked`, `MarkSessionSeen`, `MarkSessionUnread`, `DismissSessionQuestion`, `ToggleSessionPin`, `ToggleFolderPin`, `ToggleFolderArchive`. other: `GCWorktrees`, `DetachForNative`, `RefreshUsage` | Request/response. State changes come back only through the push (§7.3). |
| **Per-window state** (single-valued today, so two windows would fight) | `SetOpenTask` (one value guards a session from the sub-agent sweep), `LoadOlderHistory` / `TrimTimelineWindow` / `HasOlderHistory` (one shared in-RAM window: one window loading older turns grows it for all, another trimming evicts what the first scrolled to), `TakeSubagentGCNotice` (the first caller takes the toast and the rest miss it), `Updates` (one channel) | Per connection: the sweep spares the union of every window's open sessions, timeline pages are requested per window, the notice becomes a broadcast event, and each connection has its own subscription. |
| **Server-owned services** | `Store()` (peer records and peer settings in `peer_cmd.go`), `peer.StartServer` (gated on `hasExclusiveLock`), `remote.StartAgent` (phone link, started from `remoteAutostartCmd` in `Init`), `DiscoverProvider` plus the catalog scan in `Init`, `catalogAskSources`, `discover.FetchModels` in `Init`, the usage fetch, and the git / shell / `/btw` / notification work in §5.1 | Run in the server and start with it, not with a window. The panels become views with commands. |
| **Test-only or obsolete in a window** | `SetAdapterFactory`, `SweepIdleSubagents` (tests). `OwnsJournal`, `SetResumeAfterRestart`, `ResumeAfterReload`, `PendingAutoResume`, `InterruptedWork`, `InterruptedSessions`, `ReloadBlockingSessions`, `ReloadBlockingSessionNames` (exist because `/reload` restarts harnesses today) | Stay in tests. The reload set becomes part of `dxh server restart` and its drain (§8.4). A window's `/reload` no longer needs it. |

**Things that don't survive a wire as they are**
- **`context.Context` parameters** (`ForkTask`, `DiscoverProvider`, `ImportSession`,
  `SendAgentMessage`, `GCWorktrees`, `SyncHistory`, `LoadOlderHistory`). They become call
  deadlines plus a `cancel` message for the call's id.
- **`discover.Options.CwdMatch` is a func.** It is replaced by data (a folder prefix) that the
  server turns back into the func.
- **`discover.Session.probedModTime` is unexported.** Only `RefreshSessionsFromDisk`
  (`peek.go`) reads it, as a cache. Losing it on the wire just means one extra re-read.
- **Sentinel errors the TUI tests with `errors.Is`** (`manager.ErrTurnRunning`,
  `manager.ErrExternalSessionActive`). They travel as error codes and are mapped back to the
  same sentinels on the client.
- **Dropped pokes.** `notify` sends to `m.updates` and to every `SubscribeUpdates` channel with
  a non-blocking `select` (`manager.go` ~975–991). A full buffer silently drops the poke, and
  a lagging window's mirror would go stale without knowing. Each connection instead keeps a
  **dirty set** (task ids and kinds) plus one wake-up signal. Its writer drains the set, so
  updates coalesce and are never lost. As a backstop, every push carries a server revision;
  a client that sees a gap resyncs in full.
- Everything else crossing the boundary (`TaskSnapshot`, `TimelineItem`, `core.*`,
  `ForkRequest`/`ForkResult`, `SpawnRequest`, `GCResult`, `InterruptedWork`) is exported data
  and round-trips through JSON. A test enforces this by walking every type in the interface.

**Proving it before any socket exists.** The TUI test suite runs against two `Backend`s:
- **direct:** the in-process manager;
- **loopback:** every call, result and update goes through JSON encoding and an in-memory pipe.

If loopback passes, phase 2 is only transport.

A second test fails if `internal/tui` imports `manager`, `store`, `adapter`, `peer` or
`remote` directly, or uses `discover` for anything but static tables.

**Slice order**, each kept green with `go vet` and the TUI tests on both backends:
1. Mirror reads.
2. Commands.
3. Per-window state.
4. Services, with git, shell and `discover`.

**Status (step A, done):** `backend.NewLoopback` and `DXH_TEST_BACKEND=codec` (`make
test-backends`, and a CI step). The TUI suite passes with about 24k calls over 69 methods
going through JSON. `TestEveryBackendTypeSurvivesTheWire` covers every parameter and result
type of all 85 methods.

What this does **not** prove yet:
- **The update stream.** It is passed through unencoded.
- **Anything asynchronous.** The loopback answers synchronously.

**Status (step 1, done):** `internal/host` opens the database, the manager and the bridge, the
same way for `runTUI` today and for `dxh server` later. It also runs the phone link and the
peers: the listener, relay-tunnelled peers, pairing, fork-to-peer, pull, peer views and a
peer's `/peer update`. The window reaches them only through the `Network` group of `Backend`
(`RemoteState`, `RemoteStart`, `PeerEntries`, `PeerFork`, `PeerViewNext`, …), so they cross the
JSON loopback like everything else. Peers are named by their `PeerEntry` name, or by a
`PeerRef` pinned when the `/fork` modal opened, so a fork never lands on a peer that took the
name since. Peer credentials never reach a window. `localManager()` is gone; the boundary test
now rejects any `store` or `host` import and any `LocalManager` call in `internal/tui`. The
window hears about phone-link and peer changes through the update kinds `remote` and `peers`.
**Status (step 2, done):** each window has its own connection, `host.Conn`, made by
`Local.Connect()`. `Conn` is the `Backend`. The shared groups go straight to the host, and every
`PerWindow` method is declared on `Conn` itself, so a per-window method added later doesn't
compile until it has a per-connection answer. Per window now:
- **Updates.** `manager.Watch` calls each connection without ever dropping. The connection
  keeps a set of (session, kind) its window hasn't been told about and hands them over as the
  window reads, so a slow window gets every change, coalesced.
- **Open session.** The manager keeps one per window (`SetOpenTaskFor`), and the sweep spares
  all of them.
- **Sweep notice and peer reloads.** Each connection keeps a cursor that starts at "now", so
  every window gets each notice and each reload once, and a new window never gets old ones.
- **Older history.** A hold, not real paging: a window that loaded older turns holds that
  session, and another window's trim leaves it alone until the holder trims it or closes.
  Step 4 chose a read cache, so the hold stays: the server keeps one in-RAM timeline per
  session, and per-window pages would mean per-window timelines on the server.
- **Peer views.** They moved into `PerWindow`. A view belongs to the connection that opened it,
  other connections see it as closed, and it closes with its connection.
- **Phone default session.** It follows the window that alerts (step 6): that window's
  `SetOpenTask`, and on focus or when the alerting window closes, the session the window
  that alerts now has open.

Four two-window tests (`internal/tui/multi_window_test.go`: a model pick, a cancel from the
other window, a permission answered in the other window, older turns surviving the other
window's trim) fail on step 1's code and pass now, directly and through the JSON loopback.
`TakeReloadRequest` is still polled on every tick; on a socket that should become a pushed
event.

Known gap: the hold protects only the window that loaded the older turns. A second window
scrolled up into those same turns loses them when the loader trims. Real per-window pages
(step 4) fix that.

**Status (step 3, done, behind `DXH_SERVER=1`):** windows can attach to a server over a socket.
- **`dxh _server [--db path]`** is hidden and becomes `dxh server` at the flip (`dxh server` is
  still the relay). It:
  - drops `TMUX`, `TMUX_PANE` and the `DXH_TASK_*` / `DXH_SESSION_NAME` / `DXH_BRIDGE_SOCK` it
    may have inherited;
  - takes the database lock, with a lock record that says it is a server, so a window or a
    second server started meanwhile is told to attach instead;
  - opens the host, starts the owner's work and the network, and picks up paused work by
    itself (`Host.ResumePausedWork`);
  - serves windows on `<db dir>/server.sock`, mode 0600, after checking each peer's user id.
    A socket path over 103 bytes is refused with a hint to use a shorter `--db`;
  - on SIGTERM or SIGINT, marks the exit unclean (stopped turns resume next start), disconnects
    every window and stops.
- **A window with `DXH_SERVER=1`** dials the socket and takes no lock and no host. `dxh .`
  attaches to the same server, on the main database, and filters to the folder. With no
  server running it says how to start one (auto-spawn is step 6). If the server goes away,
  the window keeps going and reconnects (step 5).
- **Transport** (`internal/backend/socket.go`, `dial.go`):
  - A disconnect cancels every call the window still had running and closes its `host.Conn`,
    which releases its views, holds and open session.
  - A panic inside a call fails that call, not the server.
  - Each connection has one writer.
  - Both ends queue updates in a `backend.UpdateQueue` (lossless, coalescing), so neither
    side's reader ever waits on the other side's consumer.
  - `Client.Stats()` counts calls and bytes per method, for step 4's measurement.
- **A remote window's `/reload` restarts only that window.** On `Local.ConnectRemote`
  connections:
  - `OwnsJournal` is false;
  - `ReloadBlockingSessions` is 0, so a running turn doesn't trigger the "will pause & resume"
    prompt;
  - `SetResumeAfterRestart(true)` doesn't flag the server's next shutdown. It marks work an
    earlier quit stopped for pickup, and the server picks it up at once, so the "⏸ Work
    stopped by restart · /reload" hint still does what it says.
  `TestRemoteWindowReload*` cover each of these, with an in-process window as the control.
- **Calls that outlive their window** (a socket that dropped mid-call) can't leave an open
  session or an older-turns hold behind: `Conn.Close` marks the connection gone under the
  hold lock, and `SetOpenTask` / `LoadOlderHistory` check it there.
- **`DXH_TEST_BACKEND=socket`** runs the TUI suite with every window on its own server over a
  real Unix socket (`make test-backends`, and a CI step). `TestBackendModeIsWired` fails if a
  mode isn't actually in use.
- **Real run** (temp database and HOME, private tmux):
  - two windows attached, one of them `dxh .`;
  - marking a session seen in one showed in the other within two seconds;
  - `/reload` in the folder window detached and reattached it with its folder, while the
    server kept running;
  - a second server and an in-process window on the same database were both refused, pointing
    at the server;
  - stopping the server ended the window with "lost the connection to the dxh server (the
    server stopped)", and both sockets were removed.
- **For step 6:** a peer's `/peer update` installs the new binary and re-execs the attached
  windows, but the server keeps running the old one. The upgrade drain (§8.4) has to cover it.
- **Done in step 7:** hello's `env`. Windows send their environment, and the commands that can
  start a harness record it on the session (§8.5).

**Status (step 4, done): a read cache, with the list kept by row and the open session
patched.** Measured with `TestMeasureAttachedWindowTraffic` (`DXH_MEASURE=1`): an attached
window driven the way Bubble Tea drives it (a tick every 120 ms, every update delivered, a
render after each message), 200 sessions, a 300-exchange session open, then a turn streaming
30 deltas a second of 40 bytes each, so the message reaches 24 KB. CPU is the test process,
server and window together.

| Window | Cache invalidated per update (`110b375`) | Now | In-process window |
| --- | --- | --- | --- |
| idle | 113 KB/s, 1.8% CPU | **20 KB/s, 0.6%** | 0.8% |
| streaming | **9.5 MB/s, 22.6% CPU** | **64 KB/s, 7.5%** | 6.1% |

The first version invalidated whole reads. That looked fine on one real session (~25 KB/s
idle) but not at scale: every delta dropped the 200 KB session list (refetched 30 times a
second), the open session's whole timeline, and `LastAssistant`, which holds the whole growing
message, three times over.

- The socket client answers the `Reads` group from a cache (`internal/backend/cache.go`). An
  update about a session drops that session's reads and every read that isn't about one
  session; an update about no session drops everything. Invalidation happens in the reader
  goroutine as each update arrives, before the window hears of it. A read that may predate an
  update that arrived while it was in flight isn't stored. Entries expire after 2 s, as a
  backstop for a change that doesn't notify.
- **The session list is kept as rows.** An update about a session marks only its row. The next
  `SortedSnapshots` refreshes the marked rows (`SnapshotRows`) and sorts with the server's
  comparator (`manager.SortSnapshots`, which now breaks ties by ID). The whole list is read when
  an update names no session, and every 10 s as the backstop.
- **A session read whole is kept as a view and patched** (`TimelineSince`,
  `internal/backend/timeline.go`). Each window's connection remembers the last snapshot it sent
  for up to 8 sessions, under a token. The window names the token it holds; the server diffs
  against that snapshot only if the token matches, and otherwise sends it whole. A patch keeps
  the first K items, can extend item K's text by a suffix (the delta), then sends the rest.
  `LastAssistant` and `LatestThought` travel the same way, as what they gained. Front trims,
  older-history loads and resets send the whole timeline. The client never writes into a
  timeline it has handed out. `Snapshot`, `SnapshotIfTimelineChanged`, and a viewed session's
  `SnapshotMeta` and list row all come from its view. Views expire after 2 s like everything
  else; a view's refresh costs about 1.3 KB.
- The pixel scene and `activeTaskCwd` read `SnapshotMeta` on every frame instead of the whole
  `Snapshot`.
- **Verify mode** (`Client.VerifyCache`, on in `DXH_TEST_BACKEND=socket`) checks every hit
  against the server and fails the run when the two differ with no update to explain it. Only
  an update that drops that very read counts as an explanation (for a session's read, one about
  that session or about none). It also checks lists built from rows and patched views against
  the whole reads. Breaking `ApplyTimeline` made it report 642 stale reads. No TUI test streams
  text between reads, so `TestSocketWindowFollowsAStreamingSession` (`internal/host`) covers
  the grow path: 60 deltas, a thought and a tool, every read compared, about 1.8 KB per patch
  against a 20 KB session. Breaking the grow path, or the text growth, fails it.
- Missing notifies found by verify mode, the streaming test and a read-through of `Commands`,
  all fixed. Each was a change other windows, and the phone, saw late:
  - settings never notified: `SaveSetting`, `SetTheme` and `SetRemoteConfig` now send a
    `settings` update (the phone link ignores it), and `SetSubagentGCHours` stores the new
    value before telling anyone;
  - `TrimTimelineWindow` didn't notify;
  - a handoff's git status, appended a moment after the handoff, didn't notify;
  - a session's snapshot counts its sub-agents' running work, but a sub-agent's change only
    notified the sub-agent. `notify` now also notifies every session above it
    (`Manager.ancestors`, from a parent index kept beside `m.tasks`). The phone link already
    did that walk itself, the peer stream rebuilds on any update, and the TUI decides from
    snapshots, so nothing mistakes a sub-agent's update for its parent's own event;
  - killing a sub-agent unlinked it from its parent before notifying, so the parent never
    heard;
  - a harness coming up (`Live`, `NativeID`) didn't notify;
  - `SpawnSession` named the session after the create notify, and didn't notify again.
- Not done: `TakeReloadRequest` and `TakeSubagentGCNotice` are polled (under 0.5 KB/s).

**Status (step 5, done): a window lives through its server going away.**
- The socket client reconnects by itself (`internal/backend/dial.go`). It redials 100 ms after
  the drop, backing off to once a second, and keeps the same `Client` and update queue, so
  the window never notices a new connection. `Done` closes only on `Close`, or when a server
  refuses the window (`RefusedError`; trying again wouldn't help). A server too old for the
  window is step 6's upgrade flow.
- **Cut off,** reads answer with what the window last saw: the list's rows, the session views,
  and every other read's last answer (at most 2000 kept). That covers a read in flight when
  the link drops, too. Commands fail at once with `ErrReconnecting`, which the window doesn't
  log per call.
- **Back,** the cache starts over in the same step that installs the new link: the server
  that patched the window's sessions may be a new one. The client tells the new connection
  which session the window has open (`SetOpenTask`), and the window gets a `connection`
  update. Everything else per window starts over with the connection: older-history holds
  and peer views end with it, and the sweep and reload cursors start at "now".
- **The window** (`internal/tui/reconnect.go`) shows "⟳ Reconnecting to the dxh server… Ns"
  as its top line. Enter keeps the draft and says why instead of sending (slash commands and
  `!` shell lines still run). A send cut off mid-way puts the draft back. Once back, it
  forgets its rendered timeline (a restarted server's revisions start over) and refreshes the
  phone link, peers and usage.
- Tests:
  - `TestSocketDisconnects` and `TestSocketRefusalEndsTheWindow` cover the contract;
  - `TestSocketWindowFollowsAStreamingSession` restarts the server mid-stream and keeps
    comparing every read;
  - `TestWindowKeepsItsViewAndDraftWhileCutOff` drives a Model through a restart. Breaking
    the fallback or the draft guard fails it.

**Status (step 6, done): the server's lifecycle.**
- **Connect or start** (`backend.DialSpawning`, `cmd/dxh/server_spawn.go`). One function for
  a window's first attach and for its redials. While nobody listens on the socket (refused,
  or no socket file) it starts a server, at most once a second, and dials every 100 ms.
  - The spawned server is `dxh _server --spawned --ready-fd 3`: its own session (no terminal
    to hang up), output appended to `server.log` next to the database (moved to
    `server.log.1` past 4 MB), and the window's environment minus `TMUX`, `TMUX_PANE` and
    the `DXH_TASK_*` / bridge variables.
  - It writes a byte to fd 3 once it serves. A server that exits before that byte, for any
    reason but losing the lock race (exit status 3, which it logs and nothing more), failed
    to start: the first attach ends with the tail of `server.log`, and a redialing window
    tries again every 10 s instead. One that exits after the byte crashed or was killed, and
    its windows start the next one at once. Two windows starting servers at once share the
    winner.
- **The server says why it leaves,** as the reason in the WebSocket close frame
  (`Server.Shutdown`):
  - `stopped`: its windows end ("the dxh server was stopped, so this window closed"), and
    start nothing. Otherwise any open window would undo `dxh server stop`.
  - `restarting` / `upgrading`: its windows give it 3 s to come back by itself before
    starting one.
  - No reason (a crash, `kill`, SIGTERM): its windows start one at once.
- **Leaving when idle** (`idleExit` in `cmd/dxh/session_server.go`, `Host.DrainIfIdle`,
  `manager/drain.go`). Busy is everything §8.2 lists. An enabled phone link or peer listener
  counts as busy on purpose: a phone or a peer can only reach a running server, so a server
  with either on stays up for good, as a TUI left open did. Once quiet for the idle time, the
  server leaves in one step that nothing can slip into:
  1. `Server.CloseIfIdle` holds off new windows (a window arriving now is told to try again,
     finds nobody listening a moment later, and starts the next server);
  2. the manager's drain gate closes in the same lock as its last check, so no prompt or
     spawn from the bridge starts a turn on the way out (`ErrDraining`);
  3. the phone link, peer listener, pickup and bridge are checked again. If anything turned
     up, the gate opens, windows are taken again, and the wait starts over.
  The drain gate refuses only new prompts and sessions from outside. Prompts already queued
  still go, so a drain (a stop, later) finishes the queues.
- **Controls** (`cmd/dxh/server_control.go`, `internal/backend/control.go`): `dxh _server
  status | stop [--now] | restart [--now] [--db path]`, as plain HTTP on the server's socket.
  A control request isn't a window: it opens no `Conn`, doesn't keep an idle server up, and
  never starts a server (with none running, it says so and exits 1). Same peer-uid check.
  - `stop` and `restart` close the drain gate (`Manager.Drain`), print what they wait for
    (`Host.WorkReason`: a session's work, the pickup, bridge calls; not the phone link or the
    peer listener, which only keep an idle server up), and return once it's done. Ctrl-C while
    waiting calls it off and lets prompts in again. The drain also stops the pickup of paused
    work; what it didn't pick up stays marked for the next start.
  - The server answers first and leaves after: the reply's last line is sent before the main
    loop is told to go, since closing the server would cut the reply off.
  - `stop` returns once the server's process is gone, so its lock is free (`stop && dxh`
    works). `restart` returns once a server with a new id answers.
  - Restarting: tell windows (`restarting`), close the host, free the lock, then `exec` the
    binary on disk with the arguments it was started with, minus `--ready-fd`. A failed exec
    exits non-zero, and the windows start a server after the grace.
  - While the server drains, windows show "⏸ The dxh server stops once the work in flight is
    done" (the `draining` update, `Draining()` in `Reads`, and the welcome's `draining`). A
    message refused for that keeps its draft: `ErrDraining` crosses the wire as itself
    (code `draining`).
- **Alerts and focus** (§6): windows report focus (`SetFocused`); the host's `alerterLocked`
  picks the window last focused, else the newest; only it alerts, and its open session is the
  phone's default. `TestOnlyTheLastFocusedWindowAlerts` (two windows, one event, one alert, in
  every backend mode) and `TestPhoneFollowsTheAlertingWindow`.
- **Upgrades** (§8.4): `backend.socketTransport.attach` compares the welcome's version with its
  own and asks once per server (`ControlUpgrade`). The server's `whenIdle` polls
  `Host.DrainIfNoWork` (DrainIfIdle without the phone link and peer listener) and leaves as
  `leaveUpgrade`: `ByeUpgrading` with windows attached, and otherwise the restart path. `dxh
  update` and the server's peer-update hook ask for `restart` when idle.
- Cut off mid-send, the restored draft says whether the message may have gone: a send that
  never left says it's kept; one whose connection dropped while waiting for the answer says
  it may have been sent.
- Tests:
  - `TestDialStartsAServer` (a spawner hook that serves in-process; tests never fork a server)
    and `TestWindowRestartsAGoneServer` (crash, restart within the grace, stop);
  - `TestServerClosesOnlyWhenIdle` (with a window, with a busy owner, and a window held off
    mid-check reaching the next server), `TestServerLeavesWhenIdle` (work, a window, something
    at the last moment, idle time 0), `TestHostIdleCountsTheNetwork`, `TestDrainGate` (refuses
    from outside while a queue still runs out) and `TestDrainRunsOutAQueueSentByHand` (the
    same through the gated prompt path; gating every prompt fails it);
  - `TestStopWaitsForTheWork` (waits, answers before leaving, called off, `--now`),
    `TestServerStopEndsItsWindows` and `TestServerRestartRunsItselfAgain`, which run a whole
    server in the test process on a temporary database, with `exec` replaced by a recorder
    that checks the lock and the socket are already free;
  - `TestWindowKeepsItsDraftWhileTheServerDrains`, in all three backend modes (dropping the
    wire code fails it in codec mode);
  - `TestNewerWindowAsksItsServerToLeave` (asks once; starts the newer server at once while an
    older window waits), `TestNewerWindowStartsTheServerAnIdleOneLeftFor` (the server leaves
    before the window reads the answer; deciding from the answer lets the older window win,
    which is what the first real run showed), `TestUpgradeWaitsForTheFirstIdleMoment`,
    `TestUpgradeLeavesItToTheWindows` and `TestRestartWhenIdle`.
- Real run (temp database and HOME, private tmux): a window with no server started one and
  attached; `kill -9` on it brought a new one within a second; a garbage database ended the
  window with the server's own error; two windows opened together shared one server; the
  spawned server outlived its windows and was stopped by pid. With `DXH_SERVER_IDLE=4s` the
  server stayed while its window was open and left about 4 s after it closed, removing both
  sockets. `status` with no server said so and exited 1; `restart` ran the same pid again
  (without `--ready-fd`) and the window was back within a second; `stop` closed the window
  with "the dxh server was stopped" and exit 0, and removed both sockets. With a window of a
  0.2.100 build on its 0.2.100 server, a 0.2.141 window asked it to leave; it left at once and
  the 0.2.141 server came up in the same second, with both windows on it. (The first try left
  the older window's server winning, which the second upgrade test now reproduces.) A window
  dialing while that server left used to fail its hello with a broken pipe; a handshake cut off
  like that is now retried.

**Status (step 7, done): default-on.**
- `dxh relay` runs the phone relay; `dxh server` with its flags is a deprecated alias for it.
- **A harness runs with its window's environment** (§8.5). The window sends `os.Environ()` in
  the hello; the server scrubs it (`scrubbedEnv`) and hands it to the window's `Conn`, whose
  commands record it on each session they can launch a harness in (`host.launchEnv`). The
  manager keeps it on the session in memory (`SetLaunchEnv`) and `startOrResumeAdapter`
  passes it as `StartOptions.BaseEnv`: its own, else its parent's or local fork source's.
  The adapters build `base + extras` into a fresh slice and find the binary along its `PATH`;
  the `claude stop` dxh runs for a background-session conflict uses the same. `ForkRequest`
  carries it server-side only (`json:"-"`), so a fork sent to a peer never takes it along.
- Tests: `TestEachWindowsHarnessesGetItsEnv` (two windows over the socket; a sub-agent spawned
  through the bridge; a session first prompted after its window left; a fork started before
  `ForkTask` returns; an in-process window keeps the server's), `TestAWindowsLargeEnvironmentArrives`
  (3 MB through the hello), `TestEveryLaunchingCommandRecordsTheEnv` (every `Commands` method
  is declared on `launchEnv` or listed as not launching), `TestApplyEnvNeverWritesIntoItsBase`
  (concurrent launches on one base under `-race`; appending in place fails it),
  `TestHarnessFoundAlongTheWindowsPath` and `TestAWindowsEnvLosesItsPaneAndSession`. Ignoring
  the session's env, dropping it from forks, or not inheriting it each fail the first.
- **Older `dxh .` databases come over** (§9). Tests: `TestImportScopedMergesIntoTheMainDatabase`
  (merged, added, skipped, marks, notes, a draft, paused work; idempotent after a change or
  with the mark removed),
  `TestImportScopedFromAnOldSchema`, `TestScopedDBsComeOverAtStart` (rows only in the
  write-ahead log; reading with `immutable=1` fails it), `TestAScopedDBStillOpenWaits` (byte
  for byte, the holder's pid, then free once), `TestScopedImportWaitsWhenTheBackupFails`,
  `TestABrokenScopedDBLeavesNoBackups`, `TestScopedImportNeedsAConfirmedOwner` and
  `TestAScopedDBWrittenAgainComesOverAgain`.
  Not matching by task id, letting the scoped seen time win, or not mapping parents each fail
  the first.
- **The flip.** Windows attach to the server; `dxh server` is the session server and its
  controls, and the relay alias only with relay flags or the relay's environment alone
  (`routeServer`, table-tested, its flag list checked against `dxh relay -h`).
  - A spawned server that lost the database to an older dxh opening it itself (a lock record
    without `server`, a live pid) is a failure the window reports at once, naming the pid and
    its tmux session: quit it or `/reload` it (`spawnFailure`). Losing it to another server
    still just means dialing that one.
  - Before a restart runs the binary on disk, the server asks it for its version. One that
    predates servers (`canServe`: this version, or 0.3.0 on) would exit at once and windows
    would keep starting it, so the server stops instead and its windows close with the
    stopped message. `dxh update` (an install, `--version`, `--rollback`) and an update from a
    window ask a running server to restart when idle, and say whether it will restart or stop.
  - Tests: `TestServerRoute`, `TestCanServe`, `TestRestartIntoAnOlderDxhStops` and
    `TestSpawnFailureNamesAnOlderDxh`.
- **No in-process window.** The window that opened the database itself (`openInProcess`), the
  TUI lock it took and the tmux mirroring of a second `dxh` are deleted, with the hooks only it
  used (a startup notice, "phone link resumed", pausing sessions on `/reload`, flagging an
  unclean exit on SIGTERM) and host's `Scoped` option. Tests still build windows on an
  in-process `host.Local`; `DXH_TEST_BACKEND` picks direct, codec or socket.
- Real runs (temp HOME, private tmux):
  - A window with `PATH` holding a stub `claude` that only writes named variables to a file
    prompted a session on a server another window had started without it. The stub ran from
    that window's `PATH`, with its `FOO` (not the server's), without `TMUX`/`TMUX_PANE`, with
    the server's `DXH_TASK_ID`, and with `PWD` set to the session's folder. Nothing of the
    environment reached `server.log`.
  - A v0.2.141 `dxh .` held its scoped DB (with one session added) while a new window started
    the server, which logged that window's pid and left the DB alone. After that window quit,
    the next window to attach made the server restart in place. It backed up the main DB,
    brought the session over (with its pin), and both windows were back within the same
    second, listing it.
  - Against the real v0.2.141 binary, with HEAD built as 0.3.0:
    - A window started while an old main TUI held the database failed at once, naming its pid
      and tmux session.
    - `/reload` in an old main TUI mid-turn, after its binary was replaced: the window came
      back attached, still on its session, and the server it started resumed the turn
      (`--resume <id>` and the "interrupted" note).
    - `/reload` in an old `dxh .` mid-turn while an old main TUI ran: the message named the
      main TUI's pid. Once it quit, `dxh .` started a server that backed up the main DB,
      brought the scoped session and its paused turn over, resumed the turn, and opened
      filtered to the folder.
    - `dxh update --rollback` with that turn running said the server would stop; when the turn
      ended, the server saw 0.2.141 on disk and stopped, the window closed with the stopped
      message, and the old dxh opened the database itself, imported session included.
    - `dxh server --listen …` and `DXH_SERVER_LISTEN` alone ran the relay with the warning;
      a bare `dxh server` printed the hint and ran the session server.

## 12. What this enables later

Not part of 0.3.0. These fall out of having one owner and thin clients, listed roughly from
soonest to furthest.

**Once the server exists**
- **Purpose-built windows.**
  - A narrow "needs you" strip for a tmux pane, listing only sessions waiting on input across
    everything.
  - A `dxh .` per project.
  - A full-screen `/pixel` window on a second monitor.
- **Other kinds of screens.**
  - A macOS menu bar badge with one-click approve.
  - An editor sidebar showing the session for the open repo.
  - A local browser tab with proper image and diff rendering.
- **Work that survives the UI.** Closing the terminal, a TUI crash, an ssh drop or an upgrade
  no longer touches running turns.
- **The phone as an equal client.** It works with no window open. Later it speaks the window
  protocol directly instead of a translation.
- **Automation with a stable target.**
  - Scripts, git hooks and CI talk to the server, e.g. a failing test asks an agent to look.
  - Scheduled prompts, which need the server kept up by launchd instead of the idle exit.

**With remote attach (0.4)**
- **The laptop is just a screen.** The server runs on a Mac mini or VM, the lid closes, and turns
  continue. Start on the laptop, check on the phone, finish on the desktop, in one live session.
- **One catalog across machines.** Sessions from laptop, mini and a GPU box appear in one window.
  Peer `/fork` becomes "run the next turn on the bigger machine".
- **Sandboxed servers.** One server per risky project inside a container or VM, so agents run
  with fewer prompts while the UI stays outside.

**With accounts (later)**
- **Team sessions.** Watch or steer a teammate's session, pair in one session from two
  machines, or hand a session over.
- **Approvals as team work.** One person's agent asks and another approves, with an audit log of
  who prompted and who approved.
- **Usage per person and per project.**

**Engineering**
- **Tests without a screen.** The manager runs with no TUI, and windows are tested by replaying
  recorded event streams.
- **Bug reports that replay.** Record a session's protocol stream and play it back exactly.
- **A hub for other agents.** Any MCP client can list, read and drive sessions without a window
  open.

**First picks after 0.3.0:** the "needs you" strip and the menu bar badge. They are cheap, help
most with many sessions, and exercise the protocol with a second, very different client before
remote attach depends on it.

## 13. Open questions

- **Bell rule** (§6). Proposed; not yet confirmed by the user.
- **Closing idle harness processes** (§8.6). Is 30 minutes right, and should a session you have
  open in a window be kept warm regardless?
- **Mirror memory.** How many open timelines does a window keep subscribed when you flip
  through sessions? (An LRU of a few seems enough.)
- **Old binaries after the upgrade.** Covered for the main DB (§8.1). Should a 0.3 server also
  take each scoped DB's lock once it has imported that DB, so a stale old `dxh .` can't keep
  writing annotations the server will never see?
