package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
	"github.com/dexianta/dxh/internal/pixel"
	"github.com/dexianta/dxh/internal/remote"
)

type viewMode int

const (
	modeCatalog viewMode = iota
	modeChat
	modeHelp
	modeNewTask
	modeRename
	modeSelectModel
	modeConfirmKill
	modeConfirmFork
	modeParked
	modeFind
	modeUsage
	modePermissions
	modeDiff
	modeSkills
	modeTheme
	modeSpinner
	modeDockInspect
	modeRemote
	modeRemoteServer
	modeCatalogAssistant
	modeConnectionPicker
	modeHQHistory
	modeCronForm
	modeSupervise
)

var (
	spinnerFrames     = []string{"⠋", "⠙", "⠸", "⢰", "⣠", "⣄", "⡆", "⠇"} // clockwise 2x4 braille dot-matrix perimeter (avoids "·" separator)
	allHarnesses      = []core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude}
	catalogGroupOrder = []string{"inbox", "folder", "provider"}
)

type managerUpdateMsg manager.Update
type tickMsg time.Time
type nativeExitMsg struct{ err error }
type discoverDoneMsg struct {
	hostSeq int
	res     discover.Result
}
type providerDiscoverMsg struct {
	hostSeq  int
	harness  core.Harness
	sessions []discover.Session
	err      error
	deep     bool // from a search (all-sessions) scan
}
type providerModelsMsg struct {
	hostSeq int
	models  discover.ProviderModels
}
type importDoneMsg struct {
	hostSeq    int
	task       core.Task
	openRename bool
	err        error
}
type historySyncMsg struct {
	hostSeq int
	taskID  string
	count   int
	manual  bool
	err     error
}
type olderHistoryLoadedMsg struct {
	hostSeq int
	taskID  string
	added   int
	hasMore bool
	err     error
}
type catalogDiskRefreshMsg struct {
	hostSeq  int
	gen      int
	sessions []discover.Session
	changed  bool
}
type clipboardPasteMsg struct {
	taskID string
	// peerSeq is the hostSwitchSeq the paste was started for.
	peerSeq int
	att     *core.Attachment
	text    string
	err     error
}
type agentMessageSentMsg struct {
	hostSeq       int
	host          backend.PeerRef
	taskID        string
	targetName    string
	targetHarness core.Harness
	restoreText   string
	err           error
}

// catalogEntry unifies local dxh tasks and discovered native sessions into one seamless catalog row.
type catalogEntry struct {
	// Always set
	SessionKey   string
	Harness      core.Harness
	Title        string
	Cwd          string
	Project      string         // on another host: the project folder Cwd is a worktree of, if any
	Status       core.TaskState // needs_input | running | error | idle
	Activity     string
	Summary      string
	Model        string
	Effort       string
	UpdatedAt    time.Time
	RunningSince time.Time
	Host         backend.PeerRef
	RemoteTaskID string
	HostOffline  bool

	// Inbox classification & live context
	Pinned           bool
	Unread           bool
	NeedsReply       bool
	Failed           bool // turn errored and the user hasn't looked since
	Stopped          bool // a quit/crash stopped its work (turn, agents, shells); /reload picks it up
	Working          bool
	YourTurn         bool // blocked on the user: approval, question or unseen error (never just pinned/unread)
	RunningSubagents int
	Subagents        []core.SubagentInfo
	Steps            []core.StepItem
	LastUser         string
	LastAssistant    string
	PromptPreview    string

	// Set when backed by a dxh Task
	TaskID         string
	PermissionMode core.PermissionMode
	ForkedFrom     *core.ForkedFrom

	// Set for a sub-agent: a dxh task another live session started (its ParentTaskID). It
	// lives in its parent's folder tab, in the SUB-AGENTS section, labelled "for <parent>".
	SupervisedBy  core.Harness // the agent checking this session's turns ("" = none)
	Supervised    bool         // it is doing so now, or about to
	ParentTaskID  string
	ParentName    string // the session that started it
	ParentRootCwd string // its top-level ancestor's folder, which decides its folder tab

	// Set when backed by (or linked to) a native harness session
	NativeID    string
	NativeTitle string
	Discovered  *discover.Session

	// Set when backed by a /park self-contained Markdown brief
	Parked *core.ParkedItem

	// Non-zero for the interactive "Load N older sessions (>3d)" / "Hide older" toggle row at the bottom of Catalog.
	// Positive = count of hidden >3d sessions; -1 = currently showing older sessions (Enter hides them).
	LoadMoreOlder int

	// Non-zero for the "N more sub-agents" / "Show fewer" toggle row closing the SUB-AGENTS
	// section. Positive = count of hidden sub-agents; -1 = showing them all (Enter collapses).
	SubagentsMore int
}

// isToggleRow reports whether e is one of the Catalog's expand/collapse rows rather than a session.
func (e catalogEntry) isToggleRow() bool {
	return e.LoadMoreOlder != 0 || e.SubagentsMore != 0
}

type notesFloatHitRow struct {
	yStart    int
	yEnd      int
	parkedID  string
	idx       int
	delY      int
	delXStart int
	delXEnd   int
}

type catalogGroup struct {
	Label   string
	Kind    string // "your_turn" | "unread" | "working" | "recent" | "folder" | "provider"
	Pinned  bool   // true for YOUR TURN / WORKING pinned at top
	Entries []catalogEntry
	Total   int // the header's count when Entries is capped (SUB-AGENTS); 0 means len(Entries)
}

type questionOptHit struct {
	idx    int
	yStart int
	yEnd   int
}

// Model is the root Bubble Tea model for dxh.
type Model struct {
	artifacts        *artifactPanel
	quickSwitch      quickSwitchState
	catalogAssistant catalogAssistantState
	catalogAsk       catalogAssistantState
	catalogTopics    catalogAssistantState
	topicsSeen       topicsSeenState
	catalogAsking    bool
	catalogJump      catalogSourceJump
	catalogDraft     string      // a follow-up the brief drafted, for the session it's opening
	briefOpen        bool        // the brief pane is open under the session list
	briefFocus       bool        // …and has the keys
	briefDrawn       bool        // the last Catalog frame drew it
	briefRoom        bool        // the last Catalog frame had room for it
	briefTop         int         // its first screen row…
	briefEnd         int         // …last row…
	briefRight       int         // …and last column, for the mouse
	briefSrcRows     map[int]int // its line → the source drawn there
	connectionPicker connectionPickerState
	mgr              backend.Backend // the active host backend (localMgr locally, or attached remote host)
	localMgr         backend.Backend // always this computer's server (window prefs, peers, phone link)

	width  int
	height int

	mode                viewMode
	prevMode            viewMode // restored when closing ? shortcuts overlay
	activeTaskID        string
	reportedOpenTask    string // activeTaskID last reported to the manager (SetOpenTask)
	scrollFromBottom    int
	scrollAnchorTaskID  string
	scrollAnchorWidth   int
	scrollAnchorTotal   int
	scrollAnchorHash    uint64
	scrollUnreadLines   int
	scrollHasNewContent bool
	sessionScrolls      map[string]scrollState
	showSidebar         bool
	notesFloatRows      []notesFloatHitRow // maps Y screen row -> parkedID for mouse clicks

	hqCleared                       map[string]time.Time
	hqSearch                        hqSearch
	hqSelectionKey                  string
	hqShowTabs                      bool
	hqOtherTopicsExpanded           bool
	hqSideFocused                   bool // true when keyboard focus is on the floating box
	hqSideTab                       hqSideTab
	hqTabY                          int
	hqTabStart, hqTabEnd            [hqTabCount]int
	hqNotesCursor, hqNotesScroll    int
	cronCursor, cronScroll          int    // rows of the Cron tab
	cronSelectionKey                string // the selected one; it wins over cronCursor
	cronOthersOpen                  bool   // other projects' jobs are listed too
	cronDeleteID                    string // the job a second d deletes
	cronForm                        cronForm
	hqSideCursor                    int        // cursor index in the HQ side nodes
	hqSideScroll                    int        // scroll offset in the HQ side list
	hqSideX                         int        // left X of the floating Topics & Agents box
	hqSideEndX                      int        // right X (inclusive); < hqSideX when hidden
	hqSideTopY                      int        // top Y row of the floating box
	hqSideEndY                      int        // bottom Y row (inclusive)
	hqDetailRect                    warpRect   // bounds of the left-adjacent detail card
	hqSideRows                      []hqHitRow // mouse hitboxes for HQ side nodes
	hqHoverKey                      string     // right-pane row key currently under the mouse pointer
	hqBadgeX                        int        // top-divider hitbox for opening the floating box
	hqBadgeEndX                     int
	chatBackLinkX, chatBackLinkEndX int
	hqBadgeY                        int

	tipIdx           int // active random tip shown below the top-right floating window
	tipTicks         int // tick counter for gentle automatic tip rotation
	tipX             int // left X column of floating tip card
	tipEndX          int // right X column (inclusive); < tipX when hidden
	tipTopY          int // top Y row of floating tip card
	tipEndY          int // bottom Y row (inclusive); < tipTopY when hidden
	chatComposerTopY int // Y row of composerTopRule from latest renderChatMainPane
	voice            *voiceSession
	voiceSeq         uint64
	voiceHooks       *voiceDriver // test hook; nil uses real voice.StartRecorder / voice.TranscribePCM
	chatProseEndY    int          // bottom Y row of visibleProse from latest renderChatMainPane
	hideStickyPrompt bool         // user omitted sticky question header via [✕] or /sticky off
	stickyPromptY    int          // screen Y row of sticky question header (-1 when hidden)
	// Where the visible replies' copy icons are on screen.
	replyCopyHits        []replyCopyHit
	sideOpenHits         []sideOpenHit
	stickyPromptStartX   int
	stickyPromptEndX     int
	stickyPromptHideX    int
	stickyPromptHideEndX int
	stickyPromptTargetLn int
	stickyPromptTotalLn  int
	stickyPromptViewH    int

	// The last frame's timeline, for selecting with the mouse: its lines and how each copies,
	// the first line shown, how many rows show, and whether the pinned prompt covers two.
	chatViewLines  []string
	chatViewSels   []selLine
	chatViewTop    int
	chatViewRows   int
	chatViewSticky bool
	chatViewShift  int // rows the frame trimmed off its top to fit the window
	// A drag over the timeline, and whether a press that didn't drag is being replayed.
	chatSel      chatSelection
	selReplaying bool

	historyLoading                 bool
	olderHistoryLoading            bool
	olderHistoryTaskID             string
	olderHistoryBannerY            int       // screen Y row of "↑ Older history available" banner (-1 when hidden)
	olderHistoryBlockedUntil       time.Time // brief backoff when LoadOlderHistory returns ErrTurnRunning
	suppressNextScrollAnchorTaskID string    // skip bottom-append scroll shift once after prepending older history
	showThinking                   bool
	expandTools                    bool
	spinnerIdx                     int
	focused                        bool
	cursorBlinkTick                int
	hoverPointer                   bool   // true while terminal pointer shape is set to "pointer"
	hoverLinkURL                   string // OSC 8 link URL currently under the mouse pointer
	hoverLinkX                     int
	hoverLinkY                     int
	toast                          string
	toastUntil                     time.Time
	toastErr                       bool // current toast is a failure (error style, longer)
	tipsOff                        bool // /tips off (persisted setting "tips")
	pixelArtOff                    bool // /pixel off (persisted setting "pixel_art")
	pixelMono                      bool // /pixel mono (persisted setting "pixel_color"); default full colour
	pixelTriviaOff                 bool // /pixel trivia hides the notes on what the scene shows (setting "pixel_trivia")
	pixelNoteX                     int  // where the scene's note was drawn last frame (column, first and last rows; -1 none)
	pixelNoteTopY                  int
	pixelNoteEndY                  int
	pixelScene                     pixel.Scene     // ambient pixel scene (warp|europa|blackhole|…; see pixel.Scenes)
	pix                            pixel.Motion    // the scene clock: distance typed, throttle, idle drift, Enter event, sky memory
	pixelKeyTimes                  []time.Time     // recent composer keystrokes (wpm readout)
	pixelFrameOn                   bool            // the smooth frame loop is drawing the scene
	pixelFrameAt                   time.Time       // when the frame loop last moved the scene
	pixelHovered                   bool            // pointer is over the pixel HUD (hints at click)
	pixelPreviewing                bool            // transient: rendering a live preview while picking /pixel options
	warpCache                      warpRenderCache // last ambient scene frame (reused until something moves)
	pixelStripX                    int             // left X column of the clickable pixel HUD
	pixelStripEndX                 int             // right X column (inclusive); < pixelStripX when hidden
	pixelStripTopY                 int             // top Y row of the clickable pixel HUD
	pixelStripEndY                 int             // bottom Y row (inclusive); < pixelStripTopY when hidden
	helpView                       helpSheetView
	helpBodyRows                   int // body rows the help sheet showed last frame (PgUp/PgDn step)
	// inlinePanelMaxRows, when > 0, caps inline panels rendered below the Chat composer.
	inlinePanelMaxRows int
	helpScroll         int
	toastLog           []toastEntry // recent toasts, newest last (/log)

	// Cached per-provider model & reasoning effort catalogs
	providerModels map[core.Harness]discover.ProviderModels
	// modelsFetchedAt / modelsFetching throttle model-list refetches (refreshModelsCmd).
	modelsFetchedAt map[core.Harness]time.Time
	modelsFetching  map[core.Harness]bool

	// Unified Catalog state (default landing screen)
	catalogLoading       bool
	lastCatalogScan      time.Time
	catalogPollTicks     int
	catalogPollBusy      bool
	catalogScanGen       int
	loadingProvs         map[core.Harness]bool
	provSessions         map[core.Harness][]discover.Session
	catalogImporting     bool
	discoverRes          discover.Result
	catalogGroupIdx      int // 0=inbox, 1=folder, 2=provider
	catalogFilterH       core.Harness
	catalogFolder        string // active top-level project folder tab ("" = All)
	catalogFolderChosen  bool   // true once user explicitly picks a tab or All
	catalogFolderFocus   bool   // true when keyboard focus is on the top folder tab bar (←/→ or type to filter)
	catalogFolderQuery   []rune // live type-to-filter query while catalogFolderFocus is active
	catalogFolderHistory catalogFolderHistory
	folderTabHits        []folderTabHit
	folderActiveStart    int
	folderActiveEnd      int
	showPeek             bool // right-side Live Peek pane on wide screens
	peekCache            map[string]discover.PeekData
	peekPending          map[string]bool
	catalogSearchMode    bool
	catalogQuery         []rune
	catalogCursor        int

	catalogHosts           map[string]catalogHost
	catalogRelay           string
	catalogHostFilter      string
	catalogHostsLoading    bool
	catalogHostsGeneration uint64
	catalogHostsChecked    time.Time
	catalogHostsCancel     context.CancelFunc
	catalogHostPicker      bool
	hostPicker             hostPickerState
	catalogHostChosen      bool
	catalogLocalName       string
	catalogLocalServerVer  string
	catalogLocalSessions   int
	catalogHostCursor      int

	catalogShowOlder         bool // false by default: hides idle sessions untouched for >3 days
	catalogSubagentsAll      bool // false by default: SUB-AGENTS shows its working and newest few
	catalogOlderLoaded       bool // true once older (>3d) sessions have been scanned from providers
	catalogUsedMaxAge        bool // true when the latest scan filtered to <=3d sessions for fast startup
	catalogDeepLoaded        bool // true while `/` search scope asks providers for (nearly) every session
	catalogOlderBeforeSearch bool // catalogOlderLoaded before search widened the scan

	// Multi-question stepping state for active InputKindQuestion prompts
	qReqID     string
	qStepIdx   int
	qOptionIdx int
	// "Allow always" needs a second "a" within permAlwaysWindow for the same request, so one
	// stray keystroke can never grant a permanent permission.
	permAlwaysArmedID string
	permAlwaysArmedAt time.Time
	qAnswers          map[string]string
	qMultiSel         map[string]map[int]bool
	qOptHits          []questionOptHit

	// Ephemeral per-session `/btw` side-question state (never persisted or added to timeline)
	btwByTask  map[string]*btwState
	btwSeq     int
	btwBoxTopY int
	btwBoxEndY int
	btwRunner  func(context.Context, adapter.BtwOptions, string) (string, error)

	// Persistent `/peer` result card rendered below the composer until dismissed with Esc
	supervise    *superviseForm // /supervise's form while it is open
	peerCard     *peerCardState
	peerCardSeq  int
	peerCardTopY int
	peerCardEndY int

	// Ephemeral per-session `!<cmd>` local shell escape state
	shellByTask  map[string]*shellState
	shellSeq     int
	shellBoxTopY int
	shellBoxEndY int
	shellRunner  shellRunnerFunc

	// lastBelowCard is the card most recently opened below the composer ("shell" or "btw"):
	// it wins the slot when both are open. belowCardShown is the card the last frame drew.
	lastBelowCard  string
	belowCardShown string

	// Per-session `/term` shells, alive until they exit or the session is killed
	termByTask map[string]*liveShell

	// Below-composer background task & subagent inspector drawer (`↓` from empty composer)
	dockTopY         int
	dockEndY         int
	dockRowHits      []dockRowHit
	dockPanelRowHits []dockRowHit
	dockCursor       int
	dockScroll       int
	dockExpanded     bool
	dockRefreshTicks int
	dockLogs         map[string][]string
	dockLogErr       map[string]string

	// Prompt composer state
	inputRunes       []rune
	inputPos         int
	attachments      []core.Attachment
	attachPreview    attachmentPreviewState
	sessionComposers map[string]composerBuf // per-session in-progress composer isolation across session switches
	histIdx          int                    // -1 = editing current draft; >=0 = index into active session's user prompts
	histDraft        string
	histTaskID       string
	slashCursor      int
	slashHidden      bool // set when user presses Esc to dismiss dropdown for current input
	fileCache        map[string]fileCacheEntry
	mentionCursor    int
	mentionHidden    bool
	confirmForceID   string
	confirmForceTxt  string
	confirmForceAtts []core.Attachment

	// New / fork / delegate modal state
	newHarnessIdx       int
	newModelIdx         int
	newEffortIdx        int
	newName             []rune
	newCwd              []rune
	newField            int // 0=harness, 1=model, 2=effort, 3=name, 4=cwd, 5=context (fork), 6=worktree (fork git repo)
	newIsParallel       bool
	newParentID         string
	newSourceSession    *discover.Session // non-nil when forking a native-only Catalog row
	newParkedID         string            // non-empty when delegating a /park brief to a new session
	newCarryContext     bool              // when true on /fork, carry conversation history (native fork or handoff)
	newWorktree         bool              // when true on /fork, snapshot into an isolated git worktree under ~/.dxh/worktrees/
	newWorktreeTouched  bool              // true once user explicitly toggles Worktree in the fork modal
	newCanWorktree      bool
	newSourceHarness    core.Harness
	newSourceNativeID   string
	newSourceEmpty      bool
	newForkPreflight    *manager.ForkPreflight
	newForkPreflightSeq int
	newPeerNames        []string                  // ["local", "mini", ...] populated when opening /fork modal
	newPeerRecords      []backend.PeerEntry       // parallel to newPeerNames (pinned at modal open so submit never diverts)
	newPeerIdx          int                       // 0 = local, >0 = remote peer
	newPeerResolve      *peer.ResolveRepoResponse // populated async when targeting a remote peer
	newPeerDestIdx      int                       // index into peerDestOptions(): default first, new_dir last
	newPeerDestPath     []rune                    // editable path when new_dir is selected
	newForkSubmitting   bool                      // guards against double-Enter duplicate forks
	confirmFork         *forkConfirmPlan          // active inline confirmation for quick /fork
	confirmForkSeq      int

	cachedPeers []cachedPeer // the peer list, for the slash-command dropdown

	// Remote host attachment state (when m.mgr is connected to a paired peer's backend.Backend)
	activeHost           backend.PeerRef
	activeHostVersion    string
	remoteHostClose      func()
	hostSwitchSeq        int
	hostDialSeq          int
	hostDialCancel       context.CancelFunc
	hostUpdateCtx        context.Context
	hostUpdateCancel     context.CancelFunc
	hostBg               *remoteAsyncWorker // serialized remote mutations + coalescing cache re-warm
	hostConnecting       string
	hostPendingTaskID    string
	hostReturnMode       viewMode
	hostReturnTaskID     string
	hostReturnCatalogKey string
	hostReturnAllHosts   bool
	hostSavedInput       []rune
	hostSavedPos         int
	hostSavedAtts        []core.Attachment
	hostSavedComposers   map[string]composerBuf
	hostDrafts           map[string][]rune
	hostDraftAtts        map[string][]core.Attachment
	peerDialer           PeerDialer

	// Rename modal state
	renameTaskID string
	renameBuf    []rune

	// Switch harness modal state

	// Model & effort modal state (/model)
	modelTaskID    string
	modelHarness   core.Harness
	modelField     int // 0=model, 1=effort
	modelOptIdx    int
	modelEffortIdx int

	// Kill / delete confirmation state
	killTaskID       string
	killParkedID     string
	killTaskName     string
	killReturnParked bool

	// Floating delete confirmation popover anchored right beside the top-right Notes box
	noteDelConfirmID    string
	noteDelConfirmTitle string
	noteDelConfirmKind  string
	noteDelPopX         int
	noteDelPopEndX      int
	noteDelPopTopY      int
	noteDelPopEndY      int
	noteDelYesY         int
	noteDelYesXStart    int
	noteDelYesXEnd      int
	noteDelNoY          int
	noteDelNoXStart     int
	noteDelNoXEnd       int

	// Parked discussions & Notes inline drawer (/park, /note, Alt+P)
	parkCursor        int
	parkSubMode       int
	parkKindFilter    string // "park" | "note"
	parkPreviewScroll int
	parkInput         []rune
	parkInputPos      int
	parkEditNoteID    string

	// In-chat inline search (/grep)
	findInput        []rune
	findMatchIdx     int
	findTotalMatches int
	findNear         bool // only close spellings matched

	// Cached git branch + dirty status per directory (async, non-blocking)
	gitCache map[string]gitStatusInfo

	// Cached per-harness usage & weekly rate limits (/usage, u in Catalog, footer pill)
	providerUsage    map[core.Harness]core.ProviderUsage
	draining         string // why the dxh server refuses new prompts (manager.DrainStopping, ...), or ""
	usageLoading     bool
	lastUsageRefresh time.Time
	usageFilter      core.Harness // "" = all harnesses, or codex/claude/agy in /usage token chart
	usageDirectOnly  bool         // true = in+out (excl. cache) in /usage token chart

	// Per-provider permissions inline panel (/permission, y in Catalog)
	permHarnessIdx int
	permRowIdx     int

	// Inline git diff drawer (/diff)
	diffCwd           string
	diffRepoRoot      string
	diffBranch        string
	diffFiles         []diffFileEntry
	diffSubMode       int
	diffCursor        int
	diffPreviewPath   string
	diffPreviewLines  []string
	diffPreviewScroll int
	diffLoading       bool
	diffErr           string

	// Inline skills browser & launcher drawer (/skills)
	skillsCwd     string
	skillsList    []discover.Skill
	skillsFilter  string // "all", "project", "agy", "codex", "claude"
	skillsQuery   []rune
	skillsCursor  int
	skillsLoading bool
	skillsLoader  func(cwd string) []discover.Skill

	// Inline theme picker drawer (/theme)
	themeCursor int
	themePrevID string

	// Inline spinner gallery (/spinner)
	spinnerCursor   int
	spinnerPrev     spinnerStyle // what to go back to on Esc; zero while the gallery is closed
	spinnerProblems []string     // packs the last scan skipped, and why

	// Standalone folder-scoped mode (`dxh .` / `dxh --dir [path]`)
	scopeDir string

	// Unfocused desktop/bell alerts (/notify)
	notifyEnabled                   bool
	notifyMinRun                    time.Duration
	notifyTasks                     map[string]taskNotifyTrack
	remoteNotifyTasks               map[string]taskNotifyTrack
	remoteMetaCache                 map[string]core.SessionMeta
	remoteMetaOverlay               map[string]remoteMetaOverlayEntry
	remoteMetaOpSeq                 uint64
	remoteMetaLoaded                map[string]uint64
	remoteMetaEpoch                 uint64
	remoteMetaBusy                  bool
	remoteMetaDirty                 bool
	remoteMetaGen                   map[string]uint64
	remoteKilledNative              map[string]time.Time
	remoteInterrupted               map[string]bool
	remoteInterruptedGen            uint64
	remoteInterruptedBusy           bool
	remoteInterruptedDirty          bool
	remoteInterruptedNeedListRescan bool
	remoteReconnectWarming          bool
	notifyHook                      func(title, body string)

	// Rendered lines of the last frame (used for direct single-click on rendered OSC 8 links).
	lastFrameRaw    string
	lastFrameLines  []string
	mouseMotionNoop bool
	// Two-tier chat timeline & Markdown render cache so scrolling & hover are instant.
	tlCache timelineRenderCache
	// Latest wall-clock tick timestamp (keeps relative message timestamps updating live).
	now time.Time

	// In-TUI self-update & in-place reload (/update, /reload)
	updateRunner         UpdateRunner
	updating             bool
	reloadReq            *ReloadRequest
	reloading            bool   // running slow shutdown (adapters/pumps) in alt-screen before tea.Quit
	reloadCleanup        func() // optional hook run before tea.Quit during /reload or /update
	onBeforeReloadQuit   func() // optional hook called right before tea.Quit for a reload (keeps alt-screen)
	reloadConfirmPending bool   // waiting on y/w/n confirmation for /reload or /update while server is busy
	reloadConfirmItems   []string
	lastReloadPoll       time.Time // rate-limits TakeReloadRequest polling on the 120ms tick
	reloadWhenIdle       bool      // user chose [w] Wait until idle; reloads automatically once ongoing work finishes
	pendingReloadPath    string
	pendingReloadVer     string // version installed on disk but not yet running (shown in the header)
	pendingReloadNote    string // toast note carried from a busy /update until reload confirms
	serverCtrl           *ServerController
	nextAutoUpdate       time.Time
	autoUpdateReady      bool
	// updateAvailableVer: a newer release a check found (header badge until installed).
	updateAvailableVer string
	// The first dxh release check runs soon after start, for the update notice only.
	updateNoticeAt   time.Time
	updateNoticeDone bool
	// Harness CLI versions against their newest releases (the notice above the composer).
	harnessChecker       HarnessUpdateChecker
	harnessChecking      int
	nextHarnessCheck     time.Time
	harnessVersions      []discover.HarnessVersion
	harnessUpdateRuns    map[string]core.Harness           // `!` commands /update <harness> filled in
	harnessUpdateCommand func(core.Harness) (string, bool) // nil: discover.HarnessUpdateCommand
	autoReloadPending    bool
	autoResumePending    bool      // work a /reload paused gets picked back up on the first tick
	reloadResumeRetries  int       // pickups retried while a stopped harness's transcript settles
	quitArmedAt          time.Time // first quit keypress, awaiting confirmation

	// Watch our own executable so a binary replaced underneath us (/update with sessions
	// running, `dxh update` elsewhere, a local rebuild) is flagged as "/reload to switch".
	selfExePath     string
	selfExeMod      time.Time
	selfExeTicks    int
	selfExeChecking bool
	selfExeVersion  func(path string) string

	// Remote phone control (/remote), as the session owner last reported it
	remoteRunning bool
	remoteStatus  remote.AgentStatus
	relayPeers    []remote.RelayPeerInfo
	remoteHideQR  bool
}

