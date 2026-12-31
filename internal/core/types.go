package core

import (
	"encoding/json"
	"time"
)

// Version is the current dxh release version (overridable via -ldflags "-X github.com/dexianta/dxh/internal/core.Version=...").
var Version = "0.6.53"

// Harness identifies one of the supported coding-agent CLI backends.
type Harness string

const (
	HarnessAgy    Harness = "agy"
	HarnessCodex  Harness = "codex"
	HarnessClaude Harness = "claude"
	// HarnessWork identifies the built-in hand-rolled Go agent loop used in `dxh work` mode.
	HarnessWork Harness = "work"
)

func ParseHarness(s string) (Harness, bool) {
	switch Harness(s) {
	case HarnessAgy, HarnessCodex, HarnessClaude:
		return Harness(s), true
	default:
		return "", false
	}
}

// IsValidHarness reports whether h is any known harness including the built-in work agent loop.
func IsValidHarness(h Harness) bool {
	return h == HarnessAgy || h == HarnessCodex || h == HarnessClaude || h == HarnessWork
}

// TaskState is the unified attention state displayed in the TUI sidebar.
type TaskState string

const (
	StateIdle       TaskState = "idle"
	StateRunning    TaskState = "running"
	StateNeedsInput TaskState = "needs_input"
	StateError      TaskState = "error"
)

// PermissionMode controls whether tool/command permissions are auto-approved or prompt the user.
type PermissionMode string

const (
	PermAuto PermissionMode = "auto"
	PermAsk  PermissionMode = "ask"
)

// ProviderPermissions stores per-harness permission, sandbox, and safety guard defaults.
type ProviderPermissions struct {
	Harness         Harness        `json:"harness"`
	DefaultMode     PermissionMode `json:"default_mode"`
	NativeMode      string         `json:"native_mode,omitempty"`
	Sandbox         string         `json:"sandbox,omitempty"`
	SideEffectGuard bool           `json:"side_effect_guard"`
	UpdatedAt       time.Time      `json:"updated_at,omitempty"`
}

// Priority returns sort rank so tasks needing attention float to the top.
func (s TaskState) Priority() int {
	switch s {
	case StateNeedsInput:
		return 0
	case StateRunning:
		return 1
	case StateError:
		return 2
	default:
		return 3
	}
}

