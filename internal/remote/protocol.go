package remote

import (
	"encoding/json"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/cron"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/hq"
	"github.com/dexianta/dxh/internal/work"
)

const (
	// ProtocolVersion is negotiated between local dxh hosts and dxh relays.
	ProtocolVersion = 1

	// MaxWSMessageBytes is the legacy frame cap (4 MiB) that older relays/hosts enforce on the
	// host<->relay link. Hosts keep their outbound frames well under it (maxHostSendBytes) so a
	// new host never trips an old relay into a disconnect/reconnect loop.
	MaxWSMessageBytes = 4 << 20

	// MaxClientAuthFrameBytes caps the first (pre-auth) frame from a phone: it only carries
	// {"type":"auth","token":"..."}, so unauthenticated peers can't make the relay buffer MiBs.
	MaxClientAuthFrameBytes = 8 << 10

	// MaxClientFrameBytes caps phone->relay frames after auth (big pasted prompts fit easily).
	MaxClientFrameBytes = 2 << 20

	// MaxHostFrameBytes caps frames on the host<->relay link in both directions. It sits well
	// above MaxClientFrameBytes plus the relay envelope, so a relayed phone frame always fits.
	MaxHostFrameBytes = 8 << 20

	// maxHostSendBytes is the most a host ever puts in one frame. It stays below the legacy
	// 4 MiB limit so new hosts work with old relays too.
	maxHostSendBytes = 3 << 20

	// ErrCodeFolderNotFound is returned in action_result.error_code when create_task targets a
	// directory that does not exist yet and create_dir was not confirmed by the user.
	ErrCodeFolderNotFound = "folder_not_found"
)

// RelayPeerInfo describes another dxh host online on the same authenticated relay server.
type RelayPeerInfo struct {
	TunnelID   string         `json:"tunnel_id"`
	PeerID     string         `json:"peer_id,omitempty"`
	Name       string         `json:"name"`
	DXHVersion string         `json:"dxh_version,omitempty"`
	Harnesses  []core.Harness `json:"harnesses,omitempty"`
}

// HostEnvelope is the wire frame exchanged between a local dxh host and the relay server.
type HostEnvelope struct {
	DeviceCapable  bool            `json:"device_capable,omitempty"`
	DeviceKey      string          `json:"device_key,omitempty"`
	DeviceOwner    string          `json:"device_owner,omitempty"`
	DeviceRevision uint64          `json:"device_revision,omitempty"`
	Members        []DeviceSummary `json:"members,omitempty"`

	workspaceScope   string           // set only after authenticating the host HTTP request
	Workspace        *workspacePacket `json:"workspace,omitempty"`
	WorkspaceEnabled bool             `json:"workspace_enabled,omitempty"`
	Type             string           `json:"type"`
	ReqID            string           `json:"req_id,omitempty"`
	Protocol         int              `json:"protocol,omitempty"`
	TunnelID         string           `json:"tunnel_id,omitempty"`
	ClientSecret     string           `json:"client_secret,omitempty"`
	ReconnectSecret  string           `json:"reconnect_secret,omitempty"`
	HostName         string           `json:"host_name,omitempty"`
	DXHVersion       string           `json:"dxh_version,omitempty"`
	ShareURL         string           `json:"share_url,omitempty"`
	ClientID         string           `json:"client_id,omitempty"`
	UserID           string           `json:"user_id,omitempty"`
	UserEmail        string           `json:"user_email,omitempty"`
	MultiUserWork    bool             `json:"multi_user_work,omitempty"`
	ActiveUsers      []string         `json:"active_users,omitempty"`
	ClientCount      int              `json:"client_count,omitempty"`
	SessionCount     int              `json:"session_count,omitempty"`
	RunningCount     int              `json:"running_count,omitempty"`
	NeedsInputCount  int              `json:"needs_input_count,omitempty"`
	E2E              bool             `json:"e2e,omitempty"`
	Error            string           `json:"error,omitempty"`
	Payload          json.RawMessage  `json:"payload,omitempty"`

	// Relay peer hub fields (only active when the relay requires --host-token).
	PeerName     string          `json:"peer_name,omitempty"`
	PeerID       string          `json:"peer_id,omitempty"`
	Harnesses    []core.Harness  `json:"harnesses,omitempty"`
	PeerHub      bool            `json:"peer_hub,omitempty"`
	BridgeSecret string          `json:"bridge_secret,omitempty"`
	Peers        []RelayPeerInfo `json:"peers,omitempty"`
	StreamID     string          `json:"stream_id,omitempty"`
	FromID       string          `json:"from_id,omitempty"`
	FromName     string          `json:"from_name,omitempty"`

	PreviewDomain string `json:"preview_domain,omitempty"`
	PreviewID     string `json:"preview_id,omitempty"`
	StreamSecret  string `json:"stream_secret,omitempty"`
}

