package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

type slashCommand struct {
	Name      string // without leading "/"
	Args      string // optional arg hint, e.g. "<name>"
	Desc      string
	NeedsArgs bool // if true and invoked without args via Enter, autocomplete instead of executing
}

var slashCommands = []slashCommand{
	{Name: "new", Args: "[agy|codex|claude] [name]", Desc: "Create a new session"},
	{Name: "parallel", Args: "[agy|codex|claude] [name]", Desc: "Spawn a parallel child session in this folder"},
	{Name: "note", Args: "[idea / note]", Desc: "Save a quick note linked to this folder & context"},
	{Name: "park", Args: "[topic / note]", Desc: "Open parked list below input, or park a topic"},
	{Name: "btw", Args: "[side question|copy]", Desc: "Ask an ephemeral side question without polluting chat history"},
	{Name: "model", Args: "[model-id] [effort]", Desc: "View or change the active model and reasoning effort"},
	{Name: "permission", Args: "[agy|codex|claude|auto|ask]", Desc: "Tune per-provider permissions, sandbox & safety guard"},
	{Name: "usage", Desc: "View weekly & 5h usage limits across harnesses"},
	{Name: "skills", Args: "[query|agy|codex|claude|project]", Desc: "Browse & insert skills across project and harnesses"},
	{Name: "theme", Args: "[midnight|tokyo|synthwave|catppuccin|ember|emerald]", Desc: "Switch color theme with live preview"},
	{Name: "diff", Desc: "Inspect git working-tree changes & file diffs inline"},
	{Name: "clear", Desc: "Start a fresh conversation and keep the previous one in Catalog"},
	{Name: "compact", Args: "[focus]", Desc: "Compact context into a fresh thread on this harness"},
	{Name: "notify", Args: "[on|off]", Desc: "Toggle unfocused desktop/bell alerts on finish or prompt"},
	{Name: "copy", Args: "[code|N]", Desc: "Copy last assistant reply (or code block #N) to clipboard"},
	{Name: "find", Args: "[query]", Desc: "Search messages in this chat"},
	{Name: "sessions", Desc: "Back to the Catalog (session list; also ← or Esc on empty input)"},
	{Name: "rename", Args: "<new-name>", Desc: "Rename the current session"},
	{Name: "switch", Args: "[agy|codex|claude] [force]", Desc: "Switch harness on this task (with handoff; force stops background work)"},
	{Name: "auto", Desc: "Enable auto-approve permissions (with side-effect guard)"},
	{Name: "ask", Desc: "Require confirmation before every tool call"},
	{Name: "send", Args: "<session> <message>", Desc: "Send a message to another session", NeedsArgs: true},
	{Name: "sidebar", Desc: "Show/hide the floating sessions box in Chat (Ctrl+\\)"},
	{Name: "tips", Args: "[on|off]", Desc: "Show or hide the ✦ tip card in Chat (remembered)"},
	{Name: "pixel", Args: "[on|off|bloom|flame|eq]", Desc: "Toggle pixel buddy & reactive typing lounge (remembered)"},
	{Name: "log", Desc: "Show recent messages and errors (toasts you may have missed)"},
	{Name: "sticky", Args: "[on|off]", Desc: "Toggle sticky question header while scrolling long answers"},
	{Name: "expand", Desc: "Toggle grouped vs. expanded raw tool calls"},
	{Name: "thinking", Desc: "Toggle compact vs. full thinking prose"},
	{Name: "history", Desc: "Reload this chat's history from the native store (Ctrl+R; not /reload)"},
	{Name: "native", Desc: "Pop out to the native harness CLI (Ctrl+O)"},
	{Name: "cancel", Desc: "Cancel the currently running turn"},
	{Name: "kill", Desc: "Kill & archive the current session"},
	{Name: "remote-control", Args: "[on|off|rotate|copy|local]", Desc: "Start remote phone control & show share URL + QR code"},
	{Name: "remote-server", Args: "[<url>[:code] [insecure]|clear]", Desc: "Show or configure your saved relay link"},
	{Name: "update", Args: "[check|vX.Y.Z|force|reload]", Desc: "Download latest release and reload dxh in-place"},
	{Name: "reload", Args: "[force]", Desc: "Restart the dxh app in-place (to reload history use Ctrl+R)"},
	{Name: "resume-bg", Desc: "Ask the agent to pick back up work a reload/crash stopped (turn, background agents, shells)"},
	{Name: "quit", Desc: "Exit dxh cleanly"},
	{Name: "exit", Desc: "Exit dxh cleanly (alias for /quit)"},
}

