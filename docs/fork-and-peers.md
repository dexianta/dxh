# `dxh` Session Fork & Peer-to-Peer Spec

## 1. Goal

Make **`/fork`** a first-class primitive in `dxh` (replacing `/parallel`, keeping the `f` shortcut): branch any session — carrying its conversation context and Git-visible working-tree state — into a new, completely independent session either **locally** or on another registered **`dxh` peer** over the network.

Core principles:
- **Fork, don't migrate:** the source session's index, working tree, `HEAD`, and checked-out branch are never modified; the forked session runs independently with lightweight `ForkedFrom` lineage.
- **Relay-hub peer discovery & WSS tunneling (recommended):** when two or more `dxh` hosts connect to the same `--host-token`-authenticated `dxh relay`, the relay acts as a network-agnostic central hub: it broadcasts the live peer roster (`peers_update`) to every host sharing that token and brokers on-demand WSS rendezvous bridges (`/ws/peer-tunnel` + `/ws/peer-bridge`) for `/fork`, `/fork pull`, `/peer ping|tasks|view|update` — no Tailscale-specific IPs, no open inbound ports, and no manual `/peer share` + `/peer add`. Open relays without `--host-token` never broadcast peers or bridge peer traffic. Direct `/peer share` / `/peer add` remains available as an optional fallback when not using a relay server.
- **Peer-to-peer, not client/daemon:** every `dxh` instance is a normal `dxh` owning its own SQLite DB lock (e.g. normal `dxh` in `tmux` on a Mac mini). Any two instances can reach each other symmetrically (`laptop` ↔ `mini`) via the relay hub or direct pairing.
- **Land outside the project, linked to the right repo:** every fork — local or remote — is a git worktree at `~/.dxh/worktrees/<repo>-<root8>/<name>` on branch `dxh/fork-<name>` (matching `-2`, `-3`, … suffixes on collision). Nothing is ever created inside the user's checkout. A local fork attaches to the source repo; a remote fork defaults to attaching to the peer's own clone when both root commit and origin URL match, fetching from the peer's matching remote whatever it lacks so only unpushed commits and work in progress travel. The peer's main checkout and `FETCH_HEAD` are never touched.
- **Clean disk & UI separation:** when the peer has no origin-matching clone, isolated remote forks attach to a bare mirror at `~/.dxh/repos/<repo>-<root8>/bare.git` (only their worktrees live under `~/.dxh/worktrees/`) and route to a dedicated **`⑂ Remote`** Catalog tab, while always displaying their exact origin (`laptop:~/code/dxh · branch`). Forks attached to a project clone appear under that project's Catalog tab on both machines.

---

## 2. Non-Goals (v1)

- Not live mid-turn process migration or KV-cache teleportation across machines.
- Not continuous background filesystem sync or distributed locks between peers.
- Not a separate `--headless` multi-process daemon mode in v1 (`dxh` uses a single-owner SQLite + in-memory `Manager` lock per `tui_lock.go`; run normal `dxh` in `tmux` on an always-on Mac mini).
- Not raw directory copying (`node_modules`, build caches, submodules, Git LFS blobs, and native harness DBs stay local).
- Not transferring native harness transcripts (`.claude` / `.codex` / `.gemini` internals) — structured handoff context is portable across machines *and* across harnesses.

---

## 3. Mental Model & Command Surface

| Command | Shortcut | Behavior |
| --- | --- | --- |
| `/new` | `n` | Start a blank session from scratch |
| `/fork` | `f` | Branch the current session (context + working-tree snapshot) locally or to `@<peer>` |
| `/fork <harness>` | — | Continue on another harness (shares folder when clean, confirms worktree when dirty, or switches in-place on an empty 0-turn session) |
| `/park` | — | Distill the current session into a saved Markdown brief |
| `/peer` | — | Register, inspect, share, and manage peer `dxh` instances |

### `/fork` invocation & grammar
- **Interactive modal:** bare `/fork` or pressing `f` (in Catalog or Chat).
  - If invoked on a **native-only discovered row** in Catalog (`TaskID == ""`), `dxh` hydrates native history via the existing hydration path before building the handoff context.
  - Modal fields:
    - **Target:** `local` or any registered peer (`@mini`, `@laptop`, …)
    - **Destination (when remote)**, the default first. Below it the modal shows where the fork will land, as `mini: <full path> (branch dxh/fork-<name>; suffix added if taken)`:
      1. **The peer's own clone** *(default when matching by origin URL; one entry per origin match, e.g. `~/code/dxh`)* — a worktree at `~/.dxh/worktrees/<repo>-<root8>/<name>` attached to `~/code/dxh` on `dxh/fork-<name>`, without creating anything inside its checkout. If the clone lacks the fork's commits, the peer fetches them first (see §6).
      2. **Isolated mirror** (`~/.dxh/repos/<repo>-<root8>/bare.git` with worktrees under `~/.dxh/worktrees/<repo>-<root8>/<name>`) — the default whenever the peer has no origin-matching clone; appears under **`⑂ Remote`**
      3. **Same-history clones with a different origin** *(root-commit-only matches)* — offered explicitly after the isolated mirror, never picked silently
      4. **New folder on peer** *(user-specified path within receiver-approved roots)* — `git init` + `git fetch` from bundle + `git remote add origin`, opening it as a normal project folder
      - Until `resolve-repo` answers, the first entry reads **auto**: confirming then lets the sender pick the same default.
    - **Worktree (when local):** smart default — outside worktree `~/.dxh/worktrees/<repo>-<root8>/<name>` when local tracked/untracked changes exist, or shared folder when clean (falls back to shared folder for non-git dirs or unborn `HEAD`). Users can toggle freely in the modal or pass `-w`/`--worktree` or `--shared` explicitly.
    - **Context:** carry session context (default on for non-empty sessions; fresh for empty 0-turn sessions). Local same-harness shared-folder forks branch the native session directly (`claude --fork-session`, `codex thread/fork`, `agy session/fork`) for lossless history with automatic fallback to structured handoff; cross-harness and worktree forks carry a multi-line structured handoff plus the source transcript path.
    - **Harness / Model / Effort / Permission mode:** inherit from current session or override
    - **Instruction:** optional prompt sent immediately to the forked session
