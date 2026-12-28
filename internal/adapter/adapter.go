package adapter

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// StartOptions configures a new or resumed headless harness session.
type StartOptions struct {
	Cwd         string
	Model       string
	Effort      string                   // optional reasoning effort (e.g. low|medium|high|xhigh|max)
	Permissions core.ProviderPermissions // optional per-provider native permission & sandbox policy
	Env         []string                 // optional extra KEY=VALUE pairs appended to subprocess environment
	BinaryPath  string                   // optional override; defaults to standard PATH lookup
	RawLog      io.Writer                // optional wire logger for raw stdin/stdout JSON lines
	ForkSession bool                     // when resuming (e.g. Claude --fork-session), branch a new native session ID
	// AppendSystemPrompt is added to the end of the harness's system prompt, where it supports
	// that (claude's --append-system-prompt), on both a fresh start and a resume.
	AppendSystemPrompt string
	// BaseEnv, when set, is the environment the harness starts from instead of dxh's own: the
	// environment of the window that last drove the session (docs/server.md §8.5). Env goes on
	// top and wins, and the harness binary is looked up along BaseEnv's PATH first.
	BaseEnv []string
}

// Adapter is the minimal 6-method contract every harness backend implements.
// Each Adapter instance owns one live headless subprocess for a single active run.
type Adapter interface {
	Harness() core.Harness

	// Start launches the headless harness and creates a brand-new native session.
	// Returns the native session ID assigned by the harness.
	Start(ctx context.Context, opts StartOptions) (string, error)

	// Resume launches the headless harness and attaches to an existing native session ID.
	Resume(ctx context.Context, sessionID string, opts StartOptions) error

	// Prompt submits a user message and starts a turn. Streaming output arrives on Events().
	Prompt(ctx context.Context, text string) error

	// Cancel interrupts an in-flight turn without killing the session.
	Cancel(ctx context.Context) error

	// Respond answers a pending permission or user-input request.
	Respond(ctx context.Context, decision core.InputDecision) error

	// Events returns the normalized event stream emitted by this adapter.
	// The channel is closed when the underlying subprocess exits.
	Events() <-chan core.Event

	// Close gracefully shuts down the headless subprocess.
	Close() error
}

// MultimodalAdapter is implemented by adapters that natively transmit image attachments.
type MultimodalAdapter interface {
	PromptMultimodal(ctx context.Context, text string, attachments []core.Attachment) error
}

// ConfigurableAdapter is implemented by adapters that support updating model/effort live.
type ConfigurableAdapter interface {
	SetModelEffort(ctx context.Context, model, effort string) error
}

// PermissionConfigurableAdapter is implemented by adapters that apply task permission mode changes live.
type PermissionConfigurableAdapter interface {
	SetPermissionMode(mode core.PermissionMode)
}

// SteerableAdapter is implemented by adapters that can inject a follow-up prompt
// mid-turn without sending a destructive cancel that terminates running subagents
// or background tasks (e.g. agy ACP accepts concurrent session/prompt directly, and
// Claude Code supports interrupt with send_now: true).
type SteerableAdapter interface {
	SteerPrompt(ctx context.Context, text string, attachments []core.Attachment) error
}

// ConditionalSteerableAdapter is optionally implemented by a SteerableAdapter whose
// mid-turn steering depends on capabilities advertised by the live harness process
// (e.g. Claude Code's interrupt_send_now_v1 + msg_lifecycle_v1).
type ConditionalSteerableAdapter interface {
	SteerableAdapter
	CanSteer() bool
}

// CanSteer reports whether ad can currently steer a running turn without a
// destructive Cancel(), returning the SteerableAdapter when supported.
func CanSteer(ad Adapter) (SteerableAdapter, bool) {
	if ad == nil {
		return nil, false
	}
	if cs, ok := ad.(ConditionalSteerableAdapter); ok {
		if !cs.CanSteer() {
			return nil, false
		}
		return cs, true
	}
	st, ok := ad.(SteerableAdapter)
	return st, ok
}

