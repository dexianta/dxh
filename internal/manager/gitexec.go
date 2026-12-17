package manager

import (
	"context"
	"os"
	"os/exec"
	"time"
)

// Shared git helpers for packages that build on fork snapshots (internal/peer), so there
// is one implementation of each.

// gitWaitDelay bounds how long a cancelled git (or an ssh child holding its pipes) may
// take to exit after SIGTERM before it is killed outright.
const gitWaitDelay = 5 * time.Second

// noPromptGitEnv keeps every git dxh runs from asking for anything: no terminal prompt,
// no askpass helper (an empty GIT_ASKPASS also stops git falling back to core.askPass or
// SSH_ASKPASS), no Git Credential Manager dialog. Credential helpers that answer without
// asking (a keychain) still work.
var noPromptGitEnv = []string{
	"GIT_TERMINAL_PROMPT=0",
	"GIT_ASKPASS=",
	"SSH_ASKPASS=",
	"SSH_ASKPASS_REQUIRE=never",
	"GCM_INTERACTIVE=never",
}

// NoPromptEnv returns base (nil: the process environment) plus the no-prompt settings.
func NoPromptEnv(base []string) []string {
	if base == nil {
		base = os.Environ()
	}
	out := make([]string, 0, len(base)+len(noPromptGitEnv))
	out = append(out, base...)
	return append(out, noPromptGitEnv...)
}

// SSHBatchEnv returns GIT_SSH_COMMAND=ssh -o BatchMode=yes for git commands in repoDir
// that may reach a remote over ssh, unless the user configured their own ssh command
// (GIT_SSH_COMMAND, GIT_SSH or core.sshCommand), which is left alone.
func SSHBatchEnv(ctx context.Context, repoDir string) []string {
	if os.Getenv("GIT_SSH_COMMAND") != "" || os.Getenv("GIT_SSH") != "" {
		return nil
	}
	if custom, _ := runGitReadOnly(ctx, repoDir, "config", "--get", "core.sshCommand"); custom != "" {
		return nil
	}
	return []string{"GIT_SSH_COMMAND=ssh -o BatchMode=yes"}
}

// PrepareGitCmd gives a git command dxh's process handling: its own session without a
// controlling terminal, SIGTERM to its process group on cancel, and a bounded WaitDelay.
func PrepareGitCmd(cmd *exec.Cmd) {
	prepareGitCmd(cmd)
}

// GitReadOnly runs git with --no-optional-locks in dir and returns trimmed stdout; the
// error carries git's stderr.
func GitReadOnly(ctx context.Context, dir string, args ...string) (string, error) {
	return runGitReadOnly(ctx, dir, args...)
}

// GitProbe is GitReadOnly that never fetches: in a partial (--filter) clone a missing
// object would otherwise be lazily fetched from the promisor remote, so "do you have this
// commit?" would hit the network and could hang or prompt.
func GitProbe(ctx context.Context, dir string, args ...string) (string, error) {
	b, err := runGitReadOnlyRawEnv(ctx, dir, []string{"GIT_NO_LAZY_FETCH=1"}, args...)
	if err != nil {
		return "", err
	}
	return trimOutput(b), nil
}

// GitWithEnv runs git in dir with env (nil inherits the process environment) and returns
// trimmed stdout; the error carries git's stderr.
func GitWithEnv(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	return runGitWithEnv(ctx, dir, env, args...)
}

// FirstRootCommit returns the lexicographically first root commit reachable from HEAD in
// dir, or "" when there is none. Peers use it to recognise the same repository.
func FirstRootCommit(ctx context.Context, dir string) string {
	return resolveFirstRootCommit(ctx, dir)
}
