package adapter

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

// SteerableAdapter is implemented by adapters that can inject a follow-up prompt
// mid-turn without sending a destructive cancel that terminates running subagents
// or background tasks (e.g. agy ACP accepts concurrent session/prompt directly).
type SteerableAdapter interface {
	SteerPrompt(ctx context.Context, text string, attachments []core.Attachment) error
}

// applyEnv appends extra KEY=VALUE pairs to cmd.Env when non-empty.
func applyEnv(cmd *exec.Cmd, extra []string) {
	if len(extra) == 0 {
		return
	}
	cmd.Env = append(os.Environ(), extra...)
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

// ErrSessionNotFound reports that the native session/thread to resume no longer exists
// (deleted, archived, or from another machine), so the caller should start a fresh one.
var ErrSessionNotFound = errors.New("native session not found")

// processWaitDelay bounds how long cmd.Wait keeps waiting for stdout/stderr pipes after the
// harness process itself has exited. Without it, a child that inherited the pipe (an MCP
// server, a background shell, Codex's shared daemon) makes Close — and quitting dxh — hang
// for as long as that child lives.
const processWaitDelay = 2 * time.Second

// ErrTurnBusy reports that the harness is mid-turn and refused the prompt for now (e.g. Codex
// declined to steer it into the running turn). The process is healthy: queue the prompt and
// send it when the turn ends instead of reconnecting.
var ErrTurnBusy = errors.New("harness turn in progress; prompt not accepted yet")
