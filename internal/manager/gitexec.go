package manager

import "context"

// Shared git helpers for packages that build on fork snapshots (internal/peer), so there
// is one implementation of each.

// GitReadOnly runs git with --no-optional-locks in dir and returns trimmed stdout; the
// error carries git's stderr.
func GitReadOnly(ctx context.Context, dir string, args ...string) (string, error) {
	return runGitReadOnly(ctx, dir, args...)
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

// EnsureGitInfoExclude appends entry to <gitCommonDir>/info/exclude unless already present.
func EnsureGitInfoExclude(gitCommonDir, entry string) {
	ensureGitInfoExclude(gitCommonDir, entry)
}
