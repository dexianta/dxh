package tui

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

const clipboardReadTimeout = 5 * time.Second

func imageMimeForExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	default:
		return ""
	}
}

func isImageExt(path string) bool {
	return imageMimeForExt(filepath.Ext(path)) != ""
}

// cleanImageDisplayName returns a concise human label for an image path, omitting
// noisy auto-generated terminal paste UUIDs like "pasted-image-20261201-...png".
func cleanImageDisplayName(p string) string {
	base := filepath.Base(p)
	low := strings.ToLower(base)
	if strings.HasPrefix(low, "pasted-image-") || strings.HasPrefix(low, "clip-") || strings.HasPrefix(low, "screenshot ") {
		return ""
	}
	if len([]rune(base)) > 26 {
		ext := filepath.Ext(base)
		stem := strings.TrimSuffix(base, ext)
		r := []rune(stem)
		if len(r) > 18 {
			base = string(r[:18]) + "…" + ext
		}
	}
	return base
}

func formatByteSize(n int64) string {
	switch {
	case n >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%d KB", max(1, int(n/1024)))
	case n > 0:
		return fmt.Sprintf("%d B", n)
	default:
		return ""
	}
}

// attachmentsDir returns ~/.dxh/attachments (creating it if needed).
func attachmentsDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return os.TempDir()
	}
	dir := filepath.Join(home, ".dxh", "attachments")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

// persistTempImage copies ephemeral temp-dir images (like /var/folders/.../pasted-image-*.png)
// into ~/.dxh/attachments so they stay valid across queued turns and adapter retries.
func persistTempImage(srcPath string) string {
	clean := filepath.Clean(srcPath)
	isTemp := strings.HasPrefix(clean, "/var/folders/") ||
		strings.HasPrefix(clean, "/private/var/folders/") ||
		strings.HasPrefix(clean, "/tmp/") ||
		strings.HasPrefix(clean, "/private/tmp/")
	if !isTemp {
		return clean
	}
	ext := strings.ToLower(filepath.Ext(clean))
	if ext == "" {
		ext = ".png"
	}
	dst := filepath.Join(attachmentsDir(), fmt.Sprintf("pasted-%d%s", time.Now().UnixNano(), ext))
	in, err := os.Open(clean)
	if err != nil {
		return clean
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return clean
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(dst)
		return clean
	}
	return dst
}

// normalizeCandidatePath unquotes, unescapes shell backslashes, handles file:// URIs and ~/ paths.
func normalizeCandidatePath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if len(s) >= 2 && ((s[0] == '\'' && s[len(s)-1] == '\'') || (s[0] == '"' && s[len(s)-1] == '"')) {
		s = s[1 : len(s)-1]
	}
	if strings.HasPrefix(s, "file://") {
		if u, err := url.Parse(s); err == nil && u.Path != "" {
			s = u.Path
		}
	}
	// Unescape macOS Finder drag-and-drop backslash escapes (e.g. "\ ", "\(", "\)").
	if strings.ContainsRune(s, '\\') {
		var b strings.Builder
		for i := 0; i < len(s); i++ {
			if s[i] == '\\' && i+1 < len(s) {
				i++
				b.WriteByte(s[i])
			} else {
				b.WriteByte(s[i])
			}
		}
		s = b.String()
	}
	if strings.HasPrefix(s, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			s = filepath.Join(home, s[2:])
		}
	}
	return s
}

