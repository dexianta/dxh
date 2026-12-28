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
	"github.com/muesli/termenv"

	"github.com/dexianta/dxh/internal/core"
)

const maxAttachmentPreviewBytes = 25 << 20 // 25 MiB decode safety cap

type attachmentPreviewState struct {
	open bool
	idx  int

	// Cached decoded dimensions keyed by path (cheap header-only DecodeConfig).
	dimCache map[string]string

	// Cached half-block render for the active previewed attachment.
	cachePath  string
	cacheCols  int
	cacheRows  int
	cacheColor bool
	cacheLines []string
	cacheMeta  string
	cacheErr   string

	// Screen hitboxes populated during renderChatMainPane.
	lineY             int // Y row of the ▸ 📎 attachment line (-1 when absent)
	boxTopY, boxEndY  int // inclusive Y bounds of preview card (-1 when hidden)
	headY             int // Y row of the clickable header controls inside the card
	openX, openEndX   int
	prevX, prevEndX   int
	nextX, nextEndX   int
	remX, remEndX     int
	hideX, hideEndX   int
}

func (m *Model) attachPreviewOpen() bool {
	return m.attachPreview.open && len(m.attachments) > 0
}

func (m *Model) clampAttachPreviewIdx() {
	if len(m.attachments) == 0 {
		m.attachPreview.open = false
		m.attachPreview.idx = 0
		return
	}
	if m.attachPreview.idx < 0 {
		m.attachPreview.idx = 0
	}
	if m.attachPreview.idx >= len(m.attachments) {
		m.attachPreview.idx = len(m.attachments) - 1
	}
}

func (m *Model) resetAttachPreviewHitboxes() {
	ap := &m.attachPreview
	ap.lineY = -1
	ap.boxTopY, ap.boxEndY = -1, -1
	ap.headY = -1
	ap.openX, ap.openEndX = 0, -1
	ap.prevX, ap.prevEndX = 0, -1
	ap.nextX, ap.nextEndX = 0, -1
	ap.remX, ap.remEndX = 0, -1
	ap.hideX, ap.hideEndX = 0, -1
}

func (m *Model) onAttachmentsAdded(prevCount int) {
	if len(m.attachments) == 0 {
		m.attachPreview.open = false
		m.attachPreview.idx = 0
		return
	}
	if len(m.attachments) > prevCount {
		m.attachPreview.idx = len(m.attachments) - 1
		// Auto-show preview when there's comfortable vertical room so the user immediately sees
		// which image was pasted before hitting Enter.
		if m.height == 0 || m.height >= 18 {
			m.attachPreview.open = true
		}
	}
	m.clampAttachPreviewIdx()
}