func (m *Model) currentNow() time.Time {
	if !m.now.IsZero() {
		return m.now
	}
	return time.Now()
}

// wrapBackendForTest, when set (only by TestMain), wraps the backend every Model is built with.
// It lets the whole TUI suite run a second time with every call going through the JSON wire
// form (backend.NewLoopback), which is how a window will talk to the dxh server.
var wrapBackendForTest func(backend.Backend) backend.Backend

func NewModel(mgr backend.Backend) *Model {
	if v := reflect.ValueOf(mgr); mgr != nil && v.Kind() == reflect.Pointer && v.IsNil() {
		mgr = nil // a typed nil (*manager.Manager)(nil) must still compare equal to nil below
	}
	if mgr != nil && wrapBackendForTest != nil {
		mgr = wrapBackendForTest(mgr)
	}
	if mgr != nil {
		if saved := mgr.Theme(); saved != "" {
			_, _ = ApplyTheme(saved)
		} else {
			_, _ = ApplyTheme("midnight")
		}
	}
	pms := make(map[core.Harness]discover.ProviderModels, len(allHarnesses))
	for _, h := range allHarnesses {
		pms[h] = discover.DefaultProviderModels(h)
	}
	initW, initH := initialTerminalSize()
	m := &Model{
		mgr:                 mgr,
		localMgr:            mgr,
		width:               initW,
		height:              initH,
		mode:                modeCatalog,
		showSidebar:         true,
		showPeek:            true,
		focused:             true,
		histIdx:             -1,
		catalogLoading:      true,
		loadingProvs:        map[core.Harness]bool{core.HarnessAgy: true, core.HarnessCodex: true, core.HarnessClaude: true},
		provSessions:        make(map[core.Harness][]discover.Session),
		discoverRes:         discover.Result{Errors: make(map[core.Harness]string)},
		peekCache:           make(map[string]discover.PeekData),
		peekPending:         make(map[string]bool),
		providerModels:      pms,
		providerUsage:       mgr.ProviderUsageSnapshot(),
		draining:            mgr.Draining(),
		btwByTask:           make(map[string]*btwState),
		btwRunner:           adapter.RunBtw,
		sessionComposers:    make(map[string]composerBuf),
		dockEndY:            -1,
		dockLogs:            make(map[string][]string),
		dockLogErr:          make(map[string]string),
		fileCache:           make(map[string]fileCacheEntry),
		notifyEnabled:       true,
		notifyTasks:         make(map[string]taskNotifyTrack),
		tipIdx:              pickRandomTipIdx(-1),
		tipEndX:             -1,
		tipEndY:             -1,
		pixelStripEndX:      -1,
		pixelStripEndY:      -1,
		stickyPromptY:       -1,
		olderHistoryBannerY: -1,
	}
	if snaps := mgr.SortedSnapshots(); len(snaps) > 0 {

		m.activeTaskID = snaps[0].Task.ID
	}
	m.tipsOff = mgr.Setting(tipsSettingKey) == "off"
	m.pixelArtOff = mgr.Setting(pixelArtSettingKey) == "off"
	m.pixelScene = pixel.Parse(mgr.Setting(pixelSceneSettingKey))
	m.pixelMono = mgr.Setting(pixelColorSettingKey) == "mono"
	m.pixelTriviaOff = mgr.Setting(pixelTriviaSettingKey) == "off"
	m.loadSpinners()
	m.loadTopics()
	m.grandfatherPlainHTTPRelay()
	m.applyReloadEnv()
	m.refreshRemote()
	m.refreshCachedPeers()
	return m
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(
		waitForManagerUpdate(m.local().Updates()),
		tickCmd(),
		m.startCatalogScanCmd(),
		m.fetchModelsCmd(),
		m.fetchUsageCmd(),
	)
}

func (m *Model) fetchModelsCmd() tea.Cmd {
	var cmds []tea.Cmd
	if m.modelsFetchedAt == nil {
		m.modelsFetchedAt = map[core.Harness]time.Time{}
		m.modelsFetching = map[core.Harness]bool{}
	}
	hostSeq := m.hostSwitchSeq
	for _, h := range allHarnesses {
		harness := h
		m.modelsFetching[h] = true
		m.modelsFetchedAt[h] = time.Now()
		mgr := m.mgr
		cmds = append(cmds, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			return providerModelsMsg{hostSeq: hostSeq, models: mgr.FetchModels(ctx, harness)}
		})
	}
	return tea.Batch(cmds...)
}

const catalogStaleCutoff = 72 * time.Hour

func (m *Model) startCatalogScanCmd() tea.Cmd {
	m.catalogLoading = true
	m.lastCatalogScan = time.Now()
	if m.loadingProvs == nil {
		m.loadingProvs = make(map[core.Harness]bool)
	}
	if m.discoverRes.Errors == nil {
		m.discoverRes.Errors = make(map[core.Harness]string)
	}
	if m.catalogDeepLoaded && !m.catalogSearchMode && len(m.catalogQuery) == 0 {
		// Search ended without Esc (Enter, then the query was cleared or the catalog was
		// reopened): go back to the inbox scope instead of rescanning every session forever.
		m.catalogDeepLoaded = false
		m.catalogOlderLoaded = m.catalogOlderBeforeSearch
	}
	scanOpts := m.catalogScanOptions()
	m.catalogUsedMaxAge = scanOpts.MaxAge > 0
	if !m.catalogUsedMaxAge {
		m.catalogOlderLoaded = true
	}
	deep := m.catalogDeepLoaded
	hostSeq := m.hostSwitchSeq
	var cmds []tea.Cmd
	for _, h := range allHarnesses {
		m.loadingProvs[h] = true
		delete(m.discoverRes.Errors, h)
		mgr := m.mgr
		harness := h
		opts := scanOpts
		cmds = append(cmds, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			list, err := mgr.DiscoverProvider(ctx, harness, opts)
			return providerDiscoverMsg{hostSeq: hostSeq, harness: harness, sessions: list, err: err, deep: deep}
		})
	}
	return tea.Batch(cmds...)
}

const (
	// catalogSearchLimit is the per-provider session cap once `/` search is used, so search
	// covers (nearly) every native session rather than the inbox's recent few.
	catalogSearchLimit = 1000
	// catalogDetailLimit is how many sessions per provider get transcript-derived detail in a
	// search scan; the rest carry the cheap title/cwd/time metadata search matches on.
	catalogDetailLimit = 40
)

// SetScopeDir restricts discovery, catalog display, and default new-session cwd to a single
// directory (plus its subdirectories and git worktrees) for standalone folder launches.
func (m *Model) SetScopeDir(dir string) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		m.scopeDir = ""
		return
	}
	m.scopeDir = filepath.Clean(core.ExpandHome(dir))
}

func (m *Model) matchesScopeDir(cwd string) bool {
	if m.scopeDir == "" {
		return true
	}
	return manager.MatchesDirScope(m.scopeDir, cwd)
}

func (m *Model) scopedDiscoverOptions(opts discover.Options) discover.Options {
	if m.scopeDir != "" {
		opts.ScopeDir = m.scopeDir
		opts.CwdMatch = m.matchesScopeDir
	}
	return opts
}

// catalogScanOptions picks the provider scan scope: the fast recent inbox by default, older
// sessions once requested, and every session once search was used.
func (m *Model) catalogScanOptions() discover.Options {
	switch {
	case m.catalogDeepLoaded:
		return m.scopedDiscoverOptions(discover.Options{LimitPerProv: catalogSearchLimit, DetailLimit: catalogDetailLimit})
	case m.catalogShowOlder || m.catalogOlderLoaded:
		return m.scopedDiscoverOptions(discover.Options{LimitPerProv: 40})
	default:
		return m.scopedDiscoverOptions(discover.Options{LimitPerProv: 25, MaxAge: catalogStaleCutoff})
	}
}

// enterCatalogSearch starts `/` search; the first search widens provider scans to every
// session so older ones are findable, not just the inbox's recent few.
func (m *Model) enterCatalogSearch() tea.Cmd {
	m.catalogSearchMode = true
	if m.catalogDeepLoaded {
		return nil
	}
	m.catalogOlderBeforeSearch = m.catalogOlderLoaded
	m.catalogDeepLoaded = true
	return m.startCatalogScanCmd()
}

// exitCatalogSearch returns provider scans to the inbox scope once the query is cleared, so
// periodic rescans stay fast; the rescan replaces the search-sized session lists.
func (m *Model) exitCatalogSearch() tea.Cmd {
	if !m.catalogDeepLoaded {
		return nil
	}
	m.catalogDeepLoaded = false
	m.catalogOlderLoaded = m.catalogOlderBeforeSearch
	return m.startCatalogScanCmd()
}

func (m *Model) rebuildDiscoveredMerged() {
	var merged []discover.Session
	for _, h := range allHarnesses {
		merged = append(merged, m.provSessions[h]...)
	}
	sort.Slice(merged, func(i, j int) bool {
		return merged[i].UpdatedAt.After(merged[j].UpdatedAt)
	})
	m.discoverRes.Sessions = merged
	m.catalogScanGen++
}

func waitForManagerUpdate(ch <-chan manager.Update) tea.Cmd {
	return func() tea.Msg {
		u, ok := <-ch
		if !ok {
			return nil
		}
		// Coalesce bursty streaming updates already queued in the channel so Bubble Tea
		// renders once per burst instead of redrawing back-to-back frames. Never drop
		// special control/side-channel update kinds.
		isOrdinary := func(k string) bool {
			return k == "event" || k == "state" || k == "tasks" || k == "task"
		}
		if isOrdinary(u.Kind) {
			for i := 0; i < 64; i++ {
				select {
				case next, ok := <-ch:
					if !ok {
						return managerUpdateMsg(u)
					}
					u = next
					if !isOrdinary(next.Kind) {
						return managerUpdateMsg(u)
					}
				default:
					return managerUpdateMsg(u)
				}
			}
		}
		return managerUpdateMsg(u)
	}
}

func tickCmd() tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

// taskPermissions returns the native permission policy t runs with.
func (m *Model) taskPermissions(t core.Task) core.ProviderPermissions {
	return m.mgr.ProviderPermissions(t.ActiveHarness)
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	model, cmd := m.update(msg)
	m.endSpinnerPreview()
	m.reportOpenSession()
	if t, ok := msg.(tickMsg); ok {
		// Alongside whatever the tick does: start drawing the scene smoothly if it's showing.
		if frames := m.startPixelFrames(time.Time(t)); frames != nil {
			cmd = tea.Batch(cmd, frames)
		}
	}
	if topics := m.topicsOpenedCmd(); topics != nil {
		cmd = tea.Batch(cmd, topics)
	}
	if brief := m.rescopeBrief(); brief != nil {
		cmd = tea.Batch(cmd, brief)
	}
	if _, isKey := msg.(tea.KeyMsg); isKey {
		// Only keys open pickers; never on the spinner tick.
		if refresh := m.refreshModelsForPickerCmd(); refresh != nil {
			cmd = tea.Batch(cmd, refresh)
		}
	}
	return model, cmd
}

