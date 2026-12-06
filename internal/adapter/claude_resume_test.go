package adapter

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// A resume of a conversation claude no longer has must fail up front with ErrSessionNotFound
// (so the manager starts a fresh thread with context) instead of launching claude, which only
// reports the missing session after it has been handed the user's prompt.
func TestClaudeResumeMissingSessionFailsFast(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	if err := os.MkdirAll(filepath.Join(cfg, "projects", "-some-project"), 0o755); err != nil {
		t.Fatal(err)
	}
	opts := StartOptions{Cwd: t.TempDir(), BinaryPath: filepath.Join(t.TempDir(), "no-such-claude")}

	cl := NewClaudeAdapter()
	defer cl.Close()
	err := cl.Resume(context.Background(), "11111111-2222-4333-8444-555555555555", opts)
	if !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("missing transcript: want ErrSessionNotFound, got %v", err)
	}

	// The transcript exists (in any project dir — claude resumes across projects): launch it.
	sid := "66666666-2222-4333-8444-555555555555"
	if err := os.WriteFile(filepath.Join(cfg, "projects", "-some-project", sid+".jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cl2 := NewClaudeAdapter()
	defer cl2.Close()
	err = cl2.Resume(context.Background(), sid, opts)
	if err == nil || errors.Is(err, ErrSessionNotFound) || !strings.Contains(err.Error(), "start claude") {
		t.Fatalf("existing transcript must be launched, got %v", err)
	}
}

func TestClaudeSessionMissingIsConservative(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	// No projects directory at all: can't tell, so don't block the resume.
	if claudeSessionMissing("abc", nil) {
		t.Fatal("unreadable projects dir must not report a missing session")
	}
	if err := os.MkdirAll(filepath.Join(cfg, "projects", "p"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !claudeSessionMissing("abc", nil) {
		t.Fatal("no transcript anywhere must report missing")
	}
	if claudeSessionMissing("*", nil) || claudeSessionMissing("", nil) {
		t.Fatal("glob metacharacters / empty IDs must not be treated as missing")
	}
	// CLAUDE_CONFIG_DIR passed in the launch env wins over dxh's own environment.
	other := t.TempDir()
	if err := os.MkdirAll(filepath.Join(other, "projects", "q"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "projects", "q", "abc.jsonl"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if claudeSessionMissing("abc", []string{"CLAUDE_CONFIG_DIR=" + other}) {
		t.Fatal("launch-env CLAUDE_CONFIG_DIR must be honored")
	}
}

// claude's error_during_execution result has no result text, only an errors list; that
// message must reach the user instead of a generic "claude turn failed".
func TestClaudeResultErrorsListSurfaces(t *testing.T) {
	mock := writeMockScript(t, "mock-claude-errs", `
import sys, json
for line in sys.stdin:
    sys.stdout.write(json.dumps({"type": "result", "subtype": "error_during_execution", "is_error": True,
        "session_id": "s", "errors": ["No conversation found with session ID: s"]}) + "\n")
    sys.stdout.flush()
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cl := NewClaudeAdapter()
	defer cl.Close()
	if _, err := cl.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := cl.Prompt(ctx, "hi"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	for {
		select {
		case <-ctx.Done():
			t.Fatal("timeout waiting for TurnDone")
		case ev := <-cl.Events():
			if ev.Type == core.EventTurnDone {
				if !strings.Contains(ev.Error, "No conversation found") {
					t.Fatalf("TurnDone error = %q, want the errors list", ev.Error)
				}
				return
			}
		}
	}
}