func (m *Model) clearAttachPreview() {
	m.attachPreview.open = false
	m.attachPreview.idx = 0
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

func (m *Model) renderAttachmentPreviewCard(width, maxBodyRows int) []string {
	m.clampAttachPreviewIdx()
	if !m.attachPreview.open || len(m.attachments) == 0 || maxBodyRows < 2 || width < 24 {
		return nil
	}
	att := m.attachments[m.attachPreview.idx]
	innerW := max(16, width-4) // 2-col left/right quiet margin, frameless like /btw

	// Build interactive header bar with clickable controls and track their X bounds.
	titleText := fmt.Sprintf("📎 %d/%d · %s", m.attachPreview.idx+1, len(m.attachments), attachmentLabel(att, m.attachPreview.idx))
	var metaParts []string
	if dims := m.attachmentDims(att.Path); dims != "" {
		metaParts = append(metaParts, dims)
	}
	if sz := formatByteSize(att.Size); sz != "" {
		metaParts = append(metaParts, sz)
	}
	if len(metaParts) > 0 {
		titleText += " (" + strings.Join(metaParts, " · ") + ")"
	}

	// Right-aligned compact buttons.
	type btnSpec struct {
		label string
		style lipgloss.Style
		x1    *int
		x2    *int
	}
	var btns []btnSpec
	if len(m.attachments) > 1 {
		btns = append(btns,
			btnSpec{label: "[‹]", style: styleKeyHint, x1: &m.attachPreview.prevX, x2: &m.attachPreview.prevEndX},
			btnSpec{label: "[›]", style: styleKeyHint, x1: &m.attachPreview.nextX, x2: &m.attachPreview.nextEndX},
		)
	}
	btns = append(btns,
		btnSpec{label: "[Open ↗]", style: styleRunBadge, x1: &m.attachPreview.openX, x2: &m.attachPreview.openEndX},
		btnSpec{label: "[✕]", style: styleErrBadge, x1: &m.attachPreview.remX, x2: &m.attachPreview.remEndX},
		btnSpec{label: "[Hide]", style: styleDim, x1: &m.attachPreview.hideX, x2: &m.attachPreview.hideEndX},
	)

	var btnRendered []string
	btnWidths := make([]int, len(btns))
	totalBtnW := 0
	for i, b := range btns {
		r := b.style.Render(b.label)
		btnRendered = append(btnRendered, r)
		btnWidths[i] = lipgloss.Width(b.label)
		totalBtnW += btnWidths[i]
		if i > 0 {
			totalBtnW++
		}
	}

	// Shrink buttons if narrow pane.
	if totalBtnW+10 > innerW && len(btns) >= 3 {
		btns = btns[:len(btns)-1]
		btnRendered = btnRendered[:len(btnRendered)-1]
		btnWidths = btnWidths[:len(btnWidths)-1]
		totalBtnW = 0
		for i, w := range btnWidths {
			totalBtnW += w
			if i > 0 {
				totalBtnW++
			}
		}
	}

	titleMax := max(6, innerW-totalBtnW-2)
	titleStr := styleSectionHead.Render(truncateDisplay(titleText, titleMax))
	titleW := lipgloss.Width(titleStr)
	gap := max(1, innerW-titleW-totalBtnW)

	// Header row starts with a 2-space left margin.
	curX := 2 + titleW + gap
	for i, b := range btns {
		*b.x1 = curX
		*b.x2 = curX + btnWidths[i] - 1
		curX += btnWidths[i] + 1
	}
	headerLine := "  " + titleStr + strings.Repeat(" ", gap) + strings.Join(btnRendered, " ")

	// Image body rows (leave 2 rows for header + footer hint).
	imgRows := max(3, min(10, maxBodyRows-2))
	imgCols := min(max(16, innerW), 56)
	useColor := lipgloss.ColorProfile() != termenv.Ascii

	imgLines, imgErr := m.renderCachedAttachmentImage(att.Path, imgCols, imgRows, useColor)

	out := make([]string, 0, len(imgLines)+2)
	out = append(out, headerLine)
	if imgErr != "" {
		out = append(out, "  "+styleDim.Render(truncateDisplay(imgErr, max(10, innerW))))
	} else {
		for _, ln := range imgLines {
			pad := max(0, (innerW-lipgloss.Width(ln))/2)
			out = append(out, "  "+strings.Repeat(" ", pad)+ln)
		}
	}

	hint := "Alt+I hide · Alt+O open full-res · Ctrl+X clear"
	if len(m.attachments) > 1 {
		hint = "Alt+[/] switch · Alt+O open · Alt+I hide · Ctrl+X clear"
	}
	out = append(out, "  "+styleDim.Render(truncateDisplay(hint, innerW)))
	return out
}

func (m *Model) renderCachedAttachmentImage(path string, maxCols, maxRows int, useColor bool) ([]string, string) {
	ap := &m.attachPreview
	if ap.cachePath == path && ap.cacheCols == maxCols && ap.cacheRows == maxRows && ap.cacheColor == useColor {
		return ap.cacheLines, ap.cacheErr
	}
	lines, errMsg := decodeAndRenderImagePreview(path, maxCols, maxRows, useColor)
	ap.cachePath = path
	ap.cacheCols = maxCols
	ap.cacheRows = maxRows
	ap.cacheColor = useColor
	ap.cacheLines = lines
	ap.cacheErr = errMsg
	return lines, errMsg
}

func decodeAndRenderImagePreview(path string, maxCols, maxRows int, useColor bool) ([]string, string) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, "Preview unavailable (file not found) — press Alt+O to open"
	}
	if st.Size() > maxAttachmentPreviewBytes {
		return nil, fmt.Sprintf("Image too large for inline preview (%s) — press Alt+O to open", formatByteSize(st.Size()))
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, "Could not read image — press Alt+O to open"
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		ext := strings.ToUpper(strings.TrimPrefix(filepath.Ext(path), "."))
		if ext == "" {
			ext = "image"
		}
		return nil, fmt.Sprintf("Inline preview unsupported for %s — press Alt+O to open in viewer", ext)
	}
	lines := renderHalfBlockImage(img, maxCols, maxRows, useColor)
	if len(lines) == 0 {
		return nil, "Empty image"
	}
	return lines, ""
}

