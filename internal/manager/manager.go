package manager

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/store"
)

// Update notifies the TUI whenever any task, message stream, or attention state changes.
type Update struct {
	TaskID string
	Kind   string // "tasks", "event", "state"
}

// ToolEntry tracks a single tool call's live status inside a task's timeline.
type ToolEntry struct {
	ID     string
	Name   string
	Info   string
	Status core.ToolStatus
}

// TimelineItem is a clean, render-ready item for the prose-first chat view.
type TimelineItem struct {
	Kind        string // "user", "assistant", "thinking", "tool", "system", "error", "side"
	Harness     core.Harness
	Text        string
	Attachments []core.Attachment `json:",omitempty"`
	Tool        *ToolEntry
	Side        *core.SideSubagentUpdate
	Timestamp   time.Time

	// Earlier marks what came before the session's current thread: the conversation a fork
	// carried over, or the threads before a /compact. Only the current thread is ever rebuilt
	// from its transcript (see resetThreadLocked).
	Earlier bool `json:",omitempty"`
}

// Equal reports whether it and o show the same thing.
func (it TimelineItem) Equal(o TimelineItem) bool {
	if it.Kind != o.Kind || it.Harness != o.Harness || it.Text != o.Text || !it.Timestamp.Equal(o.Timestamp) || it.Earlier != o.Earlier {
		return false
	}
	if !slices.Equal(it.Attachments, o.Attachments) {
		return false
	}
	if (it.Tool == nil) != (o.Tool == nil) || it.Tool != nil && *it.Tool != *o.Tool {
		return false
	}
	return (it.Side == nil) == (o.Side == nil) && (it.Side == nil || *it.Side == *o.Side)
}

// TaskSnapshot is an immutable snapshot of a task safe for TUI rendering.
type TaskSnapshot struct {
	Task              core.Task
	ProjectRoot       string
	NativeID          string
	PendingInput      *core.InputRequest
	PendingCount      int // unanswered requests including PendingInput (more may queue behind it)
	LastActivity      string
	LatestThought     string
	LastMessageAt     time.Time
	LastLocalTurnAt   time.Time
	RunningSince      time.Time
	Steps             []core.StepItem
	Subagents         []core.SubagentInfo
	RunningSubagents  int
	BgTasks           []core.BgTaskInfo
	Summary           string
	NeedsReply        bool
	LastUser          string
	LastAssistant     string
	QueuedPrompts     []string
	QueuedPromptIDs   []string
	InterruptingQueue bool
	QueuePaused       bool
	Timeline          []TimelineItem
	TimelineRev       uint64
	TimelineLen       int
	TimelineOmitted   bool
	Live              bool
	PendingHandoff    bool
	ContextTokens     int
	ContextWindow     int
	ContextEstimated  bool
	HasOlderHistory   bool
	Supervision       *core.Supervision // nil when the session isn't supervised
	Supervises        string            // the session this one is the supervisor of
}

// IsEmpty reports whether the session has not started any conversation or work yet
// (0 turns, no native thread, no pending handoff/fork, idle, no background work).
func (s TaskSnapshot) IsEmpty() bool {
	if s.Task.ID == "" || s.Task.Archived || s.Task.State != core.StateIdle {
		return false
	}
	if s.NativeID != "" || s.Live || s.PendingHandoff || s.PendingInput != nil || len(s.QueuedPrompts) > 0 {
		return false
	}
	if s.Task.ForkedFrom != nil && s.Task.ForkedFrom.NativeForkFrom != "" {
		return false
	}
	if s.RunningSubagents > 0 || len(s.BgTasks) > 0 || len(s.Subagents) > 0 {
		return false
	}
	if s.LastUser != "" || s.LastAssistant != "" || s.HasOlderHistory {
		return false
	}
	return countConversationTurns(s.Timeline) == 0
}

type queuedPrompt struct {
	id          string
	moving      bool // reserved while a side sub-agent starts
	text        string
	attachments []core.Attachment
	shown       bool // already in the timeline (re-queued after a busy harness refused it)
	delivery    *agentDelivery
}

type claudeBgConflict struct {
	reqID       string
	bgID        string
	prompt      string
	attachments []core.Attachment
}

type managedTask struct {
	task         core.Task
	bridgeToken  string // DXH_TASK_TOKEN handed to this task's harness subprocess
	runs         []core.Run
	nativeID     string
	liveAdapter  adapter.Adapter
	pendingInput *core.InputRequest
	// pendingQueue holds further unanswered requests behind pendingInput (e.g. parallel tool
	// permissions, or a background subagent's prompt). Answering one shows the next.
	pendingQueue    []*core.InputRequest
	lastActivity    string
	latestThought   string
	lastLocalTurnAt time.Time
	runningSince    time.Time
	// lastAdapterEventAt is when our own live adapter last emitted any event; the transcript
	// watcher uses it to tell our subprocess's writes from a foreign process's.
	lastAdapterEventAt time.Time
	// bgOwner is the live adapter that reported subagents/bgTasks via EventBackground
	// (claude); its state is cleared when that adapter goes away.
	bgOwner adapter.Adapter
	// relaunchWhenQuiet defers restarting an idle adapter (to apply new model/permission
	// flags) until its background work finishes, instead of killing that work.
	relaunchWhenQuiet bool
	// lastTurnCancelled marks that the current/last turn ended because the user cancelled
	// it, so its interrupt "error" (state or TurnDone, in either order) isn't shown as a
	// failure and the queue stays paused. Cleared when a new turn starts.
	lastTurnCancelled bool
	steps             []core.StepItem
	subagents         []core.SubagentInfo
	bgTasks           []core.BgTaskInfo
	queuedPrompts     []queuedPrompt
	queuePaused       bool
	lastSentPrompt    queuedPrompt
	// modelFallbackTried: this prompt already fell back from a model the harness refused
	// (see modelFallbackLocked); reset by the next prompt the user sends.
	modelFallbackTried   bool
	pendingBgConflict    *claudeBgConflict
	forkNextResume       bool
	launching            bool
	launchGen            uint64
	launchCancel         context.CancelFunc
	interruptingForQueue bool
	interruptRequestedAt time.Time
	cancelRequestedAt    time.Time
	dispatchingQueued    bool // A prompt is pending acceptance by the adapter.
	dispatchingQueuedAt  time.Time
	timeline             []TimelineItem
	pendingHandoff       string              // prepended to next user prompt after switching harness or delegating parked brief
	pendingPark          *pendingParkRequest // armed by /park to save completed assistant summary as a Markdown brief
	activeDeliveries     []*agentDelivery    // agent-to-agent deliveries attached to the currently running turn
	deferredDeliveries   []*agentDelivery    // agent deliveries waiting for background work to complete after main turn ended
	deliveriesQuietSince time.Time           // since when nothing runs that could still settle those (see tendDeliveries)
	sup                  *supervision        // another agent checking this session's turns (supervise.go)
	turnEnds             int                 // how many turns ended, to tell a stale check
	fallingBack          bool                // a refused model is being replaced; the prompt goes out again (applyModelFallback)

	// Track whether the latest timeline item is an open streaming text/thinking block.
	streamTextIdx  int
	streamThinkIdx int
	toolIndex      map[string]int

	// External transcript file watcher metadata (for sessions running in another CLI/app).
	transcriptPath    string
	lastReplyID       string // the transcript reply whose model was last weighed (see followReplyLocked)
	lastFileMod       time.Time
	lastFileSize      int64
	externalActive    bool
	hydrated          hydrationMark // history the timeline was last rebuilt from (see hydrate.go)
	hydrateTurns      int           // highest user-turn window loaded from the native transcript
	hydrateMaxItems   int           // highest item ceiling loaded from the native transcript
	storeHasMore      bool          // true when SQLite holds older events beyond the startup window
	transcriptHasMore bool          // true when the native transcript has older items before timeline[0]
	timelineRev       uint64        // monotonic revision bumped on every timeline mutation
	cachedLastMsg     time.Time     // latest user/assistant timestamp in mt.timeline (maintained in O(1))
	contextTokens     int
	contextWindow     int
	contextEstimated  bool

	// launchEnv is the environment of the window that last drove this session, which its
	// harness launches start from (SetLaunchEnv). Memory only: never persisted or logged.
	launchEnv []string
}

const (
	startupEventLimit    = 2000 // initial SQLite events loaded per task on startup (older loaded on demand)
	olderHistoryTurnStep = 50   // extra user turns loaded per LoadOlderHistory request
	olderHistoryItemStep = 4000 // extra item ceiling per LoadOlderHistory request
	trimTriggerTurns     = 80   // trim idle in-RAM timeline once it exceeds this many user turns
	trimTriggerItems     = 2500 // ...or this many timeline items
	trimKeepTurns        = 60   // keep this many recent user turns after trimming
	trimKeepMaxItems     = 2000 // hard cap on kept items after trimming
)

// beginLaunchLocked marks a fresh adapter launch in progress and returns a cancelable
// context and monotonic generation so CancelTurn / DetachForNative / KillTask / Close can
// immediately abort a blocked Start/Resume subprocess and release harness locks.
func (mt *managedTask) beginLaunchLocked() (context.Context, uint64) {
	if mt.launchCancel != nil {
		mt.launchCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	mt.launching = true
	mt.launchGen++
	mt.launchCancel = cancel
	return ctx, mt.launchGen
}

// clearLaunchLocked invalidates any in-flight adapter launch and cancels its context.
func (mt *managedTask) clearLaunchLocked() {
	mt.launching = false
	mt.launchGen++
	if mt.launchCancel != nil {
		mt.launchCancel()
		mt.launchCancel = nil
	}
}

// finishLaunchLocked completes the active launch for gen and releases its context cancel func.
func (mt *managedTask) finishLaunchLocked(gen uint64) {
	if gen != 0 && mt.launchGen != gen {
		return
	}
	mt.launching = false
	if mt.launchCancel != nil {
		mt.launchCancel()
		mt.launchCancel = nil
	}
}

// isLaunchSuperseded reports whether the launch attempt identified by (runID, launchGen)
// has been cancelled, replaced, or abandoned.
func (m *Manager) isLaunchSuperseded(taskID, runID string, launchGen uint64) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mt, ok := m.tasks[taskID]
	if !ok || mt.task.ActiveRunID != runID || !mt.launching {
		return true
	}
	if launchGen != 0 && mt.launchGen != launchGen {
		return true
	}
	return false
}

// bumpTimelineLocked advances the task's monotonic timeline revision (never 0).
// Caller must hold m.mu.Lock() (or own mt exclusively during construction).
func (mt *managedTask) bumpTimelineLocked() {
	mt.timelineRev++
	if mt.timelineRev == 0 {
		mt.timelineRev = 1
	}
}

func (mt *managedTask) appendTimelineLocked(it TimelineItem) {
	mt.timeline = append(mt.timeline, it)
	if (it.Kind == "user" || it.Kind == "assistant") && it.Timestamp.After(mt.cachedLastMsg) {
		mt.cachedLastMsg = it.Timestamp
	}
	mt.bumpTimelineLocked()
}

func (mt *managedTask) resetTimelineLocked() {
	mt.timeline = nil
	mt.streamTextIdx = -1
	mt.streamThinkIdx = -1
	mt.toolIndex = make(map[string]int)
	mt.cachedLastMsg = time.Time{}
	mt.bumpTimelineLocked()
}

// carriedRunID is the run ID on stored events a fork copied from its source conversation, so
// they're never taken for the fork's own thread.
const carriedRunID = "carried"

// ownRunsLocked lists the session's runs on its own harness. A session keeps one harness for
// life, but in older versions /switch moved one between harnesses: their threads on the others are
// sessions of their own, listed in the Catalog like any other.
func (mt *managedTask) ownRunsLocked() []core.Run {
	out := make([]core.Run, 0, len(mt.runs))
	for _, r := range mt.runs {
		if r.Harness == mt.task.ActiveHarness {
			out = append(out, r)
		}
	}
	return out
}

// splitTimelineLocked separates the earlier conversation from the current thread. Neither may
// be appended to or changed in place: they can share mt.timeline's memory.
func (mt *managedTask) splitTimelineLocked() (earlier, thread []TimelineItem) {
	n := 0
	for n < len(mt.timeline) && mt.timeline[n].Earlier {
		n++
	}
	earlier, thread = mt.timeline[:n:n], mt.timeline[n:len(mt.timeline):len(mt.timeline)]
	if !slices.ContainsFunc(thread, func(it TimelineItem) bool { return it.Earlier }) {
		return earlier, thread
	}
	// A session an older /switch moved away and back has another thread in the middle of its own.
	thread = nil
	for _, it := range mt.timeline[n:] {
		if it.Earlier {
			earlier = append(earlier, it)
		} else {
			thread = append(thread, it)
		}
	}
	return earlier, thread
}

// threadTimelineLocked is the part of the timeline that belongs to the current thread.
func (mt *managedTask) threadTimelineLocked() []TimelineItem {
	_, thread := mt.splitTimelineLocked()
	return thread
}

// hasEarlierThreadsLocked reports whether the store may hold conversation from before the
// current thread.
func (mt *managedTask) hasEarlierThreadsLocked() bool {
	return len(mt.runs) > 1 || (mt.task.ForkedFrom != nil && !mt.task.ForkedFrom.NativeForked)
}

// resetThreadLocked clears the current thread's items, keeping the earlier conversation, so the
// thread can be rebuilt from its transcript. A thread's transcript knows nothing of what came
// before it, so rebuilding must never touch that — except on a native fork whose own transcript
// now holds the full pre-fork history, where carried preview rows are dropped to avoid duplicates.
func (mt *managedTask) resetThreadLocked() (dropCarried bool) {
	if mt.task.ForkedFrom != nil && mt.task.ForkedFrom.NativeForked && len(mt.runs) <= 1 {
		mt.resetTimelineLocked()
		mt.storeHasMore = false
		return true
	}
	kept, _ := mt.splitTimelineLocked()
	storeHasMore := mt.storeHasMore && mt.hasEarlierThreadsLocked()
	mt.resetTimelineLocked()
	if len(kept) > 0 {
		mt.timeline = kept
		mt.cachedLastMsg = latestTimelineMessageTime(kept)
	}
	mt.storeHasMore = storeHasMore
	return false
}

// replayEventsLocked rebuilds the timeline from stored events, marking those of any run but the
// current one as earlier conversation.
func (mt *managedTask) replayEventsLocked(events []core.Event) {
	run := ""
	for i, ev := range events {
		if i > 0 && ev.RunID != run {
			// Another thread: its text and tool IDs have nothing to do with the last one's.
			mt.streamTextIdx = -1
			mt.streamThinkIdx = -1
			mt.toolIndex = make(map[string]int)
		}
		run = ev.RunID
		n := len(mt.timeline)
		mt.applyHistoricalEvent(ev)
		if ev.RunID != "" && ev.RunID != mt.task.ActiveRunID {
			for ; n < len(mt.timeline); n++ {
				mt.timeline[n].Earlier = true
			}
		}
	}
}

// ErrTurnRunning is returned by LoadOlderHistory when the task is actively streaming a turn.
var ErrTurnRunning = errors.New("wait for the current turn to finish before loading older history")

func (mt *managedTask) hasOlderHistoryLocked() bool {
	return mt.storeHasMore || mt.transcriptHasMore
}

func (mt *managedTask) hydrateWindowLocked() (minTurns, maxItems int) {
	minTurns = max(discover.DefaultHydrateTurns, mt.hydrateTurns)
	thread := mt.threadTimelineLocked()
	if cur := countTimelineUserTurns(thread); cur > minTurns {
		minTurns = cur + 5
	}
	maxItems = max(discover.DefaultHydrateMaxItems, mt.hydrateMaxItems)
	if cur := len(thread); cur > maxItems {
		maxItems = cur + 500
	}
	return minTurns, maxItems
}

func countTimelineUserTurns(items []TimelineItem) int {
	n := 0
	for _, it := range items {
		if it.Kind == "user" && strings.TrimSpace(it.Text) != "" {
			n++
		}
	}
	return n
}

func countHistoryUserTurns(items []discover.HistoryMessage) int {
	n := 0
	for _, it := range items {
		if it.Role == "user" && strings.TrimSpace(it.Text) != "" {
			n++
		}
	}
	return n
}

// timelineLooksLegacyTruncated flags timelines persisted under the old 120-item cap so
// already-imported sessions self-heal on first open without needing a manual /history reload.
func timelineLooksLegacyTruncated(items []TimelineItem) bool {
	n := len(items)
	if n == 0 {
		return false
	}
	if countTimelineUserTurns(items) == 0 {
		return true
	}
	return n >= 100 && n <= 125
}

// AdapterFactory allows tests to inject mock adapters; defaults to adapter.New.
type AdapterFactory func(core.Harness) (adapter.Adapter, error)

// Manager supervises multiple parallel harness adapters and persists normalized state.
type Manager struct {
	hqTopicsMu       sync.Mutex // serializes topic patches with topic deletion and tagged spawns
	mu               sync.RWMutex
	forkMu           sync.Mutex     // serializes worktree creation & /fork gc
	pendingForkPaths map[string]int // in-flight remote fork worktree paths protected from /fork gc
	store            *store.Store
	statusPath       string
	bridgeSockPath   string
	factory          AdapterFactory
	stopClaudeBgFn   func(ctx context.Context, bgID string, env []string) error
	tasks            map[string]*managedTask
	sessionMeta      map[string]core.SessionMeta
	// killedNative maps "<harness>:<native_id>" of killed (archived) tasks to when they were
	// killed; discovery hides those native sessions unless they show newer activity.
	killedNative map[string]time.Time
	// archivedPeerNative preserves "<harness>:<native_id>" -> archived peer-owned task so
	// killing another peer's fork never leaks its native session or metadata to other peers.
	archivedPeerNative map[string]core.Task
	// interrupted holds work lost when dxh stopped a session's subprocess (quit, /reload
	// force, crash) keyed by task ID, until a /reload picks it back up.
	interrupted        map[string]InterruptedWork
	resumeAfterRestart bool   // the coming shutdown is a /reload: record its interruptions for automatic pickup
	uncleanExit        bool   // the coming shutdown is unplanned (panic/kill): recorded as a crash
	drain              string // why the owner is on its way out, refusing new turns (drain.go)

	parentMu sync.RWMutex
	parentOf map[string]string // task -> parent task, mirrored from m.tasks for notify

	// In-flight journal (inflight.go): only the TUI that claimed it writes and clears it.
	journalOwner      bool
	lastInflight      string // last journal content written (persist worker only)
	interruptedPurged bool   // loadInterruptedWork dropped stale records; the owner persists that
	parked            map[string]core.ParkedItem
	providerUsage     map[core.Harness]core.ProviderUsage
	providerPerms     map[core.Harness]core.ProviderPermissions
	theme             string
	remoteURL         string
	remoteToken       string
	parkedDir         string
	updates           chan Update
	subMu             sync.RWMutex
	subs              map[int]chan Update
	watchers          map[int]func(Update)
	nextSubID         int
	stopWatch         chan struct{}
	stopOnce          sync.Once

	lastStatusText string
	hasLastStatus  bool

	persistMu     sync.Mutex
	persistCond   *sync.Cond
	persistQueue  []func()
	persistClosed bool
	persistDone   chan struct{}
	// pumps tracks running event pumps so Close can let them flush buffered reply text
	// into the persist queue before it is closed.
	pumps sync.WaitGroup
	// stopPumps tells pumps to flush and exit even if an adapter never closes its events
	// channel; closed by Close after a grace period for natural draining.
	stopPumps     chan struct{}
	stopPumpsOnce sync.Once
	shuttingDown  bool // set by Close under mu; startOrResumeAdapter then refuses to pump

	// Sub-agent clean-up (subagent_gc.go).
	subagentGCHours       atomic.Int32  // idle hours before a sub-agent is archived; 0 = off
	subagentGCKick        chan struct{} // sweep now (the window changed)
	subagentGCOnce        sync.Once
	subagentGCArchived    int               // archived since TakeSubagentGCNotice last ran (under mu)
	subagentGCTotal       int               // archived since start, for SubagentGCNoticeSince (under mu)
	subagentGCNoticeHours int               // the window those sweeps used (under mu)
	openTasks             map[string]string // the session each window has open, by window; never swept (under mu)
	afterSubagentGCPlan   func()            // tests: runs between a sweep's plan and its archiving
	deliverySeq           atomic.Uint64
	deliveries            map[uint64]*agentDelivery // open agent messages (agent_messaging.go)
	outboxMu              sync.Mutex                // one flushOutbox at a time
	heldHQReplies         map[string]int            // rollover holds, guarded by mu
	lastAgentMessages     string                    // last saved open messages (persist worker only)
	restoredAt            time.Time                 // when RecoverInFlightWork took up saved messages

	// Scheduled jobs (cron.go).
	cronMu       sync.Mutex    // one change to the jobs, or one start of a run, at a time; taken before mu
	cronWakeCh   chan struct{} // the jobs changed: look at them again
	cronDone     chan struct{} // closed when the scheduler has stopped; nil if it never started (under cronMu)
	cronClosed   bool          // under cronMu
	cronStarting atomic.Int32  // runs being started

	// Background Topic Monitor (topic_monitor.go).
	topicMonDisabled    atomic.Bool
	topicMonMu          sync.Mutex
	topicMonDirty       map[string]time.Time
	topicMonLastRun     map[string]time.Time
	topicMonFailures    map[string]int
	topicMonInFlight    map[string]chan struct{}
	topicMonStartupAt   time.Time
	topicMonWakeCh      chan struct{}
	topicMonDone        chan struct{}
	topicMonClosed      bool
	topicMonCancel      context.CancelFunc
	topicMonRunner      TopicMonitorRunner
	topicMonDebounce    time.Duration
	topicMonCooldown    time.Duration
	topicMonStartupWait time.Duration
}

func DefaultStatusPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".dxh", "status.txt")
}

func New(st *store.Store, statusPath string) (*Manager, error) {
	meta, _ := st.ListSessionMeta()
	if meta == nil {
		meta = make(map[string]core.SessionMeta)
	}
	parkedList, _ := st.ListParkedItems()
	parkedMap := make(map[string]core.ParkedItem, len(parkedList))
	for _, p := range parkedList {
		parkedMap[p.ID] = p
	}
	usageMap, _ := st.ListProviderUsage()
	if usageMap == nil {
		usageMap = make(map[core.Harness]core.ProviderUsage)
	}
	permsRaw, _ := st.ListProviderPermissions()
	permsMap := make(map[core.Harness]core.ProviderPermissions, 3)
	for _, h := range []core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude} {
		prof := discover.ProfileFor(h)
		if saved, ok := permsRaw[h]; ok {
			permsMap[h] = prof.NormalizePermissions(saved)
		} else {
			permsMap[h] = prof.DefaultPermissions()
		}
	}
	savedTheme, _ := st.GetSetting("theme")
	savedRemoteURL, _ := st.GetSetting("remote_server_url")
	savedRemoteToken, _ := st.GetSetting("remote_host_token")
	m := &Manager{
		store:          st,
		statusPath:     statusPath,
		factory:        adapter.New,
		stopClaudeBgFn: adapter.StopClaudeBackgroundSession,
		tasks:          make(map[string]*managedTask),
		sessionMeta:    meta,
		parked:         parkedMap,
		providerUsage:  usageMap,
		providerPerms:  permsMap,
		theme:          strings.TrimSpace(savedTheme),
		remoteURL:      strings.TrimSpace(savedRemoteURL),
		remoteToken:    strings.TrimSpace(savedRemoteToken),
		updates:        make(chan Update, 256),
		subs:           make(map[int]chan Update),
		stopWatch:      make(chan struct{}),
		stopPumps:      make(chan struct{}),
		persistDone:    make(chan struct{}),
		subagentGCKick: make(chan struct{}, 1),
		cronWakeCh:     make(chan struct{}, 1),
		topicMonWakeCh: make(chan struct{}, 1),
	}
	savedGCHours, _ := st.GetSetting(subagentGCSettingKey)
	m.subagentGCHours.Store(int32(parseSubagentGCHours(savedGCHours)))
	if savedTopicMon, _ := st.GetSetting(TopicsAutoMonitorSetting); strings.EqualFold(strings.TrimSpace(savedTopicMon), "off") {
		m.topicMonDisabled.Store(true)
	}
	m.persistCond = sync.NewCond(&m.persistMu)
	go m.persistLoop()
	if err := m.loadFromStore(); err != nil {
		m.closePersist()
		return nil, err
	}
	m.loadInterruptedWork()
	m.loadSupervision()
	m.writeStatusFileLocked()
	go m.watchExternalLoop()
	return m, nil
}

func (m *Manager) persistLoop() {
	defer close(m.persistDone)
	for {
		m.persistMu.Lock()
		for len(m.persistQueue) == 0 && !m.persistClosed {
			m.persistCond.Wait()
		}
		if len(m.persistQueue) == 0 && m.persistClosed {
			m.persistMu.Unlock()
			return
		}
		fn := m.persistQueue[0]
		m.persistQueue[0] = nil
		m.persistQueue = m.persistQueue[1:]
		if len(m.persistQueue) == 0 && cap(m.persistQueue) > 256 {
			m.persistQueue = nil
		}
		m.persistMu.Unlock()
		if fn != nil {
			runPersistFn(fn)
		}
	}
}

func runPersistFn(fn func()) {
	defer core.RecoverPanic("manager.persist")
	fn()
}

// enqueuePersist appends a SQLite write onto a single FIFO worker so background
// persistence never runs out-of-order and never holds m.mu.Lock().
func (m *Manager) enqueuePersist(fn func()) {
	if fn == nil || m.store == nil {
		return
	}
	m.persistMu.Lock()
	if m.persistClosed {
		m.persistMu.Unlock()
		return
	}
	m.persistQueue = append(m.persistQueue, fn)
	m.persistCond.Signal()
	m.persistMu.Unlock()
}

// saveLatestTask writes the task's current in-memory row rather than the snapshot taken when
// the write was queued. Writes are queued after m.mu is released, so two goroutines can
// enqueue snapshots in the opposite order to the changes they captured and the older one
// would land last (e.g. a pump's state save undoing a rename). Holding the read lock across
// the write keeps reparenting and archival ordered with these saves. Archived tasks have
// already saved their final state. Only call it from the persist worker (it takes m.mu).
func (m *Manager) saveLatestTask(snapshot core.Task) {
	m.mu.RLock()
	if mt, ok := m.tasks[snapshot.ID]; ok {
		_ = m.store.UpdateTask(mt.task)
	}
	m.mu.RUnlock()
	m.syncInflight() // a state change (turn started/ended) shows up in the journal too
}

func (m *Manager) closePersist() {
	m.persistMu.Lock()
	if !m.persistClosed {
		m.persistClosed = true
		m.persistCond.Broadcast()
	}
	m.persistMu.Unlock()
	if m.persistDone != nil {
		<-m.persistDone
	}
}

// SessionMeta returns persisted inbox metadata (last seen timestamp & pin flag) for key.
func (m *Manager) SessionMeta(key string) core.SessionMeta {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.sessionMeta[key]
}

// AllSessionMeta returns a snapshot of all persisted session inbox metadata (excluding folder
// pin/archive entries) so catalog and sidebar renders avoid per-session RPC loops.
func (m *Manager) AllSessionMeta() map[string]core.SessionMeta {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]core.SessionMeta, len(m.sessionMeta))
	for k, v := range m.sessionMeta {
		if strings.HasPrefix(k, folderMetaPrefix) {
			continue
		}
		out[k] = v
	}
	return out
}

// Theme returns the persisted TUI color theme ID (empty means default "midnight").
func (m *Manager) Theme() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.theme
}

// SetTheme persists the active TUI color theme ID in SQLite.
func (m *Manager) SetTheme(themeID string) error {
	themeID = strings.TrimSpace(themeID)
	m.mu.Lock()
	m.theme = themeID
	m.mu.Unlock()
	defer m.notify("", UpdateSettings)
	if m.store != nil {
		return m.store.SetSetting("theme", themeID)
	}
	return nil
}

// RemoteConfig returns the configured remote relay server URL and optional host token.
// Persisted SQLite settings take precedence, falling back to DXH_REMOTE_URL / DXH_REMOTE_TOKEN.
// Setting reads a value from the persistent key-value settings table ("" if unset).
func (m *Manager) Setting(key string) string {
	if m.store == nil {
		return ""
	}
	v, _ := m.store.GetSetting(key)
	return v
}

// SettingKeysWithPrefix lists the non-empty settings whose key starts with prefix, the most
// recently saved first.
func (m *Manager) SettingKeysWithPrefix(prefix string) []string {
	if m.store == nil {
		return nil
	}
	keys, _ := m.store.SettingKeysWithPrefix(prefix)
	// Older windows enumerate HQ by the original prefix. Include current markers
	// in that read while leaving persisted keys and values intact.
	if prefix == core.LegacyHQRootPrefix {
		current, _ := m.store.SettingKeysWithPrefix(core.HQRootPrefix)
		return append(keys, current...)
	}
	return keys
}

// SaveSetting writes a value to the persistent key-value settings table, and tells every
// window.
func (m *Manager) SaveSetting(key, value string) error {
	if m.store == nil {
		return nil
	}
	if err := m.store.SetSetting(key, value); err != nil {
		return err
	}
	if key == TopicsAutoMonitorSetting {
		off := strings.EqualFold(strings.TrimSpace(value), "off")
		wasOff := m.topicMonDisabled.Swap(off)
		if wasOff && !off {
			m.scheduleTopicMonitorStartupSweep()
		}
	}
	m.notify("", UpdateSettings)
	return nil
}

func (m *Manager) RemoteConfig() (serverURL, hostToken string) {
	m.mu.RLock()
	serverURL = m.remoteURL
	hostToken = m.remoteToken
	m.mu.RUnlock()
	if serverURL == "" {
		serverURL = strings.TrimSpace(os.Getenv("DXH_REMOTE_URL"))
	}
	if hostToken == "" {
		hostToken = strings.TrimSpace(os.Getenv("DXH_REMOTE_TOKEN"))
	}
	return serverURL, hostToken
}

// SetRemoteConfig persists the remote relay server URL and optional host token.
func (m *Manager) SetRemoteConfig(serverURL, hostToken string) error {
	serverURL = strings.TrimSpace(serverURL)
	hostToken = strings.TrimSpace(hostToken)
	m.mu.Lock()
	m.remoteURL = serverURL
	m.remoteToken = hostToken
	m.mu.Unlock()
	defer m.notify("", UpdateSettings)
	if m.store != nil {
		if err := m.store.SetSetting("remote_server_url", serverURL); err != nil {
			return err
		}
		if err := m.store.SetSetting("remote_host_token", hostToken); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) providerPermissionsLocked(h core.Harness) core.ProviderPermissions {
	if p, ok := m.providerPerms[h]; ok {
		return p
	}
	return discover.ProfileFor(h).DefaultPermissions()
}

// ProviderPermissions returns the effective persisted permission & sandbox policy for h.
func (m *Manager) ProviderPermissions(h core.Harness) core.ProviderPermissions {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.providerPermissionsLocked(h)
}

// AllProviderPermissions returns a snapshot of permission policies for all supported harnesses.
func (m *Manager) AllProviderPermissions() map[core.Harness]core.ProviderPermissions {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[core.Harness]core.ProviderPermissions, 3)
	for _, h := range []core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude} {
		out[h] = m.providerPermissionsLocked(h)
	}
	return out
}

// SetProviderPermissions validates, persists, and applies per-provider permission tuning.
// When native launch flags or sandbox policy change, any idle live adapters for that harness
// are cleanly closed so the next prompt seamlessly resumes with the new policy.
func (m *Manager) SetProviderPermissions(p core.ProviderPermissions) (int, error) {
	if p.Harness == "" {
		return 0, fmt.Errorf("harness is required")
	}
	prof := discover.ProfileFor(p.Harness)
	norm := prof.NormalizePermissions(p)
	norm.UpdatedAt = time.Now()

	var toClose []adapter.Adapter
	var restartedIDs []string
	m.mu.Lock()
	prev := m.providerPermissionsLocked(norm.Harness)
	if m.providerPerms == nil {
		m.providerPerms = make(map[core.Harness]core.ProviderPermissions)
	}
	m.providerPerms[norm.Harness] = norm
	nativeChanged := prev.NativeMode != norm.NativeMode || prev.Sandbox != norm.Sandbox
	if nativeChanged {
		for _, mt := range m.tasks {
			if mt.task.ActiveHarness != norm.Harness || (mt.liveAdapter == nil && !mt.launching) {
				continue
			}
			if mt.liveAdapter != nil && mt.task.State == core.StateIdle && mt.pendingInput == nil && !hasBackgroundWorkLocked(mt) {
				toClose = append(toClose, mt.liveAdapter)
				mt.liveAdapter = nil
				restartedIDs = append(restartedIDs, mt.task.ID)
				continue
			}
			// Busy (turn running, waiting on you, background work, or still starting): never
			// kill that, but relaunch with the new mode/sandbox before the next prompt — a
			// tightened permission must not silently stay loose for the process's lifetime.
			mt.relaunchWhenQuiet = true
		}
	}
	m.mu.Unlock()

	if m.store != nil {
		if err := m.store.SaveProviderPermissions(norm); err != nil {
			return 0, err
		}
	}
	for _, ad := range toClose {
		go func(a adapter.Adapter) { _ = a.Close() }(ad)
	}
	for _, id := range restartedIDs {
		m.notify(id, "state")
	}
	m.notify("", "permissions")
	return len(toClose), nil
}

