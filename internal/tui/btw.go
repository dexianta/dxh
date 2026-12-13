package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
)

type btwState struct {
	TaskID     string
	Harness    core.Harness
	Connection string
	Question   string
	Answer     string
	Err        string
	Loading    bool
	Visible    bool
	Scroll     int
	Seq        int
}

type btwResultMsg struct {
	taskID string
	seq    int
	answer string
	err    error
}

func (m *Model) activeBtw() *btwState {
	if m.activeTaskID == "" || m.btwByTask == nil {
		return nil
	}
	return m.btwByTask[m.activeTaskID]
}

// buildBtwPrompt packs a bounded snapshot of the current session's timeline so an
// ephemeral `/btw` call can answer side questions with full context without touching
// the live session's history or interrupting an in-flight turn.
func buildBtwPrompt(snap manager.TaskSnapshot, question string) string {
	var b strings.Builder
	b.WriteString("You are answering a quick, ephemeral `/btw` side question about the user's active coding session.\n")
	b.WriteString("Rules:\n")
	b.WriteString("- Answer concisely and directly in Markdown.\n")
	b.WriteString("- Do NOT modify files, run shell commands, or invoke tools unless strictly unavoidable; prefer answering from the session context below.\n")
	b.WriteString("- This side exchange is ephemeral and will NOT be saved to the main conversation history.\n\n")

	b.WriteString("<session_context>\n")
	fmt.Fprintf(&b, "Session: %s\n", snap.Task.Name)
	fmt.Fprintf(&b, "Harness: %s\n", snap.Task.ActiveHarness)
	if snap.Task.Cwd != "" {
		fmt.Fprintf(&b, "Directory: %s\n", snap.Task.Cwd)
	}
	fmt.Fprintf(&b, "State: %s\n", snap.Task.State)
	if snap.LastActivity != "" {
		fmt.Fprintf(&b, "Activity: %s\n", snap.LastActivity)
	}

	// Collect recent meaningful timeline items (user, assistant, tool summaries, errors).
	type ctxLine struct {
		role string
		text string
	}
	var items []ctxLine
	for _, it := range snap.Timeline {
		switch it.Kind {
		case "user":
			if txt := strings.TrimSpace(discover.CleanUserPrompt(it.Text)); txt != "" {
				items = append(items, ctxLine{role: "User", text: txt})
			}
		case "assistant":
			if txt := trimAssistantText(it.Text); txt != "" {
				items = append(items, ctxLine{role: "Assistant", text: txt})
			}
		case "tool":
			if it.Tool != nil {
				info := strings.TrimSpace(it.Tool.Info)
				if info != "" {
					items = append(items, ctxLine{role: "Tool", text: fmt.Sprintf("%s: %s (%s)", it.Tool.Name, info, it.Tool.Status)})
				}
			}
		case "error":
			if txt := strings.TrimSpace(it.Text); txt != "" {
				items = append(items, ctxLine{role: "Error", text: txt})
			}
		}
	}

	const maxItems = 16
	if len(items) > maxItems {
		items = items[len(items)-maxItems:]
	}

	const maxContextBytes = 12000
	var transcript strings.Builder
	for _, it := range items {
		txt := it.text
		if len(txt) > 1600 {
			txt = txt[:1600] + "…"
		}
		entry := fmt.Sprintf("[%s] %s\n", it.role, txt)
		if transcript.Len()+len(entry) > maxContextBytes {
			break
		}
		transcript.WriteString(entry)
	}
	if transcript.Len() > 0 {
		b.WriteString("\nRecent conversation:\n")
		b.WriteString(transcript.String())
	}
	b.WriteString("</session_context>\n\n")
	b.WriteString("Side question: ")
	b.WriteString(strings.TrimSpace(question))
	return b.String()
}

func (m *Model) startBtwCmd(snap manager.TaskSnapshot, question string) tea.Cmd {
	question = strings.TrimSpace(question)
	if question == "" {
		return nil
	}
	if m.btwByTask == nil {
		m.btwByTask = make(map[string]*btwState)
	}
	m.btwSeq++
	seq := m.btwSeq
	harness, conn, connErr := m.selectedLLMProvider(btwConnectionSetting)
	st := &btwState{
		TaskID:     snap.Task.ID,
		Harness:    snap.Task.ActiveHarness,
		Connection: conn.Name,
		Question:   question,
		Loading:    true,
		Visible:    true,
		Seq:        seq,
	}
	if harness != "" {
		st.Harness = harness
	}
	if m.peerCard != nil {
		m.peerCard.Visible = false
	}
	m.btwByTask[snap.Task.ID] = st

	prompt := buildBtwPrompt(snap, question)
	opts := adapter.BtwOptions{
		Harness: snap.Task.ActiveHarness,
		Cwd:     snap.Task.Cwd,
		Model:   snap.Task.Model,
	}
	runner := m.btwRunner
	if runner == nil {
		runner = adapter.RunBtw
	}
	taskID := snap.Task.ID

	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		var ans string
		err := connErr
		if err == nil {
			if conn.Name != "" {
				ans, err = conn.synthesize(ctx, prompt)
			} else if harness != "" {
				ans, _, err = runPrivateHarness(ctx, runner, harness, prompt, false)
			} else {
				ans, err = runner(ctx, opts, prompt)
			}
		}
		return btwResultMsg{
			taskID: taskID,
			seq:    seq,
			answer: ans,
			err:    err,
		}
	}
}

