package remote

import (
	"bytes"
	"encoding/base64"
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
	"unicode/utf8"

	"github.com/dexianta/dxh/internal/manager"
)

const (
	maxFileReadBytes     = 2 << 20    // cap raw bytes read from disk for text preview
	maxFilePreviewBytes  = 180 << 10  // cap text payload sent to mobile
	maxFilePreviewLines  = 1500       // cap rendered lines in mobile viewer
	maxImagePreviewBytes = 1500 << 10 // ~1.5MB raw -> ~2MB base64, well below maxHostSendBytes
	maxDirPreviewEntries = 200
	maxWalkSearchEntries = 3000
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
	if strings.HasPrefix(strings.ToLower(s), "file://") {
		if u, err := url.Parse(s); err == nil && u.Path != "" {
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
	if dec, err := url.PathUnescape(s); err == nil && dec != "" {
		s = dec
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

func resolveReadablePath(cleanPath, taskCwd string, recentPaths []string) (string, error) {
	if cleanPath == "" {
		return "", fmt.Errorf("file path is required")
	}
	p := expandHomePath(cleanPath)
	if filepath.IsAbs(p) {
		p = filepath.Clean(p)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
		return "", fmt.Errorf("file not found: %s", cleanPath)
	}

	taskCwd = expandHomePath(strings.TrimSpace(taskCwd))
	if taskCwd != "" {
		cand := filepath.Clean(filepath.Join(taskCwd, p))
		if _, err := os.Stat(cand); err == nil {
			return cand, nil
		}
	}

	// Match against paths recently referenced in the active task (helps bare basenames like "agent.go").
	normSuffix := "/" + filepath.ToSlash(filepath.Clean(p))
	for _, hint := range recentPaths {
		hp := expandHomePath(hint)
		if !filepath.IsAbs(hp) && taskCwd != "" {
			hp = filepath.Join(taskCwd, hp)
		}
		hp = filepath.Clean(hp)
		slash := filepath.ToSlash(hp)
		if slash == filepath.ToSlash(p) || strings.HasSuffix(slash, normSuffix) {
			if _, err := os.Stat(hp); err == nil {
				return hp, nil
			}
		}
	}

	// Fast bounded search inside the active project folder as a fallback.
	if taskCwd != "" {
		var found string
		visited := 0
		_ = filepath.WalkDir(taskCwd, func(cur string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			visited++
			if visited > maxWalkSearchEntries {
				return fs.SkipAll
			}
			if d.IsDir() {
				switch d.Name() {
				case ".git", "node_modules", ".next", "dist", "build", "vendor", ".venv", "__pycache__", ".cache", "target":
					if cur != taskCwd {
						return filepath.SkipDir
					}
				}
				return nil
			}
			slash := filepath.ToSlash(cur)
			if strings.HasSuffix(slash, normSuffix) {
				found = cur
				return fs.SkipAll
			}
			return nil
		})
		if found != "" {
			return found, nil
		}
	}
	return "", fmt.Errorf("file not found: %s", cleanPath)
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

func readFileForRemote(rawPath, taskCwd string, recentPaths []string) (*FileContentView, error) {
	cleanPath, focusStart, focusEnd := parseFileRef(rawPath)
	resolved, err := resolveReadablePath(cleanPath, taskCwd, recentPaths)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, err
	}
	rel := resolved
	if cwd := expandHomePath(strings.TrimSpace(taskCwd)); cwd != "" {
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
		entries := make([]FileEntryView, 0, min(len(dirEntries), maxDirPreviewEntries))
		for _, de := range dirEntries {
			var sz int64
			if fi, err := de.Info(); err == nil {
				sz = fi.Size()
			}
			entries = append(entries, FileEntryView{
				Name:  de.Name(),
				Path:  filepath.Join(resolved, de.Name()),
				IsDir: de.IsDir(),
				Size:  sz,
			})
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].IsDir != entries[j].IsDir {
				return entries[i].IsDir
			}
			return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
		})
		truncated := false
		if len(entries) > maxDirPreviewEntries {
			entries = entries[:maxDirPreviewEntries]
			truncated = true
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

	// Preview common image files inline on mobile.
	if mime := imageMimeForExt(filepath.Ext(resolved)); mime != "" {
		if info.Size() > maxImagePreviewBytes {
			return nil, fmt.Errorf("image is too large to preview (%d KB)", info.Size()/1024)
		}
		data, err := os.ReadFile(resolved)
		if err != nil {
			return nil, err
		}
		return &FileContentView{
			Path:      resolved,
			RelPath:   rel,
			Name:      name,
			Size:      info.Size(),
			MimeType:  mime,
			ImageData: base64.StdEncoding.EncodeToString(data),
		}, nil
	}

	f, err := os.Open(resolved)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	raw, err := io.ReadAll(io.LimitReader(f, maxFileReadBytes+1))
	if err != nil {
		return nil, err
	}
	readTruncated := len(raw) > maxFileReadBytes
	if readTruncated {
		raw = raw[:maxFileReadBytes]
	}

	// Reject binary files cleanly.
	sampleLen := min(len(raw), 8192)
	if sampleLen > 0 && bytes.IndexByte(raw[:sampleLen], 0) >= 0 {
		return nil, fmt.Errorf("binary file (%s) cannot be previewed as text", name)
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

	startIdx := 0
	if focusStart > 0 && totalLines > maxFilePreviewLines {
		startIdx = max(0, focusStart-1-200)
		if startIdx > totalLines-1 {
			startIdx = max(0, totalLines-maxFilePreviewLines)
		}
	}

	var b strings.Builder
	endIdx := startIdx
	for endIdx < totalLines && (endIdx-startIdx) < maxFilePreviewLines {
		line := lines[endIdx]
		addBytes := len(line) + 1
		if b.Len() > 0 && b.Len()+addBytes > maxFilePreviewBytes {
			break
		}
		if endIdx > startIdx {
			b.WriteByte('\n')
		}
		b.WriteString(line)
		endIdx++
	}
	truncated := readTruncated || startIdx > 0 || endIdx < totalLines

	return &FileContentView{
		Path:       resolved,
		RelPath:    rel,
		Name:       name,
		Content:    b.String(),
		StartLine:  startIdx + 1,
		FocusStart: focusStart,
		FocusEnd:   focusEnd,
		TotalLines: totalLines,
		Size:       info.Size(),
		Truncated:  truncated,
	}, nil
}