// splitShellTokens splits one or more pasted file paths while respecting quotes and backslash escapes.
func splitShellTokens(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	escaped := false
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range s {
		if escaped {
			cur.WriteRune('\\')
			cur.WriteRune(r)
			escaped = false
			continue
		}
		if quote != 0 {
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
			continue
		}
		switch r {
		case '\\':
			escaped = true
		case '\'', '"':
			quote = r
		case ' ', '\t', '\n', '\r':
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	if escaped {
		cur.WriteRune('\\')
	}
	flush()
	return out
}

// makeAttachment validates a candidate local image path and returns a ready Attachment.
func makeAttachment(rawToken string) (core.Attachment, bool) {
	p := normalizeCandidatePath(rawToken)
	if p == "" || !filepath.IsAbs(p) || !isImageExt(p) {
		return core.Attachment{}, false
	}
	st, err := os.Stat(p)
	if err != nil || st.IsDir() || st.Size() == 0 {
		return core.Attachment{}, false
	}
	mime := imageMimeForExt(filepath.Ext(p))
	name := cleanImageDisplayName(p)
	stored := persistTempImage(p)
	return core.Attachment{
		Path:     stored,
		MimeType: mime,
		Name:     name,
		Size:     st.Size(),
	}, true
}

// extractPastedImageAttachments checks if raw pasted text consists solely of one or more
// existing local image file paths (from terminal image paste or Finder drag-and-drop).
func extractPastedImageAttachments(raw string) ([]core.Attachment, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, false
	}
	// Fast-path: single path that may contain unescaped spaces (e.g. pasted verbatim).
	if att, ok := makeAttachment(trimmed); ok {
		return []core.Attachment{att}, true
	}
	tokens := splitShellTokens(trimmed)
	if len(tokens) == 0 {
		return nil, false
	}
	atts := make([]core.Attachment, 0, len(tokens))
	for _, tok := range tokens {
		att, ok := makeAttachment(tok)
		if !ok {
			return nil, false
		}
		atts = append(atts, att)
	}
	return atts, len(atts) > 0
}

// extractTrailingImagePath checks if the last whitespace-delimited token (or entire buffer)
// in inputRunes is a complete, existing local image path — catches terminals/tmux that emit
// pasted paths character-by-character without bracketed paste markers.
func extractTrailingImagePath(runes []rune) (remaining []rune, att core.Attachment, ok bool) {
	s := string(runes)
	trimmedRight := strings.TrimRight(s, " \t")
	if trimmedRight == "" {
		return runes, core.Attachment{}, false
	}
	// Quick extension pre-check before touching the filesystem.
	low := strings.ToLower(strings.TrimRight(trimmedRight, `'"`))
	if !strings.HasSuffix(low, ".png") && !strings.HasSuffix(low, ".jpg") &&
		!strings.HasSuffix(low, ".jpeg") && !strings.HasSuffix(low, ".webp") &&
		!strings.HasSuffix(low, ".gif") {
		return runes, core.Attachment{}, false
	}

	// Case 1: entire input is a single image path.
	if a, found := makeAttachment(trimmedRight); found {
		return nil, a, true
	}

	// Case 2: trailing path token after existing prompt text (e.g. "look at /var/folders/...png").
	// Scan backwards for an unescaped space separating earlier text from the path start.
	for i := len(trimmedRight) - 1; i >= 0; i-- {
		if trimmedRight[i] == ' ' && (i == 0 || trimmedRight[i-1] != '\\') {
			cand := trimmedRight[i+1:]
			if strings.HasPrefix(cand, "/") || strings.HasPrefix(cand, "~/") ||
				strings.HasPrefix(cand, "file://") || strings.HasPrefix(cand, "'/") || strings.HasPrefix(cand, `"/`) {
				if a, found := makeAttachment(cand); found {
					prefix := strings.TrimRight(trimmedRight[:i], " ")
					if prefix != "" {
						prefix += " "
					}
					return []rune(prefix), a, true
				}
			}
		}
	}
	return runes, core.Attachment{}, false
}

// readClipboardImageOrText reads an image (if present) or text from the macOS clipboard.
// Triggered via Ctrl+V / Alt+V in the composer.
func readClipboardImageOrText() (att *core.Attachment, text string, err error) {
	if runtime.GOOS != "darwin" {
		return nil, "", fmt.Errorf("clipboard image paste currently supported on macOS")
	}

	dst := filepath.Join(attachmentsDir(), fmt.Sprintf("clip-%d.png", time.Now().UnixNano()))

	ctx, cancel := context.WithTimeout(context.Background(), clipboardReadTimeout)
	defer cancel()

	// 1. Fast path: pngpaste if installed.
	if bin, lookErr := exec.LookPath("pngpaste"); lookErr == nil {
		if err := exec.CommandContext(ctx, bin, dst).Run(); err == nil {
			if st, statErr := os.Stat(dst); statErr == nil && st.Size() > 0 {
				return &core.Attachment{
					Path:     dst,
					MimeType: "image/png",
					Size:     st.Size(),
				}, "", nil
			}
			_ = os.Remove(dst)
		}
	}

	// 2. Built-in macOS osascript: extract PNG or TIFF clipboard image directly (zero deps).
	script := fmt.Sprintf(`
set outPath to POSIX file %q
try
	set imgData to the clipboard as «class PNGf»
	set f to open for access outPath with write permission
	set eof f to 0
	write imgData to f
	close access f
	return "png"
on error
	try
		set tiffPath to POSIX file %q
		set imgData to the clipboard as TIFF picture
		set f to open for access tiffPath with write permission
		set eof f to 0
		write imgData to f
		close access f
		return "tiff"
	on error
		return "none"
	end try
end try
`, dst, dst+".tiff")

	if out, runErr := exec.CommandContext(ctx, "osascript", "-e", script).Output(); runErr == nil {
		kind := strings.TrimSpace(string(out))
		if kind == "tiff" {
			tiffPath := dst + ".tiff"
			_ = exec.CommandContext(ctx, "sips", "-s", "format", "png", tiffPath, "--out", dst).Run()
			_ = os.Remove(tiffPath)
		}
		if kind == "png" || kind == "tiff" {
			if st, statErr := os.Stat(dst); statErr == nil && st.Size() > 0 {
				return &core.Attachment{
					Path:     dst,
					MimeType: "image/png",
					Size:     st.Size(),
				}, "", nil
			}
			_ = os.Remove(dst)
		}
	}

	// 3. Fallback: plain text from pbpaste (which itself might be an image path!).
	if out, pbErr := exec.CommandContext(ctx, "pbpaste").Output(); pbErr == nil {
		txt := string(out)
		if atts, ok := extractPastedImageAttachments(txt); ok && len(atts) > 0 {
			a := atts[0]
			return &a, "", nil
		}
		if strings.TrimSpace(txt) != "" {
			return nil, txt, nil
		}
	}
	return nil, "", fmt.Errorf("clipboard is empty")
}
