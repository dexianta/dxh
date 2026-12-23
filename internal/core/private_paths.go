package core

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

var deniedHomeSubdirs = []string{
	".dxh",
	".ssh",
	".aws",
	".gnupg",
	".kube",
	".docker",
	".config/gh",
	".netrc",
	// Credentials other tools keep in plain files.
	".codex/auth.json",
	".claude/.credentials.json",
	".config/gcloud",
	".azure",
	".git-credentials",
	".npmrc",
	".pypirc",
}

// IsPrivateHostPath reports whether a canonical host path is excluded from remote file access.
func IsPrivateHostPath(realTarget string) bool {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return false
	}
	if realHome, err := filepath.EvalSymlinks(home); err == nil && realHome != "" {
		home = realHome
	}
	for _, sub := range deniedHomeSubdirs {
		denied := filepath.Join(home, filepath.FromSlash(sub))
		if isWithinDirFold(denied, realTarget) {
			return true
		}
		if realDenied, err := filepath.EvalSymlinks(denied); err == nil && realDenied != "" {
			if isWithinDirFold(realDenied, realTarget) {
				return true
			}
		}
	}
	return false
}

// isWithinDirFold is isWithinDir ignoring case where the filesystem usually does (macOS,
// Windows): there ~/.SSH/id_rsa is ~/.ssh/id_rsa, and EvalSymlinks keeps the caller's casing.
func isWithinDirFold(root, target string) bool {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		root, target = strings.ToLower(root), strings.ToLower(target)
	}
	rel, err := filepath.Rel(root, target)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}