// applyEnv sets cmd's environment: base (dxh's own when nil) with extra on top. For a repeated
// KEY the last one wins, so extra overrides base. The result is always a fresh slice: one base is
// shared by every session a window drives, and appending to it in place would let two launches
// write each other's DXH_TASK_ID. With cmd.Dir set, PWD names it rather than wherever the base
// came from.
func applyEnv(cmd *exec.Cmd, base, extra []string) {
	if base == nil {
		if len(extra) == 0 {
			return
		}
		base = os.Environ()
	}
	var pwd []string
	if cmd.Dir != "" {
		if abs, err := filepath.Abs(cmd.Dir); err == nil {
			pwd = []string{"PWD=" + abs}
			base = slices.DeleteFunc(slices.Clone(base), func(kv string) bool { return strings.HasPrefix(kv, "OLDPWD=") })
		}
	}
	cmd.Env = slices.Concat(base, extra, pwd)
}

// harnessBinary is the binary to start for a harness: opts.BinaryPath when set, else name found
// along BaseEnv's PATH, else where resolveBinary looks.
func harnessBinary(name string, opts StartOptions) string {
	if opts.BinaryPath != "" {
		return opts.BinaryPath
	}
	return resolveBinaryIn(name, opts.BaseEnv)
}

// resolveBinaryIn finds name along env's PATH (absolute directories only), then where
// resolveBinary looks. A nil env is dxh's own.
func resolveBinaryIn(name string, env []string) string {
	if path, ok := envValue(env, "PATH"); ok {
		for _, dir := range filepath.SplitList(path) {
			if !filepath.IsAbs(dir) {
				continue
			}
			p := filepath.Join(dir, name)
			if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
				return p
			}
		}
	}
	return resolveBinary(name)
}

// envValue is the value of key in env, the last one when repeated (as exec uses it).
func envValue(env []string, key string) (string, bool) {
	for i := len(env) - 1; i >= 0; i-- {
		if k, v, ok := strings.Cut(env[i], "="); ok && k == key {
			return v, true
		}
	}
	return "", false
}

// readImageBase64 reads a local image attachment and returns its base64 encoding and MIME type.
func readImageBase64(att core.Attachment) (string, string, error) {
	b, err := os.ReadFile(att.Path)
	if err != nil {
		return "", "", err
	}
	mime := strings.TrimSpace(att.MimeType)
	if mime == "" {
		switch strings.ToLower(filepath.Ext(att.Path)) {
		case ".jpg", ".jpeg":
			mime = "image/jpeg"
		case ".gif":
			mime = "image/gif"
		case ".webp":
			mime = "image/webp"
		default:
			mime = "image/png"
		}
	}
	return base64.StdEncoding.EncodeToString(b), mime, nil
}

// New constructs an Adapter for the requested harness.
func New(h core.Harness) (Adapter, error) {
	switch h {
	case core.HarnessAgy:
		return NewAgyAdapter(), nil
	case core.HarnessCodex:
		return NewCodexAdapter(), nil
	case core.HarnessClaude:
		return NewClaudeAdapter(), nil
	default:
		return nil, fmt.Errorf("unsupported harness: %q", h)
	}
}

// NativeResumeCommand returns the interactive CLI exec.Cmd for the Ctrl+O escape hatch.
func NativeResumeCommand(h core.Harness, sessionID, cwd string) (*exec.Cmd, error) {
	var cmd *exec.Cmd
	switch h {
	case core.HarnessAgy:
		args := []string{}
		if sessionID != "" {
			args = append(args, "-r", sessionID)
		}
		cmd = exec.Command(resolveBinary("agy"), args...)
	case core.HarnessCodex:
		args := []string{}
		if sessionID != "" {
			args = append(args, "resume", sessionID)
		}
		cmd = exec.Command(resolveBinary("codex"), args...)
	case core.HarnessClaude:
		args := []string{}
		if sessionID != "" {
			args = append(args, "--resume", sessionID)
		}
		cmd = exec.Command(resolveBinary("claude"), args...)
	default:
		return nil, fmt.Errorf("unsupported harness: %q", h)
	}
	if cwd != "" {
		cmd.Dir = cwd
	}
	return cmd, nil
}

// PlanUsageReporter is implemented by adapters that can report the account's plan usage
// (5h / weekly limits) over their live connection — Claude's get_usage control request.
type PlanUsageReporter interface {
	PlanUsage(ctx context.Context) (json.RawMessage, error)
}

