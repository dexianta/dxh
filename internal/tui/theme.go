package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Theme defines an adaptive dark/light color palette for the entire dxh TUI.
type Theme struct {
	ID       string
	Name     string
	Tagline  string
	Muted    lipgloss.AdaptiveColor
	Dim      lipgloss.AdaptiveColor
	Subtle   lipgloss.AdaptiveColor
	Text     lipgloss.AdaptiveColor
	Bright   lipgloss.AdaptiveColor
	Accent   lipgloss.AdaptiveColor
	Amber    lipgloss.AdaptiveColor
	Green    lipgloss.AdaptiveColor
	Red      lipgloss.AdaptiveColor
	Agy      lipgloss.AdaptiveColor
	Codex    lipgloss.AdaptiveColor
	Claude   lipgloss.AdaptiveColor
	PillBg   lipgloss.AdaptiveColor
	SelectBg lipgloss.AdaptiveColor
	UserBg   lipgloss.AdaptiveColor
	Cmd      lipgloss.AdaptiveColor
}

var builtinThemes = []Theme{
	{
		ID:       "midnight",
		Name:     "Midnight",
		Tagline:  "Crisp slate, sky blue & soft lavender (default)",
		Muted:    lipgloss.AdaptiveColor{Light: "#6B7280", Dark: "#8B949E"},
		Dim:      lipgloss.AdaptiveColor{Light: "#9CA3AF", Dark: "#586069"},
		Subtle:   lipgloss.AdaptiveColor{Light: "#D1D5DB", Dark: "#30363D"},
		Text:     lipgloss.AdaptiveColor{Light: "#111827", Dark: "#E6EDF3"},
		Bright:   lipgloss.AdaptiveColor{Light: "#030712", Dark: "#FFFFFF"},
		Accent:   lipgloss.AdaptiveColor{Light: "#2563EB", Dark: "#79C0FF"},
		Amber:    lipgloss.AdaptiveColor{Light: "#B45309", Dark: "#F0B429"},
		Green:    lipgloss.AdaptiveColor{Light: "#15803D", Dark: "#56D364"},
		Red:      lipgloss.AdaptiveColor{Light: "#B91C1C", Dark: "#F85149"},
		Agy:      lipgloss.AdaptiveColor{Light: "#0E7490", Dark: "#56D4DD"},
		Codex:    lipgloss.AdaptiveColor{Light: "#15803D", Dark: "#7EE787"},
		Claude:   lipgloss.AdaptiveColor{Light: "#C2410C", Dark: "#F4976C"},
		PillBg:   lipgloss.AdaptiveColor{Light: "#E5E7EB", Dark: "#21262D"},
		SelectBg: lipgloss.AdaptiveColor{Light: "#DBEAFE", Dark: "#212A36"},
		UserBg:   lipgloss.AdaptiveColor{Light: "#E5E7EB", Dark: "#343840"},
		Cmd:      lipgloss.AdaptiveColor{Light: "#7C3AED", Dark: "#D2A8FF"},
	},
	{
		ID:       "tokyo",
		Name:     "Tokyo Night",
		Tagline:  "Luminous indigo-blue, violet & soft sakura",
		Muted:    lipgloss.AdaptiveColor{Light: "#6172B0", Dark: "#8990B3"},
		Dim:      lipgloss.AdaptiveColor{Light: "#8990B3", Dark: "#565F89"},
		Subtle:   lipgloss.AdaptiveColor{Light: "#C4C8DA", Dark: "#3B4261"},
		Text:     lipgloss.AdaptiveColor{Light: "#3760BF", Dark: "#C0CAF5"},
		Bright:   lipgloss.AdaptiveColor{Light: "#1A1B26", Dark: "#E6ECFF"},
		Accent:   lipgloss.AdaptiveColor{Light: "#2E7DE9", Dark: "#7AA2F7"},
		Amber:    lipgloss.AdaptiveColor{Light: "#8C6C3E", Dark: "#E0AF68"},
		Green:    lipgloss.AdaptiveColor{Light: "#118C74", Dark: "#73DACA"},
		Red:      lipgloss.AdaptiveColor{Light: "#F52A65", Dark: "#F7768E"},
		Agy:      lipgloss.AdaptiveColor{Light: "#007197", Dark: "#2AC3DE"},
		Codex:    lipgloss.AdaptiveColor{Light: "#587539", Dark: "#9ECE6A"},
		Claude:   lipgloss.AdaptiveColor{Light: "#B15C00", Dark: "#FF9E64"},
		PillBg:   lipgloss.AdaptiveColor{Light: "#D5D6DB", Dark: "#24283B"},
		SelectBg: lipgloss.AdaptiveColor{Light: "#C8D3F5", Dark: "#283457"},
		UserBg:   lipgloss.AdaptiveColor{Light: "#DFE3F0", Dark: "#33384D"},
		Cmd:      lipgloss.AdaptiveColor{Light: "#9854F1", Dark: "#BB9AF7"},
	},
	{
		ID:       "synthwave",
		Name:     "Synthwave",
		Tagline:  "Electric cyan, neon orchid & solar gold pop",
		Muted:    lipgloss.AdaptiveColor{Light: "#64748B", Dark: "#94A3B8"},
		Dim:      lipgloss.AdaptiveColor{Light: "#94A3B8", Dark: "#64748B"},
		Subtle:   lipgloss.AdaptiveColor{Light: "#CBD5E1", Dark: "#3B2D5E"},
		Text:     lipgloss.AdaptiveColor{Light: "#0F172A", Dark: "#F1F5F9"},
		Bright:   lipgloss.AdaptiveColor{Light: "#020617", Dark: "#FFFFFF"},
		Accent:   lipgloss.AdaptiveColor{Light: "#0284C7", Dark: "#38BDF8"},
		Amber:    lipgloss.AdaptiveColor{Light: "#D97706", Dark: "#FBBF24"},
		Green:    lipgloss.AdaptiveColor{Light: "#059669", Dark: "#34D399"},
		Red:      lipgloss.AdaptiveColor{Light: "#E11D48", Dark: "#FB7185"},
		Agy:      lipgloss.AdaptiveColor{Light: "#0891B2", Dark: "#22D3EE"},
		Codex:    lipgloss.AdaptiveColor{Light: "#16A34A", Dark: "#4ADE80"},
		Claude:   lipgloss.AdaptiveColor{Light: "#C026D3", Dark: "#E879F9"},
		PillBg:   lipgloss.AdaptiveColor{Light: "#E2E8F0", Dark: "#261E3A"},
		SelectBg: lipgloss.AdaptiveColor{Light: "#E0F2FE", Dark: "#2F2152"},
		UserBg:   lipgloss.AdaptiveColor{Light: "#E5E1F0", Dark: "#36314A"},
		Cmd:      lipgloss.AdaptiveColor{Light: "#DB2777", Dark: "#F472B6"},
	},
	{
		ID:       "catppuccin",
		Name:     "Catppuccin",
		Tagline:  "Mocha pastel mauve, sapphire, peach & mint",
		Muted:    lipgloss.AdaptiveColor{Light: "#6C6F85", Dark: "#A6ADC8"},
		Dim:      lipgloss.AdaptiveColor{Light: "#8C8FA1", Dark: "#6C7086"},
		Subtle:   lipgloss.AdaptiveColor{Light: "#CCD0DA", Dark: "#45475A"},
		Text:     lipgloss.AdaptiveColor{Light: "#4C4F69", Dark: "#CDD6F4"},
		Bright:   lipgloss.AdaptiveColor{Light: "#1E1E2E", Dark: "#F5F7FF"},
		Accent:   lipgloss.AdaptiveColor{Light: "#1E66F5", Dark: "#89B4FA"},
		Amber:    lipgloss.AdaptiveColor{Light: "#DF8E1D", Dark: "#F9E2AF"},
		Green:    lipgloss.AdaptiveColor{Light: "#40A02B", Dark: "#A6E3A1"},
		Red:      lipgloss.AdaptiveColor{Light: "#D20F39", Dark: "#F38BA8"},
		Agy:      lipgloss.AdaptiveColor{Light: "#209FB5", Dark: "#74C7EC"},
		Codex:    lipgloss.AdaptiveColor{Light: "#179299", Dark: "#94E2D5"},
		Claude:   lipgloss.AdaptiveColor{Light: "#FE640B", Dark: "#FAB387"},
		PillBg:   lipgloss.AdaptiveColor{Light: "#DCE0E8", Dark: "#313244"},
		SelectBg: lipgloss.AdaptiveColor{Light: "#D2E0FA", Dark: "#3B3E57"},
		UserBg:   lipgloss.AdaptiveColor{Light: "#DCE0E8", Dark: "#3B3E4F"},
		Cmd:      lipgloss.AdaptiveColor{Light: "#8839EF", Dark: "#CBA6F7"},
	},
	{
		ID:       "ember",
		Name:     "Ember",
		Tagline:  "Warm sunset coral, molten gold & rose",
		Muted:    lipgloss.AdaptiveColor{Light: "#78716C", Dark: "#A897A0"},
		Dim:      lipgloss.AdaptiveColor{Light: "#A8A29E", Dark: "#6E5F69"},
		Subtle:   lipgloss.AdaptiveColor{Light: "#D6D3D1", Dark: "#443640"},
		Text:     lipgloss.AdaptiveColor{Light: "#1C1917", Dark: "#F3EAE8"},
		Bright:   lipgloss.AdaptiveColor{Light: "#0C0A09", Dark: "#FFF7F5"},
		Accent:   lipgloss.AdaptiveColor{Light: "#EA580C", Dark: "#FF7A59"},
		Amber:    lipgloss.AdaptiveColor{Light: "#B45309", Dark: "#F6C177"},
		Green:    lipgloss.AdaptiveColor{Light: "#0F766E", Dark: "#5CE1A8"},
		Red:      lipgloss.AdaptiveColor{Light: "#DC2626", Dark: "#F25F5C"},
		Agy:      lipgloss.AdaptiveColor{Light: "#0E7490", Dark: "#9CCFD8"},
		Codex:    lipgloss.AdaptiveColor{Light: "#15803D", Dark: "#86EFAC"},
		Claude:   lipgloss.AdaptiveColor{Light: "#C2410C", Dark: "#FDBA74"},
		PillBg:   lipgloss.AdaptiveColor{Light: "#E7E5E4", Dark: "#2A2129"},
		SelectBg: lipgloss.AdaptiveColor{Light: "#FFEDD5", Dark: "#3B2832"},
		UserBg:   lipgloss.AdaptiveColor{Light: "#E7E2DF", Dark: "#3D363A"},
		Cmd:      lipgloss.AdaptiveColor{Light: "#BE123C", Dark: "#EB6F92"},
	},
	{
		ID:       "emerald",
		Name:     "Emerald",
		Tagline:  "Fresh mint, electric jade & crisp aqua",
		Muted:    lipgloss.AdaptiveColor{Light: "#64748B", Dark: "#86A69E"},
		Dim:      lipgloss.AdaptiveColor{Light: "#94A3B8", Dark: "#52726A"},
		Subtle:   lipgloss.AdaptiveColor{Light: "#CBD5E1", Dark: "#2A443E"},
		Text:     lipgloss.AdaptiveColor{Light: "#0F172A", Dark: "#E6F4F1"},
		Bright:   lipgloss.AdaptiveColor{Light: "#020617", Dark: "#FFFFFF"},
		Accent:   lipgloss.AdaptiveColor{Light: "#059669", Dark: "#34D399"},
		Amber:    lipgloss.AdaptiveColor{Light: "#B45309", Dark: "#FCD34D"},
		Green:    lipgloss.AdaptiveColor{Light: "#16A34A", Dark: "#4ADE80"},
		Red:      lipgloss.AdaptiveColor{Light: "#E11D48", Dark: "#FB7185"},
		Agy:      lipgloss.AdaptiveColor{Light: "#0284C7", Dark: "#38BDF8"},
		Codex:    lipgloss.AdaptiveColor{Light: "#15803D", Dark: "#86EFAC"},
		Claude:   lipgloss.AdaptiveColor{Light: "#C2410C", Dark: "#FDBA74"},
		PillBg:   lipgloss.AdaptiveColor{Light: "#E2E8F0", Dark: "#182926"},
		SelectBg: lipgloss.AdaptiveColor{Light: "#D1FAE5", Dark: "#1A3A35"},
		UserBg:   lipgloss.AdaptiveColor{Light: "#DCE8E5", Dark: "#2E3B39"},
		Cmd:      lipgloss.AdaptiveColor{Light: "#0891B2", Dark: "#22D3EE"},
	},
}