// ProviderUsageSnapshot returns a copy of the latest cached usage & weekly limits per harness.
func (m *Manager) ProviderUsageSnapshot() map[core.Harness]core.ProviderUsage {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[core.Harness]core.ProviderUsage, len(m.providerUsage))
	for h, u := range m.providerUsage {
		cp := u
		if len(u.Windows) > 0 {
			cp.Windows = append([]core.UsageWindow(nil), u.Windows...)
		}
		if len(u.Daily) > 0 {
			cp.Daily = append([]core.DailyTokenUsage(nil), u.Daily...)
		}
		out[h] = cp
	}
	return out
}

// RecordProviderUsage merges a live usage/rate-limit update (e.g. from Claude rate_limit_event
// or Codex account/rateLimits/updated) into manager state and persists it to SQLite.
func (m *Manager) RecordProviderUsage(u core.ProviderUsage) {
	if u.Harness == "" {
		return
	}
	now := time.Now()
	if u.UpdatedAt.IsZero() {
		u.UpdatedAt = now
	}
	m.mu.Lock()
	cur := m.providerUsage[u.Harness]
	cur.Harness = u.Harness
	if u.Plan != "" {
		cur.Plan = u.Plan
	}
	if u.ResetCredits > 0 {
		cur.ResetCredits = u.ResetCredits
	}
	if u.ExtraCredits != "" {
		cur.ExtraCredits = u.ExtraCredits
	}
	if len(u.Windows) > 0 {
		cur.Windows = discover.MergeUsageWindows(cur.Windows, u.Windows, now)
		cur.Note = ""
	} else if u.Note != "" && len(cur.Windows) == 0 {
		cur.Note = u.Note
	}
	if u.Local5h.Messages > 0 || u.Local5h.Sessions > 0 || u.Local5h.InputTokens > 0 || u.Local5h.OutputTokens > 0 || u.Local5h.CacheTokens > 0 {
		cur.Local5h = u.Local5h
	}
	if u.Local7d.Messages > 0 || u.Local7d.Sessions > 0 || u.Local7d.InputTokens > 0 || u.Local7d.OutputTokens > 0 || u.Local7d.CacheTokens > 0 {
		cur.Local7d = u.Local7d
	}
	if len(u.Daily) > 0 {
		cur.Daily = append([]core.DailyTokenUsage(nil), u.Daily...)
	}
	if u.Source != "" {
		cur.Source = u.Source
	}
	cur.UpdatedAt = u.UpdatedAt
	m.providerUsage[u.Harness] = cur
	m.mu.Unlock()

	if m.store != nil {
		go func(snapshot core.ProviderUsage) {
			_ = m.store.SaveProviderUsage(snapshot)
		}(cur)
	}
	m.notify(string(u.Harness), "usage")
}

// RefreshUsage probes all harnesses for fresh weekly/5h rate limits and local activity,
// merges them with persisted live snapshots, stores them, and returns the updated map.
// liveClaudePlanUsage asks a live Claude session for plan usage over its control channel.
// ok=false when no Claude session is live or none answered in time.
func (m *Manager) liveClaudePlanUsage(ctx context.Context) (json.RawMessage, bool) {
	m.mu.RLock()
	var reporters []adapter.PlanUsageReporter
	for _, mt := range m.tasks {
		if mt.task.ActiveHarness != core.HarnessClaude || mt.liveAdapter == nil {
			continue
		}
		if r, ok := mt.liveAdapter.(adapter.PlanUsageReporter); ok {
			reporters = append(reporters, r)
		}
	}
	m.mu.RUnlock()
	for i, r := range reporters {
		if i == 2 {
			break // one or two tries; the probe is the fallback
		}
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		raw, err := r.PlanUsage(cctx)
		cancel()
		if err == nil && len(raw) > 0 {
			return raw, true
		}
	}
	return nil, false
}

func (m *Manager) RefreshUsage(ctx context.Context) map[core.Harness]core.ProviderUsage {
	// Ask a live Claude session for plan usage first (its existing control channel, no new
	// process); only without one does discover start its short claude probe.
	if raw, ok := m.liveClaudePlanUsage(ctx); ok {
		if plan, wins, err := discover.ParseClaudePlanUsage(raw); err == nil && len(wins) > 0 {
			m.RecordProviderUsage(core.ProviderUsage{Harness: core.HarnessClaude, Plan: plan, Windows: wins, Source: "claude usage"})
			discover.NoteClaudePlanUsageFresh(time.Now())
		}
	}
	persisted := m.ProviderUsageSnapshot()
	fresh := discover.FetchAllUsage(ctx, persisted)
	now := time.Now()

	m.mu.Lock()
	for h, u := range fresh {
		cur := m.providerUsage[h]
		// Preserve any live stream windows that arrived concurrently while probing.
		u.Windows = discover.MergeUsageWindows(cur.Windows, u.Windows, now)
		if len(u.Windows) > 0 {
			u.Note = ""
		}
		if u.Plan == "" {
			u.Plan = cur.Plan
		}
		if len(u.Daily) == 0 && len(cur.Daily) > 0 {
			u.Daily = append([]core.DailyTokenUsage(nil), cur.Daily...)
		}
		m.providerUsage[h] = u
		if m.store != nil && (len(u.Windows) > 0 || len(u.Daily) > 0) {
			cp := u
			go func(snapshot core.ProviderUsage) {
				_ = m.store.SaveProviderUsage(snapshot)
			}(cp)
		}
	}
	m.mu.Unlock()
	m.notify("", "usage")
	return m.ProviderUsageSnapshot()
}

// MarkSessionSeen clears the unread badge and leaves questions open.
func (m *Manager) MarkSessionSeen(key string, at time.Time) {
	m.markSessionSeen(key, at, time.Time{})
}

// DismissSessionQuestion acknowledges the question from a specific turn.
func (m *Manager) DismissSessionQuestion(key string, askedAt time.Time) {
	now := time.Now()
	if askedAt.IsZero() {
		askedAt = now
	}
	if askedAt.After(now) {
		now = askedAt
	}
	m.markSessionSeen(key, now, askedAt)
}

func (m *Manager) markSessionSeen(key string, at, dismissedAt time.Time) {
	if key == "" {
		return
	}
	if at.IsZero() {
		at = time.Now()
	}
	m.mu.Lock()
	cur := m.sessionMeta[key]
	cur.Key = key
	changed := at.After(cur.LastSeenAt) || cur.MarkedUnread
	if at.After(cur.LastSeenAt) {
		cur.LastSeenAt = at
	}
	if dismissedAt.After(cur.QuestionDismissedAt) {
		cur.QuestionDismissedAt = dismissedAt
		changed = true
	}
	cur.MarkedUnread = false
	m.sessionMeta[key] = cur
	m.mu.Unlock()
	_ = m.store.UpsertSessionMeta(cur)
	if changed {
		m.notify("", "session_meta")
	}
}

// MarkSessionUnread explicitly marks a session as unread so it stays highlighted in
// both desktop Catalog and remote mobile clients until read or marked seen again.
func (m *Manager) MarkSessionUnread(key string) {
	if key == "" {
		return
	}
	m.mu.Lock()
	cur := m.sessionMeta[key]
	cur.Key = key
	changed := !cur.MarkedUnread
	cur.MarkedUnread = true
	m.sessionMeta[key] = cur
	m.mu.Unlock()
	_ = m.store.UpsertSessionMeta(cur)
	if changed {
		m.notify("", "session_meta")
	}
}

// saveLatestSessionMeta persists the latest session_meta snapshot for key through persistLoop.
func (m *Manager) saveLatestSessionMeta(key string) {
	if key == "" || m.store == nil {
		return
	}
	m.enqueuePersist(func() {
		m.mu.RLock()
		cur, ok := m.sessionMeta[key]
		m.mu.RUnlock()
		if ok && m.store != nil {
			_ = m.store.UpsertSessionMeta(cur)
		}
	})
}

// ToggleSessionPin toggles the pinned star for a session key and returns the new pinned state.
func (m *Manager) ToggleSessionPin(key string) bool {
	if key == "" {
		return false
	}
	m.mu.Lock()
	cur := m.sessionMeta[key]
	cur.Key = key
	cur.Pinned = !cur.Pinned
	m.sessionMeta[key] = cur
	m.mu.Unlock()
	m.saveLatestSessionMeta(key)
	m.notify("", "session_meta")
	return cur.Pinned
}

const folderMetaPrefix = "folder:"

// ToggleFolderPin toggles pin state for a project folder path (persisted in session_meta).
// Pinning records the pin timestamp so pinned folder tabs stay in a stable, user-chosen order.
func (m *Manager) ToggleFolderPin(cwd string) bool {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return false
	}
	cwd = filepath.Clean(cwd)
	key := folderMetaPrefix + cwd
	m.mu.Lock()
	cur := m.sessionMeta[key]
	cur.Key = key
	cur.Pinned = !cur.Pinned
	if cur.Pinned {
		cur.LastSeenAt = time.Now()
	}
	m.sessionMeta[key] = cur
	m.mu.Unlock()
	m.saveLatestSessionMeta(key)
	m.notify("", "folders")
	return cur.Pinned
}

// ToggleFolderArchive archives (or restores) a project folder: archived folders leave the
// Catalog folder bar and "All" inbox for the Archived tab. Pin state is kept, so restoring
// brings a pinned folder back to its place. Returns the new archived state.
func (m *Manager) ToggleFolderArchive(cwd string) bool {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return false
	}
	cwd = filepath.Clean(cwd)
	key := folderMetaPrefix + cwd
	m.mu.Lock()
	cur := m.sessionMeta[key]
	cur.Key = key
	if cur.ArchivedAt.IsZero() {
		cur.ArchivedAt = time.Now()
	} else {
		cur.ArchivedAt = time.Time{}
	}
	m.sessionMeta[key] = cur
	m.mu.Unlock()
	m.saveLatestSessionMeta(key)
	m.notify("", "folders")
	return !cur.ArchivedAt.IsZero()
}

// ArchivedFolders returns archived project folder paths mapped to when they were archived.
func (m *Manager) ArchivedFolders() map[string]time.Time {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]time.Time)
	for k, v := range m.sessionMeta {
		if !v.ArchivedAt.IsZero() && strings.HasPrefix(k, folderMetaPrefix) {
			if cwd := strings.TrimPrefix(k, folderMetaPrefix); cwd != "" {
				out[cwd] = v.ArchivedAt
			}
		}
	}
	return out
}

// PinnedFolders returns a snapshot of pinned project folder paths mapped to their pin time.
func (m *Manager) PinnedFolders() map[string]time.Time {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]time.Time)
	for k, v := range m.sessionMeta {
		if v.Pinned && strings.HasPrefix(k, folderMetaPrefix) {
			cwd := strings.TrimPrefix(k, folderMetaPrefix)
			if cwd != "" {
				out[cwd] = v.LastSeenAt
			}
		}
	}
	return out
}

// SetAdapterFactory overrides adapter creation (used by tests).
func (m *Manager) SetAdapterFactory(fn AdapterFactory) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.factory = fn
}

// SetBridgeSocketPath records the active local bridge socket path so spawned
// harness subprocesses receive DXH_BRIDGE_SOCK automatically.
func (m *Manager) SetBridgeSocketPath(path string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.bridgeSockPath = path
}

func (m *Manager) Updates() <-chan Update {
	return m.updates
}

// SubscribeUpdates registers an additional non-blocking update listener (e.g. remote control agent).
// Call the returned unsubscribe function when done.
func (m *Manager) SubscribeUpdates() (<-chan Update, func()) {
	ch := make(chan Update, 256)
	m.subMu.Lock()
	m.nextSubID++
	id := m.nextSubID
	if m.subs == nil {
		m.subs = make(map[int]chan Update)
	}
	m.subs[id] = ch
	m.subMu.Unlock()
	unsub := func() {
		m.subMu.Lock()
		delete(m.subs, id)
		m.subMu.Unlock()
	}
	return ch, unsub
}

// Watch calls fn with every update from now on, until stop is called. Unlike SubscribeUpdates
// nothing is dropped, so fn runs inside notify: it must return at once (record the update and
// wake a reader) and must never call back into the manager.
func (m *Manager) Watch(fn func(Update)) (stop func()) {
	m.subMu.Lock()
	m.nextSubID++
	id := m.nextSubID
	if m.watchers == nil {
		m.watchers = make(map[int]func(Update))
	}
	m.watchers[id] = fn
	m.subMu.Unlock()
	return func() {
		m.subMu.Lock()
		delete(m.watchers, id)
		m.subMu.Unlock()
	}
}

// Update kinds for state the host keeps beside the manager (internal/host). Only windows act on
// them; they change no session.
const (
	UpdateRemote = "remote" // the phone link's state
	UpdatePeers  = "peers"  // the peer list or the peer listener
)

// UpdateSettings says a setting changed (TaskID ""): every window reads settings again.
const UpdateSettings = "settings"

// Notify tells every update listener that something changed, for state the manager doesn't own
// itself (the host's phone link and peer connections).
func (m *Manager) Notify(taskID, kind string) { m.notify(taskID, kind) }

func (m *Manager) notify(taskID, kind string) {
	m.notifyOne(Update{TaskID: taskID, Kind: kind})
	// A session's snapshot counts its sub-agents' running work (activeChildStatsLocked), so a
	// change to a sub-agent is a change to every session above it too.
	for _, id := range m.ancestors(taskID) {
		m.notifyOne(Update{TaskID: id, Kind: kind})
	}
}

func (m *Manager) notifyOne(u Update) {
	select {
	case m.updates <- u:
	default:
	}
	m.subMu.RLock()
	for _, ch := range m.subs {
		select {
		case ch <- u:
		default:
		}
	}
	for _, fn := range m.watchers {
		fn(u)
	}
	m.subMu.RUnlock()
}

// linkParent records taskID's parent ("" to forget taskID) for notify, which can't take m.mu.
func (m *Manager) linkParent(taskID, parentID string) {
	m.parentMu.Lock()
	defer m.parentMu.Unlock()
	if parentID == "" {
		delete(m.parentOf, taskID)
		return
	}
	if m.parentOf == nil {
		m.parentOf = map[string]string{}
	}
	m.parentOf[taskID] = parentID
}

// ancestors lists taskID's parent, its parent, and so on.
func (m *Manager) ancestors(taskID string) []string {
	if taskID == "" {
		return nil
	}
	m.parentMu.RLock()
	defer m.parentMu.RUnlock()
	var out []string
	seen := map[string]bool{taskID: true}
	for id := m.parentOf[taskID]; id != "" && !seen[id]; id = m.parentOf[id] {
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func (m *Manager) loadFromStore() error {
	tasks, err := m.store.ListTasks(false)
	if err != nil {
		return err
	}
	if killed, err := m.store.ListArchivedNativeSessions(); err == nil {
		m.killedNative = killed
	}
	if allTasks, err := m.store.ListTasks(true); err == nil {
		for _, t := range allTasks {
			if !t.Archived || t.ForkedFrom == nil || t.ForkedFrom.SourcePeerID == "" {
				continue
			}
			runs, _ := m.store.ListRunsForTask(t.ID)
			if m.archivedPeerNative == nil {
				m.archivedPeerNative = make(map[string]core.Task)
			}
			for _, r := range runs {
				if r.NativeSessionID != "" {
					m.archivedPeerNative[string(r.Harness)+":"+r.NativeSessionID] = t
				}
			}
		}
	}
	for _, t := range tasks {
		// Any previously running task is dormant on fresh startup until prompted.
		if t.State == core.StateRunning || t.State == core.StateNeedsInput {
			t.State = core.StateIdle
			t.AttentionNote = ""
			_ = m.store.UpdateTask(t)
		}
		runs, _ := m.store.ListRunsForTask(t.ID)
		nativeID := ""
		for _, r := range runs {
			if r.ID == t.ActiveRunID {
				nativeID = r.NativeSessionID
				break
			}
		}
		mt := &managedTask{
			task:           t,
			runs:           runs,
			nativeID:       nativeID,
			pendingHandoff: t.PendingHandoff,
			lastActivity:   "Idle",
			streamTextIdx:  -1,
			streamThinkIdx: -1,
			toolIndex:      make(map[string]int),
		}
		events, _ := m.store.ListEvents(t.ID, startupEventLimit+1)
		if len(events) > startupEventLimit {
			events = events[len(events)-startupEventLimit:]
			mt.storeHasMore = true
		}
		mt.replayEventsLocked(events)
		if mt.task.Model == "" && nativeID != "" {
			if tr := discover.LocateTranscript(t.ActiveHarness, nativeID); tr != "" {
				mt.transcriptPath = tr
				if dm, de := discover.ProbeSessionModelEffort(t.ActiveHarness, tr); dm != "" {
					mt.task.Model = dm
					if de != "" && mt.task.Effort == "" {
						mt.task.Effort = de
					}
					_ = m.store.UpdateTask(mt.task)
				}
			}
		}
		m.tasks[t.ID] = mt
		m.linkParent(t.ID, t.ParentTaskID)
	}
	return nil
}

func (mt *managedTask) applyHistoricalEvent(ev core.Event) {
	switch ev.Type {
	case core.EventUserMessage:
		mt.streamTextIdx = -1
		mt.streamThinkIdx = -1
		mt.steps = nil
		mt.latestThought = ""
		mt.appendTimelineLocked(TimelineItem{
			Kind:        "user",
			Harness:     ev.Harness,
			Text:        ev.Text,
			Attachments: append([]core.Attachment(nil), ev.Attachments...),
			Timestamp:   ev.Timestamp,
		})
	case core.EventTextDelta:
		if mt.streamTextIdx >= 0 && mt.streamTextIdx < len(mt.timeline) && mt.timeline[mt.streamTextIdx].Kind == "assistant" {
			mt.timeline[mt.streamTextIdx].Text += ev.Text
			mt.bumpTimelineLocked()
		} else {
			mt.appendTimelineLocked(TimelineItem{
				Kind:      "assistant",
				Harness:   ev.Harness,
				Text:      ev.Text,
				Timestamp: ev.Timestamp,
			})
			mt.streamTextIdx = len(mt.timeline) - 1
		}
	case core.EventToolActivity:
		mt.streamTextIdx = -1
		mt.streamThinkIdx = -1
		mt.upsertTool(ev)
	case core.EventPlanUpdate:
		if len(ev.Steps) > 0 {
			mt.steps = append([]core.StepItem(nil), ev.Steps...)
		}
	case core.EventThinkDelta:
		if strings.TrimSpace(ev.Text) != "" {
			mt.latestThought = ev.Text
		}
	case core.EventSystemNote:
		mt.streamTextIdx = -1
		mt.streamThinkIdx = -1
		mt.appendTimelineLocked(TimelineItem{
			Kind:      "system",
			Harness:   ev.Harness,
			Text:      ev.Text,
			Timestamp: ev.Timestamp,
		})
	case core.EventSideSubagent:
		if ev.SideSubagent != nil {
			mt.upsertSideSubagent(*ev.SideSubagent, ev.Timestamp)
		}
	case core.EventError:
		mt.streamTextIdx = -1
		mt.streamThinkIdx = -1
		mt.appendTimelineLocked(TimelineItem{
			Kind:      "error",
			Harness:   ev.Harness,
			Text:      ev.Error,
			Timestamp: ev.Timestamp,
		})
	case core.EventTurnDone:
		mt.streamTextIdx = -1
		mt.streamThinkIdx = -1
		if ev.Text != "" {
			mt.appendTimelineLocked(TimelineItem{
				Kind:      "system",
				Harness:   ev.Harness,
				Text:      ev.Text,
				Timestamp: ev.Timestamp,
			})
		}
	}
}

func (mt *managedTask) upsertTool(ev core.Event) {
	if ev.ToolID != "" {
		if idx, ok := mt.toolIndex[ev.ToolID]; ok && idx < len(mt.timeline) && mt.timeline[idx].Tool != nil {
			t := mt.timeline[idx].Tool
			if ev.ToolName != "" {
				t.Name = ev.ToolName
			}
			if ev.ToolInfo != "" {
				t.Info = ev.ToolInfo
			}
			if ev.ToolState != "" {
				t.Status = ev.ToolState
			}
			mt.bumpTimelineLocked()
			return
		}
	}
	entry := &ToolEntry{
		ID:     ev.ToolID,
		Name:   ev.ToolName,
		Info:   ev.ToolInfo,
		Status: ev.ToolState,
	}
	if entry.Name == "" {
		entry.Name = "tool"
	}
	if entry.Status == "" {
		entry.Status = core.ToolRunning
	}
	mt.appendTimelineLocked(TimelineItem{
		Kind:      "tool",
		Harness:   ev.Harness,
		Tool:      entry,
		Timestamp: ev.Timestamp,
	})
	if ev.ToolID != "" {
		mt.toolIndex[ev.ToolID] = len(mt.timeline) - 1
	}
}

// CreateTask creates a new named task bound to a harness and working directory.
func (m *Manager) CreateTask(name string, harness core.Harness, cwd string) (core.Task, error) {
	return m.CreateTaskWithOptions(name, harness, cwd, "", "")
}

// CreateTaskWithOptions creates a new named task with optional model and reasoning effort settings.
func (m *Manager) CreateTaskWithOptions(name string, harness core.Harness, cwd, model, effort string) (core.Task, error) {
	return m.createTaskInternal("", name, harness, cwd, model, effort, "")
}

// CreateFreshTask creates an empty conversation with the source task's settings.
func (m *Manager) CreateFreshTask(taskID string) (core.Task, error) {
	m.mu.RLock()
	source, ok := m.tasks[taskID]
	var task core.Task
	if ok {
		task = source.task
	}
	m.mu.RUnlock()
	if !ok {
		return core.Task{}, fmt.Errorf("task %q not found", taskID)
	}
	var inheritedFork *core.ForkedFrom
	if task.ForkedFrom != nil && task.ForkedFrom.SourcePeerID != "" {
		inheritedFork = &core.ForkedFrom{
			SourcePeer:   task.ForkedFrom.SourcePeer,
			SourcePeerID: task.ForkedFrom.SourcePeerID,
			SourceTaskID: task.ID,
			SourceCwd:    task.Cwd,
		}
	}
	return m.createTaskInternalWithOrigin("", "", task.ActiveHarness, task.Cwd, task.Model, task.Effort, task.PermissionMode, inheritedFork)
}

func (m *Manager) createTaskInternal(parentTaskID, name string, harness core.Harness, cwd, model, effort string, permissionMode core.PermissionMode) (core.Task, error) {
	return m.createTaskInternalWithOrigin(parentTaskID, name, harness, cwd, model, effort, permissionMode, nil)
}

func (m *Manager) createTaskInternalWithOrigin(parentTaskID, name string, harness core.Harness, cwd, model, effort string, permissionMode core.PermissionMode, forkedFrom *core.ForkedFrom) (core.Task, error) {
	return m.createTaskInternalWithTopic(parentTaskID, name, harness, cwd, model, effort, permissionMode, forkedFrom, "")
}

func (m *Manager) createTaskInternalWithTopic(parentTaskID, name string, harness core.Harness, cwd, model, effort string, permissionMode core.PermissionMode, forkedFrom *core.ForkedFrom, topicSlug string) (core.Task, error) {
	name = strings.TrimSpace(name)
	model, effort = discover.ProfileFor(harness).NormalizeModelEffort(model, effort)
	if cwd == "" {
		wd, err := os.Getwd()
		if err != nil {
			cwd = "."
		} else {
			cwd = wd
		}
	} else {
		cwd = core.ExpandHome(cwd)
	}
	if abs, err := filepath.Abs(cwd); err == nil {
		cwd = abs
	}
	if name == "" {
		name = fmt.Sprintf("%s-%s", filepath.Base(cwd), string(harness))
	}

	now := time.Now()
	taskID := newID("t")
	runID := newID("r")

	if permissionMode == "" {
		permissionMode = m.ProviderPermissions(harness).DefaultMode
	}
	if permissionMode == "" {
		permissionMode = core.PermAuto
	}
	var topicRootCwd string
	m.mu.Lock()
	// Hold the session lock until the worker and its parent link are visible together.
	// A thread rollover can archive a parent only after its last worker has been moved.
	if parentTaskID != "" {
		parent := m.tasks[parentTaskID]
		if parent == nil {
			m.mu.Unlock()
			return core.Task{}, fmt.Errorf("parent task %q not found", parentTaskID)
		}
		if parent.task.PermissionMode == core.PermAsk {
			permissionMode = core.PermAsk
		}
		if forkedFrom == nil && parent.task.ForkedFrom != nil && parent.task.ForkedFrom.SourcePeerID != "" {
			forkedFrom = &core.ForkedFrom{
				SourcePeer:   parent.task.ForkedFrom.SourcePeer,
				SourcePeerID: parent.task.ForkedFrom.SourcePeerID,
				SourceTaskID: parent.task.ID,
				SourceCwd:    parent.task.Cwd,
			}
		}
		root := parent
		seen := map[string]bool{taskID: true, parentTaskID: true}
		for root.task.ParentTaskID != "" && !seen[root.task.ParentTaskID] {
			next := m.tasks[root.task.ParentTaskID]
			if next == nil {
				break
			}
			seen[root.task.ParentTaskID] = true
			root = next
		}
		topicRootCwd = root.task.Cwd
	}
	var topic core.HQTopic
	if topicSlug != "" {
		topicDir := cwd
		if topicRootCwd != "" {
			topicDir = topicRootCwd
		}
		topic = newHQTopic(HQProjectRoot(topicDir), topicSlug)
	}
	task := core.Task{
		ID:             taskID,
		ParentTaskID:   parentTaskID,
		Name:           name,
		Cwd:            cwd,
		ActiveHarness:  harness,
		ActiveRunID:    runID,
		Model:          strings.TrimSpace(model),
		Effort:         strings.TrimSpace(effort),
		PermissionMode: permissionMode,
		State:          core.StateIdle,
		ForkedFrom:     forkedFrom,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	run := core.Run{
		ID:        runID,
		TaskID:    taskID,
		Harness:   harness,
		Cwd:       cwd,
		CreatedAt: now,
		UpdatedAt: now,
	}

	var err error
	if topicSlug == "" {
		err = m.store.CreateTaskAndRun(task, run)
	} else {
		err = m.store.CreateTaskAndRunInHQTopic(task, run, topic)
	}
	if err != nil {
		m.mu.Unlock()
		return core.Task{}, err
	}

	mt := &managedTask{
		task:           task,
		runs:           []core.Run{run},
		lastActivity:   "Ready",
		streamTextIdx:  -1,
		streamThinkIdx: -1,
		toolIndex:      make(map[string]int),
	}

	m.tasks[task.ID] = mt
	m.linkParent(task.ID, task.ParentTaskID)
	m.writeStatusFileLocked()
	m.mu.Unlock()

	m.notify(task.ID, "tasks")
	if topicSlug != "" {
		m.notify("", UpdateHQTopics)
	}
	if parentTaskID != "" {
		m.noteTopicActivity(cwd)
		if topicRootCwd != "" && topicRootCwd != cwd {
			m.noteTopicActivity(topicRootCwd)
		}
	}
	return task, nil
}

// Discover scans agy, codex, and claude for existing native sessions and annotates
// any sessions already linked to active dxh tasks.
func (m *Manager) Discover(ctx context.Context, opts discover.Options) discover.Result {
	res := discover.All(ctx, opts)
	res.Sessions = m.withoutKilled(res.Sessions)
	m.annotateDiscovered(res.Sessions)
	return res
}

// killedSlack tolerates a native transcript's last message landing slightly after dxh
// recorded the kill (e.g. a final write as the subprocess shut down).
const killedSlack = time.Minute

// withoutKilled drops native sessions that belong to killed dxh tasks, unless they have
// activity after the kill (e.g. the user resumed them in the native CLI).
func (m *Manager) withoutKilled(sessions []discover.Session) []discover.Session {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.killedNative) == 0 {
		return sessions
	}
	out := sessions[:0:0]
	for _, s := range sessions {
		if m.isKilledNativeLocked(s.Harness, s.SessionID, s.UpdatedAt) {
			continue
		}
		out = append(out, s)
	}
	return out
}

// IsKilledNative reports whether a discovered native session belongs to a killed dxh task
// and has no activity since the kill (so it should stay hidden).
func (m *Manager) IsKilledNative(h core.Harness, sessionID string, updatedAt time.Time) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.isKilledNativeLocked(h, sessionID, updatedAt)
}

// KilledNative returns the full map of killed native session keys ("harness:sessionID") to
// their kill timestamps so catalog scans can check all discovered sessions in one read.
func (m *Manager) KilledNative() map[string]time.Time {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]time.Time, len(m.killedNative))
	for k, v := range m.killedNative {
		out[k] = v
	}
	return out
}

// IsNativeKilledAt evaluates the killed-native rule against a map returned by KilledNative.
func IsNativeKilledAt(killed map[string]time.Time, h core.Harness, sessionID string, updatedAt time.Time) bool {
	if len(killed) == 0 {
		return false
	}
	killedAt, ok := killed[string(h)+":"+sessionID]
	return ok && !updatedAt.After(killedAt.Add(killedSlack))
}

func (m *Manager) isKilledNativeLocked(h core.Harness, sessionID string, updatedAt time.Time) bool {
	killedAt, ok := m.killedNative[string(h)+":"+sessionID]
	return ok && !updatedAt.After(killedAt.Add(killedSlack))
}

// DiscoverProvider scans a single provider harness so the TUI can stream results progressively.
func (m *Manager) DiscoverProvider(ctx context.Context, h core.Harness, opts discover.Options) ([]discover.Session, error) {
	list, err := discover.One(ctx, h, opts)
	if err != nil {
		return nil, err
	}
	list = m.withoutKilled(list)
	m.annotateDiscovered(list)
	return list, nil
}

func trimTaskName(name string) string {
	name = strings.TrimSpace(name)
	r := []rune(name)
	if len(r) > 44 {
		return string(r[:43]) + "…"
	}
	return name
}

func (m *Manager) annotateDiscovered(sessions []discover.Session) {
	m.mu.Lock()

	byNative := make(map[string]*managedTask)
	for _, mt := range m.tasks {
		if mt.nativeID != "" {
			key := string(mt.task.ActiveHarness) + ":" + mt.nativeID
			byNative[key] = mt
		}
		for _, r := range mt.ownRunsLocked() {
			if r.NativeSessionID != "" {
				key := string(r.Harness) + ":" + r.NativeSessionID
				if _, exists := byNative[key]; !exists {
					byNative[key] = mt
				}
			}
		}
	}

	var toPersist []core.Task
	for i := range sessions {
		s := &sessions[i]
		key := string(s.Harness) + ":" + s.SessionID
		if mt, ok := byNative[key]; ok {
			changed := false
			// Sync native title updates (e.g. session auto-titled or renamed in agy/codex/claude)
			// unless the user explicitly set a custom name inside dxh.
			if !mt.task.CustomName && strings.TrimSpace(s.Title) != "" {
				// A session started by another session's message is natively titled
				// "[Message from X]: …"; keep only the message text.
				synced := trimTaskName(core.CleanAgentLabel(s.Title))
				if synced != "" && synced != mt.task.Name {
					mt.task.Name = synced
					changed = true
				}
			}
			if mt.task.Model == "" && s.Model != "" {
				mt.task.Model = s.Model
				if mt.task.Effort == "" && s.Effort != "" {
					mt.task.Effort = s.Effort
				}
				changed = true
			}
			if len(s.Subagents) > 0 && len(mt.subagents) == 0 {
				mt.subagents = append([]core.SubagentInfo(nil), s.Subagents...)
			}
			if changed {
				toPersist = append(toPersist, mt.task)
			}

			s.Imported = true
			s.DxhTaskID = mt.task.ID
			s.DxhTaskName = mt.task.Name
			if mt.task.State != "" && mt.task.State != core.StateIdle {
				s.Status = string(mt.task.State)
			}
		}
	}
	m.mu.Unlock()

	for _, t := range toPersist {
		m.enqueuePersist(func() { m.saveLatestTask(t) })
	}
}

