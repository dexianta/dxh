package discover

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

type trackedSubagent struct {
	id         string
	role       string
	typ        string
	transcript string
	killed     bool
	order      int
}

// DiscoverAgySubagents parses an agy parent transcript.jsonl to find child subagents
// spawned via invoke_subagent or reported by manage_subagents, and probes each child's
// own transcript.jsonl for live running/done status and current tool activity.
func DiscoverAgySubagents(parentTranscriptPath string) []core.SubagentInfo {
	if parentTranscriptPath == "" {
		return nil
	}
	refs := parseAgySubagentRefs(parentTranscriptPath)
	if len(refs) == 0 {
		return nil
	}
	return ProbeAgySubagents(refs)
}

// ProbeAgySubagents refreshes live status & current tool activity for each subagent
// by reading only the tail of its own transcript.jsonl (cheap os.Stat + 64KB tail).
func ProbeAgySubagents(subs []core.SubagentInfo) []core.SubagentInfo {
	if len(subs) == 0 {
		return nil
	}
	out := make([]core.SubagentInfo, 0, len(subs))
	for _, s := range subs {
		tr := s.Transcript
		if tr == "" && s.ID != "" {
			tr = LocateTranscript(core.HarnessAgy, s.ID)
		}
		s.Transcript = tr
		if tr != "" {
			status, activity, updated := probeAgySubagentTranscript(tr)
			if status != "" {
				s.Status = status
			}
			if activity != "" {
				s.Activity = activity
			}
			if !updated.IsZero() {
				s.UpdatedAt = updated
			}
		}
		if s.Status == "" {
			s.Status = "idle"
		}
		if s.Role == "" {
			if s.Type != "" {
				s.Role = s.Type
			} else {
				s.Role = shortID(s.ID)
			}
		}
		out = append(out, s)
	}
	return out
}

func parseAgySubagentRefs(path string) []core.SubagentInfo {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	type pendingInvoke struct {
		role string
		typ  string
	}

	var pending []pendingInvoke
	byID := make(map[string]*trackedSubagent)
	var orderList []*trackedSubagent
	seq := 0

	upsert := func(id, role, typ, tr string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		tr = strings.TrimPrefix(strings.TrimSpace(tr), "file://")
		if cur, ok := byID[id]; ok {
			cur.killed = false
			if role != "" {
				cur.role = role
			}
			if typ != "" {
				cur.typ = typ
			}
			if tr != "" {
				cur.transcript = tr
			}
			return
		}
		seq++
		t := &trackedSubagent{
			id:         id,
			role:       role,
			typ:        typ,
			transcript: tr,
			order:      seq,
		}
		byID[id] = t
		orderList = append(orderList, t)
	}

	br := bufio.NewReaderSize(f, 512*1024)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			var row struct {
				Type      string `json:"type"`
				Content   string `json:"content"`
				ToolCalls []struct {
					Name string          `json:"name"`
					Args json.RawMessage `json:"args"`
				} `json:"tool_calls"`
			}
			if json.Unmarshal(line, &row) == nil {
				switch row.Type {
				case "PLANNER_RESPONSE":
					for _, tc := range row.ToolCalls {
						switch tc.Name {
						case "invoke_subagent":
							role, typ := parseInvokeSubagentArgs(tc.Args)
							pending = append(pending, pendingInvoke{role: role, typ: typ})
						case "send_message":
							// Sending a message to a previously stopped subagent revives it in agy.
							if rec := parseSendMessageRecipient(tc.Args); rec != "" {
								if t, ok := byID[rec]; ok {
									t.killed = false
								} else if tr := LocateTranscript(core.HarnessAgy, rec); tr != "" {
									upsert(rec, "", "", tr)
								}
							}
						case "manage_subagents":
							action, ids := parseManageSubagentsArgs(tc.Args)
							switch action {
							case "kill_all":
								for _, t := range byID {
									t.killed = true
								}
							case "kill":
								for _, id := range ids {
									if t, ok := byID[id]; ok {
										t.killed = true
									}
								}
							}
						}
					}

				case "SYSTEM_MESSAGE":
					// Server restart stops all previously spawned subagents (until revived).
					if strings.Contains(strings.ToLower(row.Content), "all your subagents and background tasks have been stopped") {
						for _, t := range byID {
							t.killed = true
						}
					}

				case "GENERIC":
					// 1. Output of invoke_subagent: "Created the following subagent:\n{...}"
					if idx := strings.Index(row.Content, "Created the following subagent:"); idx >= 0 {
						rest := row.Content[idx:]
						if jStart := strings.IndexByte(rest, '{'); jStart >= 0 {
							dec := json.NewDecoder(strings.NewReader(rest[jStart:]))
							var created struct {
								ConversationID string `json:"conversationId"`
								LogAbsoluteURI string `json:"logAbsoluteUri"`
							}
							if dec.Decode(&created) == nil && created.ConversationID != "" {
								var role, typ string
								if len(pending) > 0 {
									role = pending[0].role
									typ = pending[0].typ
									pending = pending[1:]
								}
								upsert(created.ConversationID, role, typ, created.LogAbsoluteURI)
							}
						}
					}

					// 2. Output of manage_subagents list: "You have N active subagent(s):\n[...]"
					if idx := strings.Index(row.Content, "active subagent(s):"); idx >= 0 {
						rest := row.Content[idx:]
						if jStart := strings.IndexByte(rest, '['); jStart >= 0 {
							dec := json.NewDecoder(strings.NewReader(rest[jStart:]))
							var listed []struct {
								Role           string `json:"role"`
								Type           string `json:"type"`
								ConversationID string `json:"conversationId"`
								Transcript     string `json:"transcript"`
							}
							if dec.Decode(&listed) == nil {
								for _, item := range listed {
									upsert(item.ConversationID, item.Role, item.Type, item.Transcript)
								}
							}
						}
					}
				}
			}
		}
		if err != nil {
			break
		}
	}

	var out []core.SubagentInfo
	for _, t := range orderList {
		if t.killed {
			continue
		}
		out = append(out, core.SubagentInfo{
			ID:         t.id,
			Role:       t.role,
			Type:       t.typ,
			Transcript: t.transcript,
		})
	}
	return out
}

