// Package workspace lists the files in a session's folder, for @file mentions. A window lists
// its own sessions' folders; a host lists them for a window viewing one of its sessions.
package workspace

import (
	"bytes"
	"context"
	"io/fs"
	"os/exec"
	"path/filepath"
	"time"
)

// MaxFiles caps one listing.
const MaxFiles = 5000

// ListFiles returns cwd's files as slash-separated paths relative to cwd: git's view of the
// folder (tracked plus untracked, honouring .gitignore) or, outside git, a bounded walk.
func ListFiles(cwd string) []string {
	// 1. Fast path: git ls-files -z (honors .gitignore, skips .git, and avoids C-quoting
	// non-ASCII paths or mangling filenames with spaces).
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-c", "core.fsmonitor=false", "--no-optional-locks", "-C", cwd, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err == nil {
		raw := bytes.Split(out.Bytes(), []byte{0})
		files := make([]string, 0, min(len(raw), MaxFiles))
		seen := make(map[string]bool, len(raw))
		for _, entry := range raw {
			if len(entry) == 0 {
				continue
			}
			line := filepath.ToSlash(string(entry))
			if seen[line] {
				continue
			}
			seen[line] = true
			files = append(files, line)
			if len(files) >= MaxFiles {
				break
			}
		}
		return files
	}

	// 2. Fallback: bounded WalkDir for non-git folders.
	skipDirs := map[string]bool{
		".git": true, "node_modules": true, "vendor": true, ".next": true,
		"dist": true, "build": true, "target": true, "__pycache__": true,
		".venv": true, "venv": true, ".dxh": true, ".claude": true,
	}
	var files []string
	_ = filepath.WalkDir(cwd, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != cwd && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(cwd, path)
		if err != nil || rel == "." {
			return nil
		}
		files = append(files, filepath.ToSlash(rel))
		if len(files) >= MaxFiles {
			return fs.SkipAll
		}
		return nil
	})
	return files
}