- **Quick slash form (unambiguous flags):**
  - `/fork [@peer [--isolated|--existing <path>|--new-dir <path>]] [agy|codex|claude] [-w|--worktree|--shared] [--auto|--ask] [--no-context] [prompt]` — `@peer` alone uses the default destination above; a harness name as the first word is `--harness <h>` (`--` before it keeps it in the prompt). Local `/fork` without `-w` or `--shared` in a git repo shows an inline confirmation stating whether a worktree will be created (toggleable with `w`). On an empty 0-turn session, `/fork <other-harness>` or `/switch <other-harness>` switches harness in-place without creating a second session.
  - Keep `/parallel [agy|codex|claude] [name]` as a backwards-compatible alias so existing callers/Muscle memory don't break.
- **Garbage collection:** `/fork gc [--force]` prunes deleted/orphaned worktrees under `~/.dxh/worktrees/`, legacy `<repo>/.dxh/worktrees/`, and legacy `~/.dxh/repos/*/worktrees/` (`git worktree remove` + `git worktree prune`), removes locked worktrees with `-f -f` when forced (or locked-initializing leftovers), and deletes the `dxh/fork-*` branch of every worktree it removes. "Orphaned" means no active/unarchived task references it AND it has no uncommitted changes and no commits unmerged/unpulled elsewhere (unless `--force` is passed). `KillTask` can offer cleanup when the fork is clean.

---

## 4. Peer Discovery, Auth & Transport

### Relay-Backed Peer Hub (Default When Using `dxh relay --host-token`)
- When `dxh relay` runs with `--host-token <secret>`, hosts connected to `/ws/host` advertise their `(peer_id, peer_name, dxh_version, harnesses)` and receive live `peers_update` roster frames whenever other hosts on that server connect or disconnect (duplicate names are deterministically disambiguated with `-2`, `-3`, …).
- **On-demand WSS rendezvous bridge:** when host A calls `/fork @B`, `/peer ping B`, `/peer tasks B`, `/fork pull @B`, or `/peer view B`, host A dials `wss://<server>/ws/peer-tunnel?target=<tunnelID>&from=<myTunnelID>` (authenticated with `Authorization: Bearer <host_token>`). The relay sends a single-use `peer_dial` (`stream_id`, verified `from_id` + `from_name`) to host B over `/ws/host`; host B dials back `wss://<server>/ws/peer-bridge?stream_id=<id>&tunnel_id=<B>`, wraps the socket as a `net.Conn`, and serves it in-process through `peer.Server.ServeRelayConn` (no inbound TCP port needed). The relay splices the two binary WebSocket streams with 32 KiB buffers (zero full-body RAM buffering, even for 100 MiB git bundles).
- **Security invariants:**
  - Peer discovery and `/ws/peer-tunnel` / `/ws/peer-bridge` are disabled (`403 Forbidden`) on open relays without `--host-token`.
  - Every `stream_id` is 192-bit random, single-use, bound to `targetTunnelID`, and expires after 15 s. Self-dialing is rejected.
  - Receiver `max_permission` ceilings (when configured for a peer name) and `SourcePeerID` task ownership scoping still apply identically to direct peers.
  - `POST /api/hosts/status` lets the Phone PWA batch-check live online/offline/revoked status of its saved hosts by proving possession of each saved host's HMAC-derived capability token (never exposing an unauthenticated host directory).

### Direct Peer Listener (Optional Fallback Without `dxh relay`)
- The peer HTTP server has its **own dedicated port and opt-in lifecycle**, completely separate from `remote.Agent` (because hosted `/remote-control` opens no local HTTP port, and `/remote-control off` shuts down embedded local mode).
- Only the `dxh` process with **confirmed exclusive ownership** of the workspace/DB lock (`tui_lock.go` — fail closed if lock acquisition fails) may run the peer listener.
- **No agent-accessible peer management:** `bridge.sock` MUST NOT expose peer-management mutations (`share`, `add`, `remove`, `listen`) to launched agent sessions (which could otherwise be abused via prompt injection to mint invites or register attacker peers). Peer management runs interactively inside the user's TUI (`/peer ...`); `dxh peer list/ping` can read SQLite directly, while invite minting happens only in the user's TUI.
- **Network binding & transport policy:**
  - Listens on a dedicated stable port (persisted in `app_settings` as `peer_port`), accepting `/api/peer/*` requests **only** when `http.LocalAddrContextKey` is loopback (`127.0.0.0/8`, `::1`), Tailscale CGNAT (`100.64.0.0/10`), or TLS-terminated. Plain HTTP on public/arbitrary LAN interfaces is rejected (no `insecure` bypass for peers in v1).
  - Outbound peer HTTP clients reject HTTP redirects on authenticated requests (`CheckRedirect` returns error).