type PreviewView struct {
	ID            string    `json:"id"`
	Port          int       `json:"port"`
	Label         string    `json:"label,omitempty"`
	Path          string    `json:"path,omitempty"`
	DirectURL     string    `json:"direct_url,omitempty"`
	RelayURL      string    `json:"relay_url,omitempty"`
	AuthURL       string    `json:"auth_url,omitempty"`
	DirectAuthURL string    `json:"direct_auth_url,omitempty"`
	RelayAuthURL  string    `json:"relay_auth_url,omitempty"`
	Transport     string    `json:"transport,omitempty"`
	ExpiresAt     time.Time `json:"expires_at,omitempty"`
	LastActiveAt  time.Time `json:"last_active_at,omitempty"`
}

type PreviewPortInfo struct {
	Port      int    `json:"port"`
	Process   string `json:"process,omitempty"`
	Active    bool   `json:"active,omitempty"`
	PreviewID string `json:"preview_id,omitempty"`
}

// CronJobView adds a display label without changing the editable schedule.
type CronJobView struct {
	core.CronJob
	ScheduleDesc string `json:"schedule_desc"`
}

// CronRunView exposes the complete run record, including errors and skipped runs.
type CronRunView = core.CronRun

// WorkIntegrationView describes one configured company/server integration in `dxh work` mode.
type WorkIntegrationView struct {
	Name            string   `json:"name"`
	Label           string   `json:"label"`
	Description     string   `json:"description,omitempty"`
	Type            string   `json:"type"` // "cli" | "http" | "mcp" | "skill"
	Ready           bool     `json:"ready"`
	StatusNote      string   `json:"status_note,omitempty"`
	Subcommands     []string `json:"subcommands,omitempty"`
	HasSkill        bool     `json:"has_skill,omitempty"`
	AuthSupported   bool     `json:"auth_supported,omitempty"`
	AuthType        string   `json:"auth_type,omitempty"` // "device" | "oauth"
	Connected       bool     `json:"connected,omitempty"`
	Account         string   `json:"account,omitempty"`
	AuthPendingURL  string   `json:"auth_pending_url,omitempty"`
	AuthPendingCode string   `json:"auth_pending_code,omitempty"`
}

// WorkSkillView describes one server-wide SKILL.md available to the `dxh work` agent loop.
type WorkSkillView struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Integration string `json:"integration,omitempty"`
}

// WorkModeView advertises DXH Work server capabilities so the PWA switches into Work Mode.
type WorkModeView struct {
	Enabled           bool                          `json:"enabled"`
	Title             string                        `json:"title,omitempty"`
	ProjectsRoot      string                        `json:"projects_root,omitempty"`
	DefaultProject    string                        `json:"default_project,omitempty"`
	DefaultModel      string                        `json:"default_model,omitempty"`
	Integrations      []WorkIntegrationView         `json:"integrations,omitempty"`
	Skills            []WorkSkillView               `json:"skills,omitempty"`
	IsAdmin             bool                                `json:"is_admin,omitempty"`
	AdminIntegrations   []work.AdminIntegrationRecord       `json:"admin_integrations,omitempty"`
	AdminOAuthProviders map[string]work.OAuthProviderStatus `json:"admin_oauth_providers,omitempty"`
	Todos               []core.WorkTodo                     `json:"todos,omitempty"`
	TodoScanTaskID    string                        `json:"todo_scan_task_id,omitempty"`
	TodoScanPrompt    string                        `json:"todo_scan_prompt,omitempty"`
}

