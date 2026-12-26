# The local dxh server

This describes the running system. The [original proposal and implementation log](server-design.md)
record the rollout and ideas for future clients. Section numbers below match references in the code.

## 1. Ownership

One server owns a database, its manager and its session harnesses. Each window connects over a
Unix socket. Closing a window releases its subscriptions, open-session state and history holds.
Running turns continue. A different database has its own owner.

## 2. Entry points

The first window starts the server on demand. A bare `dxh server` runs it in the foreground.
`dxh relay` runs the separate phone relay. Legacy relay flags and configuration still select
the relay with a warning. See [server routing](../cmd/dxh/server_route.go).

## 3. Boundaries

The window protocol is local and single-user. The server checks the OS peer identity and the
requested database. Scope selects a view. It grants no permissions and provides no isolation.
The phone and peer protocols have separate entry points.

## 4. Operations and diagnostics

- `dxh server status` shows the owner, windows, active window calls, cumulative overload
  rejections, work and pending shutdown. Counters reset on process restart.
- `dxh server stop` and `dxh server restart` drain current work. `--now` interrupts it.
- Inspect `~/.dxh/server.log` for lifecycle events. Set `DXH_SERVER_STATS` to a file path
  to collect per-method window call counts, cache hits and bytes when the window exits.

## 5. Components

| Component | Responsibility |
| --- | --- |
| [cmd/dxh](../cmd/dxh/session_server.go) | Startup, database lock, upgrade, controls and idle exit |
| [backend](../internal/backend/backend.go) | Window interface, generated client, dispatch, transport and cache |
| [host](../internal/host/conn.go) | One connection per window, shared manager, phone and peers |
| [manager](../internal/manager/manager.go) | Sessions, queue, harness lifecycle, deliveries and recovery |
| [store](../internal/store) | SQLite persistence and import of older scoped databases |

### 5.1 Window responsibilities

The TUI owns selection, rendering, drafts, clipboard and terminal interaction. Some operations
still depend on the local filesystem and executable search path, including git, file picking,
shell commands and harness checks. The [boundary test](../internal/tui/backend_boundary_test.go)
lists these dependencies. Attaching the TUI to another machine would require more work here.

## 6. Multiple windows

The most recently focused window receives alerts and sets the phone's default session.
Before focus is reported, the newest window takes that role. A lifecycle mutex serializes
phone replacements, rotation, stops, peer listener changes and shutdown. Status callbacks
use separate locks so they can run during these transitions.

Queue snapshots pair display strings with stable prompt IDs by index. Editing, cancelling
or moving the last prompt checks its ID under the manager lock. A stale selection fails.
Ctrl+G reserves that prompt while the manager creates a side session and submits its turn.
The reservation prevents dispatch or removal by another window. If submission fails the
prompt becomes available again. After acceptance, the child owns the turn. A later harness
failure appears in the child. Removing a queued agent message releases its waiting sender with an explanation.
Messages with tracked deliveries cannot move to another session. Before editing a draft the
window fetches its contents, then requests removal by ID. If the removal outcome is unknown,
the window keeps the draft and asks the user to check the queue. The queue lives in memory.

## 7. Window protocol

### 7.1 Transport

The [socket server](../internal/backend/socket.go) exchanges JSON WebSocket frames on
`/window`. Each connection can run 32 calls concurrently, with 128 across the server.
Excess calls receive an `overloaded` error before dispatch. Cancel frames use no call slots.
The HTTP control endpoint remains available separately.

### 7.2 Handshake

The window sends `hello` with its version, database, scope, environment and supported features.
`welcome` returns the process ID token, protocol version, identity, drain state and agreed
features. Missing feature flags are false.

### 7.3 Calls, updates and receipts

Calls have link-local IDs and named arguments. Results may arrive out of order. Each connection
coalesces updates by session and kind and flushes pending updates before results. These updates
invalidate cached reads. Timeline patches use per-connection base tokens.

With receipts enabled, prompt sends, immediate queue dispatch, side-agent starts and ID-based
queue edits also carry a random mutation ID scoped to the server instance. After a disconnect
the window waits up to 1.5 seconds for recovery and requests the result from that same server.
The lookup contains no command arguments and never submits work. The server retains up to 512
entries and 8 MiB of result payloads for 15 seconds after completion. A full cache, an expired
or oversized result, or a new process can leave the outcome unknown. Check the session before
resubmitting. This mechanism provides no durable delivery guarantee across restarts.

### 7.4 Compatibility

Protocol 1 uses additive fields. Older windows can still pop the last queued prompt. Against
older servers, edit and cancel use that legacy operation. Moving a queued prompt requires
a server with queue IDs. After editing the interface, run `go generate ./internal/backend`.

## 8. Lifecycle

### 8.1 Startup

The database lock elects the owner. Windows retry a busy or departing server and can spawn
a replacement if nobody is listening.

### 8.2 Drain and idle exit

With no windows, work, active phone link, peer listener or enabled scheduled job the server leaves
after ten idle minutes by default. Scheduled jobs never hold up a stop, a restart or an upgrade. Set `DXH_SERVER_IDLE` to a duration or `0` to disable idle exit. The
manager rechecks work while closing admission to new turns.

### 8.3 Reconnect

Unexpected disconnects trigger redial. Cached reads can show the last known state while
offline. New commands fail with `ErrReconnecting`. A fresh link clears caches and restores
the open session and focus. A deliberate stop ends the windows. The manager's restart journal
tracks interrupted work independently of socket receipts.
Messages between sessions that are still open (a request without an outcome, a reply not yet
taken) are saved alongside it: a restart, an update or a crash carries on with them, and after
a deliberate stop they wait in the session's queue for the user.

### 8.4 Upgrades

A newer window can request an upgrade at the next quiet moment. An explicit draining restart
refuses new work while existing work finishes. Windows reconnect to the replacement.

### 8.5 Launch environment

The host records the driving window's scrubbed environment for harness launches. It stays in
memory and must never appear in logs or diagnostics.

## 9. Folder scope

`dxh .` filters the shared catalog to a folder and its worktrees. Startup imports legacy scoped
databases. If an older process still owns one, the server watches for its release and schedules
an idle restart to import it. See [scoped import](../cmd/dxh/scoped_import.go).

## 10. Related protocols

The bridge, phone link and peer listener share the manager. They continue to work without a
window while the server is running.

## 11. Verification

### 11.1 Backend variants

`make test` runs the Go suite with the race detector. `make test-backends` repeats the TUI
tests through JSON loopback and real local sockets. The default TUI tests use a direct connection.