func (m *Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m.mouseMotionNoop = false
	switch v := msg.(type) {
	case artifactOpenDone:
		if m.artifacts == v.panel && v.err != nil {
			v.panel.status = "Terminal image display unavailable. Open the original in your paired PWA."
		}
		return m, nil
	case artifactResult:
		if m.artifacts == v.panel {
			v.panel.load(v.art, v.err)
		}
		return m, nil
	case sentAttachReadyMsg:
		return m, m.handleSentAttachReady(v)
	case tea.KeyMsg:
		if m.artifacts != nil && v.String() != "ctrl+q" {
			return m, m.artifactKey(v.String())
		}
		if m.inSessionChat() && v.String() == "f6" {
			m.listArtifacts()
			return m, nil
		}
	case tea.MouseMsg:
		if m.artifacts != nil {
			return m, nil
		}
	}
	if m.reloading {
		switch msg := msg.(type) {
		case reloadCleanupDoneMsg:
			if m.onBeforeReloadQuit != nil {
				m.onBeforeReloadQuit()
			}
			return m, tea.Quit
		case tea.WindowSizeMsg:
			m.width = msg.Width
			m.height = msg.Height
			return m, nil
		case tickMsg:
			m.now = time.Time(msg)
			m.stepSpinner()
			return m, tickCmd()
		case tea.KeyMsg:
			if msg.String() == "ctrl+c" {
				m.reloadReq = nil
				return m, tea.Quit
			}
		}
		return m, nil
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.clearHover()
		m.width = msg.Width
		m.height = msg.Height
		m.resizeShells()
		return m, nil

	case remoteServerProbeMsg:
		return m, m.handleRemoteServerProbe(msg)

	case remoteRelayMovedMsg:
		return m, m.handleRemoteRelayMoved(msg)

	case voiceTickMsg:
		return m, m.handleVoiceTick(msg)

	case voiceStoppedMsg:
		return m, m.handleVoiceStopped(msg)

	case voiceTranscribedMsg:
		return m.handleVoiceTranscribed(msg)

	case topicsRefreshDoneMsg:
		if msg.hostSeq != m.hostSwitchSeq {
			return m, nil
		}
		if msg.err != nil {
			m.setErrorToast("Topic summary failed: " + msg.err.Error())
		} else if msg.updated == 0 {
			m.setToast("Topics up to date (no substantial sessions to summarize yet)")
		} else if msg.updated == 1 {
			m.setToast("◈ Updated 1 project topic")
		} else {
			m.setToast(fmt.Sprintf("◈ Updated %d project topics", msg.updated))
		}
		return m, nil

	case tea.FocusMsg:
		m.focused = true
		m.cursorBlinkTick = 0
		m.local().SetFocused(true) // the window last focused is the one that alerts
		return m, nil

	case tea.BlurMsg:
		m.focused = false
		m.local().SetFocused(false)
		m.clearHover()
		if m.chatSel.pressed {
			m.clearChatSelection() // its release may happen in another window
		}
		return m, nil

	case tickMsg:
		m.now = time.Time(msg)
		m.stepSpinner()
		if !m.pixelFrameOn {
			m.stepPixelMotion() // otherwise the frame loop moves the scene
		}
		if m.focused {
			m.cursorBlinkTick++
		}
		if m.toast != "" && time.Now().After(m.toastUntil) {
			m.toast = ""
		}
		if cmd := m.maybeHandlePeerReload(); cmd != nil {
			if m.reloadReq != nil {
				return m, cmd
			}
			return m, tea.Batch(tickCmd(), cmd)
		}
		if cmd := m.maybeAutoUpdate(m.now); cmd != nil {
			if m.reloadReq != nil {
				return m, cmd
			}
			return m, tea.Batch(tickCmd(), cmd)
		}
		if m.mode == modeCatalog && !m.catalogHostsLoading && time.Since(m.catalogHostsChecked) >= 15*time.Second {
			if cmd := m.refreshCatalogHosts(false); cmd != nil {
				return m, tea.Batch(tickCmd(), cmd)
			}
		}
		// Every ~5s while on the Catalog cockpit, run a zero-subprocess disk transcript check
		// so running subagents, completions, and waiting questions update live automatically.
		if !m.onRemoteHost() && m.mode == modeCatalog && !m.catalogLoading && !m.catalogPollBusy && len(m.discoverRes.Sessions) > 0 {
			m.catalogPollTicks++
			if m.catalogPollTicks >= 42 {
				m.catalogPollTicks = 0
				m.catalogPollBusy = true
				gen := m.catalogScanGen
				hostSeq := m.hostSwitchSeq
				snapshot := append([]discover.Session(nil), m.discoverRes.Sessions...)
				return m, tea.Batch(tickCmd(), func() tea.Msg {
					updated, changed := discover.RefreshSessionsFromDisk(snapshot)
					return catalogDiskRefreshMsg{hostSeq: hostSeq, gen: gen, sessions: updated, changed: changed}
				})
			}
		}
		if cmd := m.maybeCheckSelfExe(); cmd != nil {
			return m, tea.Batch(tickCmd(), cmd)
		}
		if cmd := m.maybeCheckHarnesses(m.now); cmd != nil {
			return m, tea.Batch(tickCmd(), cmd)
		}
		if m.mode == modeChat {
			m.tipTicks++
			if m.tipTicks >= tipRotateTicks {
				m.nextRandomTip()
			}
			if gitCmd := m.ensureGitStatusCmd(m.activeTaskCwd()); gitCmd != nil {
				return m, tea.Batch(tickCmd(), gitCmd)
			}
		}
		if m.mode == modeDockInspect {
			m.dockRefreshTicks++
			if m.dockRefreshTicks >= 10 {
				m.dockRefreshTicks = 0
				if snap, ok := m.mgr.Snapshot(m.activeTaskID); ok {
					items := m.dockInspectItems(snap)
					if len(items) > 0 {
						idx := min(max(0, m.dockCursor), len(items)-1)
						if cmd := m.loadDockDetailCmd(items[idx]); cmd != nil {
							return m, tea.Batch(tickCmd(), cmd)
						}
					}
				}
			}
		}
		return m, tickCmd()

	case dockDetailLoadedMsg:
		if msg.hostSeq != m.hostSwitchSeq {
			return m, nil
		}
		if m.dockLogs == nil {
			m.dockLogs = make(map[string][]string)
		}
		if m.dockLogErr == nil {
			m.dockLogErr = make(map[string]string)
		}
		if msg.err != "" {
			m.dockLogErr[msg.key] = msg.err
		} else {
			delete(m.dockLogErr, msg.key)
			m.dockLogs[msg.key] = msg.lines
		}
		return m, nil

	case gitStatusMsg:
		if msg.hostSeq != m.hostSwitchSeq {
			return m, nil
		}
		if m.gitCache == nil {
			m.gitCache = make(map[string]gitStatusInfo)
		}
		m.gitCache[msg.Cwd] = gitStatusInfo{
			Branch:    msg.Branch,
			Hash:      msg.Hash,
			Dirty:     msg.Dirty,
			CheckedAt: time.Now(),
			InFlight:  false,
		}
		return m, nil

	case catalogDiskRefreshMsg:
		m.catalogPollBusy = false
		if msg.hostSeq != m.hostSwitchSeq {
			return m, nil
		}
		if msg.gen == m.catalogScanGen && msg.changed && len(msg.sessions) > 0 {
			m.discoverRes.Sessions = msg.sessions
			return m, m.ensureSelectedPeekCmd()
		}
		return m, nil

	case clipboardPasteMsg:
		m.applyClipboardPaste(msg)
		return m, nil

	case superviseDoneMsg:
		if msg.err != nil {
			m.setErrorToast("Couldn't " + msg.what + ": " + msg.err.Error())
		}
		return m, nil

	case providerModelsMsg:
		if msg.hostSeq != m.hostSwitchSeq {
			return m, nil
		}
		h := msg.models.Harness
		if m.modelsFetching != nil {
			m.modelsFetching[h] = false
		}
		if len(msg.models.Models) == 0 {
			return m, nil
		}
		if prev, ok := m.providerModels[h]; ok && prev.Live && !msg.models.Live {
			return m, nil // a failed refetch never downgrades a confirmed list
		}
		// Keep an open picker on the same choice while its list changes underneath.
		newSel, panelSel, supSel, supEff := "", "", "", ""
		newHere := m.mode == modeNewTask && allHarnesses[m.newHarnessIdx] == h
		panelHere := m.mode == modeSelectModel && m.modelHarness == h
		if newHere {
			newSel = m.currentSelectedModel().ID
		}
		if panelHere {
			if opts := m.modelOptionsForHarness(h); m.modelOptIdx < len(opts) {
				panelSel = opts[m.modelOptIdx].ID
			}
		}
		supHere := m.mode == modeSupervise && m.supervise != nil && m.supervise.harnesses[m.supervise.harness] == h
		if supHere {
			if opts := m.modelOptionsForHarness(h); m.supervise.model < len(opts) {
				supSel, supEff = opts[m.supervise.model].ID, opts[m.supervise.model].DefaultEffort
			}
		}
		m.providerModels[h] = msg.models
		if supHere {
			if supSel == "" {
				m.resetSuperviseModel()
			} else {
				m.supervise.model, _ = discover.ProfileFor(h).MatchOption(m.modelOptionsForHarness(h), supSel, supEff)
			}
		}
		if newHere {
			if newSel == "" {
				m.resetNewModelSelection()
			} else {
				eff := ""
				if effs := m.currentEffortOptions(); m.newEffortIdx < len(effs) {
					eff = effs[m.newEffortIdx]
				}
				m.newModelIdx, m.newEffortIdx = discover.ProfileFor(h).MatchOption(m.currentModelOptions(), newSel, eff)
			}
		}
		if panelHere {
			m.modelOptIdx, _ = discover.ProfileFor(h).MatchOption(m.modelOptionsForHarness(h), panelSel, "")
		}
		return m, nil

	case usageLoadedMsg:
		if msg.hostSeq != m.hostSwitchSeq {
			return m, nil
		}
		m.usageLoading = false
		if len(msg.usage) > 0 {
			m.providerUsage = msg.usage
			m.lastUsageRefresh = time.Now()
		}
		return m, nil

	case repoFilesMsg:
		if msg.hostSeq != m.hostSwitchSeq {
			return m, nil
		}
		if m.fileCache == nil {
			m.fileCache = make(map[string]fileCacheEntry)
		}
		m.fileCache[msg.Cwd] = fileCacheEntry{
			Files:    msg.Files,
			LoadedAt: time.Now(),
			Loading:  false,
		}
		return m, nil

	case diffLoadedMsg:
		if msg.hostSeq != m.hostSwitchSeq {
			return m, nil
		}
		if msg.Cwd == m.diffCwd {
			m.diffLoading = false
			m.diffRepoRoot = msg.RepoRoot
			m.diffBranch = msg.Branch
			m.diffFiles = msg.Files
			m.diffErr = msg.Err
			if m.diffCursor >= len(m.diffFiles) {
				m.diffCursor = max(0, len(m.diffFiles)-1)
			}
		}
		return m, nil

	case diffPreviewMsg:
		if msg.hostSeq != m.hostSwitchSeq {
			return m, nil
		}
		if msg.Path == m.diffPreviewPath {
			m.diffLoading = false
			m.diffPreviewLines = msg.Lines
			if msg.Err != "" {
				m.diffErr = msg.Err
			}
		}
		return m, nil

	case skillsLoadedMsg:
		if msg.hostSeq != m.hostSwitchSeq {
			return m, nil
		}
		if msg.Cwd == m.skillsCwd {
			m.skillsLoading = false
			m.skillsList = msg.Skills
			filtered := m.filteredSkills()
			if m.skillsCursor >= len(filtered) {
				m.skillsCursor = max(0, len(filtered)-1)
			}
		}
		return m, nil

	case forkPreflightMsg:
		if msg.hostSeq != m.hostSwitchSeq {
			return m, nil
		}
		if msg.seq == m.newForkPreflightSeq && m.mode == modeNewTask && m.newIsParallel {
			pf := msg.preflight
			m.newForkPreflight = &pf
			canWT := msg.err == nil && pf.IsGitRepo && pf.HasCommits && !pf.HasConflicts && !pf.IsShallow
			m.newCanWorktree = canWT
			if !m.newWorktreeTouched {
				// Smart default: only create an isolated worktree when there are local
				// tracked or untracked changes to protect; clean repos share the folder.
				m.newWorktree = canWT && pf.HasLocalChanges()
			} else if !canWT {
				m.newWorktree = false
			}
		}
		return m, nil

	case forkConfirmPreflightMsg:
		if msg.hostSeq != m.hostSwitchSeq || msg.seq != m.confirmForkSeq {
			return m, nil
		}
		plan := msg.plan
		if !plan.CanWorktree {
			// Not a git repo or unborn HEAD — no worktree choice to ask about; fork directly in shared folder.
			plan.Req.Worktree = false
			m.newForkSubmitting = true
			if plan.OtherHarness {
				m.setToast("⑂ Forking to " + string(plan.Req.Harness) + "…")
				return m, m.forkToHarnessCmd(plan.Req)
			}
			m.setToast("⑂ Forking session…")
			return m, m.forkTaskCmd(plan.Req)
		}
		m.confirmFork = &plan
		m.prevMode = modeChat
		m.mode = modeConfirmFork
		m.toast = ""
		m.toastErr = false
		return m, nil

	case forkDoneMsg:
		if msg.hostSeq != m.hostSwitchSeq {
			return m, nil
		}
		m.newForkSubmitting = false
		if msg.err != nil {
			m.setErrorToast("Fork error: " + msg.err.Error())
			return m, nil
		}
		task := msg.res.Task
		if task.Cwd != "" {
			m.catalogFolder = projectRootForTab(task.Cwd)
			m.catalogFolderChosen = true
		}
		m.setActiveTask(task.ID)
		m.scrollFromBottom = 0
		// It opens right here, so the conversation it carried over isn't unread.
		m.mgr.MarkSessionSeen(sessionKeyFor(task.ActiveHarness, "", task.ID), time.Now())
		m.mode = modeChat
		var toast string
		if msg.res.ReusedInPlace {
			toast = fmt.Sprintf("Switched to %s · %s (empty session — no fork needed)", task.ActiveHarness, m.forkModelLabel(task))
		} else {
			toast = fmt.Sprintf("⑂ Forked %s", truncateDisplay(task.Name, 36))
			if msg.otherHarness {
				toast += " · " + string(task.ActiveHarness) + " · " + m.forkModelLabel(task)
			}
			if msg.res.Branch != "" {
				toast += " (" + msg.res.Branch + ")"
			}
			if msg.res.NativeFork {
				toast += " · native full history"
			} else if msg.res.UsedSharedFolder && len(msg.res.Notes) == 0 {
				toast += " · shared folder"
			}
			if len(msg.res.Notes) > 0 {
				toast += " · " + msg.res.Notes[0]
			}
		}
		m.setToast(toast)
		if msg.otherHarness || msg.res.ReusedInPlace {
			return m, tea.Batch(m.ensureGitStatusCmd(task.Cwd), m.refreshModelsCmd(task.ActiveHarness))
		}
		return m, m.ensureGitStatusCmd(task.Cwd)

	case forkGCDoneMsg:
		if msg.hostSeq != m.hostSwitchSeq {
			return m, nil
		}
		if msg.err != nil {
			m.setErrorToast("Fork GC error: " + msg.err.Error())
			return m, nil
		}
		if len(msg.res.Removed) == 0 && len(msg.res.Skipped) == 0 {
			m.setToast("⑂ No orphaned fork worktrees to clean up")
		} else {
			m.setToast(fmt.Sprintf("⑂ Fork GC: removed %d, kept %d", len(msg.res.Removed), len(msg.res.Skipped)))
		}
		return m, nil

	case peerResolveDoneMsg:
		if msg.seq == m.newForkPreflightSeq && m.mode == modeNewTask && m.newIsParallel && m.newPeerIdx > 0 && m.newPeerIdx < len(m.newPeerNames) && m.newPeerNames[m.newPeerIdx] == msg.peerName {
			// Verify the pinned peer identity still matches what was preflighted.
			if m.newPeerIdx < len(m.newPeerRecords) {
				pinned := m.newPeerRecords[m.newPeerIdx]
				if (msg.peerID != "" && pinned.ID != msg.peerID) || (msg.peerURL != "" && pinned.URL != msg.peerURL) {
					return m, nil
				}
			}
			if msg.err == nil {
				cp := msg.resp
				m.newPeerResolve = &cp
				m.newPeerDestIdx = 0
				if cp.DefaultBaseDir != "" && len(m.newPeerDestPath) == 0 {
					repoName := filepath.Base(strings.TrimSpace(string(m.newCwd)))
					m.newPeerDestPath = []rune(filepath.Join(cp.DefaultBaseDir, repoName))
				}
			}
		}
		return m, nil

	case linkOpenedMsg:
		if msg.err != nil {
			m.setErrorToast("Open error: " + msg.err.Error())
		} else if msg.label != "" {
			m.setToast("↗ Opened " + truncateDisplay(msg.label, 36))
		}
		return m, nil

	case peerPairDoneMsg:
		if msg.seq == hostPickerActionSeq {
			m.hostPicker.busyMsg = ""
			if msg.err != nil {
				m.hostPicker.errMsg = "Pair failed: " + msg.err.Error()
				m.setErrorToast("Peer pair error: " + msg.err.Error())
				return m, nil
			}
			m.refreshCachedPeers()
			extra := ""
			if msg.mutualPaired {
				extra = " · mutual"
			}
			ver := ""
			if msg.dxhVersion != "" {
				ver = " · v" + strings.TrimPrefix(msg.dxhVersion, "v")
			}
			m.hostPicker.notice = fmt.Sprintf("Paired with @%s%s%s", msg.peerName, ver, extra)
			m.hostPicker.errMsg = ""
			m.setToast("⑂ " + m.hostPicker.notice)
			return m, m.refreshCatalogHosts(true)
		}
		// Away from chat the result is a toast; the card still gets it, so it isn't left
		// spinning when you come back.
		if msg.err != nil {
			if msg.seq != m.peerCardSeq || m.mode != modeChat {
				m.setErrorToast("Peer pair error: " + msg.err.Error())
			}
			if msg.seq == m.peerCardSeq {
				m.showPeerCardErr("add", msg.err.Error())
			}
			return m, nil
		}
		m.refreshCachedPeers()
		if msg.seq != m.peerCardSeq || m.mode != modeChat {
			m.setToast(fmt.Sprintf("⑂ Paired with @%s (%s)", msg.peerName, msg.peerURL))
		}
		if msg.seq != m.peerCardSeq {
			return m, nil
		}
		extra := ""
		if msg.mutualPaired {
			extra = " · mutual"
		}
		ver := ""
		if msg.dxhVersion != "" {
			ver = " · v" + strings.TrimPrefix(msg.dxhVersion, "v")
		}
		m.showPeerCard("add", []string{
			styleToolOK.Render("✓") + " " + styleText.Render("Paired with ") + styleBrand.Render("@"+msg.peerName) + styleDim.Render(ver+extra),
			styleMuted.Render("URL: ") + styleText.Render(msg.peerURL),
			styleDim.Render(fmt.Sprintf("Run /fork @%s or /peer view %s", msg.peerName, msg.peerName)),
		})
		return m, nil

	case peerPingDoneMsg:
		if msg.seq != m.peerCardSeq {
			return m, nil
		}
		if msg.err != nil {
			if m.mode != modeChat {
				m.setErrorToast("Peer ping error: " + msg.err.Error())
			}
			m.showPeerCardErr("ping", msg.err.Error())
			return m, nil
		}
		if m.mode != modeChat {
			m.setToast("⑂ " + msg.summary)
		}
		lines := msg.lines
		if len(lines) == 0 && msg.summary != "" {
			lines = []string{msg.summary}
		}
		m.showPeerCard("ping", lines)
		return m, nil

	case peerUpdateDoneMsg:
		if msg.seq == hostPickerActionSeq {
			m.hostPicker.busyMsg = ""
			if msg.err != nil {
				m.hostPicker.errMsg = fmt.Sprintf("@%s update failed: %v", msg.peerName, msg.err)
				m.setErrorToast(fmt.Sprintf("Peer update (@%s): %v", msg.peerName, msg.err))
				return m, nil
			}
			r := msg.resp
			var plain string
			switch {
			case r.Updated && r.Reloading:
				plain = fmt.Sprintf("@%s updated v%s → v%s (reloading…)", msg.peerName, strings.TrimPrefix(r.PreviousVersion, "v"), strings.TrimPrefix(r.LatestVersion, "v"))
			case r.Updated:
				plain = fmt.Sprintf("@%s updated v%s → v%s", msg.peerName, strings.TrimPrefix(r.PreviousVersion, "v"), strings.TrimPrefix(r.LatestVersion, "v"))
			case r.UpToDate:
				plain = fmt.Sprintf("@%s is already up to date (v%s)", msg.peerName, strings.TrimPrefix(r.LatestVersion, "v"))
			default:
				plain = fmt.Sprintf("@%s: latest is v%s (current v%s)", msg.peerName, strings.TrimPrefix(r.LatestVersion, "v"), strings.TrimPrefix(r.PreviousVersion, "v"))
			}
			m.hostPicker.notice = plain
			m.hostPicker.errMsg = ""
			m.setToast("⑂ " + plain)
			if r.Updated {
				return m, m.refreshCatalogHosts(true)
			}
			return m, nil
		}
		if msg.err != nil {
			if msg.seq != m.peerCardSeq || m.mode != modeChat {
				m.setErrorToast(fmt.Sprintf("Peer update (@%s): %v", msg.peerName, msg.err))
			}
			if msg.seq == m.peerCardSeq {
				m.showPeerCardErr("update · @"+msg.peerName, msg.err.Error())
			}
			return m, nil
		}
		r := msg.resp
		var plain, line string
		switch {
		case r.Updated && r.Reloading:
			plain = fmt.Sprintf("@%s updated v%s → v%s (reloading…)", msg.peerName, strings.TrimPrefix(r.PreviousVersion, "v"), strings.TrimPrefix(r.LatestVersion, "v"))
			line = styleToolOK.Render("✓") + " " + styleText.Render(plain)
		case r.Updated:
			plain = fmt.Sprintf("@%s updated v%s → v%s", msg.peerName, strings.TrimPrefix(r.PreviousVersion, "v"), strings.TrimPrefix(r.LatestVersion, "v"))
			line = styleToolOK.Render("✓") + " " + styleText.Render(plain)
		case r.UpToDate:
			plain = fmt.Sprintf("@%s is already up to date (v%s)", msg.peerName, strings.TrimPrefix(r.LatestVersion, "v"))
			line = styleToolOK.Render("✓") + " " + styleText.Render(plain)
		default:
			plain = fmt.Sprintf("@%s: latest is v%s (current v%s)", msg.peerName, strings.TrimPrefix(r.LatestVersion, "v"), strings.TrimPrefix(r.PreviousVersion, "v"))
			line = styleMuted.Render(plain)
		}
		if msg.seq != m.peerCardSeq || m.mode != modeChat {
			m.setToast("⑂ " + plain)
		}
		if msg.seq != m.peerCardSeq {
			return m, nil
		}
		m.showPeerCard("update · @"+msg.peerName, []string{line})
		return m, nil

	case peerTasksDoneMsg:
		if msg.seq != m.peerCardSeq {
			return m, nil
		}
		if msg.err != nil {
			if m.mode != modeChat {
				m.setErrorToast(fmt.Sprintf("Peer tasks (@%s): %v", msg.peerName, msg.err))
			}
			m.showPeerCardErr("tasks · @"+msg.peerName, msg.err.Error())
			return m, nil
		}
		if m.mode != modeChat {
			m.setToast(fmt.Sprintf("⑂ @%s: %d task(s)", msg.peerName, len(msg.tasks)))
		}
		if len(msg.tasks) == 0 {
			m.showPeerCard("tasks · @"+msg.peerName, []string{styleMuted.Render(fmt.Sprintf("No tasks on @%s", msg.peerName))})
			return m, nil
		}
		var lines []string
		for _, t := range msg.tasks {
			tag := styleDim.Render("[" + string(t.State) + "]")
			if t.NeedsInput {
				tag = styleWarnBadge.Render("[▲ needs_input]")
			} else if t.State == core.StateRunning {
				tag = styleRunBadge.Render("[running]")
			}
			extra := ""
			if t.SourceRepo != "" {
				extra = "  " + styleDim.Render(t.SourceRepo)
				if t.Branch != "" {
					extra += styleDim.Render(":" + t.Branch)
				}
			} else if t.Branch != "" {
				extra = "  " + styleDim.Render(t.Branch)
			}
			lines = append(lines, styleBrand.Render(t.TaskID)+"  "+tag+"  "+styleText.Render(truncateDisplay(t.Name, 36))+extra)
		}
		lines = append(lines, styleDim.Render(fmt.Sprintf("Commands: /peer view %s <id> · /fork pull @%s <id>", msg.peerName, msg.peerName)))
		m.showPeerCard(fmt.Sprintf("tasks · @%s (%d)", msg.peerName, len(msg.tasks)), lines)
		return m, nil

	case remoteHostConnectedMsg:
		return m.handleRemoteHostConnected(msg)

	case remoteHostUpdateMsg:
		return m.handleRemoteHostUpdate(msg)

	case remoteSessionMetaLoadedMsg:
		return m, m.handleRemoteSessionMetaLoaded(msg)

	case remoteInterruptedLoadedMsg:
		return m, m.handleRemoteInterruptedLoaded(msg)

	case remoteReconnectStateMsg:
		if msg.hostSeq != m.hostSwitchSeq || !m.onRemoteHost() {
			return m, nil
		}
		m.remoteReconnectWarming = false
		m.usageLoading = false
		var cmds []tea.Cmd
		if !msg.failed {
			m.providerUsage = msg.usage
			m.lastUsageRefresh = time.Now()
			m.draining = msg.draining
			m.checkRemoteTaskAlerts()
		}
		if !m.hasBulkReads() {
			if cmd := m.fetchRemoteSessionMetaCmd(); cmd != nil {
				cmds = append(cmds, cmd)
			}
			if cmd := m.fetchRemoteInterruptedCmd(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		if len(cmds) > 0 {
			return m, tea.Batch(cmds...)
		}
		return m, nil

	case remoteUploadSendDoneMsg:
		m.handleRemoteUploadSendDone(msg)
		return m, nil

	case agentMessageSentMsg:
		if msg.err != nil {
			isLocalMsg := msg.host.Name == "" && msg.host.ID == "" && msg.host.URL == ""
			sameHost := (!m.onRemoteHost() && isLocalMsg) ||
				(m.onRemoteHost() && (msg.hostSeq == m.hostSwitchSeq || samePeerHost(m.activeHost, msg.host)))
			if msg.restoreText != "" {
				if sameHost {
					if msg.taskID == m.activeTaskID {
						m.inputRunes, m.attachments, _ = mergeComposerDraft(msg.restoreText, nil, m.inputRunes, m.attachments)
						m.inputPos = len(m.inputRunes)
					} else if msg.taskID != "" {
						if m.sessionComposers == nil {
							m.sessionComposers = make(map[string]composerBuf)
						}
						existing := m.sessionComposers[msg.taskID]
						runes, atts, _ := mergeComposerDraft(msg.restoreText, nil, existing.runes, existing.attachments)
						m.sessionComposers[msg.taskID] = composerBuf{runes: runes, pos: len(runes), attachments: atts}
					}
				} else if isLocalMsg {
					// Local /send failed after attaching to a remote host: preserve into saved local composer state.
					if msg.taskID == m.hostReturnTaskID {
						m.hostSavedInput, m.hostSavedAtts, _ = mergeComposerDraft(msg.restoreText, nil, m.hostSavedInput, m.hostSavedAtts)
						m.hostSavedPos = len(m.hostSavedInput)
					} else if msg.taskID != "" {
						if m.hostSavedComposers == nil {
							m.hostSavedComposers = make(map[string]composerBuf)
						}
						existing := m.hostSavedComposers[msg.taskID]
						runes, atts, _ := mergeComposerDraft(msg.restoreText, nil, existing.runes, existing.attachments)
						m.hostSavedComposers[msg.taskID] = composerBuf{runes: runes, pos: len(runes), attachments: atts}
					}
				} else if key := remoteDraftKey(msg.host, msg.taskID); key != "" {
					runes, atts, _ := mergeComposerDraft(msg.restoreText, nil, m.hostDrafts[key], m.hostDraftAtts[key])
					m.storeHostDraft(key, runes, atts)
				}
			}
			m.setErrorToast(fmt.Sprintf("Send to %s failed: %v", msg.targetName, msg.err))
			return m, nil
		}
		if msg.hostSeq == m.hostSwitchSeq {
			m.setToast(fmt.Sprintf("→ Sent to %s [%s]", msg.targetName, msg.targetHarness))
		}
		return m, nil

	case remoteForkDoneMsg:
		m.newForkSubmitting = false
		if msg.err != nil {
			m.setErrorToast(fmt.Sprintf("Remote fork (@%s) error: %v", msg.peerName, msg.err))
			return m, nil
		}
		// The path is worth reading, and notes (files left behind, what the peer fetched, a
		// harness fallback, a failed first prompt) more so: keep it up long enough.
		m.setToastFor(remoteForkToast(msg.peerName, msg.resp), toastErrorDuration)
		return m, nil

	case remotePullDoneMsg:
		if msg.err != nil {
			m.setErrorToast(fmt.Sprintf("Pull from @%s error: %v", msg.peerName, msg.err))
			return m, nil
		}
		if !msg.hasChanges {
			m.setToast(fmt.Sprintf("⑂ No new changes to pull from @%s", msg.peerName))
			return m, nil
		}
		m.setToast(fmt.Sprintf("⑂ Pulled into branch %s (your checked-out branch is untouched)", msg.localBranch))
		return m, nil

	case catalogHostsLoadedMsg:
		m.receiveCatalogHosts(msg)
		return m, nil

	case managerUpdateMsg:
		// Always check local task alerts first, even if a control update coalesced behind an
		// ordinary task update.
		m.checkTaskAlerts()
		switch msg.Kind {
		case "usage":
			if !m.onRemoteHost() {
				m.providerUsage = m.local().ProviderUsageSnapshot()
				m.lastUsageRefresh = time.Now()
			}
		case manager.UpdateSettings, "tasks", "subagent_gc":
			if !m.onRemoteHost() {

			}
		case manager.UpdateRemote:
			m.refreshRemote()
			return m, waitForManagerUpdate(m.local().Updates())
		case manager.UpdatePeers:
			m.refreshCachedPeers()
			if m.mode == modeCatalog {
				return m, tea.Batch(waitForManagerUpdate(m.local().Updates()), m.refreshCatalogHosts(true))
			}
			m.catalogHostsChecked = time.Time{}
			return m, waitForManagerUpdate(m.local().Updates())
		case backend.UpdateConnection:
			// Cut off: the view stays as it was and shows it (View). Back: what the window keeps
			// of its own is from before, maybe from a server that has since restarted.
			if !m.onRemoteHost() {
				if _, cut := m.cutOff(); !cut {
					_ = m.afterReconnect()

				}
			}
			return m, waitForManagerUpdate(m.local().Updates())
		case manager.UpdateDraining:
			if !m.onRemoteHost() {
				m.draining = m.local().Draining()
			}
			return m, waitForManagerUpdate(m.local().Updates())
		case backend.UpdateUpgrade:
			if server, ok := m.upgradeWaiting(); ok {
				m.setToastFor(fmt.Sprintf("The dxh server (v%s) moves to this window's v%s once its current work is done", strings.TrimPrefix(server, "v"), strings.TrimPrefix(core.Version, "v")), 6*time.Second)
			}
			return m, waitForManagerUpdate(m.local().Updates())
		}
		if !m.onRemoteHost() {
			if msg.Kind == "subagent_gc" {
				m.showSubagentGCNotice()
			}
			if m.activeTaskID == "" {
				if snaps := m.mgr.SortedSnapshots(); len(snaps) > 0 {
					m.activeTaskID = snaps[0].Task.ID
				}
			}
		}
		return m, waitForManagerUpdate(m.local().Updates())

	case cronActionMsg:
		m.cronRunStarted(msg)
		return m, nil

	case nativeExitMsg:
		m.clearHover()
		if msg.err != nil {
			m.setErrorToast("Native CLI exited: " + msg.err.Error())
		} else {
			m.setToast("Returned from native CLI — refreshing history…")
		}
		// Bubble Tea's RestoreTerminal() restores alt screen & bracketed paste after ExecProcess,
		// but does NOT re-enable mouse tracking — explicitly restore all-motion + SGR mouse mode.
		if m.activeTaskID != "" {
			m.mode = modeChat
			return m, tea.Batch(tea.EnableMouseAllMotion, m.syncHistoryCmd(m.activeTaskID, true, false))
		}
		m.mode = modeCatalog
		return m, tea.EnableMouseAllMotion

	case historySyncMsg:
		if msg.hostSeq != m.hostSwitchSeq {
			return m, nil
		}
		m.historyLoading = false
		if msg.err != nil && msg.manual {
			m.setErrorToast("History reload failed: " + msg.err.Error())
		} else if msg.manual {
			if msg.count > 0 {
				m.setToast(fmt.Sprintf("Loaded %d history items", msg.count))
			} else {
				m.setToast("No additional native history found")
			}
		}
		return m, nil

	case olderHistoryLoadedMsg:
		if msg.hostSeq != m.hostSwitchSeq {
			return m, nil
		}
		if m.olderHistoryTaskID == msg.taskID {
			m.olderHistoryLoading = false
			m.olderHistoryTaskID = ""
		}
		if msg.err != nil {
			if errors.Is(msg.err, manager.ErrTurnRunning) {
				m.olderHistoryBlockedUntil = time.Now().Add(2 * time.Second)
				m.setToast("Wait for the current turn to finish to load older history")
			} else {
				m.setErrorToast("Could not load older history: " + msg.err.Error())
			}
			return m, nil
		}
		if msg.added > 0 {
			// Older lines were prepended above the current viewport; keep scrollFromBottom
			// fixed so the user stays anchored on the exact same line without jumping.
			m.suppressNextScrollAnchorTaskID = msg.taskID
		}
		return m, nil

	case btwResultMsg:
		if m.btwByTask != nil {
			if st := m.btwByTask[msg.taskID]; st != nil && st.Seq == msg.seq {
				st.Loading = false
				st.Visible = true
				st.Scroll = 0
				if msg.err != nil {
					st.Err = msg.err.Error()
					st.Answer = ""
				} else {
					st.Err = ""
					st.Answer = msg.answer
				}
			}
		}
		return m, nil

	case reviewSpawnedMsg:
		if msg.hostSeq != m.hostSwitchSeq {
			return m, nil
		}
		m.handleReviewSpawned(msg)
		return m, nil

	case pixelFrameMsg:
		return m, m.pixelFrame(time.Time(msg))

	case catalogAssistantMsg:
		m.receiveCatalogAssistant(msg)
		return m, nil

	case shellResultMsg:
		recheck := m.afterShellRun(msg)
		m.handleShellResult(msg)
		return m, recheck

	case shellOutputMsg:
		return m, m.handleShellOutput(msg)

	case termDetachedMsg:
		return m, m.handleTermDetached(msg)

	case termExitedMsg:
		m.handleTermExited(msg)
		return m, nil

	case harnessVersionsMsg:
		m.handleHarnessVersions(msg)
		return m, nil

	case peekLoadedMsg:
		if msg.hostSeq != m.hostSwitchSeq {
			return m, nil
		}
		delete(m.peekPending, msg.key)
		m.peekCache[msg.key] = msg.data
		return m, nil

	case discoverDoneMsg:
		if msg.hostSeq != m.hostSwitchSeq {
			return m, nil
		}
		m.catalogLoading = false
		for _, h := range allHarnesses {
			m.loadingProvs[h] = false
		}
		m.discoverRes = msg.res
		m.autoSelectInitialFolder()
		if metaCmd := m.fetchRemoteSessionMetaCmd(); metaCmd != nil {
			return m, tea.Batch(m.ensureSelectedPeekCmd(), metaCmd)
		}
		return m, m.ensureSelectedPeekCmd()

	case catalogFolderHistoryMsg:
		if msg.hostSeq != m.hostSwitchSeq {
			return m, nil
		}
		m.catalogFolderHistory.loading = false
		m.catalogFolderHistory.scannedAt = time.Now()
		m.catalogFolderHistory.sessions = msg.sessions
		var extra []tea.Cmd
		if m.mode == modeCatalog && m.catalogFolderFocus && len(m.catalogFolderQuery) > 0 {
			if c := m.selectFolderSearchMatch(true); c != nil {
				extra = append(extra, c)
			}
		}
		if metaCmd := m.fetchRemoteSessionMetaCmd(); metaCmd != nil {
			extra = append(extra, metaCmd)
		}
		if len(extra) > 0 {
			return m, tea.Batch(extra...)
		}
		return m, nil

	case providerDiscoverMsg:
		if msg.hostSeq != m.hostSwitchSeq {
			return m, nil
		}
		if m.catalogDeepLoaded != msg.deep {
			// A scan from the other scope that was still in flight: a shallow reply arriving
			// during search would shrink the results, and a deep reply arriving after search
			// ended would refill the inbox with every session. The current scope's reply is
			// on its way.
			return m, nil
		}
		m.loadingProvs[msg.harness] = false
		if m.discoverRes.Errors == nil {
			m.discoverRes.Errors = make(map[core.Harness]string)
		}
		if msg.err != nil {
			m.discoverRes.Errors[msg.harness] = msg.err.Error()
		} else {
			delete(m.discoverRes.Errors, msg.harness)
			m.provSessions[msg.harness] = msg.sessions
		}
		m.rebuildDiscoveredMerged()
		stillLoading := false
		for _, h := range allHarnesses {
			if m.loadingProvs[h] {
				stillLoading = true
				break
			}
		}
		m.catalogLoading = stillLoading
		m.autoSelectInitialFolder()
		if metaCmd := m.fetchRemoteSessionMetaCmd(); metaCmd != nil {
			return m, tea.Batch(m.ensureSelectedPeekCmd(), metaCmd)
		}
		return m, m.ensureSelectedPeekCmd()

	case importDoneMsg:
		if msg.hostSeq != m.hostSwitchSeq {
			return m, nil
		}
		m.catalogImporting = false
		if msg.err != nil {
			m.catalogJump = catalogSourceJump{}
			m.catalogDraft = ""
			m.setErrorToast("Import error: " + msg.err.Error())
			return m, nil
		}
		m.setActiveTask(msg.task.ID)
		if m.catalogJump.anchor != "" && m.catalogJump.taskID == "" {
			m.catalogJump.taskID = msg.task.ID
		}
		if m.catalogDraft != "" {
			m.addComposerDraft(msg.task.ID, m.catalogDraft)
			m.catalogDraft = ""
			m.mode = modeChat
			m.setToast("Follow-up drafted below · Enter sends it")
			return m, nil
		}
		if msg.openRename {
			m.renameTaskID = msg.task.ID
			m.renameBuf = []rune(msg.task.Name)
			m.mode = modeRename
			return m, nil
		}
		m.mode = modeChat
		m.setToast("Opened " + msg.task.Name)
		return m, nil

	case selfExeCheckedMsg:
		m.handleSelfExeChecked(msg)
		return m, nil

	case selfUpdateDoneMsg:
		return m.handleSelfUpdateDone(msg)

	case reloadResumeDoneMsg:
		return m.handleReloadResumeDone(msg)

	case reloadResumeRetryMsg:
		if m.mgr == nil || m.reloadReq != nil || m.reloading {
			return m, nil // reloading again: the next start picks it up
		}
		return m, m.resumeAfterReloadCmd()

	case tea.MouseMsg:
		if m.quickSwitch.open {
			return m.updateQuickSwitchMouse(msg)
		}
		if m.mode == modeCatalog && m.catalogHostPicker {
			return m.updateHostPickerMouse(msg)
		}
		if m.mode == modeCatalogAssistant {
			if !(m.catalogAsking && msg.Y == 1 && msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft) {
				m.scrollCatalogAssistant(msg)
				return m, nil
			}
		}
		if m.mode == modeCronForm {
			if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft {
				m.clickCronForm(msg.X, msg.Y)
			}
			return m, nil
		}
		// Before hover: a drag over the timeline selects, and must redraw.
		if handled, cmd := m.chatSelectMouse(msg); handled {
			return m, cmd
		}
		if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft && m.pixelCanvasHit(msg.X, msg.Y) {
			m.blurHQSide()
			m.cyclePixelScene()
			return m, nil
		}
		if msg.Action == tea.MouseActionMotion {
			prevURL, prevX, prevY, prevPixel, prevHQHover := m.hoverLinkURL, m.hoverLinkX, m.hoverLinkY, m.pixelHovered, m.hqHoverKey
			m.updateMouseHover(msg.X, msg.Y)
			if m.pixelHovered == prevPixel && m.hqHoverKey == prevHQHover && m.hoverLinkURL == prevURL && (m.hoverLinkURL == "" || (m.hoverLinkX == prevX && m.hoverLinkY == prevY)) {
				m.mouseMotionNoop = true
			}
			return m, nil
		}
		if m.mode == modeRemote && msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft && msg.Y >= 0 && msg.Y < len(m.lastFrameLines) {
			if linkURL, ok := extractOSC8LinkAt(m.lastFrameLines[msg.Y], msg.X); ok {
				return m, m.openClickedLinkCmd(linkURL, m.activeTaskCwd())
			}
		}
		if m.mode == modeCatalog || (m.mode == modeCatalogAssistant && m.catalogAsking && msg.Y == 1) {
			// Click on top-level project folder tab (row Y == 1): left-click selects, right-click toggles pin.
			if msg.Action == tea.MouseActionPress && msg.Y == 1 && (msg.Button == tea.MouseButtonLeft || msg.Button == tea.MouseButtonRight) {
				for _, hit := range m.folderTabHits {
					if msg.X >= hit.xStart && msg.X <= hit.xEnd {
						m.mode = modeCatalog
						m.catalogAsking = false
						if hit.cwd == catalogTabNewFolder {
							if msg.Button == tea.MouseButtonLeft {
								m.openNewFolderSession("")
							}
							return m, nil
						}
						if msg.Button == tea.MouseButtonRight {
							m.toggleFolderPin(hit.cwd)
							return m, nil
						}
						cmd := m.selectCatalogFolder(hit.cwd)
						m.catalogFolderFocus = false
						m.catalogFolderQuery = nil
						return m, cmd
					}
				}
			}
			if m.catalogTopicsActive() {
				m.scrollCatalogAssistant(msg)
				return m, nil
			}
			if m.briefPaneMouse(msg) {
				return m, nil
			}
			// Click on any rendered link inside the Catalog Peek pane.
			if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft && msg.Y >= 0 && msg.Y < len(m.lastFrameLines) {
				if linkURL, ok := extractOSC8LinkAt(m.lastFrameLines[msg.Y], msg.X); ok {
					cwd := m.activeTaskCwd()
					if _, _, flat := m.buildCatalog(); m.catalogCursor >= 0 && m.catalogCursor < len(flat) && flat[m.catalogCursor].Cwd != "" {
						cwd = flat[m.catalogCursor].Cwd
						if strings.HasPrefix(linkURL, sentAttachmentLinkPrefix) {
							return m, m.openSentAttachment(flat[m.catalogCursor].TaskID, linkURL)
						}
						if strings.HasPrefix(linkURL, core.ArtifactPrefix) {
							return m, m.openArtifact(flat[m.catalogCursor].TaskID, linkURL)
						}
					}
					return m, m.openClickedLinkCmd(linkURL, cwd)
				}
			}
			switch msg.Button {
			case tea.MouseButtonWheelUp:
				if m.catalogCursor > 0 {
					m.catalogCursor--
					return m, m.ensureSelectedPeekCmd()
				}
			case tea.MouseButtonWheelDown:
				_, _, flat := m.buildCatalog()
				if m.catalogCursor < len(flat)-1 {
					m.catalogCursor++
					return m, m.ensureSelectedPeekCmd()
				}
			}
			return m, nil
		}
		if m.inSessionChat() || m.mode == modeParked || m.mode == modeDockInspect {
			if handled, cmd := m.handleHQMouse(msg); handled {
				return m, cmd
			}
			if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft {
				if m.tipEndY >= m.tipTopY && m.tipEndX >= m.tipX && msg.X >= m.tipX && msg.X <= m.tipEndX && msg.Y >= m.tipTopY && msg.Y <= m.tipEndY {
					m.nextRandomTip()
					return m, nil
				}
				// Click directly on a row inside the expanded dock inspector drawer.
				if m.mode == modeDockInspect && len(m.dockPanelRowHits) > 0 {
					for _, hit := range m.dockPanelRowHits {
						if msg.Y == hit.y {
							if hit.itemIndex == m.dockCursor && hit.kind == dockItemChildTask && hit.childTaskID != "" {
								return m, m.jumpToTask(hit.childTaskID)
							}
							if snap, ok := m.mgr.Snapshot(m.activeTaskID); ok {
								items := m.dockInspectItems(snap)
								if hit.itemIndex >= 0 && hit.itemIndex < len(items) {
									m.dockCursor = hit.itemIndex
									m.dockScroll = 0
									return m, m.loadDockDetailCmd(items[hit.itemIndex])
								}
							}
							return m, nil
						}
					}
				}
				// Click directly on the docked background tasks / subagents below the composer.
				// Clicking a specific child task row jumps straight into that child session;
				// clicking the header or a native/bg row opens the inspector drawer.
				if m.mode == modeChat && m.dockEndY >= m.dockTopY && msg.Y >= m.dockTopY && msg.Y <= m.dockEndY {
					for _, hit := range m.dockRowHits {
						if msg.Y == hit.y {
							if hit.kind == dockItemChildTask && hit.childTaskID != "" {
								return m, m.jumpToTask(hit.childTaskID)
							}
							if snap, ok := m.mgr.Snapshot(m.activeTaskID); ok && len(m.dockInspectItems(snap)) > 0 {
								return m, m.openDockInspect(snap, hit.itemIndex)
							}
							break
						}
					}
					if snap, ok := m.mgr.Snapshot(m.activeTaskID); ok && len(m.dockInspectItems(snap)) > 0 {
						return m, m.openDockInspect(snap, 0)
					}
				}
				// Click directly on an option row inside the bottom question drawer.
				if m.inSessionChat() && len(m.qOptHits) > 0 {
					if snap, ok := m.mgr.Snapshot(m.activeTaskID); ok && snap.PendingInput != nil && snap.PendingInput.Kind == core.InputKindQuestion {
						for _, hit := range m.qOptHits {
							if msg.Y >= hit.yStart && msg.Y <= hit.yEnd {
								m.syncQuestionState(snap.PendingInput)
								curQ := m.activeQuestion(snap.PendingInput)
								if hit.idx >= 0 && hit.idx < len(curQ.Options) {
									m.qOptionIdx = hit.idx
									if curQ.MultiSelect {
										m.toggleQuestionOption(curQ, hit.idx)
									} else if len(m.attachments) > 0 {
										m.setToast("Clear image attachment (Ctrl+X) to answer in text")
									} else {
										opt := curQ.Options[hit.idx]
										cmd := m.submitQuestionAnswer(snap.PendingInput, curQ, opt.ID, opt.Label)
										m.scrollFromBottom = 0
										return m, cmd
									}
								}
								return m, nil
							}
						}
					}
				}
			}
			// Direct single-click on the sticky question header jumps to the prompt or hides it via [✕].
			chatX := msg.X
			if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft && m.stickyPromptY >= 0 && msg.Y == m.stickyPromptY && chatX >= 0 && chatX < m.chatPaneWidth() {
				if chatX >= m.stickyPromptHideX && chatX <= m.stickyPromptHideEndX {
					m.hideStickyPrompt = true
					m.stickyPromptY = -1
					m.olderHistoryBannerY = -1
					m.setToast("Sticky question hidden — run /sticky to re-enable")
					return m, nil
				}
				if chatX >= m.stickyPromptStartX && chatX <= m.stickyPromptEndX {
					m.scrollFromBottom = max(0, m.stickyPromptTotalLn-m.stickyPromptViewH-m.stickyPromptTargetLn)
					return m, nil
				}
			}
			// Direct single-click on the "↑ Older history available" banner loads the next chunk.
			if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft && m.olderHistoryBannerY >= 0 && msg.Y == m.olderHistoryBannerY {
				if cmd := m.loadOlderHistoryCmd(m.activeTaskID); cmd != nil {
					return m, cmd
				}
				return m, nil
			}
			// Direct single-click on the scroll-up divider jumps back to the live bottom.
			if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft && m.scrollFromBottom > 0 && msg.Y == m.chatComposerTopY {
				m.scrollFromBottom = 0
				m.scrollUnreadLines = 0
				m.scrollHasNewContent = false
				m.maybeTrimTimelineWindow()
				return m, nil
			}
			// Click on the active voice bar (Stop / Send / Retry / Cancel).
			if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft && m.voice != nil && m.voice.barY >= 0 && msg.Y == m.voice.barY {
				if handled, cmd := m.handleVoiceBarClick(chatX); handled {
					return m, cmd
				}
			}
			// Click on the ▸ 📎 attachment line opens native full-res image preview (or [×] removes one).
			if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft && len(m.attachments) > 0 && m.attachPreview.lineY >= 0 && msg.Y == m.attachPreview.lineY {
				if handled, cmd := m.handleAttachmentLineClick(chatX); handled {
					return m, cmd
				}
			}
			// A click on a reply's ⧉ copies the reply as written.
			if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft && chatX >= 0 && chatX < m.chatPaneWidth() {
				for _, hit := range m.replyCopyHits {
					if msg.Y == hit.y && chatX >= hit.xStart && chatX <= hit.xEnd {
						m.copyReply(hit.text)
						return m, nil
					}
				}
				for _, hit := range m.sideOpenHits {
					if msg.Y == hit.y && hit.taskID != "" {
						return m, m.jumpToTask(hit.taskID)
					}
				}
			}
			// A click on a running !cmd card gives it the keyboard.
			if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft && m.shellBoxTopY >= 0 && msg.Y >= m.shellBoxTopY && msg.Y <= m.shellBoxEndY && m.focusShellCard() {
				return m, nil
			}
			// Direct single-click on any Markdown link (dxh-artifact://, https://, file paths) opens it!
			if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft && msg.Y >= 0 && msg.Y < len(m.lastFrameLines) {
				if linkURL, ok := extractOSC8LinkAt(m.lastFrameLines[msg.Y], msg.X); ok {
					if strings.HasPrefix(linkURL, sentAttachmentLinkPrefix) {
						return m, m.openSentAttachment(m.activeTaskID, linkURL)
					}
					if strings.HasPrefix(linkURL, core.ArtifactPrefix) {
						return m, m.openArtifact(m.activeTaskID, linkURL)
					}
					if m.onRemoteHost() && !strings.HasPrefix(linkURL, "http://") && !strings.HasPrefix(linkURL, "https://") {
						m.setToast("Local file links on @" + m.activeHost.Name + " can't be opened on this computer")
						return m, nil
					}
					return m, m.openClickedLinkCmd(linkURL, m.activeTaskCwd())
				}
			}
			switch msg.Button {
			case tea.MouseButtonWheelUp:
				if m.mode == modeDockInspect && msg.Y > m.chatComposerTopY {
					m.dockScroll += 3
				} else if m.peerCard != nil && m.peerCard.Visible && !m.peerCard.Loading && m.peerCardTopY >= 0 && msg.Y >= m.peerCardTopY && msg.Y <= m.peerCardEndY {
					m.peerCard.Scroll = max(0, m.peerCard.Scroll-3)
				} else if m.activeShell() != nil && m.activeShell().Visible && m.shellBoxTopY >= 0 && msg.Y >= m.shellBoxTopY && msg.Y <= m.shellBoxEndY {
					m.activeShell().ScrollBack += 3
				} else if m.activeBtw() != nil && m.activeBtw().Visible && !m.activeBtw().Loading && m.btwBoxTopY >= 0 && msg.Y >= m.btwBoxTopY && msg.Y <= m.btwBoxEndY {
					m.activeBtw().Scroll = max(0, m.activeBtw().Scroll-3)
				} else {
					return m, m.scrollChatTimeline(3)
				}
			case tea.MouseButtonWheelDown:
				if m.mode == modeDockInspect && msg.Y > m.chatComposerTopY {
					m.dockScroll = max(0, m.dockScroll-3)
				} else if m.peerCard != nil && m.peerCard.Visible && !m.peerCard.Loading && m.peerCardTopY >= 0 && msg.Y >= m.peerCardTopY && msg.Y <= m.peerCardEndY {
					m.peerCard.Scroll += 3
				} else if m.activeShell() != nil && m.activeShell().Visible && m.shellBoxTopY >= 0 && msg.Y >= m.shellBoxTopY && msg.Y <= m.shellBoxEndY {
					m.activeShell().ScrollBack = max(0, m.activeShell().ScrollBack-3)
				} else if m.activeBtw() != nil && m.activeBtw().Visible && !m.activeBtw().Loading && m.btwBoxTopY >= 0 && msg.Y >= m.btwBoxTopY && msg.Y <= m.btwBoxEndY {
					m.activeBtw().Scroll += 3
				} else {
					return m, m.scrollChatTimeline(-3)
				}
			}
		}
		return m, nil

	case tea.KeyMsg:
		// Keep cursor solid while actively typing.
		m.cursorBlinkTick = 0
		if !m.chatSel.pressed {
			m.clearChatSelection() // a key puts a shown selection away, as in a terminal
		}
		if msg.String() == "ctrl+q" {
			return m.requestQuit("Ctrl+Q")
		}
		if m.quickSwitch.open {
			return m.updateQuickSwitchKey(msg)
		}
		if isQuickSwitchKey(msg) {
			m.openQuickSwitch()
			return m, nil
		}
		switch m.mode {
		case modeCatalog:
			return m.updateCatalog(msg)
		case modeCatalogAssistant:
			return m.updateCatalogAssistant(msg)
		case modeConnectionPicker:
			return m.updateConnectionPicker(msg)
		case modeChat:
			return m.updateChat(msg)
		case modeHelp:
			return m.updateHelp(msg)
		case modeNewTask:
			return m.updateNewTask(msg)
		case modeRename:
			return m.updateRename(msg)
		case modeSelectModel:
			return m.updateSelectModel(msg)
		case modeConfirmKill:
			return m.updateConfirmKill(msg)
		case modeConfirmFork:
			return m.updateConfirmFork(msg)
		case modeParked:
			return m.updateParked(msg)
		case modeHQHistory:
			return m.updateHQHistory(msg)
		case modeCronForm:
			return m.updateCronForm(msg)
		case modeSupervise:
			return m.updateSupervise(msg)
		case modeFind:
			return m.updateFind(msg)
		case modeUsage:
			return m.updateUsage(msg)
		case modePermissions:
			return m.updatePermissions(msg)
		case modeDiff:
			return m.updateDiff(msg)
		case modeSkills:
			return m.updateSkills(msg)
		case modeTheme:
			return m.updateTheme(msg)
		case modeSpinner:
			return m.updateSpinner(msg)
		case modeDockInspect:
			return m.updateDockInspect(msg)
		case modeRemote:
			return m.updateRemote(msg)
		case modeRemoteServer:
			return m.updateRemoteServer(msg)
		}
	}
	return m, nil
}

// --- Chat mode ---

func (m *Model) chatSlashCommands() []slashCommand {
	if !m.onRemoteHost() {
		return slashCommands
	}
	return append([]slashCommand{
		{Name: "local", Desc: "Return to this computer's dxh"},
		{Name: "pull", Desc: "Pull commits/WIP from this remote session into a local branch"},
	}, slashCommands...)
}

func (m *Model) onChatCtrlCIdle() (tea.Model, tea.Cmd) {
	if m.cancelPendingHostSwitch(true) {
		return m, nil
	}
	if m.onRemoteHost() && m.hostReturnMode == modeChat && m.hostReturnCatalogKey == "" {
		return m, m.detachRemoteHost("⑂ Returned to local view", false)
	}
	if len(m.inputRunes) > 0 {
		// Like a shell: Ctrl+C on a typed line clears it instead of quitting.
		m.inputRunes, m.inputPos = nil, 0
		m.setToast("Cleared input · Ctrl+C again (twice) to quit")
		return m, nil
	}
	return m.requestQuit("Ctrl+C")
}

func (m *Model) updateChat(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	snap, hasSnap := m.mgr.SnapshotMeta(m.activeTaskID)
	if !hasSnap {
		return m, m.returnToCatalog()
	}

	if key == "ctrl+p" {
		return m, m.returnToCatalog()
	}
	if key == "alt+0" && m.inChildWorker() {
		return m, m.returnToMain()
	}

	// A focused !cmd card takes every key, as a terminal would (Esc hands them back).
	if handled, cmd := m.shellKey(msg); handled {
		return m, cmd
	}

	if handled, cmd := m.handleVoiceKey(key); handled {
		return m, cmd
	}

	if m.hqSideFocused {
		return m.updateSidebarFocus(msg)
	}

	if handled, cmd := m.composerKey(msg, snap.Task.Cwd); handled {
		return m, cmd
	}

	if key == "ctrl+c" {
		if snap.Task.State == core.StateRunning {
			_ = m.mgr.CancelTurn(m.activeTaskID)
			m.setToast("Cancelling turn…")
			return m, nil
		}
		return m.onChatCtrlCIdle()
	}

	if key == "alt+a" || key == "ctrl+]" || (key == "å" && len(m.inputRunes) == 0) {
		if id := m.nextHQBlocker(); id != "" {
			return m, m.jumpToThreadTask(id)
		}
		if !m.jumpToNeedsInput() {
			m.setToast("No sessions waiting for input")
		}
		return m, nil
	}

	if key == "ctrl+y" {
		if next, err := m.mgr.TogglePermissionMode(m.activeTaskID); err != nil {
			m.setErrorToast(err.Error())
		} else if next == core.PermAuto {
			m.setToast("Permissions: auto-approve enabled")
		} else {
			m.setToast("Permissions: ask before tools")
		}
		return m, nil
	}

	if key == "alt+up" || key == "alt+k" {
		if m.inChildWorker() {
			return m, m.cycleThreadSessions(-1)
		}
		m.cycleActiveSession(-1)
		return m, nil
	}
	if key == "alt+down" || key == "alt+j" {
		if m.inChildWorker() {
			return m, m.cycleThreadSessions(1)
		}
		m.cycleActiveSession(1)
		return m, nil
	}
	if strings.HasPrefix(key, "alt+") && len(key) == 5 && key[4] >= '1' && key[4] <= '9' {
		if node, ok := hqNumberedAgent(m.hqSideNodes(m.activeThreadRootID()), int(key[4]-'0')); ok {
			return m, m.jumpToThreadTask(node.session.snap.Task.ID)
		}
		idx := int(key[4] - '1')
		ordered := m.orderedSidebarSnapshots()
		if idx >= 0 && idx < len(ordered) {
			m.setActiveTask(ordered[idx].snap.Task.ID)
			return m, m.syncHistoryCmd(m.activeTaskID, false, false)
		}
		return m, nil
	}

	if key == "ctrl+o" {
		if m.onRemoteHost() {
			m.setToast("Ctrl+O (native CLI) works on this computer's sessions, not on @" + m.activeHost.Name)
			return m, nil
		}
		return m, m.launchNativeCLI(m.activeTaskID)
	}

	if key == "ctrl+r" {
		m.setToast("Reloading native history…")
		return m, m.syncHistoryCmd(m.activeTaskID, true, true)
	}

	if key == "alt+p" || (key == "π" && len(m.inputRunes) == 0) {
		m.openParkedDrawer(snap.Task.Cwd)
		return m, nil
	}

	// Scrolling
	switch key {
	case "pgup":
		return m, m.scrollChatTimeline(max(5, m.height/3))
	case "pgdown":
		return m, m.scrollChatTimeline(-max(5, m.height/3))
	case "end":
		if len(m.inputRunes) == 0 {
			wasUp := m.scrollFromBottom > 0
			m.scrollFromBottom = 0
			if wasUp {
				m.maybeTrimTimelineWindow()
			}
			return m, nil
		}
	}

	if m.reloadConfirmPending {
		if mdl, cmd, handled := m.handleReloadConfirmKey(key); handled {
			return mdl, cmd
		}
	}

	// Quick permission / numbered question answers when composer is empty. Only lowercase
	// y/n/a act (so a capitalised first word like "Actually…" goes to the composer), and
	// "allow always" needs a confirming second "a".
	if snap.PendingInput != nil && len(m.inputRunes) == 0 {
		if snap.PendingInput.Kind == core.InputKindPermission {
			reqID := snap.PendingInput.ID
			if key != "a" {
				m.permAlwaysArmedID = ""
			}
			switch key {
			case "y":
				if err := m.mgr.RespondInput(m.activeTaskID, core.InputDecision{RequestID: reqID, Action: "allow_once"}); err != nil {
					m.setErrorToast(err.Error())
				}
				return m, nil
			case "a":
				if m.permAlwaysArmedID == reqID && time.Since(m.permAlwaysArmedAt) <= permAlwaysWindow {
					m.permAlwaysArmedID = ""
					if err := m.mgr.RespondInput(m.activeTaskID, core.InputDecision{RequestID: reqID, Action: "allow_always"}); err != nil {
						m.setErrorToast(err.Error())
					}
					return m, nil
				}
				m.permAlwaysArmedID = reqID
				m.permAlwaysArmedAt = time.Now()
				if m.onRemoteHost() {
					m.setToastFor("Press a again to always allow on @"+m.activeHost.Name, permAlwaysWindow)
				} else {
					m.setToastFor("Press a again to always allow this for the session", permAlwaysWindow)
				}
				return m, nil
			case "n":
				if err := m.mgr.RespondInput(m.activeTaskID, core.InputDecision{RequestID: reqID, Action: "deny"}); err != nil {
					m.setErrorToast(err.Error())
				}
				return m, nil
			}
		} else if snap.PendingInput.Kind == core.InputKindQuestion {
			m.syncQuestionState(snap.PendingInput)
			curQ := m.activeQuestion(snap.PendingInput)
			nOpts := min(9, len(curQ.Options))
			switch key {
			case "up", "ctrl+p":
				if nOpts > 0 {
					m.qOptionIdx = (m.qOptionIdx - 1 + nOpts) % nOpts
					return m, nil
				}
			case "down", "ctrl+n":
				if nOpts > 0 {
					m.qOptionIdx = (m.qOptionIdx + 1) % nOpts
					return m, nil
				}
			case "left", "shift+tab":
				if len(snap.PendingInput.Questions) > 1 && m.qStepIdx > 0 {
					m.qStepIdx--
					m.restoreQuestionCursor(snap.PendingInput)
					return m, nil
				}
			case " ":
				if curQ.MultiSelect && nOpts > 0 {
					m.toggleQuestionOption(curQ, m.qOptionIdx)
					return m, nil
				}
			case "enter":
				if len(m.attachments) > 0 {
					m.setToast("Clear image attachment (Ctrl+X) to answer in text")
					return m, nil
				}
				if nOpts > 0 {
					var cmd tea.Cmd
					if curQ.MultiSelect {
						optID, ans := m.selectedMultiAnswer(curQ)
						cmd = m.submitQuestionAnswer(snap.PendingInput, curQ, optID, ans)
					} else {
						opt := curQ.Options[m.qOptionIdx]
						cmd = m.submitQuestionAnswer(snap.PendingInput, curQ, opt.ID, opt.Label)
					}
					m.scrollFromBottom = 0
					return m, cmd
				}
			}
			if len(key) == 1 && key[0] >= '1' && key[0] <= '9' {
				idx := int(key[0] - '1')
				if idx < len(curQ.Options) {
					// A digit only moves the selection; Enter sends it. Typing "10 files…"
					// therefore can't fire option 1 by accident.
					m.qOptionIdx = idx
					if curQ.MultiSelect {
						m.toggleQuestionOption(curQ, idx)
					}
					return m, nil
				}
			}
		}
	}

	// Slash-command dropdown interception when typing "/...", then the argument dropdown after "/<cmd> ".
	if handled, mm, cmd := m.slashMenuKey(key, slashMenu{
		cmds: m.chatSlashCommands(),
		args: m.slashArgDropdown,
		run:  func(name, args string) (tea.Model, tea.Cmd) { return m.executeSlashCommand(snap, name, args) },
	}); handled {
		return mm, cmd
	}

	// @file / @session fuzzy dropdown interception when cursor sits inside an @token.
	if mActive, mStart, _, mMatches, _ := m.mentionDropdownState(snap); mActive && m.mentionMenuKey(key, mStart, mMatches) {
		return m, nil
	}

	// "?" when input is empty opens the shortcuts cheatsheet (matching "? for shortcuts").
	if key == "?" && len(m.inputRunes) == 0 {
		m.openHelp(m.mode)
		return m, nil
	}

	if (key == "tab" || key == "shift+tab") && len(m.inputRunes) == 0 && snap.PendingInput == nil {
		if m.prepareChatSide(snap) {
			m.switchHQTab(tabDelta(key))
			return m, nil
		}
	}

	if handled, cmd := m.chatNavigationKey(key); handled {
		return m, cmd
	}
	if key == "esc" {
		if m.cancelPendingHostSwitch(true) {
			return m, nil
		}
		if m.hqHoverKey != "" {
			m.clearHover()
			return m, nil
		}
		// Esc puts away the card you can see first.
		switch m.belowCardShown {
		case "shell":
			m.dismissShellCard()
			return m, nil
		case "btw":
			if st := m.activeBtw(); st != nil {
				st.Visible = false
			}
			return m, nil
		}
		if m.peerCard != nil && m.peerCard.Visible {
			m.peerCard.Visible = false
			m.peerCardSeq++
			return m, nil
		}
		if st := m.activeShell(); st != nil && st.Visible {
			m.dismissShellCard()
			return m, nil
		}
		if st := m.activeBtw(); st != nil && st.Visible {
			st.Visible = false
			return m, nil
		}
		return m, m.stepBackFromChat()
	}
	if key == "ctrl+up" {
		if m.peerCard != nil && m.peerCard.Visible && !m.peerCard.Loading {
			m.peerCard.Scroll = max(0, m.peerCard.Scroll-3)
			return m, nil
		}
		if st := m.activeShell(); st != nil && st.Visible && m.belowCardShown == "shell" {
			st.ScrollBack += 3
			return m, nil
		}
		if st := m.activeBtw(); st != nil && st.Visible && !st.Loading {
			st.Scroll = max(0, st.Scroll-3)
			return m, nil
		}
	}
	if key == "ctrl+down" {
		if m.peerCard != nil && m.peerCard.Visible && !m.peerCard.Loading {
			m.peerCard.Scroll += 3
			return m, nil
		}
		if st := m.activeShell(); st != nil && st.Visible && m.belowCardShown == "shell" {
			st.ScrollBack = max(0, st.ScrollBack-3)
			return m, nil
		}
		if st := m.activeBtw(); st != nil && st.Visible && !st.Loading {
			st.Scroll += 3
			return m, nil
		}
	}

	// Prompt composer editing
	switch key {
	case "up":
		if m.histIdx >= 0 || !strings.ContainsRune(string(m.inputRunes), '\n') {
			m.navigatePromptHistory(snap, -1)
			return m, nil
		}
		return m, nil

	case "down":
		if m.histIdx >= 0 {
			m.navigatePromptHistory(snap, 1)
			return m, nil
		}
		if len(m.inputRunes) == 0 && len(m.dockInspectItems(snap)) > 0 {
			return m, m.openDockInspect(snap, 0)
		}
		return m, nil

	case "enter":
		if m.hostConnecting != "" {
			m.setToast(fmt.Sprintf("Still connecting to @%s… (Esc to cancel)", m.hostConnecting))
			return m, nil
		}
		m.resetPromptHistory()
		txt := strings.TrimSpace(string(m.inputRunes))
		if txt == "" && len(m.attachments) == 0 && len(snap.QueuedPrompts) > 0 {
			if err := m.mgr.SendQueuedNow(m.activeTaskID); err != nil {
				m.setErrorToast("Error: " + err.Error())
			} else {
				m.setToast(queuedSendToast(snap))
			}
			return m, nil
		}
		if txt != "" || len(m.attachments) > 0 {
			// Check built-in /command [args...] — strictly at the beginning of input (mid-sentence / does not count).
			if len(m.attachments) == 0 && len(m.inputRunes) > 0 && m.inputRunes[0] == '/' {
				rawCmd := string(m.inputRunes[1:])
				parts := strings.SplitN(rawCmd, " ", 2)
				cmdName := strings.ToLower(strings.TrimSpace(parts[0]))
				cmdArgs := ""
				if len(parts) > 1 {
					cmdArgs = strings.TrimSpace(parts[1])
				}
				if isBuiltinSlashCommand(cmdName) {
					m.inputRunes = nil
					m.inputPos = 0
					m.slashCursor = 0
					m.slashHidden = false
					return m.executeSlashCommand(snap, cmdName, cmdArgs)
				}
			}
			// Direct shell escape `!<cmd>` — runs locally in the session's folder without sending to the agent.
			if len(m.attachments) == 0 && len(m.inputRunes) > 0 && m.inputRunes[0] == '!' {
				if m.onRemoteHost() {
					m.setToast("!<cmd> runs on this computer, not on @" + m.activeHost.Name + " — use /local or ← first")
					return m, nil
				}
				rawShell := string(m.inputRunes[1:])
				m.inputRunes = nil
				m.inputPos = 0
				m.slashCursor = 0
				m.slashHidden = false
				return m, m.startShellCmd(snap, rawShell)
			}
			if _, cut := m.cutOff(); cut {
				m.setErrorToast("Not connected to the dxh server: reconnecting. Your message is kept.")
				return m, nil
			}
			if snap.PendingInput != nil && snap.PendingInput.Kind == core.InputKindQuestion {
				if len(m.attachments) > 0 {
					m.setToast("Clear image attachment (Ctrl+X) to answer in text")
					return m, nil
				}
				m.syncQuestionState(snap.PendingInput)
				curQ := m.activeQuestion(snap.PendingInput)
				cmd := m.submitQuestionAnswer(snap.PendingInput, curQ, "", txt)
				m.inputRunes = nil
				m.inputPos = 0
				m.scrollFromBottom = 0
				return m, cmd
			}
			atts := append([]core.Attachment(nil), m.attachments...)
			if m.onRemoteHost() && len(atts) > 0 {
				return m, m.sendRemoteAttachmentsCmd(remoteSendPrompt, m.activeTaskID, txt, atts, "")
			}
			return m.sendPromptText(snap, txt, atts)
		}
		return m, nil

	case "alt+s", "ß":
		if m.hostConnecting != "" {
			m.setToast(fmt.Sprintf("Still connecting to @%s… (Esc to cancel)", m.hostConnecting))
			return m, nil
		}
		if key == "ß" && (len(m.inputRunes) > 0 || (snap.Task.State != core.StateRunning && len(snap.QueuedPrompts) == 0)) {
			m.resetPromptHistory()
			m.insertInputRune('ß')
			return m, nil
		}
		m.resetPromptHistory()
		txt := strings.TrimSpace(string(m.inputRunes))
		if txt != "" || len(m.attachments) > 0 {
			if strings.HasPrefix(txt, "/") && len(m.attachments) == 0 {
				return m, nil
			}
			atts := append([]core.Attachment(nil), m.attachments...)
			if m.onRemoteHost() && len(atts) > 0 {
				return m, m.sendRemoteAttachmentsCmd(remoteSendPromptNow, m.activeTaskID, txt, atts, "")
			}
			if err := m.mgr.SendPromptNowWithAttachments(m.activeTaskID, txt, atts); err != nil {
				m.setErrorToast("Error: " + err.Error())
				return m, nil
			}
			m.inputRunes = nil
			m.inputPos = 0
			m.attachments = nil
			m.clearAttachPreview()
			m.slashCursor = 0
			m.slashHidden = false
			m.scrollFromBottom = 0
			if snap.Live && snap.Task.State == core.StateRunning && (snap.Task.ActiveHarness == core.HarnessAgy || snap.Task.ActiveHarness == core.HarnessClaude) {
				m.setToast("Steering the current turn…")
			}
			return m, nil
		}
		if len(snap.QueuedPrompts) > 0 {
			if err := m.mgr.SendQueuedNow(m.activeTaskID); err != nil {
				m.setErrorToast("Error: " + err.Error())
			} else {
				m.setToast(queuedSendToast(snap))
			}
		}
		return m, nil

	case "ctrl+g":
		if m.hostConnecting != "" {
			m.setToast(fmt.Sprintf("Still connecting to @%s… (Esc to cancel)", m.hostConnecting))
			return m, nil
		}
		m.resetPromptHistory()
		txt := strings.TrimSpace(string(m.inputRunes))
		if txt != "" || len(m.attachments) > 0 {
			atts := append([]core.Attachment(nil), m.attachments...)
			harness := snap.Task.ActiveHarness
			prompt := txt
			if h, p, ok := manager.ParseSubagentCommand(txt, harness); ok {
				harness, prompt = h, p
			}
			if prompt == "" && len(atts) == 0 {
				m.setToast("Usage: type a prompt and press Ctrl+G (or /sub <prompt>)")
				return m, nil
			}
			if m.onRemoteHost() && len(atts) > 0 {
				return m, m.sendRemoteAttachmentsCmd(remoteSendSideSubagent, m.activeTaskID, prompt, atts, harness)
			}
			return m, m.spawnLocalSideSubagent(snap, harness, prompt, atts)
		}
		if len(snap.QueuedPrompts) > 0 {
			id := lastQueuedID(snap)
			if id == "" {
				m.setErrorToast("Moving a queued prompt requires an updated dxh server")
				return m, nil
			}
			child, err := m.mgr.MoveQueuedPromptToSubagent(backend.QueueSelection{TaskID: m.activeTaskID, PromptID: id})
			if err != nil {
				m.setErrorToast("Sub-agent error: " + err.Error())
				return m, nil
			}
			m.setToastFor(fmt.Sprintf("⑂ Moved queued prompt to side sub-agent %q (%s)", truncateDisplay(child.Name, 32), child.Harness), 5*time.Second)
			return m, nil
		}
		m.setToast("Type a prompt and press Ctrl+G (or /sub <prompt>) to run it in a side sub-agent")
		return m, nil

	case "ctrl+x":
		if len(m.attachments) > 0 {
			m.attachments = nil
			m.clearAttachPreview()
			m.setToast("Cleared attached images")
		} else if len(snap.QueuedPrompts) > 0 {
			if qTxt, qAtts, ok := m.takeLastQueued(snap, false); ok {
				preview := formatQueuedCancelPreview(qTxt, qAtts)
				remaining := max(0, len(snap.QueuedPrompts)-1)
				if remaining > 0 {
					m.setToast(fmt.Sprintf("Cancelled queued #%d (%s) · %d left", len(snap.QueuedPrompts), preview, remaining))
				} else {
					m.setToast(fmt.Sprintf("Cancelled queued (%s)", preview))
				}
			}
		}
		return m, nil

	case "backspace":
		if m.inputPos > 0 {
			m.resetPromptHistory()
			m.inputRunes = append(m.inputRunes[:m.inputPos-1], m.inputRunes[m.inputPos:]...)
			m.inputPos--
			m.noteTypingActivity(0.05)
			m.slashCursor = 0
			m.slashHidden = false
			m.mentionCursor = 0
			m.mentionHidden = false
		} else if len(m.inputRunes) == 0 && len(m.attachments) > 0 {
			m.attachments = m.attachments[:len(m.attachments)-1]
			if len(m.attachments) == 0 {
				m.clearAttachPreview()
			}
		} else if len(m.inputRunes) == 0 && len(snap.QueuedPrompts) > 0 {
			if qTxt, qAtts, ok := m.takeLastQueued(snap, true); ok {
				m.inputRunes = []rune(qTxt)
				m.inputPos = len(m.inputRunes)
				m.attachments = qAtts
				m.setToast("Pulled queued message back into composer")
			}
		}
		return m, nil

	case "home", "ctrl+a":
		if len(m.inputRunes) == 0 {
			if m.jumpToNeedsInput() {
				return m, nil
			}
		}
		m.inputPos = 0
		return m, nil
	}
	if m.editComposerKey(key) {
		return m, nil
	}

	if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
		return m, m.typeChatRunes(msg.Runes, snap.Task.Cwd)
	}
	return m, nil
}

func (m *Model) sendPromptText(snap manager.TaskSnapshot, txt string, atts []core.Attachment) (tea.Model, tea.Cmd) {
	m.inputRunes = nil
	m.inputPos = 0
	m.attachments = nil
	m.clearAttachPreview()
	m.slashCursor = 0
	m.slashHidden = false
	m.scrollFromBottom = 0
	// Support direct cross-session relay via "@session-name message"
	if len(atts) == 0 && strings.HasPrefix(txt, "@") {
		parts := strings.SplitN(txt[1:], " ", 2)
		if len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
			if target, ok := m.mgr.FindTaskByNameOrID(parts[0]); ok && target.ID != m.activeTaskID {
				fromName := snap.Task.Name
				msgBody := strings.TrimSpace(parts[1])
				m.setToast(fmt.Sprintf("→ Sending to %s [%s]…", target.Name, target.ActiveHarness))
				m.triggerPixelSendEvent()
				return m, m.sendAgentMessageCmd(fromName, target, msgBody, txt)
			}
		}
	}
	force := m.confirmForceID == m.activeTaskID && m.confirmForceTxt == txt && len(m.confirmForceAtts) == len(atts)
	m.confirmForceID = ""
	m.confirmForceTxt = ""
	m.confirmForceAtts = nil

	var sendErr error
	if force {
		sendErr = m.mgr.SendPromptForceWithAttachments(m.activeTaskID, txt, atts)
	} else {
		sendErr = m.mgr.SendPromptWithAttachments(m.activeTaskID, txt, atts)
	}
	if errors.Is(sendErr, manager.ErrExternalSessionActive) {
		m.inputRunes = []rune(txt)
		m.inputPos = len(m.inputRunes)
		m.attachments = atts
		m.confirmForceID = m.activeTaskID
		m.confirmForceTxt = txt
		m.confirmForceAtts = atts
		m.setToast(fmt.Sprintf("⚠ Active in another %s process — press Enter again to force send", snap.Task.ActiveHarness))
		return m, nil
	}
	if backend.IsConnectionError(sendErr) || errors.Is(sendErr, backend.ErrUnknownOutcome) {
		m.inputRunes = []rune(txt)
		m.inputPos = len(m.inputRunes)
		m.attachments = atts
		if errors.Is(sendErr, backend.ErrReconnecting) {
			m.setErrorToast("Not connected to the dxh server: reconnecting. Your message is kept.")
		} else {
			m.setErrorToast("Lost the dxh server while sending: the message may have been sent. It's kept here; check before sending again.")
		}
		return m, nil
	}
	if errors.Is(sendErr, backend.ErrOverloaded) {
		m.inputRunes = []rune(txt)
		m.inputPos = len(m.inputRunes)
		m.attachments = atts
		m.setErrorToast(sendErr.Error())
		return m, nil
	}
	if errors.Is(sendErr, manager.ErrDraining) {
		m.inputRunes = []rune(txt)
		m.inputPos = len(m.inputRunes)
		m.attachments = atts
		m.draining = m.mgr.Draining()
		m.setErrorToast(drainRefusal(m.draining))
		return m, nil
	}
	if sendErr != nil {
		// Restore the composer on every refusal/error so the user's message is never lost.
		m.inputRunes = []rune(txt)
		m.inputPos = len(m.inputRunes)
		m.attachments = atts
		m.setErrorToast("Error: " + sendErr.Error())
	} else {
		m.triggerPixelSendEvent()
	}
	return m, nil
}

