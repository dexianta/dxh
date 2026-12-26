// Package backend defines what a dxh window needs from whatever owns the sessions.
//
// Production windows use the generated Client over a local socket. The server
// opens a host.Conn per window and shares the manager across connections.
// Tests can also exercise the same interface directly or through JSON loopback.
// Commands change shared state. Coalesced updates invalidate window read caches.
package backend

import (
	"context"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
	"github.com/dexianta/dxh/internal/workspace"
)

// Backend is everything internal/tui calls on the session owner.
type Backend interface {
	Reads
	Commands
	PerWindow
	Services
	Network
}

// Reads return current state. A remote window answers them from its mirror.
type Reads interface {
	ReadArtifact(taskID, ref string) (core.Artifact, error)
	Snapshot(taskID string) (manager.TaskSnapshot, bool)
	SnapshotMeta(taskID string) (manager.TaskSnapshot, bool)
	SnapshotIfTimelineChanged(taskID string, knownTimelineRev uint64) (manager.TaskSnapshot, bool)
	SortedSnapshots() []manager.TaskSnapshot
	SnapshotRows(taskIDs []string) []manager.TaskSnapshot
	SessionMeta(key string) core.SessionMeta
	AllSessionMeta() map[string]core.SessionMeta
	Counts() (needsInput, running, total int)
	FindTaskByNameOrID(ref string) (core.Task, bool)
	BackgroundWork(taskID string) (bgTasks, subagents int)
	OpenSessions(h core.Harness) int

	Setting(key string) string
	SettingKeysWithPrefix(prefix string) []string
	Theme() string
	BackgroundFirst() bool
	SubagentGCHours() int
	RemoteConfig() (serverURL, hostToken string)
	ProviderPermissions(h core.Harness) core.ProviderPermissions
	ProviderUsageSnapshot() map[core.Harness]core.ProviderUsage
	InstalledHarnesses() []core.Harness

	ListHQTopics(projectRoot string) []core.HQTopic
	GetHQTopic(projectRoot, slug string) (core.HQTopic, []core.HQTopicEntry, bool)
	ListHQEntries(projectRoot, topicSlug string, limit int) []core.HQTopicEntry
	SearchHQ(projectRoot, query string, limit int) []core.HQSearchHit
	BuildHQIndex(projectRoot string) string

	// Scheduled jobs of the project projectRoot is in, or every one for "".
	CronList(projectRoot string) []core.CronJob
	CronGet(id string) (core.CronJob, bool)
	// CronRuns lists a job's runs, newest first; limit <= 0 returns all that are kept.
	CronRuns(jobID string, limit int) []core.CronRun

	ListParked() []core.ParkedItem
	GetParked(query string) (core.ParkedItem, bool)
	PinnedFolders() map[string]time.Time
	ArchivedFolders() map[string]time.Time
	AllLinkedNativeKeys() map[string]bool
	KilledNative() map[string]time.Time
	IsKilledNative(h core.Harness, sessionID string, updatedAt time.Time) bool
	AllInterruptedWork() map[string]manager.InterruptedWork

	// Draining says why the owner refuses new prompts (manager.DrainStopping, ...), or "".
	Draining() string
}