// Task is the top-level user-facing unit in dxh (independent of any single harness).
type Task struct {
	ID             string         `json:"id"`
	ParentTaskID   string         `json:"parent_task_id,omitempty"`
	Name           string         `json:"name"`
	CustomName     bool           `json:"custom_name,omitempty"`
	Cwd            string         `json:"cwd"`
	ActiveHarness  Harness        `json:"active_harness"`
	ActiveRunID    string         `json:"active_run_id"`
	Model          string         `json:"model,omitempty"`
	Effort         string         `json:"effort,omitempty"`
	PermissionMode PermissionMode `json:"permission_mode"`
	State          TaskState      `json:"state"`
	AttentionNote  string         `json:"attention_note,omitempty"`
	Archived       bool           `json:"archived"`
	ForkedFrom     *ForkedFrom    `json:"forked_from,omitempty"`
	PendingHandoff string         `json:"pending_handoff,omitempty"`
	// ModelPending marks a Model/Effort picked in this dxh that its harness hasn't been launched
	// with yet. Until it has, replies in the transcript (from another window or terminal on the
	// same session) don't override it.
	ModelPending bool      `json:"model_pending,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// ParkedItem is a self-contained Markdown discussion brief captured via /park
// that can be revisited later or delegated to any harness (agy, codex, claude).
type ParkedItem struct {
	ID             string    `json:"id"`
	Kind           string    `json:"kind,omitempty"` // "park" | "note"
	Title          string    `json:"title"`
	Note           string    `json:"note,omitempty"`
	Cwd            string    `json:"cwd"`
	Branch         string    `json:"branch,omitempty"`
	SourceHarness  Harness   `json:"source_harness,omitempty"`
	SourceTaskID   string    `json:"source_task_id,omitempty"`
	SourceNativeID string    `json:"source_native_id,omitempty"`
	SourceTitle    string    `json:"source_title,omitempty"`
	FilePath       string    `json:"file_path,omitempty"`
	Content        string    `json:"content"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// Run links a Task to a concrete native session ID inside one harness.
// A Task can own multiple Runs as the user switches between harnesses.
type Run struct {
	ID              string    `json:"id"`
	TaskID          string    `json:"task_id"`
	Harness         Harness   `json:"harness"`
	NativeSessionID string    `json:"native_session_id"`
	Cwd             string    `json:"cwd"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// InputKind distinguishes permission approvals from agent clarifying questions.
type InputKind string

const (
	InputKindPermission InputKind = "permission"
	InputKindQuestion   InputKind = "question"
)

// InputOption represents one selectable choice in a permission or question prompt.
type InputOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Kind        string `json:"kind,omitempty"` // allow_once | allow_always | deny | choice
}

// InputQuestion represents a single question inside a (possibly multi-question) prompt.
type InputQuestion struct {
	ID          string        `json:"id"`
	Header      string        `json:"header,omitempty"`
	Question    string        `json:"question"`
	Options     []InputOption `json:"options,omitempty"`
	MultiSelect bool          `json:"multi_select,omitempty"`
	AllowText   bool          `json:"allow_text,omitempty"`
}

// InputRequest is emitted when a harness pauses waiting for user approval or input.
type InputRequest struct {
	ID        string          `json:"id"`
	Kind      InputKind       `json:"kind"`
	Title     string          `json:"title"`
	Details   string          `json:"details,omitempty"`
	Options   []InputOption   `json:"options,omitempty"`
	Questions []InputQuestion `json:"questions,omitempty"`
	AllowTxt  bool            `json:"allow_text,omitempty"`
	RawMeta   json.RawMessage `json:"raw_meta,omitempty"`
}

// InputDecision is the user's answer to an InputRequest.
type InputDecision struct {
	RequestID string            `json:"request_id"`
	Action    string            `json:"action"` // allow_once | allow_always | deny | cancel | answer
	OptionID  string            `json:"option_id,omitempty"`
	Text      string            `json:"text,omitempty"`
	Answers   map[string]string `json:"answers,omitempty"` // keyed by InputQuestion.ID for multi-question prompts
}

// ToolStatus represents the lifecycle state of a single tool invocation.
type ToolStatus string

const (
	ToolPending   ToolStatus = "pending"
	ToolRunning   ToolStatus = "running"
	ToolCompleted ToolStatus = "completed"
	ToolFailed    ToolStatus = "failed"
)

// StepItem represents a single checklist step reported by an agent (update_steps / TodoWrite / turn/plan).
type StepItem struct {
	Title  string `json:"title"`
	Status string `json:"status"` // done | in_progress | pending | skipped | failed
}

// SubagentInfo represents a live or recent child subagent spawned inside a harness session
// (such as agy's invoke_subagent workers).
type SubagentInfo struct {
	ID         string    `json:"id"`
	Role       string    `json:"role"`
	Type       string    `json:"type,omitempty"`
	Status     string    `json:"status"` // running | done | idle | error
	Activity   string    `json:"activity,omitempty"`
	Transcript string    `json:"transcript,omitempty"`
	UpdatedAt  time.Time `json:"updated_at,omitempty"`
}

// SessionMeta stores lightweight per-session inbox metadata (last seen timestamp + pinned flag)
// keyed by "<harness>:<native_id>" or "task:<task_id>" so even unimported sessions support unread/pin.
type SessionMeta struct {
	Key                 string    `json:"key"`
	LastSeenAt          time.Time `json:"last_seen_at,omitempty"`
	Pinned              bool      `json:"pinned,omitempty"`
	QuestionDismissedAt time.Time `json:"question_dismissed_at,omitempty"`
	// MarkedUnread is an explicit user flag ("keep unread") that stays on until the
	// session is marked seen again.
	MarkedUnread bool `json:"marked_unread,omitempty"`
	// ArchivedAt marks a "folder:<cwd>" entry as archived (hidden from the Catalog folder
	// bar into the Archived tab); zero means not archived.
	ArchivedAt time.Time `json:"archived_at,omitempty"`
}

// PendingReply keeps a viewed question open until the user dismisses that turn.
// The age check keeps untouched historical conversations out of the inbox.
func (m SessionMeta) PendingReply(askedAt, now time.Time) bool {
	if !m.QuestionDismissedAt.IsZero() && !askedAt.After(m.QuestionDismissedAt) {
		return false
	}
	return askedAt.IsZero() || now.Sub(askedAt) <= 24*time.Hour || !m.LastSeenAt.Before(askedAt)
}

// BgTaskInfo tracks a non-daemon background shell command (e.g. agy run_command backgrounded
// past WaitMsBeforeAsync) still running after the parent turn ended.
type BgTaskInfo struct {
	ID          string    `json:"id"`
	Command     string    `json:"command"`
	FullCommand string    `json:"full_command,omitempty"`
	Summary     string    `json:"summary,omitempty"`
	LogPath     string    `json:"log_path,omitempty"`
	UpdatedAt   time.Time `json:"updated_at,omitempty"`
}

// Attachment represents a local media file (e.g. pasted screenshot) attached to a user prompt.
type Attachment struct {
	Path     string `json:"path,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
	Name     string `json:"name,omitempty"`
	Size     int64  `json:"size,omitempty"`
	// Ref is an immutable session artifact link ("dxh-artifact://<sha256>/<name>") captured
	// when the prompt is sent or hydrated so sent images stay viewable across devices and restarts.
	Ref string `json:"ref,omitempty"`
}

// EventType is the normalized event vocabulary produced by all adapters.
type EventType string

const (
	EventSessionReady EventType = "session_ready"
	EventStateChanged EventType = "state_changed"
	EventUserMessage  EventType = "user_message"
	EventTextDelta    EventType = "text_delta"
	EventThinkDelta   EventType = "thinking_delta"
	EventToolActivity EventType = "tool_activity"
	EventPlanUpdate   EventType = "plan_update"
	EventInputRequest EventType = "input_request"
	EventInputReply   EventType = "input_reply"
	// EventInputCancelled: the harness withdrew a pending request (InputReq.ID) itself,
	// e.g. after an interrupt, so the UI must stop showing it.
	EventInputCancelled EventType = "input_cancelled"
	EventTurnDone       EventType = "turn_done"
	EventSystemNote     EventType = "system_note"
	EventSideSubagent   EventType = "side_subagent" // inline side sub-agent block on parent timeline
	EventUsage          EventType = "usage"
	EventBackground     EventType = "background" // full snapshot of live background tasks & subagents (BgTasks/Subagents)
	EventError          EventType = "error"
)

// SideSubagentUpdate records a side sub-agent spun off from a parent session (/sub or Ctrl+G)
// so it renders inline on the parent timeline and updates in-place when finished.
type SideSubagentUpdate struct {
	ChildTaskID string  `json:"child_task_id"`
	Name        string  `json:"name,omitempty"`
	Harness     Harness `json:"harness,omitempty"`
	Prompt      string  `json:"prompt,omitempty"`
	Status      string  `json:"status"` // "running", "done", "error", "cancelled"
	Result      string  `json:"result,omitempty"`
}

// UsageWindow describes one provider rate-limit window (e.g. 5h session or Weekly 7d limit).
type UsageWindow struct {
	Label       string    `json:"label"`                 // e.g. "5h", "Weekly", "Codex Spark 5h"
	WindowMins  int       `json:"window_mins,omitempty"` // e.g. 300 (5h), 10080 (7d)
	UsedPercent float64   `json:"used_percent"`          // 0..100
	HasPercent  bool      `json:"has_percent"`           // true when provider reported exact utilization %
	Status      string    `json:"status,omitempty"`      // e.g. "allowed", "allowed_warning", "rejected"
	ResetsAt    time.Time `json:"resets_at,omitempty"`
}

// LocalUsageBucket summarizes locally recorded token/session activity over a rolling window.
type LocalUsageBucket struct {
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CacheTokens  int64   `json:"cache_tokens"`
	Messages     int     `json:"messages"`
	Sessions     int     `json:"sessions"`
	CostUSD      float64 `json:"cost_usd,omitempty"`
}

// DailyTokenUsage summarizes one local calendar day (YYYY-MM-DD) of locally recorded
// token activity for a single harness.
type DailyTokenUsage struct {
	Date         string  `json:"date"` // local calendar date: YYYY-MM-DD
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CacheTokens  int64   `json:"cache_tokens,omitempty"`
	Messages     int     `json:"messages,omitempty"`
	Sessions     int     `json:"sessions,omitempty"`
	CostUSD      float64 `json:"cost_usd,omitempty"`
}

// ProviderUsage holds live quota/rate-limit windows plus local 5h/7d/14d activity telemetry for one harness.
type ProviderUsage struct {
	Harness      Harness           `json:"harness"`
	Plan         string            `json:"plan,omitempty"`
	Windows      []UsageWindow     `json:"windows,omitempty"`
	ResetCredits int               `json:"reset_credits,omitempty"`
	ExtraCredits string            `json:"extra_credits,omitempty"`
	Local5h      LocalUsageBucket  `json:"local_5h"`
	Local7d      LocalUsageBucket  `json:"local_7d"`
	Daily        []DailyTokenUsage `json:"daily,omitempty"`
	Note         string            `json:"note,omitempty"`
	Source       string            `json:"source,omitempty"`
	UpdatedAt    time.Time         `json:"updated_at,omitempty"`
	Err          string            `json:"err,omitempty"`
}

// Event is a normalized, harness-agnostic stream item persisted in SQLite and rendered in the TUI.
type Event struct {
	Seq       int64          `json:"seq,omitempty"`
	TaskID    string         `json:"task_id,omitempty"`
	RunID     string         `json:"run_id,omitempty"`
	Harness   Harness        `json:"harness,omitempty"`
	Type      EventType      `json:"type"`
	Timestamp time.Time      `json:"timestamp"`
	SessionID string         `json:"session_id,omitempty"`
	Model     string         `json:"model,omitempty"`
	Effort    string         `json:"effort,omitempty"`
	State     TaskState      `json:"state,omitempty"`
	Text         string              `json:"text,omitempty"` // EventTurnDone may carry a notice to show in chat.
	Attachments  []Attachment        `json:"attachments,omitempty"`
	ToolID       string              `json:"tool_id,omitempty"`
	ToolName  string         `json:"tool_name,omitempty"`
	ToolInfo  string         `json:"tool_info,omitempty"`
	ToolState ToolStatus     `json:"tool_state,omitempty"`
	Steps     []StepItem     `json:"steps,omitempty"`
	InputReq     *InputRequest       `json:"input_request,omitempty"`
	SideSubagent *SideSubagentUpdate `json:"side_subagent,omitempty"`
	Usage        *ProviderUsage      `json:"usage,omitempty"`
	Error     string         `json:"error,omitempty"`
	// BgTasks/Subagents carry the adapter's complete current background state for EventBackground.
	BgTasks   []BgTaskInfo   `json:"bg_tasks,omitempty"`
	Subagents []SubagentInfo `json:"subagents,omitempty"`
}