func (m *Model) spawnLocalSideSubagent(_ manager.TaskSnapshot, harness core.Harness, prompt string, atts []core.Attachment) tea.Cmd {
	if !m.harnessInstalled(harness) {
		m.setErrorToast(harnessNotInstalledHint(harness, "pick another harness"))
		return nil
	}
	child, err := m.mgr.SpawnSideSubagent(m.activeTaskID, harness, prompt, atts)
	if err != nil {
		m.setErrorToast("Sub-agent error: " + err.Error())
		return nil
	}
	m.inputRunes = nil
	m.inputPos = 0
	m.attachments = nil
	m.slashCursor = 0
	m.slashHidden = false
	m.setToastFor(fmt.Sprintf("⑂ Running in side sub-agent %q (%s) — watch in sub-agent dock", truncateDisplay(child.Name, 32), child.ActiveHarness), 5*time.Second)
	return nil
}

func (m *Model) startNoteFloatDeleteConfirm(item core.ParkedItem) {
	if item.ID == "" {
		return
	}
	m.hqSideTab = hqTabNotes
	m.focusHQSide()
	m.noteDelConfirmID = item.ID
	m.noteDelConfirmTitle = item.Title
	m.noteDelConfirmKind = item.Kind
}

func (m *Model) cancelNoteFloatDelete() {
	m.noteDelConfirmID = ""
	m.noteDelConfirmTitle = ""
	m.noteDelConfirmKind = ""
}