// ImportSession attaches an existing native harness session to a dxh Task,
// hydrating recent history turns so the prose view shows prior context immediately.
func (m *Manager) ImportSession(ctx context.Context, s discover.Session, customName string) (core.Task, error) {
	// Reuse existing active task if already imported (hydrating history if empty).
	m.mu.Lock()
	for _, mt := range m.tasks {
		if mt.task.ActiveHarness == s.Harness && mt.nativeID == s.SessionID {
			if s.Transcript != "" && mt.transcriptPath == "" {
				mt.transcriptPath = s.Transcript
			}
			t := mt.task
			m.mu.Unlock()
			_, _ = m.SyncHistory(ctx, t.ID, false)
			return t, nil
		}
	}
	m.mu.Unlock()

	cwd := s.Cwd
	if cwd == "" {
		if wd, err := os.Getwd(); err == nil {
			cwd = wd
		} else {
			cwd = "."
		}
	}
	customNamed := strings.TrimSpace(customName) != ""
	name := strings.TrimSpace(customName)
	if name == "" {
		name = strings.TrimSpace(s.Title)
	}
	if name == "" {
		name = fmt.Sprintf("%s-%s", filepath.Base(cwd), string(s.Harness))
	}
	name = trimTaskName(name)

	now := time.Now()
	taskID := newID("t")
	runID := newID("r")

	tPath := s.Transcript
	if tPath == "" {
		tPath = discover.LocateTranscript(s.Harness, s.SessionID)
	}
	s.Transcript = tPath

	// Hydrate prior history before persisting so UpdatedAt reflects the last message time
	// (not the moment the user happened to open/import the session).
	hRes := discover.HydrateHistoryTurns(ctx, s, discover.DefaultHydrateTurns, discover.DefaultHydrateMaxItems)
	hist := hRes.Messages
	lastMsgAt := latestHistoryTime(hist)
	if lastMsgAt.IsZero() && !s.UpdatedAt.IsZero() {
		lastMsgAt = s.UpdatedAt
	}
	if lastMsgAt.IsZero() && tPath != "" {
		if info, err := os.Stat(tPath); err == nil {
			lastMsgAt = info.ModTime()
		}
	}
	if lastMsgAt.IsZero() {
		lastMsgAt = now
	}

	modelName := strings.TrimSpace(s.Model)
	effortName := strings.TrimSpace(s.Effort)
	if modelName == "" && tPath != "" {
		modelName, effortName = discover.ProbeSessionModelEffort(s.Harness, tPath)
	}

	defaultPerm := m.ProviderPermissions(s.Harness).DefaultMode
	if defaultPerm == "" {
		defaultPerm = core.PermAuto
	}
	task := core.Task{
		ID:             taskID,
		Name:           name,
		CustomName:     customNamed,
		Cwd:            cwd,
		ActiveHarness:  s.Harness,
		ActiveRunID:    runID,
		Model:          modelName,
		Effort:         effortName,
		PermissionMode: defaultPerm,
		State:          core.StateIdle,
		CreatedAt:      now,
		UpdatedAt:      lastMsgAt,
	}
	run := core.Run{
		ID:              runID,
		TaskID:          taskID,
		Harness:         s.Harness,
		NativeSessionID: s.SessionID,
		Cwd:             cwd,
		CreatedAt:       now,
		UpdatedAt:       lastMsgAt,
	}

	if err := m.store.CreateTask(task); err != nil {
		return core.Task{}, err
	}
	if err := m.store.CreateRun(run); err != nil {
		return core.Task{}, err
	}

	mt := &managedTask{
		task:              task,
		runs:              []core.Run{run},
		nativeID:          s.SessionID,
		transcriptPath:    tPath,
		lastActivity:      "Imported · ready to resume",
		streamTextIdx:     -1,
		streamThinkIdx:    -1,
		toolIndex:         make(map[string]int),
		hydrateTurns:      discover.DefaultHydrateTurns,
		hydrateMaxItems:   discover.DefaultHydrateMaxItems,
		transcriptHasMore: hRes.HasMore,
	}
	if tPath != "" {
		if active, note := discover.ProbeTranscriptActivity(s.Harness, tPath); active {
			mt.task.State = core.StateRunning
			mt.lastActivity = note
			mt.externalActive = true
			mt.runningSince = inferExternalRunningSince(hist, time.Now())
		}
		if info, err := os.Stat(tPath); err == nil {
			mt.lastFileMod = info.ModTime()
			mt.lastFileSize = info.Size()
		}
	}

	m.hydrateArtifactLinksForSession(taskID, cwd, s.SessionID, hist)
	appendHydratedItems(m.store, mt, taskID, runID, s.Harness, hist, lastMsgAt)
	if s.Harness == core.HarnessAgy && tPath != "" {
		mt.subagents = discover.DiscoverAgySubagents(tPath)
		mt.bgTasks = discover.DiscoverAgyBgTasks(tPath)
	}

	m.mu.Lock()
	m.tasks[task.ID] = mt
	m.linkParent(task.ID, task.ParentTaskID)
	m.writeStatusFileLocked()
	m.mu.Unlock()

	m.notify(task.ID, "tasks")
	return task, nil
}

// SyncHistory hydrates conversation history from the provider's native store.
// When force is false, it skips tasks that already have user/assistant messages.
func (m *Manager) SyncHistory(ctx context.Context, taskID string, force bool) (int, error) {
	m.mu.RLock()
	mt, ok := m.tasks[taskID]
	if !ok {
		m.mu.RUnlock()
		return 0, fmt.Errorf("task %q not found", taskID)
	}
	hasMessages := false
	for _, item := range mt.timeline {
		if item.Kind == "user" || item.Kind == "assistant" {
			hasMessages = true
			break
		}
	}
	nativeID := mt.nativeID
	harness := mt.task.ActiveHarness
	runID := mt.task.ActiveRunID
	cwd := mt.task.Cwd
	modelName := mt.task.Model
	taskUpdated := mt.task.UpdatedAt
	trPath := mt.transcriptPath
	startLocalTurnAt := mt.lastLocalTurnAt
	minTurns, maxItems := mt.hydrateWindowLocked()
	thread := mt.threadTimelineLocked()
	legacyTrunc := !mt.storeHasMore && timelineLooksLegacyTruncated(thread)
	beforeItems := len(thread)
	beforeTurns := countTimelineUserTurns(thread)
	m.mu.RUnlock()

	if nativeID == "" {
		return 0, nil
	}

	// Always refresh agy subagent & background task/timer state, native model info, and context
	// occupancy when opening a session, even if history is already hydrated.
	var subs []core.SubagentInfo
	var bgs []core.BgTaskInfo
	var detectedModel, detectedEffort string
	var ctxProbe discover.SessionContext
	transcriptNewer := false
	if trPath == "" {
		trPath = discover.LocateTranscript(harness, nativeID)
	}
	if trPath != "" {
		if info, err := os.Stat(trPath); err == nil && !taskUpdated.IsZero() && info.ModTime().After(taskUpdated.Add(2*time.Second)) {
			transcriptNewer = true
		}
		detectedModel, detectedEffort = discover.ProbeSessionModelEffort(harness, trPath)
		effModel := modelName
		if effModel == "" {
			effModel = detectedModel
		}
		ctxProbe = discover.ProbeSessionContext(harness, trPath, effModel)
		if harness == core.HarnessAgy {
			subs = discover.DiscoverAgySubagents(trPath)
			bgs = discover.DiscoverAgyBgTasks(trPath)
		}
	}

	if !force && hasMessages && !transcriptNewer && !legacyTrunc {
		changed := false
		m.mu.Lock()
		if mt, ok := m.tasks[taskID]; ok {
			if trPath != "" && mt.transcriptPath == "" {
				mt.transcriptPath = trPath
			}
			if ctxProbe.UsedTokens > 0 && (mt.contextTokens != ctxProbe.UsedTokens || mt.contextWindow != ctxProbe.WindowTokens) {
				mt.contextTokens = ctxProbe.UsedTokens
				mt.contextWindow = ctxProbe.WindowTokens
				mt.contextEstimated = ctxProbe.Estimated
				changed = true
			}
			if detectedModel != "" && mt.task.Model == "" {
				mt.task.Model = detectedModel
				if detectedEffort != "" && mt.task.Effort == "" {
					mt.task.Effort = detectedEffort
				}
				tCopy := mt.task
				m.enqueuePersist(func() { m.saveLatestTask(tCopy) })
				changed = true
			}
			if harness == core.HarnessAgy && len(subs) > 0 && !subagentsEqual(mt.subagents, subs) {
				mt.subagents = subs
				changed = true
			}
			if harness == core.HarnessAgy && !bgTasksEqual(mt.bgTasks, bgs) {
				mt.bgTasks = bgs
				changed = true
			}
		}
		m.mu.Unlock()
		if changed {
			m.notify(taskID, "event")
		}
		return 0, nil
	}

	hRes := discover.HydrateHistoryTurns(ctx, discover.Session{
		Harness:    harness,
		SessionID:  nativeID,
		Cwd:        cwd,
		Transcript: trPath,
	}, minTurns, maxItems)
	hist := hRes.Messages
	m.hydrateArtifactLinksForSession(taskID, cwd, nativeID, hist)
	if len(hist) == 0 && len(subs) == 0 && len(bgs) == 0 && ctxProbe.UsedTokens == 0 {
		return 0, nil
	}

	now := time.Now()
	m.mu.Lock()
	mt, ok = m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return 0, nil
	}
	if mt.task.ActiveRunID != runID { // moved on to another thread meanwhile (/compact)
		m.mu.Unlock()
		return 0, nil
	}
	// Never wipe a live turn's timeline if the user sent a prompt while HydrateHistory was running.
	if mt.task.State == core.StateRunning || !mt.lastLocalTurnAt.Equal(startLocalTurnAt) {
		if trPath != "" && mt.transcriptPath == "" {
			mt.transcriptPath = trPath
		}
		if harness == core.HarnessAgy && len(subs) > 0 {
			mt.subagents = subs
		}
		if harness == core.HarnessAgy && len(bgs) > 0 {
			mt.bgTasks = bgs
		}
		m.mu.Unlock()
		return 0, nil
	}
	if trPath != "" && mt.transcriptPath == "" {
		mt.transcriptPath = trPath
	}
	if ctxProbe.UsedTokens > 0 {
		mt.contextTokens = ctxProbe.UsedTokens
		mt.contextWindow = ctxProbe.WindowTokens
		mt.contextEstimated = ctxProbe.Estimated
	}
	if harness == core.HarnessAgy {
		mt.subagents = subs
		mt.bgTasks = bgs
	}
	var hydratedEvents []core.Event
	var updatedTask *core.Task
	applyHist := len(hist) > 0
	// If we only probed because the persisted timeline looked legacy-truncated, skip rewriting
	// when the transcript does not actually hold more history than we already have.
	if applyHist && !force && hasMessages && !transcriptNewer && legacyTrunc {
		if len(hist) <= beforeItems && countHistoryUserTurns(hist) <= beforeTurns {
			applyHist = false
		}
	}
	if len(hist) > 0 {
		mt.hydrateTurns = max(mt.hydrateTurns, minTurns)
		mt.hydrateMaxItems = max(mt.hydrateMaxItems, maxItems)
		mt.transcriptHasMore = hRes.HasMore
	}
	var dropCarried bool
	if applyHist {
		dropCarried = mt.resetThreadLocked()
		fallback := latestHistoryTime(hist)
		if fallback.IsZero() {
			fallback = mt.task.UpdatedAt
		}
		if fallback.IsZero() {
			fallback = now
		}
		hydratedEvents = applyHydratedItems(mt, taskID, runID, harness, hist, fallback)
		mt.markHydrated(historySignature(hist))
		if ts := latestHistoryTime(hist); !ts.IsZero() {
			mt.task.UpdatedAt = ts
			tCopy := mt.task
			updatedTask = &tCopy
		}
	}
	// Rewrite history through the ordered queue, enqueued under m.mu: writes queued earlier
	// land first (and are replaced), and a prompt sent right after lands after the rewrite
	// instead of being wiped by it.
	if applyHist || updatedTask != nil {
		replace := applyHist
		clearCarried := dropCarried
		m.enqueuePersist(func() {
			if clearCarried {
				_ = m.store.ReplaceThreadEvents(taskID, carriedRunID, nil)
			}
			if replace {
				_ = m.store.ReplaceThreadEvents(taskID, runID, hydratedEvents)
			}
			if updatedTask != nil {
				m.saveLatestTask(*updatedTask)
			}
		})
	}
	m.mu.Unlock()

	m.notify(taskID, "event")
	if !applyHist {
		return 0, nil
	}
	return len(hist), nil
}

// LoadOlderHistory expands a task's loaded timeline with earlier persisted events (from SQLite)
// and/or an older window from the native transcript. It returns the number of newly visible items
// added and whether even older history still exists.
func (m *Manager) LoadOlderHistory(ctx context.Context, taskID string) (added int, hasMore bool, err error) {
	m.mu.RLock()
	mt, ok := m.tasks[taskID]
	if !ok {
		m.mu.RUnlock()
		return 0, false, fmt.Errorf("task %q not found", taskID)
	}
	if mt.task.State == core.StateRunning {
		more := mt.hasOlderHistoryLocked()
		m.mu.RUnlock()
		return 0, more, ErrTurnRunning
	}
	storeHasMore := mt.storeHasMore
	nativeID := mt.nativeID
	harness := mt.task.ActiveHarness
	runID := mt.task.ActiveRunID
	cwd := mt.task.Cwd
	trPath := mt.transcriptPath
	startLocalTurnAt := mt.lastLocalTurnAt
	thread := mt.threadTimelineLocked()
	beforeItems := len(thread)
	beforeTurns := countTimelineUserTurns(thread)
	nextTurns := max(discover.DefaultHydrateTurns, mt.hydrateTurns, beforeTurns) + olderHistoryTurnStep
	nextMaxItems := max(discover.DefaultHydrateMaxItems, mt.hydrateMaxItems, beforeItems) + olderHistoryItemStep
	m.mu.RUnlock()

	// First, load any remaining persisted events from SQLite that startup skipped.
	if storeHasMore {
		events, err := m.store.ListEvents(taskID, 0)
		if err != nil {
			return 0, true, err
		}
		m.mu.Lock()
		mt, ok = m.tasks[taskID]
		if !ok {
			m.mu.Unlock()
			return 0, false, nil
		}
		if mt.task.State == core.StateRunning || !mt.lastLocalTurnAt.Equal(startLocalTurnAt) {
			more := mt.hasOlderHistoryLocked()
			m.mu.Unlock()
			return 0, more, ErrTurnRunning
		}
		prevLen := len(mt.timeline)
		mt.resetTimelineLocked()
		mt.replayEventsLocked(events)
		mt.storeHasMore = false
		added = max(0, len(mt.timeline)-prevLen)
		hasMore = mt.hasOlderHistoryLocked()
		m.mu.Unlock()
		if added > 0 {
			m.notify(taskID, "event")
			return added, hasMore, nil
		}
		if !hasMore {
			m.notify(taskID, "event")
			return 0, false, nil
		}
		// Refresh baseline before falling through to transcript hydration.
		m.mu.RLock()
		beforeItems = len(mt.threadTimelineLocked())
		m.mu.RUnlock()
		nextTurns = max(nextTurns, beforeTurns+olderHistoryTurnStep)
		nextMaxItems = max(nextMaxItems, beforeItems+olderHistoryItemStep)
	}

	if nativeID == "" {
		m.mu.Lock()
		if mt, ok := m.tasks[taskID]; ok {
			mt.transcriptHasMore = false
		}
		m.mu.Unlock()
		m.notify(taskID, "event")
		return 0, false, nil
	}
	if trPath == "" {
		trPath = discover.LocateTranscript(harness, nativeID)
	}
	if harness != core.HarnessCodex && trPath == "" {
		m.mu.Lock()
		if mt, ok := m.tasks[taskID]; ok {
			mt.transcriptHasMore = false
		}
		m.mu.Unlock()
		m.notify(taskID, "event")
		return 0, false, nil
	}

	hRes := discover.HydrateHistoryTurns(ctx, discover.Session{
		Harness:    harness,
		SessionID:  nativeID,
		Cwd:        cwd,
		Transcript: trPath,
	}, nextTurns, nextMaxItems)
	m.hydrateArtifactLinksForSession(taskID, cwd, nativeID, hRes.Messages)

	m.mu.Lock()
	mt, ok = m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return 0, false, nil
	}
	if mt.task.State == core.StateRunning || !mt.lastLocalTurnAt.Equal(startLocalTurnAt) || mt.task.ActiveRunID != runID {
		more := mt.hasOlderHistoryLocked()
		m.mu.Unlock()
		return 0, more, ErrTurnRunning
	}
	if trPath != "" && mt.transcriptPath == "" {
		mt.transcriptPath = trPath
	}
	if len(hRes.Messages) == 0 {
		if ctx.Err() != nil {
			more := mt.hasOlderHistoryLocked()
			m.mu.Unlock()
			return 0, more, ctx.Err()
		}
		mt.transcriptHasMore = false
		m.mu.Unlock()
		m.notify(taskID, "event")
		return 0, false, nil
	}

	mt.hydrateTurns = max(mt.hydrateTurns, nextTurns)
	mt.hydrateMaxItems = max(mt.hydrateMaxItems, nextMaxItems)
	mt.transcriptHasMore = hRes.HasMore

	prevLen := len(mt.timeline)
	thread = mt.threadTimelineLocked()
	prevTurns := countTimelineUserTurns(thread)
	if len(hRes.Messages) > len(thread) || countHistoryUserTurns(hRes.Messages) > prevTurns {
		dropCarried := mt.resetThreadLocked()
		fallback := latestHistoryTime(hRes.Messages)
		if fallback.IsZero() {
			fallback = mt.task.UpdatedAt
		}
		if fallback.IsZero() {
			fallback = time.Now()
		}
		hydratedEvents := applyHydratedItems(mt, taskID, runID, harness, hRes.Messages, fallback)
		mt.markHydrated(historySignature(hRes.Messages))
		added = max(0, len(mt.timeline)-prevLen)
		m.enqueuePersist(func() {
			if dropCarried {
				_ = m.store.ReplaceThreadEvents(taskID, carriedRunID, nil)
			}
			_ = m.store.ReplaceThreadEvents(taskID, runID, hydratedEvents)
		})
	} else {
		mt.transcriptHasMore = false
	}
	hasMore = mt.hasOlderHistoryLocked()
	m.mu.Unlock()

	m.notify(taskID, "event")
	return added, hasMore, nil
}

func appendHydratedItems(st *store.Store, mt *managedTask, taskID, runID string, harness core.Harness, hist []discover.HistoryMessage, fallbackTime time.Time) {
	evs := applyHydratedItems(mt, taskID, runID, harness, hist, fallbackTime)
	mt.markHydrated(historySignature(hist))
	if st == nil {
		return
	}
	_ = st.AppendEvents(evs)
}

func applyHydratedItems(mt *managedTask, taskID, runID string, harness core.Harness, hist []discover.HistoryMessage, fallbackTime time.Time) []core.Event {
	evs := make([]core.Event, 0, len(hist))
	for i, h := range hist {
		ts := h.Timestamp
		if ts.IsZero() {
			ts = fallbackTime
		}
		switch h.Role {
		case "user":
			mt.steps = nil
			mt.latestThought = ""
			atts := append([]core.Attachment(nil), h.Attachments...)
			ev := core.Event{
				TaskID:      taskID,
				RunID:       runID,
				Harness:     harness,
				Type:        core.EventUserMessage,
				Text:        h.Text,
				Attachments: atts,
				Timestamp:   ts,
			}
			mt.appendTimelineLocked(TimelineItem{Kind: "user", Harness: harness, Text: h.Text, Attachments: atts, Timestamp: ts})
			evs = append(evs, ev)
		case "tool":
			tid := fmt.Sprintf("hist-%d", i)
			status := h.ToolState
			if status == "" {
				status = core.ToolCompleted
			}
			ev := core.Event{
				TaskID:    taskID,
				RunID:     runID,
				Harness:   harness,
				Type:      core.EventToolActivity,
				ToolID:    tid,
				ToolName:  h.ToolName,
				ToolInfo:  h.ToolInfo,
				ToolState: status,
				Timestamp: ts,
			}
			mt.upsertTool(ev)
			evs = append(evs, ev)
		case "plan":
			if len(h.Steps) > 0 {
				mt.steps = append([]core.StepItem(nil), h.Steps...)
				evs = append(evs, core.Event{
					TaskID:    taskID,
					RunID:     runID,
					Harness:   harness,
					Type:      core.EventPlanUpdate,
					Steps:     h.Steps,
					Timestamp: ts,
				})
			}
		case "thinking":
			if strings.TrimSpace(h.Text) != "" {
				mt.latestThought = h.Text
				mt.appendTimelineLocked(TimelineItem{Kind: "thinking", Harness: harness, Text: h.Text, Timestamp: ts})
			}
		default:
			ev := core.Event{
				TaskID:    taskID,
				RunID:     runID,
				Harness:   harness,
				Type:      core.EventTextDelta,
				Text:      h.Text,
				Timestamp: ts,
			}
			mt.appendTimelineLocked(TimelineItem{Kind: "assistant", Harness: harness, Text: h.Text, Timestamp: ts})
			evs = append(evs, ev)
		}
	}
	return evs
}

// SpawnParallel creates a sibling task sharing parentTask's working directory.

// SpawnParallelWithOptions creates a sibling task with optional model and reasoning effort overrides.
// SpawnParallelWithOptions creates a child session linked to parentTaskID in the same cwd
// with an explicit optional model and reasoning effort.

// SpawnParallelInDir creates a child session linked to parentTaskID, optionally in a custom
// working directory (such as a fresh git worktree under .dxh/worktrees/).
func (m *Manager) SpawnParallelInDir(parentTaskID, name string, harness core.Harness, customCwd, model, effort string) (core.Task, error) {
	m.mu.RLock()
	parent, ok := m.tasks[parentTaskID]
	var cwd, parentName string
	if ok {
		cwd = parent.task.Cwd
		parentName = parent.task.Name
	}
	m.mu.RUnlock()

	if !ok {
		return core.Task{}, fmt.Errorf("parent task %q not found", parentTaskID)
	}
	if strings.TrimSpace(customCwd) != "" {
		cwd = strings.TrimSpace(customCwd)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = fmt.Sprintf("%s/%s", parentName, string(harness))
	}
	return m.createTaskInternal(parentTaskID, name, harness, cwd, model, effort, "")
}

// FindTaskByNameOrID locates an active task by exact ID, exact name (case-insensitive),
// or unique prefix match. Ambiguous references (several tasks share the name, or the
// prefix matches more than one) report not found; use ResolveTask for the reason.
func (m *Manager) FindTaskByNameOrID(ref string) (core.Task, bool) {
	t, err := m.ResolveTask(ref)
	return t, err == nil
}

// ResolveTask locates an active task by exact ID, exact name (case-insensitive), or
// unique name prefix. When several tasks share the exact name (or a prefix matches
// more than one), it returns an error listing the candidate IDs instead of guessing.
func (m *Manager) ResolveTask(ref string) (core.Task, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return core.Task{}, errors.New("session reference is empty")
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	if mt, ok := m.tasks[ref]; ok {
		return mt.task, nil
	}
	low := strings.ToLower(ref)
	var exact, prefix []core.Task
	for _, mt := range m.tasks {
		name := strings.ToLower(mt.task.Name)
		if name == low {
			exact = append(exact, mt.task)
		} else if strings.HasPrefix(name, low) {
			prefix = append(prefix, mt.task)
		}
	}
	pick := func(cands []core.Task, what string) (core.Task, error) {
		if len(cands) == 1 {
			return cands[0], nil
		}
		ids := make([]string, 0, len(cands))
		for _, t := range cands {
			ids = append(ids, fmt.Sprintf("%s (%s)", t.ID, t.Name))
		}
		sort.Strings(ids)
		return core.Task{}, fmt.Errorf("session %q is ambiguous: %d sessions %s; use one of the IDs: %s",
			ref, len(cands), what, strings.Join(ids, ", "))
	}
	if len(exact) > 0 {
		return pick(exact, "have that name")
	}
	if len(prefix) > 0 {
		// Exact-name prefixes of other sessions (e.g. "api" vs "api-tests") never reach here.
		return pick(prefix, "match that prefix")
	}
	return core.Task{}, fmt.Errorf("session %q not found", ref)
}

// SetTaskModelEffort updates a task's model and reasoning effort, applying live to the
// running adapter when supported (or cleanly detaching an idle adapter so the next prompt uses the new flags).
func (m *Manager) SetTaskModelEffort(taskID, model, effort string) error {
	m.mu.Lock()
	mt, ok := m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("task %q not found", taskID)
	}
	model, effort = discover.ProfileFor(mt.task.ActiveHarness).NormalizeModelEffort(model, effort)
	ad := mt.liveAdapter
	var cfgAd adapter.ConfigurableAdapter
	if ad != nil {
		cfgAd, _ = ad.(adapter.ConfigurableAdapter)
	}
	if cfgAd != nil {
		// Live switch: only record the new model once the adapter accepted it, so a
		// rejected switch never shows (or persists) a model the harness isn't running.
		m.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := cfgAd.SetModelEffort(ctx, model, effort); err != nil {
			m.noteModelSwitchFailed(taskID, model, effort, err)
			return err
		}
		m.mu.Lock()
		if mt, ok = m.tasks[taskID]; !ok {
			m.mu.Unlock()
			return fmt.Errorf("task %q not found", taskID)
		}
		mt.task.Model = model
		mt.task.Effort = effort
		mt.task.ModelPending = false // the live harness runs it already
		t := mt.task
		m.enqueuePersist(func() { m.saveLatestTask(t) })
		m.mu.Unlock()
		m.notify(taskID, "tasks")
		return nil
	}
	mt.task.Model = model
	mt.task.Effort = effort
	mt.task.ModelPending = true // until the harness is (re)launched with it
	t := mt.task
	isIdle := mt.task.State == core.StateIdle
	var closeIdle adapter.Adapter
	if ad != nil {
		if isIdle && !hasBackgroundWorkLocked(mt) {
			// E.g. Claude takes --model / --effort as CLI flags: close idle subprocess so next turn relaunches with new settings.
			closeIdle = ad
			mt.liveAdapter = nil
			mt.relaunchWhenQuiet = false
		} else {
			// Busy (running turn or background shells/subagents): never kill that work;
			// relaunch with the new flags before the next prompt once it's quiet.
			mt.relaunchWhenQuiet = true
		}
	} else if mt.launching {
		// The subprocess is starting with the old flags: relaunch before the next prompt.
		mt.relaunchWhenQuiet = true
	}
	m.enqueuePersist(func() { m.saveLatestTask(t) })
	m.mu.Unlock()

	if closeIdle != nil {
		_ = closeIdle.Close()
	}
	m.notify(taskID, "tasks")
	return nil
}

// noteModelSwitchFailed records a rejected live model switch in the task's timeline.
func (m *Manager) noteModelSwitchFailed(taskID, model, effort string, cause error) {
	m.mu.Lock()
	mt, ok := m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return
	}
	now := time.Now()
	harness := mt.task.ActiveHarness
	note := fmt.Sprintf("Model switch to %s failed: %v", strings.TrimSpace(model+" "+effort), cause)
	mt.streamTextIdx = -1
	mt.streamThinkIdx = -1
	mt.appendTimelineLocked(TimelineItem{
		Kind:      "system",
		Harness:   harness,
		Text:      note,
		Timestamp: now,
	})
	ev := core.Event{
		TaskID:    taskID,
		RunID:     mt.task.ActiveRunID,
		Harness:   harness,
		Type:      core.EventSystemNote,
		Text:      note,
		Timestamp: now,
	}
	m.enqueuePersist(func() { _, _ = m.store.AppendEvent(ev) })
	m.mu.Unlock()
	m.notify(taskID, "tasks")
}

// RenameTask updates a task's display name.
func (m *Manager) RenameTask(taskID, newName string) error {
	newName = strings.TrimSpace(newName)
	if newName == "" {
		return errors.New("name cannot be empty")
	}

	m.mu.Lock()
	mt, ok := m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("task %q not found", taskID)
	}
	mt.task.Name = newName
	mt.task.CustomName = true
	t := mt.task
	m.enqueuePersist(func() { m.saveLatestTask(t) })
	m.mu.Unlock()

	m.notify(taskID, "tasks")
	return nil
}

// KillTask terminates any live subprocess for taskID and archives the task.
func (m *Manager) KillTask(taskID string) error {
	_, err := m.killTask(taskID, nil)
	return err
}

// killTask is KillTask; when allow is set it is checked under m.mu first and a false leaves
// the task alone. Reports whether the task was archived.
func (m *Manager) killTask(taskID string, allow func(*managedTask) bool) (bool, error) {
	return m.killTaskReplacing(taskID, allow, "")
}

func (m *Manager) killTaskReplacing(taskID string, allow func(*managedTask) bool, replacementID string) (bool, error) {
	m.mu.Lock()
	mt, ok := m.tasks[taskID]
	if !ok || (allow != nil && !allow(mt)) {
		m.mu.Unlock()
		return false, nil
	}
	t := mt.task
	now := time.Now()
	t.Archived = true
	t.State = core.StateIdle
	t.AttentionNote = ""
	t.UpdatedAt = now
	var undoSuccessor func() error
	if replacementID != "" {
		if replacementID == taskID || m.tasks[replacementID] == nil {
			m.mu.Unlock()
			return false, fmt.Errorf("replacement thread %q is unavailable", replacementID)
		}
		// Record the route before archiving so a restart can resolve the old IDs even if the
		// asynchronous delivery journal has not caught up yet.
		key := hqReplySuccessorPrefix + taskID
		previous := m.Setting(key)
		if err := m.store.SetSetting(key, replacementID); err != nil {
			m.mu.Unlock()
			return false, err
		}
		undoSuccessor = func() error { return m.store.SetSetting(key, previous) }
	}
	if err := m.store.UpdateTask(t); err != nil {
		if undoSuccessor != nil {
			err = errors.Join(err, undoSuccessor())
		}
		m.mu.Unlock()
		return false, err
	}
	mt.task = t
	if replacementID != "" {
		m.migratePendingRepliesLocked(taskID, replacementID)
	}
	ad := mt.liveAdapter
	mt.liveAdapter = nil
	mt.clearLaunchLocked()
	mt.externalActive = false
	mt.interruptingForQueue = false
	mt.interruptRequestedAt = time.Time{}
	mt.cancelRequestedAt = time.Time{}
	mt.dispatchingQueued = false
	mt.dispatchingQueuedAt = time.Time{}
	mt.queuePaused = false
	mt.runningSince = time.Time{}
	// Keep the killed session's native transcript(s) out of discovery; they stay on disk.
	if m.killedNative == nil {
		m.killedNative = make(map[string]time.Time)
	}
	if mt.nativeID != "" {
		m.killedNative[string(mt.task.ActiveHarness)+":"+mt.nativeID] = now
	}
	for _, r := range mt.runs {
		if r.NativeSessionID != "" {
			m.killedNative[string(r.Harness)+":"+r.NativeSessionID] = now
		}
	}
	if t.ForkedFrom != nil && t.ForkedFrom.SourcePeerID != "" {
		if m.archivedPeerNative == nil {
			m.archivedPeerNative = make(map[string]core.Task)
		}
		if mt.nativeID != "" {
			m.archivedPeerNative[string(t.ActiveHarness)+":"+mt.nativeID] = t
		}
		for _, r := range mt.runs {
			if r.NativeSessionID != "" {
				m.archivedPeerNative[string(r.Harness)+":"+r.NativeSessionID] = t
			}
		}
	}
	m.settleTurnLocked(mt, stoppedClosed)
	m.settleQueuedLocked(mt, stoppedClosed)
	supervisionClosed := m.superviseClosedLocked(mt)
	delete(m.tasks, taskID)
	m.clearInterruptedLocked(taskID)
	m.queueInflightSync()
	m.writeStatusFileLocked()
	m.mu.Unlock()
	go supervisionClosed()

	if ad != nil {
		// The harness gets a moment to shut down cleanly; don't stall the caller (the TUI).
		go func(a adapter.Adapter) { _ = a.Close() }(ad)
	}
	// The sessions above it count it among their running sub-agents until it's gone, so they
	// hear of it too: unlink it only once they have.
	defer m.linkParent(taskID, "")
	m.notify(taskID, "tasks")
	return true, nil
}

// CompactTask starts a fresh native thread on the same harness while carrying forward
// a compact summary of recent conversation context (+ optional focus directive),
// resetting the session's context window cleanly across agy, codex, and claude.
func (m *Manager) CompactTask(taskID, focus string) error {
	handoff := m.handoffTextSnapshot(taskID) // git status is appended asynchronously below
	m.mu.Lock()
	mt, ok := m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("task %q not found", taskID)
	}
	harness := mt.task.ActiveHarness
	oldAdapter := mt.liveAdapter
	mt.liveAdapter = nil
	mt.clearLaunchLocked()
	mt.externalActive = false
	mt.interruptingForQueue = false
	mt.interruptRequestedAt = time.Time{}
	mt.cancelRequestedAt = time.Time{}
	mt.dispatchingQueued = false
	mt.dispatchingQueuedAt = time.Time{}
	mt.queuePaused = false
	mt.runningSince = time.Time{}
	mt.clearPending()
	m.settleTurnLocked(mt, stoppedCompacted)

	focus = strings.TrimSpace(focus)
	if focus != "" {
		handoff += "\nCompaction focus requested by user:\n" + focus + "\n"
	}

	now := time.Now()
	r := core.Run{
		ID:        newID("r"),
		TaskID:    taskID,
		Harness:   harness,
		Cwd:       mt.task.Cwd,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := m.store.CreateRun(r); err != nil {
		m.mu.Unlock()
		return err
	}
	mt.runs = append([]core.Run{r}, mt.runs...)
	prevRunID := mt.task.ActiveRunID
	mt.task.ActiveRunID = r.ID
	mt.task.State = core.StateIdle
	mt.task.AttentionNote = ""
	mt.task.UpdatedAt = now
	mt.nativeID = ""
	mt.transcriptPath = ""
	mt.contextTokens = 0
	mt.contextWindow = discover.ContextWindowForModel(harness, mt.task.Model)
	mt.contextEstimated = false
	mt.pendingHandoff = handoff
	mt.task.PendingHandoff = handoff
	mt.lastActivity = "Context compacted (fresh thread ready)"
	mt.streamTextIdx = -1
	mt.streamThinkIdx = -1

	note := fmt.Sprintf("Compacted context into a fresh %s thread — next prompt continues seamlessly with a compact summary", harness)
	if focus != "" {
		note += fmt.Sprintf(" (focus: %s)", core.OneLine(focus, 60))
	}
	// The note closes the thread before it, and stays with it: the new thread's transcript
	// doesn't have it.
	ev := core.Event{
		TaskID:    taskID,
		RunID:     prevRunID,
		Harness:   harness,
		Type:      core.EventSystemNote,
		Text:      note,
		Timestamp: now,
	}
	mt.appendTimelineLocked(TimelineItem{
		Kind:      "system",
		Harness:   harness,
		Text:      note,
		Timestamp: now,
	})
	for i := range mt.timeline {
		mt.timeline[i].Earlier = true
	}
	mt.toolIndex = make(map[string]int)
	mt.hydrated = hydrationMark{}
	mt.hydrateTurns, mt.hydrateMaxItems = 0, 0
	mt.transcriptHasMore = false
	t := mt.task
	runID := r.ID
	cwd := mt.task.Cwd
	m.writeStatusFileLocked()
	m.enqueuePersist(func() {
		m.saveLatestTask(t)
		_, _ = m.store.AppendEvent(ev)
	})
	m.mu.Unlock()

	if oldAdapter != nil {
		go func(a adapter.Adapter) { _ = a.Close() }(oldAdapter)
	}
	if handoff != "" && cwd != "" {
		go m.appendHandoffGitStatusAsync(taskID, runID, cwd)
	}
	m.notify(taskID, "tasks")
	return nil
}

