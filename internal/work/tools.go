package work

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

// canonicalFileLockPool serializes managed file writes per canonical file path across
// sessions so read, replace and rename cannot race between concurrent writers.
type canonicalFileLockEntry struct {
	mu   sync.Mutex
	refs int
}

type canonicalFileLockPool struct {
	mu    sync.Mutex
	locks map[string]*canonicalFileLockEntry
}

var workspaceFileLocks = &canonicalFileLockPool{locks: make(map[string]*canonicalFileLockEntry)}

func (p *canonicalFileLockPool) lock(canonicalPath string) func() {
	p.mu.Lock()
	e := p.locks[canonicalPath]
	if e == nil {
		e = &canonicalFileLockEntry{}
		p.locks[canonicalPath] = e
	}
	e.refs++
	p.mu.Unlock()

	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		p.mu.Lock()
		e.refs--
		if e.refs == 0 {
			delete(p.locks, canonicalPath)
		}
		p.mu.Unlock()
	}
}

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

func writeAtomicInRoot(root *os.Root, rel, content string, perm os.FileMode) error {
	if perm == 0 {
		perm = 0o644
	}
	var randBuf [8]byte
	_, _ = rand.Read(randBuf[:])
	tmpRel := rel + ".work-tmp." + hex.EncodeToString(randBuf[:])
	f, err := root.OpenFile(tmpRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return fmt.Errorf("create temp file for %s: %w", filepath.ToSlash(rel), err)
	}
	_, wErr := io.WriteString(f, content)
	cErr := f.Close()
	if wErr != nil {
		_ = root.Remove(tmpRel)
		return wErr
	}
	if cErr != nil {
		_ = root.Remove(tmpRel)
		return cErr
	}
	if err := root.Rename(tmpRel, rel); err != nil {
		_ = root.Remove(tmpRel)
		return fmt.Errorf("replace %s atomically: %w", filepath.ToSlash(rel), err)
	}
	return nil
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
		Path  string `json:"path"`
		IsDir bool   `json:"is_dir"`
		Size  int64  `json:"size"`
	}
	out := []item{}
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
		if len(entries) > maxToolListEntries {
			truncated = true
		}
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
			out = append(out, item{Path: filepath.ToSlash(child), IsDir: e.IsDir(), Size: sz})
			if e.IsDir() && cur.depth+1 < maxDepth {
				queue = append(queue, node{rel: child, depth: cur.depth + 1})
			}
		}
	}
	body, err := json.Marshal(map[string]any{"entries": out, "truncated": truncated || len(queue) > 0})
	return string(body), err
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
	partial := len(raw) > maxToolEditFileSize
	if startLine == 0 && endLine == 0 {
		if partial {
			return "", errors.New("file exceeds 2 MiB. Use a line range to inspect its beginning or supply a smaller file")
		}
		text := string(raw)
		return text, validateRead(text, false)
	}
	if partial {
		// The last line of the bounded read may be incomplete.
		end := bytes.LastIndexByte(raw[:maxToolEditFileSize], '\n')
		if end < 0 {
			return "", errors.New("no complete lines within the 2 MiB read limit")
		}
		raw = raw[:end+1]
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
		if partial {
			return "", errors.New("requested line is beyond the 2 MiB read limit")
		}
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
	if partial {
		fmt.Fprintf(&b, "File: %s (lines %d-%d, scan truncated at 2 MiB)\n", filepath.ToSlash(rel), startLine, endLine)
	} else {
		fmt.Fprintf(&b, "File: %s (lines %d-%d of %d)\n", filepath.ToSlash(rel), startLine, endLine, total)
	}
	for ln := startLine; ln <= endLine; ln++ {
		line := fmt.Sprintf("%d: %s\n", ln, lines[ln-1])
		if b.Len()+len(line) > maxToolReadBytes {
			if ln == startLine {
				return "", fmt.Errorf("line %d exceeds the 32 KiB range preview. Read the whole file if it fits within 2 MiB", ln)
			}
			fmt.Fprintf(&b, "…(truncated at line %d; pass start_line=%d to continue)\n", ln-1, ln)
			break
		}
		b.WriteString(line)
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

func (w *WorkspaceFS) SearchFiles(query, rawPath string) (string, error) {
	return w.SearchFilesContext(context.Background(), query, rawPath)
}

func (w *WorkspaceFS) SearchFilesContext(ctx context.Context, query, rawPath string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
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
	type hit struct {
		Path string `json:"path"`
		Line int    `json:"line"`
		Text string `json:"text"`
	}
	hits := []hit{}
	truncated := false
	var cancelErr error
	visited := 0
	var walk func(cur string)
	walk = func(cur string) {
		if cancelErr != nil || len(hits) >= maxToolSearchHits || visited >= maxToolSearchFiles {
			return
		}
		if err := ctx.Err(); err != nil {
			cancelErr = err
			return
		}
		f, err := root.Open(cur)
		if err != nil {
			return
		}
		entries, err := f.ReadDir(501)
		if len(entries) > 500 {
			entries = entries[:500]
			truncated = true
		}
		_ = f.Close()
		if err != nil && !errors.Is(err, io.EOF) {
			return
		}
		for _, e := range entries {
			if cancelErr != nil || len(hits) >= maxToolSearchHits || visited >= maxToolSearchFiles {
				return
			}
			if err := ctx.Err(); err != nil {
				cancelErr = err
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
				if i&255 == 0 {
					if err := ctx.Err(); err != nil {
						cancelErr = err
						return
					}
				}
				if strings.Contains(strings.ToLower(line), needle) {
					snippet := strings.TrimSpace(line)
					if len(snippet) > 160 {
						snippet, _ = truncateTextPreview(snippet, 160)
						snippet += "…"
					}
					hits = append(hits, hit{filepath.ToSlash(child), i + 1, snippet})
					if len(hits) >= maxToolSearchHits {
						return
					}
				}
			}
		}
	}
	walk(rel)
	if cancelErr != nil {
		return "", cancelErr
	}
	body, err := json.Marshal(map[string]any{"matches": hits, "truncated": truncated || len(hits) >= maxToolSearchHits || visited >= maxToolSearchFiles})
	return string(body), err
}

func (w *WorkspaceFS) WriteFile(rawPath, content string) (string, error) {
	rel, err := cleanWorkspaceRel(rawPath, false)
	if err != nil {
		return "", err
	}
	if len(content) > maxToolWriteBytes {
		return "", fmt.Errorf("file content exceeds %d MB limit", maxToolWriteBytes>>20)
	}
	// Serialize all managed writes at the canonical project root so case-insensitive
	// filesystems and directory aliases can never bypass per-file serialization.
	unlock := workspaceFileLocks.lock(w.rootDir)
	defer unlock()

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
	perm := os.FileMode(0o644)
	if st, err := root.Lstat(rel); err == nil {
		existed = true
		if p := st.Mode().Perm(); p != 0 {
			perm = p
		}
	}
	if err := writeAtomicInRoot(root, rel, content, perm); err != nil {
		return "", fmt.Errorf("write %q: %w", rawPath, err)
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
	// Serialize all managed writes at the canonical project root so case-insensitive
	// filesystems and directory aliases can never bypass per-file serialization.
	unlock := workspaceFileLocks.lock(w.rootDir)
	defer unlock()

	root, err := os.OpenRoot(w.rootDir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	perm := os.FileMode(0o644)
	if st, err := root.Lstat(rel); err == nil {
		if p := st.Mode().Perm(); p != 0 {
			perm = p
		}
	}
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
	if len(updated) > maxToolWriteBytes {
		return "", fmt.Errorf("file content exceeds %d MB limit", maxToolWriteBytes>>20)
	}
	if err := writeAtomicInRoot(root, rel, updated, perm); err != nil {
		return "", fmt.Errorf("write %q: %w", rawPath, err)
	}
	return fmt.Sprintf("Updated %s (%d bytes)", filepath.ToSlash(rel), len(updated)), nil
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