// ClientEnvelope is the wire frame exchanged between a phone browser client and the host (via relay).
type ClientEnvelope struct {
	DeviceChallenge string `json:"device_challenge,omitempty"`
	DeviceOwner     string `json:"device_owner,omitempty"`
	DeviceJoined    bool   `json:"device_joined,omitempty"`

	Type string `json:"type"`

	// Auth / status fields (handled between client and relay server).
	Token      string `json:"token,omitempty"`
	TunnelID   string `json:"tunnel_id,omitempty"`
	HostName   string `json:"host_name,omitempty"`
	DXHVersion string `json:"dxh_version,omitempty"`
	Online     bool   `json:"online,omitempty"`
	HostOnline bool   `json:"host_online,omitempty"`
	Reason     string `json:"reason,omitempty"`
	E2E        bool   `json:"e2e,omitempty"`
	IV         string `json:"iv,omitempty"`
	CT         string `json:"ct,omitempty"`

	// Action request fields (client -> host).
	ReqID       string              `json:"req_id,omitempty"`
	MsgID       string              `json:"msg_id,omitempty"` // send_prompt: the same on a resend, so it runs once
	TaskID      string              `json:"task_id,omitempty"`
	ItemID      string              `json:"item_id,omitempty"`
	Kind        string              `json:"kind,omitempty"`
	Text        string              `json:"text,omitempty"`
	Name        string              `json:"name,omitempty"`
	Harness     core.Harness        `json:"harness,omitempty"`
	Cwd         string              `json:"cwd,omitempty"`
	CreateDir   bool                `json:"create_dir,omitempty"`
	Path        string              `json:"path,omitempty"`
	Prompt      string              `json:"prompt,omitempty"`
	NativeID    string              `json:"native_id,omitempty"`
	QuestionAt  string              `json:"question_at,omitempty"`
	Title       string              `json:"title,omitempty"`
	Mode        core.PermissionMode `json:"mode,omitempty"`
	Model       string              `json:"model,omitempty"`
	Effort      string              `json:"effort,omitempty"`
	Refresh     bool                `json:"refresh,omitempty"`
	Action      string              `json:"action,omitempty"` // restart_server: "prompt" | "now" | "when_idle"
	Decision    *core.InputDecision `json:"decision,omitempty"`
	Attachments     []ImageUpload   `json:"attachments,omitempty"`
	Chunk           *FileChunk      `json:"chunk,omitempty"`
	FileLimit       int64           `json:"file_limit,omitempty"` // state_sync, bytes per file
	Audio           []byte          `json:"audio,omitempty"`      // transcribe only, recorded container in Kind
	WorkIntegration   json.RawMessage `json:"integration,omitempty"`
	SetupScript       string          `json:"setup_script,omitempty"`
	RunSetup          *bool           `json:"run_setup,omitempty"`
	OAuthClientID     string          `json:"oauth_client_id,omitempty"`
	OAuthClientSecret string          `json:"oauth_client_secret,omitempty"`
	WorkDetectSource  string          `json:"detect_source,omitempty"`
	WorkDetectNote   string          `json:"detect_note,omitempty"`
	RedirectURI      string          `json:"redirect_uri,omitempty"`
	OAuthCode        string          `json:"oauth_code,omitempty"`
	OAuthState       string          `json:"oauth_state,omitempty"`
	AuthType         string          `json:"auth_type,omitempty"`
	MCPURL           string          `json:"mcp_url,omitempty"`
	AuthHeader       string          `json:"auth_header,omitempty"`
	AuthEnv          string          `json:"auth_env,omitempty"`
	Memory           string          `json:"memory,omitempty"`
	TodoID           string          `json:"todo_id,omitempty"`
	TodoStatus       string          `json:"todo_status,omitempty"`
	TodoDetail       string          `json:"todo_detail,omitempty"`
	TodoPriority     string          `json:"todo_priority,omitempty"`
	TodoDueAt        string          `json:"todo_due_at,omitempty"`
	Todo             *core.WorkTodo  `json:"todo,omitempty"`
	Todos            []core.WorkTodo `json:"todos,omitempty"`

	// Action result fields (host -> client).
	OK         bool     `json:"ok,omitempty"`
	Error      string   `json:"error,omitempty"`
	ErrorCode  string   `json:"error_code,omitempty"`
	Message    string   `json:"message,omitempty"`
	ServerBusy bool     `json:"server_busy,omitempty"`
	Ongoing    []string `json:"ongoing,omitempty"`
	Version    string   `json:"version,omitempty"`
	Restarting bool     `json:"restarting,omitempty"`

	HQRoot       string               `json:"hq_root,omitempty"` // Top-level thread for the active task.
	HQHistory    []hq.Record          `json:"hq_history,omitempty"`
	HQHasHistory bool                 `json:"hq_has_history,omitempty"`
	HQCleared    map[string]time.Time `json:"hq_cleared,omitempty"`
	HQTopics     []core.HQTopic       `json:"hq_topics,omitempty"`
	HQHits       []core.HQSearchHit   `json:"hq_hits,omitempty"`
	TopicSlug    string               `json:"topic_slug,omitempty"`
	TopicStatus  string               `json:"topic_status,omitempty"`

	// cron_create and cron_update also accept all core.CronJobInput fields
	// at the top level. cron_draft parses Text into CronDraft.
	// Non-nil empty lists explicitly clear previous state.
	JobID     string             `json:"job_id,omitempty"`
	Limit     int                `json:"limit,omitempty"`
	Enabled   *bool              `json:"enabled,omitempty"`
	CronJobs  []CronJobView      `json:"cron_jobs,omitzero"`
	CronRuns  []CronRunView      `json:"cron_runs,omitzero"`
	CronJob   *CronJobView       `json:"cron_job,omitempty"`
	CronRun   *CronRunView       `json:"cron_run,omitempty"`
	CronDraft *cron.NaturalDraft `json:"cron_draft,omitempty"`

	PreviewID     string            `json:"preview_id,omitempty"`
	Port          int               `json:"port,omitempty"`
	PreviewPath   string            `json:"preview_path,omitempty"`
	PreviewDomain string            `json:"preview_domain,omitempty"`
	Previews      []PreviewView     `json:"previews,omitzero"`
	Preview       *PreviewView      `json:"preview,omitempty"`
	PreviewPorts  []PreviewPortInfo `json:"preview_ports,omitzero"`

	*FileListView // list_files reply only

	// State sync fields (host -> client).
	DefaultTaskID string `json:"default_task_id,omitempty"`
	BootID        string `json:"boot_id,omitempty"` // changes when the host forgets which msg_ids it has seen
	Voice         string `json:"voice,omitempty"`   // ready or setup, absent on older hosts
	DirectURL     string `json:"direct_url,omitempty"`
	// RelayURL is the relay this host is registered on now (no secret), so a phone whose app
	// was loaded from an older relay address can offer to move. ShareURL, in relay_moved, is
	// the full link (same tunnel and secret) on the relay the host is moving to.
	RelayURL        string               `json:"relay_url,omitempty"`
	ShareURL        string               `json:"share_url,omitempty"`
	Folders         []string             `json:"folders,omitempty"`
	PinnedFolders   []string             `json:"pinned_folders,omitempty"`
	ArchivedFolders []string             `json:"archived_folders,omitempty"`
	Supervisors     []core.Harness       `json:"supervisors,omitempty"` // agents that can supervise here
	Sessions        []SessionSummary     `json:"sessions,omitempty"`
	Parked          []ParkedItemView     `json:"parked,omitempty"`
	Task            *TaskView            `json:"task,omitempty"`
	File            *FileContentView     `json:"file,omitempty"`
	Diff            *DiffResultView      `json:"diff,omitempty"`
	Usage           []core.ProviderUsage `json:"usage,omitempty"`
	Models          []ProviderModelsView `json:"models,omitempty"`
	WorkMode        *WorkModeView        `json:"work_mode,omitempty"`
	Loading         bool                 `json:"loading,omitempty"`

	Supervise *core.SuperviseRequest `json:"supervise,omitempty"` // supervise; Action "off" ends it
}

