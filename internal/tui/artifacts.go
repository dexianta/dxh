package tui

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
)

type artifactPanel struct {
	zoom, panX, panY    int
	taskID, ref, status string
	refs                []string
	cursor              int
	art                 *core.Artifact
	img                 image.Image
	preview             string
	width, height       int
}

type artifactOpenDone struct {
	panel *artifactPanel
	err   error
}

type artifactResult struct {
	panel *artifactPanel
	art   core.Artifact
	err   error
}

var artifactMarkdownRef = regexp.MustCompile(`\]\((dxh-artifact://[^ )\n]+)\)`)

func (m *Model) listArtifacts() {
	var p artifactPanel
	snap := m.peerViewTask
	if m.mode != modePeerView {
		s, ok := m.mgr.Snapshot(m.activeTaskID)
		if !ok {
			return
		}
		snap = &s
	}
	if snap == nil {
		return
	}
	p.taskID = snap.Task.ID
	seen := map[string]bool{}
	for i := len(snap.Timeline) - 1; i >= 0; i-- {
		for _, link := range artifactMarkdownRef.FindAllStringSubmatch(snap.Timeline[i].Text, -1) {
			ref := link[1]
			if _, _, ok := core.ParseArtifactLink(ref); ok && !seen[ref] {
				p.refs = append(p.refs, ref)
				seen[ref] = true
			}
		}
	}
	if len(p.refs) == 0 {
		m.setToast("No image attachments in the loaded conversation")
		return
	}
	m.artifacts = &p
}

func (m *Model) openArtifact(id, ref string) tea.Cmd {
	if _, _, ok := core.ParseArtifactLink(ref); !ok {
		m.setErrorToast("Invalid attachment link")
		return nil
	}
	p := &artifactPanel{taskID: id, ref: ref, status: "Loading image…"}
	if prev := m.artifacts; prev != nil && prev.ref == "" {
		p.refs = prev.refs
		p.cursor = prev.cursor
	}
	m.artifacts = p
	if m.mode == modePeerView {
		return m.readPeerArtifactCmd(id, ref)
	}
	mgr := m.mgr
	return func() tea.Msg { a, err := mgr.ReadArtifact(id, ref); return artifactResult{p, a, err} }
}

func (p *artifactPanel) load(a core.Artifact, err error) {
	if err == nil {
		if len(a.Data) > core.MaxArtifactBytes {
			err = errors.New("image too large")
		} else {
			cfg, _, e := image.DecodeConfig(bytes.NewReader(a.Data))
			if e != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width) > 16_000_000/int64(cfg.Height) {
				err = errors.New("invalid image dimensions")
			} else {
				p.img, _, err = image.Decode(bytes.NewReader(a.Data))
			}
		}
	}
	if err != nil {
		p.status = "Could not open image: " + err.Error()
		return
	}
	p.art = &a
	p.status = ""
}