// refreshTaskContextAsync probes the task's native transcript tail in the background
// so the footer context-window meter stays fresh without blocking the event loop.
func (m *Manager) refreshTaskContextAsync(taskID string) {
	go func() {
		m.mu.RLock()
		mt, ok := m.tasks[taskID]
		if !ok {
			m.mu.RUnlock()
			return
		}
		h := mt.task.ActiveHarness
		nid := mt.nativeID
		tr := mt.transcriptPath
		model := mt.task.Model
		m.mu.RUnlock()

		if tr == "" && nid != "" {
			tr = discover.LocateTranscript(h, nid)
		}
		if tr == "" {
			return
		}
		sc := discover.ProbeSessionContext(h, tr, model)
		if sc.UsedTokens <= 0 {
			return
		}
		m.mu.Lock()
		if mt, ok := m.tasks[taskID]; ok {
			if mt.transcriptPath == "" {
				mt.transcriptPath = tr
			}
			mt.contextTokens = sc.UsedTokens
			mt.contextWindow = sc.WindowTokens
			mt.contextEstimated = sc.Estimated
		}
		m.mu.Unlock()
		m.notify(taskID, "state")
	}()
}

// ErrExternalSessionActive is returned when a session's native transcript was written
// moments ago by another process (e.g. native claude/agy CLI), preventing accidental concurrent writes.
var ErrExternalSessionActive = errors.New("session appears active in another process")

// SendPrompt submits a user message to taskID, lazily starting or resuming the underlying harness adapter.
// If the session looks actively written to by an external CLI process, returns ErrExternalSessionActive.
func (m *Manager) SendPrompt(taskID, text string) error {
	return m.sendPromptInternal(taskID, text, nil, false)
}

// SendPromptWithAttachments submits a user message with optional image attachments.
func (m *Manager) SendPromptWithAttachments(taskID, text string, attachments []core.Attachment) error {
	return m.sendPromptInternal(taskID, text, attachments, false)
}

// harnessQueuesMidTurn reports which harnesses queue follow-ups during ordinary turns.
// Codex handles mid-turn prompts through its native turn/steer RPC.
func harnessQueuesMidTurn(h core.Harness) bool {
	return h == core.HarnessAgy || h == core.HarnessClaude || h == core.HarnessWork
}

// forceEscalateAfterNs is the minimum wait before a second SendQueuedNow / CancelTurn
// escalates from a polite RPC cancel to force-closing a hung adapter subprocess.
var forceEscalateAfterNs atomic.Int64

// autoEscalateAfterNs is how long the background watchdog waits after an explicit interrupt
// or cancel before automatically force-closing a hung subprocess and unsticking the queue/task.
var autoEscalateAfterNs atomic.Int64

// retryBackoffNs is the short pause before retrying a transient adapter start/resume/reconnect.
var retryBackoffNs atomic.Int64

func init() {
	forceEscalateAfterNs.Store(int64(1500 * time.Millisecond))
	autoEscalateAfterNs.Store(int64(8 * time.Second))
	retryBackoffNs.Store(int64(250 * time.Millisecond))
}

func getForceEscalateAfter() time.Duration { return time.Duration(forceEscalateAfterNs.Load()) }
func getAutoEscalateAfter() time.Duration  { return time.Duration(autoEscalateAfterNs.Load()) }
func getRetryBackoff() time.Duration       { return time.Duration(retryBackoffNs.Load()) }

var errRunSuperseded = errors.New("task run superseded")

// discoverAgySubagents parses an agy parent transcript for its subagents (a full read); a
// variable so tests can count how often the watcher pays for it.
var discoverAgySubagents = discover.DiscoverAgySubagents

// SendPromptNowWithAttachments interrupts any running turn to send the prompt immediately,
// or dispatches right away on idle sessions and harnesses that support mid-turn steering.
func (m *Manager) SendPromptNowWithAttachments(taskID, text string, attachments []core.Attachment) error {
	text = strings.TrimSpace(text)
	if text == "" && len(attachments) == 0 {
		return m.SendQueuedNow(taskID)
	}
	attsCopy := m.captureUserAttachments(taskID, attachments)

	m.mu.Lock()
	mt, ok := m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("task %q not found", taskID)
	}
	if m.drain != "" {
		m.mu.Unlock()
		return ErrDraining
	}
	if mt.launching && mt.liveAdapter == nil {
		// Adapter is mid-launch; prepend so this prompt runs immediately after startup turn.
		mt.queuedPrompts = append([]queuedPrompt{{id: newID("q"), text: text, attachments: attsCopy}}, mt.queuedPrompts...)
		mt.lastActivity = fmt.Sprintf("Running · %d queued", len(mt.queuedPrompts))
		stop := m.superviseUserSpokeLocked(mt, text)
		m.mu.Unlock()
		m.superviseStop(stop)
		m.notify(taskID, "event")
		return nil
	}
	if harnessQueuesMidTurn(mt.task.ActiveHarness) && mt.liveAdapter != nil && mt.task.State == core.StateRunning {
		// Prepend so this prompt runs next immediately upon cancellation.
		mt.queuedPrompts = append([]queuedPrompt{{id: newID("q"), text: text, attachments: attsCopy}}, mt.queuedPrompts...)
		stop := m.superviseUserSpokeLocked(mt, text)
		m.mu.Unlock()
		m.superviseStop(stop)
		return m.SendQueuedNow(taskID)
	}
	m.mu.Unlock()
	return m.sendPromptInternal(taskID, text, attsCopy, false)
}

// SendQueuedNow steers or interrupts the running turn so the next queued prompt can
// dispatch before the active turn finishes.
// Calling SendQueuedNow a second time after forceEscalateAfter while still interrupting
// force-restarts a hung subprocess so the queue never stays permanently wedged.
func (m *Manager) SendQueuedNow(taskID string) error {
	m.mu.Lock()
	mt, ok := m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("task %q not found", taskID)
	}
	if len(mt.queuedPrompts) > 0 && !mt.queueReady() {
		m.mu.Unlock()
		return ErrQueueChanged
	}
	return m.sendQueuedNowLocked(mt)
}

// popQueuedIf pops the next queued prompt only when cond holds.
func (mt *managedTask) popQueuedIf(cond bool) (queuedPrompt, bool) {
	if !cond {
		return queuedPrompt{}, false
	}
	return mt.popQueued()
}

func (mt *managedTask) claimIdlePrompt(now time.Time) (queuedPrompt, bool) {
	if mt.queuePaused || mt.task.State != core.StateIdle || mt.launching || mt.dispatchingQueued || mt.interruptingForQueue || mt.pendingInput != nil {
		return queuedPrompt{}, false
	}
	q, ok := mt.popQueued()
	if ok {
		mt.dispatchingQueued = true
		mt.dispatchingQueuedAt = now
	}
	return q, ok
}

func (mt *managedTask) queueReady() bool {
	return len(mt.queuedPrompts) > 0 && !mt.queuedPrompts[0].moving
}

// popQueued removes and returns the next queued prompt (ok=false when the queue is empty).
// Every path that sends a queued prompt takes it from here, so the head is taken exactly
// once, under m.mu.
func (mt *managedTask) popQueued() (queuedPrompt, bool) {
	if !mt.queueReady() {
		return queuedPrompt{}, false
	}
	qp := mt.queuedPrompts[0]
	mt.queuedPrompts = mt.queuedPrompts[1:]
	return qp, true
}

// clearInterrupt resets the "interrupting this turn to send a queued prompt" and "the user
// asked to cancel" bookkeeping, plus a stale external-activity flag: done whenever a queued
// prompt is about to go out.
func (mt *managedTask) clearInterrupt() {
	mt.externalActive = false
	mt.interruptingForQueue = false
	mt.interruptRequestedAt = time.Time{}
	mt.cancelRequestedAt = time.Time{}
}

// detachForRedispatchLocked drops a wedged or dead adapter so a queued prompt can go out on a
// fresh subprocess: pending requests are dropped and the task is Idle again. The caller
// closes the old adapter after releasing m.mu.
func (m *Manager) detachForRedispatchLocked(mt *managedTask) {
	m.settleTurnLocked(mt, stoppedForQueue)
	mt.liveAdapter = nil
	mt.clearPending()
	mt.clearInterrupt()
	mt.task.State = core.StateIdle
	mt.task.AttentionNote = ""
}

// sendQueuedNowLocked takes ownership of m.mu and releases it before returning.
func (m *Manager) sendQueuedNowLocked(mt *managedTask) error {
	taskID := mt.task.ID
	if !mt.queueReady() {
		m.mu.Unlock()
		return nil
	}
	ad := mt.liveAdapter
	running := mt.task.State == core.StateRunning

	// Let the pending dispatch or input finish before forcing another prompt through.
	if mt.launching || mt.dispatchingQueued || mt.pendingInput != nil {
		m.mu.Unlock()
		return nil
	}

	if running && ad != nil {
		if mt.task.ActiveHarness == core.HarnessCodex {
			// Codex's normal prompt path already steers an active turn and requeues
			// a temporarily refused steer. Keep the adapter and its background work.
			qp, _ := mt.popQueued()
			m.mu.Unlock()
			return m.sendPromptCoreWithDelivery(taskID, qp.text, qp.attachments, false, qp.shown, qp.delivery)
		}

		// If the adapter supports non-destructive mid-turn steering (e.g. agy ACP or
		// Claude Code's send_now interrupt), inject the queued prompt directly instead
		// of calling Cancel() — bare cancel kills running background subagents.
		if steerer, ok := adapter.CanSteer(ad); ok {
			qp, _ := mt.popQueued()
			now := time.Now()
			harness := mt.task.ActiveHarness
			runID := mt.task.ActiveRunID
			cwd := mt.task.Cwd
			model := mt.task.Model
			effort := mt.task.Effort
			nativeID := mt.nativeID
			displayText := formatUserDisplayText(qp.text, qp.attachments)
			steerWire := m.cronAssistWireLocked(mt, qp.text)
			if h := mt.pendingHandoff; h != "" {
				mt.pendingHandoff = ""
				mt.task.PendingHandoff = ""
				steerWire = h + "\n\n---\nUser request:\n" + steerWire
			}
			mt.clearInterrupt()
			mt.dispatchingQueued = true
			mt.dispatchingQueuedAt = now
			mt.queuePaused = false
			mt.lastSentPrompt = queuedPrompt{text: steerWire, attachments: qp.attachments, shown: qp.shown}
			mt.task.State = core.StateRunning
			mt.task.AttentionNote = ""
			mt.task.UpdatedAt = now
			mt.lastLocalTurnAt = now
			if mt.runningSince.IsZero() {
				mt.runningSince = now
			}
			mt.lastActivity = "Thinking..."
			mt.streamTextIdx = -1
			mt.streamThinkIdx = -1
			m.beginDeliveryLocked(mt, qp.delivery)
			attsCopy := append([]core.Attachment(nil), qp.attachments...)
			if !qp.shown {
				mt.appendTimelineLocked(TimelineItem{
					Kind:        "user",
					Harness:     harness,
					Text:        displayText,
					Attachments: attsCopy,
					Timestamp:   now,
				})
			}
			userEv := core.Event{
				TaskID:      taskID,
				RunID:       runID,
				Harness:     harness,
				Type:        core.EventUserMessage,
				Text:        displayText,
				Attachments: attsCopy,
				Timestamp:   now,
			}
			tCopy := mt.task
			m.writeStatusFileLocked()
			m.mu.Unlock()

			shownAlready := qp.shown
			m.enqueuePersist(func() {
				m.saveLatestTask(tCopy)
				if !shownAlready {
					_, _ = m.store.AppendEvent(userEv)
					m.rememberUserAttachments(taskID, qp.text, attsCopy, now)
				}
			})
			m.notify(taskID, "event")

			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				err := steerer.SteerPrompt(ctx, steerWire, qp.attachments)
				cancel()
				if err == nil {
					m.promptTaken(taskID, steerWire)
					return
				}
				// Broken pipe / dead adapter: fall back to dispatchPrompt's reconnect flow
				// (user message is already in timeline, so pass ad to trigger transparent reconnect).
				m.dispatchPrompt(taskID, runID, harness, cwd, model, effort, nativeID, ad, steerWire, qp.attachments)
			}()
			return nil
		}

		// Escalate to force-restart if the user triggers SendQueuedNow again after
		// a polite cancel failed to finish promptly (e.g. hung RPC / tool).
		if mt.interruptingForQueue && !mt.interruptRequestedAt.IsZero() && time.Since(mt.interruptRequestedAt) >= getForceEscalateAfter() {
			qp, _ := mt.popQueued()
			m.detachForRedispatchLocked(mt)
			mt.dispatchingQueued = false
			mt.dispatchingQueuedAt = time.Time{}
			m.writeStatusFileLocked()
			m.mu.Unlock()

			go func(old adapter.Adapter) { _ = old.Close() }(ad)
			return m.sendPromptCoreWithDelivery(taskID, qp.text, qp.attachments, true, qp.shown, qp.delivery)
		}

		mt.interruptingForQueue = true
		if mt.interruptRequestedAt.IsZero() {
			mt.interruptRequestedAt = time.Now()
		}
		mt.lastActivity = "Interrupting to send queued…"
		m.mu.Unlock()
		m.notify(taskID, "event")

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := ad.Cancel(ctx)
		cancel()
		if err != nil {
			// Broken pipe / dead adapter: detach, close, and immediately dispatch queued prompt
			// on a fresh resumed subprocess instead of leaving the queue wedged.
			var qp *queuedPrompt
			m.mu.Lock()
			if mt, ok := m.tasks[taskID]; ok && mt.liveAdapter == ad {
				m.detachForRedispatchLocked(mt)
				mt.dispatchingQueued = false
				mt.dispatchingQueuedAt = time.Time{}
				if q, ok := mt.popQueued(); ok {
					qp = &q
				}
				m.writeStatusFileLocked()
			}
			m.mu.Unlock()
			go func(old adapter.Adapter) { _ = old.Close() }(ad)
			if qp != nil {
				return m.sendPromptCoreWithDelivery(taskID, qp.text, qp.attachments, true, qp.shown, qp.delivery)
			}
			return err
		}
		return nil
	}

	// Not currently running locally (Idle, Error, or stale externalActive with no live adapter):
	// clear any stale external state, pop, and dispatch immediately.
	qp, _ := mt.popQueued()
	mt.clearInterrupt()
	mt.dispatchingQueued = false
	mt.dispatchingQueuedAt = time.Time{}
	mt.queuePaused = false
	if mt.task.State == core.StateRunning {
		mt.task.State = core.StateIdle
	}
	m.mu.Unlock()
	return m.sendPromptCoreWithDelivery(taskID, qp.text, qp.attachments, true, qp.shown, qp.delivery)
}

// canSteerForBackgroundWorkLocked covers Agy ACP while waiting on subagents,
// background tasks/timers, or an autonomous wakeup without cancelling them.
// Claude's main turn returns to Idle once background work is running, so a
// StateRunning Claude turn is doing active foreground work and should keep
// ordinary Enter follow-ups queued until the user explicitly sends now.
func canSteerForBackgroundWorkLocked(mt *managedTask) bool {
	if mt.task.ActiveHarness != core.HarnessAgy {
		return false
	}
	_, steerable := adapter.CanSteer(mt.liveAdapter)
	return steerable && mt.task.State == core.StateRunning && mt.pendingInput == nil && !mt.dispatchingQueued &&
		!mt.interruptingForQueue && mt.cancelRequestedAt.IsZero() && !mt.queuePaused &&
		(hasBackgroundWorkLocked(mt) || mt.externalActive)
}

// pollAgyBackgroundAndSteer immediately refreshes Agy's subagent & background-task state from
// disk when a follow-up prompt is queued, so a freshly started subagent or background command
// steers right away instead of waiting for the periodic 2.5s external poll tick.
func (m *Manager) pollAgyBackgroundAndSteer(taskID string) {
	m.mu.RLock()
	mt, ok := m.tasks[taskID]
	if !ok || mt.task.ActiveHarness != core.HarnessAgy || mt.liveAdapter == nil || len(mt.queuedPrompts) == 0 {
		m.mu.RUnlock()
		return
	}
	trPath := mt.transcriptPath
	nativeID := mt.nativeID
	m.mu.RUnlock()

	if trPath == "" && nativeID != "" {
		trPath = discover.LocateTranscript(core.HarnessAgy, nativeID)
	}
	if trPath == "" {
		return
	}
	newSubs := discover.DiscoverAgySubagents(trPath)
	newBg := discover.DiscoverAgyBgTasks(trPath)
	if !hasBackgroundWork(newSubs, newBg) {
		return
	}

	m.mu.Lock()
	mt, ok = m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return
	}
	if mt.transcriptPath == "" {
		mt.transcriptPath = trPath
	}
	subsChanged := !subagentsEqual(mt.subagents, newSubs)
	bgChanged := !bgTasksEqual(mt.bgTasks, newBg)
	if subsChanged {
		mt.subagents = newSubs
	}
	if bgChanged {
		mt.bgTasks = newBg
	}
	if len(mt.queuedPrompts) > 0 && canSteerForBackgroundWorkLocked(mt) {
		_ = m.sendQueuedNowLocked(mt)
		return
	}
	m.mu.Unlock()
	if subsChanged || bgChanged {
		m.notify(taskID, "event")
	}
}

func hasRunningSubagent(subagents []core.SubagentInfo) bool {
	return slices.ContainsFunc(subagents, func(sub core.SubagentInfo) bool { return sub.Status == "running" })
}

// PopQueuedPrompt keeps the original unversioned command for older windows.
func (m *Manager) PopQueuedPrompt(taskID string) (string, []core.Attachment, bool) {
	text, atts, err := m.takeQueuedPrompt(taskID, "")
	return text, atts, err == nil
}

// QueuedDraft reads the payload before the window commits a removal. A lost
// reply, even for an attachment too large to cache, leaves the queue intact.
func (m *Manager) QueuedDraft(taskID, promptID string) (string, []core.Attachment, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mt := m.tasks[taskID]
	if mt == nil || promptID == "" || len(mt.queuedPrompts) == 0 {
		return "", nil, ErrQueueChanged
	}
	q := mt.queuedPrompts[len(mt.queuedPrompts)-1]
	if q.id != promptID || q.moving {
		return "", nil, ErrQueueChanged
	}
	return q.text, slices.Clone(q.attachments), nil
}

func (m *Manager) TakeQueuedPrompt(taskID, promptID string) (string, []core.Attachment, error) {
	if promptID == "" {
		return "", nil, ErrQueueChanged
	}
	return m.takeQueuedPrompt(taskID, promptID)
}

func (m *Manager) takeQueuedPrompt(taskID, promptID string) (string, []core.Attachment, error) {
	m.mu.Lock()
	mt := m.tasks[taskID]
	if mt == nil || len(mt.queuedPrompts) == 0 {
		m.mu.Unlock()
		return "", nil, ErrQueueChanged
	}
	i := len(mt.queuedPrompts) - 1
	last := mt.queuedPrompts[i]
	if last.moving || (promptID != "" && last.id != promptID) {
		m.mu.Unlock()
		return "", nil, ErrQueueChanged
	}
	m.removeQueuedLocked(mt, i)
	m.mu.Unlock()
	m.notify(taskID, "event")
	return last.text, last.attachments, nil
}

func (m *Manager) removeQueuedLocked(mt *managedTask, i int) {
	if d := mt.queuedPrompts[i].delivery; d != nil {
		m.settleLocked(mt, []*agentDelivery{d}, stoppedRemoved)
	}
	mt.queuedPrompts = slices.Delete(mt.queuedPrompts, i, i+1)
	if len(mt.queuedPrompts) == 0 {
		mt.queuePaused = false
	}
	if i == 0 {
		mt.interruptingForQueue = false
		mt.interruptRequestedAt = time.Time{}
	}
	if mt.task.State == core.StateRunning {
		if len(mt.queuedPrompts) > 0 {
			mt.lastActivity = fmt.Sprintf("Running · %d queued", len(mt.queuedPrompts))
		} else {
			mt.lastActivity = "Running..."
		}
	}
}

// ClearQueuedPrompts drops all pending queued follow-up prompts for taskID.
func (m *Manager) ClearQueuedPrompts(taskID string) int {
	m.mu.Lock()
	mt, ok := m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return 0
	}
	n := 0
	for i := len(mt.queuedPrompts) - 1; i >= 0; i-- {
		if !mt.queuedPrompts[i].moving {
			m.removeQueuedLocked(mt, i)
			n++
		}
	}
	m.mu.Unlock()
	if n > 0 {
		m.notify(taskID, "event")
	}
	return n
}

// SendPromptForce submits a user message even if external transcript activity was recently detected.
func (m *Manager) SendPromptForce(taskID, text string) error {
	return m.sendPromptInternal(taskID, text, nil, true)
}

// SendPromptForceWithAttachments submits a user message + attachments even if externally active.
func (m *Manager) SendPromptForceWithAttachments(taskID, text string, attachments []core.Attachment) error {
	return m.sendPromptInternal(taskID, text, attachments, true)
}

func formatUserDisplayText(text string, attachments []core.Attachment) string {
	text = strings.TrimSpace(text)
	if len(attachments) == 0 {
		return text
	}
	var totalBytes int64
	for _, att := range attachments {
		totalBytes += att.Size
	}
	badge := fmt.Sprintf("▸ 📎 %d image(s)", len(attachments))
	if totalBytes >= 1024*1024 {
		badge += fmt.Sprintf(" (%.1f MB)", float64(totalBytes)/(1024*1024))
	} else if totalBytes >= 1024 {
		badge += fmt.Sprintf(" (%d KB)", max(1, int(totalBytes/1024)))
	} else if totalBytes > 0 {
		badge += fmt.Sprintf(" (%d B)", totalBytes)
	}
	if text == "" {
		return badge
	}
	return badge + "\n" + text
}

// sendPromptInternal sends a new prompt from outside the manager (a window, the phone, a peer,
// the bridge): refused while draining, unlike a queued prompt being dispatched.
func (m *Manager) sendPromptInternal(taskID, text string, attachments []core.Attachment, force bool) error {
	stop := ""
	err := m.sendPromptIf(taskID, text, attachments, force, false, nil, true, func(mt *managedTask) error {
		stop = m.superviseUserSpokeLocked(mt, text)
		return nil
	})
	m.superviseStop(stop)
	return err
}

// sendPromptCore sends (or queues) a prompt. shown marks a prompt that is already in the
// timeline (a re-queued prompt a busy harness refused), so it isn't added a second time.
func (m *Manager) sendPromptCore(taskID, text string, attachments []core.Attachment, force, shown bool) error {
	return m.sendPromptCoreWithDelivery(taskID, text, attachments, force, shown, nil)
}

func (m *Manager) sendPromptCoreWithDelivery(taskID, text string, attachments []core.Attachment, force, shown bool, delivery *agentDelivery) error {
	return m.sendPrompt(taskID, text, attachments, force, shown, delivery, false)
}

// sendPrompt sends (or queues) a prompt. fresh marks a new prompt from outside, which the drain
// gate refuses (drain.go); prompts already queued still go, so a drain finishes the queues.
func (m *Manager) sendPrompt(taskID, text string, attachments []core.Attachment, force, shown bool, delivery *agentDelivery, fresh bool) error {
	return m.sendPromptIf(taskID, text, attachments, force, shown, delivery, fresh, nil)
}

// sendPromptIf is sendPrompt with a last word: once nothing else refuses the prompt, admit is
// called with m.mu held, and its error refuses it. Nothing comes between admit and the turn.
func (m *Manager) sendPromptIf(taskID, text string, attachments []core.Attachment, force, shown bool, delivery *agentDelivery, fresh bool, admit func(*managedTask) error) error {
	text = strings.TrimSpace(text)
	if text == "" && len(attachments) == 0 {
		return nil
	}
	attsCopy := m.captureUserAttachments(taskID, attachments)

	m.mu.Lock()
	mt, ok := m.tasks[taskID]
	if !ok {
		if delivery != nil && !fresh { // closed while its queued prompt was on the way
			m.settleLocked(&managedTask{task: core.Task{ID: taskID, Name: taskID}}, []*agentDelivery{delivery}, stoppedClosed)
		}
		m.mu.Unlock()
		return fmt.Errorf("task %q not found", taskID)
	}
	if fresh && m.drain != "" {
		m.mu.Unlock()
		return ErrDraining
	}

	if !force && mt.liveAdapter == nil && mt.nativeID != "" && isExternallyActive(mt.task.ActiveHarness, mt.nativeID) {
		m.mu.Unlock()
		return ErrExternalSessionActive
	}
	if admit != nil {
		if err := admit(mt); err != nil {
			m.mu.Unlock()
			return err
		}
	}

	// Legacy clients may still send their own Topics prefix. The manager owns it
	// so it can use the current project index and send it only on the first turn.
	text = core.StripTopicsPromptPrefix(text)
	m.openDeliveryLocked(delivery, taskID, text)

	// Queue follow-ups when a LOCAL turn is actively running, starting up, or blocked
	// on a pending permission prompt (sending a new prompt while a permission awaits
	// y/a/n would wipe pendingInput in the UI while the harness stays blocked waiting):
	// - While launching (ad == nil), queue for all harnesses to avoid duplicate subprocess spawns.
	// - While a live permission request is pending, queue for all harnesses without clearing it.
	// - While a live sequential-turn harness (agy ACP / claude stream-json) is running, queue
	//   cleanly and flush on TurnDone (or on Enter / Ctrl+C).
	// Never queue into a dormant / externalActive-only task (liveAdapter == nil && !launching),
	// because there is no local pumpEvents loop to drain the queue.
	if (mt.launching && mt.liveAdapter == nil) ||
		(mt.liveAdapter != nil && mt.pendingInput != nil) ||
		(harnessQueuesMidTurn(mt.task.ActiveHarness) && mt.liveAdapter != nil && mt.task.State == core.StateRunning) {
		mt.queuedPrompts = append(mt.queuedPrompts, queuedPrompt{id: newID("q"), text: text, attachments: attsCopy, shown: shown, delivery: delivery})
		if delivery != nil {
			delivery.outbox = false // it has a place in the queue now
		}
		if mt.queueReady() && canSteerForBackgroundWorkLocked(mt) {
			return m.sendQueuedNowLocked(mt)
		}
		_, isSteerable := adapter.CanSteer(mt.liveAdapter)
		probeAgyBg := isSteerable && mt.task.ActiveHarness == core.HarnessAgy && mt.task.State == core.StateRunning &&
			mt.pendingInput == nil && !hasBackgroundWorkLocked(mt)
		if mt.pendingInput == nil {
			mt.lastActivity = fmt.Sprintf("Running · %d queued", len(mt.queuedPrompts))
		}
		m.mu.Unlock()
		m.notify(taskID, "event")
		if probeAgyBg {
			go m.pollAgyBackgroundAndSteer(taskID)
		}
		return nil
	}

	wirePrompt := m.cronAssistWireLocked(mt, text)
	if !shown {
		wirePrompt = m.firstTopicsPromptLocked(mt, wirePrompt)
	}

	if mt.relaunchWhenQuiet && mt.liveAdapter != nil && mt.task.State != core.StateRunning && !hasBackgroundWorkLocked(mt) {
		// Apply model/permission changes that were deferred while background work ran.
		stale := mt.liveAdapter
		mt.liveAdapter = nil
		mt.relaunchWhenQuiet = false
		go func(a adapter.Adapter) { _ = a.Close() }(stale)
	}

	now := time.Now()
	harness := mt.task.ActiveHarness
	runID := mt.task.ActiveRunID
	cwd := mt.task.Cwd
	model := mt.task.Model
	effort := mt.task.Effort
	nativeID := mt.nativeID
	ad := mt.liveAdapter
	handoff := mt.pendingHandoff
	mt.pendingHandoff = ""
	mt.task.PendingHandoff = ""

	mt.externalActive = false
	mt.interruptingForQueue = false
	mt.interruptRequestedAt = time.Time{}
	mt.cancelRequestedAt = time.Time{}
	mt.lastTurnCancelled = false
	mt.fallingBack = false
	// A trailing Idle can still be in the event stream when a sequential turn is submitted.
	mt.dispatchingQueued = harnessQueuesMidTurn(harness) || ad == nil
	if mt.dispatchingQueued {
		mt.dispatchingQueuedAt = now
	} else {
		mt.dispatchingQueuedAt = time.Time{}
	}
	mt.queuePaused = false
	mt.pendingBgConflict = nil
	mt.forkNextResume = false
	if mt.pendingInput != nil && mt.liveAdapter == nil {
		mt.clearPending()
	}
	var launchCtx context.Context
	var launchGen uint64
	if ad == nil {
		launchCtx, launchGen = mt.beginLaunchLocked()
	}
	mt.task.State = core.StateRunning
	mt.task.AttentionNote = ""
	mt.task.UpdatedAt = now
	mt.lastLocalTurnAt = now
	mt.runningSince = now
	mt.lastActivity = "Thinking..."
	mt.latestThought = ""
	mt.steps = nil
	mt.streamTextIdx = -1
	mt.streamThinkIdx = -1

	displayText := formatUserDisplayText(text, attsCopy)
	m.beginDeliveryLocked(mt, delivery)
	userEv := core.Event{
		TaskID:      taskID,
		RunID:       runID,
		Harness:     harness,
		Type:        core.EventUserMessage,
		Text:        displayText,
		Attachments: attsCopy,
		Timestamp:   now,
	}
	if !shown {
		mt.appendTimelineLocked(TimelineItem{
			Kind:        "user",
			Harness:     harness,
			Text:        displayText,
			Attachments: attsCopy,
			Timestamp:   now,
		})
	}
	t := mt.task
	m.writeStatusFileLocked()
	// Queued under m.mu so the prompt lands in history after everything the previous turn
	// already queued, and before the reply the dispatch below will produce.
	m.enqueuePersist(func() {
		m.saveLatestTask(t)
		if !shown {
			_, _ = m.store.AppendEvent(userEv)
			m.rememberUserAttachments(taskID, text, attsCopy, now)
		}
	})
	m.mu.Unlock()

	m.notify(taskID, "event")

	if handoff != "" {
		wirePrompt = handoff + "\n\n---\nUser request:\n" + wirePrompt
	}

	m.mu.Lock()
	if cur, ok := m.tasks[taskID]; ok {
		cur.lastSentPrompt = queuedPrompt{text: wirePrompt, attachments: attsCopy}
		if !shown {
			cur.modelFallbackTried = false
		}
	}
	m.mu.Unlock()

	go m.dispatchPromptWithLaunch(taskID, runID, harness, cwd, model, effort, nativeID, ad, wirePrompt, attsCopy, launchCtx, launchGen)
	return nil
}

func sendAdapterPrompt(ctx context.Context, ad adapter.Adapter, text string, attachments []core.Attachment) error {
	if len(attachments) > 0 {
		if ma, ok := ad.(adapter.MultimodalAdapter); ok {
			return ma.PromptMultimodal(ctx, text, attachments)
		}
		var paths []string
		for _, att := range attachments {
			if att.Path != "" {
				paths = append(paths, att.Path)
			}
		}
		if len(paths) > 0 {
			if text != "" {
				text += "\n"
			}
			text += strings.Join(paths, "\n")
		}
	}
	return ad.Prompt(ctx, text)
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func isMissingSessionError(err error) bool {
	return errors.Is(err, adapter.ErrSessionNotFound)
}

func isDeadAdapterError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrClosedPipe) || errors.Is(err, os.ErrClosed) ||
		errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET) {
		return true
	}
	low := strings.ToLower(err.Error())
	for _, marker := range []string{
		"broken pipe",
		"epipe",
		"eof",
		"pipe closed",
		"closed pipe",
		"peer closed",
		"connection closed",
		"connection reset",
		"not started",
		"process exited",
		"file already closed",
		"stdin closed",
		"not running", // agy/codex: "… adapter not running" once the process is gone
		"closing",     // claude: "claude adapter closing"
	} {
		if strings.Contains(low, marker) {
			return true
		}
	}
	return false
}

