package manager

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/cron"
)

// parseCronAssistSentence extracts the natural-language request from a user prompt
// starting with "/cron <sentence>" or "/schedule <sentence>".
func parseCronAssistSentence(text string) (string, bool) {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "/") {
		return "", false
	}
	i := strings.IndexFunc(trimmed, unicode.IsSpace)
	if i < 0 {
		return "", false
	}
	cmd := strings.ToLower(trimmed[1:i])
	if cmd != "cron" && cmd != "schedule" {
		return "", false
	}
	rest := strings.TrimSpace(trimmed[i:])
	if rest == "" {
		return "", false
	}
	return rest, true
}

// cronAssistWireLocked wraps a `/cron <sentence>` or `/schedule <sentence>` turn with
// DXH-generated scheduling instructions and parsed hints so the active agent inspects
// the project read-only, proposes a self-contained job for user confirmation, and never
// triggers a harness-native "/cron unknown skill" error (byte 0 on the wire is
// `<ADDITIONAL_METADATA>`, while the stored timeline keeps the user's clean text).
func (m *Manager) cronAssistWireLocked(mt *managedTask, text string) string {
	sentence, ok := parseCronAssistSentence(text)
	if !ok {
		return text
	}
	draft := cron.ParseNatural(sentence)
	var lines []string
	if loc := time.Now().Location().String(); loc != "" {
		lines = append(lines, "Host local timezone: "+loc)
	}
	if draft.Matched {
		hint := draft.Schedule
		if draft.ScheduleDesc != "" {
			hint += " (" + draft.ScheduleDesc + ")"
		}
		lines = append(lines, "Parsed schedule hint: "+hint)
	}
	if draft.Timezone != "" {
		lines = append(lines, "Parsed timezone hint: "+draft.Timezone)
	}
	if mt.task.PermissionMode == core.PermAsk {
		lines = append(lines, `Permission constraint: this session is in ask mode, so any job it creates must use permission="ask".`)
	}
	if project := HQProjectRoot(mt.task.Cwd); project != "" {
		jobs := m.CronList(project)
		if len(jobs) > 0 {
			lines = append(lines, "Existing scheduled jobs in this project (avoid duplicates or offer to update one):")
			limit := min(len(jobs), 8)
			for _, job := range jobs[:limit] {
				state := "enabled"
				if !job.Enabled {
					state = "paused"
				}
				tz := ""
				if job.Timezone != "" {
					tz = " [" + job.Timezone + "]"
				}
				name := strings.TrimSpace(job.Name)
				if name == "" {
					name = job.ID
				}
				lines = append(lines, fmt.Sprintf("- [%s] %s (%s) · %s%s", state, core.OneLine(name, 48), job.ID, job.Schedule, tz))
			}
			if len(jobs) > limit {
				lines = append(lines, fmt.Sprintf("- ...and %d more (use dxh_cron_list to inspect all)", len(jobs)-limit))
			}
		}
	}
	return core.CronAssistPromptPrefix(strings.Join(lines, "\n")) + text
}