var activeThemeID = "midnight"

// BuiltinThemes returns all available dxh color themes in display order.
func BuiltinThemes() []Theme {
	return append([]Theme(nil), builtinThemes...)
}

// ActiveThemeID returns the currently active theme ID.
func ActiveThemeID() string {
	return activeThemeID
}

// FindTheme resolves a theme by exact ID, name prefix, or substring (case-insensitive).
func FindTheme(query string) (Theme, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || q == "default" {
		return builtinThemes[0], true
	}
	for _, t := range builtinThemes {
		if t.ID == q || strings.ToLower(t.Name) == q {
			return t, true
		}
	}
	for _, t := range builtinThemes {
		if strings.HasPrefix(t.ID, q) || strings.HasPrefix(strings.ToLower(t.Name), q) {
			return t, true
		}
	}
	for _, t := range builtinThemes {
		if strings.Contains(t.ID, q) || strings.Contains(strings.ToLower(t.Name), q) {
			return t, true
		}
	}
	return Theme{}, false
}

// ApplyTheme activates the matching theme across all TUI styles.
func ApplyTheme(query string) (Theme, bool) {
	t, ok := FindTheme(query)
	if !ok {
		return Theme{}, false
	}
	applyThemePalette(t)
	return t, true
}

func applyThemePalette(t Theme) {
	activeThemeID = t.ID
	colorMuted = t.Muted
	colorDim = t.Dim
	colorSubtle = t.Subtle
	colorText = t.Text
	colorBright = t.Bright
	colorAccent = t.Accent
	colorAmber = t.Amber
	colorGreen = t.Green
	colorRed = t.Red
	colorAgy = t.Agy
	colorCodex = t.Codex
	colorClaude = t.Claude
	colorPillBg = t.PillBg
	colorSelectBg = t.SelectBg
	colorUserBg = t.UserBg
	colorCmd = t.Cmd
	rebuildStyles()
}

