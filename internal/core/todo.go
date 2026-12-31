package core

import "time"

const (
	TodoStatusProposed  = "proposed"
	TodoStatusOpen      = "open"
	TodoStatusDone      = "done"
	TodoStatusDismissed = "dismissed"

	TodoPriorityHigh   = "high"
	TodoPriorityNormal = "normal"
	TodoPriorityLow    = "low"
)

// WorkTodo is a personal action item for a DXH Work user, either proposed by a skill scan
// or added manually. SourceKey deduplicates recurring scans so done/dismissed items stay gone.
type WorkTodo struct {
	ID              string    `json:"id"`
	SourceKey       string    `json:"source_key,omitempty"`
	Source          string    `json:"source,omitempty"`
	SourceURL       string    `json:"source_url,omitempty"`
	Title           string    `json:"title"`
	Detail          string    `json:"detail,omitempty"`
	SuggestedPrompt string    `json:"suggested_prompt,omitempty"`
	Priority        string    `json:"priority"` // "high" | "normal" | "low"
	Status          string    `json:"status"`   // "proposed" | "open" | "done" | "dismissed"
	DueAt           string    `json:"due_at,omitempty"`
	TaskID          string    `json:"task_id,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}