// LiveTurnReporter is implemented by adapters that can re-attach to a turn the harness kept
// running across a dxh restart (Codex's shared app-server). HasActiveTurn reports whether
// Resume adopted such a turn.
type LiveTurnReporter interface {
	HasActiveTurn() bool
}

// SessionIDReporter is implemented by adapters that expose their currently active native
// session ID (used after Resume(..., ForkSession: true) to read the newly minted session ID).
type SessionIDReporter interface {
	SessionID() string
}

// ErrForkUnsupported reports that the harness or CLI version does not support native session
// forking, so the caller should fall back to a fresh thread with carried handoff context.
var ErrForkUnsupported = errors.New("native session fork not supported")

// ErrHarnessNotInstalled reports that a harness's CLI (agy, codex, claude) couldn't be found
// on this machine, so nothing was started. Retrying can't help.
var ErrHarnessNotInstalled = errors.New("harness CLI not installed")

// classifyStartErr marks a failed process start whose binary is missing as
// ErrHarnessNotInstalled. A missing working folder (chdir) is a different problem and is
// returned as is.
func classifyStartErr(bin string, err error) error {
	if err == nil {
		return nil
	}
	var pe *fs.PathError
	if errors.As(err, &pe) && pe.Op == "chdir" {
		return err
	}
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s: %v", ErrHarnessNotInstalled, filepath.Base(bin), err)
	}
	return err
}

// ErrSessionNotFound reports that the native session/thread to resume no longer exists
// (deleted, archived, or from another machine), so the caller should start a fresh one.
var ErrSessionNotFound = errors.New("native session not found")

// ErrSessionLocked reports that the native session/thread is currently held exclusively by
// another process (e.g. Codex Desktop or another terminal) and cannot be resumed until that
// process releases it. Retrying immediately won't help, and callers must keep the session ID
// rather than starting a fresh thread.
var ErrSessionLocked = errors.New("session is currently open in another process")

// ErrNoPendingRequest: Respond named a request the harness no longer holds (it withdrew it,
// or it was already answered). The caller must not put it back in front of the user, since
// no answer to it can be delivered.
var ErrNoPendingRequest = errors.New("no such pending request")

// processWaitDelay bounds how long cmd.Wait keeps waiting for stdout/stderr pipes after the
// harness process itself has exited. Without it, a child that inherited the pipe (an MCP
// server, a background shell, Codex's shared daemon) makes Close — and quitting dxh — hang
// for as long as that child lives.
var processWaitDelay = 2 * time.Second

// processTermGrace is how long a harness gets to exit after SIGTERM before it is killed.
var processTermGrace = 2 * time.Second

// terminateOnCancel makes an exec.CommandContext command get SIGTERM (not SIGKILL) when its
// context ends; exec then kills it if it is still running WaitDelay later.
func terminateOnCancel(cmd *exec.Cmd) {
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
}

// stopProcess ends a harness subprocess in stages: stdin EOF, SIGTERM, then SIGKILL if it is
// still running after processTermGrace. SIGTERM lets the harness shut down cleanly — finish
// writing its transcript and stop the MCP servers and background shells it started — where
// SIGKILL orphans them (dev servers left holding their ports, MCP servers piling up with every
// reload). claude, codex and agy all exit within a fraction of a second of SIGTERM. The
// process is always reaped before stopProcess returns.
func stopProcess(cmd *exec.Cmd, stdin io.Closer) {
	if stdin != nil {
		_ = stdin.Close()
	}
	if cmd == nil || cmd.Process == nil {
		return
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		_ = cmd.Process.Kill() // e.g. no SIGTERM on this platform; a no-op if already gone
	} else {
		select {
		case <-exited:
			return
		case <-time.After(processTermGrace):
			_ = cmd.Process.Kill()
		}
	}
	<-exited
}

// ErrTurnBusy reports that the harness is mid-turn and refused the prompt for now (e.g. Codex
// declined to steer it into the running turn). The process is healthy: queue the prompt and
// send it when the turn ends instead of reconnecting.
var ErrTurnBusy = errors.New("harness turn in progress; prompt not accepted yet")