// Commands change state. Their results never carry state the window should cache; the change
// arrives through Updates like any other, so every window follows one path.
type Commands interface {
	// Creating sessions.
	CreateTask(name string, harness core.Harness, cwd string) (core.Task, error)
	CreateTaskWithOptions(name string, harness core.Harness, cwd, model, effort string) (core.Task, error)
	CreateFreshTask(taskID string) (core.Task, error)
	CreateTaskFromParked(parkedID, name string, harness core.Harness, cwd, model, effort string) (core.Task, error)
	SpawnSession(req manager.SpawnRequest) (core.Task, error)
	SpawnParallelInDir(parentTaskID, name string, harness core.Harness, customCwd, model, effort string) (core.Task, error)
	SpawnSideSubagent(parentTaskID string, harness core.Harness, prompt string, attachments []core.Attachment) (core.Task, error)
	ForkTask(ctx context.Context, req manager.ForkRequest) (manager.ForkResult, error)
	ImportSession(ctx context.Context, s discover.Session, customName string) (core.Task, error)

	// Turns.
	SendPrompt(taskID, text string) error
	SendPromptWithAttachments(taskID, text string, attachments []core.Attachment) error
	SendPromptNowWithAttachments(taskID, text string, attachments []core.Attachment) error
	SendPromptForceWithAttachments(taskID, text string, attachments []core.Attachment) error
	SendQueuedNow(taskID string) error
	MoveQueuedPromptToSubagent(selection QueueSelection) (SideSession, error)
	QueuedDraft(selection QueueSelection) (QueuedDraft, error)
	RemoveQueuedPrompt(selection QueueSelection) error
	PopQueuedPrompt(taskID string) (string, []core.Attachment, bool)
	CancelTurn(taskID string) error
	RespondInput(taskID string, decision core.InputDecision) error
	CompactTask(taskID, focus string) error
	SyncHistory(ctx context.Context, taskID string, force bool) (int, error)
	SendAgentMessage(ctx context.Context, fromLabel, targetRef, message string, wait bool) (targetTask core.Task, reply string, err error)

	// Session and global settings.
	SetTaskModelEffort(taskID, model, effort string) error
	SetPermissionMode(taskID string, mode core.PermissionMode) error
	TogglePermissionMode(taskID string) (core.PermissionMode, error)
	SaveSetting(key, value string) error
	SetTheme(themeID string) error
	SetBackgroundFirst(on bool) error
	SetSubagentGCHours(hours int) error
	SetProviderPermissions(p core.ProviderPermissions) (int, error)
	SetRemoteConfig(serverURL, hostToken string) error

	// Legacy HQ controls.
	// Deprecated: removed in Stage 2/3.
	PromoteToHQ(taskID string) error
	// Deprecated: removed in Stage 2/3.
	CreateHQ(cwd, name string) (string, error)

	// Project topics and thread history.
	UpsertHQTopic(patch core.HQTopicPatch) (core.HQTopic, error)
	DeleteHQTopic(projectRoot, slug string) error
	LinkTaskToHQTopic(projectRoot, slug, taskID string) error
	AddHQEntry(entry core.HQTopicEntry) (core.HQTopicEntry, error)
	ReparentTask(taskID, newParentTaskID string) error
	// ClearHQFresh replaces any top-level thread. The RPC name is kept for compatibility.
	ClearHQFresh(rootID string, previous map[string]time.Time) (string, error)

	// Scheduled jobs. An update changes the fields its input sets. CronRunNow returns once the run
	// has started; an UpdateCron says when it ended.
	CronCreate(input core.CronJobInput) (core.CronJob, error)
	CronUpdate(id string, input core.CronJobInput) (core.CronJob, error)
	CronSetEnabled(id string, enabled bool) (core.CronJob, error)
	CronDelete(id string) error
	CronRunNow(id string) (core.CronRun, error)

	// Organising.
	RenameTask(taskID, newName string) error
	KillTask(taskID string) error
	SaveNote(taskID, text string) (core.ParkedItem, error)
	UpdateNote(id, text string) (core.ParkedItem, error)
	AddSystemNote(taskID, text string)
	QuickPark(taskID, topic string) (core.ParkedItem, error)
	ParkTask(taskID, topic string) error
	LoadParkedIntoTask(taskID, parkedID string) (core.ParkedItem, error)
	DeleteParked(id string) error
	MarkSessionSeen(key string, at time.Time)
	MarkSessionUnread(key string)
	DismissSessionQuestion(key string, askedAt time.Time)
	ToggleSessionPin(key string) bool
	ToggleFolderPin(cwd string) bool
	ToggleFolderArchive(cwd string) bool

	// Other.
	UploadAttachments(ctx context.Context, images []UploadImage) ([]core.Attachment, error)
	GCWorktrees(ctx context.Context, repoDir string, force bool) (manager.GCResult, error)
	DetachForNative(taskID string) (core.Harness, string, string, error)
	RefreshUsage(ctx context.Context) map[core.Harness]core.ProviderUsage
}

