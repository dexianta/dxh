package remote

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

const (
	maxFileReadBytes     = 2 << 20   // cap raw bytes read from disk for text preview
	maxFilePreviewBytes  = 180 << 10 // cap text payload sent to mobile
	maxFilePreviewLines  = 1500      // cap rendered lines in mobile viewer
	maxHTMLPreviewBytes  = 600 << 10 // allow full self-contained HTML/SVG UI mockups without truncation
	maxHTMLPreviewLines  = 10000
	maxImagePreviewBytes = core.MaxArtifactBytes // ~1.5MB raw -> ~2MB base64, well below maxHostSendBytes
	maxDirPreviewEntries = 200
	maxWalkSearchEntries = 3000
	maxFileListEntries   = 1500
	fileWalkTimeout      = 2 * time.Second
)

var (
	reFileLineHash  = regexp.MustCompile(`(?i)#L?(\d+)(?:-L?(\d+))?$`)
	reFileLineColon = regexp.MustCompile(`:(\d+)(?:(?:-(\d+))|(?::\d+))?$`)
	reHintPathToken = regexp.MustCompile(`(?:file://)?(?:~\/|\/|\.\.?\/)?[A-Za-z0-9_.-]+(?:\/[A-Za-z0-9_.-]+)+`)
)

// parseFileRef splits a raw path or file:// URI into a clean filesystem path and optional 1-based line range.
func parseFileRef(raw string) (cleanPath string, focusStart, focusEnd int) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", 0, 0
	}
	isFileURI := strings.HasPrefix(strings.ToLower(s), "file://")
	uriParsed := false
	if isFileURI {
		if u, err := url.Parse(s); err == nil && u.Path != "" {
			uriParsed = true
			if u.Fragment != "" {
				if m := reFileLineHash.FindStringSubmatch("#" + u.Fragment); m != nil {
					focusStart, _ = strconv.Atoi(m[1])
					if m[2] != "" {
						focusEnd, _ = strconv.Atoi(m[2])
					}
				}
			}
			s = u.Path
		} else {
			s = s[len("file://"):]
		}
	}
	if focusStart == 0 {
		if m := reFileLineHash.FindStringSubmatchIndex(s); m != nil {
			sub := reFileLineHash.FindStringSubmatch(s)
			focusStart, _ = strconv.Atoi(sub[1])
			if sub[2] != "" {
				focusEnd, _ = strconv.Atoi(sub[2])
			}
			s = s[:m[0]]
		}
	}
	if focusStart == 0 {
		if m := reFileLineColon.FindStringSubmatchIndex(s); m != nil {
			sub := reFileLineColon.FindStringSubmatch(s)
			focusStart, _ = strconv.Atoi(sub[1])
			if sub[2] != "" {
				focusEnd, _ = strconv.Atoi(sub[2])
			}
			s = s[:m[0]]
		}
	}
	// Only unescape file:// URIs that failed url.Parse; never corrupt literal '%' in local paths.
	if isFileURI && !uriParsed {
		if dec, err := url.PathUnescape(s); err == nil && dec != "" {
			s = dec
		}
	}
	if focusEnd > 0 && focusEnd < focusStart {
		focusStart, focusEnd = focusEnd, focusStart
	}
	if focusStart > 0 && focusEnd == 0 {
		focusEnd = focusStart
	}
	return strings.TrimSpace(s), focusStart, focusEnd
}