func (m *Model) confirmNoteFloatDelete() {
	id := m.noteDelConfirmID
	title := m.noteDelConfirmTitle
	kind := m.noteDelConfirmKind
	m.cancelNoteFloatDelete()
	if id == "" {
		return
	}
	if err := m.mgr.DeleteParked(id); err != nil {
		m.setErrorToast(err.Error())
		return
	}
	if kind == "note" {
		m.setToast("Removed note " + title)
	} else {
		m.setToast("Removed parked discussion " + title)
	}
	if !m.hqShowTabs && len(m.hqProjectNotes(m.activeTaskCwd())) == 0 {
		m.blurHQSide()
	}
}

func (m *Model) updateNoteDeleteConfirm(key string) (tea.Model, tea.Cmd) {
	switch strings.ToLower(key) {
	case "ctrl+c":
		return m.onChatCtrlCIdle()
	case "y", "enter":
		m.confirmNoteFloatDelete()
	case "n", "esc", "left", "h":
		m.cancelNoteFloatDelete()
	}
	return m, nil
}

func isBuiltinSlashCommand(name string) bool {
	if name == "catalog" || name == "parked" || name == "notes" || name == "draft" || name == "limits" || name == "quota" || name == "skill" || name == "themes" || name == "self-update" || name == "remote" || name == "server" || name == "parallel" || name == "side" || name == "permissions" || name == "perms" || name == "local" || name == "back" || name == "pull" || name == "switch" {
		return true
	}
	for _, c := range slashCommands {
		if c.Name == name {
			return true
		}
	}
	return false
}