// The preview uses terminal cells so it survives SSH and multiplexers. The
// underlying bytes are retained for opening or saving at the original resolution.
func (p *artifactPanel) view(w, h int) string {
	if p.ref == "" {
		lines := []string{styleBold.Render("Session images"), ""}
		rows := max(1, h-4)
		start := max(0, p.cursor-rows+1)
		for i := start; i < min(start+rows, len(p.refs)); i++ {
			_, name, _ := core.ParseArtifactLink(p.refs[i])
			if i == p.cursor {
				name = "› " + styleSelectName.Render(name)
			} else {
				name = "  " + name
			}
			lines = append(lines, name)
		}
		return strings.Join(append(lines, "", "↑↓ Select · Enter Open · Esc Back"), "\n")
	}
	_, name, _ := core.ParseArtifactLink(p.ref)
	if p.img == nil {
		return name + "\n\n" + p.status + "\n\nEsc Back"
	}
	bounds := p.img.Bounds()
	if w != p.width || h != p.height || p.preview == "" {
		scale := math.Min(float64(max(1, w))/float64(bounds.Dx()), float64(max(1, h-4)*2)/float64(bounds.Dy()))
		scale *= math.Exp2(float64(p.zoom))
		fullWidth := max(1, int(float64(bounds.Dx())*scale))
		fullHeight := max(1, int(float64(bounds.Dy())*scale/2))
		cols, rows := min(fullWidth, max(1, w)), min(fullHeight, max(1, h-4))
		p.panX = min(max(0, p.panX), fullWidth-cols)
		p.panY = min(max(0, p.panY), fullHeight-rows)
		var out strings.Builder
		for y := 0; y < rows; y++ {
			for x := 0; x < cols; x++ {
				sx := bounds.Min.X + (x+p.panX)*bounds.Dx()/fullWidth
				sy := bounds.Min.Y + 2*(y+p.panY)*bounds.Dy()/(fullHeight*2)
				sy2 := bounds.Min.Y + (2*(y+p.panY)+1)*bounds.Dy()/(fullHeight*2)
				r, g, b, _ := p.img.At(sx, sy).RGBA()
				r2, g2, b2, _ := p.img.At(sx, sy2).RGBA()
				fmt.Fprintf(&out, "\x1b[38;2;%d;%d;%d;48;2;%d;%d;%dm▀", r>>8, g>>8, b>>8, r2>>8, g2>>8, b2>>8)
			}
			out.WriteString("\x1b[0m\n")
		}
		p.preview = out.String()
		p.width = w
		p.height = h
	}
	return fmt.Sprintf("%s · %d × %d\n%s%s\n+/− Zoom · Arrows Pan · O Open · S Save · Esc Back", name, bounds.Dx(), bounds.Dy(), p.preview, p.status)
}

func (m *Model) artifactKey(key string) tea.Cmd {
	p := m.artifacts
	if p.img != nil {
		switch key {
		case "+", "=":
			p.zoom = min(6, p.zoom+1)
		case "-":
			p.zoom = max(0, p.zoom-1)
			p.panX /= 2
			p.panY /= 2
		case "left":
			p.panX -= max(1, m.width/4)
		case "right":
			p.panX += max(1, m.width/4)
		case "up":
			p.panY -= max(1, m.height/4)
		case "down":
			p.panY += max(1, m.height/4)
		}
		p.preview = ""
	}
	switch key {
	case "esc", "ctrl+c":
		if p.ref != "" && len(p.refs) > 0 && key == "esc" {
			m.artifacts = &artifactPanel{taskID: p.taskID, refs: p.refs, cursor: p.cursor}
		} else {
			m.artifacts = nil
		}
	case "up":
		if p.ref == "" {
			p.cursor = max(0, p.cursor-1)
		}
	case "down":
		if p.ref == "" {
			p.cursor = min(len(p.refs)-1, p.cursor+1)
		}
	case "enter":
		if p.ref == "" && len(p.refs) > 0 {
			return m.openArtifact(p.taskID, p.refs[p.cursor])
		}
	case "o", "s":
		if p.art == nil {
			return nil
		}
		dir := os.TempDir()
		if key == "s" {
			home, err := os.UserHomeDir()
			if err != nil {
				p.status = err.Error()
				return nil
			}
			dir = filepath.Join(home, "Downloads")
			if err = os.MkdirAll(dir, 0700); err != nil {
				p.status = err.Error()
				return nil
			}
		}
		// Choose the extension from the decoded bytes, independent of the host's filename.
		_, format, _ := image.DecodeConfig(bytes.NewReader(p.art.Data))
		_, name, _ := core.ParseArtifactLink(p.ref)
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		file, err := os.CreateTemp(dir, strings.ReplaceAll(stem, "*", "-")+"-*."+format)
		if err == nil {
			_, err = file.Write(p.art.Data)
			closeErr := file.Close()
			if err == nil {
				err = closeErr
			}
			if err != nil {
				os.Remove(file.Name())
			}
		}
		if err == nil && key == "o" {
			return openSavedImage(file.Name(), func(err error) tea.Msg { return artifactOpenDone{p, err} })
		}
		if err != nil {
			p.status = err.Error()
		} else {
			p.status = "Saved " + file.Name()
		}
	}
	return nil
}