func collectRecentTaskPaths(snap manager.TaskSnapshot) []string {
	var out []string
	seen := make(map[string]struct{})
	add := func(cand string) {
		p, _, _ := parseFileRef(cand)
		p = strings.TrimRight(p, ".,;:!?)\"'`")
		if p == "" {
			return
		}
		if _, ok := seen[p]; ok {
			return
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	for i := len(snap.Timeline) - 1; i >= 0; i-- {
		it := snap.Timeline[i]
		if it.Tool != nil && it.Tool.Info != "" {
			for _, m := range reHintPathToken.FindAllString(it.Tool.Info, -1) {
				add(m)
			}
		}
		if it.Text != "" && (it.Kind == "assistant" || it.Kind == "user") {
			for _, m := range reHintPathToken.FindAllString(it.Text, -1) {
				add(m)
			}
		}
		if len(out) >= 120 {
			break
		}
	}
	return out
}

func canonicalAllowedRoots(roots []string) []string {
	seen := make(map[string]struct{}, len(roots))
	out := make([]string, 0, len(roots))
	for _, r := range roots {
		r = core.ExpandHome(strings.TrimSpace(r))
		if r == "" {
			continue
		}
		abs, err := filepath.Abs(r)
		if err != nil {
			continue
		}
		realPath, err := filepath.EvalSymlinks(abs)
		if err != nil {
			continue
		}
		fi, err := os.Stat(realPath)
		if err != nil || !fi.IsDir() {
			continue
		}
		realPath = filepath.Clean(realPath)
		if _, dup := seen[realPath]; dup {
			continue
		}
		seen[realPath] = struct{}{}
		out = append(out, realPath)
	}
	return out
}

func isWithinDir(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// validateReadableTarget canonicalizes cand via EvalSymlinks and enforces that it lies
// inside at least one server-authorized project root and is not in a sensitive dot-directory.
func validateReadableTarget(cand string, allowedRoots []string) (string, error) {
	abs, err := filepath.Abs(cand)
	if err != nil {
		return "", fmt.Errorf("invalid path")
	}
	realTarget, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	realTarget = filepath.Clean(realTarget)
	if core.IsPrivateHostPath(realTarget) {
		return "", fmt.Errorf("access denied for sensitive path")
	}
	for _, root := range allowedRoots {
		if isWithinDir(root, realTarget) {
			return realTarget, nil
		}
	}
	return "", fmt.Errorf("path is outside allowed project folders")
}

func resolveReadablePath(ctx context.Context, cleanPath, baseCwd string, allowedRoots []string, recentPaths []string) (string, error) {
	if cleanPath == "" {
		return "", fmt.Errorf("file path is required")
	}
	roots := canonicalAllowedRoots(allowedRoots)
	if len(roots) == 0 {
		return "", fmt.Errorf("no project folder configured")
	}

	// Only accept baseCwd if it itself resolves inside an allowed root.
	effectiveBase := ""
	if baseCwd = core.ExpandHome(strings.TrimSpace(baseCwd)); baseCwd != "" {
		if vb, err := validateReadableTarget(baseCwd, roots); err == nil {
			effectiveBase = vb
		}
	}
	if effectiveBase == "" {
		effectiveBase = roots[0]
	}

	p := core.ExpandHome(cleanPath)
	if filepath.IsAbs(p) {
		p = filepath.Clean(p)
		if _, err := os.Stat(p); err != nil {
			return "", fmt.Errorf("file not found: %s", cleanPath)
		}
		return validateReadableTarget(p, roots)
	}

	cand := filepath.Clean(filepath.Join(effectiveBase, p))
	if _, err := os.Stat(cand); err == nil {
		return validateReadableTarget(cand, roots)
	}

	// Match against paths recently referenced in the active task (helps bare basenames like "agent.go").
	normSuffix := "/" + filepath.ToSlash(filepath.Clean(p))
	for _, hint := range recentPaths {
		hp := core.ExpandHome(hint)
		if !filepath.IsAbs(hp) {
			hp = filepath.Join(effectiveBase, hp)
		}
		hp = filepath.Clean(hp)
		slash := filepath.ToSlash(hp)
		if slash == filepath.ToSlash(p) || strings.HasSuffix(slash, normSuffix) {
			if _, err := os.Stat(hp); err == nil {
				if resolved, err := validateReadableTarget(hp, roots); err == nil {
					return resolved, nil
				}
			}
		}
	}

	// Fast bounded search inside the active project folder as a fallback.
	walkCtx, cancel := context.WithTimeout(ctx, fileWalkTimeout)
	defer cancel()
	var found string
	visited := 0
	_ = filepath.WalkDir(effectiveBase, func(cur string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if walkCtx.Err() != nil {
			return fs.SkipAll
		}
		visited++
		if visited > maxWalkSearchEntries {
			return fs.SkipAll
		}
		if d.IsDir() {
			if cur != effectiveBase && ignoredFileDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(filepath.ToSlash(cur), normSuffix) {
			if resolved, vErr := validateReadableTarget(cur, roots); vErr == nil {
				found = resolved
				return fs.SkipAll
			}
		}
		return nil
	})
	if found != "" {
		return found, nil
	}
	return "", fmt.Errorf("file not found: %s", cleanPath)
}

func ignoredFileDir(name string) bool {
	switch name {
	case ".git", ".dxh", "node_modules", ".next", "dist", "build", "vendor", ".venv", "__pycache__", ".cache", "target":
		return true
	}
	return false
}

// Walk breadth first so top-level folders remain discoverable even when a
// subtree is huge. ReadDir(n) bounds the work even in a single wide directory.
func listFilesForRemote(ctx context.Context, path, cwd string, allowedRoots []string) (*FileListView, error) {
	ctx, cancel := context.WithTimeout(ctx, fileWalkTimeout)
	defer cancel()
	roots := canonicalAllowedRoots(allowedRoots)
	if len(roots) == 0 {
		return nil, fmt.Errorf("no project folder configured")
	}
	if cwd == "" {
		cwd = roots[0]
	}
	base, err := validateReadableTarget(core.ExpandHome(cwd), roots)
	if err != nil {
		return nil, err
	}
	path = core.ExpandHome(strings.TrimSpace(path))
	if !filepath.IsAbs(path) {
		path = filepath.Join(base, path)
	}
	root, err := validateReadableTarget(path, roots)
	if err != nil {
		return nil, err
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	rel, err := filepath.Rel(base, root)
	if err != nil {
		rel = root
	}
	list := &FileListView{Root: root, RelRoot: filepath.ToSlash(rel), Entries: []FileListEntry{}}
	queue := []string{"."}
	remaining := maxWalkSearchEntries
	for len(queue) > 0 {
		if ctx.Err() != nil || remaining == 0 {
			list.Truncated = true
			break
		}
		parent := queue[0]
		queue = queue[1:]
		f, err := dir.Open(parent)
		if err != nil {
			list.Truncated = true
			continue
		}
		children, err := f.ReadDir(remaining + 1)
		f.Close()
		if err != nil && err != io.EOF {
			list.Truncated = true
		}
		if len(children) > remaining {
			list.Truncated = true
			children = children[:remaining]
		}
		remaining -= len(children)
		for _, child := range children {
			if ctx.Err() != nil {
				list.Truncated = true
				break
			}
			if child.Type()&os.ModeSymlink != 0 || (child.IsDir() && ignoredFileDir(child.Name())) {
				continue
			}
			sub := filepath.Join(parent, child.Name())
			full := filepath.Join(root, sub)
			if core.IsPrivateHostPath(full) {
				continue
			}
			item := FileListEntry{RelPath: filepath.ToSlash(sub), Path: full, IsDir: child.IsDir()}
			if item.IsDir {
				queue = append(queue, sub)
			} else {
				info, err := dir.Lstat(sub)
				if err != nil || !info.Mode().IsRegular() {
					continue
				}
				item.Size = info.Size()
			}
			list.Entries = append(list.Entries, item)
		}
	}
	sort.Slice(list.Entries, func(i, j int) bool {
		a, b := list.Entries[i], list.Entries[j]
		if a.IsDir != b.IsDir {
			return a.IsDir
		}
		return a.RelPath < b.RelPath
	})
	// Leave room for the encrypted envelope even with long, escaped paths.
	budget := 2 << 20
	for i, entry := range list.Entries {
		raw, _ := json.Marshal(entry)
		budget -= len(raw) + 1
		if i >= maxFileListEntries || budget < 0 {
			list.Entries = list.Entries[:i]
			list.Truncated = true
			break
		}
	}
	return list, nil
}

func imageMimeForExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	default:
		return ""
	}
}

func isHTMLPreviewExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".html", ".htm", ".svg":
		return true
	default:
		return false
	}
}

func readFileForRemote(ctx context.Context, rawPath, baseCwd string, allowedRoots []string, recentPaths []string) (*FileContentView, error) {
	cleanPath, focusStart, focusEnd := parseFileRef(rawPath)
	resolved, err := resolveReadablePath(ctx, cleanPath, baseCwd, allowedRoots, recentPaths)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, err
	}
	rel := resolved
	if cwd := core.ExpandHome(strings.TrimSpace(baseCwd)); cwd != "" {
		if realCwd, err := filepath.EvalSymlinks(cwd); err == nil && realCwd != "" {
			cwd = realCwd
		}
		if r, err := filepath.Rel(cwd, resolved); err == nil && r != "" && !strings.HasPrefix(r, "..") {
			rel = filepath.ToSlash(r)
		}
	}
	name := filepath.Base(resolved)

	if info.IsDir() {
		dirEntries, err := os.ReadDir(resolved)
		if err != nil {
			return nil, err
		}
		// Sort before calling de.Info() so huge directories don't stat thousands of ignored entries.
		sort.Slice(dirEntries, func(i, j int) bool {
			di, dj := dirEntries[i].IsDir(), dirEntries[j].IsDir()
			if di != dj {
				return di
			}
			return strings.ToLower(dirEntries[i].Name()) < strings.ToLower(dirEntries[j].Name())
		})
		truncated := false
		if len(dirEntries) > maxDirPreviewEntries {
			dirEntries = dirEntries[:maxDirPreviewEntries]
			truncated = true
		}
		entries := make([]FileEntryView, 0, len(dirEntries))
		for _, de := range dirEntries {
			entryPath := filepath.Join(resolved, de.Name())
			if core.IsPrivateHostPath(entryPath) {
				continue
			}
			var sz int64
			if !de.IsDir() {
				if fi, err := de.Info(); err == nil {
					sz = fi.Size()
				}
			}
			entries = append(entries, FileEntryView{
				Name:  de.Name(),
				Path:  entryPath,
				IsDir: de.IsDir(),
				Size:  sz,
			})
		}
		return &FileContentView{
			Path:      resolved,
			RelPath:   rel,
			Name:      name,
			IsDir:     true,
			Entries:   entries,
			Truncated: truncated,
		}, nil
	}

	// Reject non-regular files (FIFOs, sockets, devices) before opening so reads can never block forever.
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("cannot preview non-regular file (%s)", name)
	}

	f, err := os.Open(resolved)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	// Re-check opened descriptor to close any TOCTOU swap to a FIFO/device.
	finfo, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !finfo.Mode().IsRegular() {
		return nil, fmt.Errorf("cannot preview non-regular file (%s)", name)
	}

	downloadOnly := &FileContentView{Path: resolved, RelPath: rel, Name: name, Size: finfo.Size(), DownloadOnly: true}
	if strings.EqualFold(filepath.Ext(name), ".pdf") {
		return downloadOnly, nil
	}
	// Preview common image files inline on mobile using a bounded LimitReader.
	if mime := imageMimeForExt(filepath.Ext(resolved)); mime != "" {
		if finfo.Size() > maxImagePreviewBytes {
			return downloadOnly, nil
		}
		data, err := io.ReadAll(io.LimitReader(f, maxImagePreviewBytes+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxImagePreviewBytes {
			return downloadOnly, nil
		}
		return &FileContentView{
			Path:      resolved,
			RelPath:   rel,
			Name:      name,
			Size:      int64(len(data)),
			MimeType:  mime,
			ImageData: base64.StdEncoding.EncodeToString(data),
		}, nil
	}

	raw, err := io.ReadAll(io.LimitReader(f, maxFileReadBytes+1))
	if err != nil {
		return nil, err
	}
	readTruncated := len(raw) > maxFileReadBytes
	if readTruncated {
		raw = raw[:maxFileReadBytes]
	}

	// Offer the original file instead of rendering binary data as text.
	if len(raw) > 0 && bytes.IndexByte(raw, 0) >= 0 {
		return downloadOnly, nil
	}
	if !utf8.Valid(raw) {
		raw = bytes.ToValidUTF8(raw, []byte(""))
	}

	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	if len(lines) > 1 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	totalLines := len(lines)

	previewBytes := maxFilePreviewBytes
	previewLines := maxFilePreviewLines
	if focusStart == 0 && isHTMLPreviewExt(filepath.Ext(resolved)) {
		previewBytes = maxHTMLPreviewBytes
		previewLines = maxHTMLPreviewLines
	}

	startIdx := 0
	if focusStart > 0 && (totalLines > previewLines || len(raw) > previewBytes) {
		startIdx = max(0, focusStart-1-200)
		if startIdx > totalLines-1 {
			startIdx = max(0, totalLines-previewLines)
		}
	}

	var b strings.Builder
	endIdx := startIdx
	lineClipped := false
	for endIdx < totalLines && (endIdx-startIdx) < previewLines {
		line := lines[endIdx]
		rem := previewBytes - b.Len()
		if endIdx > startIdx {
			rem--
		}
		if rem <= 0 {
			break
		}
		if len(line) > rem {
			if b.Len() > 0 {
				break
			}
			// Even a huge single-line minified file must stay within previewBytes.
			line = capText(line, max(64, rem-len(truncatedMarker)))
			lineClipped = true
		}
		if endIdx > startIdx {
			b.WriteByte('\n')
		}
		b.WriteString(line)
		endIdx++
		if lineClipped {
			break
		}
	}
	truncated := readTruncated || lineClipped || startIdx > 0 || endIdx < totalLines

	return &FileContentView{
		Path:       resolved,
		RelPath:    rel,
		Name:       name,
		Content:    b.String(),
		StartLine:  startIdx + 1,
		FocusStart: focusStart,
		FocusEnd:   focusEnd,
		TotalLines: totalLines,
		Size:       finfo.Size(),
		Truncated:  truncated,
	}, nil
}