// slashDropdownState returns (active, prefix, matches) when the composer is typing a /command
// strictly at the beginning of the input (mid-sentence /tokens do not count).
func slashDropdownState(input string) (bool, string, []slashCommand) {
	if !strings.HasPrefix(input, "/") || strings.Contains(input, "\n") || strings.Contains(input, " ") {
		return false, "", nil
	}
	prefix := strings.ToLower(strings.TrimPrefix(input, "/"))
	var matches []slashCommand
	for _, cmd := range slashCommands {
		if prefix == "" || strings.HasPrefix(cmd.Name, prefix) || strings.Contains(cmd.Name, prefix) {
			matches = append(matches, cmd)
		}
	}
	return true, prefix, matches
}

// slashCommandTokenLen returns the rune length of a valid leading /command token ONLY when
// "/" is at index 0 of runes (never mid-sentence) and matches a built-in command (or active
// command prefix while typing without spaces). File paths like "/Users/..." return 0.
func slashCommandTokenLen(runes []rune) int {
	if len(runes) == 0 || runes[0] != '/' {
		return 0
	}
	end := len(runes)
	hasDelim := false
	for i, r := range runes {
		if r == ' ' || r == '\t' || r == '\n' {
			end = i
			hasDelim = true
			break
		}
	}
	if end <= 1 {
		return end // bare "/" while opening the command dropdown
	}
	token := strings.ToLower(string(runes[1:end]))
	if hasDelim {
		if isBuiltinSlashCommand(token) {
			return end
		}
		return 0
	}
	if isBuiltinSlashCommand(token) {
		return end
	}
	for _, c := range slashCommands {
		if strings.HasPrefix(c.Name, token) {
			return end
		}
	}
	return 0
}

func renderSlashDropdown(prefix string, matches []slashCommand, cursor int, harnessName string, width int) []string {
	const maxVisible = 7

	var rows []string
	if len(matches) == 0 {
		msg := fmt.Sprintf("  No dxh command matching /%s — Enter sends it to %s", prefix, harnessName)
		rows = append(rows, styleDim.Render(truncateDisplay(msg, max(12, width-2))))
		return rows
	}

	start := 0
	if cursor >= maxVisible {
		start = cursor - maxVisible + 1
	}
	if start+maxVisible > len(matches) {
		start = max(0, len(matches)-maxVisible)
	}
	end := min(len(matches), start+maxVisible)

	// Measure clean command + arg column width so args never collide with descriptions.
	nameW := 10
	argsW := 0
	showArgs := width >= 72
	for i := start; i < end; i++ {
		if n := len(matches[i].Name) + 1; n > nameW {
			nameW = n
		}
		if showArgs && len(matches[i].Args) > argsW {
			argsW = len(matches[i].Args)
		}
	}
	if argsW > 22 {
		argsW = 22
	}

	for i := start; i < end; i++ {
		c := matches[i]
		selected := i == cursor
		bg := func(st lipgloss.Style) lipgloss.Style {
			if selected {
				return st.Background(colorSelectBg)
			}
			return st
		}
		sp := func(n int) string {
			if n <= 0 {
				return ""
			}
			s := strings.Repeat(" ", n)
			if selected {
				return bg(lipgloss.NewStyle()).Render(s)
			}
			return s
		}

		bar := sp(1)
		nameStyle := styleSlashCmd
		descStyle := styleDim
		if selected {
			bar = bg(styleSelectBar).Render("▌")
			nameStyle = styleSlashCmdBold
			descStyle = styleMuted
		}

		cmdStr := padRightDisplay("/"+c.Name, nameW)
		left := sp(1) + bar + sp(1) + bg(nameStyle).Render(cmdStr)
		if showArgs && argsW > 0 {
			argStr := padRightDisplay(c.Args, argsW)
			left += sp(2) + bg(styleDim).Render(argStr)
		}
		descAvail := width - lipgloss.Width(left) - 4
		if descAvail >= 8 {
			left += sp(3) + bg(descStyle).Render(truncateDisplay(c.Desc, descAvail))
		}
		if rem := width - lipgloss.Width(left); rem > 0 {
			left += sp(rem)
		}
		rows = append(rows, left)
	}

	hint := "  ↑/↓ navigate · Tab complete · Enter run · Esc close"
	if len(matches) > maxVisible {
		hint = fmt.Sprintf("  ↑/↓ navigate · Tab complete · Enter run · Esc close  (%d/%d)", cursor+1, len(matches))
	}
	rows = append(rows, styleDim.Render(truncateDisplay(hint, max(12, width-2))))
	return rows
}