func (m *Model) launchNativeCLI(taskID string) tea.Cmd {
	m.clearHover()
	h, sid, cwd, err := m.mgr.DetachForNative(taskID)
	if err != nil {
		m.setErrorToast("Native CLI error: " + err.Error())
		return nil
	}
	cmd, err := adapter.NativeResumeCommand(h, sid, cwd)
	if err != nil {
		m.setErrorToast("Native CLI error: " + err.Error())
		return nil
	}
	if cmd.Stdout == nil {
		cmd.Stdout = os.Stdout
	}
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		return nativeExitMsg{err: err}
	})
}

func (m *Model) setPointerHover(active bool) {
	if m.hoverPointer == active {
		return
	}
	m.hoverPointer = active
	if active {
		writePointerShape("pointer")
	} else {
		writePointerShape("")
	}
}

func (m *Model) clearHover() {
	m.hoverLinkURL = ""
	m.hoverLinkX = -1
	m.hoverLinkY = -1
	m.pixelHovered = false
	m.hqHoverKey = ""
	m.setPointerHover(false)
}

func (m *Model) updateMouseHover(x, y int) {
	m.pixelHovered = m.pixelCanvasHit(x, y)
	m.hqHoverKey = ""
	wantPointer := m.pixelHovered
	hoverURL := ""

	// 1. Check rendered OSC 8 hyperlink under the pointer (works in both Catalog Peek and Chat).
	if y >= 0 && y < len(m.lastFrameLines) {
		if linkURL, ok := extractOSC8LinkAt(m.lastFrameLines[y], x); ok {
			wantPointer = true
			hoverURL = linkURL
		}
	}

	if m.mode == modeChat {
		wantPointer = m.updateHQMouseHover(x, y) || wantPointer
	}

	// 2. Check clickable TUI controls (Catalog folder tabs, Chat question options, floating sidebar).
	if !wantPointer {
		switch m.mode {
		case modeCatalog:
			if y == 1 {
				for _, hit := range m.folderTabHits {
					if x >= hit.xStart && x <= hit.xEnd {
						wantPointer = true
						break
					}
				}
			}
		case modeChat, modeParked:
			if m.noteDelConfirmID != "" && ((m.noteDelYesY >= 0 && y == m.noteDelYesY && x >= m.noteDelYesXStart && x <= m.noteDelYesXEnd) || (m.noteDelNoY >= 0 && y == m.noteDelNoY && x >= m.noteDelNoXStart && x <= m.noteDelNoXEnd)) {
				wantPointer = true
			} else if m.tipEndY >= m.tipTopY && m.tipEndX >= m.tipX && x >= m.tipX && x <= m.tipEndX && y >= m.tipTopY && y <= m.tipEndY {
				wantPointer = true
			} else if m.mode == modeChat {
				if !wantPointer && m.stickyPromptY >= 0 && y == m.stickyPromptY && x >= m.stickyPromptStartX && x <= m.stickyPromptHideEndX {
					wantPointer = true
				}
				if !wantPointer && m.olderHistoryBannerY >= 0 && y == m.olderHistoryBannerY {
					wantPointer = true
				}
				if !wantPointer && m.dockEndY >= m.dockTopY && y >= m.dockTopY && y <= m.dockEndY {
					wantPointer = true
				}
				for _, hit := range m.qOptHits {
					if y >= hit.yStart && y <= hit.yEnd {
						wantPointer = true
						break
					}
				}
			} else if m.mode == modeDockInspect {
				for _, hit := range m.dockPanelRowHits {
					if y == hit.y {
						wantPointer = true
						break
					}
				}
			}
		}
	}

	if hoverURL != "" {
		m.hoverLinkURL = hoverURL
		m.hoverLinkX = x
		m.hoverLinkY = y
	} else {
		m.hoverLinkURL = ""
		m.hoverLinkX = -1
		m.hoverLinkY = -1
	}
	m.setPointerHover(wantPointer)
}

// --- Rendering ---

func (m *Model) View() string {
	if m.width <= 0 || m.height <= 0 {
		return ""
	}
	if m.artifacts != nil {
		return m.artifacts.view(m.width, m.height)
	}
	if m.mouseMotionNoop && m.lastFrameRaw != "" {
		m.mouseMotionNoop = false
		return m.lastFrameRaw
	}
	if m.onRemoteHost() && m.remoteReconnectWarming {
		if m.lastFrameRaw != "" {
			return m.lastFrameRaw
		}
		return styleDim.Render(" ⟳ Reconnected to @" + m.activeHostName() + " — syncing… ")
	}
	var out string
	switch m.mode {
	case modeHQHistory:
		out = m.viewHQHistory()
	case modeCatalog:
		out = m.viewCatalog()
	case modeCatalogAssistant:
		if m.catalogAsking {
			out = m.viewCatalog()
		} else {
			out = m.viewCatalogAssistant(m.width, m.height)
		}
	case modeConnectionPicker:
		out = m.viewConnectionPicker()
	case modeChat:
		origScene, origOff, origMono := m.pixelScene, m.pixelArtOff, m.pixelMono
		if pScene, pOff, pMono, ok := m.pixelPreviewState(); ok {
			m.pixelScene, m.pixelArtOff, m.pixelMono, m.pixelPreviewing = pScene, pOff, pMono, true
		}
		out = m.composeWarp(m.viewChat())
		m.pixelScene, m.pixelArtOff, m.pixelMono, m.pixelPreviewing = origScene, origOff, origMono, false
	default:
		// All secondary actions (new, model, switch, rename, kill, help, parked) render
		// as borderless inline panels below the active view (no centered popups).
		if m.prevMode == modeChat && m.activeTaskID != "" {
			out = m.viewChat()
		} else {
			out = m.viewCatalog()
		}
	}
	if m.quickSwitch.open {
		out = m.overlayQuickSwitch(out)
	}
	lines := strings.Split(out, "\n")
	if since, cut := m.cutOff(); cut && len(lines) > 0 {
		lines[0] = reconnectBanner(since, m.width)
		out = strings.Join(lines, "\n")
	} else if m.draining != "" && len(lines) > 0 {
		lines[0] = drainBanner(m.draining, m.width)
		out = strings.Join(lines, "\n")
	}
	if m.hoverLinkURL != "" && m.hoverLinkY >= 0 && m.hoverLinkY < len(lines) {
		if u, ok := extractOSC8LinkAt(lines[m.hoverLinkY], m.hoverLinkX); ok && u == m.hoverLinkURL {
			lines[m.hoverLinkY] = highlightOSC8LinkAt(lines[m.hoverLinkY], m.hoverLinkX)
			out = strings.Join(lines, "\n")
		}
	}
	m.lastFrameRaw = out
	m.lastFrameLines = lines
	return out
}

func (m *Model) viewChat() string {
	m.clearPixelCanvasRect()
	knownRev := uint64(0)
	if m.tlCache.valid && m.tlCache.key.taskID == m.activeTaskID {
		knownRev = m.tlCache.key.timelineRev
	}
	snap, ok := m.mgr.SnapshotIfTimelineChanged(m.activeTaskID, knownRev)
	if !ok {
		return m.viewCatalog()
	}
	return m.renderChat(snap)
}

func (m *Model) renderChat(snap manager.TaskSnapshot) string {
	spin := m.spinTick()
	return strings.Join(m.renderChatMainPane(snap, m.width, spin), "\n")
}