### Per-Peer Revocable Credentials (Not One Shared Token)
Holding a peer credential authorizes remote task execution on the host (equivalent to SSH access). Therefore each peer gets its own revocable credential:
- `/peer share` mints a **short-lived, one-time invite token** (e.g. 10-minute TTL, single-use) and prints:
  `dxh-peer://<name>@<host>:<port>#<invite_token>`
- `POST /api/peer/pair` consumes the one-time invite and exchanges long-lived per-peer credentials:
  - Receiver generates a fresh random `inbound_token` scoped solely to the caller's peer record and stores `SHA-256(inbound_token)` in `peers.inbound_token_hash`.
  - If the caller also advertises a reachable peer endpoint, the receiver can store the caller's `outbound_token` (without silently overwriting an existing peer of the same name).
- **Ownership & revocation:**
  - Every peer record has an immutable `peer_id` (UUID). Inbound `/api/peer/*` requests authenticate to `(peer_id, peer_name)` via `inbound_token_hash` (constant-time compare). Lineage (`SourcePeerID`, `SourcePeer`) and task ownership are derived strictly from the authenticated `peer_id` — never trusted from the request body, and removing/re-adding an alias never inherits old tasks.
  - `/peer remove <name>` immediately revokes that peer's inbound access without affecting any other peer.
  - `local` is a reserved name; duplicate peer names are rejected.

### Peer Registry Schema (`peers`)
```sql
CREATE TABLE IF NOT EXISTS peers (
    id                 TEXT PRIMARY KEY,               -- immutable UUID used for task ownership
    name               TEXT NOT NULL UNIQUE,
    url                TEXT NOT NULL DEFAULT '',       -- outbound endpoint (may be empty if inbound-only)
    outbound_token     TEXT NOT NULL DEFAULT '',       -- bearer token we send to this peer
    inbound_token_hash TEXT NOT NULL DEFAULT '',       -- SHA-256 hex of token this peer sends to us
    max_permission     TEXT NOT NULL DEFAULT '',       -- receiver permission ceiling ("ask" | "auto" | "" = harness default)
    last_seen_at       INTEGER NOT NULL DEFAULT 0,
    created_at         INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS fork_requests (
    peer_id       TEXT NOT NULL,
    fork_id       TEXT NOT NULL,
    status        TEXT NOT NULL,                       -- 'pending' | 'created' | 'dispatched'
    worktree_path TEXT NOT NULL DEFAULT '',
    branch        TEXT NOT NULL DEFAULT '',
    task_id       TEXT NOT NULL DEFAULT '',
    updated_at    INTEGER NOT NULL,
    PRIMARY KEY (peer_id, fork_id)
);
```

### Registration UX (`/peer` and `dxh peer`)

| Command | Action |
| --- | --- |
| `/peer listen [addr]` | Starts/configures the dedicated peer listener on this `dxh` instance |
| `/peer share` | Ensures peer listener is running, mints a short-lived one-time invite URI (`dxh-peer://<name>@<host>:<port>#<invite>`) |
| `/peer add <uri>` | Connects to the peer, exchanges per-peer credentials via `POST /api/peer/pair`, verifies `GET /api/peer/info`, and saves the peer |
| `/peer list` | Lists registered peers with version, reachability, and last-seen timestamp |
| `/peer ping [name]` | Checks peer health, `dxh` version, and installed harnesses |
| `/peer remove <name>` | Deletes peer record and revokes its inbound token |

---

## 5. Data Model: Lineage, Persisted Handoff & `ForkBundle`

All shared fork structs live in **`internal/core`** (a leaf package — avoiding any `manager` ↔ `remote` import cycle).

### Task Lineage & Persisted Handoff (`internal/core/types.go`, `internal/store/store.go`)
- Add `ForkedFrom *core.ForkedFrom` (stored as JSON in `tasks.forked_from`) and `PendingHandoff string` (stored in `tasks.pending_handoff`, bounded and cleared atomically once the first prompt is dispatched) to `core.Task`.
  - Persisting `pending_handoff` ensures a fork created without an immediate prompt survives `/reload` or restart without losing its carried context.
- **Leave `Task.ParentTaskID = ""` on forks.** Lineage lives in `ForkedFrom.SourceTaskID`. Keeping `ParentTaskID` empty guarantees:
  - Forks appear as independent top-level sessions (not nested child subagents).
  - Forks do **not** accidentally disable Claude's background-first mode (`internal/manager/background_first.go`).
  - Permission clamping is handled explicitly by fork/peer policy rather than side-effecting `ParentTaskID`.