func parseInvokeSubagentArgs(raw json.RawMessage) (role, typ string) {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return "", ""
	}
	if v, ok := m["Role"].(string); ok {
		role = strings.TrimSpace(unquoteJSONArg(v))
	}
	if v, ok := m["TypeName"].(string); ok {
		typ = strings.TrimSpace(unquoteJSONArg(v))
	}
	return role, typ
}

func parseSendMessageRecipient(raw json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	if v, ok := m["Recipient"].(string); ok {
		return strings.TrimSpace(unquoteJSONArg(v))
	}
	return ""
}

func parseManageSubagentsArgs(raw json.RawMessage) (action string, ids []string) {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return "", nil
	}
	if v, ok := m["Action"].(string); ok {
		action = strings.ToLower(strings.TrimSpace(unquoteJSONArg(v)))
	}
	switch v := m["ConversationIds"].(type) {
	case []any:
		for _, it := range v {
			if s, ok := it.(string); ok {
				if id := strings.TrimSpace(unquoteJSONArg(s)); id != "" {
					ids = append(ids, id)
				}
			}
		}
	case string:
		var parsed []string
		if json.Unmarshal([]byte(v), &parsed) == nil {
			for _, id := range parsed {
				if id = strings.TrimSpace(id); id != "" {
					ids = append(ids, id)
				}
			}
		}
	}
	return action, ids
}

