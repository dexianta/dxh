package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

// BtwOptions configures an ephemeral `/btw` side-question call that runs
// independently of the live session without polluting conversation history.
type BtwOptions struct {
	Harness    core.Harness
	Cwd        string
	Model      string
	BinaryPath string // optional override for testing
	TextOnly   bool   // Catalog synthesis from supplied text, with stricter tool settings
}

// RunBtw executes a single-turn, ephemeral side question against the given harness
// (supported across agy, claude, and codex) without modifying the main session.
func RunBtw(ctx context.Context, opts BtwOptions, prompt string) (string, error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return "", errors.New("empty /btw prompt")
	}

	switch opts.Harness {
	case core.HarnessAgy:
		return runBtwAgy(ctx, opts, prompt)
	case core.HarnessClaude:
		return runBtwClaude(ctx, opts, prompt)
	case core.HarnessCodex:
		return runBtwCodex(ctx, opts, prompt)
	default:
		return "", fmt.Errorf("unsupported harness for /btw: %q", opts.Harness)
	}
}

func runBtwAgy(ctx context.Context, opts BtwOptions, prompt string) (string, error) {
	bin := opts.BinaryPath
	if bin == "" {
		bin = resolveBinary("agy")
	}
	modelArgs := discover.ProfileFor(core.HarnessAgy).BtwModelArgs(opts.Model)
	if opts.TextOnly {
		modelArgs = append(modelArgs, "--mode", "plan", "--sandbox")
	}
	resp, err := execBtwAgy(ctx, bin, opts.Cwd, modelArgs, prompt)
	if err != nil && strings.Contains(err.Error(), "--effort") {
		// Safety net: if the configured/default model rejects --effort, retry without it.
		var retryArgs []string
		for i := 0; i < len(modelArgs); i++ {
			if modelArgs[i] == "--effort" {
				i++
				continue
			}
			retryArgs = append(retryArgs, modelArgs[i])
		}
		if resp2, err2 := execBtwAgy(ctx, bin, opts.Cwd, retryArgs, prompt); err2 == nil {
			return resp2, nil
		}
	}
	return resp, err
}

func execBtwAgy(ctx context.Context, bin, cwd string, modelArgs []string, prompt string) (string, error) {
	args := []string{
		"--output-format", "json",
		"--disable-slash-commands",
	}
	args = append(args, modelArgs...)
	if strings.HasPrefix(prompt, "-") {
		args = append(args, "--print="+prompt)
	} else {
		args = append(args, "--print", prompt)
	}

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = processWaitDelay
	terminateOnCancel(cmd)
	if cwd != "" {
		cmd.Dir = cwd
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()

	rawOut := strings.TrimSpace(stdout.String())
	var parsed struct {
		ConversationID string `json:"conversation_id"`
		Status         string `json:"status"`
		Response       string `json:"response"`
		Error          string `json:"error"`
	}
	jsonOK := rawOut != "" && json.Unmarshal([]byte(rawOut), &parsed) == nil
	if jsonOK && strings.TrimSpace(parsed.ConversationID) != "" {
		// Reclaim the temporary conversation immediately so it never clutters Catalog or disk.
		cleanCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		cleanCmd := exec.CommandContext(cleanCtx, bin, "conversations", "clean", "-y", strings.TrimSpace(parsed.ConversationID))
		cleanCmd.WaitDelay = processWaitDelay
		_ = cleanCmd.Run()
		cancel()
	}

	if runErr != nil {
		detail := strings.TrimSpace(stderr.String())
		if jsonOK && parsed.Error != "" {
			detail = parsed.Error
		}
		if detail != "" {
			return "", fmt.Errorf("agy /btw: %w (%s)", runErr, detail)
		}
		return "", fmt.Errorf("agy /btw: %w", runErr)
	}

	if jsonOK {
		if parsed.Error != "" {
			return "", fmt.Errorf("agy /btw: %s", parsed.Error)
		}
		if resp := strings.TrimSpace(parsed.Response); resp != "" {
			return resp, nil
		}
	}
	if rawOut != "" {
		return rawOut, nil
	}
	return "", errors.New("agy /btw returned an empty response")
}

func runBtwClaude(ctx context.Context, opts BtwOptions, prompt string) (string, error) {
	bin := opts.BinaryPath
	if bin == "" {
		bin = resolveBinary("claude")
	}
	args := []string{
		"-p",
		"--no-session-persistence",
		"--output-format", "text",
		"--tools", "",
	}
	if opts.TextOnly {
		args = append(args, "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`)
	}
	args = append(args, discover.ProfileFor(core.HarnessClaude).BtwModelArgs(opts.Model)...)
	args = append(args, "--", prompt)

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = processWaitDelay
	terminateOnCancel(cmd)
	if opts.Cwd != "" {
		cmd.Dir = opts.Cwd
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			return "", fmt.Errorf("claude /btw: %w (%s)", err, detail)
		}
		return "", fmt.Errorf("claude /btw: %w", err)
	}
	out := strings.TrimSpace(stdout.String())
	if out == "" {
		return "", errors.New("claude /btw returned an empty response")
	}
	return out, nil
}

func runBtwCodex(ctx context.Context, opts BtwOptions, prompt string) (string, error) {
	bin := opts.BinaryPath
	if bin == "" {
		bin = resolveBinary("codex")
	}
	tmp, err := os.CreateTemp("", "dxh-btw-*.txt")
	if err != nil {
		return "", fmt.Errorf("codex /btw temp file: %w", err)
	}
	outPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(outPath)

	args := []string{
		"exec",
		"--ephemeral",
		"--skip-git-repo-check",
		"-s", "read-only",
		"-o", outPath,
	}
	if opts.TextOnly {
		args = append(args, "--ignore-user-config")
	}
	args = append(args, discover.ProfileFor(core.HarnessCodex).BtwModelArgs(opts.Model)...)
	args = append(args, "--", prompt)

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = processWaitDelay
	terminateOnCancel(cmd)
	if opts.Cwd != "" {
		cmd.Dir = opts.Cwd
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			return "", fmt.Errorf("codex /btw: %w (%s)", err, detail)
		}
		return "", fmt.Errorf("codex /btw: %w", err)
	}

	if b, readErr := os.ReadFile(outPath); readErr == nil {
		if msg := strings.TrimSpace(string(b)); msg != "" {
			return msg, nil
		}
	}
	if out := strings.TrimSpace(stdout.String()); out != "" {
		return out, nil
	}
	return "", errors.New("codex /btw returned an empty response")
}
