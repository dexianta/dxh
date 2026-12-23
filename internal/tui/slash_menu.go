package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// slashMenu is what a composer's slash menus offer: the commands, the argument choices
// after "/<cmd> ", and how a chosen command runs. The chat offers every dxh command; a
// session on another host offers the ones that work there (peerViewSlashMenu).
type slashMenu struct {
	cmds []slashCommand
	args func(input string) (bool, slashCommand, string, []slashArgOption)
	run  func(name, args string) (tea.Model, tea.Cmd)
}

// slashMenuKey handles a key while a slash menu is open: Up/Down choose, Tab completes,
// Enter runs, Esc hides it. handled=false leaves the key to the composer.
func (m *Model) slashMenuKey(key string, sm slashMenu) (handled bool, model tea.Model, cmd tea.Cmd) {
	slashActive, _, slashMatches := slashDropdownStateIn(string(m.inputRunes), sm.cmds)
	if slashActive && !m.slashHidden {
		if m.slashCursor >= len(slashMatches) && len(slashMatches) > 0 {
			m.slashCursor = len(slashMatches) - 1
		}
		switch key {
		case "up", "ctrl+p":
			if len(slashMatches) > 0 {
				m.slashCursor = (m.slashCursor + len(slashMatches) - 1) % len(slashMatches)
			}
			return true, m, nil
		case "down", "ctrl+n":
			if len(slashMatches) > 0 {
				m.slashCursor = (m.slashCursor + 1) % len(slashMatches)
			}
			return true, m, nil
		case "tab":
			if len(slashMatches) > 0 {
				chosen := slashMatches[m.slashCursor]
				fill := "/" + chosen.Name
				if chosen.Args != "" || chosen.Details != "" || len(chosen.Options) > 0 {
					fill += " "
				}
				m.inputRunes = []rune(fill)
				m.inputPos = len(m.inputRunes)
				m.slashCursor = 0
				m.slashHidden = false
			}
			return true, m, nil
		case "esc":
			m.slashHidden = true
			return true, m, nil
		case "enter":
			if len(slashMatches) > 0 {
				chosen := slashMatches[m.slashCursor]
				if chosen.NeedsArgs {
					m.inputRunes = []rune("/" + chosen.Name + " ")
					m.inputPos = len(m.inputRunes)
					m.slashCursor = 0
					return true, m, nil
				}
				m.inputRunes = nil
				m.inputPos = 0
				m.slashCursor = 0
				mm, c := sm.run(chosen.Name, "")
				return true, mm, c
			}
		}
	}

	// Detailed subcommand / argument dropdown after "/<cmd> " (e.g. after pressing Tab).
	if argActive, argCmd, argQuery, argOpts := sm.args(string(m.inputRunes)); argActive && !m.slashHidden {
		if len(argOpts) > 0 {
			if m.slashCursor >= len(argOpts) {
				m.slashCursor = len(argOpts) - 1
			}
			if m.slashCursor < 0 {
				m.slashCursor = 0
			}
			switch key {
			case "up", "ctrl+p":
				m.slashCursor = (m.slashCursor + len(argOpts) - 1) % len(argOpts)
				if argCmd.Name == "pixel" {
					m.nudgePixelPreview()
				}
				return true, m, nil
			case "down", "ctrl+n":
				m.slashCursor = (m.slashCursor + 1) % len(argOpts)
				if argCmd.Name == "pixel" {
					m.nudgePixelPreview()
				}
				return true, m, nil
			case "tab":
				idx := m.slashCursor
				// If already matching the current option verbatim, Tab cycles to the next option.
				if strings.EqualFold(strings.TrimSpace(argQuery), argOpts[idx].Value) && len(argOpts) > 1 {
					idx = (idx + 1) % len(argOpts)
					m.slashCursor = idx
				}
				m.inputRunes = []rune("/" + argCmd.Name + " " + argOpts[idx].Value)
				m.inputPos = len(m.inputRunes)
				if argCmd.Name == "pixel" {
					m.nudgePixelPreview()
				}
				return true, m, nil
			case "esc":
				m.slashHidden = true
				return true, m, nil
			case "enter":
				chosen := argOpts[m.slashCursor]
				m.inputRunes = nil
				m.inputPos = 0
				m.slashCursor = 0
				mm, c := sm.run(argCmd.Name, chosen.Value)
				return true, mm, c
			}
		} else if key == "esc" {
			m.slashHidden = true
			return true, m, nil
		}
	}

	return false, nil, nil
}

// editComposerKey applies a plain composer editing key (cursor moves, word jumps, line and
// word deletes, newline) shared by the chat and the remote view. false: not one of them.
func (m *Model) editComposerKey(key string) bool {
	switch key {
	case "alt+enter", "ctrl+j":
		m.insertInputRune('\n')
		return true

	case "delete", "ctrl+d":
		if m.inputPos < len(m.inputRunes) {
			m.resetPromptHistory()
			m.inputRunes = append(m.inputRunes[:m.inputPos], m.inputRunes[m.inputPos+1:]...)
			m.slashCursor = 0
			m.slashHidden = false
		}
		return true

	case "ctrl+u":
		if m.inputPos > 0 {
			m.resetPromptHistory()
			start := 0
			for i := m.inputPos - 1; i >= 0; i-- {
				if m.inputRunes[i] == '\n' {
					if i == m.inputPos-1 {
						// Already at start of a line: delete the preceding newline + line above.
						continue
					}
					start = i + 1
					break
				}
			}
			m.inputRunes = append(m.inputRunes[:start], m.inputRunes[m.inputPos:]...)
			m.inputPos = start
			m.slashCursor = 0
			m.slashHidden = false
		}
		return true

	case "ctrl+k":
		if m.inputPos < len(m.inputRunes) {
			m.resetPromptHistory()
			end := len(m.inputRunes)
			for i := m.inputPos; i < len(m.inputRunes); i++ {
				if m.inputRunes[i] == '\n' {
					if i == m.inputPos {
						end = i + 1
					} else {
						end = i
					}
					break
				}
			}
			m.inputRunes = append(m.inputRunes[:m.inputPos], m.inputRunes[end:]...)
			m.slashCursor = 0
			m.slashHidden = false
		}
		return true

	case "left":
		if m.inputPos > 0 {
			m.inputPos--
		}
		return true

	case "right":
		if m.inputPos < len(m.inputRunes) {
			m.inputPos++
		}
		return true

	case "alt+left", "alt+b", "ctrl+left":
		m.moveWordLeft()
		return true

	case "alt+right", "alt+f", "ctrl+right":
		m.moveWordRight()
		return true

	case "end", "ctrl+e":
		m.inputPos = len(m.inputRunes)
		return true

	case "ctrl+w", "alt+backspace":
		m.resetPromptHistory()
		m.deleteWordBackward()
		return true

	case "alt+d":
		m.resetPromptHistory()
		m.deleteWordForward()
		return true
	}
	return false
}
