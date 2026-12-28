package manager

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/store"
)

const (
	maxRawUserImageBytes = 20 << 20 // cap raw local image read before optional downscaling
	maxUserImageDim      = 1600
)

var imageLink = regexp.MustCompile(`(?i)\]\((?:<([^<>\n]+\.(?:png|jpe?g|gif))>|([^()\s<>]+\.(?:png|jpe?g|gif)))\)`)

func (m *Manager) ReadArtifact(taskID, ref string) (core.Artifact, error) {
	id, name, ok := core.ParseArtifactLink(ref)
	if !ok {
		return core.Artifact{}, errors.New("invalid session attachment")
	}
	return m.store.ReadArtifact(taskID, id, name)
}

func normalizeUserAttachmentKey(raw string) string {
	return discover.StripUserImageBadge(discover.CleanUserPrompt(raw))
}

func sanitizeArtifactName(name, fallbackExt string) string {
	base := filepath.Base(strings.TrimSpace(name))
	if base == "" || base == "." || base == ".." || base == string(filepath.Separator) {
		base = "image" + fallbackExt
	}
	base = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || r == '/' || r == '\\' {
			return -1
		}
		return r
	}, base)
	base = strings.TrimSpace(base)
	if base == "" || base == "." || base == ".." {
		base = "image" + fallbackExt
	}
	if filepath.Ext(base) == "" && fallbackExt != "" {
		base += fallbackExt
	}
	return base
}

func swapFileExt(name, newExt string) string {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if stem == "" {
		stem = "image"
	}
	return stem + newExt
}

func downscaleImageToRGBA(src image.Image, maxDim int) *image.RGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dw, dh := sw, sh
	if maxDim > 0 && (sw > maxDim || sh > maxDim) {
		if sw >= sh {
			dw = maxDim
			dh = max(1, (sh*maxDim+sw/2)/sw)
		} else {
			dh = maxDim
			dw = max(1, (sw*maxDim+sh/2)/sh)
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		sy0 := b.Min.Y + y*sh/dh
		sy1 := b.Min.Y + (y+1)*sh/dh
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		if sy1 > b.Max.Y {
			sy1 = b.Max.Y
		}
		for x := 0; x < dw; x++ {
			sx0 := b.Min.X + x*sw/dw
			sx1 := b.Min.X + (x+1)*sw/dw
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			if sx1 > b.Max.X {
				sx1 = b.Max.X
			}
			var sr, sg, sb, sa uint64
			var count uint64
			for sy := sy0; sy < sy1; sy++ {
				for sx := sx0; sx < sx1; sx++ {
					r, g, bl, a := src.At(sx, sy).RGBA()
					sr += uint64(r)
					sg += uint64(g)
					sb += uint64(bl)
					sa += uint64(a)
					count++
				}
			}
			if count == 0 {
				continue
			}
			// Composite translucent PNGs cleanly onto a white backdrop before JPEG encoding.
			a := sa / count
			invA := 0xffff - a
			r := (sr/count + invA) >> 8
			g := (sg/count + invA) >> 8
			bl := (sb/count + invA) >> 8
			if r > 255 {
				r = 255
			}
			if g > 255 {
				g = 255
			}
			if bl > 255 {
				bl = 255
			}
			dst.SetRGBA(x, y, color.RGBA{R: uint8(r), G: uint8(g), B: uint8(bl), A: 255})
		}
	}
	return dst
}

func prepareUserArtifactBytes(data []byte, fallbackName string) (core.Artifact, error) {
	if len(data) == 0 || len(data) > maxRawUserImageBytes {
		return core.Artifact{}, errors.New("image size out of bounds")
	}
	mime := http.DetectContentType(data)
	switch mime {
	case "image/webp":
		if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
			return core.Artifact{}, errors.New("invalid webp image")
		}
		if len(data) > core.MaxArtifactBytes {
			return core.Artifact{}, errors.New("webp image too large")
		}
		return core.Artifact{
			Name: sanitizeArtifactName(fallbackName, ".webp"),
			MIME: "image/webp",
			Data: data,
		}, nil
	case "image/png", "image/jpeg", "image/gif":
	default:
		return core.Artifact{}, fmt.Errorf("unsupported image type %s", mime)
	}

	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width) > 32_000_000/int64(cfg.Height) {
		return core.Artifact{}, errors.New("invalid image dimensions")
	}
	ext := "." + format
	if format == "jpeg" {
		ext = ".jpg"
	}
	if len(data) <= core.MaxArtifactBytes {
		return core.Artifact{
			Name: sanitizeArtifactName(fallbackName, ext),
			MIME: "image/" + format,
			Data: data,
		}, nil
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return core.Artifact{}, err
	}
	maxDim := maxUserImageDim
	var encoded []byte
	for step := 0; step < 3 && len(encoded) == 0; step++ {
		scaled := downscaleImageToRGBA(img, maxDim)
		for _, q := range []int{84, 72, 60} {
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, scaled, &jpeg.Options{Quality: q}); err != nil {
				return core.Artifact{}, err
			}
			if buf.Len() <= core.MaxArtifactBytes {
				encoded = buf.Bytes()
				break
			}
		}
		maxDim = max(480, maxDim*3/4)
	}
	if len(encoded) == 0 {
		return core.Artifact{}, errors.New("image exceeds artifact limit after compression")
	}
	return core.Artifact{
		Name: swapFileExt(sanitizeArtifactName(fallbackName, ".jpg"), ".jpg"),
		MIME: "image/jpeg",
		Data: encoded,
	}, nil
}

