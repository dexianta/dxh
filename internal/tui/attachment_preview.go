package tui

import (
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
)

type attachChipHit struct {
	idx   int
	x0    int
	x1    int
	remX0 int
	remX1 int
}

type attachmentPreviewState struct {
	// Cached decoded dimensions keyed by path (cheap header-only DecodeConfig).
	dimCache map[string]string

	// Screen hitboxes populated during renderChatMainPane.
	lineY int // Y row of the ▸ 📎 attachment line (-1 when absent)
	chips []attachChipHit
}

func (m *Model) resetAttachPreviewHitboxes() {
	m.attachPreview.lineY = -1
	m.attachPreview.chips = nil
}

func (m *Model) clearAttachPreview() {
	m.resetAttachPreviewHitboxes()
}

func (m *Model) attachmentDims(path string) string {
	if path == "" {
		return ""
	}
	if m.attachPreview.dimCache == nil {
		m.attachPreview.dimCache = make(map[string]string)
	}
	if v, ok := m.attachPreview.dimCache[path]; ok {
		return v
	}
	f, err := os.Open(path)
	if err != nil {
		m.attachPreview.dimCache[path] = ""
		return ""
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		m.attachPreview.dimCache[path] = ""
		return ""
	}
	v := fmt.Sprintf("%d×%d", cfg.Width, cfg.Height)
	m.attachPreview.dimCache[path] = v
	return v
}

func attachmentLabel(att core.Attachment, idx int) string {
	if name := strings.TrimSpace(att.Name); name != "" {
		return name
	}
	if base := cleanImageDisplayName(att.Path); base != "" {
		return base
	}
	if ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(att.Path)), "."); ext != "" {
		return fmt.Sprintf("image-%d.%s", idx+1, ext)
	}
	return fmt.Sprintf("image-%d", idx+1)
}

func (m *Model) renderAttachmentLine(width int) string {
	m.attachPreview.chips = nil
	if len(m.attachments) == 0 || width <= 0 {
		return ""
	}

	var b strings.Builder
	prefix := " " + styleMuted.Render("▸ ")
	b.WriteString(prefix)
	curX := lipgloss.Width(prefix)

	appendChip := func(idx int, label string, showRemove bool) bool {
		chipPlain := "📎 " + label
		remPlain := " [×]"
		chipW := lipgloss.Width(chipPlain)
		remW := 0
		if showRemove {
			remW = lipgloss.Width(remPlain)
		}
		sep := ""
		if len(m.attachPreview.chips) > 0 {
			sep = "  "
		}
		sepW := len(sep)
		if curX+sepW+chipW+remW > width {
			return false
		}
		if sep != "" {
			b.WriteString(sep)
			curX += sepW
		}
		x0 := curX
		b.WriteString(styleMuted.Render(chipPlain))
		curX += chipW
		x1 := curX - 1
		remX0, remX1 := 0, -1
		if showRemove {
			b.WriteString(" ")
			curX++
			remX0 = curX
			b.WriteString(styleDim.Render("[×]"))
			curX += 3
			remX1 = curX - 1
		}
		m.attachPreview.chips = append(m.attachPreview.chips, attachChipHit{
			idx:   idx,
			x0:    x0,
			x1:    x1,
			remX0: remX0,
			remX1: remX1,
		})
		return true
	}

	if len(m.attachments) == 1 {
		att := m.attachments[0]
		label := attachmentLabel(att, 0)
		var meta []string
		if dims := m.attachmentDims(att.Path); dims != "" {
			meta = append(meta, dims)
		}
		if sz := formatByteSize(att.Size); sz != "" {
			meta = append(meta, sz)
		}
		if len(meta) > 0 {
			label += " (" + strings.Join(meta, " · ") + ")"
		}
		maxLabel := max(8, width-curX-8)
		if !appendChip(0, truncateDisplay(label, maxLabel), true) {
			appendChip(0, truncateDisplay(label, max(6, width-curX-3)), false)
		}
	} else {
		shown := 0
		for i, att := range m.attachments {
			name := truncateDisplay(attachmentLabel(att, i), 24)
			if !appendChip(i, name, true) {
				break
			}
			shown++
		}
		if rem := len(m.attachments) - shown; rem > 0 {
			more := fmt.Sprintf("  +%d more", rem)
			if curX+lipgloss.Width(more) <= width {
				x0 := curX + 2
				b.WriteString(styleDim.Render(more))
				curX += lipgloss.Width(more)
				m.attachPreview.chips = append(m.attachPreview.chips, attachChipHit{
					idx:   len(m.attachments) - 1,
					x0:    x0,
					x1:    curX - 1,
					remX0: 0,
					remX1: -1,
				})
			}
		}
	}

	hintFull := "  ·  click 📎 to preview · Ctrl+X clear"
	hintShort := "  ·  click to preview · Ctrl+X clear"
	hintTiny := "  ·  Ctrl+X clear"
	switch {
	case curX+lipgloss.Width(hintFull) <= width:
		b.WriteString(styleDim.Render(hintFull))
	case curX+lipgloss.Width(hintShort) <= width:
		b.WriteString(styleDim.Render(hintShort))
	case curX+lipgloss.Width(hintTiny) <= width:
		b.WriteString(styleDim.Render(hintTiny))
	}
	return clipANSIWidth(b.String(), width)
}

func (m *Model) handleAttachmentLineClick(x int) (bool, tea.Cmd) {
	if len(m.attachments) == 0 {
		return false, nil
	}
	for _, chip := range m.attachPreview.chips {
		if chip.remX1 >= chip.remX0 && x >= chip.remX0 && x <= chip.remX1 {
			m.removeAttachmentAt(chip.idx)
			return true, nil
		}
		if chip.x1 >= chip.x0 && x >= chip.x0 && x <= chip.x1 {
			return true, m.openAttachmentCmd(chip.idx)
		}
	}
	// Clicking anywhere else on the single-image attachment bar also pops up its preview.
	return true, m.openAttachmentCmd(len(m.attachments) - 1)
}

func (m *Model) removeAttachmentAt(idx int) {
	if idx < 0 || idx >= len(m.attachments) {
		return
	}
	name := attachmentLabel(m.attachments[idx], idx)
	m.attachments = append(m.attachments[:idx], m.attachments[idx+1:]...)
	if len(m.attachments) == 0 {
		m.clearAttachPreview()
		m.setToast("Removed " + truncateDisplay(name, 32))
		return
	}
	m.setToast(fmt.Sprintf("Removed %s · %d remaining", truncateDisplay(name, 24), len(m.attachments)))
}

func (m *Model) openAttachmentCmd(idx int) tea.Cmd {
	if len(m.attachments) == 0 {
		return nil
	}
	if idx < 0 || idx >= len(m.attachments) {
		idx = len(m.attachments) - 1
	}
	att := m.attachments[idx]
	if att.Path == "" {
		return nil
	}
	if cmd := openSSHImageCmd(att.Path, attachmentLabel(att, idx)); cmd != nil {
		return cmd
	}
	return m.openClickedLinkCmd("file://"+att.Path, m.activeTaskCwd())
}