// ProviderModelsView describes selectable models and reasoning efforts for one harness.
type ProviderModelsView struct {
	Harness     core.Harness           `json:"harness"`
	EffortLabel string                 `json:"effort_label,omitempty"`
	Models      []discover.ModelOption `json:"models"`
	Live        bool                   `json:"live,omitempty"`
}

// DiffFileView carries one changed file's status and unified diff for mobile /diff review.
type DiffFileView struct {
	Path      string `json:"path"`
	Status    string `json:"status"` // "M", "A", "D", "R", "??"
	Additions int    `json:"additions,omitempty"`
	Deletions int    `json:"deletions,omitempty"`
	Diff      string `json:"diff,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// DiffResultView carries a bounded git diff snapshot for mobile /diff.
type DiffResultView struct {
	Branch    string         `json:"branch,omitempty"`
	Cwd       string         `json:"cwd,omitempty"`
	Files     []DiffFileView `json:"files,omitempty"`
	Truncated bool           `json:"truncated,omitempty"`
}

// FileListView is the bounded project index. Paths are relative to Root.
type FileListView struct {
	Root      string          `json:"root"`
	RelRoot   string          `json:"rel_root"`
	Entries   []FileListEntry `json:"entries"`
	Truncated bool            `json:"truncated"`
}

type FileListEntry struct {
	RelPath string `json:"rel_path"`
	Path    string `json:"path"`
	IsDir   bool   `json:"is_dir"`
	Size    int64  `json:"size"`
}

// FileEntryView represents one entry inside a directory preview sent to mobile clients.
type FileEntryView struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsDir bool   `json:"is_dir,omitempty"`
	Size  int64  `json:"size,omitempty"`
}

// FileContentView carries a read-only file or directory preview for mobile code/doc review.
type FileContentView struct {
	DownloadOnly bool            `json:"download_only,omitempty"`
	Path         string          `json:"path"`
	RelPath      string          `json:"rel_path,omitempty"`
	Name         string          `json:"name"`
	Content      string          `json:"content,omitempty"`
	StartLine    int             `json:"start_line,omitempty"`
	FocusStart   int             `json:"focus_start,omitempty"`
	FocusEnd     int             `json:"focus_end,omitempty"`
	TotalLines   int             `json:"total_lines,omitempty"`
	Size         int64           `json:"size,omitempty"`
	Truncated    bool            `json:"truncated,omitempty"`
	IsDir        bool            `json:"is_dir,omitempty"`
	Entries      []FileEntryView `json:"entries,omitempty"`
	MimeType     string          `json:"mime_type,omitempty"`
	ImageData    string          `json:"image_data,omitempty"`
}

// FileChunk is one acknowledged range. Data is omitted in download requests.
type FileChunk struct {
	Revision string `json:"revision,omitempty"`
	Offset   int64  `json:"offset"`
	Size     int64  `json:"size"`
	Data     []byte `json:"data,omitempty"`
}

// ImageUpload carries a client-compressed image uploaded from mobile to the host.
type ImageUpload struct {
	Name     string `json:"name,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
	Data     string `json:"data"` // base64-encoded image bytes
}

