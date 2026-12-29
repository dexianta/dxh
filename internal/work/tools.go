package work

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	maxToolListEntries  = 250
	maxToolReadBytes    = 32 << 10
	maxToolReadLines    = 400
	maxToolSearchHits   = 60
	maxToolSearchFiles  = 1500
	maxToolWriteBytes   = 2 << 20
	maxToolEditFileSize = 2 << 20
)

// WorkspaceFS provides pure-Go, os.OpenRoot-jailed file operations strictly inside one project folder.
type WorkspaceFS struct {
	rootDir string
}

func NewWorkspaceFS(projectDir string) (*WorkspaceFS, error) {
	abs, err := filepath.Abs(strings.TrimSpace(projectDir))
	if err != nil {
		return nil, err
	}
	if st, err := os.Lstat(abs); err == nil {
		if st.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("workspace directory cannot be a symlink")
		}
		if !st.IsDir() {
			return nil, errors.New("workspace path is not a directory")
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(abs, 0o755); err != nil {
			return nil, err
		}
	} else {
		return nil, err
	}
	realDir, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	return &WorkspaceFS{rootDir: realDir}, nil
}

// NewWorkspaceFSInRoot verifies projectDir is a non-symlink child inside projectsRoot via os.OpenRoot.
func NewWorkspaceFSInRoot(projectsRoot, projectDir string) (*WorkspaceFS, error) {
	validDir, err := ValidateExistingProjectDir(projectsRoot, projectDir)
	if err != nil {
		return nil, err
	}
	return &WorkspaceFS{rootDir: validDir}, nil
}

func (w *WorkspaceFS) RootDir() string { return w.rootDir }

func cleanWorkspaceRel(raw string, allowRoot bool) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "." || s == "./" {
		if allowRoot {
			return ".", nil
		}
		return "", errors.New("file path is required")
	}
	s = strings.TrimPrefix(s, "./")
	s = filepath.Clean(filepath.FromSlash(s))
	if s == "." {
		if allowRoot {
			return ".", nil
		}
		return "", errors.New("file path is required")
	}
	if filepath.IsAbs(s) || !filepath.IsLocal(s) {
		return "", errors.New("path must stay inside the project workspace")
	}
	for _, seg := range strings.Split(filepath.ToSlash(s), "/") {
		if strings.HasPrefix(seg, ".") {
			return "", fmt.Errorf("hidden path segment %q is not accessible", seg)
		}
	}
	return s, nil
}

func (w *WorkspaceFS) Exists(rawPath string) bool {
	rel, err := cleanWorkspaceRel(rawPath, false)
	if err != nil {
		return false
	}
	root, err := os.OpenRoot(w.rootDir)
	if err != nil {
		return false
	}
	defer root.Close()
	_, err = root.Lstat(rel)
	return err == nil
}

// WorkspaceEntry is one structured non-symlink entry inside a project workspace.
type WorkspaceEntry struct {
	Path  string `json:"path"`
	IsDir bool   `json:"is_dir"`
	Size  int64  `json:"size,omitempty"`
}

// ListEntries lists non-hidden, non-symlink entries directly inside rawPath (or recursively up to maxDepth).
func (w *WorkspaceFS) ListEntries(rawPath string, maxDepth int) ([]WorkspaceEntry, bool, error) {
	rel, err := cleanWorkspaceRel(rawPath, true)
	if err != nil {
		return nil, false, err
	}
	if maxDepth <= 0 {
		maxDepth = 1
	}
	if maxDepth > 8 {
		maxDepth = 8
	}
	root, err := os.OpenRoot(w.rootDir)
	if err != nil {
		return nil, false, err
	}
	defer root.Close()

	var out []WorkspaceEntry
	truncated := false
	type node struct {
		rel   string
		depth int
	}
	queue := []node{{rel: rel, depth: 0}}
	for len(queue) > 0 && len(out) < maxToolListEntries {
		cur := queue[0]
		queue = queue[1:]
		f, err := root.Open(cur.rel)
		if err != nil {
			if cur.depth == 0 {
				return nil, false, fmt.Errorf("list %q: %w", rawPath, err)
			}
			continue
		}
		entries, err := f.ReadDir(maxToolListEntries + 1)
		_ = f.Close()
		if err != nil && !errors.Is(err, io.EOF) {
			continue
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].IsDir() != entries[j].IsDir() {
				return entries[i].IsDir()
			}
			return entries[i].Name() < entries[j].Name()
		})
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") || e.Type()&os.ModeSymlink != 0 {
				continue
			}
			child := e.Name()
			if cur.rel != "." {
				child = filepath.Join(cur.rel, e.Name())
			}
			if len(out) >= maxToolListEntries {
				truncated = true
				break
			}
			var sz int64
			if !e.IsDir() {
				if info, err := root.Lstat(child); err == nil && info.Mode().IsRegular() {
					sz = info.Size()
				}
			}
			out = append(out, WorkspaceEntry{Path: filepath.ToSlash(child), IsDir: e.IsDir(), Size: sz})
			if e.IsDir() && cur.depth+1 < maxDepth {
				queue = append(queue, node{rel: child, depth: cur.depth + 1})
			}
		}
	}
	return out, truncated, nil
}