```go
type ForkedFrom struct {
    SourcePeerID   string    `json:"source_peer_id,omitempty"`  // immutable peer UUID (empty for local)
    SourcePeer     string    `json:"source_peer"`               // "local" or authenticated peer alias
    SourceCwd      string    `json:"source_cwd"`                // original cwd on source (e.g. "/Users/dexian/code/dxh")
    SourceRelDir   string    `json:"source_rel_dir,omitempty"`  // repo-relative subdir if cwd != repo root
    SourceRepo     string    `json:"source_repo,omitempty"`     // logical repo name
    OriginURL      string    `json:"origin_url,omitempty"`      // normalized git remote origin URL
    SourceBranch   string    `json:"source_branch,omitempty"`   // branch at fork time
    BaseCommit     string    `json:"base_commit,omitempty"`     // HEAD commit SHA before WIP snapshot
    WIPCommit      string    `json:"wip_commit,omitempty"`      // synthetic WIP commit SHA (if dirty)
    SourceTaskID   string    `json:"source_task_id,omitempty"`
    SourceTaskName string    `json:"source_task_name,omitempty"`
    Isolated       bool      `json:"isolated,omitempty"`        // true when placed under ~/.dxh/repos/
    ForkID         string    `json:"fork_id,omitempty"`         // idempotency key for remote creation
    ForkedAt       time.Time `json:"forked_at"`
}
```

### Portable `ForkBundle` (`internal/core/fork.go`)
```go
type ForkAttachment struct {
    Name     string `json:"name,omitempty"`
    MimeType string `json:"mime_type,omitempty"`
    Data     string `json:"data"` // base64
}

type ForkBundle struct {
    Version int    `json:"version"` // 1 (unknown versions rejected; unknown fields ignored)
    ForkID  string `json:"fork_id"` // client-generated UUID for idempotent retries

    // Code identity & git snapshot
    RepoName     string `json:"repo_name,omitempty"`
    OriginURL    string `json:"origin_url,omitempty"`
    RootCommit   string `json:"root_commit,omitempty"` // lexicographically first root commit (matching hint only)
    BaseCommit   string `json:"base_commit,omitempty"`
    WIPCommit    string `json:"wip_commit,omitempty"`
    HasDirtyWIP  bool   `json:"has_dirty_wip,omitempty"`
    Branch       string `json:"branch,omitempty"`
    RelDir       string `json:"rel_dir,omitempty"`      // repo-relative subdirectory to preserve cwd
    TargetBranch string `json:"target_branch,omitempty"` // suggested dxh/fork-<slug>

    // Destination preference (remote)
    DestMode string `json:"dest_mode,omitempty"` // "isolated" (v1) | "existing" | "new_dir" (Phase 3b)
    DestPath string `json:"dest_path,omitempty"` // unexpanded (~ expanded on receiver)

    // Session context & runtime settings
    Title          string              `json:"title"`
    HandoffContext string              `json:"handoff_context,omitempty"` // path-rewritten summary + diffstat
    Prompt         string              `json:"prompt,omitempty"`
    Harness        Harness             `json:"harness"`
    Model          string              `json:"model,omitempty"`
    Effort         string              `json:"effort,omitempty"`
    PermissionMode PermissionMode      `json:"permission_mode"`
    Attachments    []ForkAttachment    `json:"attachments,omitempty"`

    // Origin hints (receiver overwrites SourcePeer from authenticated identity)
    Origin ForkedFrom `json:"origin"`
}
```

---

## 6. Git Snapshot, Context Hygiene & Materialization

All git work runs off the TUI event loop (never inside Bubble Tea `Update`).

### Preconditions & Explicit Edge Cases
- **Running turn:** warn or require an idle/paused source session before snapshotting (avoid inconsistent mid-edit snapshots).
- **Non-git directory or unborn `HEAD` (zero commits):**
  - Local `/fork`: fall back cleanly to shared-folder conversation fork (no worktree).
  - Remote `/fork`: reject clearly in v1 ("remote fork requires a git repository with at least one commit").
- **Unresolved merge conflicts / shallow or partial clones:** refuse with an actionable error.
- **Large untracked files & secret warning:** before `git add -A`, scan untracked non-ignored files; show count + total size in the modal, skip/warn on files above threshold (default 10 MiB) or likely secret filenames (`.env*`, `*.pem`, `*.key`) unless confirmed.
- **Submodules & Git LFS:** document that submodules aren't initialized automatically and pass `GIT_LFS_SKIP_SMUDGE=1` on checkout with a note if `.gitattributes` uses LFS.
- **Read-only status checks:** use `git --no-optional-locks status --short` in `buildHandoffPrompt` so handoff generation never refreshes the source repo's real index.

### Capturing Git-Visible State (Works Inside Linked Worktrees Too)
Note: this snapshots **Git-visible files** (staged + unstaged + untracked non-ignored files); staged vs. unstaged granularity flattens to unstaged/untracked on restore.

1. Resolve canonical repo paths:
   - Common git dir: `git rev-parse --path-format=absolute --git-common-dir` (parent of `.git` is the main repo root — prevents nested `.dxh/worktrees/a/.dxh/worktrees/b` when forking a fork!).
   - Real index path: `git rev-parse --git-path index` (works inside linked worktrees where `.git` is a file!).
   - Repo-relative subdir: `git rev-parse --show-prefix` (preserved as `RelDir` so the forked session lands in the exact same subdirectory).
