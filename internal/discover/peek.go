package discover

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// PeekData holds zero-token live context extracted from a session's native transcript
// for the Catalog's right-side Live Peek pane and 1-line inbox summary.
type PeekData struct {
	Model            string
	Effort           string
	Steps            []core.StepItem
	Subagents        []core.SubagentInfo
	RunningSubagents int
	LastUser         string
	LastAssistant    string
	NeedsReply       bool
	Summary          string
	UpdatedAt        time.Time
}

// FormatSubagentsOneLine builds a crisp 1-line summary of active subagents, e.g.
// "2 subagents · #4 Phase A (edit_file), #5a UNFPA (run_command)".
func FormatSubagentsOneLine(subs []core.SubagentInfo) (int, string) {
	var running []core.SubagentInfo
	for _, s := range subs {
		if s.Status == "running" {
			running = append(running, s)
		}
	}
	if len(running) == 0 {
		return 0, ""
	}
	noun := "subagents"
	if len(running) == 1 {
		noun = "subagent"
	}
	var parts []string
	for i, s := range running {
		if i >= 2 {
			parts = append(parts, fmt.Sprintf("+%d more", len(running)-2))
			break
		}
		item := core.OneLine(s.Role, 22)
		if act := strings.TrimSpace(s.Activity); act != "" && act != "working…" {
			// Take just the leading tool/verb for compactness.
			fields := strings.Fields(act)
			if len(fields) > 0 {
				item += " (" + core.OneLine(fields[0], 16) + ")"
			}
		}
		parts = append(parts, item)
	}
	return len(running), fmt.Sprintf("%d %s · %s", len(running), noun, strings.Join(parts, ", "))
}

// DetectNeedsReply reports true when the assistant's latest message clearly ends by asking
// the user a question (e.g. "Want me to implement per-page or per-Supertable?").
func DetectNeedsReply(lastAssistant string) bool {
	s := strings.TrimSpace(lastAssistant)
	if s == "" {
		return false
	}
	lines := strings.Split(s, "\n")
	inCode := false
	var lastNonEmpty string
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "```") {
			inCode = !inCode
			continue
		}
		if inCode || t == "" {
			continue
		}
		lastNonEmpty = t
	}
	if lastNonEmpty == "" {
		return false
	}
	cleaned := strings.TrimRight(lastNonEmpty, ` )"'*_`+"`")
	return strings.HasSuffix(cleaned, "?") || strings.HasSuffix(cleaned, "？")
}

// ExtractQuestionOrTakeaway returns a compact, human-readable 1-line summary from an
// assistant message (preferring the trailing question when the agent is asking for a decision).
func ExtractQuestionOrTakeaway(lastAssistant string) string {
	s := strings.TrimSpace(lastAssistant)
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	inCode := false
	var proseLines []string
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "```") {
			inCode = !inCode
			continue
		}
		if inCode || t == "" || strings.HasPrefix(t, "---") || strings.HasPrefix(t, "|") {
			continue
		}
		t = strings.TrimLeft(t, "#*-•> ")
		t = stripMarkdownLinks(t)
		t = strings.ReplaceAll(t, "**", "")
		t = strings.ReplaceAll(t, "~~", "")
		t = strings.ReplaceAll(t, "`", "")
		t = strings.TrimSpace(t)
		if t != "" {
			proseLines = append(proseLines, t)
		}
	}
	if len(proseLines) == 0 {
		return ""
	}
	// If the final line asks a question, surface that question directly!
	last := proseLines[len(proseLines)-1]
	cleanedLast := strings.TrimRight(last, ` )"'*_`)
	if strings.HasSuffix(cleanedLast, "?") || strings.HasSuffix(cleanedLast, "？") {
		// Trim to the last sentence if the paragraph has multiple sentences before the question.
		if idx := strings.LastIndex(last[:max(0, len(last)-2)], ". "); idx >= 0 && idx+2 < len(last) {
			last = strings.TrimSpace(last[idx+2:])
		}
		return core.OneLine(last, 96)
	}
	// Otherwise prefer the opening takeaway line (skipping filler like "Done —" is fine, keep concise).
	return core.OneLine(proseLines[0], 96)
}

