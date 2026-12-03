# `dxh` macOS Computer Use Spec

## 1. Goal

Give any agent running through `dxh` (`agy`, `codex`, or `claude`) the ability to act as a **digital twin** on macOS — seeing the desktop, inspecting native apps, and performing UI actions — **through the existing `dxh mcp` bridge**, without wiring a dozen per-app OAuth integrations or extra MCP servers.

Core principle: **one general desktop capability, owned locally, with explicit per-app guardrails and a single desktop lock.**

---

## 2. Non-Goals (v1)

- Not a cross-platform Linux/Windows automation framework (macOS only; Apple Silicon & Intel).
- Not a private-API virtual-display hack (`CGVirtualDisplay`) that breaks across macOS point releases.
- Not a replacement for terminal or browser tools when those are already faster and silent — agents should prefer shell/browser tools first and use desktop control for native apps, logged-in GUI workflows, and visual inspection.
- Not unattended silent bypass of macOS security prompts, Keychain, or password managers.

---

## 3. Architecture

Keep `dxh` itself **pure Go (cgo-free)**, matching its existing `modernc.org/sqlite` setup, and isolate all macOS AppKit/CoreGraphics/ScreenCaptureKit/Accessibility calls in one tiny native Swift helper binary (`dxh-desktop`).

```text
  agy / codex / claude
         │  MCP over stdio (`dxh mcp`)
         ▼
  internal/bridge  (existing Unix socket ~/.dxh/bridge.sock)
         │  /desktop/* routes + MCP image/text responses
         ▼
  internal/desktop (Go: policy gate, single-holder lease, audit log, element cache)
         │  one-shot JSON stdin/stdout (or persistent helper)
         ▼
  cmd/dxh-desktop/main.swift  (Swift native binary: ScreenCaptureKit, AXUIElement, CGEvent)
```

### Why this split
- **Zero extra MCP servers:** `dxh mcp` already runs for `agy`, `codex`, and `claude`. Adding `dxh_desktop_*` tools makes desktop control immediately available everywhere `dxh` is connected.
- **Zero third-party binaries holding Accessibility permissions:** You compile and sign `dxh-desktop` locally from ~600 lines of readable Swift.
- **Single-holder desktop lock:** `internal/desktop` holds an in-process lease so two parallel `dxh` sessions never fight over the mouse/keyboard simultaneously.
- **Standalone CLI too:** Expose `dxh desktop <subcommand>` (`doctor`, `windows`, `screenshot`, `ui`, `click`, `type`, `keys`, `scroll`, `open`) for local testing and non-MCP scripts.

---

## 4. MCP Tool Surface (`dxh mcp`)

Extend `internal/bridge/bridge.go` so `tools/call` supports mixed MCP content blocks (`text` + base64 `image` for screenshots) and register 8 focused tools:

| Tool | Inputs | Output | Notes |
| --- | --- | --- | --- |
| `dxh_desktop_windows` | `{app?: string}` | JSON list of windows (`id`, `app`, `bundle_id`, `pid`, `title`, `bounds`, `focused`, `policy`) | Also reports effective policy per app so the model knows what is `allow` / `read_only` / `deny`. |
| `dxh_desktop_screenshot` | `{window_id?: int, display?: int, region?: {x,y,w,h}, annotate?: bool, max_width?: int}` | Inline JPEG/PNG image + JSON metadata (`scale`, `logical_size`, `elements?`) | Logical coordinates (Retina 2× normalized). When `annotate: true`, draws **Set-of-Mark** numbered tags `[1]`, `[2]`, … over interactive AX elements and returns their ID map. |
| `dxh_desktop_ui` | `{app?: string, window_id?: int, max_depth?: int, interactive_only?: bool}` | Compact Accessibility tree (`id`, `role`, `title`, `value`, `bounds`, `actions`) | Assigns short ephemeral handles (`e1`, `e2`, …) valid until the next snapshot/action. |
| `dxh_desktop_click` | `{element_id?: string, x?: number, y?: number, window_id?: int, button?: "left"\|"right", clicks?: 1\|2}` | JSON `{ok, method: "ax"\|"cgevent", target}` | Prefers native `AXUIElementPerformAction(kAXPressAction)` when `element_id` supports it (often avoids moving cursor/stealing focus); falls back to logical `CGEvent` click. |
| `dxh_desktop_type` | `{text: string, element_id?: string, replace?: bool, submit?: bool}` | JSON `{ok, method}` | Uses AX value set or clipboard-restore paste for clean Unicode/multiline text (avoids keystroke mangling). |
| `dxh_desktop_keys` | `{keys: string[]}` | JSON `{ok}` | Key chords and navigation (`["cmd","l"]`, `["return"]`, `["escape"]`, `["shift","tab"]`). |
| `dxh_desktop_scroll` | `{x: number, y: number, dx?: number, dy: number}` | JSON `{ok}` | Smooth wheel event at logical coordinates. |
| `dxh_desktop_open` | `{app?: string, url?: string}` | JSON `{ok, app}` | Opens or activates an allowed application or URL. |

