package work

import (
	"fmt"
	"net/url"
	"strings"
)

func todoSourceURL(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return ""
	}
	return raw
}

// BuildTodoScanPrompt returns a focused scan prompt tailored to the user's currently connected
// integrations so clicking "Scan" (or running an optional morning Cron job) checks real sources
// and proposes deduplicated, actionable todos via propose_todo.
func BuildTodoScanPrompt(reg *Registry) string {
	var sources []string
	if reg != nil {
		for _, st := range reg.Statuses() {
			if !st.Ready {
				continue
			}
			if st.AuthSupported && !st.Connected {
				continue
			}
			if st.Name == "web-search" {
				continue
			}
			if st.Description != "" {
				sources = append(sources, fmt.Sprintf("- %s (%s): %s", st.Label, st.Name, st.Description))
			} else {
				sources = append(sources, fmt.Sprintf("- %s (%s)", st.Label, st.Name))
			}
		}
	}

	var b strings.Builder
	b.WriteString("Scan my connected work tools for items that genuinely need my action or attention, and propose concise todos.\n\n")
	if len(sources) > 0 {
		b.WriteString("Connected sources to check:\n")
		b.WriteString(strings.Join(sources, "\n"))
		b.WriteString("\n\n")
	} else {
		b.WriteString("Check any available workspace files or notes for pending action items.\n\n")
	}
	b.WriteString("Steps:\n")
	b.WriteString("1. First call `dxh.list_todos(include_closed=True)` in Python to see existing open, done, and dismissed todos (never re-propose already-tracked or dismissed `source_key`s).\n")
	b.WriteString("2. Query the connected sources above using Python read calls (group related reads together). Focus on real action items waiting on me: pending approvals, direct mentions/questions, assigned tasks, upcoming meetings needing prep, or flagged issues. Skip FYI chatter and already-resolved items.\n")
	b.WriteString("3. For each actionable item, call `propose_todo` with:\n")
	b.WriteString("   - `title`: short, clear imperative action (under 80 chars)\n")
	b.WriteString("   - `source`: integration name (e.g. `vaca`, `markfile`, `slack`, `gmail`, `linear`)\n")
	b.WriteString("   - `source_key`: stable unique ID like `<source>:<kind>:<id>` so future scans deduplicate cleanly\n")
	b.WriteString("   - `detail`: concise 1-sentence context (who/what/when)\n")
	b.WriteString("   - `priority`: `high`, `normal`, or `low`\n")
	b.WriteString("   - `suggested_prompt`: self-contained prompt to execute or draft the next step if I click \"Do it\"\n")
	b.WriteString("4. Finish with a brief 2-3 sentence summary of what you checked and how many new todos you proposed.")
	return b.String()
}