func themeIndexByID(id string) int {
	for i, t := range builtinThemes {
		if t.ID == id {
			return i
		}
	}
	return 0
}

func renderThemeSwatches(t Theme) string {
	dot := func(c lipgloss.AdaptiveColor) string {
		return lipgloss.NewStyle().Foreground(c).Render("●")
	}
	return dot(t.Accent) + " " + dot(t.Cmd) + " " + dot(t.Green) + " " + dot(t.Amber) + " " + dot(t.Red)
}

func (m *Model) openThemePanel(rawArgs string) {
	q := strings.TrimSpace(rawArgs)
	if q != "" {
		if t, ok := ApplyTheme(q); ok {
			if m.mgr != nil {
				_ = m.mgr.SetTheme(t.ID)
			}
			m.setToast(fmt.Sprintf("✦ Theme: %s", t.Name))
		} else {
			names := make([]string, 0, len(builtinThemes))
			for _, bt := range builtinThemes {
				names = append(names, bt.ID)
			}
			m.setToast("Unknown theme " + q + " — try: " + strings.Join(names, ", "))
		}
		return
	}

	if m.mode == modeChat || m.mode == modePeerView || m.mode == modeCatalog {
		m.prevMode = m.mode
	}
	m.sidebarFocused = false
	m.themePrevID = activeThemeID
	m.themeCursor = themeIndexByID(activeThemeID)
	m.mode = modeTheme
}