// PerWindow is state that belongs to one window: each connection has its own
// (docs/server.md §11.1), so windows sharing one owner never take it from each other.
type PerWindow interface {
	// Updates delivers change notifications for this window. None is dropped: a burst of
	// changes arrives coalesced, one update per session and kind.
	Updates() <-chan manager.Update
	// SetOpenTask records the session this window has open; the sub-agent sweep spares the
	// sessions every window has open.
	SetOpenTask(taskID string)
	// SetFocused reports that this window's terminal gained or lost focus. AlertsHere says
	// whether this window is the one that alerts (bell, desktop notification): the one most
	// recently focused, or the newest until one reports focus. Its open session is the phone's
	// default.
	SetFocused(focused bool)
	AlertsHere() bool
	// LoadOlderHistory, TrimTimelineWindow and HasOlderHistory page a session's timeline. Older
	// turns a window loaded stay until that window trims them itself: another window's trim
	// leaves the session alone meanwhile.
	LoadOlderHistory(ctx context.Context, taskID string) (added int, hasMore bool, err error)
	TrimTimelineWindow(taskID string) bool
	HasOlderHistory(taskID string) bool
	// TakeSubagentGCNotice returns how many sub-agents the sweep archived since this window last
	// asked. Every window gets it.
	TakeSubagentGCNotice() (archived, hours int)
	// TakeReloadRequest returns, once per window, a reload a peer asked this host for after
	// updating it.
	TakeReloadRequest() (ReloadRequest, bool)
	// TimelineSince returns taskID's snapshot with its timeline as a patch from the one this
	// window last got from it, which the window names by that patch's Token (0: none). The
	// socket client reads sessions through it (timeline.go).
	TimelineSince(taskID string, base uint64) (snap manager.TaskSnapshot, patch TimelinePatch, ok bool)

	// A peer view watches one of a peer's sessions live. It belongs to the window that opened
	// it and closes with it. PeerViewNext blocks until the next frame; closed reports the stream
	// ended.
	PeerViewOpen(peerName, taskID string) (viewID string, err error)
	PeerViewOpenRef(target PeerRef, taskID string) (viewID string, err error)
	PeerViewNext(ctx context.Context, viewID string) (frame peer.StreamEnvelope, closed bool, err error)
	PeerViewSend(viewID string, act peer.StreamAction) error
	PeerViewClose(viewID string)
}

// Services provide discovery, workspace inspection, and recovery operations on the session owner.
type Services interface {
	DiscoverProvider(ctx context.Context, h core.Harness, opts discover.Options) ([]discover.Session, error)
	PeekSession(ctx context.Context, session discover.Session) discover.PeekData
	FetchModels(ctx context.Context, h core.Harness) discover.ProviderModels
	ListFiles(ctx context.Context, cwd string) []string
	GitStatus(ctx context.Context, cwd string) workspace.GitStatusInfo
	GitDiffSummary(ctx context.Context, cwd string) workspace.DiffSummary
	GitFileDiff(ctx context.Context, repoRoot, relPath string, untracked bool) ([]string, string)
	ListSkills(ctx context.Context, cwd string) []discover.Skill
	PreflightFork(ctx context.Context, cwd string) (manager.ForkPreflight, error)

	OwnsJournal() bool
	SetResumeAfterRestart(on bool)
	ResumeAfterReload() (resumed, waiting int, err error)
	PendingAutoResume() int
	InterruptedWork(taskID string) (manager.InterruptedWork, bool)
	InterruptedSessions() int
	ReloadBlockingSessions() int
	ReloadBlockingSessionNames() []string
}

// Network is the phone link and the peer connections. They belong to the session owner: one per
// machine, outliving any window. Peers are named as PeerEntries lists them; the owner resolves
// the name, so credentials never reach a window.
type Network interface {
	RemoteState() RemoteState
	RemoteStart(serverURL, hostToken, localListen string) error
	// RemoteStop stops the phone link. revoke is for turning remote control off on purpose: it
	// also stops it coming back on restart and forgets the link, so the next start issues a new
	// one. Without it the relay keeps the tunnel and connected phones stay attached.
	RemoteStop(revoke bool) error
	RemoteRotate() (newURL string, err error)
	// RemoteMoveRelay tells connected phones the link's new relay address, then reconnects there.
	RemoteMoveRelay(serverURL, hostToken string) (told int, err error)

	PeerEntries() []PeerEntry
	PeerDelete(storageName string) (bool, error)
	PeerListener() PeerListenerState
	PeerListen(listenAddr string) (PeerListenerState, error)
	PeerStopListen() error
	PeerInvite() (uri string, expiresAt time.Time, err error)
	PeerPair(inv peer.InviteURI) (PeerPairResult, error)
	PeerPing(peerName string) ([]PeerPingResult, error)
	PeerTasks(peerName string) ([]peer.PeerTaskSummary, error)
	PeerCatalog(ctx context.Context, target PeerRef) ([]peer.PeerTaskSummary, error)
	PeerResolveRepo(target PeerRef, cwd string) (PeerRepoResult, error)
	PeerFork(target PeerRef, req manager.ForkRequest, destMode, destPath string) (peer.ForkResponse, error)
	PeerPull(peerName, remoteTaskID, localRepoDir string) (localBranch string, hasChanges bool, err error)
	PeerUpdate(peerName string, req peer.UpdatePeerRequest) (peer.UpdatePeerResponse, error)
}
