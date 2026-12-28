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
	"github.com/charmbracelet/lipgloss"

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

type sentAttachReadyMsg struct {
	taskID string
	ref    string
	art    core.Artifact
	err    error
}

const sentAttachmentLinkPrefix = "dxh-attach://"

var artifactMarkdownRef = regexp.MustCompile(`\]\((dxh-artifact://[^ )\n]+)\)`)

func (m *Model) listArtifacts() {
	var p artifactPanel
	snap, ok := m.mgr.Snapshot(m.activeTaskID)
	if !ok {
		return
	}
	p.taskID = snap.Task.ID
	seen := map[string]bool{}
	for i := len(snap.Timeline) - 1; i >= 0; i-- {
		for j := len(snap.Timeline[i].Attachments) - 1; j >= 0; j-- {
			ref := snap.Timeline[i].Attachments[j].Ref
			if _, _, ok := core.ParseArtifactLink(ref); ok && !seen[ref] {
				p.refs = append(p.refs, ref)
				seen[ref] = true
			}
		}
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

func sentAttachmentURL(att core.Attachment) string {
	if rest, ok := strings.CutPrefix(att.Ref, core.ArtifactPrefix); ok && rest != "" {
		return sentAttachmentLinkPrefix + rest
	}
	if att.Path != "" {
		return fileURIForAbsPath(att.Path)
	}
	return ""
}

// renderSentAttachmentRows renders clickable OSC 8 attachment chips on the muted user-prompt
// bar so sent images can be hovered and clicked to open right from the conversation timeline.
func renderSentAttachmentRows(atts []core.Attachment, proseWidth int) []string {
	if len(atts) == 0 || proseWidth <= 0 {
		return nil
	}
	type chipSpec struct {
		text string
		url  string
	}
	chips := make([]chipSpec, 0, len(atts))
	for i, att := range atts {
		label := attachmentLabel(att, i)
		if len(atts) == 1 {
			if sz := formatByteSize(att.Size); sz != "" {
				label += " (" + sz + ")"
			}
			label = truncateDisplay(label, max(8, proseWidth-6))
		} else {
			if sz := formatByteSize(att.Size); sz != "" {
				label = truncateDisplay(label, 22) + " (" + sz + ")"
			} else {
				label = truncateDisplay(label, 26)
			}
		}
		chips = append(chips, chipSpec{
			text: "📎 " + label,
			url:  sanitizeOSC8URL(sentAttachmentURL(att)),
		})
	}

	var rows []string
	var row strings.Builder
	rowW := 0
	flush := func() {
		if rowW == 0 {
			return
		}
		pad := proseWidth - rowW
		if pad < 0 {
			pad = 0
		}
		row.WriteString(styleUserPromptMutedBg.Render(strings.Repeat(" ", pad) + " "))
		rows = append(rows, row.String())
		row.Reset()
		rowW = 0
	}
	startRow := func(prefix string) {
		row.WriteString(styleUserPromptMutedBg.Render(" " + prefix))
		rowW = lipgloss.Width(prefix)
	}
	for i, c := range chips {
		cw := lipgloss.Width(c.text)
		if rowW == 0 {
			if i == 0 {
				startRow("▸ ")
			} else {
				startRow("  ")
			}
		} else {
			sep := "  "
			if rowW+len(sep)+cw > proseWidth {
				flush()
				startRow("  ")
			} else {
				row.WriteString(styleUserPromptMutedBg.Render(sep))
				rowW += len(sep)
			}
		}
		styled := styleUserPromptMutedBg.Render(c.text)
		if c.url != "" {
			row.WriteString("\x1b]8;;" + c.url + "\x1b\\" + styled + "\x1b]8;;\x1b\\")
		} else {
			row.WriteString(styled)
		}
		rowW += cw
	}
	flush()
	return rows
}

func (m *Model) openSentAttachment(taskID, linkURL string) tea.Cmd {
	rest, ok := strings.CutPrefix(linkURL, sentAttachmentLinkPrefix)
	if !ok || rest == "" {
		return nil
	}
	ref := core.ArtifactPrefix + rest
	if _, _, ok := core.ParseArtifactLink(ref); !ok {
		m.setErrorToast("Invalid attachment link")
		return nil
	}
	// On the local host, prefer the original full-resolution file if it still exists on disk.
	if !m.onRemoteHost() {
		if snap, ok := m.mgr.Snapshot(taskID); ok {
			for i := len(snap.Timeline) - 1; i >= 0; i-- {
				for j, att := range snap.Timeline[i].Attachments {
					if att.Ref != ref || att.Path == "" {
						continue
					}
					if st, err := os.Stat(att.Path); err == nil && st.Mode().IsRegular() {
						label := attachmentLabel(att, j)
						if cmd := openSSHImageCmd(att.Path, label); cmd != nil {
							return cmd
						}
						return m.openClickedLinkCmd(fileURIForAbsPath(att.Path), snap.Task.Cwd)
					}
				}
			}
		}
	}
	mgr := m.mgr
	return func() tea.Msg {
		art, err := mgr.ReadArtifact(taskID, ref)
		return sentAttachReadyMsg{taskID: taskID, ref: ref, art: art, err: err}
	}
}

func (m *Model) handleSentAttachReady(v sentAttachReadyMsg) tea.Cmd {
	if v.err != nil {
		m.setErrorToast("Could not open image: " + v.err.Error())
		return nil
	}
	if !canOpenImageNatively() {
		p := &artifactPanel{taskID: v.taskID, ref: v.ref}
		p.load(v.art, nil)
		m.artifacts = p
		return nil
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(v.art.Name)), ".")
	if _, format, err := image.DecodeConfig(bytes.NewReader(v.art.Data)); err == nil && format != "" {
		ext = format
	}
	if ext == "" {
		ext = "png"
	}
	_, name, _ := core.ParseArtifactLink(v.ref)
	if name == "" {
		name = v.art.Name
	}
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	if stem == "" {
		stem = "image"
	}
	file, err := os.CreateTemp(os.TempDir(), strings.ReplaceAll(stem, "*", "-")+"-*."+ext)
	if err != nil {
		m.setErrorToast("Could not open image: " + err.Error())
		return nil
	}
	if _, err = file.Write(v.art.Data); err != nil {
		_ = file.Close()
		_ = os.Remove(file.Name())
		m.setErrorToast("Could not open image: " + err.Error())
		return nil
	}
	if err = file.Close(); err != nil {
		_ = os.Remove(file.Name())
		m.setErrorToast("Could not open image: " + err.Error())
		return nil
	}
	return openSavedImage(file.Name(), func(err error) tea.Msg {
		return linkOpenedMsg{label: name, err: err}
	})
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