// ParkedItemView is the JSON representation of a /note or /park item for mobile clients.
type ParkedItemView struct {
	ID            string       `json:"id"`
	Kind          string       `json:"kind"` // "note" | "park"
	Title         string       `json:"title"`
	Note          string       `json:"note,omitempty"`
	Cwd           string       `json:"cwd,omitempty"`
	ProjectRoot   string       `json:"project_root,omitempty"`
	Folder        string       `json:"folder,omitempty"`
	Branch        string       `json:"branch,omitempty"`
	SourceHarness core.Harness `json:"source_harness,omitempty"`
	SourceTitle   string       `json:"source_title,omitempty"`
	Content       string       `json:"content,omitempty"`
	UpdatedAt     time.Time    `json:"updated_at"`
}

// SessionSummary is a compact entry for the mobile Sessions drawer (covering both live tasks and discovered sessions).
type SessionSummary struct {
	HQRoot      string     `json:"hq_root,omitempty"` // Top-level task ID when the thread has DXH children.
	HQMessageAt *time.Time `json:"hq_message_at,omitempty"`
	HQClearable bool       `json:"hq_clearable,omitempty"`

	ID            string         `json:"id"`
	Kind          string         `json:"kind"` // "task" | "discovered"
	TaskID        string         `json:"task_id,omitempty"`
	NativeID      string         `json:"native_id,omitempty"`
	Name          string         `json:"name"`
	Cwd           string         `json:"cwd"`
	ProjectRoot   string         `json:"project_root,omitempty"`
	Folder        string         `json:"folder"`
	Harness       core.Harness   `json:"harness"`
	State         core.TaskState `json:"state"`
	AttentionNote string         `json:"attention_note,omitempty"`
	LastActivity  string         `json:"last_activity,omitempty"`
	Summary       string         `json:"summary,omitempty"`
	LastMessage   string         `json:"last_message,omitempty"`
	LastRole      string         `json:"last_role,omitempty"` // "assistant" | "user" | "input"
	NeedsInput    bool           `json:"needs_input,omitempty"`
	Unread        bool           `json:"unread,omitempty"`
	Live          bool           `json:"live,omitempty"`
	// Working: the turn is running or background agents/shells are (State alone says "idle"
	// once the turn ends, even while background work goes on).
	Working      bool             `json:"working,omitempty"`
	UpdatedAt    time.Time        `json:"updated_at"`
	RunningSince *time.Time       `json:"running_since,omitempty"`
	Model        string           `json:"model,omitempty"`
	Effort       string           `json:"effort,omitempty"`
	ForkedFrom   *core.ForkedFrom `json:"forked_from,omitempty"`
	SupervisedBy core.Harness     `json:"supervised_by,omitempty"`
}

