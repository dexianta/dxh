package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/discover"
)

var connectionFields = [...]string{"Name", "API base URL", "Model", "API key (optional)"}

const connectionKeyField = 3

type connectionPickerState struct {
	back    viewMode
	setting string
	options []providerOption
	cursor  int
	adding  bool
	field   int
	inputs  [len(connectionFields)][]rune
	err     error
}

type providerOption struct {
	choice llmProviderChoice
	label  string
}

func providerOptions(setting string, connections []catalogConnection) []providerOption {
	auto := "Auto · use an installed harness"
	if setting == btwConnectionSetting {
		auto = "Auto · use this session's harness"
	}
	options := []providerOption{{label: auto}}
	for _, h := range discover.InstalledHarnesses(allHarnesses) {
		options = append(options, providerOption{choice: llmProviderChoice{Harness: h}, label: harnessDisplayName(h) + " · installed harness"})
	}
	for _, conn := range connections {
		options = append(options, providerOption{choice: llmProviderChoice{Connection: conn.Name}, label: conn.Name + " · " + conn.Model})
	}
	return options
}

func (m *Model) openConnectionPicker(setting string) {
	s := connectionPickerState{back: m.mode, setting: setting}
	connections, loadErr := catalogConnections()
	selected, choiceErr := m.llmProviderChoice(setting)
	s.options, s.err = providerOptions(setting, connections), errors.Join(loadErr, choiceErr)
	for i, opt := range s.options {
		if opt.choice == selected {
			s.cursor = i
			break
		}
	}
	m.connectionPicker = s
	m.mode = modeConnectionPicker
}

func (m *Model) updateConnectionPicker(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	s := &m.connectionPicker
	if msg.String() == "ctrl+c" {
		return m.requestQuit("Ctrl+C")
	}
	if s.adding {
		switch msg.String() {
		case "esc":
			s.adding, s.err = false, nil
		case "tab", "down":
			s.field = (s.field + 1) % len(s.inputs)
		case "shift+tab", "up":
			s.field = (s.field + len(s.inputs) - 1) % len(s.inputs)
		case "enter":
			if s.field < len(s.inputs)-1 {
				s.field++
				return m, nil
			}
			conn := catalogConnection{
				Name: strings.TrimSpace(string(s.inputs[0])), BaseURL: strings.TrimSpace(string(s.inputs[1])),
				Model: strings.TrimSpace(string(s.inputs[2])),
			}
			// The key goes in dxh's database, not connections.json; $NAME reads it from that
			// environment variable instead.
			key := strings.TrimSpace(string(s.inputs[connectionKeyField]))
			if env, ok := strings.CutPrefix(key, "$"); ok {
				conn.APIKeyEnv, key = env, ""
			}
			list, err := addCatalogConnection(conn)
			if err != nil {
				s.err = err
				return m, nil
			}
			// Saved even when empty, so a key left from an earlier connection of this name goes.
			if err := m.local().SaveSetting(connectionKeySetting(conn.Name), key); err != nil {
				s.err = fmt.Errorf("saved %s, but not its API key: %w", conn.Name, err)
				return m, nil
			}
			s.options, s.adding, s.err = providerOptions(s.setting, list), false, nil
			s.cursor = len(s.options) - 1
			return m, m.selectLLMProvider(s.options[s.cursor].choice)
		default:
			buf := editLineBuf(s.inputs[s.field], msg)
			s.inputs[s.field] = buf[:min(len(buf), 500)]
		}
		return m, nil
	}

	switch msg.String() {
	case "esc":
		m.mode = s.back
	case "up", "k":
		s.cursor = max(0, s.cursor-1)
	case "down", "j":
		s.cursor = min(len(s.options)-1, s.cursor+1)
	case "n":
		s.adding, s.field, s.err = true, 0, nil
		clear(s.inputs[:])
	case "enter":
		return m, m.selectLLMProvider(s.options[s.cursor].choice)
	}
	return m, nil
}

func (m *Model) selectLLMProvider(choice llmProviderChoice) tea.Cmd {
	s := &m.connectionPicker
	raw, err := json.Marshal(choice)
	if err == nil {
		err = m.local().SaveSetting(s.setting+"_choice", string(raw))
	}
	if err != nil {
		s.err = err
		return nil
	}
	m.mode = s.back
	if s.setting == catalogConnectionSetting && !m.catalogTopicsActive() {
		if assistant := m.activeCatalogAssistant(); !assistant.editing {
			return m.startCatalogAssistant(assistant.question)
		}
	}
	return nil
}

func (m *Model) viewConnectionPicker() string {
	s := &m.connectionPicker
	width := min(100, max(1, m.width-4))
	title := "Catalog LLM Provider"
	if s.setting == btwConnectionSetting {
		title = "/btw LLM Provider"
	}
	if s.adding {
		title = "Add API connection"
	}
	lines := []string{"  " + styleDrawerTitle.Render(title), ""}
	if s.err != nil {
		lines = append(lines, "  "+styleError.Render(catalogInsightLine(s.err.Error(), width)), "")
	}
	hint := "↑/↓ pick · Enter use · n add connection · Esc back"
	if s.adding {
		for i, label := range connectionFields {
			prefix := fmt.Sprintf("%-27s ", label)
			input := string(s.inputs[i])
			if i == connectionKeyField && !strings.HasPrefix(input, "$") {
				input = strings.Repeat("•", len(s.inputs[i])) // never show a key on screen
			}
			input = truncateLeft(input, max(1, width-len(prefix)-4))
			if i == s.field {
				lines = append(lines, "  "+styleSelectBar.Render("› ")+styleText.Render(prefix+input)+m.endCursor())
			} else {
				lines = append(lines, "    "+styleMuted.Render(prefix)+styleText.Render(input))
			}
		}
		lines = append(lines, "", "  "+styleDim.Render(truncateDisplay("OpenAI-compatible base URL, ending in /v1 for most providers.", width)))
		lines = append(lines, "  "+styleDim.Render(truncateDisplay("The API key is saved in dxh's database. Enter $NAME to read it from an environment variable instead.", width)))
		hint = "Tab next field · Enter next or save · Esc cancel"
	} else {
		budget := max(1, m.height-len(lines)-2)
		start := max(0, s.cursor-budget+1)
		for i := start; i < min(len(s.options), start+budget); i++ {
			label := catalogInsightLine(s.options[i].label, max(1, width-2))
			if i == s.cursor {
				lines = append(lines, "  "+styleSelectBar.Render("› ")+styleBold.Render(label))
			} else {
				lines = append(lines, "    "+label)
			}
		}
	}
	return strings.Join(append(lines, "", "  "+styleDim.Render(truncateDisplay(hint, width))), "\n")
}