// ReadFileRaw reads a regular text file strictly within the workspace and returns its full text
// (capped at maxToolEditFileSize), SHA-256 hex digest, and whether it was truncated.
func (w *WorkspaceFS) ReadFileRaw(rawPath string) (relSlash, content, shaHex string, truncated bool, err error) {
	rel, err := cleanWorkspaceRel(rawPath, false)
	if err != nil {
		return "", "", "", false, err
	}
	root, err := os.OpenRoot(w.rootDir)
	if err != nil {
		return "", "", "", false, err
	}
	defer root.Close()
	lst, err := root.Lstat(rel)
	if err != nil {
		return "", "", "", false, fmt.Errorf("read %q: %w", rawPath, err)
	}
	if lst.Mode()&os.ModeSymlink != 0 || !lst.Mode().IsRegular() {
		return "", "", "", false, fmt.Errorf("%q is not a regular file", rawPath)
	}
	f, err := root.Open(rel)
	if err != nil {
		return "", "", "", false, fmt.Errorf("read %q: %w", rawPath, err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxToolEditFileSize+1))
	if err != nil {
		return "", "", "", false, err
	}
	if len(raw) > maxToolEditFileSize {
		truncated = true
		raw = raw[:maxToolEditFileSize]
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		return "", "", "", false, fmt.Errorf("binary file %s (%d bytes) cannot be read as text", filepath.ToSlash(rel), lst.Size())
	}
	if !utf8.Valid(raw) {
		raw = bytes.ToValidUTF8(raw, []byte(""))
	}
	sum := sha256.Sum256(raw)
	return filepath.ToSlash(rel), string(raw), hex.EncodeToString(sum[:]), truncated, nil
}

// FileSHA256 returns the current SHA-256 hex digest of an existing regular file, or ("", false, nil) if absent.
func (w *WorkspaceFS) FileSHA256(rawPath string) (string, bool, error) {
	rel, err := cleanWorkspaceRel(rawPath, false)
	if err != nil {
		return "", false, err
	}
	root, err := os.OpenRoot(w.rootDir)
	if err != nil {
		return "", false, err
	}
	defer root.Close()
	lst, err := root.Lstat(rel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, err
	}
	if lst.Mode()&os.ModeSymlink != 0 || !lst.Mode().IsRegular() {
		return "", false, fmt.Errorf("%q is not a regular file", rawPath)
	}
	f, err := root.Open(rel)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, maxToolEditFileSize+1)); err != nil {
		return "", false, err
	}
	return hex.EncodeToString(h.Sum(nil)), true, nil
}