func stripMarkdownLinks(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '[' {
			closeB := strings.IndexByte(s[i+1:], ']')
			if closeB >= 0 && i+1+closeB+1 < len(s) && s[i+1+closeB+1] == '(' {
				closeP := strings.IndexByte(s[i+1+closeB+2:], ')')
				if closeP >= 0 {
					b.WriteString(s[i+1 : i+1+closeB])
					i = i + 1 + closeB + 2 + closeP + 1
					continue
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// BuildOneLineSummary computes a zero-token 1-line status summary from live steps, subagents, and last assistant reply.
func BuildOneLineSummary(steps []core.StepItem, subagents []core.SubagentInfo, lastAssistant string, isRunning bool) string {
	if runningSubs, subLine := FormatSubagentsOneLine(subagents); runningSubs > 0 {
		return subLine
	}
	if isRunning && len(steps) > 0 {
		done := 0
		activeTitle := ""
		for _, sp := range steps {
			if sp.Status == "done" {
				done++
			} else if sp.Status == "in_progress" && activeTitle == "" {
				activeTitle = sp.Title
			}
		}
		if activeTitle != "" {
			return core.OneLine(fmt.Sprintf("%d/%d · %s", done, len(steps), activeTitle), 96)
		}
	}
	return ExtractQuestionOrTakeaway(lastAssistant)
}

// QuickTailPeek reads a bounded transcript tail for the last exchange and activity.
func QuickTailPeek(h core.Harness, path string) PeekData {
	if path == "" {
		return PeekData{}
	}
	var out PeekData
	if st, err := os.Stat(path); err == nil {
		out.UpdatedAt = st.ModTime()
	}
	maxBytes, maxLines := int64(65536), 40
	if h == core.HarnessCodex {
		maxBytes, maxLines = 512*1024, 160
	}
	lines := readTailLines(path, maxBytes, maxLines)
	if len(lines) == 0 {
		return out
	}

	switch h {
	case core.HarnessAgy:
		for _, ln := range lines {
			var row struct {
				Type      string `json:"type"`
				Model     string `json:"model"`
				Content   string `json:"content"`
				ToolCalls []struct {
					Name string          `json:"name"`
					Args json.RawMessage `json:"args"`
				} `json:"tool_calls"`
			}
			if json.Unmarshal(ln, &row) != nil {
				continue
			}
			switch row.Type {
			case "USER_INPUT":
				if txt := CleanUserPrompt(row.Content); txt != "" {
					out.LastUser = txt
					out.LastAssistant = "" // never pair a new prompt with a previous turn's answer
					out.Steps = nil
				}
			case "PLANNER_RESPONSE":
				if strings.TrimSpace(row.Model) != "" {
					out.Model = strings.TrimSpace(row.Model)
				}
				for _, tc := range row.ToolCalls {
					if tc.Name == "update_steps" {
						if steps := ParseStepsFromArgs(tc.Args); len(steps) > 0 {
							out.Steps = steps
						}
					}
				}
				if txt := strings.TrimSpace(row.Content); txt != "" {
					out.LastAssistant = txt
				}
			}
		}

	case core.HarnessCodex:
		for _, ln := range lines {
			var row struct {
				Type    string `json:"type"`
				Payload struct {
					Type    string          `json:"type"`
					Role    string          `json:"role"`
					Content json.RawMessage `json:"content"`
				} `json:"payload"`
			}
			if json.Unmarshal(ln, &row) != nil || row.Type != "response_item" || row.Payload.Type != "message" {
				continue
			}
			switch row.Payload.Role {
			case "user":
				if prompt := CleanUserPrompt(extractTextArray(row.Payload.Content)); prompt != "" {
					out.LastUser = prompt
					out.LastAssistant = ""
				}
			case "assistant":
				if text := extractTextArray(row.Payload.Content); text != "" {
					out.LastAssistant = text
				}
			}
		}
	case core.HarnessClaude:
		for _, ln := range lines {
			var row struct {
				Type                      string          `json:"type"`
				IsMeta                    bool            `json:"isMeta"`
				IsSidechain               bool            `json:"isSidechain"`
				IsCompactSummary          bool            `json:"isCompactSummary"`
				IsVisibleInTranscriptOnly bool            `json:"isVisibleInTranscriptOnly"`
				Message                   json.RawMessage `json:"message"`
			}
			if json.Unmarshal(ln, &row) != nil || claudeRowHidden(row.IsMeta, row.IsSidechain, row.IsCompactSummary, row.IsVisibleInTranscriptOnly) {
				continue
			}
			switch row.Type {
			case "user":
				if txt := CleanUserPrompt(extractClaudeMessageText(row.Message)); txt != "" {
					out.LastUser = txt
					out.LastAssistant = "" // never pair a new prompt with a previous turn's answer
					out.Steps = nil
				}
			case "assistant":
				var msg struct {
					Model   string `json:"model"`
					Content []struct {
						Type  string          `json:"type"`
						Text  string          `json:"text"`
						Name  string          `json:"name"`
						Input json.RawMessage `json:"input"`
					} `json:"content"`
				}
				if json.Unmarshal(row.Message, &msg) == nil {
					if strings.TrimSpace(msg.Model) != "" {
						out.Model = strings.TrimSpace(msg.Model)
					}
					var parts []string
					for _, b := range msg.Content {
						if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
							parts = append(parts, strings.TrimSpace(b.Text))
						} else if b.Type == "tool_use" && b.Name == "TodoWrite" {
							if steps := ParseStepsFromArgs(b.Input); len(steps) > 0 {
								out.Steps = steps
							}
						}
					}
					if len(parts) > 0 {
						out.LastAssistant = strings.Join(parts, "\n")
					}
				}
			}
		}
	}

	out.NeedsReply = DetectNeedsReply(out.LastAssistant)
	out.Summary = BuildOneLineSummary(out.Steps, out.Subagents, out.LastAssistant, false)
	if out.Summary == "" && out.LastUser != "" {
		out.Summary = core.OneLine(out.LastUser, 96)
	}
	return out
}

// PeekSession loads full PeekData for the highlighted session in the Catalog's right-side Peek pane.
func PeekSession(ctx context.Context, s Session) PeekData {
	tr := s.Transcript
	if tr == "" && s.SessionID != "" {
		tr = LocateTranscript(s.Harness, s.SessionID)
	}

	var out PeekData
	if tr != "" && (s.Harness == core.HarnessAgy || s.Harness == core.HarnessClaude) {
		out = QuickTailPeek(s.Harness, tr)
		if s.Harness == core.HarnessAgy {
			out.Subagents = DiscoverAgySubagents(tr)
			out.RunningSubagents, _ = FormatSubagentsOneLine(out.Subagents)
		}
		// If tail 64KB didn't include LastUser (e.g. a long tool burst), do a bounded hydrate fallback.
		if out.LastUser == "" && out.LastAssistant == "" {
			hist := HydrateHistory(ctx, Session{Harness: s.Harness, SessionID: s.SessionID, Cwd: s.Cwd, Transcript: tr}, 24)
			fillPeekFromHistory(&out, hist)
		}
	} else if s.SessionID != "" {
		hist := HydrateHistory(ctx, s, 24)
		fillPeekFromHistory(&out, hist)
	}

	if out.Model == "" {
		out.Model = s.Model
	}
	if out.Effort == "" {
		out.Effort = s.Effort
	}
	isRunning := s.Status == "running" || out.RunningSubagents > 0
	out.NeedsReply = !isRunning && DetectNeedsReply(out.LastAssistant)
	out.Summary = BuildOneLineSummary(out.Steps, out.Subagents, out.LastAssistant, isRunning)
	if out.Summary == "" && out.LastUser != "" {
		out.Summary = core.OneLine(out.LastUser, 96)
	}
	return out
}

func fillPeekFromHistory(out *PeekData, hist []HistoryMessage) {
	for _, h := range hist {
		switch h.Role {
		case "user":
			if txt := CleanUserPrompt(h.Text); txt != "" {
				out.LastUser = txt
				out.LastAssistant = "" // never pair a new prompt with a previous turn's answer
				out.Steps = nil
			}
		case "assistant":
			if txt := strings.TrimSpace(h.Text); txt != "" {
				out.LastAssistant = txt
			}
		case "plan":
			if len(h.Steps) > 0 {
				out.Steps = h.Steps
			}
		}
	}
}

// RefreshSessionsFromDisk cheaply re-probes on-disk transcripts (os.Stat + tail read, zero
// subprocesses) for recent or active discovered sessions so the Catalog cockpit updates live
// when native agy/claude sessions or their child subagents progress, finish, or ask questions.
func RefreshSessionsFromDisk(sessions []Session) ([]Session, bool) {
	if len(sessions) == 0 {
		return sessions, false
	}
	out := make([]Session, len(sessions))
	copy(out, sessions)
	changed := false
	now := time.Now()

	for i := range out {
		s := &out[i]
		if s.Harness != core.HarnessAgy && s.Harness != core.HarnessClaude {
			continue
		}
		tr := s.Transcript
		if tr == "" && s.SessionID != "" {
			tr = LocateTranscript(s.Harness, s.SessionID)
			s.Transcript = tr
		}
		if tr == "" {
			continue
		}
		// Only poll sessions active/recent (<= 48h) so older transcripts incur zero I/O.
		if s.Status != "running" && s.RunningSubagents == 0 && !s.UpdatedAt.IsZero() && now.Sub(s.UpdatedAt) > 48*time.Hour {
			continue
		}
		st, err := os.Stat(tr)
		if err != nil {
			continue
		}
		// UpdatedAt is the last message's time, not the file's: Claude appends bookkeeping rows
		// (cost, session owner, last prompt) when a session is resumed or exits. So once this
		// refresh has read a transcript, only a change to the file itself warrants another read.
		fileNewer := st.ModTime().After(s.UpdatedAt.Add(500 * time.Millisecond))
		if !s.probedModTime.IsZero() {
			fileNewer = !st.ModTime().Equal(s.probedModTime)
		}
		needCheck := fileNewer || s.Status == "running" || s.RunningSubagents > 0
		if !needCheck {
			continue
		}

		prevStatus := s.Status
		prevSubs := s.RunningSubagents
		prevSummary := s.Summary
		prevPreview := s.PromptPreview
		prevNeedsReply := s.NeedsReply
		prevUpdated := s.UpdatedAt

		s.probedModTime = st.ModTime()

		newStatus := "idle"
		if prevStatus == "needs_input" {
			// Only the harness's own session list knows it's waiting on an approval: a transcript
			// can't tell that from idle, so keep it unless the session is visibly working again.
			newStatus = prevStatus
		}
		var bgNote string
		if active, actNote := ProbeTranscriptActivity(s.Harness, tr); active {
			newStatus = "running"
			if strings.HasPrefix(actNote, "Bg · ") {
				bgNote = actNote
			}
		}
		peek := QuickTailPeek(s.Harness, tr)
		needsReply := peek.NeedsReply
		if lp := previewPrompt(s.Harness, tr, peek.LastUser); lp != "" {
			s.PromptPreview = lp
		}
		if peek.Model != "" {
			s.Model = peek.Model
		}
		if s.Harness == core.HarnessAgy {
			if lastMsg := lastAgyMessageTime(tr); lastMsg.After(s.UpdatedAt) {
				s.UpdatedAt = lastMsg
			}
			subs := DiscoverAgySubagents(tr)
			s.Subagents = subs
			if n, subLine := FormatSubagentsOneLine(subs); n > 0 {
				s.RunningSubagents = n
				newStatus = "running"
				s.Summary = subLine
				for _, sa := range subs {
					if sa.Status == "running" && sa.UpdatedAt.After(s.UpdatedAt) {
						s.UpdatedAt = sa.UpdatedAt
					}
				}
			} else {
				s.RunningSubagents = 0
				if bgNote != "" {
					s.Summary = bgNote
				} else {
					s.Summary = BuildOneLineSummary(peek.Steps, subs, peek.LastAssistant, newStatus == "running")
				}
			}
		} else {
			// Read the transcript the way the catalog scan does, so both report the same last
			// message time and last answer. (Using the file's mtime here made an idle session's
			// time jump to whenever Claude last touched the file and back on the next scan, so a
			// dismissed or seen question kept coming back into NEEDS YOU.)
			lastAssistant := peek.LastAssistant
			if info := cachedClaudeSessionInfo(tr, st.ModTime(), st.Size()); info.ok {
				s.UpdatedAt = info.sess.UpdatedAt
				lastAssistant = info.lastAssistant
			}
			needsReply = DetectNeedsReply(lastAssistant)
			s.Summary = BuildOneLineSummary(peek.Steps, nil, lastAssistant, newStatus == "running")
		}
		s.Status = newStatus
		s.NeedsReply = newStatus == "idle" && needsReply

		if s.Status != prevStatus || s.RunningSubagents != prevSubs || s.Summary != prevSummary || s.PromptPreview != prevPreview || s.NeedsReply != prevNeedsReply || !s.UpdatedAt.Equal(prevUpdated) {
			changed = true
		}
	}
	return out, changed
}

// previewPrompt returns the catalog's one-line "last prompt" hint: the deep tail scan when it
// finds a prompt (the 64KB peek window often misses it behind long tool output), else the
// peek's own last user message.
func previewPrompt(h core.Harness, path, peekLastUser string) string {
	lp := LastUserPrompt(h, path)
	if lp == "" {
		lp = peekLastUser
	}
	return core.OneLine(lp, promptPreviewLimit)
}
