package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// GitStatusInfo summarizes a folder's git branch, short HEAD hash, and dirty state.
type GitStatusInfo struct {
	Branch string `json:"branch,omitempty"`
	Hash   string `json:"hash,omitempty"`
	Dirty  bool   `json:"dirty,omitempty"`
}

// DiffFileEntry describes one modified or untracked file in a git working tree.
type DiffFileEntry struct {
	Status    string `json:"status"`
	Path      string `json:"path"`
	Added     int    `json:"added,omitempty"`
	Deleted   int    `json:"deleted,omitempty"`
	Binary    bool   `json:"binary,omitempty"`
	Untracked bool   `json:"untracked,omitempty"`
}

// DiffSummary is the working-tree diff overview for a repository folder.
type DiffSummary struct {
	RepoRoot string          `json:"repo_root,omitempty"`
	Branch   string          `json:"branch,omitempty"`
	Files    []DiffFileEntry `json:"files,omitempty"`
	Err      string          `json:"err,omitempty"`
}

const maxUntrackedPreviewBytes = 512 << 10

// ProbeGitStatus returns branch, short commit hash, and dirty flag for cwd.
func ProbeGitStatus(ctx context.Context, cwd string) GitStatusInfo {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return GitStatusInfo{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	out, err := runGitQuiet(tctx, cwd, "status", "--porcelain=v2", "--branch")
	if err != nil {
		return GitStatusInfo{}
	}
	b, h, d := ParseGitPorcelainV2(out)
	return GitStatusInfo{Branch: b, Hash: h, Dirty: d}
}

// ParseGitPorcelainV2 extracts branch, short OID, and dirty flag from `git status --porcelain=v2 --branch`.
func ParseGitPorcelainV2(out string) (branch, hash string, dirty bool) {
	lines := strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
	for _, line := range lines {
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "# ") {
			switch {
			case strings.HasPrefix(line, "# branch.oid "):
				oid := strings.TrimSpace(strings.TrimPrefix(line, "# branch.oid "))
				if oid != "" && oid != "(initial)" {
					if len(oid) > 7 {
						oid = oid[:7]
					}
					hash = oid
				}
			case strings.HasPrefix(line, "# branch.head "):
				head := strings.TrimSpace(strings.TrimPrefix(line, "# branch.head "))
				if head == "(detached)" || head == "HEAD" {
					branch = "detached"
				} else {
					branch = head
				}
			}
			continue
		}
		dirty = true
	}
	return branch, hash, dirty
}

func runGitQuiet(ctx context.Context, dir string, args ...string) (string, error) {
	base := []string{"-c", "core.fsmonitor=false", "--no-optional-locks", "-C", dir}
	cmd := exec.CommandContext(ctx, "git", append(base, args...)...)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return out.String(), err
}

// RepoTopLevel returns the canonical git working tree top-level directory containing dir.
func RepoTopLevel(ctx context.Context, dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", errors.New("empty directory")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	top, err := runGitQuiet(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	top = strings.TrimSpace(top)
	if top == "" {
		return "", errors.New("not a git repository")
	}
	return filepath.Clean(top), nil
}

func pathWithinRoot(root, rel string) (string, bool) {
	cleanRoot := filepath.Clean(root)
	if cleanRoot == "" || rel == "" || filepath.IsAbs(rel) {
		return "", false
	}
	if strings.ContainsRune(rel, 0) {
		return "", false
	}
	joined := filepath.Clean(filepath.Join(cleanRoot, rel))
	if joined == cleanRoot {
		return "", false
	}
	if !strings.HasPrefix(joined, cleanRoot+string(filepath.Separator)) {
		return "", false
	}
	return joined, true
}