func (m *Model) updateTheme(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	n := len(builtinThemes)
	if n == 0 {
		m.mode = m.prevMode
		return m, nil
	}

	switch key {
	case "esc", "ctrl+c":
		// Cancel and restore the previously active theme cleanly.
		if m.themePrevID != "" {
			_, _ = ApplyTheme(m.themePrevID)
		}
		m.mode = m.prevMode
		return m, nil

	case "up", "k":
		m.themeCursor = (m.themeCursor - 1 + n) % n
		applyThemePalette(builtinThemes[m.themeCursor])
		return m, nil

	case "down", "j", "tab":
		m.themeCursor = (m.themeCursor + 1) % n
		applyThemePalette(builtinThemes[m.themeCursor])
		return m, nil

	case "shift+tab":
		m.themeCursor = (m.themeCursor - 1 + n) % n
		applyThemePalette(builtinThemes[m.themeCursor])
		return m, nil

	case "enter":
		chosen := builtinThemes[m.themeCursor]
		applyThemePalette(chosen)
		if m.mgr != nil {
			_ = m.mgr.SetTheme(chosen.ID)
		}
		m.mode = m.prevMode
		m.setToast(fmt.Sprintf("✦ Theme saved: %s", chosen.Name))
		return m, nil

	case "1", "2", "3", "4", "5", "6":
		idx := int(key[0] - '1')
		if idx >= 0 && idx < n {
			m.themeCursor = idx
			chosen := builtinThemes[idx]
			applyThemePalette(chosen)
			if m.mgr != nil {
				_ = m.mgr.SetTheme(chosen.ID)
			}
			m.mode = m.prevMode
			m.setToast(fmt.Sprintf("✦ Theme saved: %s", chosen.Name))
		}
		return m, nil
	}
	return m, nil
}