func (m *Manager) startOrResumeAdapter(ctx context.Context, taskID, runID string, launchGen uint64, harness core.Harness, cwd, model, effort, nativeID string) (adapter.Adapter, string, error) {
	m.mu.Lock()
	factory := m.factory
	bridgeSock := m.bridgeSockPath
	perms := m.providerPermissionsLocked(harness)
	taskName := ""
	parentTaskID := ""
	bridgeToken := ""
	forkSession := false
	nativeForkSource := ""
	var forkedFrom *core.ForkedFrom
	var priorTimeline []TimelineItem
	baseEnv := m.launchEnvLocked(taskID)
	if mt, ok := m.tasks[taskID]; ok {
		if mt.task.PermissionMode != "" {
			perms.DefaultMode = mt.task.PermissionMode
		}
		if bridgeSock != "" {
			bridgeToken = ensureBridgeTokenLocked(mt)
		}
		taskName = mt.task.Name
		parentTaskID = mt.task.ParentTaskID
		if mt.task.ForkedFrom != nil {
			cp := *mt.task.ForkedFrom
			forkedFrom = &cp
			if nativeID == "" && cp.NativeForkFrom != "" {
				nativeForkSource = cp.NativeForkFrom
				forkSession = true
			}
		}
		if mt.forkNextResume {
			forkSession = true
			mt.forkNextResume = false
		}
		if len(mt.timeline) > 0 {
			priorTimeline = append([]TimelineItem(nil), mt.timeline...)
		}
	}
	m.mu.Unlock()

	env := []string{
		"DXH_TASK_ID=" + taskID,
		"DXH_SESSION_NAME=" + taskName,
	}
	if bridgeSock != "" {
		env = append(env, "DXH_BRIDGE_SOCK="+bridgeSock, "DXH_TASK_TOKEN="+bridgeToken)
	}
	appendSys := m.backgroundFirstFor(harness, parentTaskID)
	if banner := forkSystemPromptBanner(forkedFrom, cwd); banner != "" {
		if appendSys != "" {
			appendSys += "\n\n" + banner
		} else {
			appendSys = banner
		}
	}
	opts := adapter.StartOptions{Cwd: cwd, Model: model, Effort: effort, Permissions: perms, Env: env, BaseEnv: baseEnv,
		ForkSession: forkSession, AppendSystemPrompt: appendSys}

	startFresh := func() (adapter.Adapter, string, error) {
		var lastErr error
		for attempt := 0; attempt < 2; attempt++ {
			if attempt > 0 {
				if err := sleepWithContext(ctx, getRetryBackoff()); err != nil {
					return nil, "", lastErr
				}
			}
			ad, err := factory(harness)
			if err != nil {
				lastErr = fmt.Errorf("init %s adapter: %w", harness, err)
				continue
			}
			sid, err := ad.Start(ctx, opts)
			if err == nil {
				return ad, sid, nil
			}
			_ = ad.Close()
			lastErr = err
			if errors.Is(err, adapter.ErrHarnessNotInstalled) {
				break // the CLI isn't there: retrying can't help
			}
		}
		return nil, "", lastErr
	}

	var (
		ad                  adapter.Adapter
		err                 error
		fallbackNote        string
		handoffPrefix       string
		nativeForkDone      bool
		nativeForkSucceeded bool
	)
	resumeTargetID := nativeID
	if nativeForkSource != "" {
		resumeTargetID = nativeForkSource
	}
	if resumeTargetID != "" {
		resumed := false
		var lastResumeErr error
		for attempt := 0; attempt < 2; attempt++ {
			if attempt > 0 {
				if sErr := sleepWithContext(ctx, getRetryBackoff()); sErr != nil {
					break
				}
			}
			ad, err = factory(harness)
			if err != nil {
				lastResumeErr = fmt.Errorf("init %s adapter: %w", harness, err)
				continue
			}
			if rErr := ad.Resume(ctx, resumeTargetID, opts); rErr == nil {
				resumed = true
				if nativeForkSource != "" {
					// Never record the source session's ID onto the forked run: only use
					// a newly minted session ID reported by the adapter (Codex thread/fork
					// or Agy session/fork), or wait for Claude's init EventSessionReady.
					nativeID = ""
					if sr, ok := ad.(adapter.SessionIDReporter); ok {
						if sid := strings.TrimSpace(sr.SessionID()); sid != "" && sid != nativeForkSource {
							nativeID = sid
						}
					}
					nativeForkDone = true
					nativeForkSucceeded = true
				} else if lt, ok := ad.(adapter.LiveTurnReporter); ok && lt.HasActiveTurn() {
					// The harness kept the turn running across the restart (Codex's shared
					// app-server) and we re-attached to it: it was never stopped.
					m.mu.Lock()
					interruptedChanged := m.clearInterruptedTurnLocked(taskID)
					m.mu.Unlock()
					if interruptedChanged {
						m.notify(taskID, "state")
					}
				}
				break
			} else {
				lastResumeErr = rErr
			}
			_ = ad.Close()
			ad = nil
			if errors.Is(lastResumeErr, adapter.ErrSessionNotFound) ||
				errors.Is(lastResumeErr, adapter.ErrForkUnsupported) ||
				errors.Is(lastResumeErr, adapter.ErrHarnessNotInstalled) ||
				errors.Is(lastResumeErr, adapter.ErrSessionLocked) {
				break // definitive: retrying immediately can't restore or unlock the session
			}
		}
		if !resumed && m.isLaunchSuperseded(taskID, runID, launchGen) {
			return nil, "", errRunSuperseded
		}
		if !resumed && errors.Is(lastResumeErr, adapter.ErrHarnessNotInstalled) {
			return nil, "", lastResumeErr
		}
		if !resumed && nativeForkSource != "" {
			// Native fork failed (e.g. old session missing/locked or older CLI without
			// session/fork): fall back seamlessly to a fresh native thread carrying the
			// rich multi-line handoff + source transcript path.
			ad, nativeID, err = startFresh()
			if err != nil {
				if m.isLaunchSuperseded(taskID, runID, launchGen) {
					return nil, "", errRunSuperseded
				}
				return nil, "", err
			}
			nativeForkDone = true
			nativeForkSucceeded = false
			fallbackNote = fmt.Sprintf("Native %s fork unavailable (%s) — started a fresh thread with carried context.", harness, core.OneLine(lastResumeErr.Error(), 100))
			if len(priorTimeline) > 0 {
				handoffPrefix = buildHandoffTextWithMeta(taskName, harness, cwd, priorTimeline, handoffMeta{
					transcriptPath: discover.LocateTranscript(harness, nativeForkSource),
				})
			}
		} else if !resumed && errors.Is(lastResumeErr, adapter.ErrSessionLocked) {
			// Not a missing session: keep the session ID and report the clean error directly.
			return nil, "", lastResumeErr
		} else if !resumed {
			// Only fall back to a fresh native thread when the old session is genuinely missing/expired.
			// On transient errors (timeout, auth, daemon busy), preserve nativeID and surface the error
			// so the user never silently loses conversation context.
			if !isMissingSessionError(lastResumeErr) {
				return nil, "", fmt.Errorf("resume %s session %s: %w", harness, nativeID, lastResumeErr)
			}
			oldID := nativeID
			ad, nativeID, err = startFresh()
			if err != nil {
				if m.isLaunchSuperseded(taskID, runID, launchGen) {
					return nil, "", errRunSuperseded
				}
				return nil, "", err
			}
			fallbackNote = fmt.Sprintf("Previous %s session (%s) was not found — started a fresh thread with recent context attached.", harness, core.OneLine(oldID, 16))
			if len(priorTimeline) > 0 {
				handoffPrefix = buildHandoffPrompt(taskName, harness, cwd, priorTimeline)
			}
		}
	} else {
		ad, nativeID, err = startFresh()
		if err != nil {
			if m.isLaunchSuperseded(taskID, runID, launchGen) {
				return nil, "", errRunSuperseded
			}
			return nil, "", err
		}
	}

	var (
		fallbackEv   *core.Event
		forkedToSave *core.Task
	)
	m.mu.Lock()
	mt, ok := m.tasks[taskID]
	// Superseded: the task is gone, switched runs, or this launch was called off/replaced
	// while the subprocess was starting (Ctrl+C / Ctrl+O / Kill / Compact) — don't attach or send.
	if !ok || mt.task.ActiveRunID != runID || !mt.launching || (launchGen != 0 && mt.launchGen != launchGen) {
		if ok && mt.launching && (launchGen == 0 || mt.launchGen == launchGen) {
			mt.clearLaunchLocked()
		}
		m.mu.Unlock()
		_ = ad.Close()
		return nil, "", errRunSuperseded
	}
	mt.finishLaunchLocked(launchGen)
	mt.liveAdapter = ad
	// Start and Resume can report Idle before the first prompt is accepted.
	mt.dispatchingQueued = true
	mt.dispatchingQueuedAt = time.Now()
	if nativeForkDone && mt.task.ForkedFrom != nil {
		cp := *mt.task.ForkedFrom
		cp.NativeForkFrom = ""
		cp.NativeForked = nativeForkSucceeded
		mt.task.ForkedFrom = &cp
		tCopy := mt.task
		forkedToSave = &tCopy
	}
	if nativeID != "" {
		mt.nativeID = nativeID
		for i := range mt.runs {
			if mt.runs[i].ID == runID {
				mt.runs[i].NativeSessionID = nativeID
			}
		}
	}
	if fallbackNote != "" {
		now := time.Now()
		mt.streamTextIdx = -1
		mt.streamThinkIdx = -1
		mt.appendTimelineLocked(TimelineItem{
			Kind:      "system",
			Harness:   harness,
			Text:      fallbackNote,
			Timestamp: now,
		})
		ev := core.Event{
			TaskID:    taskID,
			RunID:     runID,
			Harness:   harness,
			Type:      core.EventSystemNote,
			Text:      fallbackNote,
			Timestamp: now,
		}
		fallbackEv = &ev
	}
	// Register the pump under m.mu so it can't race Close's pumps.Wait (WaitGroup.Add with
	// a zero counter concurrent with Wait is invalid); refuse to start once shutting down.
	shuttingDown := m.shuttingDown
	if !shuttingDown {
		m.pumps.Add(1)
	} else if mt, ok := m.tasks[taskID]; ok && mt.liveAdapter == ad {
		mt.liveAdapter = nil
	}
	m.mu.Unlock()
	if shuttingDown {
		_ = ad.Close()
		return nil, "", errors.New("dxh is shutting down")
	}

	if forkedToSave != nil {
		tCopy := *forkedToSave
		m.enqueuePersist(func() {
			m.saveLatestTask(tCopy)
		})
	}
	if nativeID != "" {
		m.enqueuePersist(func() {
			_ = m.store.UpdateRunSessionID(runID, nativeID)
		})
	}
	if fallbackEv != nil {
		evCopy := *fallbackEv
		m.enqueuePersist(func() {
			_, _ = m.store.AppendEvent(evCopy)
		})
		m.notify(taskID, "event")
	}
	m.notify(taskID, "state") // live now, on its native session
	go func() {
		defer m.pumps.Done()
		m.pumpEvents(taskID, runID, harness, ad)
	}()
	return ad, handoffPrefix, nil
}

func (m *Manager) dispatchPrompt(taskID, runID string, harness core.Harness, cwd, model, effort, nativeID string, ad adapter.Adapter, prompt string, attachments []core.Attachment) {
	m.dispatchPromptWithLaunch(taskID, runID, harness, cwd, model, effort, nativeID, ad, prompt, attachments, nil, 0)
}

func (m *Manager) dispatchPromptWithLaunch(taskID, runID string, harness core.Harness, cwd, model, effort, nativeID string, ad adapter.Adapter, prompt string, attachments []core.Attachment, launchCtx context.Context, launchGen uint64) {
	defer core.CrashOnPanic("manager.dispatchPrompt")

	var err error
	if ad == nil {
		baseCtx := launchCtx
		if baseCtx == nil {
			baseCtx = context.Background()
		}
		startCtx, startCancel := context.WithTimeout(baseCtx, 45*time.Second)
		var handoffPrefix string
		ad, handoffPrefix, err = m.startOrResumeAdapter(startCtx, taskID, runID, launchGen, harness, cwd, model, effort, nativeID)
		startCancel()
		if err != nil {
			if !errors.Is(err, errRunSuperseded) {
				m.recordAdapterError(taskID, runID, harness, adapterErrorText(harness, err))
			}
			return
		}
		if lt, ok := ad.(adapter.LiveTurnReporter); ok && lt.HasActiveTurn() {
			// Resume re-attached to a turn that kept running: a resume prompt built
			// before we knew must not tell the harness that turn was interrupted.
			prompt = withoutStoppedTurn(prompt)
		}
		if handoffPrefix != "" {
			prompt = handoffPrefix + "\n\n---\nUser request:\n" + prompt
		}
	} else {
		// Guard against sending onto a superseded or detached adapter (e.g. concurrent CompactTask/Cancel).
		m.mu.RLock()
		mt, ok := m.tasks[taskID]
		stillActive := ok && mt.task.ActiveRunID == runID && mt.liveAdapter == ad
		m.mu.RUnlock()
		if !stillActive {
			return
		}
	}

	promptCtx, promptCancel := context.WithTimeout(context.Background(), 45*time.Second)
	err = sendAdapterPrompt(promptCtx, ad, prompt, attachments)
	promptCancel()
	if err == nil {
		m.promptTaken(taskID, prompt)
		return
	}
	if isModelRefusal(err.Error(), model) {
		// The harness refused the model, not a dead pipe: reconnecting can't help.
		m.recordAdapterError(taskID, runID, harness, err.Error())
		return
	}
	if errors.Is(err, adapter.ErrTurnBusy) {
		// The harness is healthy but mid-turn and won't take this prompt yet: put it back at
		// the front of the queue (it's already in the timeline) rather than reconnecting,
		// which would kill the running turn.
		m.mu.Lock()
		if mt, ok := m.tasks[taskID]; ok && mt.task.ActiveRunID == runID && mt.liveAdapter == ad {
			i, d := dispatchingDeliveryLocked(mt, prompt)
			if d != nil { // answered by its own turn, not by the running one
				mt.activeDeliveries = slices.Delete(mt.activeDeliveries, i, i+1)
			}
			mt.queuedPrompts = append([]queuedPrompt{{id: newID("q"), text: prompt, attachments: attachments, shown: true, delivery: d}}, mt.queuedPrompts...)
			mt.dispatchingQueued = false
			mt.dispatchingQueuedAt = time.Time{}
			mt.lastActivity = fmt.Sprintf("Running · %d queued", len(mt.queuedPrompts))
		}
		m.mu.Unlock()
		m.notify(taskID, "event")
		return
	}
	if !isDeadAdapterError(err) {
		// Non-transport errors (e.g. invalid request, auth, timeout) should surface without
		// killing a live adapter that may have active background work or state.
		m.recordAdapterError(taskID, runID, harness, err.Error())
		return
	}

	// Transparent dead-adapter recovery across all harnesses (agy, claude, codex):
	// if sending failed on a stale/dead subprocess pipe, close it, resume a fresh subprocess,
	// and retry sending once before surfacing an error.
	m.mu.Lock()
	mt, ok := m.tasks[taskID]
	if !ok || mt.task.ActiveRunID != runID || mt.liveAdapter != ad {
		m.mu.Unlock()
		return
	}
	mt.liveAdapter = nil
	reconnBaseCtx, reconnGen := mt.beginLaunchLocked()
	mt.lastActivity = "Reconnecting..."
	curNativeID := mt.nativeID
	curCwd := mt.task.Cwd
	curModel := mt.task.Model
	curEffort := mt.task.Effort
	m.mu.Unlock()

	go func(old adapter.Adapter) { _ = old.Close() }(ad)
	m.notify(taskID, "event")

	reconnStartCtx, reconnStartCancel := context.WithTimeout(reconnBaseCtx, 45*time.Second)
	defer reconnStartCancel()
	if sErr := sleepWithContext(reconnStartCtx, getRetryBackoff()); sErr != nil {
		if m.isLaunchSuperseded(taskID, runID, reconnGen) {
			return
		}
		m.recordAdapterError(taskID, runID, harness, err.Error())
		return
	}

	freshAd, handoffPrefix, startErr := m.startOrResumeAdapter(reconnStartCtx, taskID, runID, reconnGen, harness, curCwd, curModel, curEffort, curNativeID)
	if startErr != nil {
		if !errors.Is(startErr, errRunSuperseded) {
			if errors.Is(startErr, adapter.ErrHarnessNotInstalled) {
				m.recordAdapterError(taskID, runID, harness, adapterErrorText(harness, startErr))
			} else {
				m.recordAdapterError(taskID, runID, harness, fmt.Sprintf("reconnect after %v: %v", err, startErr))
			}
		}
		return
	}
	retryPrompt := prompt
	if handoffPrefix != "" {
		retryPrompt = handoffPrefix + "\n\n---\nUser request:\n" + prompt
	}
	retryCtx, retryCancel := context.WithTimeout(context.Background(), 45*time.Second)
	retryErr := sendAdapterPrompt(retryCtx, freshAd, retryPrompt, attachments)
	retryCancel()
	if retryErr != nil {
		m.mu.RLock()
		stillCurrent := false
		if cur, ok := m.tasks[taskID]; ok && cur.liveAdapter == freshAd {
			stillCurrent = true
		}
		m.mu.RUnlock()
		if stillCurrent {
			m.recordAdapterError(taskID, runID, harness, retryErr.Error())
		}
		return
	}
	m.promptTaken(taskID, retryPrompt)
}

// pumpEventHook runs inside the pump's locked section for every event; tests only.
var pumpEventHook func(core.Event)

func (m *Manager) pumpEvents(taskID, runID string, harness core.Harness, ad adapter.Adapter) {
	// held tracks whether this goroutine holds m.mu, so a panic can release it before the
	// cleanup below (which takes m.mu) runs: otherwise the pump deadlocks on itself while
	// panicking, and every other caller blocks on m.mu behind it.
	held := false
	var textBuf strings.Builder
	var detectedBgConflictID string

	// Background state reported by this adapter dies with it.
	defer func() {
		m.mu.Lock()
		cleared := false
		var lostNote *core.Event
		if mt, ok := m.tasks[taskID]; ok && mt.bgOwner == ad {
			// The subprocess went away (crash, forced restart, harness switch) while it still
			// had background agents/shells: tell the user and offer /reload to pick it back up.
			reason := string(harness) + " exited"
			if mt.task.ActiveHarness != harness {
				reason = "switching to " + string(mt.task.ActiveHarness)
			}
			if w, ok := captureInterruptedLocked(mt, harness, reason, false, time.Now()); ok {
				ev := m.recordInterruptedLocked(taskID, mt, w)
				lostNote = &ev
			}
			mt.bgOwner = nil
			mt.subagents = nil
			mt.bgTasks = nil
			if mt.task.State != core.StateRunning {
				mt.runningSince = time.Time{}
			}
			cleared = true
		}
		m.mu.Unlock()
		if lostNote != nil {
			evCopy := *lostNote
			m.enqueuePersist(func() { _, _ = m.store.AppendEvent(evCopy) })
		}
		if cleared {
			m.notify(taskID, "event")
			if lostNote != nil {
				m.notify(taskID, "state")
			}
		}
	}()

	type textPart struct {
		start, index int
		at           time.Time
	}
	var parts []textPart
	var artifactCwd string
	takeTextChunk := func() string {
		if textBuf.Len() == 0 {
			return ""
		}
		chunk := textBuf.String()
		textBuf.Reset()
		return chunk
	}
	persistTextChunk := func(chunk string) {
		if chunk == "" {
			return
		}
		if imageLink.MatchString(chunk) {
			var out strings.Builder
			for i, part := range parts {
				end := len(chunk)
				if i+1 < len(parts) {
					end = parts[i+1].start
				}
				original := chunk[part.start:end]
				linked := m.captureArtifacts(taskID, artifactCwd, original, part.at)
				out.WriteString(linked)
				if linked != original {
					m.mu.Lock()
					if mt := m.tasks[taskID]; mt != nil && part.index < len(mt.timeline) {
						it := &mt.timeline[part.index]
						if it.Kind == "assistant" && it.Timestamp.Equal(part.at) && it.Text == original {
							it.Text = linked
							mt.bumpTimelineLocked()
						}
					}
					m.mu.Unlock()
				}
			}
			if len(parts) > 0 {
				chunk = out.String()
			}
		}
		parts = parts[:0]
		ev := core.Event{
			TaskID:    taskID,
			RunID:     runID,
			Harness:   harness,
			Type:      core.EventTextDelta,
			Text:      chunk,
			Timestamp: time.Now(),
		}
		m.enqueuePersist(func() {
			_, _ = m.store.AppendEvent(ev)
		})
	}

	// A bug in the pump crashes dxh loudly (logged with its stack) rather than leaving the
	// task half-updated with no pump reading its adapter. Registered last, so it runs first:
	// it releases m.mu before the cleanup above needs it.
	defer func() {
		if r := recover(); r != nil {
			if held {
				m.mu.Unlock()
			}
			core.LogPanic("manager.pumpEvents", r)
			panic(r)
		}
	}()

	events := ad.Events()
	for {
		var ev core.Event
		var open bool
		select {
		case ev, open = <-events:
		case <-m.stopPumps:
			open = false // shutting down: flush what we have and exit
		}
		if !open {
			break
		}
		ev.TaskID = taskID
		ev.RunID = runID
		if ev.Harness == "" {
			ev.Harness = harness
		}
		if ev.Timestamp.IsZero() {
			ev.Timestamp = time.Now()
		}

		m.mu.Lock()
		held = true
		mt, ok := m.tasks[taskID]
		if !ok || mt.liveAdapter != ad {
			held = false
			m.mu.Unlock()
			persistTextChunk(takeTextChunk())
			return
		}

		if pumpEventHook != nil {
			pumpEventHook(ev) // tests only
		}
		persistNow := false
		var flushedChunk string
		var runSessionToSave string
		var taskToSave *core.Task
		var sideCommit *sideParentCommit
		var queuedDispatch func()
		shouldSteerQueued := false
		var agyBgScanNeeded bool
		var agyBgTrPath, agyBgNativeID string
		var interruptedChanged bool
		var parkedNotifyID string
		mt.lastAdapterEventAt = ev.Timestamp
		switch ev.Type {
		case core.EventBackground:
			mt.bgOwner = ad
			if len(ev.Subagents) > 0 || len(ev.BgTasks) > 0 {
				// The harness has background work running again (it restarted it itself, or
				// a reload did): any pending "stopped" record is no longer actionable.
				if m.clearInterruptedLocked(taskID) {
					interruptedChanged = true
				}
			}
			mt.subagents = append([]core.SubagentInfo(nil), ev.Subagents...)
			mt.bgTasks = append([]core.BgTaskInfo(nil), ev.BgTasks...)
			m.queueInflightSync()
			if hasBackgroundWorkLocked(mt) {
				if mt.runningSince.IsZero() {
					mt.runningSince = ev.Timestamp
				}
				if len(mt.queuedPrompts) > 0 && canSteerForBackgroundWorkLocked(mt) {
					shouldSteerQueued = true
				}
			} else if mt.task.State != core.StateRunning {
				mt.runningSince = time.Time{}
			}
			m.writeStatusFileLocked()

		case core.EventSessionReady:
			if ev.SessionID != "" && ev.SessionID != mt.nativeID {
				mt.nativeID = ev.SessionID
				for i := range mt.runs {
					if mt.runs[i].ID == runID {
						mt.runs[i].NativeSessionID = ev.SessionID
					}
				}
				runSessionToSave = ev.SessionID
			}
			metaChanged := false
			// A process launched before a model was picked (busy at the time, or mid-launch) still
			// reports the old model; it's relaunched with the pick once quiet, so it moves nothing.
			if !mt.relaunchWhenQuiet {
				if mt.task.ModelPending { // launched with the model picked here: it's in use now
					mt.task.ModelPending = false
					metaChanged = true
				}
				prof := discover.ProfileFor(harness)
				evModel, evEffort := prof.NormalizeModelEffort(ev.Model, ev.Effort)
				if evModel != "" && evEffort == "" {
					// Claude's init names the model but never the effort it was launched with: keep
					// the chosen effort as long as it still goes with that model.
					if _, e := prof.NormalizeModelEffort(evModel, mt.task.Effort); e == mt.task.Effort {
						evEffort = e
					}
				}
				if evModel != "" && evModel != mt.task.Model {
					mt.task.Model = evModel
					metaChanged = true
				}
				if evModel != "" && evEffort != mt.task.Effort {
					// Keep Effort aligned with normalized model (e.g. clears stale "high"
					// when agy switches to combined "gemini-4-neon-xhigh").
					mt.task.Effort = evEffort
					metaChanged = true
				} else if evEffort != "" && evEffort != mt.task.Effort {
					mt.task.Effort = evEffort
					metaChanged = true
				}
			}
			if metaChanged {
				tCopy := mt.task
				taskToSave = &tCopy
				persistNow = true
			}

		case core.EventStateChanged:
			// StateNeedsInput is handled authoritatively by EventInputRequest
			// so auto-approved permissions never flicker ▲ waiting.
			if ev.State == core.StateNeedsInput {
				break
			}
			// Ignore trailing Idle/Error emitted by an interrupted/finished turn right after we
			// began dispatching the next queued prompt.
			if (ev.State == core.StateIdle || ev.State == core.StateError) && (mt.dispatchingQueued || mt.interruptingForQueue) {
				break
			}
			if ev.State == core.StateRunning {
				mt.dispatchingQueued = false
				mt.dispatchingQueuedAt = time.Time{}
				mt.lastTurnCancelled = false
				if len(mt.queuedPrompts) > 0 && canSteerForBackgroundWorkLocked(mt) {
					shouldSteerQueued = true
				}
			}
			if ev.State == core.StateIdle || ev.State == core.StateError {
				if !mt.cancelRequestedAt.IsZero() && !mt.interruptingForQueue {
					mt.lastTurnCancelled = true
				}
				mt.cancelRequestedAt = time.Time{}
				if ev.State == core.StateError && mt.lastTurnCancelled {
					ev.State = core.StateIdle // the "error" is the interrupt you asked for
				}
			}
			mt.task.State = ev.State
			mt.task.UpdatedAt = ev.Timestamp
			// A harness that reports Running or Idle while one of its requests (e.g. a
			// background subagent's permission) is still unanswered is still blocked on you:
			// keep pending requests (and NeedsInput) until answered, withdrawn, or process exit.
			stillBlocked := (ev.State == core.StateRunning || ev.State == core.StateIdle) && mt.pendingInput != nil
			if stillBlocked {
				mt.task.State = core.StateNeedsInput
			} else {
				mt.clearPending()
				mt.task.AttentionNote = ""
			}
			switch ev.State {
			case core.StateRunning:
				if mt.runningSince.IsZero() {
					mt.runningSince = ev.Timestamp
				}
				if !stillBlocked && (mt.lastActivity == "" || strings.HasPrefix(mt.lastActivity, "Idle") || strings.HasPrefix(mt.lastActivity, "Needs")) {
					mt.lastActivity = "Running..."
				}
			case core.StateIdle:
				mt.lastActivity = "Idle"
				if n, _ := discover.FormatSubagentsOneLine(mt.subagents); n == 0 && len(mt.bgTasks) == 0 {
					mt.runningSince = time.Time{}
				}
			case core.StateError:
				mt.lastActivity = "Error"
				mt.runningSince = time.Time{}
			}
			m.writeStatusFileLocked()
			tCopy := mt.task
			taskToSave = &tCopy

		case core.EventTextDelta:
			mt.streamThinkIdx = -1
			if mt.streamTextIdx >= 0 && mt.streamTextIdx < len(mt.timeline) && mt.timeline[mt.streamTextIdx].Kind == "assistant" {
				mt.timeline[mt.streamTextIdx].Text += ev.Text
				mt.bumpTimelineLocked()
			} else {
				mt.appendTimelineLocked(TimelineItem{
					Kind:      "assistant",
					Harness:   harness,
					Text:      ev.Text,
					Timestamp: ev.Timestamp,
				})
				mt.streamTextIdx = len(mt.timeline) - 1
			}
			mt.lastActivity = "Streaming response..."
			if textBuf.Len() == 0 || len(parts) == 0 || parts[len(parts)-1].index != mt.streamTextIdx {
				parts = append(parts, textPart{textBuf.Len(), mt.streamTextIdx, mt.timeline[mt.streamTextIdx].Timestamp})
			}
			artifactCwd = mt.task.Cwd
			textBuf.WriteString(ev.Text)

		case core.EventThinkDelta:
			if mt.streamThinkIdx >= 0 && mt.streamThinkIdx < len(mt.timeline) && mt.timeline[mt.streamThinkIdx].Kind == "thinking" {
				mt.timeline[mt.streamThinkIdx].Text += ev.Text
				mt.latestThought = mt.timeline[mt.streamThinkIdx].Text
				mt.bumpTimelineLocked()
			} else {
				mt.appendTimelineLocked(TimelineItem{
					Kind:      "thinking",
					Harness:   harness,
					Text:      ev.Text,
					Timestamp: ev.Timestamp,
				})
				mt.streamThinkIdx = len(mt.timeline) - 1
				mt.latestThought = ev.Text
			}
			mt.lastActivity = "Thinking..."

		case core.EventPlanUpdate:
			if len(ev.Steps) > 0 {
				mt.steps = append([]core.StepItem(nil), ev.Steps...)
				done := 0
				for _, st := range ev.Steps {
					if st.Status == "done" {
						done++
					}
				}
				mt.lastActivity = fmt.Sprintf("Step %d/%d", done, len(ev.Steps))
				persistNow = true
			}

		case core.EventToolActivity:
			flushedChunk = takeTextChunk()
			mt.streamTextIdx = -1
			mt.streamThinkIdx = -1
			mt.upsertTool(ev)
			// Partial updates may omit the name: label with the merged entry's name.
			name := ev.ToolName
			if idx, ok := mt.toolIndex[ev.ToolID]; ok && ev.ToolID != "" && idx < len(mt.timeline) && mt.timeline[idx].Tool != nil {
				name = mt.timeline[idx].Tool.Name
			}
			label := name
			if ev.ToolInfo != "" {
				label = fmt.Sprintf("%s: %s", name, core.OneLine(ev.ToolInfo, 40))
			}
			mt.lastActivity = "Running · " + label
			persistNow = true

		case core.EventInputCancelled:
			// The harness withdrew a request: stop showing it, and show the next one (or go
			// back to Running) instead of leaving a dead prompt the user can't answer.
			if ev.InputReq != nil && mt.takePending(ev.InputReq.ID) != nil {
				if mt.pendingInput != nil {
					note := pendingAttentionNote(mt.pendingInput)
					mt.task.AttentionNote = note
					mt.lastActivity = "Needs input · " + note
				} else {
					mt.task.AttentionNote = ""
					if mt.task.State == core.StateNeedsInput {
						mt.task.State = core.StateRunning
						mt.lastActivity = "Running..."
					}
				}
				m.writeStatusFileLocked()
				tCopy := mt.task
				taskToSave = &tCopy
			}

		case core.EventInputRequest:
			flushedChunk = takeTextChunk()
			mt.streamTextIdx = -1
			mt.streamThinkIdx = -1
			// In auto mode, auto-approve normal coding/read permissions seamlessly,
			// while still pausing for clarifying questions, explicit plan-exit approvals
			// (e.g. Claude ExitPlanMode), AND (when the provider's side-effect guard is
			// enabled) external/destructive side-effect tools.
			guardOn := m.providerPermissionsLocked(mt.task.ActiveHarness).SideEffectGuard
			if m.autoApprovableLocked(mt, ev.InputReq) {
				label := ev.InputReq.Title
				if ev.InputReq.Details != "" {
					label += ": " + core.OneLine(ev.InputReq.Details, 40)
				}
				mt.lastActivity = "Auto-approved · " + label
				if mt.pendingInput != nil {
					mt.task.State = core.StateNeedsInput // another request still waits on you
				} else if mt.task.State != core.StateIdle {
					mt.task.State = core.StateRunning
				}
				mt.task.UpdatedAt = ev.Timestamp
				reqCopy := *ev.InputReq
				go func(a adapter.Adapter, req core.InputRequest) {
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					if err := a.Respond(ctx, core.InputDecision{RequestID: req.ID, Action: "allow_once"}); err != nil {
						core.LogWarn("auto-approve Respond failed", "task", taskID, "req_id", req.ID, "err", err)
						m.mu.Lock()
						// Show it to the user instead, unless the harness no longer holds it.
						if cur, ok := m.tasks[taskID]; ok && cur.liveAdapter == a && !errors.Is(err, adapter.ErrNoPendingRequest) {
							cur.addPending(&req)
							cur.task.State = core.StateNeedsInput
							note := pendingAttentionNote(cur.pendingInput)
							cur.task.AttentionNote = note
							cur.lastActivity = "Needs input · " + note
							m.writeStatusFileLocked()
						}
						m.mu.Unlock()
						m.notify(taskID, "state")
					}
				}(ad, reqCopy)
				break
			}
			if ev.InputReq != nil && ev.InputReq.Kind == core.InputKindPermission && mt.task.PermissionMode != core.PermAsk && guardOn {
				if reason, matched := sideEffectMatchReason(ev.InputReq); matched {
					ev.InputReq.Title = fmt.Sprintf("Side-effect guard (%s) · %s", reason, ev.InputReq.Title)
				}
			}
			mt.addPending(ev.InputReq)
			mt.task.State = core.StateNeedsInput
			if mt.pendingInput != nil {
				note := pendingAttentionNote(mt.pendingInput)
				mt.task.AttentionNote = note
				mt.lastActivity = "Needs input · " + note
			}
			mt.task.UpdatedAt = ev.Timestamp
			mt.lastLocalTurnAt = ev.Timestamp
			m.writeStatusFileLocked()
			tCopy := mt.task
			taskToSave = &tCopy
			m.refreshTaskContextAsync(taskID)
			persistNow = true

		case core.EventTurnDone:
			flushedChunk = takeTextChunk()
			mt.applyHistoricalEvent(ev)
			// Keep pending requests alive if background work (e.g. Claude subagents) is still
			// running on this adapter; only drop them when no background work exists or on error.
			keepBgPending := ev.Error == "" && hasBackgroundWorkLocked(mt) && mt.pendingInput != nil
			if !keepBgPending {
				mt.clearPending()
				mt.task.AttentionNote = ""
			}
			mt.dispatchingQueued = false
			mt.dispatchingQueuedAt = time.Time{}

			// If follow-up prompts were queued while the harness was busy, pop and dispatch
			// the next one ONLY if this turn succeeded (or was intentionally interrupted for queue).
			// If the turn failed with an error, record the error and pause the queue so follow-ups
			// never silently swallow errors or execute blindly on a broken state.
			wasInterruptedForQueue := mt.interruptingForQueue
			// A turn ending because the user cancelled it: don't treat the interrupt as a
			// failure, and don't start the next queued prompt behind their back.
			wasUserCancel := (!mt.cancelRequestedAt.IsZero() && !wasInterruptedForQueue) || mt.lastTurnCancelled
			mt.lastTurnCancelled = wasUserCancel
			mt.interruptingForQueue = false
			mt.interruptRequestedAt = time.Time{}
			mt.cancelRequestedAt = time.Time{}
			if mt.pendingPark != nil {
				if ev.Error == "" && ev.Text == "" && !wasInterruptedForQueue {
					if item := m.finalizePendingParkLocked(mt, ev.Timestamp); item != nil {
						parkedNotifyID = item.ID
					}
				} else {
					mt.pendingPark = nil
				}
			}

			turnFailed := ev.Error != "" && !wasInterruptedForQueue && !wasUserCancel
			var nextQueued *queuedPrompt
			if !turnFailed && !wasUserCancel {
				if q, ok := mt.popQueued(); ok {
					nextQueued = &q
				}
			}

			if nextQueued != nil {
				mt.queuePaused = false
				mt.dispatchingQueued = true
				mt.dispatchingQueuedAt = time.Now()
				mt.runningSince = time.Now()
				mt.lastSentPrompt = *nextQueued
				mt.task.State = core.StateRunning
				mt.lastActivity = "Thinking..."
				mt.latestThought = ""
				mt.steps = nil
			} else if wasUserCancel {
				mt.task.State = core.StateIdle
				mt.runningSince = time.Time{}
				mt.latestThought = ""
				if len(mt.queuedPrompts) > 0 {
					mt.queuePaused = true
					mt.lastActivity = fmt.Sprintf("Cancelled · %d queued (paused — Enter to send)", len(mt.queuedPrompts))
				} else {
					mt.lastActivity = "Cancelled"
				}
			} else if turnFailed {
				mt.task.State = core.StateError
				mt.runningSince = time.Time{}
				mt.latestThought = ""
				if harness == core.HarnessClaude {
					if bgID, ok := adapter.ParseClaudeBgSessionConflict(ev.Error); ok {
						detectedBgConflictID = bgID
					}
				}
				// Avoid duplicating an identical error already appended by EventError immediately prior,
				// or duplicating an identical assistant bubble right above (replace in-place instead).
				trimmedErr := strings.TrimSpace(ev.Error)
				isDupErr := len(mt.timeline) > 0 &&
					mt.timeline[len(mt.timeline)-1].Kind == "error" &&
					mt.timeline[len(mt.timeline)-1].Text == ev.Error
				if !isDupErr {
					if len(mt.timeline) > 0 &&
						mt.timeline[len(mt.timeline)-1].Kind == "assistant" &&
						strings.TrimSpace(mt.timeline[len(mt.timeline)-1].Text) == trimmedErr {
						mt.timeline[len(mt.timeline)-1].Kind = "error"
						mt.cachedLastMsg = latestTimelineMessageTime(mt.timeline)
						mt.bumpTimelineLocked()
					} else {
						mt.appendTimelineLocked(TimelineItem{
							Kind:      "error",
							Harness:   harness,
							Text:      ev.Error,
							Timestamp: ev.Timestamp,
						})
					}
				}
				if len(mt.queuedPrompts) > 0 {
					mt.queuePaused = true
					mt.lastActivity = fmt.Sprintf("Error · %d queued (paused)", len(mt.queuedPrompts))
				} else {
					mt.lastActivity = "Error · " + core.OneLine(ev.Error, 48)
				}
				if fb := m.modelFallbackLocked(mt, ev.Error+"\n"+turnErrorTextsLocked(mt)); fb != nil {
					queuedDispatch = func() { m.applyModelFallback(taskID, fb) }
				}
			} else {
				mt.queuePaused = false
				mt.task.State = core.StateIdle
				mt.lastActivity = "Idle"
				mt.latestThought = ""
				if mt.task.ActiveHarness == core.HarnessAgy {
					agyBgScanNeeded = true
					agyBgTrPath = mt.transcriptPath
					agyBgNativeID = mt.nativeID
				}
				if n, _ := discover.FormatSubagentsOneLine(mt.subagents); n == 0 && len(mt.bgTasks) == 0 && !agyBgScanNeeded {
					mt.runningSince = time.Time{}
				}
				if keepBgPending && mt.pendingInput != nil {
					note := pendingAttentionNote(mt.pendingInput)
					mt.task.State = core.StateNeedsInput
					mt.task.AttentionNote = note
					mt.lastActivity = "Needs input · " + note
				}
			}
			switch {
			case mt.fallingBack: // the same message is about to go out again
			case wasUserCancel:
				m.settleTurnDoneLocked(mt, stoppedCancelled)
			case wasInterruptedForQueue:
				m.settleTurnDoneLocked(mt, stoppedForQueue)
			case turnFailed:
				m.settleTurnDoneLocked(mt, failedWith(ev.Error))
			default:
				m.settleTurnDoneLocked(mt, finished)
			}
			mt.task.UpdatedAt = ev.Timestamp
			mt.lastLocalTurnAt = ev.Timestamp
			if nextQueued == nil && mt.task.ParentTaskID != "" {
				sideStatus := "done"
				sideOverride := ""
				if turnFailed {
					sideStatus = "error"
					sideOverride = ev.Error
				} else if wasUserCancel {
					sideStatus = "cancelled"
				}
				sideCommit = m.completeSideSubagentLocked(mt, sideStatus, sideOverride, ev.Timestamp)
			}
			m.writeStatusFileLocked()
			tCopy := mt.task
			taskToSave = &tCopy
			m.refreshTaskContextAsync(taskID)
			persistNow = true

			if nextQueued != nil {
				qNow := time.Now()
				qDisplay := formatUserDisplayText(nextQueued.text, nextQueued.attachments)
				m.beginDeliveryLocked(mt, nextQueued.delivery)
				qAtts := append([]core.Attachment(nil), nextQueued.attachments...)
				if !nextQueued.shown {
					mt.appendTimelineLocked(TimelineItem{
						Kind:        "user",
						Harness:     harness,
						Text:        qDisplay,
						Attachments: qAtts,
						Timestamp:   qNow,
					})
				}
				qUserEv := core.Event{
					TaskID:      taskID,
					RunID:       runID,
					Harness:     harness,
					Type:        core.EventUserMessage,
					Text:        qDisplay,
					Attachments: qAtts,
					Timestamp:   qNow,
				}
				qCwd := mt.task.Cwd
				qModel := mt.task.Model
				qEffort := mt.task.Effort
				qNativeID := mt.nativeID
				qp := *nextQueued
				qWire := qp.text
				var clearedHandoffTask *core.Task
				if h := mt.pendingHandoff; h != "" {
					// A /fork, /compact or parked-brief handoff applies to whichever prompt goes next,
					// queued or not.
					mt.pendingHandoff = ""
					mt.task.PendingHandoff = ""
					tc := mt.task
					clearedHandoffTask = &tc
					qWire = h + "\n\n---\nUser request:\n" + qp.text
				}
				qAd := ad
				var staleAd adapter.Adapter
				var qLaunchCtx context.Context
				var qLaunchGen uint64
				if mt.relaunchWhenQuiet && !hasBackgroundWorkLocked(mt) {
					// A model/permission change is waiting for a quiet moment: this is it.
					// Send the queued prompt on a fresh process with the new flags.
					staleAd = ad
					qAd = nil
					mt.liveAdapter = nil
					qLaunchCtx, qLaunchGen = mt.beginLaunchLocked()
					mt.relaunchWhenQuiet = false
				}
				qShown := nextQueued.shown
				queuedDispatch = func() {
					if clearedHandoffTask != nil {
						tc := *clearedHandoffTask
						m.enqueuePersist(func() { m.saveLatestTask(tc) })
					}
					if !qShown {
						m.enqueuePersist(func() {
							_, _ = m.store.AppendEvent(qUserEv)
							m.rememberUserAttachments(taskID, qp.text, qAtts, qNow)
						})
					}
					if staleAd != nil {
						go func(a adapter.Adapter) { _ = a.Close() }(staleAd)
					}
					go m.dispatchPromptWithLaunch(taskID, runID, harness, qCwd, qModel, qEffort, qNativeID, qAd, qWire, qp.attachments, qLaunchCtx, qLaunchGen)
				}
			}

		case core.EventSystemNote:
			if mt.interruptingForQueue || strings.TrimSpace(ev.Text) == "" {
				break
			}
			flushedChunk = takeTextChunk()
			mt.streamTextIdx = -1
			mt.streamThinkIdx = -1
			mt.appendTimelineLocked(TimelineItem{
				Kind:      "system",
				Harness:   harness,
				Text:      ev.Text,
				Timestamp: ev.Timestamp,
			})
			persistNow = true

		case core.EventUsage:
			if ev.Usage != nil {
				uCopy := *ev.Usage
				if uCopy.Harness == "" {
					uCopy.Harness = harness
				}
				held = false
				m.mu.Unlock()
				m.RecordProviderUsage(uCopy)
				continue
			}

		case core.EventError:
			if mt.interruptingForQueue {
				break
			}
			if harness == core.HarnessClaude {
				if bgID, ok := adapter.ParseClaudeBgSessionConflict(ev.Error); ok {
					detectedBgConflictID = bgID
				}
			}
			flushedChunk = takeTextChunk()
			mt.streamTextIdx = -1
			mt.streamThinkIdx = -1
			mt.appendTimelineLocked(TimelineItem{
				Kind:      "error",
				Harness:   harness,
				Text:      ev.Error,
				Timestamp: ev.Timestamp,
			})
			persistNow = true
		}

		held = false
		m.mu.Unlock()

		if agyBgScanNeeded {
			trPath := agyBgTrPath
			if trPath == "" && agyBgNativeID != "" {
				trPath = discover.LocateTranscript(core.HarnessAgy, agyBgNativeID)
			}
			var foundBg []core.BgTaskInfo
			if trPath != "" {
				foundBg = discover.DiscoverAgyBgTasks(trPath)
			}
			m.mu.Lock()
			held = true
			if cur, ok := m.tasks[taskID]; ok && cur.liveAdapter == ad {
				if trPath != "" && cur.transcriptPath == "" {
					cur.transcriptPath = trPath
				}
				cur.bgTasks = foundBg
				if cur.task.State == core.StateIdle {
					if n, _ := discover.FormatSubagentsOneLine(cur.subagents); n == 0 && len(cur.bgTasks) == 0 {
						cur.runningSince = time.Time{}
					}
				}
				m.writeStatusFileLocked()
			}
			held = false
			m.mu.Unlock()
		}

		if shouldSteerQueued {
			m.mu.Lock()
			held = true
			if mt := m.tasks[taskID]; mt != nil && len(mt.queuedPrompts) > 0 && canSteerForBackgroundWorkLocked(mt) {
				held = false // sendQueuedNowLocked releases it
				_ = m.sendQueuedNowLocked(mt)
			} else {
				held = false
				m.mu.Unlock()
			}
		}

		persistTextChunk(flushedChunk)
		if runSessionToSave != "" {
			sid := runSessionToSave
			m.enqueuePersist(func() {
				_ = m.store.UpdateRunSessionID(runID, sid)
			})
		}
		if taskToSave != nil {
			tCopy := *taskToSave
			m.enqueuePersist(func() {
				m.saveLatestTask(tCopy)
			})
		}
		if persistNow {
			evCopy := redactEventForPersistence(ev)
			m.enqueuePersist(func() {
				_, _ = m.store.AppendEvent(evCopy)
			})
		}
		if queuedDispatch != nil {
			queuedDispatch()
		}
		m.flushSideParentCommit(sideCommit)
		if parkedNotifyID != "" {
			m.notify(parkedNotifyID, "parked")
		}
		if runSessionToSave != "" {
			m.notify(taskID, "tasks")
		}
		if interruptedChanged {
			m.notify(taskID, "state")
		}
		m.notify(taskID, "event")
		if ev.Type == core.EventTurnDone && taskToSave != nil {
			m.noteTaskTopicActivity(taskToSave.ID, taskToSave.Cwd)
		}
	}

	persistTextChunk(takeTextChunk())

	// Subprocess exited — mark adapter dormant so next prompt cleanly resumes it.
	var exitNoteEv *core.Event
	var exitTaskToSave *core.Task
	var exitSideCommit *sideParentCommit
	var nextQueuedAfterExit *queuedPrompt
	m.mu.Lock()
	held = true
	if mt, ok := m.tasks[taskID]; ok && mt.liveAdapter == ad {
		mt.liveAdapter = nil
		mt.clearLaunchLocked()
		mt.clearPending()
		wasInterruptedForQueue := mt.interruptingForQueue
		end := stoppedExited
		if wasInterruptedForQueue {
			end = stoppedForQueue
		} else if !mt.cancelRequestedAt.IsZero() {
			end = stoppedCancelled
		}
		mt.interruptingForQueue = false
		mt.interruptRequestedAt = time.Time{}
		mt.cancelRequestedAt = time.Time{}
		mt.dispatchingQueued = false
		mt.dispatchingQueuedAt = time.Time{}
		// A finished turn whose reply only waits out bgReplyGrace is still a finished one.
		finishing := len(mt.activeDeliveries) == 0 && mt.task.State == core.StateIdle && !hasBackgroundWorkLocked(mt)
		if !mt.fallingBack && !finishing {
			m.settleTurnLocked(mt, end)
		}
		if mt.task.State == core.StateRunning || mt.task.State == core.StateNeedsInput {
			wasRunning := mt.task.State == core.StateRunning && !wasInterruptedForQueue
			mt.task.State = core.StateIdle
			mt.runningSince = time.Time{}
			mt.task.AttentionNote = ""
			mt.lastActivity = "Idle (exited)"
			if wasRunning {
				now := time.Now()
				note := "Agent process exited before finishing the turn."
				mt.streamTextIdx = -1
				mt.streamThinkIdx = -1
				mt.appendTimelineLocked(TimelineItem{
					Kind:      "system",
					Harness:   harness,
					Text:      note,
					Timestamp: now,
				})
				ev := core.Event{
					TaskID:    taskID,
					RunID:     runID,
					Harness:   harness,
					Type:      core.EventSystemNote,
					Text:      note,
					Timestamp: now,
				}
				exitNoteEv = &ev
				if mt.task.ParentTaskID != "" {
					exitSideCommit = m.completeSideSubagentLocked(mt, "error", note, now)
				}
				if len(mt.queuedPrompts) > 0 {
					mt.queuePaused = true
					mt.lastActivity = fmt.Sprintf("Exited · %d queued (paused)", len(mt.queuedPrompts))
				}
			}
			m.writeStatusFileLocked()
			tCopy := mt.task
			exitTaskToSave = &tCopy
		}
		if q, ok := mt.popQueuedIf(wasInterruptedForQueue); ok {
			nextQueuedAfterExit = &q
		}
		if nextQueuedAfterExit == nil && detectedBgConflictID != "" && harness == core.HarnessClaude {
			// Claude refused --resume because a background daemon still owns this session:
			// offer an inline 1-key choice (stop & retry, fork & retry, or cancel).
			req := buildClaudeBgConflictRequest(detectedBgConflictID)
			mt.pendingBgConflict = &claudeBgConflict{
				reqID:       req.ID,
				bgID:        detectedBgConflictID,
				prompt:      mt.lastSentPrompt.text,
				attachments: append([]core.Attachment(nil), mt.lastSentPrompt.attachments...),
			}
			mt.addPending(req)
			mt.task.State = core.StateNeedsInput
			mt.runningSince = time.Time{}
			mt.task.AttentionNote = fmt.Sprintf("Claude session running in background (%s)", detectedBgConflictID)
			mt.lastActivity = "Needs input · " + mt.task.AttentionNote
			m.writeStatusFileLocked()
			tCopy := mt.task
			exitTaskToSave = &tCopy
		}
	}
	held = false
	m.mu.Unlock()
	m.queueInflightSync() // the harness process is gone: nothing of it is in flight now
	// Always close/reap the exited adapter so cmd.Wait() runs and pipes are released
	// (prevents zombie processes when a harness exits naturally or crashes).
	go func(old adapter.Adapter) { _ = old.Close() }(ad)
	if exitTaskToSave != nil {
		tCopy := *exitTaskToSave
		m.enqueuePersist(func() {
			m.saveLatestTask(tCopy)
		})
	}
	if exitNoteEv != nil {
		evCopy := *exitNoteEv
		m.enqueuePersist(func() {
			_, _ = m.store.AppendEvent(evCopy)
		})
	}
	m.flushSideParentCommit(exitSideCommit)
	m.notify(taskID, "state")
	if nextQueuedAfterExit != nil {
		go func(qp queuedPrompt) {
			_ = m.sendPromptCoreWithDelivery(taskID, qp.text, qp.attachments, true, qp.shown, qp.delivery)
		}(*nextQueuedAfterExit)
	}
}

