package core

import (
	"strings"
	"time"
	"unicode"
)

type HQTopicStatus string

const (
	HQTopicActive  HQTopicStatus = "active"
	HQTopicBlocked HQTopicStatus = "blocked"
	HQTopicParked  HQTopicStatus = "parked"
	HQTopicDone    HQTopicStatus = "done"
)

func ParseHQTopicStatus(s string) (HQTopicStatus, bool) {
	switch status := HQTopicStatus(strings.ToLower(strings.TrimSpace(s))); status {
	case HQTopicActive, HQTopicBlocked, HQTopicParked, HQTopicDone:
		return status, true
	default:
		return "", false
	}
}

func NormalizeHQTopicSlug(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), "-")
}

type HQTopic struct {
	ProjectRoot   string        `json:"project_root"`
	Slug          string        `json:"slug"`
	Title         string        `json:"title"`
	Status        HQTopicStatus `json:"status"`
	Summary       string        `json:"summary"`
	NextStep      string        `json:"next_step"`
	Decisions     []string      `json:"decisions"`
	OpenQuestions []string      `json:"open_questions"`
	Refs          []string      `json:"refs"`
	Keywords      []string      `json:"keywords"`
	TaskIDs       []string      `json:"task_ids"`
	EntryCount    int           `json:"entry_count"`
	CreatedAt     time.Time     `json:"created_at"`
	UpdatedAt     time.Time     `json:"updated_at"`
}

type HQTopicPatch struct {
	ProjectRoot      string         `json:"project_root,omitempty"`
	Slug             string         `json:"slug"`
	Title            *string        `json:"title,omitempty"`
	Status           *HQTopicStatus `json:"status,omitempty"`
	Summary          *string        `json:"summary,omitempty"`
	NextStep         *string        `json:"next_step,omitempty"`
	AddDecisions     []string       `json:"add_decisions,omitempty"`
	SetDecisions     []string       `json:"set_decisions,omitempty"`
	ReplaceDecisions bool           `json:"replace_decisions,omitempty"`
	AddQuestions     []string       `json:"add_questions,omitempty"`
	SetQuestions     []string       `json:"set_questions,omitempty"`
	ReplaceQuestions bool           `json:"replace_questions,omitempty"`
	AddRefs          []string       `json:"add_refs,omitempty"`
	SetRefs          []string       `json:"set_refs,omitempty"`
	ReplaceRefs      bool           `json:"replace_refs,omitempty"`
	AddKeywords      []string       `json:"add_keywords,omitempty"`
	SetKeywords      []string       `json:"set_keywords,omitempty"`
	ReplaceKeywords  bool           `json:"replace_keywords,omitempty"`
	LinkTaskIDs      []string       `json:"link_task_ids,omitempty"`
}