// probeAgySubagentTranscript inspects the tail of a subagent's transcript.jsonl
// to report its live status ("running"|"done"|"idle"|"error") and a crisp 1-line activity summary.
func probeAgySubagentTranscript(path string) (status string, activity string, modTime time.Time) {
	st, err := os.Stat(path)
	if err != nil {
		return "idle", "", time.Time{}
	}
	modTime = st.ModTime()
	age := time.Since(modTime)

	lines := readTailLines(path, 65536, 24)
	if len(lines) == 0 {
		if age < 30*time.Second {
			return "running", "starting…", modTime
		}
		return "idle", "", modTime
	}

	var parsed []agyActivityRow
	for _, ln := range lines {
		var r agyActivityRow
		if json.Unmarshal(ln, &r) == nil && r.Type != "" {
			parsed = append(parsed, r)
		}
	}
	if len(parsed) == 0 {
		if age < 20*time.Second {
			return "running", "working…", modTime
		}
		return "idle", "", modTime
	}

	// Scan recent parsed entries to capture latest tool call & step progress.
	latestTool := ""
	latestStepSummary := ""
	for _, r := range parsed {
		for _, tc := range r.ToolCalls {
			if tc.Name == "update_steps" {
				if steps := ParseStepsFromArgs(tc.Args); len(steps) > 0 {
					done := 0
					active := ""
					for _, sp := range steps {
						if sp.Status == "done" {
							done++
						} else if sp.Status == "in_progress" && active == "" {
							active = sp.Title
						}
					}
					if active != "" {
						latestStepSummary = fmt.Sprintf("%d/%d · %s", done, len(steps), active)
					} else {
						latestStepSummary = fmt.Sprintf("%d/%d steps", done, len(steps))
					}
				}
				continue
			}
			if tc.Name != "" {
				arg := summarizeToolArgs(tc.Args)
				if arg != "" && (strings.Contains(arg, "/") || strings.Contains(arg, "\\")) && tc.Name != "run_command" {
					arg = filepath.Base(arg)
				}
				if arg != "" {
					latestTool = tc.Name + " " + core.OneLine(arg, 44)
				} else {
					latestTool = tc.Name
				}
			}
		}
	}

	last := parsed[len(parsed)-1]
	lastStatus := strings.ToUpper(strings.TrimSpace(last.Status))

	// Final completed planner response with no tool calls -> subagent finished its turn
	// unless it is waiting on a non-daemon background shell task.
	if last.Type == "PLANNER_RESPONSE" && lastStatus == "DONE" && len(last.ToolCalls) == 0 && strings.TrimSpace(last.Content) != "" {
		if ok, bgNote := detectAgyPendingBgTask(parsed, age); ok {
			return "running", bgNote, modTime
		}
		return "done", core.OneLine(CleanUserPrompt(last.Content), 54), modTime
	}
	if (lastStatus == "ERROR" || lastStatus == "CANCELLED" || lastStatus == "CANCELED") && age > 10*time.Second {
		return "error", core.OneLine(last.Content, 50), modTime
	}
	if last.Type == "PLANNER_RESPONSE" && len(last.ToolCalls) > 0 {
		act := latestTool
		if act == "" {
			act = last.ToolCalls[len(last.ToolCalls)-1].Name
		}
		if age > toolExecStaleAfter {
			return "idle", act, modTime
		}
		return "running", act, modTime
	}
	if last.Type == "USER_INPUT" || last.Type == "SYSTEM_MESSAGE" || last.Type == "CHECKPOINT" || last.Type == "GENERIC" || (lastStatus != "" && lastStatus != "DONE") {
		stale := llmWaitStaleAfter
		if lastStatus != "" && lastStatus != "DONE" {
			stale = toolExecStaleAfter
		}
		if age > stale {
			return "idle", latestStepSummary, modTime
		}
		act := latestTool
		if latestStepSummary != "" {
			act = latestStepSummary
		}
		if act == "" {
			act = "thinking…"
		}
		return "running", act, modTime
	}
	return "idle", latestStepSummary, modTime
}

func readTailLines(path string, maxBytes int64, maxLines int) [][]byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil || st.Size() == 0 {
		return nil
	}
	start := st.Size() - maxBytes
	if start < 0 {
		start = 0
	}
	if _, err := f.Seek(start, 0); err != nil {
		return nil
	}
	buf, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil && len(buf) == 0 {
		return nil
	}
	if start > 0 {
		// Discard partial first line when seeking into the middle of the file.
		if nl := strings.IndexByte(string(buf), '\n'); nl >= 0 {
			buf = buf[nl+1:]
		}
	}
	rawLines := strings.Split(strings.TrimRight(string(buf), "\r\n"), "\n")
	var out [][]byte
	for _, s := range rawLines {
		s = strings.TrimSpace(s)
		if s != "" {
			out = append(out, []byte(s))
		}
	}
	if len(out) > maxLines {
		out = out[len(out)-maxLines:]
	}
	return out
}