func (m *Manager) recordAdapterError(taskID, runID string, harness core.Harness, msg string) {
	now := time.Now()
	var taskToSave *core.Task
	var sideCommit *sideParentCommit
	m.mu.Lock()
	mt, ok := m.tasks[taskID]
	if ok {
		mt.clearLaunchLocked()
		mt.dispatchingQueued = false
		mt.dispatchingQueuedAt = time.Time{}
		mt.interruptingForQueue = false
		mt.interruptRequestedAt = time.Time{}
		mt.cancelRequestedAt = time.Time{}
		mt.runningSince = time.Time{}
		mt.task.State = core.StateError
		mt.task.AttentionNote = core.OneLine(msg, 48)
		mt.task.UpdatedAt = now
		if len(mt.queuedPrompts) > 0 {
			mt.queuePaused = true
			mt.lastActivity = fmt.Sprintf("Error · %d queued (paused)", len(mt.queuedPrompts))
		} else {
			mt.lastActivity = "Error · " + core.OneLine(msg, 48)
		}
		mt.appendTimelineLocked(TimelineItem{
			Kind:      "error",
			Harness:   harness,
			Text:      msg,
			Timestamp: now,
		})
		if mt.task.ParentTaskID != "" {
			sideCommit = m.completeSideSubagentLocked(mt, "error", msg, now)
		}
		m.writeStatusFileLocked()
		tCopy := mt.task
		taskToSave = &tCopy
	}
	var fb *modelFallback
	if ok {
		fb = m.modelFallbackLocked(mt, msg)
		if !mt.fallingBack {
			m.settleTurnLocked(mt, failedWith(msg))
		}
	}
	m.mu.Unlock()

	errEv := core.Event{
		TaskID:    taskID,
		RunID:     runID,
		Harness:   harness,
		Type:      core.EventError,
		Error:     msg,
		Timestamp: now,
	}
	m.enqueuePersist(func() {
		if taskToSave != nil {
			m.saveLatestTask(*taskToSave)
		}
		_, _ = m.store.AppendEvent(errEv)
	})
	m.flushSideParentCommit(sideCommit)
	m.notify(taskID, "event")
	m.applyModelFallback(taskID, fb)
}

// SetPermissionMode updates a task's permission mode (auto or ask).
// If switching to auto while a permission prompt is pending, it immediately approves it.
func (m *Manager) SetPermissionMode(taskID string, mode core.PermissionMode) error {
	m.mu.Lock()
	mt, ok := m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("task %q not found", taskID)
	}
	mt.task.PermissionMode = mode
	t := mt.task
	liveAd := mt.liveAdapter

	var autoApproveAdapter adapter.Adapter
	var autoApproveIDs []string
	// Switching to auto approves pending requests only if auto mode would have approved them
	// on arrival: plan approvals, questions and guarded side-effect actions still wait for you.
	if mode == core.PermAuto && mt.liveAdapter != nil {
		var approvable []string
		for _, req := range mt.pendingRequests() {
			if m.autoApprovableLocked(mt, req) {
				approvable = append(approvable, req.ID)
			}
		}
		for _, id := range approvable {
			mt.takePending(id)
		}
		if len(approvable) > 0 {
			autoApproveAdapter = mt.liveAdapter
			autoApproveIDs = approvable
			if mt.pendingInput != nil {
				note := pendingAttentionNote(mt.pendingInput)
				mt.task.State = core.StateNeedsInput
				mt.task.AttentionNote = note
				mt.lastActivity = "Needs input · " + note
			} else {
				mt.task.State = core.StateRunning
				mt.task.AttentionNote = ""
				mt.lastActivity = "Auto-approved · running..."
			}
			t = mt.task
			m.writeStatusFileLocked()
		}
	}
	m.enqueuePersist(func() { m.saveLatestTask(t) })
	m.mu.Unlock()

	if pc, ok := liveAd.(adapter.PermissionConfigurableAdapter); ok {
		pc.SetPermissionMode(mode)
	}
	if autoApproveAdapter != nil {
		go func() {
			for _, id := range autoApproveIDs {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				_ = autoApproveAdapter.Respond(ctx, core.InputDecision{RequestID: id, Action: "allow_once"})
				cancel()
			}
		}()
	}
	m.notify(taskID, "state")
	return nil
}

// TogglePermissionMode flips a task between auto and ask mode.
func (m *Manager) TogglePermissionMode(taskID string) (core.PermissionMode, error) {
	m.mu.RLock()
	mt, ok := m.tasks[taskID]
	var cur core.PermissionMode
	if ok {
		cur = mt.task.PermissionMode
	}
	m.mu.RUnlock()
	if !ok {
		return "", fmt.Errorf("task %q not found", taskID)
	}
	next := core.PermAsk
	if cur == core.PermAsk {
		next = core.PermAuto
	}
	if err := m.SetPermissionMode(taskID, next); err != nil {
		return "", err
	}
	return next, nil
}

// RespondInput sends the user's permission/question response back to the active harness.
func (m *Manager) RespondInput(taskID string, decision core.InputDecision) error {
	return m.RespondInputWithCeiling(taskID, decision, "")
}

// RespondInputWithCeiling answers a pending input request while enforcing an optional peer
// permission ceiling (e.g. core.PermAsk) atomically under m.mu on the exact request taken.
func (m *Manager) RespondInputWithCeiling(taskID string, decision core.InputDecision, maxPerm core.PermissionMode) error {
	m.mu.Lock()
	mt, ok := m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("task %q not found", taskID)
	}
	ad := mt.liveAdapter
	if mt.pendingBgConflict != nil && mt.pendingInput != nil && (decision.RequestID == "" || decision.RequestID == mt.pendingBgConflict.reqID) {
		conflict := mt.pendingBgConflict
		mt.pendingBgConflict = nil
		mt.takePending(conflict.reqID)
		choice := resolveBgConflictChoice(decision)
		now := time.Now()
		harness := mt.task.ActiveHarness
		runID := mt.task.ActiveRunID
		cwd := mt.task.Cwd
		model := mt.task.Model
		effort := mt.task.Effort
		nativeID := mt.nativeID
		launchEnv := m.launchEnvLocked(taskID)
		stopFn := m.stopClaudeBgFn
		if stopFn == nil {
			stopFn = adapter.StopClaudeBackgroundSession
		}

		switch choice {
		case "stop_and_retry":
			mt.task.State = core.StateRunning
			mt.task.AttentionNote = ""
			mt.task.UpdatedAt = now
			mt.lastLocalTurnAt = now
			mt.runningSince = now
			stopLaunchCtx, stopLaunchGen := mt.beginLaunchLocked()
			mt.lastActivity = "Stopping background session " + conflict.bgID + "…"
			m.writeStatusFileLocked()
			tCopy := mt.task
			m.mu.Unlock()

			m.enqueuePersist(func() {
				m.saveLatestTask(tCopy)
			})
			m.notify(taskID, "state")

			go func() {
				ctx, cancel := context.WithTimeout(stopLaunchCtx, 15*time.Second)
				err := stopFn(ctx, conflict.bgID, launchEnv)
				cancel()
				if m.isLaunchSuperseded(taskID, runID, stopLaunchGen) {
					return
				}
				if err != nil {
					m.recordAdapterError(taskID, runID, harness, err.Error())
					return
				}
				noteNow := time.Now()
				note := fmt.Sprintf("Stopped background Claude session (%s) — resuming here.", conflict.bgID)
				noteEv := core.Event{
					TaskID:    taskID,
					RunID:     runID,
					Harness:   harness,
					Type:      core.EventSystemNote,
					Text:      note,
					Timestamp: noteNow,
				}
				m.mu.Lock()
				if cur, ok := m.tasks[taskID]; ok && cur.task.ActiveRunID == runID {
					cur.streamTextIdx = -1
					cur.streamThinkIdx = -1
					cur.appendTimelineLocked(TimelineItem{
						Kind:      "system",
						Harness:   harness,
						Text:      note,
						Timestamp: noteNow,
					})
					cur.lastActivity = "Resuming Claude session…"
				}
				m.mu.Unlock()
				m.enqueuePersist(func() {
					_, _ = m.store.AppendEvent(noteEv)
				})
				m.notify(taskID, "event")
				m.dispatchPromptWithLaunch(taskID, runID, harness, cwd, model, effort, nativeID, nil, conflict.prompt, conflict.attachments, stopLaunchCtx, stopLaunchGen)
			}()
			return nil

		case "fork_and_retry":
			note := fmt.Sprintf("Forking Claude session from %s (--fork-session) — background session left running.", conflict.bgID)
			noteEv := core.Event{
				TaskID:    taskID,
				RunID:     runID,
				Harness:   harness,
				Type:      core.EventSystemNote,
				Text:      note,
				Timestamp: now,
			}
			mt.forkNextResume = true
			mt.task.State = core.StateRunning
			mt.task.AttentionNote = ""
			mt.task.UpdatedAt = now
			mt.lastLocalTurnAt = now
			mt.runningSince = now
			forkLaunchCtx, forkLaunchGen := mt.beginLaunchLocked()
			mt.lastActivity = "Forking Claude session…"
			mt.streamTextIdx = -1
			mt.streamThinkIdx = -1
			mt.appendTimelineLocked(TimelineItem{
				Kind:      "system",
				Harness:   harness,
				Text:      note,
				Timestamp: now,
			})
			m.writeStatusFileLocked()
			tCopy := mt.task
			m.mu.Unlock()

			m.enqueuePersist(func() {
				m.saveLatestTask(tCopy)
				_, _ = m.store.AppendEvent(noteEv)
			})
			m.notify(taskID, "event")
			go m.dispatchPromptWithLaunch(taskID, runID, harness, cwd, model, effort, nativeID, nil, conflict.prompt, conflict.attachments, forkLaunchCtx, forkLaunchGen)
			return nil

		default: // cancel
			mt.task.State = core.StateIdle
			mt.task.AttentionNote = ""
			mt.task.UpdatedAt = now
			mt.runningSince = time.Time{}
			mt.lastActivity = "Idle"
			m.writeStatusFileLocked()
			tCopy := mt.task
			m.mu.Unlock()

			m.enqueuePersist(func() {
				m.saveLatestTask(tCopy)
			})
			m.notify(taskID, "state")
			return nil
		}
	}
	if ad == nil || mt.pendingInput == nil {
		m.mu.Unlock()
		return errors.New("no pending input request for task")
	}
	if maxPerm == core.PermAsk {
		// Ask-capped peers must answer the currently visible request (never target a queued
		// hidden request by guessed ID) and may never escalate to allow_always or pass an
		// adapter OptionID for a permission prompt.
		if decision.Action == "allow_always" {
			m.mu.Unlock()
			return errors.New("peer permission ceiling is ask; allow_always is not permitted")
		}
		if decision.RequestID == "" || decision.RequestID != mt.pendingInput.ID {
			m.mu.Unlock()
			return errors.New("peer permission ceiling requires matching the active input request")
		}
		if mt.pendingInput.Kind == core.InputKindPermission {
			switch decision.Action {
			case "allow_once", "deny":
				decision.OptionID = ""
			default:
				m.mu.Unlock()
				return errors.New("peer permission ceiling is ask; only allow_once or deny is permitted")
			}
		}
	}
	// Answer exactly the request the decision names (default: the one shown). A stale answer
	// (e.g. from a second frontend) must not consume a different request.
	pendingReq := mt.takePending(decision.RequestID)
	if pendingReq == nil {
		m.mu.Unlock()
		return fmt.Errorf("request %q is no longer pending", decision.RequestID)
	}
	decision.RequestID = pendingReq.ID
	now := time.Now()
	var answerEv *core.Event
	if pendingReq.Kind == core.InputKindQuestion && decision.Action == "answer" {
		if answerText := formatQuestionTimelineAnswer(pendingReq, decision); answerText != "" {
			ev := core.Event{
				TaskID:    taskID,
				RunID:     mt.task.ActiveRunID,
				Harness:   mt.task.ActiveHarness,
				Type:      core.EventUserMessage,
				Text:      answerText,
				Timestamp: now,
			}
			answerEv = &ev
			mt.appendTimelineLocked(TimelineItem{
				Kind:      "user",
				Harness:   mt.task.ActiveHarness,
				Text:      answerText,
				Timestamp: now,
			})
			mt.lastLocalTurnAt = now
			mt.task.UpdatedAt = now
		}
	}
	if mt.pendingInput != nil {
		// More requests are waiting: show the next one.
		note := pendingAttentionNote(mt.pendingInput)
		mt.task.State = core.StateNeedsInput
		mt.task.AttentionNote = note
		mt.lastActivity = "Needs input · " + note
	} else {
		mt.task.State = core.StateRunning
		mt.task.AttentionNote = ""
		mt.lastActivity = "Running..."
	}
	m.writeStatusFileLocked()
	m.mu.Unlock()

	if answerEv != nil {
		m.notify(taskID, "event")
	} else {
		m.notify(taskID, "state")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := ad.Respond(ctx, decision); err != nil {
		m.mu.Lock()
		if cur, ok := m.tasks[taskID]; ok {
			if answerEv != nil {
				// The answer never reached the harness: take it back out of the timeline (it
				// was shown at once, but is only saved once delivered).
				cur.dropTimelineUser(answerEv.Text, answerEv.Timestamp)
			}
			// Put the request back in front of the user if the harness still holds it, so the
			// prompt isn't lost. One it no longer holds (withdrawn, already answered) can't be
			// answered, so showing it again would leave the session stuck on it.
			if cur.liveAdapter == ad && !errors.Is(err, adapter.ErrNoPendingRequest) {
				cur.restorePendingFront(pendingReq)
				cur.task.State = core.StateNeedsInput
				note := pendingAttentionNote(cur.pendingInput)
				cur.task.AttentionNote = note
				cur.lastActivity = "Needs input · " + note
				m.writeStatusFileLocked()
			}
		}
		m.mu.Unlock()
		m.notify(taskID, "state")
		return err
	}
	if answerEv != nil {
		ansCopy := *answerEv
		m.mu.Lock()
		var tCopy core.Task
		if cur, ok := m.tasks[taskID]; ok {
			tCopy = cur.task
		}
		m.mu.Unlock()
		m.enqueuePersist(func() {
			if tCopy.ID != "" {
				m.saveLatestTask(tCopy)
			}
			_, _ = m.store.AppendEvent(ansCopy)
		})
	}
	return nil
}

func (mt *managedTask) rebuildToolIndexLocked() {
	mt.toolIndex = make(map[string]int)
	for i, it := range mt.timeline {
		if it.Tool != nil && it.Tool.ID != "" && !it.Earlier {
			mt.toolIndex[it.Tool.ID] = i
		}
	}
}

// dropTimelineUser removes the latest user item with exactly this text and time: an answer
// shown at once whose delivery then failed.
func (mt *managedTask) dropTimelineUser(text string, at time.Time) {
	for i := len(mt.timeline) - 1; i >= 0; i-- {
		it := mt.timeline[i]
		if it.Kind == "user" && it.Text == text && it.Timestamp.Equal(at) {
			mt.timeline = slices.Delete(mt.timeline, i, i+1)
			mt.rebuildToolIndexLocked()
			shift := func(idx int) int {
				switch {
				case idx == i:
					return -1
				case idx > i:
					return idx - 1
				}
				return idx
			}
			mt.streamTextIdx, mt.streamThinkIdx = shift(mt.streamTextIdx), shift(mt.streamThinkIdx)
			mt.cachedLastMsg = latestTimelineMessageTime(mt.timeline)
			mt.bumpTimelineLocked()
			return
		}
	}
}

func formatQuestionTimelineAnswer(req *core.InputRequest, decision core.InputDecision) string {
	if req == nil {
		return strings.TrimSpace(decision.Text)
	}
	if len(req.Questions) > 1 {
		var lines []string
		for i, q := range req.Questions {
			ans := strings.TrimSpace(decision.Answers[q.ID])
			if ans == "" {
				ans = strings.TrimSpace(decision.Answers[q.Question])
			}
			if ans == "" && i == len(req.Questions)-1 {
				ans = strings.TrimSpace(decision.Text)
			}
			if ans == "" {
				continue
			}
			prompt := strings.TrimSpace(q.Header)
			if prompt == "" {
				prompt = strings.TrimSpace(q.Question)
			}
			if prompt != "" {
				lines = append(lines, fmt.Sprintf("%s → %s", prompt, ans))
			} else {
				lines = append(lines, ans)
			}
		}
		if len(lines) > 0 {
			return strings.Join(lines, "\n")
		}
	}
	ans := strings.TrimSpace(decision.Text)
	if ans == "" && len(req.Questions) == 1 {
		ans = strings.TrimSpace(decision.Answers[req.Questions[0].ID])
		if ans == "" {
			ans = strings.TrimSpace(decision.Answers[req.Questions[0].Question])
		}
	}
	if ans == "" {
		ans = strings.TrimSpace(decision.OptionID)
	}
	if ans == "" {
		return ""
	}
	qText := strings.TrimSpace(req.Details)
	if len(req.Questions) == 1 && strings.TrimSpace(req.Questions[0].Question) != "" {
		qText = strings.TrimSpace(req.Questions[0].Question)
	}
	if qText != "" {
		return qText + "\n→ " + ans
	}
	return ans
}

