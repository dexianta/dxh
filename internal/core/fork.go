package core

import "time"

// ForkBundleVersion is the current wire/schema version for ForkBundle payloads.
const ForkBundleVersion = 1

// ForkedFrom records immutable lineage metadata for a forked session (local or remote).
// Lineage lives here rather than Task.ParentTaskID so forked sessions remain independent.
type ForkedFrom struct {
	SourcePeerID   string    `json:"source_peer_id,omitempty"` // immutable peer UUID (empty for local)
	SourcePeer     string    `json:"source_peer"`              // "local" or authenticated peer alias
	SourceCwd      string    `json:"source_cwd"`               // original cwd on source machine
	SourceRelDir   string    `json:"source_rel_dir,omitempty"` // repo-relative subdir when cwd != repo root
	SourceRepo     string    `json:"source_repo,omitempty"`    // logical repository name
	OriginURL      string    `json:"origin_url,omitempty"`     // normalized git remote origin URL
	SourceBranch   string    `json:"source_branch,omitempty"`  // branch name at fork time
	BaseCommit     string    `json:"base_commit,omitempty"`    // HEAD commit SHA before WIP snapshot
	WIPCommit      string    `json:"wip_commit,omitempty"`     // synthetic WIP commit SHA (if dirty)
	SourceTaskID   string    `json:"source_task_id,omitempty"`
	SourceTaskName string    `json:"source_task_name,omitempty"`
	Isolated       bool      `json:"isolated,omitempty"`         // true when materialized under ~/.dxh/repos/
	ForkID         string    `json:"fork_id,omitempty"`          // client-generated idempotency key
	NativeForkFrom string    `json:"native_fork_from,omitempty"` // source native session ID awaiting native fork on first turn
	NativeForked   bool      `json:"native_forked,omitempty"`    // true once native session fork succeeded (transcript holds pre-fork turns)
	ForkedAt       time.Time `json:"forked_at"`
}

// IsRemote reports whether this fork originated from another peer machine.
func (f *ForkedFrom) IsRemote() bool {
	return f != nil && f.SourcePeer != "" && f.SourcePeer != "local"
}

// ForkAttachment carries an inline base64-encoded attachment bundled with a fork prompt.
// Defined in core to avoid any manager <-> remote import cycle.
type ForkAttachment struct {
	Name     string `json:"name,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
	Data     string `json:"data"`
}

// ForkHistoryItem is a normalized user/assistant turn carried into a forked session's visible timeline.
type ForkHistoryItem struct {
	Kind      string    `json:"kind"` // "user" | "assistant"
	Harness   Harness   `json:"harness,omitempty"`
	Text      string    `json:"text"`
	Timestamp time.Time `json:"timestamp,omitempty"`
}

// ForkBundle is the portable snapshot used by both local /fork and remote /fork @<peer>.
type ForkBundle struct {
	Version int    `json:"version"`
	ForkID  string `json:"fork_id"`

	// Code identity & git snapshot
	RepoName     string `json:"repo_name,omitempty"`
	OriginURL    string `json:"origin_url,omitempty"`
	RootCommit   string `json:"root_commit,omitempty"`
	BaseCommit   string `json:"base_commit,omitempty"`
	WIPCommit    string `json:"wip_commit,omitempty"`
	HasDirtyWIP  bool   `json:"has_dirty_wip,omitempty"`
	BundleMode   string `json:"bundle_mode,omitempty"` // "none" | "incremental" | "full"
	Branch       string `json:"branch,omitempty"`
	RelDir       string `json:"rel_dir,omitempty"`
	TargetBranch string `json:"target_branch,omitempty"`

	// Destination preference (remote)
	DestMode string `json:"dest_mode,omitempty"` // "isolated" | "existing" | "new_dir"
	DestPath string `json:"dest_path,omitempty"` // unexpanded (~ expanded on receiver)

	// Session context & runtime settings
	Title          string            `json:"title"`
	HandoffContext string            `json:"handoff_context,omitempty"`
	History        []ForkHistoryItem `json:"history,omitempty"`
	Prompt         string            `json:"prompt,omitempty"`
	Harness        Harness           `json:"harness"`
	Model          string            `json:"model,omitempty"`
	Effort         string            `json:"effort,omitempty"`
	PermissionMode PermissionMode    `json:"permission_mode"`
	Attachments    []ForkAttachment  `json:"attachments,omitempty"`

	// Origin hints (receiver overwrites SourcePeer / SourcePeerID from authenticated identity)
	Origin ForkedFrom `json:"origin"`
}