// readBoundedRegularFile opens rel strictly inside root using os.OpenRoot (preventing symlink
// escapes), verifies the target is a regular file via Lstat (preventing FIFO/device hangs),
// and reads at most maxBytes.
func readBoundedRegularFile(root, rel string, maxBytes int64) ([]byte, error) {
	if _, ok := pathWithinRoot(root, rel); !ok {
		return nil, errors.New("invalid file path")
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	info, err := r.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	f, err := r.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// Re-check opened descriptor to guard against TOCTOU replacement with a FIFO/device.
	finfo, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !finfo.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	return io.ReadAll(io.LimitReader(f, maxBytes))
}

func isUntrackedInRepo(ctx context.Context, repoRoot, relPath string) bool {
	out, err := runGitQuiet(ctx, repoRoot, "ls-files", "--others", "--exclude-standard", "-z", "--", relPath)
	if err != nil || out == "" {
		return false
	}
	want := filepath.ToSlash(filepath.Clean(relPath))
	for _, entry := range strings.Split(out, "\x00") {
		if entry == "" {
			continue
		}
		if filepath.ToSlash(filepath.Clean(entry)) == want {
			return true
		}
	}
	return false
}

// parsePorcelainZ parses NUL-delimited `git status --porcelain=v1 -z -uall` output into
// (xy, path) entries without mangling spaces, quotes, or filenames containing " -> ".
type porcelainEntry struct {
	xy   string
	path string
}

func parsePorcelainZ(raw string) []porcelainEntry {
	if raw == "" {
		return nil
	}
	recs := strings.Split(raw, "\x00")
	var out []porcelainEntry
	for i := 0; i < len(recs); i++ {
		rec := recs[i]
		if len(rec) < 4 || rec[2] != ' ' {
			continue
		}
		xy := rec[:2]
		p := rec[3:]
		// In porcelain -z, rename/copy records are followed by a second NUL-terminated field
		// carrying the original source path; consume it so it isn't parsed as a separate entry.
		if xy[0] == 'R' || xy[0] == 'C' || xy[1] == 'R' || xy[1] == 'C' {
			i++
		}
		if p == "" {
			continue
		}
		out = append(out, porcelainEntry{xy: xy, path: p})
	}
	return out
}

// parseNumstatZ parses NUL-delimited `git diff --numstat -z` output.
type numstatPair struct {
	add, del int
	bin      bool
}

func parseNumstatZ(raw string, stats map[string]numstatPair) {
	if raw == "" {
		return
	}
	recs := strings.Split(raw, "\x00")
	for i := 0; i < len(recs); i++ {
		rec := recs[i]
		if rec == "" {
			continue
		}
		parts := strings.SplitN(rec, "\t", 3)
		if len(parts) < 3 {
			continue
		}
		p := parts[2]
		if p == "" {
			// Rename in --numstat -z format: "<add>\t<del>\t\0<old>\0<new>\0".
			if i+2 < len(recs) {
				p = recs[i+2]
				i += 2
			} else {
				continue
			}
		}
		sp := stats[p]
		if parts[0] == "-" || parts[1] == "-" {
			sp.bin = true
		} else {
			a, _ := strconv.Atoi(parts[0])
			d, _ := strconv.Atoi(parts[1])
			sp.add += a
			sp.del += d
		}
		stats[p] = sp
	}
}

// InspectGitDiffSummary lists modified and untracked files in cwd's git repository.
func InspectGitDiffSummary(ctx context.Context, cwd string) DiffSummary {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return DiffSummary{Err: "No working directory for this session"}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	repoRoot, err := RepoTopLevel(tctx, cwd)
	if err != nil {
		return DiffSummary{Err: "Not a git repository (" + cwd + ")"}
	}

	branch := ""
	if br, err := runGitQuiet(tctx, repoRoot, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		branch = strings.TrimSpace(br)
	}

	statusOut, err := runGitQuiet(tctx, repoRoot, "status", "--porcelain=v1", "-z", "-uall")
	if err != nil {
		return DiffSummary{RepoRoot: repoRoot, Branch: branch, Err: "git status failed: " + err.Error()}
	}

	stats := make(map[string]numstatPair)
	if ns, err := runGitQuiet(tctx, repoRoot, "diff", "--no-ext-diff", "--no-textconv", "--numstat", "-z"); err == nil {
		parseNumstatZ(ns, stats)
	}
	if ns, err := runGitQuiet(tctx, repoRoot, "diff", "--no-ext-diff", "--no-textconv", "--cached", "--numstat", "-z"); err == nil {
		parseNumstatZ(ns, stats)
	}

	var files []DiffFileEntry
	for _, entry := range parsePorcelainZ(statusOut) {
		xy := entry.xy
		pathPart := entry.path

		st := "M"
		untracked := false
		switch {
		case xy == "??":
			st = "?"
			untracked = true
		case strings.ContainsRune(xy, 'A'):
			st = "A"
		case strings.ContainsRune(xy, 'D'):
			st = "D"
		case strings.ContainsRune(xy, 'R'):
			st = "R"
		}

		sp := stats[pathPart]
		if untracked {
			if b, err := readBoundedRegularFile(repoRoot, pathPart, maxUntrackedPreviewBytes); err == nil {
				if bytes.IndexByte(b[:min(len(b), 512)], 0) >= 0 {
					sp.bin = true
				} else if len(b) > 0 {
					sp.add = bytes.Count(b, []byte{'\n'})
					if b[len(b)-1] != '\n' {
						sp.add++
					}
				}
			}
		}

		files = append(files, DiffFileEntry{
			Status:    st,
			Path:      pathPart,
			Added:     sp.add,
			Deleted:   sp.del,
			Binary:    sp.bin,
			Untracked: untracked,
		})
	}
	return DiffSummary{RepoRoot: repoRoot, Branch: branch, Files: files}
}

// InspectGitFileDiff returns unified diff lines for relPath inside repoRoot.
func InspectGitFileDiff(ctx context.Context, repoRoot, relPath string, untracked bool) ([]string, string) {
	if repoRoot == "" || relPath == "" {
		return nil, "No file selected"
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	// Derive the canonical git root on the server rather than trusting raw client input.
	topRoot, err := RepoTopLevel(tctx, repoRoot)
	if err != nil {
		return nil, "Not a git repository"
	}
	if _, ok := pathWithinRoot(topRoot, relPath); !ok {
		return nil, "Invalid file path"
	}
	if untracked {
		// Verify via git that relPath is genuinely an untracked, non-ignored file so callers
		// can never use untracked=true to read gitignored secrets or arbitrary host files.
		if !isUntrackedInRepo(tctx, topRoot, relPath) {
			return nil, "File is not an untracked working-tree file"
		}
		b, err := readBoundedRegularFile(topRoot, relPath, maxUntrackedPreviewBytes)
		if err != nil {
			return nil, err.Error()
		}
		if bytes.IndexByte(b[:min(len(b), 512)], 0) >= 0 {
			return []string{"(binary untracked file)"}, ""
		}
		rawLines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
		maxL := min(len(rawLines), 400)
		out := make([]string, 0, maxL+2)
		out = append(out, fmt.Sprintf("@@ new file: %s (%d lines) @@", relPath, len(rawLines)))
		for i := 0; i < maxL; i++ {
			out = append(out, "+"+rawLines[i])
		}
		if len(rawLines) > maxL {
			out = append(out, fmt.Sprintf("… (%d more lines)", len(rawLines)-maxL))
		}
		return out, ""
	}

	raw, err := runGitQuiet(tctx, topRoot, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "HEAD", "--", relPath)
	if err != nil || strings.TrimSpace(raw) == "" {
		w, _ := runGitQuiet(tctx, topRoot, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--", relPath)
		c, _ := runGitQuiet(tctx, topRoot, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--cached", "--", relPath)
		raw = strings.TrimSpace(c + "\n" + w)
	}
	if strings.TrimSpace(raw) == "" {
		return []string{"(no textual diff available)"}, ""
	}
	lines := strings.Split(strings.TrimRight(raw, "\n"), "\n")
	if len(lines) > 500 {
		extra := len(lines) - 500
		lines = append(lines[:500], fmt.Sprintf("… (%d more diff lines)", extra))
	}
	return lines, ""
}