func (m *Model) renderInlineThemePanel(width int) []string {
	head := "  " + styleDrawerTitle.Render("Theme")
	if sub := styleDim.Render("  (live preview · ↑↓ move · Enter apply · Esc cancel)"); lipgloss.Width(head)+lipgloss.Width(sub) <= width {
		head += sub
	} else if subShort := styleDim.Render("  (↑↓ · Enter · Esc)"); lipgloss.Width(head)+lipgloss.Width(subShort) <= width {
		head += subShort
	}

	lines := []string{head}
	for i, t := range builtinThemes {
		selected := i == m.themeCursor
		saved := t.ID == m.themePrevID

		ptr := "  "
		nameStyle := styleText
		if selected {
			ptr = styleSelectBar.Render("▸ ")
			nameStyle = styleSelectName
		}

		num := styleDim.Render(fmt.Sprintf("%d.", i+1))
		swatches := renderThemeSwatches(t)
		nameCol := nameStyle.Render(padRightDisplay(t.Name, 13))
		badge := ""
		if saved {
			badge = " " + styleToolOK.Render("✓")
		}

		row := "  " + ptr + num + " " + swatches + "  " + nameCol
		used := lipgloss.Width(row) + lipgloss.Width(badge)
		if avail := width - used - 2; avail >= 14 {
			row += " " + styleMuted.Render(truncateDisplay(t.Tagline, avail))
		}
		row += badge
		lines = append(lines, truncateANSIWidth(row, width))
	}

	// Compact harness color preview line for the currently highlighted theme.
	cur := builtinThemes[m.themeCursor]
	preview := "  " + styleDim.Render("  Harnesses: ") +
		lipgloss.NewStyle().Bold(true).Foreground(cur.Agy).Render("agy") + styleDim.Render(" · ") +
		lipgloss.NewStyle().Bold(true).Foreground(cur.Codex).Render("codex") + styleDim.Render(" · ") +
		lipgloss.NewStyle().Bold(true).Foreground(cur.Claude).Render("claude") + styleDim.Render("   ") +
		lipgloss.NewStyle().Bold(true).Foreground(cur.Cmd).Render("/command") + styleDim.Render(" · ") +
		lipgloss.NewStyle().Foreground(cur.Accent).Underline(true).Render("link")
	if lipgloss.Width(preview) <= width {
		lines = append(lines, preview)
	}
	return lines
}