// CancelTurn interrupts an in-flight turn on taskID.
// Calling CancelTurn a second time after forceEscalateAfter while still running
// force-closes a hung subprocess so the task cleanly returns to Idle.
func (m *Manager) CancelTurn(taskID string) error {
	m.mu.Lock()
	mt, ok := m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return nil
	}
	ad := mt.liveAdapter
	mt.pendingPark = nil

	if ad == nil {
		if mt.pendingBgConflict != nil {
			mt.pendingBgConflict = nil
			mt.clearPending()
			mt.task.State = core.StateIdle
			mt.task.AttentionNote = ""
			mt.runningSince = time.Time{}
			mt.lastActivity = "Idle"
			m.writeStatusFileLocked()
			tCopy := mt.task
			m.mu.Unlock()
			m.enqueuePersist(func() {
				m.saveLatestTask(tCopy)
			})
			m.notify(taskID, "state")
			return nil
		}
		if mt.launching {
			// Ctrl+C while the subprocess is still starting: cancel the in-flight launch
			// context immediately so Start/Resume aborts and kills any starting subprocess
			// right away (releasing harness locks instead of waiting out the 45s timeout).
			mt.clearLaunchLocked()
			mt.dispatchingQueued = false
			mt.dispatchingQueuedAt = time.Time{}
			mt.cancelRequestedAt = time.Time{}
			mt.runningSince = time.Time{}
			m.settleTurnLocked(mt, stoppedCancelled)
			mt.task.State = core.StateIdle
			mt.task.AttentionNote = ""
			if len(mt.queuedPrompts) > 0 {
				mt.queuePaused = true
				mt.lastActivity = fmt.Sprintf("Cancelled · %d queued (paused — Enter to send)", len(mt.queuedPrompts))
			} else {
				mt.lastActivity = "Cancelled"
			}
			m.writeStatusFileLocked()
			tCopy := mt.task
			m.mu.Unlock()
			m.enqueuePersist(func() { m.saveLatestTask(tCopy) })
			m.notify(taskID, "state")
			return nil
		}
		if mt.externalActive && !mt.launching {
			mt.externalActive = false
			mt.interruptingForQueue = false
			mt.interruptRequestedAt = time.Time{}
			mt.cancelRequestedAt = time.Time{}
			if mt.task.State == core.StateRunning {
				mt.task.State = core.StateIdle
				mt.runningSince = time.Time{}
				mt.lastActivity = "Idle"
				m.writeStatusFileLocked()
			}
			m.mu.Unlock()
			m.notify(taskID, "state")
			return nil
		}
		m.mu.Unlock()
		return nil
	}

	if mt.task.State != core.StateRunning && mt.task.State != core.StateNeedsInput {
		// Nothing to cancel. Stamping cancelRequestedAt here used to linger and let the
		// watchdog force-kill a later, unrelated turn (e.g. one Claude starts on its own).
		m.mu.Unlock()
		return nil
	}

	if mt.task.State == core.StateRunning && !mt.cancelRequestedAt.IsZero() && time.Since(mt.cancelRequestedAt) >= getForceEscalateAfter() {
		if len(mt.queuedPrompts) > 0 {
			mt.queuePaused = true // a force-stop must not be followed by the next queued prompt
		}
		m.settleTurnLocked(mt, stoppedCancelled)
		mt.liveAdapter = nil
		mt.clearPending()
		mt.externalActive = false
		mt.interruptingForQueue = false
		mt.interruptRequestedAt = time.Time{}
		mt.cancelRequestedAt = time.Time{}
		mt.dispatchingQueued = false
		mt.dispatchingQueuedAt = time.Time{}
		mt.runningSince = time.Time{}
		mt.task.State = core.StateIdle
		mt.task.AttentionNote = ""
		mt.lastActivity = "Idle (cancelled)"
		if mt.queuePaused {
			mt.lastActivity = fmt.Sprintf("Cancelled · %d queued (paused — Enter to send)", len(mt.queuedPrompts))
		}
		m.writeStatusFileLocked()
		tCopy := mt.task
		m.mu.Unlock()

		go func(old adapter.Adapter) { _ = old.Close() }(ad)
		m.enqueuePersist(func() {
			m.saveLatestTask(tCopy)
		})
		m.notify(taskID, "state")
		return nil
	}

	if mt.cancelRequestedAt.IsZero() {
		mt.cancelRequestedAt = time.Now()
	}
	m.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return ad.Cancel(ctx)
}

// DetachForNative closes any live headless adapter for taskID before launching the native CLI escape hatch.
func (m *Manager) DetachForNative(taskID string) (core.Harness, string, string, error) {
	m.mu.Lock()
	mt, ok := m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return "", "", "", fmt.Errorf("task %q not found", taskID)
	}
	ad := mt.liveAdapter
	wasRunning := mt.task.State == core.StateRunning
	mt.liveAdapter = nil
	mt.clearLaunchLocked()
	mt.externalActive = false
	mt.interruptingForQueue = false
	mt.interruptRequestedAt = time.Time{}
	mt.cancelRequestedAt = time.Time{}
	mt.dispatchingQueued = false
	mt.dispatchingQueuedAt = time.Time{}
	mt.queuePaused = false
	mt.runningSince = time.Time{}
	mt.clearPending()
	m.settleTurnLocked(mt, stoppedNative)
	// Queued prompts are dropped, except replies to this session: they wait for the user to
	// come back.
	var requests, replies []queuedPrompt
	for _, q := range mt.queuedPrompts {
		if q.delivery != nil && q.delivery.mode == core.AgentMsgReply {
			replies = append(replies, q)
		} else {
			requests = append(requests, q)
		}
	}
	mt.queuedPrompts = requests
	m.settleQueuedLocked(mt, stoppedNative)
	mt.queuedPrompts, mt.queuePaused = replies, len(replies) > 0
	mt.task.State = core.StateIdle
	mt.task.AttentionNote = ""
	harness := mt.task.ActiveHarness
	nativeID := mt.nativeID
	cwd := mt.task.Cwd
	m.writeStatusFileLocked()
	m.mu.Unlock()

	if ad != nil {
		// Politely cancel any in-flight turn before killing the headless process so
		// the native CLI doesn't resume an orphaned server-side turn.
		if wasRunning {
			cancelCtx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
			_ = ad.Cancel(cancelCtx)
			cancel()
		}
		_ = ad.Close()
	}
	m.notify(taskID, "state")
	return harness, nativeID, cwd, nil
}

// AllTaskMeta returns lightweight copies of all active task records keyed by task ID
// (without building or sorting timeline snapshots) for fast peer visibility checks.
func (m *Manager) AllTaskMeta() map[string]core.Task {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]core.Task, len(m.tasks))
	for id, mt := range m.tasks {
		out[id] = mt.task
	}
	return out
}

// SortedSnapshots returns all active tasks ordered by attention priority then recency.
func (m *Manager) SortedSnapshots() []TaskSnapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()

	return m.sortedSnapshotsLocked()
}

func (m *Manager) sortedSnapshotsLocked() []TaskSnapshot {
	out := make([]TaskSnapshot, 0, len(m.tasks))
	byParent := m.childrenByParentLocked()
	for _, mt := range m.tasks {
		out = append(out, m.snapshotOfLocked(mt, false, byParent))
	}
	SortSnapshots(out)
	return out
}

// SnapshotRows returns the rows SortedSnapshots would list for taskIDs, in no particular order;
// a session that no longer exists has none. A window that keeps the list refreshes the rows of
// the sessions that changed with it instead of reading the whole list again.
func (m *Manager) SnapshotRows(taskIDs []string) []TaskSnapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]TaskSnapshot, 0, len(taskIDs))
	byParent := m.childrenByParentLocked()
	for _, id := range taskIDs {
		if mt, ok := m.tasks[id]; ok {
			out = append(out, m.snapshotOfLocked(mt, false, byParent))
		}
	}
	return out
}

// SortSnapshots puts rows in the order SortedSnapshots lists them: sessions that need attention
// first, then the most recently active.
func SortSnapshots(out []TaskSnapshot) {
	sort.Slice(out, func(i, j int) bool {
		pi, pj := out[i].Task.State.Priority(), out[j].Task.State.Priority()
		if pi != pj {
			return pi < pj
		}
		ti := out[i].LastMessageAt
		if ti.IsZero() {
			ti = out[i].Task.UpdatedAt
		}
		tj := out[j].LastMessageAt
		if tj.IsZero() {
			tj = out[j].Task.UpdatedAt
		}
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return out[i].Task.ID < out[j].Task.ID
	})
}

// Snapshot returns a full snapshot (including timeline) for one task.
func (m *Manager) Snapshot(taskID string) (TaskSnapshot, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mt, ok := m.tasks[taskID]
	if !ok {
		return TaskSnapshot{}, false
	}
	return m.snapshotOfLocked(mt, true, nil), true
}

// SnapshotMeta returns metadata for taskID without copying its timeline slice.
func (m *Manager) SnapshotMeta(taskID string) (TaskSnapshot, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mt, ok := m.tasks[taskID]
	if !ok {
		return TaskSnapshot{}, false
	}
	return m.snapshotOfLocked(mt, false, nil), true
}

// SnapshotIfTimelineChanged returns a snapshot for taskID, omitting the expensive deep copy
// of Timeline when the task's timeline revision already matches knownTimelineRev (and is > 0).
// Callers still receive up-to-date metadata (state, steps, pending input, TimelineRev, TimelineLen).
func (m *Manager) SnapshotIfTimelineChanged(taskID string, knownTimelineRev uint64) (TaskSnapshot, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mt, ok := m.tasks[taskID]
	if !ok {
		return TaskSnapshot{}, false
	}
	includeTimeline := knownTimelineRev == 0 || mt.timelineRev == 0 || mt.timelineRev != knownTimelineRev
	return m.snapshotOfLocked(mt, includeTimeline, nil), true
}

// HasOlderHistory reports in O(1) whether older history is available for taskID.
func (m *Manager) HasOlderHistory(taskID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mt, ok := m.tasks[taskID]
	if !ok {
		return false
	}
	return mt.hasOlderHistoryLocked()
}

// TrimTimelineWindow evicts older turns from RAM for an idle task whose in-memory timeline
// has grown past the working window, keeping the most recent turns on a clean user-turn
// boundary so memory stays bounded while older turns remain reloadable via LoadOlderHistory.
func (m *Manager) TrimTimelineWindow(taskID string) bool {
	m.mu.Lock()
	mt, ok := m.tasks[taskID]
	if !ok || m.store == nil || mt.task.State == core.StateRunning || mt.launching ||
		mt.streamTextIdx >= 0 || mt.streamThinkIdx >= 0 || mt.pendingInput != nil {
		m.mu.Unlock()
		return false
	}
	n := len(mt.timeline)
	if n <= trimTriggerItems && countTimelineUserTurns(mt.timeline) <= trimTriggerTurns {
		m.mu.Unlock()
		return false
	}
	// Walk backwards from the tail to find a clean user-turn boundary within the keep budget.
	cutIdx := 0
	turnsSeen := 0
	for i := n - 1; i >= 0; i-- {
		if mt.timeline[i].Kind == "user" && strings.TrimSpace(mt.timeline[i].Text) != "" {
			turnsSeen++
			if turnsSeen >= trimKeepTurns {
				cutIdx = i
				break
			}
		}
		if n-i >= trimKeepMaxItems {
			// Advance forward from i to the nearest user-turn start inside the kept tail if possible.
			cutIdx = i
			for j := i; j < n; j++ {
				if mt.timeline[j].Kind == "user" && strings.TrimSpace(mt.timeline[j].Text) != "" {
					cutIdx = j
					break
				}
			}
			break
		}
	}
	// Never evict a still-running tool or running side subagent.
	for i := 0; i < cutIdx; i++ {
		it := mt.timeline[i]
		if (it.Tool != nil && (it.Tool.Status == core.ToolRunning || it.Tool.Status == core.ToolPending)) ||
			(it.Kind == "side" && it.Side != nil && it.Side.Status == "running") {
			cutIdx = i
			break
		}
	}
	if cutIdx <= 0 || cutIdx >= n {
		m.mu.Unlock()
		return false
	}

	kept := make([]TimelineItem, n-cutIdx)
	copy(kept, mt.timeline[cutIdx:])
	mt.timeline = kept
	mt.rebuildToolIndexLocked()
	mt.cachedLastMsg = latestTimelineMessageTime(kept)
	mt.storeHasMore = true
	if mt.nativeID != "" {
		mt.hydrateTurns = discover.DefaultHydrateTurns
		mt.hydrateMaxItems = discover.DefaultHydrateMaxItems
		if mt.transcriptPath != "" || mt.task.ActiveHarness == core.HarnessCodex {
			mt.transcriptHasMore = true
		}
	}
	mt.hydrated = hydrationMark{}
	mt.bumpTimelineLocked()
	m.mu.Unlock()
	m.notify(taskID, "event") // other windows showing this session see it shrink
	return true
}

// Counts returns (needsInput, running, total) across all active tasks,
// counting sessions with actively running child subagents as running too.
func (m *Manager) Counts() (needsInput, running, total int) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	total = len(m.tasks)
	for _, mt := range m.tasks {
		switch mt.task.State {
		case core.StateNeedsInput:
			needsInput++
		case core.StateRunning:
			running++
		default:
			if n, _ := discover.FormatSubagentsOneLine(mt.subagents); n > 0 || len(mt.bgTasks) > 0 {
				running++
			}
		}
	}
	return
}

// ReloadBlockingSessions counts work that would be interrupted or lost when dxh
// closes its adapters and restarts. Sessions observed through native transcripts
// are owned by another process and keep running.
func (m *Manager) ReloadBlockingSessions() int {
	return len(m.ReloadBlockingSessionNames())
}

// ReloadBlockingSessionNames returns display labels (e.g. "work (claude)") for every
// managed session that would be interrupted by a dxh reload.
func (m *Manager) ReloadBlockingSessionNames() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var names []string
	for _, mt := range m.tasks {
		blocking := mt.launching || mt.pendingInput != nil || len(mt.queuedPrompts) > 0 ||
			(mt.liveAdapter != nil && (mt.task.State == core.StateRunning || mt.task.State == core.StateNeedsInput || hasBackgroundWorkLocked(mt)))
		if !blocking {
			continue
		}
		label := strings.TrimSpace(mt.task.Name)
		if label == "" {
			label = mt.task.ID
		}
		if mt.task.ActiveHarness != "" {
			label = fmt.Sprintf("%s (%s)", label, mt.task.ActiveHarness)
		}
		names = append(names, label)
	}
	sort.Strings(names)
	return names
}

// OpenSessions counts sessions with a live harness h process (busy or idle).
func (m *Manager) OpenSessions(h core.Harness) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n := 0
	for _, mt := range m.tasks {
		if mt.liveAdapter != nil && mt.task.ActiveHarness == h {
			n++
		}
	}
	return n
}

type activeChildStats struct {
	runningCount  int
	earliestSince time.Time
	summary       string
}

func (m *Manager) childrenByParentLocked() map[string][]*managedTask {
	// A nil index means the caller requested a single snapshot. An empty
	// catalog of children must still be reusable across all rows.
	byParent := make(map[string][]*managedTask)
	for _, mt := range m.tasks {
		if mt.task.Archived || mt.task.ParentTaskID == "" {
			continue
		}
		byParent[mt.task.ParentTaskID] = append(byParent[mt.task.ParentTaskID], mt)
	}
	return byParent
}

func (m *Manager) activeChildStatsLocked(parentID string, byParent map[string][]*managedTask) activeChildStats {
	if parentID == "" || len(m.tasks) <= 1 {
		return activeChildStats{}
	}
	if byParent == nil {
		byParent = m.childrenByParentLocked()
	}
	if len(byParent[parentID]) == 0 {
		return activeChildStats{}
	}
	visited := map[string]bool{parentID: true}
	queue := []string{parentID}
	var stats activeChildStats
	var names []string
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, ch := range byParent[cur] {
			if ch.task.Archived || visited[ch.task.ID] {
				continue
			}
			visited[ch.task.ID] = true
			queue = append(queue, ch.task.ID)
			chSubs, _ := discover.FormatSubagentsOneLine(ch.subagents)
			chWorking := ch.task.State == core.StateRunning || chSubs > 0 || len(ch.bgTasks) > 0
			if !chWorking {
				continue
			}
			stats.runningCount++
			rs := ch.runningSince
			if rs.IsZero() {
				rs = ch.lastLocalTurnAt
			}
			if rs.IsZero() {
				rs = ch.task.UpdatedAt
			}
			if !rs.IsZero() && (stats.earliestSince.IsZero() || rs.Before(stats.earliestSince)) {
				stats.earliestSince = rs
			}
			name := strings.TrimSpace(ch.task.Name)
			if name == "" {
				name = ch.task.ID
			}
			names = append(names, name)
		}
	}
	if stats.runningCount > 0 {
		sort.Strings(names)
		if stats.runningCount == 1 {
			stats.summary = core.OneLine("1 sub-agent · "+names[0], 96)
		} else {
			stats.summary = core.OneLine(fmt.Sprintf("%d sub-agents · %s", stats.runningCount, strings.Join(names, ", ")), 96)
		}
	}
	return stats
}

func (m *Manager) snapshotOfLocked(mt *managedTask, includeTimeline bool, byParent map[string][]*managedTask) TaskSnapshot {
	var lastMsg time.Time
	if mt.timelineRev != 0 {
		lastMsg = mt.cachedLastMsg
	} else if len(mt.timeline) > 0 {
		lastMsg = latestTimelineMessageTime(mt.timeline)
	}
	if lastMsg.IsZero() {
		lastMsg = mt.task.UpdatedAt
	}
	var lastUser, lastAssistant string
	for i := len(mt.timeline) - 1; i >= 0; i-- {
		it := mt.timeline[i]
		if it.Kind == "assistant" && strings.TrimSpace(it.Text) != "" {
			if lastAssistant == "" && lastUser == "" {
				lastAssistant = it.Text
			}
		} else if it.Kind == "user" && strings.TrimSpace(it.Text) != "" {
			if lastUser == "" {
				if from, _, ok := core.ParseAgentMessage(it.Text); ok {
					if _, _, ok := core.ParseSupervisorLabel(from); ok {
						continue // sent back by its supervisor: still the user's request
					}
				}
				lastUser = discover.CleanUserPrompt(it.Text)
				// Stop here so an older assistant answer from a previous turn is never paired
				// underneath a newer user prompt that hasn't been answered yet.
				break
			}
		}
	}
	runningSubs, _ := discover.FormatSubagentsOneLine(mt.subagents)
	childStats := m.activeChildStatsLocked(mt.task.ID, byParent)
	totalRunningSubs := runningSubs + childStats.runningCount
	ownWorking := mt.task.State == core.StateRunning || runningSubs > 0 || len(mt.bgTasks) > 0
	isWorking := ownWorking || childStats.runningCount > 0
	summary := discover.BuildOneLineSummary(mt.steps, mt.subagents, lastAssistant, isWorking)
	if runningSubs == 0 && len(mt.bgTasks) > 0 {
		summary = "Bg · " + mt.bgTasks[len(mt.bgTasks)-1].Command
	} else if mt.task.State == core.StateIdle && !ownWorking && childStats.runningCount > 0 {
		summary = childStats.summary
	}
	if summary == "" && lastUser != "" {
		if isWorking && mt.lastActivity != "" && mt.lastActivity != "Idle" && mt.lastActivity != "Ready" {
			summary = mt.lastActivity
		} else {
			summary = discover.ExtractQuestionOrTakeaway(lastUser)
		}
	}
	needsReply := mt.task.State == core.StateIdle && totalRunningSubs == 0 && len(mt.bgTasks) == 0 && discover.DetectNeedsReply(lastAssistant)

	snap := TaskSnapshot{
		Task:              mt.task,
		ProjectRoot:       ResolveProjectRootForCwd(mt.task.Cwd),
		NativeID:          mt.nativeID,
		LastActivity:      mt.lastActivity,
		LatestThought:     mt.latestThought,
		LastMessageAt:     lastMsg,
		LastLocalTurnAt:   mt.lastLocalTurnAt,
		RunningSubagents:  totalRunningSubs,
		Summary:           summary,
		NeedsReply:        needsReply,
		LastUser:          lastUser,
		LastAssistant:     lastAssistant,
		InterruptingQueue: mt.interruptingForQueue,
		QueuePaused:       mt.queuePaused,
		Live:              mt.liveAdapter != nil,
		PendingHandoff:    mt.pendingHandoff != "",
		ContextTokens:     mt.contextTokens,
		ContextWindow:     mt.contextWindow,
		ContextEstimated:  mt.contextEstimated,
		HasOlderHistory:   mt.hasOlderHistoryLocked(),
		TimelineRev:       mt.timelineRev,
		TimelineLen:       len(mt.timeline),
		TimelineOmitted:   !includeTimeline && len(mt.timeline) > 0,
		Supervision:       m.supervisionViewLocked(mt),
	}
	if worker := m.supervisedByLocked(mt.task.ID); worker != nil {
		snap.Supervises = worker.task.ID
	}
	if snap.Supervision.NeedsYou() {
		snap.NeedsReply = snap.NeedsReply || mt.task.State == core.StateIdle
		snap.Summary = snap.Supervision.Status()
	} else if snap.Supervision.Busy() && mt.task.State == core.StateIdle {
		snap.NeedsReply = false // its question goes to the supervisor first
		snap.Summary = "supervised by " + string(snap.Supervision.Harness) + " · " + snap.Supervision.Status()
	}
	if isWorking {
		var rs time.Time
		if ownWorking {
			rs = mt.runningSince
			if rs.IsZero() {
				rs = mt.lastLocalTurnAt
			}
		} else {
			rs = childStats.earliestSince
		}
		snap.RunningSince = rs
	}
	if len(mt.steps) > 0 {
		snap.Steps = append([]core.StepItem(nil), mt.steps...)
	}
	if len(mt.subagents) > 0 {
		snap.Subagents = append([]core.SubagentInfo(nil), mt.subagents...)
	}
	if len(mt.bgTasks) > 0 {
		snap.BgTasks = append([]core.BgTaskInfo(nil), mt.bgTasks...)
	}
	if len(mt.queuedPrompts) > 0 {
		snap.QueuedPrompts = make([]string, 0, len(mt.queuedPrompts))
		snap.QueuedPromptIDs = make([]string, 0, len(mt.queuedPrompts))
		for _, qp := range mt.queuedPrompts {
			snap.QueuedPromptIDs = append(snap.QueuedPromptIDs, qp.id)
			snap.QueuedPrompts = append(snap.QueuedPrompts, formatUserDisplayText(qp.text, qp.attachments))
		}
	}
	if mt.pendingInput != nil {
		cp := *mt.pendingInput
		snap.PendingInput = &cp
		snap.PendingCount = 1 + len(mt.pendingQueue)
	}
	if includeTimeline && len(mt.timeline) > 0 {
		snap.Timeline = make([]TimelineItem, len(mt.timeline))
		for i, item := range mt.timeline {
			if item.Tool != nil {
				tCopy := *item.Tool
				item.Tool = &tCopy
			}
			if item.Side != nil {
				sCopy := *item.Side
				item.Side = &sCopy
			}
			if len(item.Attachments) > 0 {
				item.Attachments = append([]core.Attachment(nil), item.Attachments...)
			}
			snap.Timeline[i] = item
		}
	}
	return snap
}

func (m *Manager) writeStatusFileLocked() {
	if m.statusPath == "" || m.shuttingDown {
		return // after Close the status line stays empty
	}
	var needs, running int
	for _, mt := range m.tasks {
		switch mt.task.State {
		case core.StateNeedsInput:
			needs++
		case core.StateRunning:
			running++
		default:
			if n, _ := discover.FormatSubagentsOneLine(mt.subagents); n > 0 {
				running++
			}
		}
	}
	var parts []string
	if needs > 0 {
		parts = append(parts, fmt.Sprintf("▲%d", needs))
	}
	if running > 0 {
		parts = append(parts, fmt.Sprintf("●%d", running))
	}
	out := strings.Join(parts, " ")
	if m.hasLastStatus && m.lastStatusText == out {
		return
	}
	m.lastStatusText = out
	m.hasLastStatus = true
	statusPath := m.statusPath
	m.enqueuePersist(func() {
		_ = os.MkdirAll(filepath.Dir(statusPath), 0o755)
		_ = os.WriteFile(statusPath, []byte(out), 0o644)
	})
}

// addPending queues req behind the request currently shown (replacing one with the same ID).
func (mt *managedTask) addPending(req *core.InputRequest) {
	if req == nil {
		return
	}
	if mt.pendingInput == nil || mt.pendingInput.ID == req.ID {
		mt.pendingInput = req
		return
	}
	for i, q := range mt.pendingQueue {
		if q.ID == req.ID {
			mt.pendingQueue[i] = req
			return
		}
	}
	mt.pendingQueue = append(mt.pendingQueue, req)
}

// takePending removes and returns the pending request with id ("" = the one shown); the next
// queued request becomes the one shown. Returns nil if no such request is pending.
func (mt *managedTask) takePending(id string) *core.InputRequest {
	if mt.pendingInput != nil && (id == "" || mt.pendingInput.ID == id) {
		req := mt.pendingInput
		mt.pendingInput = nil
		if len(mt.pendingQueue) > 0 {
			mt.pendingInput = mt.pendingQueue[0]
			mt.pendingQueue = mt.pendingQueue[1:]
		}
		return req
	}
	for i, q := range mt.pendingQueue {
		if q.ID == id {
			mt.pendingQueue = append(mt.pendingQueue[:i], mt.pendingQueue[i+1:]...)
			return q
		}
	}
	return nil
}

// restorePendingFront puts a request back at the front of the pending queue (e.g. after Respond error).
func (mt *managedTask) restorePendingFront(req *core.InputRequest) {
	if req == nil {
		return
	}
	if mt.pendingInput == nil {
		mt.pendingInput = req
		return
	}
	if mt.pendingInput.ID == req.ID {
		return
	}
	mt.pendingQueue = append([]*core.InputRequest{mt.pendingInput}, mt.pendingQueue...)
	mt.pendingInput = req
}

// clearPending drops every pending request (the turn ended, the process went away, …).
func (mt *managedTask) clearPending() {
	mt.pendingInput = nil
	mt.pendingQueue = nil
}

// pendingRequests lists the shown request followed by the queued ones.
func (mt *managedTask) pendingRequests() []*core.InputRequest {
	if mt.pendingInput == nil {
		return nil
	}
	return append([]*core.InputRequest{mt.pendingInput}, mt.pendingQueue...)
}

func pendingAttentionNote(req *core.InputRequest) string {
	note := req.Title
	if req.Details != "" {
		note += ": " + core.OneLine(req.Details, 48)
	}
	return note
}

// hasBackgroundWork reports whether any subagent is running or a background task is pending.
func hasBackgroundWork(subs []core.SubagentInfo, bgs []core.BgTaskInfo) bool {
	return len(bgs) > 0 || hasRunningSubagent(subs)
}

func hasBackgroundWorkLocked(mt *managedTask) bool {
	return hasBackgroundWork(mt.subagents, mt.bgTasks)
}

// BackgroundWork returns how many background tasks and running subagents a task has
// (e.g. so the UI can warn before an action that would stop them).
func (m *Manager) BackgroundWork(taskID string) (bgTasks, subagents int) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mt, ok := m.tasks[taskID]
	if !ok {
		return 0, 0
	}
	n, _ := discover.FormatSubagentsOneLine(mt.subagents)
	return len(mt.bgTasks), n
}

// Close shuts down all live adapters cleanly and clears the tmux status file.
func (m *Manager) Close() {
	m.stopOnce.Do(func() {
		if m.stopWatch != nil {
			close(m.stopWatch)
		}
	})
	m.stopCron() // before mu: a run it is starting needs it
	m.stopTopicMonitor()
	m.mu.Lock()
	m.shuttingDown = true // no new pumps from here on (see startOrResumeAdapter)
	var adapters []adapter.Adapter
	var notes []core.Event
	var recorded []string
	now := time.Now()
	m.closeAgentMessagesLocked()
	for taskID, mt := range m.tasks {
		if mt.liveAdapter != nil || mt.launching {
			// Record sessions with ongoing background agents/shells; Turn adds context when a
			// turn was also actively running (never StateNeedsInput). A /reload also records a
			// running turn on its own, so it's picked back up — a session merely waiting on
			// the user never is.
			turn := runningOwnTurn(mt)
			reason := reasonRestart
			if m.uncleanExit {
				reason = reasonCrash
			} else if m.resumeAfterRestart {
				reason = reasonReload
			}
			w, ok := captureInterruptedLocked(mt, mt.task.ActiveHarness, reason, turn, now)
			if !ok && turn && m.resumeAfterRestart {
				w, ok = InterruptedWork{At: now, Harness: mt.task.ActiveHarness, Reason: reason, Turn: true}, true
			}
			if ok {
				w.AutoResume = m.resumeAfterRestart
				notes = append(notes, m.recordInterruptedLocked(taskID, mt, w))
				if mt.liveAdapter != nil { // a process Close stops and waits for (not one still launching)
					recorded = append(recorded, taskID)
				}
			}
			mt.bgOwner = nil // recorded here; the pump's cleanup must not record it again
		}
		if mt.liveAdapter != nil {
			adapters = append(adapters, mt.liveAdapter)
			mt.liveAdapter = nil
		}
		if mt.launching || mt.launchCancel != nil {
			mt.clearLaunchLocked()
		}
	}
	m.closeSupervisionLocked()
	if m.journalOwner {
		// A clean shutdown: what it stopped is recorded above (queued first), so nothing is in
		// flight. Cleared now rather than after the adapters close, so a kill during that wait
		// can't make a quit look like a crash; shuttingDown stops later journal writes.
		m.enqueuePersist(func() { _ = m.store.SetSetting(inflightWorkSettingKey, "{}") })
	}
	for _, ev := range notes {
		evCopy := ev
		m.enqueuePersist(func() { _, _ = m.store.AppendEvent(evCopy) })
	}
	if m.statusPath != "" {
		m.lastStatusText = ""
		m.hasLastStatus = true
		_ = os.WriteFile(m.statusPath, []byte(""), 0o644)
	}
	m.mu.Unlock()

	// Close in parallel: each harness gets a moment to shut down cleanly after SIGTERM (see
	// adapter.stopProcess), and quitting shouldn't take that once per session.
	var closing sync.WaitGroup
	for _, ad := range adapters {
		closing.Add(1)
		go func(ad adapter.Adapter) {
			defer closing.Done()
			_ = ad.Close()
		}(ad)
	}
	closing.Wait()
	if len(recorded) > 0 {
		// Every harness process is gone now (stopProcess waits for the exit): stamp the
		// records so the next start resumes them without waiting out their last writes.
		settled := time.Now()
		m.mu.Lock()
		for _, id := range recorded {
			if w, ok := m.interrupted[id]; ok {
				w.Settled = settled
				m.interrupted[id] = w
			}
		}
		m.saveInterruptedWorkLocked()
		m.mu.Unlock()
	}
	// Let each pump flush its buffered reply text (and stopped-work notes) into the persist
	// queue before closing it; otherwise quitting mid-turn lost everything streamed since the
	// last tool call. Bounded so a wedged pump can't block quitting.
	m.waitForPumps(pumpDrainTimeout)
	m.closePersist()
	// Status writes go through the persist queue, so one queued before Close can land after
	// the empty write above. The queue is drained now: empty the status line for good.
	if m.statusPath != "" {
		_ = os.WriteFile(m.statusPath, []byte(""), 0o644)
	}
}

// pumpDrainTimeout bounds how long Close waits for event pumps to flush.
const pumpDrainTimeout = 3 * time.Second