// clipANSIWidth truncates an ANSI-styled string to at most maxCols visual cells,
// preserving CSI & OSC escape sequences verbatim and cleanly closing any open SGR/OSC8 state.
func clipANSIWidth(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= maxCols {
		return s
	}
	var b strings.Builder
	cols := 0
	sawCSI := false
	inOSC8 := false
	for i := 0; i < len(s); {
		if s[i] == '\x1b' && i+1 < len(s) {
			if s[i+1] == '[' {
				j := i + 2
				for j < len(s) && !((s[j] >= 'A' && s[j] <= 'Z') || (s[j] >= 'a' && s[j] <= 'z')) {
					j++
				}
				if j < len(s) {
					j++
				}
				b.WriteString(s[i:j])
				sawCSI = true
				i = j
				continue
			}
			if s[i+1] == ']' {
				j := i + 2
				endContent := j
				for j < len(s) {
					if s[j] == '\x07' {
						endContent = j
						j++
						break
					}
					if s[j] == '\x1b' && j+1 < len(s) && s[j+1] == '\\' {
						endContent = j
						j += 2
						break
					}
					j++
				}
				osc := s[i+2 : endContent]
				if strings.HasPrefix(osc, "8;") {
					if semi := strings.IndexByte(osc[2:], ';'); semi >= 0 {
						inOSC8 = osc[2+semi+1:] != ""
					}
				}
				b.WriteString(s[i:j])
				i = j
				continue
			}
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		rw := lipgloss.Width(string(r))
		if cols+rw > maxCols {
			break
		}
		b.WriteRune(r)
		cols += rw
		i += sz
	}
	if inOSC8 {
		b.WriteString("\x1b]8;;\x1b\\")
	}
	if sawCSI {
		b.WriteString("\x1b[0m")
	}
	return b.String()
}

func overlayRightBox(baseLine string, overlayX int, boxLine string, totalWidth int) string {
	// Keep 1 column of blank breathing room to the left of the floating box so prose
	// never touches its border directly.
	clipW := max(0, overlayX-1)
	left := clipANSIWidth(baseLine, clipW)
	leftW := lipgloss.Width(left)
	if leftW < overlayX {
		left += strings.Repeat(" ", overlayX-leftW)
	}
	combined := left + boxLine
	if rem := totalWidth - lipgloss.Width(combined); rem > 0 {
		combined += strings.Repeat(" ", rem)
	}
	return combined
}

func harnessDisplayName(h core.Harness) string {
	switch h {
	case core.HarnessAgy:
		return "antigravity"
	case core.HarnessCodex:
		return "codex"
	case core.HarnessClaude:
		return "claude"
	default:
		return string(h)
	}
}

func shortHarnessTag(h core.Harness) string {
	switch h {
	case core.HarnessAgy:
		return "agy"
	case core.HarnessCodex:
		return "cdx"
	case core.HarnessClaude:
		return "cld"
	default:
		return string(h)
	}
}

func padStyledWidth(s string, width int) string {
	w := lipgloss.Width(s)
	if w < width {
		return s + strings.Repeat(" ", width-w)
	}
	return s
}

func (m *Model) renderChatMainPane(snap manager.TaskSnapshot, paneWidth int, spin string) []string {
	m.clearHQHitboxes()
	var side chatSidePanel
	if m.inSessionChat() && m.showSidebar {
		side = m.chatSidePanel(snap)
		m.chooseChatSideTab(side)
	}
	header := m.renderHeader(paneWidth)
	topDivider := styleDivider.Render(strings.Repeat("─", paneWidth))

	var inputBoxLines []string
	m.qOptHits = nil
	if snap.PendingInput != nil {
		inputBoxLines = strings.Split(m.renderPendingInputBox(snap.PendingInput, paneWidth), "\n")
	}

	m.btwBoxTopY = -1
	m.btwBoxEndY = -1
	m.peerCardTopY = -1
	m.peerCardEndY = -1

	m.shellBoxTopY = -1
	m.shellBoxEndY = -1
	m.resetAttachPreviewHitboxes()

	var reloadBoxLines []string
	if m.reloadConfirmPending {
		reloadBoxLines = m.renderReloadConfirmBox(paneWidth)
	}

	var superviseLines []string
	if m.mode == modeSupervise {
		superviseLines = m.renderSuperviseForm(paneWidth)
	} else {
		superviseLines = m.renderSuperviseLine(snap, paneWidth, spin)
	}

	composerLines := m.renderComposer(snap, paneWidth)
	if m.voice != nil {
		m.voice.barY = -1
		vBar := m.renderVoiceBar(paneWidth, spin)
		if vBar != "" {
			if len(m.inputRunes) == 0 {
				composerLines = []string{vBar}
			} else {
				composerLines = append(composerLines, vBar)
			}
		}
	}
	maxQueuedRows := min(6, max(1, m.height/4))
	queuedLines := renderQueuedLines(snap, paneWidth, maxQueuedRows)
	var attachLine string
	if len(m.attachments) > 0 {
		attachLine = m.renderAttachmentLine(paneWidth)
	}
	attachRows := 0
	if attachLine != "" {
		attachRows = 1
	}

	// Rows an inline panel or result card below the composer may use without pushing the header off-screen.
	aboveComposerRows := 2 + len(inputBoxLines) + len(reloadBoxLines) + len(queuedLines) + len(superviseLines) + attachRows + 1 + len(composerLines) + 1
	m.dockPanelRowHits = nil
	m.inlinePanelMaxRows = m.height - (aboveComposerRows + 3)
	belowComposerLines := m.renderActiveInlinePanel(paneWidth)
	m.inlinePanelMaxRows = 0
	belowCardKind := ""
	if len(belowComposerLines) == 0 && m.inSessionChat() {
		input := string(m.inputRunes)
		if active, prefix, matches := slashDropdownStateIn(input, m.chatSlashCommands()); active && !m.slashHidden {
			cur := min(m.slashCursor, max(0, len(matches)-1))
			belowComposerLines = renderSlashDropdown(prefix, matches, cur, string(snap.Task.ActiveHarness), paneWidth)
		} else if argActive, argCmd, argQuery, argOpts := m.slashArgDropdown(input); argActive && !m.slashHidden && len(argOpts) > 0 {
			cur := min(m.slashCursor, len(argOpts)-1)
			belowComposerLines = renderSlashArgDropdown(argCmd, argQuery, argOpts, cur, paneWidth, m.spinnerIdx+spinnerLap*len(spinnerFrames))
		} else if mActive, _, mQuery, mMatches, mLoading := m.mentionDropdownState(snap); mActive {
			cur := min(m.mentionCursor, max(0, len(mMatches)-1))
			belowComposerLines = renderMentionDropdown(mQuery, mMatches, cur, mLoading, paneWidth)
		} else if argActive, argCmd, argQuery, argOpts := m.slashArgDropdown(input); argActive && !m.slashHidden {
			belowComposerLines = renderSlashArgDropdown(argCmd, argQuery, argOpts, 0, paneWidth, m.spinnerIdx+spinnerLap*len(spinnerFrames))
		} else if st := m.activeShell(); m.mode == modeChat && st != nil && st.Visible && (st.Focused || m.lastBelowCard != "btw" || !m.btwCardOpen()) {
			availBelow := m.height - aboveComposerRows - 4
			maxShellBody := max(2, min(m.shellBodyRows(), availBelow-1))
			belowComposerLines = renderShellCard(st, paneWidth, maxShellBody, spin)
			belowCardKind = "shell"
		} else if m.peerCard != nil && m.peerCard.Visible {
			availBelow := m.height - aboveComposerRows - 4
			maxPeerBody := max(2, min(14, availBelow-2))
			belowComposerLines = renderPeerCard(m.peerCard, paneWidth, maxPeerBody, spin)
			belowCardKind = "peer"
		} else if st := m.activeBtw(); st != nil && st.Visible {
			availBelow := m.height - aboveComposerRows - 4
			maxBtwBody := max(2, min(12, availBelow-3))
			belowComposerLines = renderBtwBox(st, paneWidth, maxBtwBody, spin)
			belowCardKind = "btw"
		}
	}
	m.belowCardShown = belowCardKind

	footer := m.renderChatFooter(snap, paneWidth, spin)
	// Keep the 1-line status footer visible beneath persistent /peer and /btw cards too.
	showFooter := len(belowComposerLines) == 0 || (belowCardKind != "" && m.height >= 14)
	footerPadBottom := len(belowComposerLines) == 0 && m.height >= 12

	// 2 (header + topDivider) + inputBox + reloadBox + queued + attach + 1 (composerTopRule, which carries the toast) + composer + 1 (composerBottomRule) + belowComposer + subagents + footer (+ bottom padding)
	fixedHeight := aboveComposerRows + len(belowComposerLines)
	if showFooter {
		fixedHeight++
		if footerPadBottom {
			fixedHeight++
		}
	}

	// Status rows go below the composer when an inline card or menu is not using that space.
	childTasks := m.chatChildTasks(snap.Task.ID)
	var dockLines []string
	var dockHits []dockRowHit
	if len(belowComposerLines) == 0 {
		minViewport := max(4, m.height/3)
		// Reserve 1 row for the divider separating the dock from the bottom footer.
		availDock := m.height - fixedHeight - minViewport - 1
		if availDock < 1 {
			availDock = m.height - fixedHeight - 3 - 1
		}
		if availDock >= 1 {
			if ls := m.sessionTerm(snap.Task.ID); ls != nil {
				dockLines = append(dockLines, renderTermDockRow(ls, paneWidth))
			}
			hasSubagents := len(snap.Subagents)+len(childTasks) > 0
			hasBgTasks := len(snap.BgTasks) > 0
			if bgBudget := availDock - len(dockLines); hasBgTasks && bgBudget > 0 {
				if hasSubagents && bgBudget >= 3 && !m.chatSideExpanded(paneWidth, m.height-fixedHeight-bgBudget-1) {
					bgBudget--
				}
				maxBgRows := min(4, bgBudget-1)
				bgStart := len(dockLines)
				bgLines := renderBgTasksTree(snap.BgTasks, paneWidth, spin, maxBgRows)
				if len(bgLines) > 0 {
					dockHits = append(dockHits, dockRowHit{y: bgStart, kind: dockItemBgTask, itemIndex: 0})
					for i := 1; i < len(bgLines); i++ {
						dockHits = append(dockHits, dockRowHit{y: bgStart + i, kind: dockItemBgTask, itemIndex: i - 1})
					}
					dockLines = append(dockLines, bgLines...)
				}
			}
			dockHeight := len(dockLines)
			if dockHeight > 0 {
				dockHeight++ // divider
			}
			topShowsAgents := m.hqSideTab == hqTabTopics && side.visible() &&
				m.chatSideExpanded(paneWidth, m.height-fixedHeight-dockHeight)
			if remSub := availDock - len(dockLines); hasSubagents && remSub >= 1 && !topShowsAgents {
				subStart := len(dockLines)
				subLines, subHits := renderSubagentsDock(snap.Subagents, childTasks, paneWidth, spin, 0, m.currentNow(), len(snap.BgTasks))
				for i := range subHits {
					subHits[i].y += subStart
				}
				dockHits = append(dockHits, subHits...)
				dockLines = append(dockLines, subLines...)
			}
			if len(dockLines) > 0 {
				fixedHeight += len(dockLines) + 1
			}
		}
	}

	var backgroundStatus string
	if len(dockLines) == 0 && snap.Task.State == core.StateIdle &&
		(len(snap.BgTasks) > 0 || (!side.hasTopicsOrAgents() && shouldShowSubagentsDock(snap.Subagents, childTasks))) {
		backgroundStatus = "  " + renderSpinner(spin, snap.Task.ID) + " " + styleThinking.Render(truncateDisplay("Background work running", paneWidth-5))
		fixedHeight++
	}

	viewportHeight := m.height - fixedHeight
	if viewportHeight < 1 {
		viewportHeight = 1
	}

	var proseLines []string
	var proseSels []selLine
	var turnSpans []timelineTurnSpan
	var replyCopies []replyCopyTarget
	var sideOpens []sideOpenTarget
	var tlHash uint64
	if m.historyLoading && snap.TimelineLen == 0 && len(snap.Timeline) == 0 {
		proseLines = []string{"", fmt.Sprintf("  %s %s", renderSpinner(spin, "history"), styleMuted.Render("Loading conversation history…"))}
	} else {
		proseLines = m.renderTimelineCached(snap, paneWidth, spin, m.currentNow())
		turnSpans = m.tlCache.spans
		replyCopies = m.tlCache.copies
		sideOpens = m.tlCache.sideOpens
		proseSels = m.tlCache.sels
		tlHash = m.tlCache.key.timelineHash
	}
	totalLines := len(proseLines)
	if m.suppressNextScrollAnchorTaskID == snap.Task.ID {
		// Older history was prepended above the viewport; keep scrollFromBottom intact
		// so the viewport stays on the exact same line instead of shifting to the top.
		m.suppressNextScrollAnchorTaskID = ""
	} else if m.scrollAnchorTaskID == snap.Task.ID && m.scrollAnchorWidth == paneWidth {
		if m.scrollFromBottom > 0 {
			if totalLines > m.scrollAnchorTotal {
				delta := totalLines - m.scrollAnchorTotal
				m.scrollFromBottom += delta
				m.scrollUnreadLines += delta
				m.scrollHasNewContent = true
			} else if tlHash != m.scrollAnchorHash {
				m.scrollHasNewContent = true
			}
		}
	} else {
		m.scrollUnreadLines = 0
		m.scrollHasNewContent = false
	}
	m.scrollAnchorTaskID = snap.Task.ID
	m.scrollAnchorWidth = paneWidth
	m.scrollAnchorTotal = totalLines
	m.scrollAnchorHash = tlHash

	if j := m.catalogJump; j.taskID == snap.Task.ID && j.anchor != "" {
		for i := len(turnSpans) - 1; i >= 0; i-- {
			if turnSpans[i].prompt == j.anchor {
				m.scrollFromBottom = max(0, totalLines-viewportHeight-turnSpans[i].headerLine)
				m.catalogJump = catalogSourceJump{}
				break
			}
		}
		if !m.historyLoading && m.catalogJump.anchor != "" {
			m.catalogJump = catalogSourceJump{}
			m.setToast("Opened source session · cited turn is outside the loaded view")
		}
	}

	visibleProse := sliceViewport(proseLines, viewportHeight, &m.scrollFromBottom)
	if m.scrollFromBottom == 0 {
		m.scrollUnreadLines = 0
		m.scrollHasNewContent = false
	}
	m.stickyPromptY = -1
	m.olderHistoryBannerY = -1
	topIdx := 0
	if totalLines > viewportHeight {
		topIdx = (totalLines - m.scrollFromBottom) - viewportHeight
		if topIdx < 0 {
			topIdx = 0
		}
	}
	hasStickyHeader := false
	if !m.hideStickyPrompt && totalLines > viewportHeight && viewportHeight >= 6 {
		if sp, ok := findStickyTurnSpan(turnSpans, topIdx); ok {
			maxRight := 0
			if (side.visible() || m.hqSideFocused) && m.chatSideExpanded(paneWidth, viewportHeight) {
				maxRight = max(0, paneWidth-chatSideWidth(paneWidth)-2)
			}
			if stickyLn, sepLn, sX, eX, hX, hEndX := renderStickyPromptLine(sp, paneWidth, maxRight); stickyLn != "" {
				pinned := make([]string, len(visibleProse))
				copy(pinned, visibleProse)
				pinned[0] = stickyLn
				if len(pinned) >= 2 && sepLn != "" {
					pinned[1] = sepLn
				}
				visibleProse = pinned
				hasStickyHeader = true
				m.stickyPromptY = 2
				m.stickyPromptStartX = sX
				m.stickyPromptEndX = eX
				m.stickyPromptHideX = hX
				m.stickyPromptHideEndX = hEndX
				m.stickyPromptTargetLn = sp.headerLine
				m.stickyPromptTotalLn = totalLines
				m.stickyPromptViewH = viewportHeight
			}
		}
	}
	if snap.HasOlderHistory && !(m.olderHistoryLoading && m.olderHistoryTaskID == snap.Task.ID) && !hasStickyHeader && topIdx <= 1 {
		m.olderHistoryBannerY = 2 + (1 - topIdx)
	}
	visibleProse = applyTurnGutter(visibleProse, turnSpans, topIdx, paneWidth, hasStickyHeader)
	m.replyCopyHits = replyCopyHitsFor(visibleProse, replyCopies, topIdx, hasStickyHeader)
	m.sideOpenHits = sideOpenHitsFor(len(visibleProse), sideOpens, topIdx, hasStickyHeader)
	m.chatViewLines, m.chatViewSels = proseLines, proseSels
	m.chatViewTop, m.chatViewRows, m.chatViewSticky = topIdx, len(visibleProse), hasStickyHeader
	m.chatViewShift = 0
	if _, _, ok := m.selectionRange(snap.Task.ID); ok {
		visibleProse = append([]string(nil), visibleProse...) // the cache's lines stay unmarked
		m.highlightSelection(visibleProse, topIdx, snap.Task.ID, hasStickyHeader)
	}
	composerTopRule := m.renderBottomDivider(paneWidth)
	plainDivider := styleDivider.Render(strings.Repeat("─", paneWidth))
	composerBottomRule := plainDivider
	if snap.Task.State == core.StateRunning {
		var hint string
		if len(m.inputRunes) > 0 && m.inputRunes[0] != '/' && m.inputRunes[0] != '!' {
			fullHint := " " + styleKeyHint.Render("Enter") + styleDim.Render(" queue · ") + styleKeyHint.Render("Ctrl+G") + styleDim.Render(" side /sub · ") + styleKeyHint.Render("Ctrl+C") + styleDim.Render(" cancel ")
			shortHint := " " + styleKeyHint.Render("Enter") + styleDim.Render(" queue · ") + styleKeyHint.Render("Ctrl+C") + styleDim.Render(" cancel ")
			if lipgloss.Width(fullHint)+4 < paneWidth {
				hint = fullHint
			} else if lipgloss.Width(shortHint)+4 < paneWidth {
				hint = shortHint
			}
		} else {
			cancelHint := " " + styleKeyHint.Render("Ctrl+C") + styleDim.Render(" cancel ")
			if lipgloss.Width(cancelHint)+4 < paneWidth {
				hint = cancelHint
			}
		}
		if hint != "" {
			hintW := lipgloss.Width(hint)
			composerBottomRule = styleDivider.Render("──") + hint + styleDivider.Render(strings.Repeat("─", paneWidth-2-hintW))
		}
	}

	out := make([]string, 0, m.height)
	out = append(out, header)
	out = append(out, topDivider)
	out = append(out, visibleProse...)
	m.chatProseEndY = len(out) - 1
	if len(inputBoxLines) > 0 {
		inputBoxTopY := len(out)
		for i := range m.qOptHits {
			// +1 accounts for the rounded top border row of styleInputBox.
			m.qOptHits[i].yStart += inputBoxTopY + 1
			m.qOptHits[i].yEnd += inputBoxTopY + 1
		}
		out = append(out, inputBoxLines...)
	}
	if len(reloadBoxLines) > 0 {
		out = append(out, reloadBoxLines...)
	}
	if len(queuedLines) > 0 {
		out = append(out, queuedLines...)
	}
	if attachLine != "" {
		m.attachPreview.lineY = len(out)
		out = append(out, attachLine)
	}
	if backgroundStatus != "" {
		out = append(out, backgroundStatus)
	}
	out = append(out, superviseLines...)
	m.chatComposerTopY = len(out)
	out = append(out, composerTopRule)
	out = append(out, composerLines...)
	if m.voice != nil && len(composerLines) > 0 {
		m.voice.barY = len(out) - 1
	}
	out = append(out, composerBottomRule)
	m.dockTopY, m.dockEndY = 0, -1
	m.dockRowHits = nil
	if len(belowComposerLines) > 0 {
		switch belowCardKind {
		case "shell":
			m.shellBoxTopY = len(out)
			out = append(out, belowComposerLines...)
			m.shellBoxEndY = len(out) - 1
		case "btw":
			m.btwBoxTopY = len(out)
			out = append(out, belowComposerLines...)
			m.btwBoxEndY = len(out) - 1
		case "peer":
			m.peerCardTopY = len(out)
			out = append(out, belowComposerLines...)
			m.peerCardEndY = len(out) - 1
		default:
			m.cronForm.topY = len(out)
			if m.mode == modeDockInspect {
				panelTopY := len(out)
				for i := range m.dockPanelRowHits {
					m.dockPanelRowHits[i].y += panelTopY
				}
			}
			out = append(out, belowComposerLines...)
		}
		if showFooter {
			out = append(out, footer)
		}
	} else {
		if len(dockLines) > 0 {
			m.dockTopY = len(out)
			for i := range dockHits {
				dockHits[i].y += m.dockTopY
			}
			m.dockRowHits = dockHits
			out = append(out, dockLines...)
			m.dockEndY = len(out) - 1
			out = append(out, plainDivider)
		}
		out = append(out, footer)
		if footerPadBottom {
			out = append(out, "")
		}
	}

	if len(out) > m.height {
		trim := len(out) - m.height
		out = out[trim:]
		shiftY := func(y *int) {
			if *y >= 0 {
				*y -= trim
				if *y < 0 {
					*y = -1
				}
			}
		}
		// A box whose top went off screen keeps its visible rows (top 0), so the wheel still
		// scrolls it; one that went off entirely has none.
		shiftBox := func(top, end *int) {
			shiftY(top)
			shiftY(end)
			if *top < 0 && *end >= 0 {
				*top = 0
			}
		}
		m.chatViewShift = trim
		shiftY(&m.chatProseEndY)
		shiftY(&m.chatComposerTopY)
		shiftY(&m.stickyPromptY)
		shiftY(&m.olderHistoryBannerY)
		m.cronForm.topY -= trim
		shiftBox(&m.btwBoxTopY, &m.btwBoxEndY)
		shiftBox(&m.peerCardTopY, &m.peerCardEndY)
		shiftBox(&m.shellBoxTopY, &m.shellBoxEndY)
		shiftY(&m.attachPreview.lineY)
		if m.voice != nil {
			shiftY(&m.voice.barY)
		}
		if m.dockEndY >= m.dockTopY {
			m.dockTopY -= trim
			m.dockEndY -= trim
			if m.dockEndY < 0 {
				m.dockTopY, m.dockEndY = 0, -1
			}
		}
		for i := range m.dockRowHits {
			m.dockRowHits[i].y -= trim
		}
		for i := range m.dockPanelRowHits {
			m.dockPanelRowHits[i].y -= trim
		}
		for i := range m.qOptHits {
			m.qOptHits[i].yStart -= trim
			m.qOptHits[i].yEnd -= trim
		}
		for i := range m.replyCopyHits {
			m.replyCopyHits[i].y -= trim
		}
		for i := range m.sideOpenHits {
			m.sideOpenHits[i].y -= trim
		}
	}
	if m.inSessionChat() {
		m.overlayChatSide(out, snap, side, paneWidth, spin)
	}
	return out
}

type linkOpenedMsg struct {
	label string
	err   error
}

// openClickedLinkCmd opens web URLs and direct stat hits synchronously (zero lag) and
// runs slow repo WalkDir fallback asynchronously so Bubble Tea's UI loop never freezes.
func (m *Model) openClickedLinkCmd(linkURL, cwd string) tea.Cmd {
	if strings.HasPrefix(linkURL, sentAttachmentLinkPrefix) {
		return m.openSentAttachment(m.activeTaskID, linkURL)
	}
	if strings.HasPrefix(linkURL, core.ArtifactPrefix) {
		return m.openArtifact(m.activeTaskID, linkURL)
	}
	resolved, needsWalk := resolveClickedLinkFast(linkURL, cwd)
	if !needsWalk {
		if lbl, err := openLink(resolved); err != nil {
			m.setErrorToast("Open error: " + err.Error())
		} else {
			m.setToast("↗ Opened " + truncateDisplay(lbl, 36))
		}
		return nil
	}
	return func() tea.Msg {
		lbl, err := openLink(resolveClickedLink(linkURL, cwd))
		return linkOpenedMsg{label: lbl, err: err}
	}
}

// renderHeader shows the calm global fleet status bar at the top of Chat
// (while session name, folder, harness, and model sit directly below the composer).
func (m *Model) renderHeader(width int) string {
	var badges []string
	// Derive header counts from the incrementally cached session list instead of firing a
	// separate Counts RPC on every streaming event.
	needs, running, total := countsFromSnapshots(m.mgr.SortedSnapshots())
	back := "← catalog"
	remote := m.onRemoteHost()
	inWorker := m.inChildWorker()
	if inWorker {
		back = "Esc main · → focus"
	}
	if remote {
		if m.hostReturnMode == modeChat && m.hostReturnCatalogKey == "" {
			back = "Esc back"
		}
	} else {
		if rb := m.remoteHeaderBadge(); rb != "" {
			badges = append(badges, rb)
		}
	}
	if needs > 0 {
		badges = append(badges, stateIcon(spinBlocked, nil)+styleWarnBadge.Render(fmt.Sprintf(" %d waiting", needs)))
	}
	if running > 0 {
		badges = append(badges, renderSpinner(m.spinTick(), "running")+styleRunBadge.Render(fmt.Sprintf(" %d running", running)))
	}
	if width >= 84 && !remote && !inWorker {
		back = fmt.Sprintf("%d active · %s", total, back)
	}
	badges = append(badges, styleMuted.Render(back))
	right := strings.Join(badges, styleDim.Render(" · ")) + " "
	rightW := lipgloss.Width(right)

	var left string
	if remote && m.activeHost.Name != "" {
		// The DXH version belongs to the viewer. Keep it and the host visible
		// even when update notices or fleet counts would crowd them out.
		left = " " + renderBrandTitle()
		host := "@" + strings.Join(strings.Fields(m.activeHost.Name), " ")
		hostWidth := width - rightW - lipgloss.Width(left) - 4
		if hostWidth < min(10, lipgloss.Width(host)) {
			right = styleMuted.Render(back) + " "
			rightW = lipgloss.Width(right)
			hostWidth = width - rightW - lipgloss.Width(left) - 4
		}
		if hostWidth >= 3 {
			left += styleDim.Render(" · ") + styleText.Render(truncateDisplay(host, hostWidth))
			version := strings.TrimPrefix(stripTerminalControl(m.activeHostVersion), "v")
			if version != "" && version != strings.TrimPrefix(core.Version, "v") && lipgloss.Width(host+" v"+version) <= hostWidth {
				left += styleDim.Render(" v" + version)
			}
		}
	} else {
		left = " " + m.brandTitle()
		hint := styleDim.Render(" · ? shortcuts")
		if width >= 72 && lipgloss.Width(left)+lipgloss.Width(hint)+rightW+1 <= width {
			left += hint
		}
	}

	gap := width - lipgloss.Width(left) - rightW
	if gap < 1 {
		return truncateDisplay(right, width)
	}
	if !remote {
		backW := lipgloss.Width(styleMuted.Render(back))
		endX := width - 2
		m.chatBackLinkX = max(0, endX-backW+1)
		m.chatBackLinkEndX = endX
	}
	return left + strings.Repeat(" ", gap) + right
}

// subAgentRuleLabel names the chat that started this sub-agent, right above where you type.
// It is empty in an ordinary chat, or where there is no room.
func (m *Model) subAgentRuleLabel(width int) string {
	if width < 40 {
		return ""
	}
	rootID := m.activeThreadRootID()
	if rootID == "" || rootID == m.activeTaskID {
		return ""
	}
	label := stylePromptCaret.Render("↳ sub-agent")
	if root, ok := m.mgr.SnapshotMeta(rootID); ok {
		if name := hqOneLine(root.Task.Name); name != "" {
			label += styleMuted.Render(" of ") + styleBold.Render(truncateDisplay(name, max(8, min(32, width-42))))
		}
	}
	return styleDivider.Render("── ") + label + " "
}

func (m *Model) renderBottomDivider(width int) string {
	label := m.subAgentRuleLabel(width)
	rest := width - lipgloss.Width(label)
	// On a narrow screen a toast needs the whole rule for the moment it shows.
	if m.toast != "" && rest < 40 {
		label, rest = "", width
	}
	return label + m.renderBottomRuleWithToast(rest)
}

func (m *Model) renderBottomRuleWithToast(width int) string {
	// A toast rides on the rule's left end rather than taking a row of its own, so showing
	// it never moves the conversation.
	if m.toast != "" {
		toast := m.renderToastText(max(10, width-8))
		if tw := lipgloss.Width(toast); tw+8 <= width {
			return styleDivider.Render("── ") + toast + " " + m.renderBottomRule(width-tw-4)
		}
		return clipANSIWidth(toast, width)
	}
	return m.renderBottomRule(width)
}

// renderBottomRule is the rule above the composer: plain, or with the update notice, or with
// where you are when scrolled up.
func (m *Model) renderBottomRule(width int) string {
	if m.scrollFromBottom <= 0 {
		if label := m.updateNoticeLabel(width); label != "" {
			return styleDivider.Render(strings.Repeat("─", width-utf8.RuneCountInString(label)-2)) +
				styleMuted.Render(label) + styleDivider.Render("──")
		}
		return styleDivider.Render(strings.Repeat("─", width))
	}
	var label string
	labelStyle := styleMuted
	if m.scrollHasNewContent {
		if m.scrollUnreadLines > 0 {
			label = fmt.Sprintf(" ↓ New content (+%d lines) · click / End / Esc to follow ", m.scrollUnreadLines)
		} else {
			label = " ↓ New content below · click / End / Esc to follow "
		}
		labelStyle = styleRunBadge.Bold(true)
	} else {
		label = fmt.Sprintf(" ↑ %d lines above · click / End / Esc to follow ", m.scrollFromBottom)
	}
	labelW := utf8.RuneCountInString(label)
	if labelW+4 >= width {
		return labelStyle.Render(truncateDisplay(label, width))
	}
	leftW := (width - labelW) / 2
	rightW := width - labelW - leftW
	return styleDivider.Render(strings.Repeat("─", leftW)) +
		labelStyle.Render(label) +
		styleDivider.Render(strings.Repeat("─", rightW))
}

// permAlwaysWindow is how long a first "a" stays armed waiting for the confirming second "a".
const permAlwaysWindow = 3 * time.Second

// permDetailMaxLines caps how many wrapped lines of a permission's command/details are shown.
const permDetailMaxLines = 6

func (m *Model) renderPendingInputBox(req *core.InputRequest, width int) string {
	innerW := max(20, width-6)
	var b strings.Builder

	if req.Kind == core.InputKindPermission {
		title := req.Title
		if snap, ok := m.mgr.Snapshot(m.activeTaskID); ok && snap.PendingCount > 1 && snap.PendingInput != nil && snap.PendingInput.ID == req.ID {
			title += fmt.Sprintf("  (+%d more waiting)", snap.PendingCount-1)
		}
		b.WriteString(styleWarnBadge.Render("▲ " + truncateDisplay(title, innerW-2)))
		if req.Details != "" {
			// Show the full command/details (wrapped, up to permDetailMaxLines) so you can see
			// exactly what you are approving.
			lines := wrapPlain(strings.Join(strings.Fields(req.Details), " "), innerW)
			if len(lines) > permDetailMaxLines {
				lines = append(lines[:permDetailMaxLines-1], truncateDisplay(lines[permDetailMaxLines-1], innerW-2)+" …")
			}
			for _, ln := range lines {
				b.WriteString("\n" + styleText.Render(ln))
			}
		}
		b.WriteString("\n")
		alwaysHint := styleKeyHint.Render("[a a]") + styleMuted.Render(" Always allow   ")
		if m.permAlwaysArmedID == req.ID && time.Since(m.permAlwaysArmedAt) <= permAlwaysWindow {
			alwaysHint = styleWarnBadge.Render("press a again: always allow") + "   "
		}
		b.WriteString(
			styleKeyHint.Render("[y]") + styleMuted.Render(" Allow once   ") +
				alwaysHint +
				styleKeyHint.Render("[n]") + styleMuted.Render(" Deny"),
		)
		return styleInputBox.Width(max(20, width-2)).Render(b.String())
	}

	// Question drawer: interactive option cursor, multi-select checkboxes,
	// wrapped long labels, mouse click hitboxes, and multi-question step pills.
	m.syncQuestionState(req)
	q := m.activeQuestion(req)
	header := "▲ "
	if len(req.Questions) > 1 {
		header += fmt.Sprintf("Question %d/%d", m.qStepIdx+1, len(req.Questions))
		if q.Header != "" {
			header += " · " + q.Header
		}
	} else if q.Header != "" {
		header += q.Header
	} else if req.Title != "" {
		header += req.Title
	} else {
		header += "Agent question"
	}

	var stepSuffix string
	if len(req.Questions) > 1 {
		var dots []string
		for i, sq := range req.Questions {
			switch {
			case i == m.qStepIdx:
				dots = append(dots, styleWarnBadge.Render(fmt.Sprintf("●%d", i+1)))
			case m.qAnswers[questionKey(sq)] != "":
				dots = append(dots, styleToolOK.Render(fmt.Sprintf("✓%d", i+1)))
			default:
				dots = append(dots, styleDim.Render(fmt.Sprintf("○%d", i+1)))
			}
		}
		stepSuffix = "  " + strings.Join(dots, " ")
	} else if q.MultiSelect {
		stepSuffix = styleDim.Render(" · multi-select")
	}
	headAvail := innerW - lipgloss.Width(stepSuffix)
	if headAvail < 12 {
		stepSuffix = ""
		headAvail = innerW
	}
	b.WriteString(styleWarnBadge.Render(truncateDisplay(header, headAvail)) + stepSuffix)
	lineIdx := 1

	if q.Question != "" {
		for _, ln := range wrapPlain(q.Question, innerW) {
			b.WriteString("\n" + styleText.Render(ln))
			lineIdx++
		}
	}

	composerHasText := len(m.inputRunes) > 0
	selMap := m.qMultiSel[questionKey(q)]
	nOpts := min(9, len(q.Options))
	var hits []questionOptHit
	for i := 0; i < nOpts; i++ {
		o := q.Options[i]
		selected := !composerHasText && i == m.qOptionIdx
		checked := q.MultiSelect && selMap[i]

		prefixPlain := fmt.Sprintf("  [%d] ", i+1)
		if q.MultiSelect {
			box := "[ ]"
			if checked {
				box = "[✓]"
			}
			prefixPlain = fmt.Sprintf("  [%d] %s ", i+1, box)
		}
		prefixW := lipgloss.Width(prefixPlain)
		textW := max(12, innerW-prefixW)

		fullText := o.Label
		if o.Description != "" {
			fullText += " — " + o.Description
		}
		wrapped := wrapPlain(fullText, textW)
		if len(wrapped) == 0 {
			wrapped = []string{""}
		}

		inDesc := false
		hasDesc := o.Description != "" || strings.Contains(o.Label, " — ")
		yStart := lineIdx
		for li, rawLn := range wrapped {
			var lead string
			if li == 0 {
				if selected {
					bg := colorSelectBg
					sp := lipgloss.NewStyle().Background(bg).Render(" ")
					bar := styleSelectBar.Background(bg).Render("▌")
					num := lipgloss.NewStyle().Background(bg).Bold(true).Foreground(colorAccent).Render(fmt.Sprintf("[%d]", i+1))
					if q.MultiSelect {
						boxStr := "[ ]"
						boxSt := styleMuted.Background(bg)
						if checked {
							boxStr = "[✓]"
							boxSt = styleToolOK.Background(bg).Bold(true)
						}
						lead = bar + sp + num + sp + boxSt.Render(boxStr) + sp
					} else {
						lead = bar + sp + num + sp
					}
				} else {
					numSt := styleKeyHint
					if composerHasText {
						numSt = styleDim
					}
					num := numSt.Render(fmt.Sprintf("  [%d]", i+1))
					if q.MultiSelect {
						boxStr := "[ ]"
						boxSt := styleDim
						if checked {
							boxStr = "[✓]"
							boxSt = styleToolOK.Bold(true)
						}
						lead = num + " " + boxSt.Render(boxStr) + " "
					} else {
						lead = num + " "
					}
				}
			} else {
				if selected {
					lead = styleSelectBar.Background(colorSelectBg).Render("▌") +
						lipgloss.NewStyle().Background(colorSelectBg).Render(strings.Repeat(" ", max(0, prefixW-1)))
				} else {
					lead = strings.Repeat(" ", prefixW)
				}
			}

			var primarySt, descSt lipgloss.Style
			if selected {
				primarySt = styleSelectName.Background(colorSelectBg)
				descSt = styleMuted.Background(colorSelectBg)
			} else if composerHasText {
				primarySt = styleMuted
				descSt = styleDim
			} else {
				primarySt = styleBold
				descSt = styleDim
			}

			var renderedText string
			switch {
			case !hasDesc:
				renderedText = primarySt.Render(rawLn)
			case inDesc:
				renderedText = descSt.Render(rawLn)
			case strings.HasPrefix(rawLn, "— "):
				renderedText = descSt.Render(rawLn)
				inDesc = true
			default:
				if cut := strings.Index(rawLn, " — "); cut >= 0 {
					renderedText = primarySt.Render(rawLn[:cut]) + descSt.Render(rawLn[cut:])
					inDesc = true
				} else {
					renderedText = primarySt.Render(rawLn)
				}
			}

			row := lead + renderedText
			if selected {
				if pad := innerW - lipgloss.Width(row); pad > 0 {
					row += lipgloss.NewStyle().Background(colorSelectBg).Render(strings.Repeat(" ", pad))
				}
			}
			b.WriteString("\n" + row)
			lineIdx++
		}
		hits = append(hits, questionOptHit{idx: i, yStart: yStart, yEnd: lineIdx - 1})
	}
	m.qOptHits = hits

	var hint string
	switch {
	case composerHasText:
		hint = styleKeyHint.Render("Enter") + styleDim.Render(" submit custom answer · ") +
			styleKeyHint.Render("Backspace") + styleDim.Render(" back to options")
	case nOpts > 0 && q.MultiSelect:
		checkedCount := 0
		for i := 0; i < nOpts; i++ {
			if selMap[i] {
				checkedCount++
			}
		}
		hint = styleKeyHint.Render("↑/↓") + styleDim.Render(" move · ") +
			styleKeyHint.Render("Space") + styleDim.Render(" toggle · ") +
			styleKeyHint.Render("Enter") + styleDim.Render(fmt.Sprintf(" submit (%d) · or type below", checkedCount))
	case nOpts > 0:
		hint = styleKeyHint.Render("↑/↓") + styleDim.Render(" select · ") +
			styleKeyHint.Render("Enter") + styleDim.Render(" confirm · ") +
			styleKeyHint.Render(fmt.Sprintf("1–%d", nOpts)) + styleDim.Render(" jump · or type below")
	default:
		hint = styleDim.Render("Type your answer below & press Enter")
	}
	if len(req.Questions) > 1 && m.qStepIdx > 0 && !composerHasText {
		hint += styleDim.Render(" · ") + styleKeyHint.Render("←") + styleDim.Render(" prev")
	}
	b.WriteString("\n" + truncateStyledHints(innerW, hint))
	return styleInputBox.Width(max(20, width-2)).Render(b.String())
}

func (m *Model) cursorVisible() bool {
	if !m.focused || (m.mode == modeChat && m.hqSideFocused) {
		return false
	}
	// ~480ms on, ~480ms off (tick is 120ms); resets to solid on every keypress.
	return (m.cursorBlinkTick/4)%2 == 0
}

func (m *Model) endCursor() string {
	if m.cursorVisible() {
		return styleText.Render("_")
	}
	return " "
}

type composerLineSpan struct {
	start   int // inclusive rune index
	end     int // exclusive rune index (excludes trailing '\n')
	newline bool
	nlIdx   int // index of '\n' when newline is true
}

// wrapComposerLines wraps composer runes by visual width at word boundaries (spaces/tabs)
// so words move cleanly to the next line instead of splitting mid-word, falling back to
// character breaks only for single unbroken tokens wider than textWidth.
func wrapComposerLines(runes []rune, textWidth int) []composerLineSpan {
	if textWidth < 1 {
		textWidth = 1
	}
	var lines []composerLineSpan
	lineStart := 0
	cols := 0
	lastSpace := -1

	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == '\n' {
			lines = append(lines, composerLineSpan{start: lineStart, end: i, newline: true, nlIdx: i})
			lineStart = i + 1
			cols = 0
			lastSpace = -1
			continue
		}
		rw := lipgloss.Width(string(r))
		if cols+rw > textWidth && i > lineStart {
			if lastSpace >= lineStart && r != ' ' && r != '\t' {
				// Wrap cleanly at the last whitespace boundary so the whole word moves to the next line.
				lines = append(lines, composerLineSpan{start: lineStart, end: lastSpace + 1})
				lineStart = lastSpace + 1
				cols = 0
				lastSpace = -1
				for j := lineStart; j < i; j++ {
					cols += lipgloss.Width(string(runes[j]))
				}
				// If the moved word itself still exceeds textWidth at i, hard-break at i.
				if cols+rw > textWidth && i > lineStart {
					lines = append(lines, composerLineSpan{start: lineStart, end: i})
					lineStart = i
					cols = 0
					lastSpace = -1
				}
			} else {
				lines = append(lines, composerLineSpan{start: lineStart, end: i})
				lineStart = i
				cols = 0
				lastSpace = -1
			}
		}
		if r == ' ' || r == '\t' {
			lastSpace = i
		}
		cols += rw
	}
	lines = append(lines, composerLineSpan{start: lineStart, end: len(runes)})
	return lines
}

