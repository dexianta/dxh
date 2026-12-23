package manager

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

var imageLink = regexp.MustCompile(`(?i)\]\((?:<([^<>\n]+\.(?:png|jpe?g|gif))>|([^()\s<>]+\.(?:png|jpe?g|gif)))\)`)

func (m *Manager) ReadArtifact(taskID, ref string) (core.Artifact, error) {
	id, name, ok := core.ParseArtifactLink(ref)
	if !ok {
		return core.Artifact{}, errors.New("invalid session attachment")
	}
	return m.store.ReadArtifact(taskID, id, name)
}

// Only the session owner's assistant output can import a file. Remote requests can
// retrieve an existing attachment by ID, but cannot nominate a path to import.
func (m *Manager) captureArtifacts(taskID, cwd, text string, at time.Time) string {
	matches := imageLink.FindAllStringSubmatchIndex(text, 16)
	if len(matches) == 0 {
		return text
	}
	var out strings.Builder
	last := 0
	for _, match := range matches {
		lo, hi := match[2], match[3]
		if lo < 0 {
			lo, hi = match[4], match[5]
		}
		ref := text[lo:hi]
		if strings.HasPrefix(ref, core.ArtifactPrefix) {
			continue
		}
		a, err := readArtifactSource(cwd, ref)
		if err != nil {
			continue
		}
		id := fmt.Sprintf("%x", sha256.Sum256(a.Data))
		if err := m.store.SaveArtifact(taskID, id, a); err != nil {
			continue
		}
		out.WriteString(text[last:match[0]])
		out.WriteString("](" + core.ArtifactLink(id, a.Name) + ")")
		last = match[1]
	}
	if last == 0 {
		return text
	}
	out.WriteString(text[last:])
	linked := out.String()
	if err := m.store.RememberArtifactMessage(taskID, text, linked, at); err != nil {
		return text
	}
	return linked
}

func readArtifactSource(cwd, raw string) (core.Artifact, error) {
	var a core.Artifact
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "" && u.Scheme != "file") || u.Host != "" || u.RawQuery != "" || u.Fragment != "" {
		return a, errors.New("not a local image")
	}
	p := u.Path
	if !filepath.IsAbs(p) {
		if !filepath.IsAbs(cwd) {
			return a, errors.New("missing project folder")
		}
		p = filepath.Join(cwd, p)
	}
	p, err = filepath.EvalSymlinks(p)
	if err != nil {
		return a, err
	}
	if core.IsPrivateHostPath(p) {
		return a, errors.New("private host path")
	}
	// A shared temp directory is not an allowed root. A user's private scratch
	// directory immediately beneath it (such as one made by mktemp -d) can be.
	roots := []string{cwd}
	for _, base := range []string{os.TempDir(), "/tmp"} {
		base, err = filepath.EvalSymlinks(base)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(base, p)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		private := base
		if !privateScratchDir(base) {
			segment, _, ok := strings.Cut(rel, string(os.PathSeparator))
			if !ok || strings.HasPrefix(segment, ".") {
				continue
			}
			private = filepath.Join(base, segment)
		}
		if privateScratchDir(private) {
			roots = append(roots, private)
		}
	}
	for _, dir := range roots {
		if !filepath.IsAbs(dir) {
			continue
		}
		dir, err = filepath.EvalSymlinks(dir)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil || !filepath.IsLocal(rel) || strings.HasPrefix(rel, ".") || strings.Contains(rel, "/.") {
			continue
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			return a, err
		}
		defer root.Close()
		f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return a, err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() || st.Size() > core.MaxArtifactBytes {
			return a, errors.New("not a previewable image")
		}
		data, err := io.ReadAll(io.LimitReader(f, core.MaxArtifactBytes+1))
		if err != nil || len(data) > core.MaxArtifactBytes {
			return a, errors.New("image too large")
		}
		config, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || config.Width <= 0 || config.Height <= 0 || int64(config.Width) > 16_000_000/int64(config.Height) {
			return a, errors.New("invalid image dimensions")
		}
		return core.Artifact{Name: filepath.Base(p), MIME: "image/" + format, Data: data}, nil
	}
	return a, errors.New("outside session folders")
}

func privateScratchDir(dir string) bool {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return false
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	return ok && int(sys.Uid) == os.Getuid()
}

func (m *Manager) hydrateArtifactLinks(taskID, cwd string, hist []discover.HistoryMessage) {
	for i := range hist {
		h := &hist[i]
		if h.Role != "assistant" || !imageLink.MatchString(h.Text) {
			continue
		}
		linked, recordedAt, known := m.store.ArtifactMessage(taskID, h.Text, h.Timestamp)
		if known && (h.Timestamp.IsZero() || h.Timestamp.Sub(recordedAt).Abs() < 2*time.Second) {
			h.Text = linked
			continue
		}
		// A later assistant can reuse the same words and filename for a different image.
		captured := m.captureArtifacts(taskID, cwd, h.Text, h.Timestamp)
		if known && captured == h.Text {
			h.Text = linked
		} else {
			h.Text = captured
		}
	}
}