2. Copy the resolved index file to a private temp file (`GIT_INDEX_FILE=<tmp>`).
3. Run `git add -A` against the temp index, then `git write-tree`.
4. Compare against `HEAD^{tree}`:
   - If clean: `tip = base_commit`, `HasDirtyWIP = false`.
   - If dirty: run `git commit-tree <tree> -p <base_commit> --no-gpg-sign -m "dxh: fork WIP snapshot"` with explicit `GIT_AUTHOR_NAME/EMAIL` and `GIT_COMMITTER_NAME/EMAIL` env vars (so repos with no configured git identity never fail).
5. **Local `/fork`:**
   - Create worktree outside the project at `~/.dxh/worktrees/<repo>-<root8>/<name>` on branch `dxh/fork-<name>` at `<tip>` (adding matching `-2`, `-3`, … suffixes to both folder and branch on collision; nothing is created inside the project folder).
   - If `HasDirtyWIP`, run `git reset --mixed <base_commit>` inside the new worktree. On any error, clean up with a fresh context (`worktree remove -f -f`, `worktree prune`, `branch -D`).
   - Record the project checkout root in `<gitdir>/dxh-project-root` (inside git's worktree admin dir, invisible to `git status`) so Catalog groups every repo layout cleanly without running git on render.
   - Set task `Cwd = filepath.Join(wtPath, RelDir)`.
6. **Remote `/fork @<peer>` (Named Ref + No-Bundle / Incremental / Full Bundle):**
   - **Destination:** `resolve-repo` lists the peer's clones containing the source's root commit (§7). With no explicit destination, the first **origin-matching** clone wins (`match_by == "origin"`), otherwise the isolated mirror; root-commit-only clones are offered in the modal but never chosen silently. The sender always sends an explicit `dest_mode`. Shallow peer clones lack the root commit and intentionally fall back to the isolated mirror.
   - **Remote base:** the snapshot also records `RemoteBase`, the merge-base of `HEAD` with the branch's upstream when that upstream is on `origin`. For a branch with no upstream, it tries `refs/remotes/origin/HEAD`, then `origin/main`, `origin/master`, then any `refs/remotes/origin/*` ref containing `HEAD` or with the closest merge-base. It is read from local remote-tracking refs, without any network access. Commits after it are the ones origin doesn't have.
   - **Catch-up fetch (into the peer's clone):** when the chosen clone lacks `base_commit` (including `--existing` paths spelled with `~`, trailing slashes, or symlinks, which the peer canonicalises via `approvedMatch`), the sender calls `resolve-repo` again with `fetch_into: <path>` and `want: [base_commit, RemoteBase]`. The peer refuses peers capped at `max_permission=ask`, rate-limits network fetches per canonical repo path, accepts only an approved path, and holds that repo's canonical lock. Commit probes run with `GIT_NO_LAZY_FETCH=1` so partial (`blob:none`) clones never hit the network. If the clone has none of `want`, it looks for its own remote whose normalized URL matches the source's origin (`git@host:o/r`, `ssh://`, `https://`, and best-effort `~/.ssh/config` host aliases via `ssh -G`), preferring one named `origin`, and runs `git fetch --no-tags --no-prune-tags --no-write-fetch-head --no-recurse-submodules <remote>`:
     - It uses only the remote's configured refspec, and refuses to fetch when any refspec writes outside `refs/remotes/`, so a mirror-style refspec can never move local branches. `--no-prune-tags` stops a `fetch.pruneTags` setting from deleting local-only tags, and `--no-write-fetch-head` leaves `FETCH_HEAD` untouched.
     - It runs with a 60 s timeout, `GIT_TERMINAL_PROMPT=0`, empty `GIT_ASKPASS=`/`SSH_ASKPASS=`, `SSH_ASKPASS_REQUIRE=never`, `GCM_INTERACTIVE=never` and `credential.interactive=never`, plus `ssh -o BatchMode=yes` unless the user configured their own ssh command. The process runs in its own session (`Setsid`) with no controlling terminal and cancels via `SIGTERM` to its process group (with a 5 s `WaitDelay`) so git can clean up lock files.
     - Auto gc and maintenance are off (`-c gc.auto=0 -c maintenance.auto=false`) on both the catch-up fetch and the bundle fetch.
     - The peer then checks again and reports which `want` commits it has, the commits newly reachable from that remote's tracking refs, and any error: git's specific reason (its first `fatal:`/`error:`/`ssh:` line), with URL credentials removed.
     - The sender adds a fork note such as `mini fetched 12 commits from origin` or `mini couldn't fetch from origin (…); sent the full history.`
     - Credential helpers stay enabled, so keychain-backed HTTPS still works unattended.
   - **Retries & recovery:** retrying the same source and settings within a short window reuses the same `fork_id` (keyed on deterministic `TreeSHA` rather than timestamped `WIPCommit`). After a timeout or transport error on `POST /api/peer/fork`, the sender queries `GET /api/peer/fork?fork_id=<id>` before reporting failure so a fork that succeeded on the peer is recovered cleanly instead of reported failed and duplicated.
   - **Bundle**, built on the best commit the peer has (`base_commit`, else `RemoteBase`, else none):
     - **Clean fork & peer has `base_commit`:** skip bundle upload entirely (`bundle_mode = "none"`); receiver checks out `base_commit` directly (avoids git rejecting an empty `base..base` bundle).
     - **Peer has `base_commit` or `RemoteBase`:** pin `<tip>` to `refs/dxh/fork/<fork_id>` (always cleaned up via `defer git update-ref -d`) and create incremental bundle `^<that commit> refs/dxh/fork/<fork_id>` — only unpushed commits and work in progress travel.
     - **Peer has neither (no clone, no matching remote, fetch failed):** pin `<tip>` and create a self-contained single-ref bundle `refs/dxh/fork/<fork_id>` (never `--all`). This is also what an older peer without `fetch_into` support gets.

### Context Path-Rewriting & Safety Banner
To prevent a forked agent from reading/editing the original checkout path:
- Rewrite occurrences of the **source worktree's top-level path** (`git rev-parse --show-toplevel`, not just `source_cwd`, so subfolder sessions don't leak sibling repo paths!) inside `HandoffContext` to the new worktree root, and include a compact `git diff --stat <base_commit>` + bounded recent turns/plan summary.
- Pass an explicit boundary via `StartOptions.AppendSystemPrompt` (or handoff preamble):
  *"You are running in a forked worktree at `<new_cwd>`. `<source_top>` is the original checkout — do not read or modify files there."*

### Materializing on the Receiving Peer
Protected by a **per-repo mutex**, an **in-flight `(peer_id, fork_id)` lock** (rejecting/coalescing concurrent retries while the first build is still running), and durable crash-recovery state in `fork_requests`:
1. Insert/check `fork_requests (peer_id, fork_id, status='pending')` **before** creating any worktree:
   - If `status == 'dispatched'`: return the persisted `{task_id, branch, cwd, state}` immediately.
   - If `status == 'created'`: skip git materialization, ensure initial prompt dispatch is completed (idempotently), transition to `'dispatched'`, and return.
   - If `status == 'pending'` (prior crash mid-build): remove any partial `worktree_path` cleanly before retrying.
2. When a bundle is attached (`bundle_mode != "none"`), stream upload to a private `0600` temp file with `http.MaxBytesReader` + per-request `http.ResponseController` deadline, run `git bundle verify`, and verify the advertised `refs/dxh/fork/<fork_id>` tip and WIP parent commit match `ForkBundle`.
3. Fetch with `-c transfer.fsckObjects=true -c gc.auto=0 -c maintenance.auto=false --no-write-fetch-head` (and `GIT_LFS_SKIP_SMUDGE=1` plus the no-prompt environment), or check out `base_commit` directly when `bundle_mode == "none"`. Record the chosen `worktree_path` and `branch` in `fork_requests` BEFORE `git worktree add`, and on any failure clean up with a fresh context (`worktree remove -f -f`, `worktree prune`, `branch -D`):
   - **`isolated` (v1):** bare mirror at `~/.dxh/repos/<repo-slug>-<short-root>/bare.git` → `git worktree add -b dxh/fork-<name> ~/.dxh/worktrees/<repo>-<root8>/<name> <tip>` → if `HasDirtyWIP`, `git reset --mixed <base_commit>`.
   - **`existing` (the default when the peer has an origin-matching clone):** accept **only** canonical paths the receiver itself returned from `resolve-repo` → fetch the bundle ref into `refs/dxh/incoming/<fork_id>` (deleted afterwards) → `git worktree add -b dxh/fork-<name> ~/.dxh/worktrees/<repo>-<root8>/<name> <tip>` → reset to `<base_commit>` if dirty. Nothing is created inside the peer's checkout (even for bare+worktrees, `--separate-git-dir`, or submodule layouts), `FETCH_HEAD` is untouched, and the main checkout's `HEAD`, branch, index and working tree are never modified.
   - **`new_dir` (Phase 3b):** validate canonical path (no `..`/symlink escape, inside receiver-approved base dir, does not exist or is empty) → `git init` → `git fetch <bundle> refs/dxh/fork/<fork_id>:refs/dxh/incoming/<fork_id>` → if `OriginURL != ""`, `git remote add origin <OriginURL>` → `git checkout -b dxh/fork-<slug> <tip>` → reset to `<base_commit>` if dirty. *(Never uses `git clone <bundle>` because bundles without `HEAD` leave an empty checkout.)*
4. Persist `Task` + initial `Run` + `ForkedFrom` + `PendingHandoff` in one SQLite transaction (along with the `(peer, fork_id) -> task_id` idempotency record).
5. Apply receiver permission ceiling (`min(requested, peer.max_permission, harness_default)`), verify requested harness/model availability (falling back gracefully with a system note), and dispatch `Prompt` if non-empty.

### Local vs. Remote: One Source Resolution, Deliberate Differences
`ForkTask` (local) and `PrepareRemoteFork` → `peer.ForkToPeer` (remote) share `manager.resolveFork`. It looks up the source and refuses a missing task or a running source. A sparse managed timeline (fewer than 4 turns) is hydrated from the native transcript, but only when the transcript holds more turns. It then fills in the name (`trimTaskName`), harness, model and effort (`NormalizeModelEffort`), and permission (explicit, then the source's, then the provider default). The remote fork differs only where it has to:
- **Git:** it needs a repository with a commit, because there is no shared folder to fall back to.
- **Secrets:** untracked likely-secret files are left behind. Like gitignored files, they are never copied. Everything left behind is listed in the toast and placed before conversation history in the fork's handoff (so it survives the rune-safe 24 KiB clamp).
- **Boundary:** the sender doesn't know the target path. It rewrites source paths to `.` and writes no boundary of its own. The receiver adds the single boundary with its real worktree path.
- **Destination:** local and remote forks alike place their worktree outside the project at `~/.dxh/worktrees/<repo>-<root8>/<name>` on branch `dxh/fork-<name>` (matching `-2`, `-3`, … suffixes on collision). A remote fork attaches to the peer's origin-matching clone when it has one, else to the isolated bare mirror at `~/.dxh/repos/<repo>-<root8>/bare.git`.
- **Dependencies:** after the boundary, the receiver adds a line saying this is a fresh worktree, so dependencies (`node_modules`, a venv, …) must be installed before building or testing if they're missing.
- **Notes:** the success toast leads with where the fork landed (`mini: <full path> (branch dxh/fork-<slug>)`), then lists the sender's notes (files left behind, what the peer fetched) and the receiver's (harness fallback, failed first prompt).

The `/compact` handoff (`buildHandoffText` in `handoff.go`) is a separate digest on purpose. It continues in the same session and checkout, so it has no path rewriting and no boundary.

A local fork's handoff also names the source's transcript file, so the new agent can look up what the excerpt leaves out.

The carried conversation is stored under its own run ID (`carried`), and threads before a `/compact` keep theirs. Rebuilding a session's history from its transcript (Ctrl+R, a transcript that changed, loading older turns) replaces only the current run's part.

---

## 7. Peer HTTP API (`/api/peer/*`)

All endpoints (except `POST /api/peer/pair` which consumes a one-time invite token) require `Authorization: Bearer <peer_token>` verified via `inbound_token_hash`.

| Method & Path | Purpose |
| --- | --- |
| `GET /api/peer/info` | Returns peer name, `dxh` version, protocol version, and installed harnesses/models |
| `POST /api/peer/pair` | Consumes a one-time `/peer share` invite token and exchanges long-lived per-peer credentials |
| `POST /api/peer/resolve-repo` | Input `{repo_name, origin_url, root_commit, base_commit}` → queries receiver's **SQLite store** (`tasks.cwd` most recently used first, then pinned folders, deduplicated by `--git-common-dir` — never runs slow `discover`!) plus `~/.dxh/repos/` mirror; returns `{isolated_has_base, isolated_dir, worktrees_dir, matches: [{path, has_base, match_by}]}`. A match requires the repo to contain the source's root commit (tested with `GIT_NO_LAZY_FETCH=1`, so orphan branches match and shallow clones do not); `match_by` is `origin` when the normalized origin URL matches too (listed first) else `root_commit`. Optional `{fetch_into, want}` (sender's fork only, refused for peers capped at `max_permission=ask`, rate-limited per canonical repo) runs the catch-up fetch of §6 in that approved clone and adds `fetch: {path, have, remote, attempted, commits, error}` |
| `POST /api/peer/fork` | Idempotent (`(peer, fork_id)`) multipart upload (`metadata` JSON + `bundle` binary) → materializes worktree under `~/.dxh/worktrees/`, creates independent `Task`, returns `{task_id, branch, cwd, worktree_path, state, notes}` |
| `GET /api/peer/fork?fork_id=<id>` | Authenticated status probe for a caller's `fork_id` (`in_flight`, `pending`, `created`, or `dispatched` with its `ForkResponse`, else `404`), letting the sender recover cleanly after a client timeout or dropped response |
| `GET /api/peer/tasks` | Returns lightweight summaries (`task_id`, `title`, `state`, `needs_input`, `branch`, `updated_at`) for tasks owned by the authenticated peer (enables attention surfacing on the source machine) |
| `POST /api/peer/export-delta` | Input `{task_id, since_commit}` (verifies authenticated peer owns `task_id`) → snapshots `since_commit..HEAD` + optional temp-index WIP into a named-ref bundle and streams it back; source laptop fetches into `refs/heads/dxh/from-<peer>/<slug>` without touching its checked-out branch |

---

## 8. Catalog, Discover & Phone PWA Integration

### Path-Based Routing for `⑂ Remote` (`internal/tui/catalog_cockpit.go`)
Because Catalog merges managed `Manager` tasks with native sessions discovered by `internal/discover` (which carry only `cwd`, not `ForkedFrom` — e.g. after `/compact` or native CLI resume), routing **must** be based on canonical path containment rather than only `Task.ForkedFrom`:

- Add `catalogTabRemoteForks = "__remote_forks__"` (`Label: "⑂ Remote"`) to `isVirtualFolderTab`.
- Update `projectRootForTab(cwd)` (covering all Catalog, archive, topics, insights, and badge call sites):
  - Any canonical path under `~/.dxh/worktrees/<repo>-<root8>/<name>` resolves its attached repo via its `.git` file (cached in memory, no git subprocess on render): if attached to `~/.dxh/repos/.../bare.git`, it maps to `catalogTabRemoteForks`; otherwise it rolls up to its project checkout root (via `<gitdir>/dxh-project-root` or `/.git/worktrees/`).
  - Legacy canonical paths under `~/.dxh/repos/` continue mapping to `catalogTabRemoteForks`, and legacy `<repo>/.dxh/worktrees/` and `.claude/worktrees/` continue rolling up to their main project root.
- Extend `expiredCatalogScratch(cwd)` to also treat deleted worktrees under `~/.dxh/worktrees/`, `~/.dxh/repos/`, and `.dxh/worktrees/` as expired so cleaned-up forks don't leave ghost entries.
- Deduplicate Catalog & PWA discovered entries against **all linked `Run` native IDs** on managed tasks (not only the currently active run) so runs before a `/compact` don't reappear as stray native rows. Sessions an older version moved between harnesses are the exception: their threads on other harnesses are listed as sessions of their own.
- Use `Task.ForkedFrom` for rich origin badges in Catalog rows, chat header, and Phone PWA (`internal/remote/protocol.go` `SessionSummary`/`TaskView` + `shortFolder` override so the phone shows `⑂ laptop:dxh` instead of the raw worktree slug).
- Scope of `⑂ Remote` tab in v1: shows isolated remote forks **hosted on this machine** (with outbound fork status optionally polled via `GET /api/peer/tasks` in a follow-up indicator).

---

## 9. Phased Implementation Plan

### Phase 1 — Local `/fork`, `ForkedFrom` Lineage & Persisted Handoff
- Add `core.ForkedFrom`, `core.ForkBundle`, `core.ForkAttachment` in `internal/core`.
- Add SQLite columns `tasks.forked_from` and `tasks.pending_handoff` in `internal/store` (update all task CRUD queries, bridge snapshots, and remote `TaskView`).
- Implement `internal/manager/fork.go`:
  - Canonical `--git-common-dir` + `--git-path index` + `--show-prefix` temp-index WIP snapshot (no source index mutation, `--no-gpg-sign`, explicit identity env, `git reset --mixed <base_commit>`).
  - Untracked file size/secret preflight check; graceful fallback for non-git / unborn `HEAD`.
  - Upgraded handoff builder with `--no-optional-locks`, diffstat, source-cwd path rewriting, and fork boundary banner.
  - Native-only Catalog row hydration before forking; keep `ParentTaskID = ""` so forks stay independent and keep Claude background-first intact.
  - `/fork gc` worktree cleanup helper.
- Replace `/parallel` → `/fork` (`f` shortcut; keep `/parallel` alias) in `internal/tui` with modal toggles + `⑂` lineage badges.
- Full unit & integration tests (including fork-of-a-fork, linked worktree index, unborn `HEAD`, restart before first prompt, path rewriting).

### Phase 2 — Peer Registration & Dedicated Peer Listener
- Add `peers` table and local peer settings (`peer_name`, `peer_port`) in `internal/store`.
- Add `internal/peer`:
  - Dedicated HTTP server lifecycle owned by the lock-holding `dxh` process; loopback/Tailscale/TLS enforcement; redirect-rejecting client.
  - Short-lived one-time invite tokens + per-peer `outbound_token` / `inbound_token_hash` exchange (`GET /api/peer/info`, `POST /api/peer/pair`).
  - `POST /api/peer/resolve-repo` (fast SQLite + `~/.dxh/repos/` lookup + `git cat-file -e` base check).
- Add `/peer` TUI commands and `dxh peer` CLI subcommands (talking to the running `dxh` via `bridge.sock`).

### Phase 3a — Remote `/fork @<peer>` (Isolated), `⑂ Remote` Tab & Pull-Back
- Named-ref git bundle creation (`refs/dxh/fork/<id>`, incremental when peer has `base_commit`, full single-ref otherwise) + streaming multipart `POST /api/peer/fork` with `(peer, fork_id)` idempotency, `MaxBytesReader`, `ResponseController` deadline, `git bundle verify`, `transfer.fsckObjects=true`, and receiver `max_permission` ceiling.
- Wire `@<peer>` target selection into the `/fork` modal.
- Add `catalogTabRemoteForks` (`⑂ Remote`) path-based routing in `projectRootForTab`, `expiredCatalogScratch` cleanup, multi-run deduplication, and Phone PWA origin badges.
- Implement `GET /api/peer/tasks` + `POST /api/peer/export-delta` + `/fork pull` (fetches into `refs/heads/dxh/from-<peer>/<slug>`).

### Phase 3b — Remote `existing` & `new_dir` Destinations
- Surface `resolve-repo` matches in the `/fork` modal (same root commit required; normalized `origin_url` match first, then most recently used) and accept only receiver-returned paths for `existing`. *(Done: `existing` is now the default when the peer has a clone, with the catch-up fetch of §6.)*
- Add `new_dir` materialization via `git init` + `git fetch <bundle>` + `git remote add origin` inside receiver-approved canonical roots.