func (w *WorkspaceFS) ListFiles(rawPath string, maxDepth int) (string, error) {
	rel, err := cleanWorkspaceRel(rawPath, true)
	if err != nil {
		return "", err
	}
	if maxDepth <= 0 {
		maxDepth = 3
	}
	if maxDepth > 8 {
		maxDepth = 8
	}
	root, err := os.OpenRoot(w.rootDir)
	if err != nil {
		return "", err
	}
	defer root.Close()

	type item struct {
		path  string
		isDir bool
		size  int64
	}
	var out []item
	truncated := false

	type node struct {
		rel   string
		depth int
	}
	queue := []node{{rel: rel, depth: 0}}
	for len(queue) > 0 && len(out) < maxToolListEntries {
		cur := queue[0]
		queue = queue[1:]
		f, err := root.Open(cur.rel)
		if err != nil {
			if cur.depth == 0 {
				return "", fmt.Errorf("list %q: %w", rawPath, err)
			}
			continue
		}
		entries, err := f.ReadDir(maxToolListEntries + 1)
		_ = f.Close()
		if err != nil && !errors.Is(err, io.EOF) {
			continue
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].IsDir() != entries[j].IsDir() {
				return entries[i].IsDir()
			}
			return entries[i].Name() < entries[j].Name()
		})
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") || e.Type()&os.ModeSymlink != 0 {
				continue
			}
			child := e.Name()
			if cur.rel != "." {
				child = filepath.Join(cur.rel, e.Name())
			}
			if len(out) >= maxToolListEntries {
				truncated = true
				break
			}
			var sz int64
			if !e.IsDir() {
				if info, err := root.Lstat(child); err == nil && info.Mode().IsRegular() {
					sz = info.Size()
				}
			}
			out = append(out, item{path: filepath.ToSlash(child), isDir: e.IsDir(), size: sz})
			if e.IsDir() && cur.depth+1 < maxDepth {
				queue = append(queue, node{rel: child, depth: cur.depth + 1})
			}
		}
	}
	if len(out) == 0 {
		return "(workspace is empty)", nil
	}
	var b strings.Builder
	for _, it := range out {
		if it.isDir {
			fmt.Fprintf(&b, "%s/\n", it.path)
		} else {
			fmt.Fprintf(&b, "%s (%d B)\n", it.path, it.size)
		}
	}
	if truncated {
		fmt.Fprintf(&b, "…(truncated at %d entries)\n", maxToolListEntries)
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

func (w *WorkspaceFS) ReadFile(rawPath string, startLine, endLine int) (string, error) {
	rel, err := cleanWorkspaceRel(rawPath, false)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(w.rootDir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	f, err := root.Open(rel)
	if err != nil {
		return "", fmt.Errorf("read %q: %w", rawPath, err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return "", fmt.Errorf("%q is not a regular file", rawPath)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxToolEditFileSize+1))
	if err != nil {
		return "", err
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		return fmt.Sprintf("Binary file %s (%d bytes) — cannot display as text.", filepath.ToSlash(rel), st.Size()), nil
	}
	if !utf8.Valid(raw) {
		raw = bytes.ToValidUTF8(raw, []byte(""))
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	if len(lines) > 1 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	total := len(lines)
	if startLine <= 0 {
		startLine = 1
	}
	if startLine > total {
		return fmt.Sprintf("%s has %d lines (requested start_line %d).", filepath.ToSlash(rel), total, startLine), nil
	}
	if endLine <= 0 || endLine > total {
		endLine = total
	}
	if endLine < startLine {
		endLine = startLine
	}
	if endLine-startLine+1 > maxToolReadLines {
		endLine = startLine + maxToolReadLines - 1
	}
	var b strings.Builder
	fmt.Fprintf(&b, "File: %s (lines %d-%d of %d)\n", filepath.ToSlash(rel), startLine, endLine, total)
	for ln := startLine; ln <= endLine; ln++ {
		line := fmt.Sprintf("%d: %s\n", ln, lines[ln-1])
		if b.Len()+len(line) > maxToolReadBytes {
			fmt.Fprintf(&b, "…(truncated at line %d; pass start_line=%d to continue)\n", ln-1, ln)
			break
		}
		b.WriteString(line)
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

func (w *WorkspaceFS) SearchFiles(query, rawPath string) (string, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return "", errors.New("search query is required")
	}
	rel, err := cleanWorkspaceRel(rawPath, true)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(w.rootDir)
	if err != nil {
		return "", err
	}
	defer root.Close()

	needle := strings.ToLower(q)
	var hits []string
	visited := 0
	var walk func(cur string)
	walk = func(cur string) {
		if len(hits) >= maxToolSearchHits || visited >= maxToolSearchFiles {
			return
		}
		f, err := root.Open(cur)
		if err != nil {
			return
		}
		entries, err := f.ReadDir(500)
		_ = f.Close()
		if err != nil && !errors.Is(err, io.EOF) {
			return
		}
		for _, e := range entries {
			if len(hits) >= maxToolSearchHits || visited >= maxToolSearchFiles {
				return
			}
			if strings.HasPrefix(e.Name(), ".") || e.Type()&os.ModeSymlink != 0 {
				continue
			}
			child := e.Name()
			if cur != "." {
				child = filepath.Join(cur, e.Name())
			}
			if e.IsDir() {
				walk(child)
				continue
			}
			visited++
			info, err := root.Lstat(child)
			if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 512<<10 {
				continue
			}
			rf, err := root.Open(child)
			if err != nil {
				continue
			}
			data, _ := io.ReadAll(io.LimitReader(rf, 512<<10))
			_ = rf.Close()
			if bytes.IndexByte(data, 0) >= 0 {
				continue
			}
			lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
			for i, line := range lines {
				if strings.Contains(strings.ToLower(line), needle) {
					snippet := strings.TrimSpace(line)
					if len(snippet) > 160 {
						snippet = snippet[:160] + "…"
					}
					hits = append(hits, fmt.Sprintf("%s:%d: %s", filepath.ToSlash(child), i+1, snippet))
					if len(hits) >= maxToolSearchHits {
						return
					}
				}
			}
		}
	}
	walk(rel)
	if len(hits) == 0 {
		return fmt.Sprintf("No matches for %q.", q), nil
	}
	out := strings.Join(hits, "\n")
	if len(hits) >= maxToolSearchHits {
		out += fmt.Sprintf("\n…(capped at %d matches)", maxToolSearchHits)
	}
	return out, nil
}

func (w *WorkspaceFS) WriteFile(rawPath, content string) (string, error) {
	rel, err := cleanWorkspaceRel(rawPath, false)
	if err != nil {
		return "", err
	}
	if len(content) > maxToolWriteBytes {
		return "", fmt.Errorf("file content exceeds %d MB limit", maxToolWriteBytes>>20)
	}
	root, err := os.OpenRoot(w.rootDir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if dir := filepath.Dir(rel); dir != "." {
		if err := mkdirAllInRoot(root, dir); err != nil {
			return "", fmt.Errorf("create directory %q: %w", dir, err)
		}
	}
	existed := false
	if _, err := root.Lstat(rel); err == nil {
		existed = true
	}
	f, err := root.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return "", fmt.Errorf("write %q: %w", rawPath, err)
	}
	_, wErr := io.WriteString(f, content)
	cErr := f.Close()
	if wErr != nil {
		return "", wErr
	}
	if cErr != nil {
		return "", cErr
	}
	verb := "Created"
	if existed {
		verb = "Updated"
	}
	return fmt.Sprintf("%s %s (%d bytes)", verb, filepath.ToSlash(rel), len(content)), nil
}

func (w *WorkspaceFS) EditFile(rawPath, oldText, newText string) (string, error) {
	rel, err := cleanWorkspaceRel(rawPath, false)
	if err != nil {
		return "", err
	}
	if oldText == "" {
		return "", errors.New("old_text is required")
	}
	root, err := os.OpenRoot(w.rootDir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	f, err := root.Open(rel)
	if err != nil {
		return "", fmt.Errorf("open %q: %w", rawPath, err)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxToolEditFileSize+1))
	_ = f.Close()
	if err != nil {
		return "", err
	}
	if len(raw) > maxToolEditFileSize {
		return "", errors.New("file too large to edit")
	}
	src := string(raw)
	count := strings.Count(src, oldText)
	if count == 0 {
		return "", fmt.Errorf("old_text not found in %s", filepath.ToSlash(rel))
	}
	if count > 1 {
		return "", fmt.Errorf("old_text matched %d places in %s — include more surrounding context so it is unique", count, filepath.ToSlash(rel))
	}
	updated := strings.Replace(src, oldText, newText, 1)
	return w.WriteFile(rel, updated)
}

func mkdirAllInRoot(root *os.Root, relDir string) error {
	parts := strings.Split(filepath.ToSlash(filepath.Clean(relDir)), "/")
	cur := ""
	for _, p := range parts {
		if p == "" || p == "." {
			continue
		}
		if cur == "" {
			cur = p
		} else {
			cur = filepath.Join(cur, p)
		}
		if err := root.Mkdir(cur, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			if st, sErr := root.Lstat(cur); sErr != nil || !st.IsDir() {
				return err
			}
		}
	}
	return nil
}