func (m *Manager) waitForPumps(timeout time.Duration) {
	done := make(chan struct{})
	go func() {
		m.pumps.Wait()
		close(done)
	}()
	// First let pumps drain naturally (closed adapters close their channels, so buffered
	// events are still applied); then ask any stragglers to flush and stop.
	select {
	case <-done:
		return
	case <-time.After(pumpNaturalDrain):
	}
	m.stopPumpsOnce.Do(func() { close(m.stopPumps) })
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

// pumpNaturalDrain is how long Close lets pumps consume events still in flight before
// telling them to flush and stop (the reply text that matters is already buffered).
const pumpNaturalDrain = 300 * time.Millisecond

// watchExternalLoop polls dormant tasks' native transcript files every 1.5s via cheap os.Stat
// so sessions actively running in another agy/claude/codex window update live in dxh.
func (m *Manager) watchExternalLoop() {
	defer core.CrashOnPanic("manager.watchExternal")
	// Run the queue/cancel watchdog on an independent ticker so slow external transcript
	// hydration never delays self-healing escalation.
	go func() {
		defer core.CrashOnPanic("manager.reconcileQueues")
		wt := time.NewTicker(1500 * time.Millisecond)
		defer wt.Stop()
		for {
			select {
			case <-m.stopWatch:
				return
			case <-wt.C:
				m.reconcileQueuesOnce()
			}
		}
	}()

	ticker := time.NewTicker(1500 * time.Millisecond)
	defer ticker.Stop()

	// Run one initial poll shortly after startup so already-running external sessions show up fast.
	select {
	case <-time.After(300 * time.Millisecond):
		m.pollExternalOnce()
	case <-m.stopWatch:
		return
	}

	for {
		select {
		case <-m.stopWatch:
			return
		case <-ticker.C:
			m.pollExternalOnce()
		}
	}
}

// reconcileQueuesOnce is a self-healing watchdog across all harnesses (agy, claude, codex):
// 1. Clears stale dispatchingQueued flags if an adapter never emitted StateRunning.
// 2. Auto-escalates hung queue interrupts after autoEscalateAfter by force-restarting the subprocess.
// 3. Auto-escalates hung CancelTurn requests after autoEscalateAfter so tasks never stay wedged.
// 4. Auto-drains any queued prompt left stranded on an Idle task.
// 5. Retries and settles agent messages (tendDeliveries), and has supervised sessions checked
// (tendSupervision).
func (m *Manager) reconcileQueuesOnce() {
	m.tendDeliveries(time.Now())
	m.tendSupervision(time.Now())
	type dispatchWork struct {
		taskID string
		qp     queuedPrompt
		oldAd  adapter.Adapter
	}
	type cancelWork struct {
		taskID string
		oldAd  adapter.Adapter
	}

	var dispatches []dispatchWork
	var cancels []cancelWork
	now := time.Now()

	m.mu.Lock()
	if m.shuttingDown {
		m.mu.Unlock()
		return
	}
	autoEscalate := getAutoEscalateAfter()
	for taskID, mt := range m.tasks {
		// 1. Prevent a missing StateRunning from suppressing future Idle transitions forever.
		if mt.dispatchingQueued && !mt.dispatchingQueuedAt.IsZero() && now.Sub(mt.dispatchingQueuedAt) >= 15*time.Second {
			mt.dispatchingQueued = false
			mt.dispatchingQueuedAt = time.Time{}
		}

		// 2. Auto-escalate hung queue interrupt (user pressed Enter to send queued, subprocess ignored Cancel).
		if mt.interruptingForQueue && !mt.interruptRequestedAt.IsZero() && now.Sub(mt.interruptRequestedAt) >= autoEscalate {
			if mt.liveAdapter != nil && mt.queueReady() {
				oldAd := mt.liveAdapter
				qp, _ := mt.popQueued()
				m.detachForRedispatchLocked(mt)
				mt.dispatchingQueued = true
				mt.dispatchingQueuedAt = now
				m.writeStatusFileLocked()
				dispatches = append(dispatches, dispatchWork{taskID: taskID, qp: qp, oldAd: oldAd})
				continue
			}
			if mt.liveAdapter == nil && !mt.launching {
				mt.interruptingForQueue = false
				mt.interruptRequestedAt = time.Time{}
			}
		}

		// 3. Auto-escalate hung explicit CancelTurn (Ctrl+C / /cancel) after autoEscalateAfter.
		if !mt.cancelRequestedAt.IsZero() && mt.task.State == core.StateRunning && mt.liveAdapter != nil && !mt.interruptingForQueue && now.Sub(mt.cancelRequestedAt) >= autoEscalate {
			if len(mt.queuedPrompts) > 0 {
				mt.queuePaused = true // the user stopped this turn; don't auto-start the next prompt
			}
			oldAd := mt.liveAdapter
			m.settleTurnLocked(mt, stoppedCancelled)
			mt.liveAdapter = nil
			mt.clearPending()
			mt.externalActive = false
			mt.interruptingForQueue = false
			mt.interruptRequestedAt = time.Time{}
			mt.cancelRequestedAt = time.Time{}
			mt.dispatchingQueued = false
			mt.dispatchingQueuedAt = time.Time{}
			mt.runningSince = time.Time{}
			mt.task.State = core.StateIdle
			mt.task.AttentionNote = ""
			mt.task.UpdatedAt = now
			mt.lastActivity = "Idle (cancelled)"
			note := "Turn force-stopped after unresponsive cancel."
			mt.streamTextIdx = -1
			mt.streamThinkIdx = -1
			mt.appendTimelineLocked(TimelineItem{
				Kind:      "system",
				Harness:   mt.task.ActiveHarness,
				Text:      note,
				Timestamp: now,
			})
			ev := core.Event{
				TaskID:    taskID,
				RunID:     mt.task.ActiveRunID,
				Harness:   mt.task.ActiveHarness,
				Type:      core.EventSystemNote,
				Text:      note,
				Timestamp: now,
			}
			m.writeStatusFileLocked()
			tCopy := mt.task
			m.enqueuePersist(func() {
				m.saveLatestTask(tCopy)
				_, _ = m.store.AppendEvent(ev)
			})
			cancels = append(cancels, cancelWork{taskID: taskID, oldAd: oldAd})
			continue
		}

		// 4. Auto-drain any prompt stranded in queuedPrompts on an Idle task (unless paused after error/crash).
		if qp, ok := mt.claimIdlePrompt(now); ok {
			dispatches = append(dispatches, dispatchWork{taskID: taskID, qp: qp})
		}
	}
	m.mu.Unlock()

	for _, c := range cancels {
		go func(old adapter.Adapter) { _ = old.Close() }(c.oldAd)
		m.notify(c.taskID, "state")
	}
	for _, d := range dispatches {
		if d.oldAd != nil {
			go func(old adapter.Adapter) { _ = old.Close() }(d.oldAd)
		}
		go func(dw dispatchWork) {
			_ = m.sendPromptCoreWithDelivery(dw.taskID, dw.qp.text, dw.qp.attachments, true, dw.qp.shown, dw.qp.delivery)
		}(d)
	}
}

// followReplyLocked brings the task's model in line with the transcript's last reply, when
// that's a reply it hasn't weighed yet: a turn run elsewhere (another dxh window, a terminal)
// on a different model. The transcript also changes for bookkeeping, and only ever records the
// models of past replies, so a reply already seen never moves the model, and neither does any
// reply while a model picked here is still waiting to be launched. A harness that doesn't
// record effort (Claude) leaves the chosen effort alone. Reports whether the task changed.
func (mt *managedTask) followReplyLocked(h core.Harness, r discover.Reply) bool {
	if r.Model == "" {
		return false
	}
	seen := mt.lastReplyID
	mt.lastReplyID = r.ID
	if mt.task.ModelPending || r.ID == seen {
		return false
	}
	model, effort := discover.ProfileFor(h).NormalizeModelEffort(r.Model, r.Effort)
	switch {
	case model == "":
		return false
	case model != mt.task.Model:
		mt.task.Model, mt.task.Effort = model, effort
	case effort != "" && effort != mt.task.Effort:
		mt.task.Effort = effort
	default:
		return false
	}
	return true
}

func (m *Manager) pollExternalOnce() {
	type target struct {
		taskID        string
		harness       core.Harness
		nativeID      string
		cwd           string
		path          string
		lastMod       time.Time
		lastSize      int64
		wasActive     bool
		hadMessage    bool
		live          bool
		state         core.TaskState
		taskUpdated   time.Time
		lastLocalTurn time.Time
		lastAdapterEv time.Time
		subagents     []core.SubagentInfo
		bgTasks       []core.BgTaskInfo
		minTurns      int
		maxItems      int
	}

	m.mu.RLock()
	var targets []target
	for _, mt := range m.tasks {
		if mt.nativeID == "" || mt.launching {
			continue
		}
		// For live non-agy sessions that are actively streaming a local turn, skip disk polling.
		// Idle live non-agy sessions (or those already tracking an external turn) are still polled
		// so external edits from another terminal/IDE sync automatically and detach stale adapters.
		if mt.liveAdapter != nil && mt.task.ActiveHarness != core.HarnessAgy && mt.task.State != core.StateIdle && !mt.externalActive {
			continue
		}
		hasMsg := false
		for _, it := range mt.timeline {
			if it.Kind == "user" || it.Kind == "assistant" {
				hasMsg = true
				break
			}
		}
		var subsCopy []core.SubagentInfo
		if len(mt.subagents) > 0 {
			subsCopy = append([]core.SubagentInfo(nil), mt.subagents...)
		}
		var bgCopy []core.BgTaskInfo
		if len(mt.bgTasks) > 0 {
			bgCopy = append([]core.BgTaskInfo(nil), mt.bgTasks...)
		}
		minTurns, maxItems := mt.hydrateWindowLocked()
		targets = append(targets, target{
			taskID:        mt.task.ID,
			harness:       mt.task.ActiveHarness,
			nativeID:      mt.nativeID,
			cwd:           mt.task.Cwd,
			path:          mt.transcriptPath,
			lastMod:       mt.lastFileMod,
			lastSize:      mt.lastFileSize,
			wasActive:     mt.externalActive,
			hadMessage:    hasMsg,
			live:          mt.liveAdapter != nil,
			state:         mt.task.State,
			taskUpdated:   mt.task.UpdatedAt,
			lastLocalTurn: mt.lastLocalTurnAt,
			lastAdapterEv: mt.lastAdapterEventAt,
			subagents:     subsCopy,
			bgTasks:       bgCopy,
			minTurns:      minTurns,
			maxItems:      maxItems,
		})
	}
	m.mu.RUnlock()

	for _, tg := range targets {
		p := tg.path
		if p == "" {
			p = discover.LocateTranscript(tg.harness, tg.nativeID)
			if p == "" {
				continue
			}
			m.mu.Lock()
			if mt, ok := m.tasks[tg.taskID]; ok && mt.transcriptPath == "" {
				mt.transcriptPath = p
			}
			m.mu.Unlock()
		}

		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		fileChanged := !info.ModTime().Equal(tg.lastMod) || info.Size() != tg.lastSize

		// For live sessions:
		//  - agy: always refresh subagent and background task/timer states; if idle locally (or
		//    already tracking an autonomous wakeup) and the transcript changes outside a local turn,
		//    probe live activity AND re-hydrate so timer/subagent wakeups show working… and stream!
		//  - codex/claude: while idle, if an external process mutates the transcript on disk,
		//    re-hydrate, update activity, and detach the now-stale idle adapter so the next prompt
		//    resumes cleanly from the latest external state.
		if tg.live {
			var newSubs []core.SubagentInfo
			var newBg []core.BgTaskInfo
			subsDiff := false
			bgDiff := false
			if tg.harness == core.HarnessAgy {
				// Subagents are declared in the parent transcript, so a full re-parse is only
				// needed when it changed; otherwise just probe known children's status. (Gating
				// on "no subagents yet" re-parsed whole multi-MB transcripts every 1.5s.)
				if fileChanged {
					newSubs = discoverAgySubagents(p)
				} else {
					newSubs = discover.ProbeAgySubagents(tg.subagents)
				}
				if fileChanged || len(tg.bgTasks) > 0 || tg.state == core.StateRunning {
					newBg = discover.DiscoverAgyBgTasks(p)
				} else {
					newBg = tg.bgTasks
				}
				subsDiff = !subagentsEqual(tg.subagents, newSubs)
				bgDiff = !bgTasksEqual(tg.bgTasks, newBg)
			}

			canTrackAuto := (tg.state == core.StateIdle || tg.wasActive) && !tg.lastMod.IsZero() &&
				(tg.wasActive || tg.lastLocalTurn.IsZero() || time.Since(tg.lastLocalTurn) > 3*time.Second)
			if tg.harness != core.HarnessAgy && canTrackAuto && !tg.wasActive {
				// Our own claude/codex subprocess writes this transcript too (e.g. Claude's
				// self-started turn after a background task finishes). Only treat a change as
				// external when our adapter has been silent around the write and has no
				// background work in flight — otherwise we'd kill our own live turn.
				ownWrite := !tg.lastAdapterEv.IsZero() && info.ModTime().Sub(tg.lastAdapterEv) < 3*time.Second
				if ownWrite || hasBackgroundWork(tg.subagents, tg.bgTasks) {
					canTrackAuto = false
				}
			}
			autoWakeup := fileChanged && canTrackAuto
			probeAuto := (fileChanged || tg.wasActive) && canTrackAuto

			var autoActive bool
			var autoNote string
			if probeAuto {
				autoActive, autoNote = discover.ProbeTranscriptActivity(tg.harness, p)
			}
			var autoRes discover.HydrateResult
			if autoWakeup {
				ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
				autoRes = discover.HydrateHistoryTurns(ctx, discover.Session{
					Harness:    tg.harness,
					SessionID:  tg.nativeID,
					Cwd:        tg.cwd,
					Transcript: p,
				}, tg.minTurns, tg.maxItems)
				cancel()
			}
			autoHist := autoRes.Messages
			m.hydrateArtifactLinksForSession(tg.taskID, tg.cwd, tg.nativeID, autoHist)
			var autoReply discover.Reply
			if autoWakeup && tg.harness != core.HarnessAgy {
				autoReply = discover.ProbeLastReply(tg.harness, p)
			}

			if subsDiff || bgDiff || fileChanged || len(autoHist) > 0 || probeAuto {
				notified := subsDiff || bgDiff
				var staleAdapter adapter.Adapter
				var autoEvents []core.Event
				var autoReplaced bool
				var autoDropCarried bool
				var autoRunID string
				var autoTaskToSave *core.Task
				m.mu.Lock()
				if mt, ok := m.tasks[tg.taskID]; ok && mt.nativeID == tg.nativeID {
					mt.lastFileMod = info.ModTime()
					mt.lastFileSize = info.Size()
					if subsDiff {
						mt.subagents = newSubs
					}
					if bgDiff {
						mt.bgTasks = newBg
					}
					stillEligible := (mt.task.State == core.StateIdle || mt.externalActive) && mt.lastLocalTurnAt.Equal(tg.lastLocalTurn) &&
						mt.lastAdapterEventAt.Equal(tg.lastAdapterEv)
					if stillEligible {
						if sig := historySignature(autoHist); len(autoHist) > 0 && !mt.hydrationUnchanged(sig) {
							autoDropCarried = mt.resetThreadLocked()
							mt.hydrateTurns = max(mt.hydrateTurns, tg.minTurns)
							mt.hydrateMaxItems = max(mt.hydrateMaxItems, tg.maxItems)
							mt.transcriptHasMore = autoRes.HasMore
							msgTime := latestHistoryTime(autoHist)
							if msgTime.IsZero() {
								msgTime = info.ModTime()
							}
							autoRunID = mt.task.ActiveRunID
							autoEvents = applyHydratedItems(mt, tg.taskID, mt.task.ActiveRunID, tg.harness, autoHist, msgTime)
							mt.markHydrated(sig)
							autoReplaced = true
							mt.task.UpdatedAt = msgTime
							tCopy := mt.task
							autoTaskToSave = &tCopy
							notified = true
						}
						if probeAuto {
							if autoActive {
								if mt.task.State != core.StateRunning || mt.lastActivity != autoNote || !mt.externalActive {
									mt.task.State = core.StateRunning
									mt.lastActivity = autoNote
									mt.externalActive = true
									if mt.runningSince.IsZero() {
										mt.runningSince = time.Now()
									}
									m.writeStatusFileLocked()
									notified = true
								}
							} else if mt.externalActive {
								mt.externalActive = false
								if mt.task.State == core.StateRunning {
									mt.task.State = core.StateIdle
									mt.lastActivity = "Idle"
									if n, _ := discover.FormatSubagentsOneLine(mt.subagents); n == 0 && len(mt.bgTasks) == 0 {
										mt.runningSince = time.Time{}
									}
									m.writeStatusFileLocked()
									notified = true
								}
							}
						}
						if mt.task.State == core.StateIdle {
							if n, _ := discover.FormatSubagentsOneLine(mt.subagents); n > 0 || len(mt.bgTasks) > 0 {
								if mt.runningSince.IsZero() {
									mt.runningSince = time.Now()
								}
							} else {
								mt.runningSince = time.Time{}
							}
						}
						// If a non-agy transcript (Codex/Claude) was mutated externally while we held
						// an idle adapter, detach that stale adapter so the next turn resumes cleanly
						// (and, if that turn ran on another model, on that model).
						if autoWakeup && tg.harness != core.HarnessAgy && mt.liveAdapter != nil {
							if mt.followReplyLocked(tg.harness, autoReply) {
								tCopy := mt.task
								autoTaskToSave = &tCopy
							}
							staleAdapter = mt.liveAdapter
							mt.liveAdapter = nil
							notified = true
						}
					}
				}
				// Queued before releasing m.mu: a prompt sent right after must land after this
				// rewrite, or the rewrite would wipe it.
				if autoReplaced || autoTaskToSave != nil {
					tid := tg.taskID
					evs := autoEvents
					replace := autoReplaced
					clearCarried := autoDropCarried
					tCopy := autoTaskToSave
					m.enqueuePersist(func() {
						if clearCarried {
							_ = m.store.ReplaceThreadEvents(tid, carriedRunID, nil)
						}
						if replace {
							_ = m.store.ReplaceThreadEvents(tid, autoRunID, evs)
						}
						if tCopy != nil {
							m.saveLatestTask(*tCopy)
						}
					})
				}
				m.mu.Unlock()
				if staleAdapter != nil {
					go func(a adapter.Adapter) { _ = a.Close() }(staleAdapter)
				}
				// A prompt can arrive before the poll that sees a new subagent, background task, or autonomous wakeup.
				if hasBackgroundWork(newSubs, newBg) || autoActive {
					m.mu.Lock()
					if mt := m.tasks[tg.taskID]; mt != nil && len(mt.queuedPrompts) > 0 && canSteerForBackgroundWorkLocked(mt) {
						_ = m.sendQueuedNowLocked(mt)
					} else {
						m.mu.Unlock()
					}
				}
				if notified {
					m.notify(tg.taskID, "event")
				}
			}
			continue
		}

		// For agy sessions, always refresh subagents and background tasks even while parent transcript is idle!
		var newSubs []core.SubagentInfo
		var newBg []core.BgTaskInfo
		subsPolled := false
		bgPolled := false
		if tg.harness == core.HarnessAgy {
			if fileChanged {
				newSubs = discoverAgySubagents(p)
				subsPolled = true
			} else if len(tg.subagents) > 0 {
				newSubs = discover.ProbeAgySubagents(tg.subagents)
				subsPolled = true
			}
			if fileChanged || len(tg.bgTasks) > 0 {
				newBg = discover.DiscoverAgyBgTasks(p)
				bgPolled = true
			}
		}
		subsChanged := subsPolled && !subagentsEqual(tg.subagents, newSubs)
		bgChanged := bgPolled && !bgTasksEqual(tg.bgTasks, newBg)

		// Always probe activity if file changed OR if it was previously marked externally active
		// (so it transitions back to idle once the turn completes or goes quiet).
		if !fileChanged && !tg.wasActive {
			if subsChanged || bgChanged {
				m.mu.Lock()
				if mt, ok := m.tasks[tg.taskID]; ok && mt.liveAdapter == nil {
					if subsChanged {
						mt.subagents = newSubs
					}
					if bgChanged {
						mt.bgTasks = newBg
					}
				}
				m.mu.Unlock()
				m.notify(tg.taskID, "event")
			}
			continue
		}

		active, activityNote := discover.ProbeTranscriptActivity(tg.harness, p)

		// If the transcript actually changed (including when a timer/external turn finished while
		// dxh was restarting so info.ModTime() is newer than the task's stored UpdatedAt),
		// re-hydrate timeline so the user never misses autonomous or external progress!
		var newRes discover.HydrateResult
		newerSinceRestart := tg.lastMod.IsZero() && !tg.taskUpdated.IsZero() && info.ModTime().After(tg.taskUpdated.Add(2*time.Second))
		if fileChanged && (!tg.lastMod.IsZero() || !tg.hadMessage || active || newerSinceRestart) {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			newRes = discover.HydrateHistoryTurns(ctx, discover.Session{
				Harness:    tg.harness,
				SessionID:  tg.nativeID,
				Cwd:        tg.cwd,
				Transcript: p,
			}, tg.minTurns, tg.maxItems)
			cancel()
		}
		newHist := newRes.Messages
		m.hydrateArtifactLinksForSession(tg.taskID, tg.cwd, tg.nativeID, newHist)

		var reply discover.Reply
		if fileChanged {
			reply = discover.ProbeLastReply(tg.harness, p)
		}

		var pendingQueued *queuedPrompt
		var extEvents []core.Event
		var extTaskToSave *core.Task
		m.mu.Lock()
		mt, ok := m.tasks[tg.taskID]
		if !ok || mt.liveAdapter != nil || mt.launching || mt.nativeID != tg.nativeID {
			m.mu.Unlock()
			continue
		}
		mt.lastFileMod = info.ModTime()
		mt.lastFileSize = info.Size()

		changedUI := false
		if mt.followReplyLocked(tg.harness, reply) {
			tCopy := mt.task
			extTaskToSave = &tCopy
			changedUI = true
		}
		if subsPolled && !subagentsEqual(mt.subagents, newSubs) {
			mt.subagents = newSubs
			changedUI = true
		}
		if bgPolled && !bgTasksEqual(mt.bgTasks, newBg) {
			mt.bgTasks = newBg
			changedUI = true
		}
		var extReplaced bool
		var extDropCarried bool
		if sig := historySignature(newHist); len(newHist) > 0 && !mt.hydrationUnchanged(sig) {
			extDropCarried = mt.resetThreadLocked()
			mt.hydrateTurns = max(mt.hydrateTurns, tg.minTurns)
			mt.hydrateMaxItems = max(mt.hydrateMaxItems, tg.maxItems)
			mt.transcriptHasMore = newRes.HasMore
			msgTime := latestHistoryTime(newHist)
			if msgTime.IsZero() {
				msgTime = info.ModTime()
			}
			extEvents = applyHydratedItems(mt, tg.taskID, mt.task.ActiveRunID, tg.harness, newHist, msgTime)
			mt.markHydrated(sig)
			extReplaced = true
			mt.task.UpdatedAt = msgTime
			changedUI = true
		}

		if active {
			if mt.task.State != core.StateRunning || mt.lastActivity != activityNote {
				mt.task.State = core.StateRunning
				mt.lastActivity = activityNote
				mt.externalActive = true
				if mt.runningSince.IsZero() {
					mt.runningSince = inferExternalRunningSince(newHist, time.Now())
				}
				m.writeStatusFileLocked()
				changedUI = true
			}
		} else if mt.externalActive {
			mt.externalActive = false
			if mt.task.State == core.StateRunning {
				mt.task.State = core.StateIdle
				mt.lastActivity = "Idle"
				if n, _ := discover.FormatSubagentsOneLine(mt.subagents); n == 0 && len(mt.bgTasks) == 0 {
					mt.runningSince = time.Time{}
				}
				m.writeStatusFileLocked()
				changedUI = true
			}
			// No live adapter here (the session ran in the native CLI), so only a pause holds
			// the queue back; launching/dispatching/pending-input can't apply.
			if q, ok := mt.popQueuedIf(!mt.queuePaused); ok {
				pendingQueued = &q
				changedUI = true
			}
		} else if mt.task.State == core.StateIdle {
			if n, _ := discover.FormatSubagentsOneLine(mt.subagents); n > 0 || len(mt.bgTasks) > 0 {
				if mt.runningSince.IsZero() {
					mt.runningSince = time.Now()
				}
			} else {
				mt.runningSince = time.Time{}
			}
		}
		// Queued before releasing m.mu: a prompt sent right after must land after this
		// rewrite, or the rewrite would wipe it.
		if extReplaced || extTaskToSave != nil {
			tid, run := tg.taskID, mt.task.ActiveRunID
			evs := extEvents
			replace := extReplaced
			clearCarried := extDropCarried
			tCopy := extTaskToSave
			m.enqueuePersist(func() {
				if clearCarried {
					_ = m.store.ReplaceThreadEvents(tid, carriedRunID, nil)
				}
				if replace {
					_ = m.store.ReplaceThreadEvents(tid, run, evs)
				}
				if tCopy != nil {
					m.saveLatestTask(*tCopy)
				}
			})
		}
		m.mu.Unlock()

		if changedUI {
			m.notify(tg.taskID, "event")
		}
		if pendingQueued != nil {
			go func(tid string, qp queuedPrompt) {
				_ = m.sendPromptCoreWithDelivery(tid, qp.text, qp.attachments, true, qp.shown, qp.delivery)
			}(tg.taskID, *pendingQueued)
		}
	}
}

func inferExternalRunningSince(hist []discover.HistoryMessage, fallback time.Time) time.Time {
	// If the latest user message in history is recent (and after any final assistant reply),
	// start elapsed time from that user prompt rather than the moment polling noticed it.
	for i := len(hist) - 1; i >= 0; i-- {
		if hist[i].Role == "user" && !hist[i].Timestamp.IsZero() {
			if age := fallback.Sub(hist[i].Timestamp); age >= 0 && age < 6*time.Hour {
				return hist[i].Timestamp
			}
			break
		}
		if hist[i].Role == "assistant" {
			break
		}
	}
	return fallback
}

func latestHistoryTime(hist []discover.HistoryMessage) time.Time {
	var latest time.Time
	for _, h := range hist {
		if (h.Role == "user" || h.Role == "assistant") && h.Timestamp.After(latest) {
			latest = h.Timestamp
		}
	}
	if latest.IsZero() {
		for _, h := range hist {
			if h.Timestamp.After(latest) {
				latest = h.Timestamp
			}
		}
	}
	return latest
}

func latestTimelineMessageTime(items []TimelineItem) time.Time {
	var latest time.Time
	for _, it := range items {
		if (it.Kind == "user" || it.Kind == "assistant") && it.Timestamp.After(latest) {
			latest = it.Timestamp
		}
	}
	return latest
}

func bgTasksEqual(a, b []core.BgTaskInfo) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Command != b[i].Command {
			return false
		}
	}
	return true
}

func subagentsEqual(a, b []core.SubagentInfo) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Role != b[i].Role || a[i].Status != b[i].Status || a[i].Activity != b[i].Activity {
			return false
		}
	}
	return true
}

// handoffSnapshot builds a task's handoff text from a copy of its state, without holding
// m.mu while buildHandoffPrompt shells out to git.

func (m *Manager) handoffTextSnapshot(taskID string) string {
	m.mu.RLock()
	mt, ok := m.tasks[taskID]
	if !ok {
		m.mu.RUnlock()
		return ""
	}
	name, from, cwd := mt.task.Name, mt.task.ActiveHarness, mt.task.Cwd
	timeline := append([]TimelineItem(nil), mt.timeline...)
	steps := append([]core.StepItem(nil), mt.steps...)
	trPath := mt.transcriptPath
	nativeID := mt.nativeID
	m.mu.RUnlock()
	if trPath == "" && nativeID != "" {
		trPath = discover.LocateTranscript(from, nativeID)
	}
	return buildHandoffTextWithMeta(name, from, cwd, timeline, handoffMeta{
		steps:          steps,
		transcriptPath: trPath,
	})
}

func (m *Manager) appendHandoffGitStatusAsync(taskID, runID, cwd string) {
	defer core.RecoverPanic("manager.appendHandoffGitStatusAsync")
	gitBlock := buildHandoffGitStatus(cwd)
	if gitBlock == "" {
		return
	}
	changed := false
	defer func() { // after the unlock below
		if changed {
			m.notify(taskID, "event")
		}
	}()
	m.mu.Lock()
	defer m.mu.Unlock() // a recovered panic must not leave m.mu held
	mt, ok := m.tasks[taskID]
	if !ok || mt.task.ActiveRunID != runID || mt.pendingHandoff == "" {
		return
	}
	changed = true
	mt.pendingHandoff += gitBlock
	mt.task.PendingHandoff = mt.pendingHandoff
	t := mt.task
	m.enqueuePersist(func() {
		m.saveLatestTask(t)
	})
}

// handoffGitTimeout bounds the best-effort `git status` in a handoff (huge repos, hung NFS).
const handoffGitTimeout = 1500 * time.Millisecond

func buildHandoffGitStatus(cwd string) string {
	if strings.TrimSpace(cwd) == "" {
		return ""
	}
	gitCtx, gitCancel := context.WithTimeout(context.Background(), handoffGitTimeout)
	defer gitCancel()
	gitCmd := exec.CommandContext(gitCtx, "git", "--no-optional-locks", "-C", cwd, "status", "--short")
	gitCmd.WaitDelay = 300 * time.Millisecond // don't wait on pipes held by a killed git's children
	if out, err := gitCmd.Output(); err == nil {
		s := strings.TrimSpace(string(out))
		if s != "" {
			if len(s) > 800 {
				s = s[:800] + "\n..."
			}
			return "\n## Working tree (git status --short)\n" + s + "\n"
		}
	}
	return ""
}

func buildHandoffPrompt(taskName string, from core.Harness, cwd string, timeline []TimelineItem) string {
	return buildHandoffText(taskName, from, cwd, timeline) + buildHandoffGitStatus(cwd)
}

func buildClaudeBgConflictRequest(bgID string) *core.InputRequest {
	opts := []core.InputOption{
		{
			ID:          "stop_and_retry",
			Label:       fmt.Sprintf("Take over here (claude stop %s & retry)", bgID),
			Description: "stops background daemon wrapper; conversation history is preserved",
			Kind:        "choice",
		},
		{
			ID:          "fork_and_retry",
			Label:       "Fork a copy (--fork-session & retry)",
			Description: "leaves background agent running untouched and branches here",
			Kind:        "choice",
		},
		{
			ID:          "cancel",
			Label:       "Cancel",
			Description: "leave background session running (Ctrl+O / claude attach to view)",
			Kind:        "choice",
		},
	}
	qText := fmt.Sprintf("Session %s is running in Claude's background daemon. How should dxh proceed?", bgID)
	return &core.InputRequest{
		ID:      "claude-bg-" + bgID,
		Kind:    core.InputKindQuestion,
		Title:   "Background Claude session conflict",
		Details: qText,
		Options: opts,
		Questions: []core.InputQuestion{{
			ID:        "bg_conflict",
			Header:    "Background Claude session",
			Question:  qText,
			Options:   opts,
			AllowText: false,
		}},
		AllowTxt: false,
	}
}

func resolveBgConflictChoice(decision core.InputDecision) string {
	if decision.Action == "cancel" || decision.Action == "deny" {
		return "cancel"
	}
	candidates := []string{decision.OptionID, decision.Text}
	if decision.Answers != nil {
		for _, v := range decision.Answers {
			candidates = append(candidates, v)
		}
	}
	for _, c := range candidates {
		low := strings.ToLower(strings.TrimSpace(c))
		switch {
		case low == "stop_and_retry" || strings.Contains(low, "take over") || strings.Contains(low, "claude stop"):
			return "stop_and_retry"
		case low == "fork_and_retry" || strings.Contains(low, "fork"):
			return "fork_and_retry"
		case low == "cancel":
			return "cancel"
		}
	}
	return "cancel"
}

// isAlwaysPromptRequest identifies interactive approval gates (like Claude's ExitPlanMode)
// that must always pause for explicit user confirmation even in auto mode with guard off.
// autoApprovableLocked reports whether auto mode may approve req without asking: a plain
// permission (not a question, not a plan approval) that the side-effect guard doesn't hold.
func (m *Manager) autoApprovableLocked(mt *managedTask, req *core.InputRequest) bool {
	if req == nil || req.Kind != core.InputKindPermission || mt.task.PermissionMode == core.PermAsk {
		return false
	}
	// The built-in DXH Work agent only emits InputRequest for explicit admin-configured
	// confirmations (confirm_subcommands / HTTP confirm) or PermAsk — never silently auto-approve.
	if mt.task.ActiveHarness == core.HarnessWork {
		return false
	}
	if isAlwaysPromptRequest(req) {
		return false
	}
	if m.providerPermissionsLocked(mt.task.ActiveHarness).SideEffectGuard && isSideEffectRequest(req) {
		return false
	}
	return true
}

func isAlwaysPromptRequest(req *core.InputRequest) bool {
	if req == nil {
		return false
	}
	hay := strings.ToLower(req.Title + " " + req.Details)
	return strings.Contains(hay, "exitplanmode") || strings.Contains(hay, "approve plan")
}

// isExternallyActive checks whether a native session's transcript file was modified
// in the last few seconds while dxh does not own a live adapter for it.
func isExternallyActive(h core.Harness, nativeID string) bool {
	mod, ok := transcriptModTime(h, nativeID)
	return ok && time.Since(mod) < externalActiveWindow(h)
}

// externalActiveWindow is how recently a transcript must have been written for its session
// to count as driven by another process.
func externalActiveWindow(h core.Harness) time.Duration {
	if h == core.HarnessAgy {
		return 6 * time.Second
	}
	return 10 * time.Second
}

// transcriptModTime is when a session's native transcript was last written (ok=false if it
// can't be found, or for Codex, whose shared app-server serializes concurrent turns).
func transcriptModTime(h core.Harness, nativeID string) (time.Time, bool) {
	if nativeID == "" {
		return time.Time{}, false
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return time.Time{}, false
	}
	var candidates []string
	switch h {
	case core.HarnessClaude:
		matches, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", nativeID+".jsonl"))
		candidates = matches
	case core.HarnessAgy:
		candidates = []string{
			filepath.Join(home, ".gemini", "antigravity-cli", "brain", nativeID, ".system_generated", "logs", "transcript.jsonl"),
			filepath.Join(home, ".gemini", "antigravity", "brain", nativeID, ".system_generated", "logs", "transcript.jsonl"),
		}
	default:
		// Codex shares the app-server daemon via proxy so concurrent turns are serialized.
		return time.Time{}, false
	}
	var latest time.Time
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && info.ModTime().After(latest) {
			latest = info.ModTime()
		}
	}
	return latest, !latest.IsZero()
}

func newID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s_%x", prefix, b)
}

// adapterErrorText turns a harness start error into something the user can act on. A missing
// CLI says so and names the installed harnesses to switch to; anything else is shown as is.
func adapterErrorText(h core.Harness, err error) string {
	if !errors.Is(err, adapter.ErrHarnessNotInstalled) {
		return err.Error()
	}
	var others []string
	for _, o := range discover.InstalledHarnesses([]core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude}) {
		if o != h {
			others = append(others, "/fork "+string(o)+" --shared")
		}
	}
	msg := fmt.Sprintf("%s isn't installed on this machine (no `%s` command found), so this message wasn't sent.", h, h)
	if len(others) > 0 {
		return msg + " Continue this session with " + strings.Join(others, " or ") + ", or install " + string(h) + " and send it again."
	}
	return msg + " Install " + string(h) + " (or codex / claude) and send it again."
}