// renderHalfBlockImage downsamples img with area averaging into crisp terminal half-blocks (▀),
// packing 2 vertical pixels per terminal cell so 1×1 pixels stay close to square.
func renderHalfBlockImage(img image.Image, maxCols, maxRows int, useColor bool) []string {
	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if srcW <= 0 || srcH <= 0 || maxCols <= 0 || maxRows <= 0 {
		return nil
	}
	maxPixH := maxRows * 2
	// Fit within (maxCols, maxPixH) preserving aspect ratio.
	cols := maxCols
	pixH := (srcH * cols) / srcW
	if pixH > maxPixH {
		pixH = maxPixH
		cols = (srcW * pixH) / srcH
	}
	if cols < 2 {
		cols = 2
	}
	if pixH < 2 {
		pixH = 2
	}
	if pixH%2 != 0 {
		if pixH < maxPixH {
			pixH++
		} else if pixH > 2 {
			pixH--
		}
	}
	rows := pixH / 2

	// Sample an area-averaged RGB pixel (compositing alpha over dark card backdrop #161b26).
	const bgR, bgG, bgB = 22.0, 27.0, 38.0
	sample := func(px, py int) (uint8, uint8, uint8) {
		x0 := b.Min.X + (px*srcW)/cols
		x1 := b.Min.X + ((px+1)*srcW)/cols
		if x1 <= x0 {
			x1 = x0 + 1
		}
		y0 := b.Min.Y + (py*srcH)/pixH
		y1 := b.Min.Y + ((py+1)*srcH)/pixH
		if y1 <= y0 {
			y1 = y0 + 1
		}
		// Cap per-cell sampling grid to <= 8x8 so 4K screenshots render in < 2ms.
		stepX := max(1, (x1-x0)/8)
		stepY := max(1, (y1-y0)/8)
		var sumR, sumG, sumB float64
		var count float64
		for y := y0; y < y1; y += stepY {
			for x := x0; x < x1; x += stepX {
				r16, g16, b16, a16 := img.At(x, y).RGBA()
				a := float64(a16) / 65535.0
				r := (float64(r16) / 257.0) + bgR*(1.0-a)
				g := (float64(g16) / 257.0) + bgG*(1.0-a)
				bl := (float64(b16) / 257.0) + bgB*(1.0-a)
				sumR += r
				sumG += g
				sumB += bl
				count++
			}
		}
		if count == 0 {
			return uint8(bgR), uint8(bgG), uint8(bgB)
		}
		clamp := func(v float64) uint8 {
			if v < 0 {
				return 0
			}
			if v > 255 {
				return 255
			}
			return uint8(v + 0.5)
		}
		return clamp(sumR / count), clamp(sumG / count), clamp(sumB / count)
	}

	shades := []rune{' ', '░', '▒', '▓', '█'}
	lines := make([]string, rows)
	for row := 0; row < rows; row++ {
		var sb strings.Builder
		for col := 0; col < cols; col++ {
			tr, tg, tb := sample(col, row*2)
			br, bg, bb := sample(col, row*2+1)
			if !useColor {
				lum := (0.299*float64(tr+br) + 0.587*float64(tg+bg) + 0.114*float64(tb+bb)) / 510.0
				idx := int(lum * float64(len(shades)-1))
				if idx < 0 {
					idx = 0
				}
				if idx >= len(shades) {
					idx = len(shades) - 1
				}
				sb.WriteRune(shades[idx])
				continue
			}
			fmt.Fprintf(&sb, "\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm▀", tr, tg, tb, br, bg, bb)
		}
		if useColor {
			sb.WriteString("\x1b[0m")
		}
		lines[row] = sb.String()
	}
	return lines
}

func (m *Model) removePreviewedAttachment() {
	m.clampAttachPreviewIdx()
	if len(m.attachments) == 0 {
		return
	}
	i := m.attachPreview.idx
	m.attachments = append(m.attachments[:i], m.attachments[i+1:]...)
	if len(m.attachments) == 0 {
		m.clearAttachPreview()
		m.setToast("Removed image attachment")
		return
	}
	m.clampAttachPreviewIdx()
	m.setToast(fmt.Sprintf("Removed image · %d remaining", len(m.attachments)))
}

func (m *Model) openPreviewedAttachmentCmd() tea.Cmd {
	m.clampAttachPreviewIdx()
	if len(m.attachments) == 0 {
		return nil
	}
	att := m.attachments[m.attachPreview.idx]
	if att.Path == "" {
		return nil
	}
	return m.openClickedLinkCmd("file://"+att.Path, m.activeTaskCwd())
}