type HQTopicEntry struct {
	ID          int64     `json:"id"`
	ProjectRoot string    `json:"project_root"`
	TopicSlug   string    `json:"topic_slug"`
	Kind        string    `json:"kind"`
	TaskID      string    `json:"task_id,omitempty"`
	Actor       string    `json:"actor,omitempty"`
	Summary     string    `json:"summary"`
	Details     string    `json:"details,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

type HQSearchHit struct {
	Topic     HQTopic        `json:"topic"`
	Entries   []HQTopicEntry `json:"entries"`
	MatchNote string         `json:"match_note"`
}

const (
	HQRootPrefix        = "hq.root."
	HQRetiredPrefix     = "hq.retired."
	HQNeedsPromptPrefix = "hq.needs_prompt."
	HQPromotedAtPrefix  = "hq.promoted_at."
	LegacyHQRootPrefix  = "desk.root."
)

const legacyTopicsPromptStart = "<ADDITIONAL_METADATA>\n" +
	"DXH provides optional project Topics. For substantial ongoing work, reuse or create a topic with `dxh topics set <slug> --summary \"...\" --next \"...\"`. Record meaningful decisions or milestones with `dxh topics log <slug> \"...\"`. Skip routine questions and small tasks.\n"

const legacyTopicsPromptWithCronStart = legacyTopicsPromptStart +
	"For recurring or scheduled work that should persist across sessions and reloads, use `dxh cron add` (or the `dxh_cron_*` MCP tools) rather than any in-session timer.\n"

const topicsPromptStart = "<ADDITIONAL_METADATA>\n" +
	"DXH monitors and summarizes project Topics automatically in the background (use `dxh topics search <query>` to look up older project context).\n" +
	"For recurring or scheduled work that should persist across sessions and reloads, use `dxh cron add` (or the `dxh_cron_*` MCP tools) rather than any in-session timer.\n"

const topicsPromptEnd = "</ADDITIONAL_METADATA>\n\n"

const cronAssistPromptStart = "<ADDITIONAL_METADATA>\n" +
	"DXH /cron assistant: the user wants to schedule recurring or deferred work using DXH's persistent cron scheduler (NOT any harness-internal or in-session timer).\n" +
	"1. Look around read-only first if the request is brief or references repo files, scripts, topics, or sessions (`dxh sessions`, `dxh read`, git, files) so you can craft a concrete, self-contained prompt that clearly states what to check on each run.\n" +
	"2. Do NOT create or modify the cron job yet. Present a concise proposed job summary (Name, Schedule + human-readable cadence, Timezone, Session mode — default `reuse` so one session carries context across runs, or `fresh` if stateless is better — Topic if relevant, and the full proposed Prompt) and ask the user to confirm or tweak it.\n" +
	"3. Once the user confirms, create it with `dxh_cron_add` (or `dxh cron add` CLI if MCP tools are unavailable).\n"

const TopicsInstructions = topicsPromptStart + topicsPromptEnd

// HQInstructions is kept for compatibility with the HQ clients.
const HQInstructions = TopicsInstructions

func TopicsPromptPrefix(index string) string {
	if index == "" {
		return TopicsInstructions
	}
	// Topic text may contain literal metadata delimiters.
	index = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(index)
	return topicsPromptStart + "<PROJECT_TOPICS>\n" + index + "\n</PROJECT_TOPICS>\n" + topicsPromptEnd
}

func CronAssistPromptPrefix(context string) string {
	if strings.TrimSpace(context) == "" {
		return cronAssistPromptStart + topicsPromptEnd
	}
	context = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(strings.TrimSpace(context))
	return cronAssistPromptStart + "<CRON_CONTEXT>\n" + context + "\n</CRON_CONTEXT>\n" + topicsPromptEnd
}

func HQPromptPrefix(index string) string {
	return TopicsPromptPrefix(index)
}

// StripTopicsPromptPrefix removes DXH-generated metadata prefixes (Topics and /cron assistant) from a prompt.
func StripTopicsPromptPrefix(text string) string {
	for {
		stripped := stripOneDXHPromptPrefix(text)
		if stripped == text {
			return text
		}
		text = stripped
	}
}

func stripOneDXHPromptPrefix(text string) string {
	for _, start := range []string{topicsPromptStart, legacyTopicsPromptWithCronStart, legacyTopicsPromptStart} {
		rest, ok := strings.CutPrefix(text, start)
		if !ok {
			continue
		}
		if body, ok := strings.CutPrefix(rest, topicsPromptEnd); ok {
			return body
		}
		if strings.HasPrefix(rest, "<PROJECT_TOPICS>\n") {
			if _, body, ok := strings.Cut(rest, "\n</PROJECT_TOPICS>\n"+topicsPromptEnd); ok {
				return body
			}
		}
	}
	if rest, ok := strings.CutPrefix(text, cronAssistPromptStart); ok {
		if body, ok := strings.CutPrefix(rest, topicsPromptEnd); ok {
			return body
		}
		if strings.HasPrefix(rest, "<CRON_CONTEXT>\n") {
			if _, body, ok := strings.Cut(rest, "\n</CRON_CONTEXT>\n"+topicsPromptEnd); ok {
				return body
			}
		}
	}
	return text
}