// ToolView is the JSON representation of a tool call inside a timeline item.
type ToolView struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Info   string          `json:"info,omitempty"`
	Status core.ToolStatus `json:"status"`
}

// AttachmentView is the JSON metadata for one image attached to a sent user prompt.
// Raw host paths are omitted; clients load image bytes on demand via read_file on Ref.
type AttachmentView struct {
	Ref      string `json:"ref"`
	Name     string `json:"name,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
	Size     int64  `json:"size,omitempty"`
}

// TimelineItemView is the JSON representation of one chat timeline entry.
type TimelineItemView struct {
	Kind        string           `json:"kind"` // "user", "assistant", "thinking", "tool", "system", "error"
	Harness     core.Harness     `json:"harness,omitempty"`
	Text        string           `json:"text,omitempty"`
	Attachments []AttachmentView `json:"attachments,omitempty"`
	Tool        *ToolView        `json:"tool,omitempty"`
	Timestamp   time.Time        `json:"timestamp"`
}

// SubagentView identifies each sub-agent and its source.
type SubagentView struct {
	core.SubagentInfo
	Origin string `json:"origin,omitempty"`  // native or dxh
	TaskID string `json:"task_id,omitempty"` // DXH child task ID
}

// TaskView is the full live state of a single task rendered in the mobile chat view.
type TaskView struct {
	ID               string              `json:"id"`
	Name             string              `json:"name"`
	Cwd              string              `json:"cwd"`
	ProjectRoot      string              `json:"project_root,omitempty"`
	Folder           string              `json:"folder"`
	Harness          core.Harness        `json:"harness"`
	State            core.TaskState      `json:"state"`
	PermissionMode   core.PermissionMode `json:"permission_mode"`
	Model            string              `json:"model,omitempty"`
	Effort           string              `json:"effort,omitempty"`
	AttentionNote    string              `json:"attention_note,omitempty"`
	LastActivity     string              `json:"last_activity,omitempty"`
	LatestThought    string              `json:"latest_thought,omitempty"`
	Live             bool                `json:"live"`
	RunningSince     *time.Time          `json:"running_since,omitempty"`
	UpdatedAt        time.Time           `json:"updated_at"`
	PendingInput     *core.InputRequest  `json:"pending_input,omitempty"`
	NeedsReply       bool                `json:"needs_reply,omitempty"`
	Steps            []core.StepItem     `json:"steps,omitempty"`
	Subagents        []SubagentView      `json:"subagents,omitempty"`
	BgTasks          []core.BgTaskInfo   `json:"bg_tasks,omitempty"`
	QueuedPrompts    []string            `json:"queued_prompts,omitempty"`
	ContextTokens    int                 `json:"context_tokens,omitempty"`
	ContextWindow    int                 `json:"context_window,omitempty"`
	ContextEstimated bool                `json:"context_estimated,omitempty"`
	ForkedFrom       *core.ForkedFrom    `json:"forked_from,omitempty"`
	Supervision      *core.Supervision   `json:"supervision,omitempty"`
	Supervises       string              `json:"supervises,omitempty"` // the session this one supervises
	Timeline         []TimelineItemView  `json:"timeline"`
}

// GenerateHostToken returns a fresh 192-bit URL-safe random host auth code.
func GenerateHostToken() (string, error) {
	return core.RandomToken(24)
}