> **Coordinate convention:** Every coordinate crossing MCP is in **logical macOS screen points** (origin top-left of main display, or window-relative when `window_id` is passed). The Swift helper translates Retina scaling internally so agents never deal with 2× pixel offsets.

---

## 5. Safety, Policy & Guardrails

### 5.1 Per-App Policy (`~/.dxh/desktop-policy.json`)
Every app resolves by bundle ID (or name) to one of four levels:

- **`deny`** — Invisible to screenshots/UI inspection and blocked from all actions.
- **`read_only`** — Can be listed, screenshotted, and AX-inspected; clicks/typing/keys are refused.
- **`ask`** — Read allowed; any mutating action pauses and surfaces an approval prompt in the `dxh` TUI (`y` allow once / `a` allow app for session / `n` deny).
- **`allow`** — Full read and input control.

**Built-in hard-deny defaults (cannot be silently bypassed):**
- Password managers & secrets: `com.apple.keychainaccess`, `com.1password.*`, `com.bitwarden.*`, `com.apple.Passwords`
- macOS auth & security dialogs: `com.apple.SecurityAgent`, `com.apple.LocalAuthentication.UIAgent`, `com.apple.CoreServicesUIAgent`
- Self-modification guard: the host terminal running `dxh` (configurable, `read_only` by default)

**Default policy for unlisted apps:** `ask` (or `read_only` in conservative mode).

### 5.2 Action Guardrails
- **Draft-before-Send convention:** Ship a concise twin prompt/rule instructing agents to draft emails/messages and pause before clicking Send, Delete, Submit, or Pay unless explicitly authorized in the prompt.
- **Dangerous shortcut check:** Shortcuts like `cmd+q`, `cmd+backspace`, `cmd+shift+backspace`, or `cmd+enter` (send in Mail/Slack) trigger `ask` confirmation unless explicitly allowed.
- **Session opt-in:** Desktop write tools are disabled unless enabled for the session (e.g., `Ctrl+D` toggle in `dxh` TUI or `--desktop` flag). Read-only inspection can optionally be enabled independently.
- **Emergency stop:** Pressing `Esc` three times or moving the physical mouse rapidly cancels an active desktop lease and rejects pending actions with `desktop_interrupted_by_user`.
- **Audit log:** Record every desktop tool call in `~/.dxh/dxh.db` (`desktop_audit` table: `ts`, `session_id`, `tool`, `app_bundle_id`, `summary`, `decision`, `duration_ms`).

---

## 6. macOS Permissions & Onboarding (`dxh desktop doctor`)

macOS requires two TCC grants for the host process running `dxh-desktop`:
1. **Screen Recording** (`CGPreflightScreenCaptureAccess`) — for `ScreenCaptureKit` captures.
2. **Accessibility** (`AXIsProcessTrusted`) — for `AXUIElement` tree inspection and `CGEvent` input.

`dxh desktop doctor` checks both permissions, prints exact remediation steps (`System Settings → Privacy & Security`), verifies the `dxh-desktop` helper binary version, and runs a non-mutating smoke test (`windows` + `ui` on frontmost allowed window).

---

## 7. Implementation Plan

### Phase 1 — Native Swift Helper + Read-Only Desktop Inspection
- Add `cmd/dxh-desktop/main.swift` (single-file Swift executable built via `swiftc -O`, zero external packages):
  - `doctor`, `windows`, `screenshot` (with Retina normalization + optional Set-of-Mark overlay), `ui` (AX tree walker with depth/node caps).
- Add `internal/desktop/` in Go: helper runner, policy loader (`~/.dxh/desktop-policy.json`), hard-deny list, SQLite audit logging.
- Extend `internal/bridge/bridge.go` to return MCP image + text blocks and expose `dxh_desktop_windows`, `dxh_desktop_screenshot`, and `dxh_desktop_ui`.
- Add `dxh desktop doctor|windows|screenshot|ui` CLI commands.

### Phase 2 — Controlled Input & TUI Integration
- Add `click` (AX press first, `CGEvent` fallback), `type` (clipboard-preserving paste + key fallback), `keys`, `scroll`, and `open` to `dxh-desktop`.
- Add single-holder desktop lease + mouse-movement interrupt detection in `internal/desktop`.
- Wire `ask` policy decisions into `dxh`'s existing TUI attention/approval flow (`y` / `a` / `n`) and add a session-level desktop toggle (`Ctrl+D`) + status badge in `dxh status`.

### Phase 3 — Parallel Twin Mode (Optional)
- Add an optional **isolated VM backend** implementing the same `desktop.Driver` interface (backed by Apple `Virtualization.framework` macOS VM or Docker VNC Linux desktop) so a twin session can operate a separate desktop continuously without ever sharing the user's live mouse or focus.
