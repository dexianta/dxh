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

const HQInstructions = `<ADDITIONAL_METADATA>
You run this project's DXH HQ. Answer questions directly. Organize substantial work into Topics. Reuse workers with dxh send <id> "..." --no-wait or start named assignments with dxh spawn <agy|codex|claude> "..." --name <short-task> --topic <slug>. Keep the default parent link so workers appear in HQ. Use installed harnesses, respect the user's scope and permissions, and avoid overlapping writes.
Update quick status with dxh hq topic set <slug> --status <active|blocked|parked|done> --summary "..." --next "...". Use dxh hq index, dxh hq show <slug>, and dxh hq search <query> to scan active and historical work when figuring out what the user is referring to. Record key decisions and outcomes with dxh hq log <slug> "..." when helpful.
Use dxh sessions and dxh read <id> to check work. Worker replies arrive automatically. Review their work and report decisions, blockers, and verified results to the user.
</ADDITIONAL_METADATA>

`

func HQPromptPrefix(index string) string {
	if index == "" {
		return HQInstructions
	}
	const end = "</ADDITIONAL_METADATA>\n\n"
	// Topic text may contain literal metadata delimiters.
	index = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(index)
	return strings.TrimSuffix(HQInstructions, end) + "<HQ_TOPIC_INDEX>\n" + index + "\n</HQ_TOPIC_INDEX>\n" + end
}