func renderBtwBox(st *btwState, width, maxBodyLines int, spin string) []string {
	if st == nil || !st.Visible {
		return nil
	}
	boxW := max(14, width-2)
	innerW := max(10, boxW-2)
	if maxBodyLines < 2 {
		maxBodyLines = 2
	}

	var bodyLines []string
	var scrollable bool
	var scrollNote string

	var allLines []string
	switch {
	case st.Loading:
		allLines = []string{styleMuted.Render(truncateDisplay(
			fmt.Sprintf("%s Answering without interrupting or polluting this session…", spin), innerW,
		))}
	case st.Err != "":
		for _, ln := range wrapPlain("✗ "+st.Err, innerW) {
			allLines = append(allLines, styleError.Render(ln))
		}
	default:
		ans := trimAssistantText(st.Answer)
		if ans == "" {
			allLines = []string{styleMuted.Render("(empty response)")}
		} else {
			rendered := renderMarkdownProse(ans, innerW)
			// Strip the 2-space prose margin inside the padded box so content sits flush.
			allLines = make([]string, 0, len(rendered))
			for _, ln := range rendered {
				allLines = append(allLines, strings.TrimPrefix(ln, "  "))
			}
		}
	}

	if total := len(allLines); total > maxBodyLines {
		scrollable = true
		maxScroll := total - maxBodyLines
		if st.Scroll < 0 {
			st.Scroll = 0
		}
		if st.Scroll > maxScroll {
			st.Scroll = maxScroll
		}
		end := min(total, st.Scroll+maxBodyLines)
		bodyLines = allLines[st.Scroll:end]
		scrollNote = fmt.Sprintf("lines %d–%d/%d · Ctrl+↑/↓ or wheel", st.Scroll+1, end, total)
	} else {
		st.Scroll = 0
		bodyLines = allLines
	}

	titleLeft := styleBrand.Render("◈ /btw") + styleDim.Render(" · ") + harnessStyle(st.Harness).Render(string(st.Harness))
	if st.Connection != "" {
		titleLeft = styleBrand.Render("◈ /btw") + styleDim.Render(" · ") + styleText.Render(catalogInsightLine(st.Connection, 40))
	}
	if lipgloss.Width(titleLeft) > innerW {
		titleLeft = truncateDisplay(titleLeft, innerW)
	}
	var titleHint string
	if st.Loading {
		titleHint = styleRunBadge.Render(spin + " thinking…")
	} else if scrollable {
		titleHint = styleDim.Render("Esc dismiss · /btw copy · Ctrl+↑/↓")
	} else {
		titleHint = styleDim.Render("Esc dismiss · /btw copy")
	}
	headerRow := titleLeft
	if gap := innerW - lipgloss.Width(titleLeft) - lipgloss.Width(titleHint); gap >= 2 {
		headerRow = titleLeft + strings.Repeat(" ", gap) + titleHint
	} else if shortHint := styleDim.Render("Esc close"); innerW-lipgloss.Width(titleLeft)-lipgloss.Width(shortHint) >= 2 {
		gap2 := innerW - lipgloss.Width(titleLeft) - lipgloss.Width(shortHint)
		headerRow = titleLeft + strings.Repeat(" ", gap2) + shortHint
	}

	var rows []string
	rows = append(rows, headerRow)
	qWrapped := wrapPlain("Q: "+st.Question, innerW)
	if len(qWrapped) > 2 {
		qWrapped = qWrapped[:2]
		qWrapped[1] = truncateDisplay(qWrapped[1], max(6, innerW-1)) + "…"
	}
	for _, ql := range qWrapped {
		rows = append(rows, styleMuted.Render(ql))
	}
	rows = append(rows, styleDivider.Render(strings.Repeat("─", innerW)))
	rows = append(rows, bodyLines...)
	if scrollNote != "" {
		rows = append(rows, styleDim.Render(truncateDisplay(scrollNote, innerW)))
	}

	box := styleBtwBox.Width(boxW).Render(strings.Join(rows, "\n"))
	return strings.Split(box, "\n")
}