func dxhUserImageDirs() []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	return []string{
		filepath.Join(home, ".dxh", "attachments"),
		filepath.Join(home, ".dxh", "remote-uploads"),
	}
}

func isWithinCanonicalDir(dir, target string) bool {
	if !filepath.IsAbs(dir) {
		return false
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(realDir, target)
	return err == nil && filepath.IsLocal(rel)
}

func readBoundedRegularFile(dir, rel string, limit int64) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > limit {
		return nil, errors.New("not a readable image file")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errors.New("image file too large")
	}
	return data, nil
}

func readDirectUserImageFile(rawPath string) ([]byte, error) {
	p := core.ExpandHome(strings.TrimSpace(rawPath))
	if p == "" {
		return nil, errors.New("empty path")
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return nil, err
	}
	realPath, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	if core.IsPrivateHostPath(realPath) {
		allowed := false
		for _, dir := range dxhUserImageDirs() {
			if isWithinCanonicalDir(dir, realPath) {
				allowed = true
				break
			}
		}
		if !allowed {
			return nil, errors.New("private host path")
		}
	}
	return readBoundedRegularFile(filepath.Dir(realPath), filepath.Base(realPath), maxRawUserImageBytes)
}

func isSafeSessionSegment(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.ContainsAny(id, `/\`) && !strings.Contains(id, "..")
}

func readHydratedUserImageFile(rawPath, cwd, nativeID string) ([]byte, error) {
	p := core.ExpandHome(strings.TrimSpace(rawPath))
	if p == "" {
		return nil, errors.New("empty path")
	}
	if !filepath.IsAbs(p) {
		if !filepath.IsAbs(cwd) {
			return nil, errors.New("relative path without cwd")
		}
		p = filepath.Join(cwd, p)
	}
	realPath, err := filepath.EvalSymlinks(p)
	if err != nil {
		return nil, err
	}
	// First check strictly trusted dxh & agy session upload folders.
	trustedRoots := dxhUserImageDirs()
	if isSafeSessionSegment(nativeID) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			trustedRoots = append(trustedRoots,
				filepath.Join(home, ".gemini", "antigravity-cli", "brain", nativeID, ".user_uploaded"),
				filepath.Join(home, ".gemini", "antigravity", "brain", nativeID, ".user_uploaded"),
			)
		}
	}
	for _, dir := range trustedRoots {
		realDir, err := filepath.EvalSymlinks(dir)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(realDir, realPath)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		return readBoundedRegularFile(realDir, rel, maxRawUserImageBytes)
	}
	if core.IsPrivateHostPath(realPath) {
		return nil, errors.New("private host path")
	}
	// Fall back to the session's project folder or user-private scratch dirs.
	roots := []string{cwd}
	for _, base := range []string{os.TempDir(), "/tmp"} {
		base, err = filepath.EvalSymlinks(base)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(base, realPath)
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
		realDir, err := filepath.EvalSymlinks(dir)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(realDir, realPath)
		if err != nil || !filepath.IsLocal(rel) || strings.HasPrefix(rel, ".") || strings.Contains(rel, "/.") {
			continue
		}
		return readBoundedRegularFile(realDir, rel, maxRawUserImageBytes)
	}
	return nil, errors.New("outside allowed image folders")
}

// captureUserAttachments imports user-attached images into session_artifacts so sent images
// stay viewable in the PWA and TUI across devices, restarts, and source-file cleanup.
func (m *Manager) captureUserAttachments(taskID string, atts []core.Attachment) []core.Attachment {
	if len(atts) == 0 {
		return nil
	}
	out := make([]core.Attachment, len(atts))
	copy(out, atts)
	if m.store == nil || taskID == "" {
		return out
	}
	for i := range out {
		if out[i].Ref != "" {
			if _, _, ok := core.ParseArtifactLink(out[i].Ref); ok {
				continue
			}
		}
		if strings.TrimSpace(out[i].Path) == "" {
			continue
		}
		data, err := readDirectUserImageFile(out[i].Path)
		if err != nil {
			continue
		}
		fallbackName := out[i].Name
		if fallbackName == "" {
			fallbackName = filepath.Base(out[i].Path)
		}
		art, err := prepareUserArtifactBytes(data, fallbackName)
		if err != nil {
			continue
		}
		id := fmt.Sprintf("%x", sha256.Sum256(art.Data))
		if err := m.store.SaveArtifact(taskID, id, art); err != nil {
			continue
		}
		out[i].Ref = core.ArtifactLink(id, art.Name)
		out[i].Name = art.Name
		out[i].MimeType = art.MIME
		out[i].Size = int64(len(art.Data))
	}
	return out
}

func (m *Manager) rememberUserAttachments(taskID, promptText string, atts []core.Attachment, at time.Time) {
	if m.store == nil || taskID == "" || len(atts) == 0 {
		return
	}
	hasRef := false
	for _, a := range atts {
		if a.Ref != "" {
			hasRef = true
			break
		}
	}
	if !hasRef {
		return
	}
	_ = m.store.RememberUserAttachments(taskID, normalizeUserAttachmentKey(promptText), atts, at)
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
	m.hydrateArtifactLinksForSession(taskID, cwd, "", hist)
}

func (m *Manager) hydrateArtifactLinksForSession(taskID, cwd, nativeID string, hist []discover.HistoryMessage) {
	storedByKey := make(map[string][]store.StoredUserAttachments)
	usedByKey := make(map[string][]bool)
	loadStored := func(key string) ([]store.StoredUserAttachments, []bool) {
		if recs, ok := storedByKey[key]; ok {
			return recs, usedByKey[key]
		}
		var recs []store.StoredUserAttachments
		if m.store != nil {
			recs, _ = m.store.ListUserAttachments(taskID, key)
		}
		used := make([]bool, len(recs))
		storedByKey[key] = recs
		usedByKey[key] = used
		return recs, used
	}

	for i := range hist {
		h := &hist[i]
		switch h.Role {
		case "assistant":
			if !imageLink.MatchString(h.Text) {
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

		case "user":
			key := normalizeUserAttachmentKey(h.Text)
			hasNativeImgSignal := len(h.Images) > 0 || strings.HasPrefix(strings.TrimSpace(h.Text), "▸ 📎 ")
			recs, used := loadStored(key)
			bestIdx := -1
			bestDelta := time.Duration(1<<63 - 1)
			maxDelta := 45 * time.Second
			if hasNativeImgSignal {
				maxDelta = 5 * time.Minute
			}
			for j, rec := range recs {
				if used[j] {
					continue
				}
				if h.Timestamp.IsZero() {
					if hasNativeImgSignal {
						bestIdx = j
						break
					}
					continue
				}
				delta := h.Timestamp.Sub(rec.CreatedAt).Abs()
				if delta <= maxDelta && delta < bestDelta {
					bestDelta = delta
					bestIdx = j
				}
			}
			if bestIdx >= 0 {
				used[bestIdx] = true
				h.Attachments = append([]core.Attachment(nil), recs[bestIdx].Attachments...)
				h.Images = nil
				continue
			}
			if len(h.Images) == 0 || m.store == nil {
				continue
			}
			var captured []core.Attachment
			for _, img := range h.Images {
				var data []byte
				var err error
				if len(img.Data) > 0 {
					data = img.Data
				} else if img.Path != "" {
					data, err = readHydratedUserImageFile(img.Path, cwd, nativeID)
				}
				if err != nil || len(data) == 0 {
					continue
				}
				art, err := prepareUserArtifactBytes(data, img.Name)
				if err != nil {
					continue
				}
				id := fmt.Sprintf("%x", sha256.Sum256(art.Data))
				if err := m.store.SaveArtifact(taskID, id, art); err != nil {
					continue
				}
				captured = append(captured, core.Attachment{
					Path:     img.Path,
					Name:     art.Name,
					MimeType: art.MIME,
					Size:     int64(len(art.Data)),
					Ref:      core.ArtifactLink(id, art.Name),
				})
			}
			if len(captured) > 0 {
				h.Attachments = captured
			}
			h.Images = nil
		}
	}
}