func (m *Model) renderComposer(snap manager.TaskSnapshot, width int) []string {
	composerCursor := m.mode == modeChat && !m.shellHasKeys() && m.voice == nil
	isShellBang := len(m.attachments) == 0 && len(m.inputRunes) > 0 && m.inputRunes[0] == '!'
	caret := stylePromptCaret.Render("> ")
	caretCols := 3 // " " + "> "
	if isShellBang {
		caret = styleWarnBadge.Render("$ ")
		caretCols = 3
	}
	textWidth := max(12, width-caretCols-2)
	if len(m.inputRunes) == 0 {
		cur := ""
		if composerCursor {
			cur = m.endCursor()
		}
		placeholder := ""
		if snap.PendingInput != nil && snap.PendingInput.Kind == core.InputKindQuestion && width >= 36 {
			placeholder = styleDim.Render("Or type a custom answer…")
		}
		return []string{" " + caret + cur + placeholder}
	}

	// Highlight leading /command token in a distinct command color ONLY at index 0 when valid.
	slashCmdEnd := slashCommandTokenLen(m.inputRunes)
	spans := wrapComposerLines(m.inputRunes, textWidth)

	renderedLines := make([]string, 0, len(spans))
	cursorLine := len(spans) - 1
	for li, sp := range spans {
		var curLine strings.Builder
		for i := sp.start; i < sp.end; i++ {
			s := string(m.inputRunes[i])
			highlighted := i == m.inputPos
			if highlighted {
				cursorLine = li
			}
			if highlighted && composerCursor && m.cursorVisible() {
				curLine.WriteString(styleCursorBlock.Render(s))
			} else if isShellBang && i == 0 {
				curLine.WriteString(styleWarnBadge.Render(s))
			} else if i < slashCmdEnd {
				curLine.WriteString(styleSlashCmdBold.Render(s))
			} else {
				curLine.WriteString(styleText.Render(s))
			}
		}
		if sp.newline && m.inputPos == sp.nlIdx {
			cursorLine = li
			if composerCursor {
				curLine.WriteString(m.endCursor())
			}
		} else if li == len(spans)-1 && m.inputPos >= len(m.inputRunes) {
			cursorLine = li
			if composerCursor {
				curLine.WriteString(m.endCursor())
			}
		}
		renderedLines = append(renderedLines, curLine.String())
	}

	const maxLines = 5
	if len(renderedLines) > maxLines {
		start := len(renderedLines) - maxLines
		if cursorLine < start {
			start = cursorLine
		} else if cursorLine >= start+maxLines {
			start = cursorLine - maxLines + 1
		}
		renderedLines = renderedLines[start : start+maxLines]
	}
	out := make([]string, len(renderedLines))
	contIndent := strings.Repeat(" ", caretCols)
	for i, l := range renderedLines {
		prefix := contIndent
		if i == 0 {
			prefix = " " + caret
		}
		out[i] = prefix + l
	}
	return out
}

// renderChatFooter renders the active session identity (state, harness, name, folder, git)
// prominently on the left and runtime status + mode + model (effort) on the right.
func (m *Model) renderChatFooter(snap manager.TaskSnapshot, width int, spin string) string {
	remote := m.onRemoteHost()
	runningChildren, _, _ := countActiveChildTasks(m.chatChildTasks(snap.Task.ID))
	glyph := stateGlyph(snap.Task.State, spin, snap.Task.ID)
	if snap.Task.State == core.StateRunning || (snap.Task.State == core.StateIdle && (countRunningSubagents(snap.Subagents) > 0 || runningChildren > 0 || len(snap.BgTasks) > 0)) {
		glyph = renderSpinner(spin, snap.Task.ID)
	}

	hLabel := harnessDisplayName(snap.Task.ActiveHarness)
	if width < 92 {
		hLabel = string(snap.Task.ActiveHarness)
	}
	hPill := harnessPillStyle(snap.Task.ActiveHarness).Render(hLabel)
	sep := styleDim.Render(" · ")
	sepW := 3

	// Build right side: permission/question prompt OR elapsed · usage · ctx · mode · model (effort),
	// then a small 24-hour clock at the far right.
	var right string
	clock := ""
	if width >= 96 { // narrower, the session name needs the room more than the time does
		clock = styleDim.Render(m.currentNow().Format("15:04"))
	}
	modeStr := styleWarnBadge.Render("auto")
	if snap.Task.PermissionMode == core.PermAsk {
		modeStr = styleErrBadge.Render("ask")
	}
	if snap.PendingInput != nil && snap.PendingInput.Kind == core.InputKindPermission {
		right = styleWarnBadge.Render("y allow · a always · n deny") + withFooterClock(clock, width >= 110)
	} else if snap.PendingInput != nil && snap.PendingInput.Kind == core.InputKindQuestion {
		curQ := m.activeQuestion(snap.PendingInput)
		if len(curQ.Options) > 0 {
			right = styleWarnBadge.Render("↑/↓ · 1–N · Enter answer") + withFooterClock(clock, width >= 110)
		} else {
			right = styleWarnBadge.Render("type answer · Enter") + withFooterClock(clock, width >= 110)
		}
	} else {
		prof := discover.ProfileFor(snap.Task.ActiveHarness)
		modeFull := modeStr
		permBadge := ""
		if width >= 76 {
			permBadge = prof.PermissionBadge(m.taskPermissions(snap.Task))
		}
		if permBadge != "" {
			badgeStyle := styleDim
			if strings.Contains(permBadge, "yolo") || strings.Contains(permBadge, "bypass") || strings.Contains(permBadge, "full-access") || strings.Contains(permBadge, "no-guard") || strings.Contains(permBadge, "no-ask") {
				badgeStyle = styleErrBadge
			} else if strings.Contains(permBadge, "read-only") || strings.Contains(permBadge, "plan") || strings.Contains(permBadge, "sandbox") {
				badgeStyle = styleToolOK
			}
			modeFull += styleDim.Render("·") + badgeStyle.Render(permBadge)
		}

		baseModel, effortLabel := prof.DisplayModelEffort(snap.Task.Model, snap.Task.Effort)
		if effortLabel == "" && baseModel != "" {
			opts := m.modelOptionsForHarness(snap.Task.ActiveHarness)
			if len(opts) > 0 {
				mIdx, eIdx := prof.MatchOption(opts, snap.Task.Model, snap.Task.Effort)
				if mIdx >= 0 && mIdx < len(opts) {
					opt := opts[mIdx]
					lowBase := strings.ToLower(baseModel)
					lowID := strings.ToLower(opt.ID)
					matched := lowID == lowBase || strings.EqualFold(opt.ID, snap.Task.Model) || strings.HasPrefix(lowID, "claude-"+lowBase+"-") ||
						strings.HasPrefix(lowBase, "claude-"+lowID+"-") // an alias option ("opus") of the session's model's family
					if matched && eIdx >= 0 && eIdx < len(opt.Efforts) {
						effortLabel = opt.Efforts[eIdx]
					}
				}
			}
		}

		modelMax := 24
		if width < 86 {
			modelMax = 16
		}
		formatModelBadge := func(includeModel, includeEffort bool) string {
			if !includeModel || baseModel == "" {
				return ""
			}
			b := styleMuted.Render(truncateDisplay(baseModel, modelMax))
			if includeEffort && effortLabel != "" {
				b += " " + styleDim.Render("("+effortLabel+")")
			}
			return b
		}

		isWorking := snap.Task.State == core.StateRunning || countRunningSubagents(snap.Subagents) > 0 || runningChildren > 0 || len(snap.BgTasks) > 0
		elapsedStr := ""
		if isWorking && !snap.RunningSince.IsZero() && width >= 62 && timelineLeftGutter(width) == 0 {
			elapsedStr = styleRunBadge.Render(formatElapsed(snap.RunningSince, time.Now()))
		}
		usageStr := ""
		if width >= 96 {
			usageStr = m.formatFooterUsagePill(snap.Task.ActiveHarness)
		}
		ctxStr := ""
		if snap.ContextTokens > 0 && snap.ContextWindow > 0 && width >= 88 {
			pct := (snap.ContextTokens * 100) / snap.ContextWindow
			if pct > 100 {
				pct = 100
			}
			prefix := "ctx "
			if snap.ContextEstimated {
				prefix = "ctx ~"
			}
			ctxLabel := fmt.Sprintf("%s%d%%", prefix, pct)
			ctxStyle := styleDim
			if pct >= 85 {
				ctxStyle = styleErrBadge
			} else if pct >= 70 {
				ctxStyle = styleWarnBadge
			}
			ctxStr = ctxStyle.Render(ctxLabel)
		}

		// Optional cached git branch + short hash + dirty indicator on the right: (main@e065de3*)
		gitFull := ""
		gitCompact := ""
		if branch, hash, dirty, ok := m.cachedGitStatus(snap.Task.Cwd); ok && width >= 76 {
			bTrunc := truncateDisplay(branch, 18)
			star := ""
			if dirty {
				star = styleWarnBadge.Render("*")
			}
			gitCompact = styleMuted.Render("("+bTrunc) + star + styleMuted.Render(")")
			if hash != "" {
				gitFull = styleMuted.Render("("+bTrunc+"@"+hash) + star + styleMuted.Render(")")
			} else {
				gitFull = gitCompact
			}
		}

		buildRight := func(withUsage, withCtx, withGitFull, withGitCompact, withElapsed, withPermBadge, withModel, withEffort bool) string {
			var parts []string
			if withElapsed && elapsedStr != "" {
				parts = append(parts, elapsedStr)
			}
			if withUsage && usageStr != "" {
				parts = append(parts, usageStr)
			}
			if withCtx && ctxStr != "" {
				parts = append(parts, ctxStr)
			}
			if withGitFull && gitFull != "" {
				parts = append(parts, gitFull)
			} else if withGitCompact && gitCompact != "" {
				parts = append(parts, gitCompact)
			}
			if withPermBadge {
				parts = append(parts, modeFull)
			} else {
				parts = append(parts, modeStr)
			}
			if mb := formatModelBadge(withModel, withEffort); mb != "" {
				parts = append(parts, mb)
			}
			if clock != "" {
				parts = append(parts, clock)
			}
			return strings.Join(parts, styleDim.Render(" · ")) + "  "
		}

		maxRightW := max(20, (width*52)/100)
		candidates := []struct {
			usage, ctx, gitFull, gitCompact, elapsed, permBadge, model, effort bool
		}{
			{true, true, true, false, true, true, width >= 62, width >= 72},
			{false, true, true, false, true, true, width >= 62, width >= 72},
			{false, true, false, true, true, true, width >= 62, width >= 72},
			{false, true, false, true, true, false, width >= 62, width >= 72},
			{false, true, false, false, true, false, width >= 62, width >= 72},
			{false, false, false, false, true, false, width >= 62, width >= 72},
			{false, false, false, false, true, false, width >= 62, false},
			{false, false, false, false, false, false, width >= 62, false},
			{false, false, false, false, false, false, false, false},
		}
		for _, c := range candidates {
			r := buildRight(c.usage, c.ctx, c.gitFull, c.gitCompact, c.elapsed, c.permBadge, c.model, c.effort)
			right = r
			if lipgloss.Width(r) <= maxRightW {
				break
			}
		}
	}
	rightW := lipgloss.Width(right)
	if rightW > (width*55)/100 && width >= 40 {
		right = modeStr + "  "
		rightW = lipgloss.Width(right)
	}

	// Build left side: "  <glyph> <folder> · <session-name>  [harness]"
	prefix := " " + glyph + " " // the spinner takes the space before the glyph too, so nothing shifts
	prefixW := lipgloss.Width(prefix)
	hSuffix := " " + hPill
	hSuffixW := lipgloss.Width(hSuffix)
	availLeft := width - rightW - 2 // at least 2-space breathing gap before right
	name := strings.TrimSpace(snap.Task.Name)
	cwd := shortenPath(snap.Task.Cwd)
	if !remote && snap.Task.ForkedFrom != nil {
		if snap.Task.ForkedFrom.IsRemote() {
			cwd = formatForkOriginLabel(snap.Task.ForkedFrom)
		} else if cwd != "" {
			cwd = "⑂ " + cwd
		}
	}

	rem := availLeft - prefixW - hSuffixW

	var left string
	switch {
	case rem < 4:
		left = prefix + hPill
	case cwd != "" && rem >= 10:
		// Folder first, then session name, then harness pill.
		pairBudget := rem - sepW
		nameW := lipgloss.Width(name)
		cwdW := lipgloss.Width(cwd)
		if nameW+cwdW > pairBudget {
			cwdMax := max(8, pairBudget/2)
			if nameW < pairBudget-cwdMax {
				cwdMax = pairBudget - nameW
			}
			nameMax := max(5, pairBudget-min(cwdW, cwdMax))
			name = truncateDisplay(name, nameMax)
			cwd = truncateLeft(cwd, max(6, pairBudget-lipgloss.Width(name)))
		}
		left = prefix + styleFooterFolder.Render(cwd) + sep + styleFooterName.Render(name) + hSuffix
	case cwd != "":
		cwd = truncateLeft(cwd, max(4, rem))
		left = prefix + styleFooterFolder.Render(cwd) + hSuffix
	default:
		name = truncateDisplay(name, max(4, rem))
		left = prefix + styleFooterName.Render(name) + hSuffix
	}

	// The session's topic, when Topics has one and there's room left between the two sides.
	if topic := m.footerTopic(snap, width-lipgloss.Width(left)-rightW-sepW-2); topic != "" {
		left += sep + topic
	}
	leftW := lipgloss.Width(left)
	if leftW+rightW+1 <= width {
		return left + strings.Repeat(" ", width-leftW-rightW) + right
	}
	return truncateDisplay(left, width)
}

// withFooterClock ends a footer prompt with " · HH:MM" (when there's room) and the footer's
// trailing breathing space.
func withFooterClock(clock string, room bool) string {
	if clock == "" || !room {
		return "  "
	}
	return styleDim.Render(" · ") + clock + "  "
}

// forkToHarnessCmd forks onto a harness other than the source's. The source's model means nothing
// there, so the fork is pinned to that harness's preselected model, unless its list isn't
// confirmed for this account: then the harness chooses rather than dxh forcing a guess.
func (m *Model) forkToHarnessCmd(req manager.ForkRequest) tea.Cmd {
	if opts := m.modelOptionsForHarness(req.Harness); len(opts) > 0 && opts[0].ID != "" {
		req.Model, req.Effort = discover.ProfileFor(req.Harness).ResolveOption(opts[0], opts[0].DefaultEffort)
	}
	fork := m.forkTaskCmd(req)
	return func() tea.Msg {
		msg := fork().(forkDoneMsg)
		msg.otherHarness = true
		return msg
	}
}

// forkModelLabel names the model a fork onto another harness starts with.
func (m *Model) forkModelLabel(t core.Task) string {
	if t.Model == "" {
		return "model chosen by " + string(t.ActiveHarness) + " for this account"
	}
	return sessionModelLabel(discover.ProfileFor(t.ActiveHarness), t.Model, t.Effort)
}

// deferredApplyNote explains that a Claude model change waits for background work, since
// relaunching the subprocess with new flags would kill it.
func (m *Model) deferredApplyNote(taskID string, h core.Harness) string {
	if h != core.HarnessClaude {
		return ""
	}
	if bg, subs := m.mgr.BackgroundWork(taskID); bg+subs > 0 {
		return " (applies after background work finishes)"
	}
	return ""
}

// quitConfirmWindow is how soon a quit key must be pressed again to actually quit.
const quitConfirmWindow = 2 * time.Second

// requestQuit quits only on a second press within quitConfirmWindow: quitting stops every
// session's agent, so one stray Ctrl+C (e.g. a habitual double-tap to interrupt) must not.
func (m *Model) requestQuit(keyLabel string) (tea.Model, tea.Cmd) {
	if !m.quitArmedAt.IsZero() && time.Since(m.quitArmedAt) <= quitConfirmWindow {
		return m, tea.Quit
	}
	m.quitArmedAt = time.Now()
	msg := "Press " + keyLabel + " again to quit dxh"
	if m.mgr != nil {
		if _, running, _ := m.mgr.Counts(); running > 0 {
			msg = fmt.Sprintf("%s running — press %s again to quit and stop them", pluralize(running, "session", "sessions"), keyLabel)
		}
	}
	if n := len(m.termByTask); n > 0 && !strings.Contains(msg, "running") {
		them := "it"
		if n > 1 {
			them = "them"
		}
		msg = fmt.Sprintf("%s open — press %s again to quit and close %s", pluralize(n, "/term terminal", "/term terminals"), keyLabel, them)
	}
	m.setToastFor(msg, quitConfirmWindow)
	return m, nil
}

func pluralize(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// sessionModelLabel formats an explicit "model · effort" label for toasts.
func sessionModelLabel(prof discover.HarnessProfile, model, effort string) string {
	bm, ef := prof.DisplayModelEffort(model, effort)
	if bm == "" {
		bm = "model unset"
	}
	if ef != "" {
		bm += " · " + ef
	}
	return bm
}

func (m *Model) modelOptionsForHarness(h core.Harness) []discover.ModelOption {
	if pm, ok := m.providerModels[h]; ok && len(pm.Models) > 0 {
		return m.withAccountChoice(h, pm.Models)
	}
	return m.withAccountChoice(h, discover.DefaultProviderModels(h).Models)
}

func sliceViewport(lines []string, height int, scrollFromBottom *int) []string {
	total := len(lines)
	if total <= height {
		*scrollFromBottom = 0
		out := make([]string, height)
		copy(out, lines)
		return out
	}
	maxScroll := total - height
	if *scrollFromBottom > maxScroll {
		*scrollFromBottom = maxScroll
	}
	if *scrollFromBottom < 0 {
		*scrollFromBottom = 0
	}
	end := total - *scrollFromBottom
	start := end - height
	return lines[start:end]
}

func editLineBuf(buf []rune, msg tea.KeyMsg) []rune {
	switch msg.String() {
	case "backspace":
		if len(buf) > 0 {
			return buf[:len(buf)-1]
		}
	case "ctrl+u":
		return nil
	default:
		if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
			return append(buf, msg.Runes...)
		}
	}
	return buf
}

func harnessIndex(h core.Harness) int {
	for i, x := range allHarnesses {
		if x == h {
			return i
		}
	}
	return 0
}

func shortenPath(p string) string {
	if p == "" {
		return ""
	}
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, home) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return filepath.Clean(p)
}

// truncateLeft keeps the end of s within maxCols display cells, eliding the start with "…".
func truncateLeft(s string, maxCols int) string {
	if maxCols <= 1 {
		return ""
	}
	if ansi.StringWidth(s) <= maxCols {
		return s
	}
	r := []rune(s)
	i, cols := len(r), 0
	for i > 0 {
		rw := ansi.StringWidth(string(r[i-1]))
		if cols+rw > maxCols-1 {
			break
		}
		cols += rw
		i--
	}
	return "…" + string(r[i:])
}

func truncateStyledHints(maxW int, styled string) string {
	if lipgloss.Width(styled) <= maxW {
		return styled
	}
	return styleDim.Render("Tab folder · Enter open · Space seen · * pin · / search · v peek")
}

func relativeAge(t time.Time) string {
	return relativeAgeAt(t, time.Now())
}

func relativeAgeAt(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

// harnessNotInstalledHint explains that h's CLI is missing and what to do instead.
func harnessNotInstalledHint(h core.Harness, alternative string) string {
	others := discover.InstalledHarnesses(allHarnesses)
	var names []string
	for _, o := range others {
		if o != h {
			names = append(names, string(o))
		}
	}
	msg := fmt.Sprintf("%s isn't installed on this machine (no `%s` command found)", h, h)
	if len(names) > 0 {
		return msg + " — " + alternative + ": " + strings.Join(names, " or ")
	}
	return msg + " — install agy, codex or claude to use dxh"
}

// refreshModelsCmd refetches h's model list when it isn't confirmed yet — the startup fetch
// may have failed or not finished — at most every 30s.
func (m *Model) refreshModelsCmd(h core.Harness) tea.Cmd {
	// Not modelListLive: Claude's built-in alias list counts as pinnable, but it has no
	// versions, so keep asking Claude Code (e.g. once an expired login is renewed).
	if pm, ok := m.providerModels[h]; ok && pm.Live && len(pm.Models) > 0 {
		return nil
	}
	if m.modelsFetchedAt == nil {
		m.modelsFetchedAt = map[core.Harness]time.Time{}
		m.modelsFetching = map[core.Harness]bool{}
	}
	if m.modelsFetching[h] || time.Since(m.modelsFetchedAt[h]) < 30*time.Second {
		return nil
	}
	m.modelsFetching[h] = true
	m.modelsFetchedAt[h] = time.Now()
	mgr := m.mgr
	hostSeq := m.hostSwitchSeq
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return providerModelsMsg{hostSeq: hostSeq, models: mgr.FetchModels(ctx, h)}
	}
}

// refreshModelsForPickerCmd asks for a fresh model list when a model choice is on screen (New
// Session, the model panel) and that harness's list isn't confirmed.
func (m *Model) refreshModelsForPickerCmd() tea.Cmd {
	switch m.mode {
	case modeNewTask:
		return m.refreshModelsCmd(allHarnesses[m.newHarnessIdx])
	case modeSelectModel:
		return m.refreshModelsCmd(m.modelHarness)
	}
	return nil
}

func lastQueuedID(s manager.TaskSnapshot) string {
	if n := len(s.QueuedPrompts); n > 0 && len(s.QueuedPromptIDs) == n {
		return s.QueuedPromptIDs[n-1]
	}
	return ""
}

func (m *Model) takeLastQueued(s manager.TaskSnapshot, editing bool) (string, []core.Attachment, bool) {
	if len(s.QueuedPrompts) == 0 {
		return "", nil, false
	}
	id := lastQueuedID(s)
	if id == "" {
		// Only older servers require the unversioned pop.
		if c, ok := m.mgr.(*backend.Client); ok {
			if w, socket := c.Welcome(); socket && !w.Features.QueueIDs {
				return m.mgr.PopQueuedPrompt(m.activeTaskID)
			}
		}
		m.setErrorToast(manager.ErrQueueChanged.Error())
		return "", nil, false
	}
	selection := backend.QueueSelection{TaskID: m.activeTaskID, PromptID: id}
	draft, err := m.mgr.QueuedDraft(selection)
	if err == nil && editing && m.onRemoteHost() && len(draft.Attachments) > 0 {
		m.setErrorToast(fmt.Sprintf("Queued prompt has images on @%s — Enter sends it, Ctrl+X cancels it", m.activeHost.Name))
		return "", nil, false
	}
	if err == nil {
		err = m.mgr.RemoveQueuedPrompt(selection)
		if editing && (errors.Is(err, backend.ErrUnknownOutcome) || errors.Is(err, backend.ErrDisconnected)) {
			m.inputRunes = []rune(draft.Text)
			m.inputPos = len(m.inputRunes)
			m.attachments = draft.Attachments
		}
	}
	if err != nil {
		m.setErrorToast(err.Error())
		return "", nil, false
	}
	return draft.Text, draft.Attachments, true
}

// Use the same user-visible text in prompt recall and saved HQ summaries.
func timelineUserPrompt(it manager.TimelineItem) string {
	if it.Kind != "user" {
		return ""
	}
	return discover.CleanUserPrompt(it.Text)
}

func displayModelEffort(h core.Harness, model, effort string) (string, string) {
	return discover.ProfileFor(h).DisplayModelEffort(model, effort)
}
