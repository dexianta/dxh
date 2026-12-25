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
	"unicode"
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
	modeDockInspect
	modeRemote
	modeRemoteServer
	modeCatalogAssistant
	modeConnectionPicker
	modeHQHistory
)

var (
	spinnerFrames     = []string{"✧", "✦", "✶", "✷", "✶", "✦"} // no "·": it would read as the " · " separator in status lines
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
	ParentTaskID  string
	ParentName    string // the session that started it
	ParentRootCwd string // its top-level ancestor's folder, which decides its folder tab

	// Set for an HQ-managed session (HQ or one of its delegated workers).
	HQRootID   string
	IsHQRoot   bool
	HQRootName string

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

type sidebarHitRow struct {
	yStart int
	yEnd   int
	taskID string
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

type sidebarSection int

const (
	sidebarSessions sidebarSection = iota
	sidebarNotes
)

// Model is the root Bubble Tea model for dxh.
type Model struct {
	artifacts        *artifactPanel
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
	sidebarFocused      bool // true when keyboard focus is on the unified top-right floating window
	sidebarSection      sidebarSection
	sidebarRows         []sidebarHitRow    // maps Y screen row -> taskID for mouse clicks
	sidebarX            int                // left X column of unified top-right floating window
	sidebarEndX         int                // right X column (inclusive)
	sidebarTopY         int                // top Y row
	sidebarEndY         int                // bottom Y row (inclusive)
	notesFloatCursor    int                // selected index inside Parked & Notes section of floating window
	notesFloatRows      []notesFloatHitRow // maps Y screen row -> parkedID for mouse clicks

	hqCleared             map[string]time.Time
	hqSearch              hqSearch
	hqSelectionKey        string
	hqVisitTaskID         string // a separately started session opened from HQ
	hqVisitRootID         string
	hqRoots               map[string]string // task ID -> HQ ID
	hqSideFocused         bool              // true when keyboard focus is on the HQ right pane (metadata & agents)
	hqSideCursor          int               // cursor index in the HQ side nodes
	hqSideScroll          int               // scroll offset in the HQ side list
	hqDrawerOpen          bool              // narrow-terminal fallback: toggleable HQ worker drawer
	hqSideX               int               // left X of HQ side pane (split or narrow drawer)
	hqSideEndX            int               // right X (inclusive); < hqSideX when hidden
	hqSideTopY            int               // top Y row of HQ side pane
	hqSideEndY            int               // bottom Y row (inclusive)
	hqSideRows            []hqHitRow        // mouse hitboxes for HQ side nodes
	hqHoverKey            string            // right-pane row key currently under the mouse pointer
	hqHoverY              int               // top Y row of the hovered right-pane item
	hqBadgeX              int               // narrow-mode top-divider hitbox for opening HQ drawer
	hqBadgeEndX           int
	hqBadgeY              int
	hqFoldersFocused      bool             // true when keyboard focus is on the HQ left folders pane/drawer
	hqFoldersCursor       int              // cursor index inside hqFolderItems(rootID)
	hqFoldersScroll       int              // scroll offset for HQ folders list
	hqFoldersDrawerOpen   bool             // medium/narrow fallback: toggleable HQ folders drawer
	hqFoldersSelectionCwd string           // selected folder cwd in HQ folders list
	hqFoldersShowArchived bool             // include archived projects in the folder list
	hqFolderNewMode       bool             // prompt for a folder path in the rail or drawer
	hqFolderNewBuf        []rune           // editable path for the new-folder prompt
	hqFoldersX            int              // left X of HQ folders pane (split or drawer)
	hqFoldersEndX         int              // right X (inclusive); < hqFoldersX when hidden
	hqFoldersTopY         int              // top Y row of HQ folders pane
	hqFoldersEndY         int              // bottom Y row (inclusive)
	hqFoldersRows         []hqFolderHitRow // mouse hitboxes for HQ folder rows
	hqFolderBadgeX        int              // top-divider hitbox for opening HQ folders drawer
	hqFolderBadgeEndX     int
	hqFolderBadgeY        int
	hqCatalogPillX        int // row-0 hitbox in HQ header for switching to Catalog
	hqCatalogPillEndX     int
	catalogHQPillX        int // row-0 hitbox in Catalog header for switching to HQ
	catalogHQPillEndX     int

	tipIdx           int  // active random tip shown below the top-right floating window
	tipTicks         int  // tick counter for gentle automatic tip rotation
	tipX             int  // left X column of floating tip card
	tipEndX          int  // right X column (inclusive); < tipX when hidden
	tipTopY          int  // top Y row of floating tip card
	tipEndY          int  // bottom Y row (inclusive); < tipTopY when hidden
	chatComposerTopY int  // Y row of composerTopRule from latest renderChatMainPane
	chatProseEndY    int  // bottom Y row of visibleProse from latest renderChatMainPane
	hideStickyPrompt bool // user omitted sticky question header via [✕] or /sticky off
	stickyPromptY    int  // screen Y row of sticky question header (-1 when hidden)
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
	killTaskID        string
	killParkedID      string
	killTaskName      string
	killReturnParked  bool
	killReturnSidebar bool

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

	// In-chat inline search (/find)
	findInput        []rune
	findMatchIdx     int
	findTotalMatches int

	// Cached git branch + dirty status per directory (async, non-blocking)
	gitCache map[string]gitStatusInfo

	// Cached per-harness usage & weekly rate limits (/usage, u in Catalog, footer pill)
	providerUsage    map[core.Harness]core.ProviderUsage
	draining         string // why the dxh server refuses new prompts (manager.DrainStopping, ...), or ""
	usageLoading     bool
	lastUsageRefresh time.Time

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
		m.indexHQSessions(snaps)
		m.activeTaskID = snaps[0].Task.ID
	}
	m.tipsOff = mgr.Setting(tipsSettingKey) == "off"
	m.pixelArtOff = mgr.Setting(pixelArtSettingKey) == "off"
	m.pixelScene = pixel.Parse(mgr.Setting(pixelSceneSettingKey))
	m.pixelMono = mgr.Setting(pixelColorSettingKey) == "mono"
	m.pixelTriviaOff = mgr.Setting(pixelTriviaSettingKey) == "off"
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
			m.spinnerIdx = (m.spinnerIdx + 1) % len(spinnerFrames)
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
		m.width = msg.Width
		m.height = msg.Height
		m.resizeShells()
		return m, nil

	case remoteServerProbeMsg:
		return m, m.handleRemoteServerProbe(msg)

	case remoteRelayMovedMsg:
		return m, m.handleRemoteRelayMoved(msg)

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
		m.spinnerIdx = (m.spinnerIdx + 1) % len(spinnerFrames)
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
		newSel, panelSel := "", ""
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
		m.providerModels[h] = msg.models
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
				m.indexHQSessions(m.mgr.SortedSnapshots())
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
					m.indexHQSessions(m.mgr.SortedSnapshots())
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
		if m.mode == modeCatalog && m.catalogHostPicker {
			return m.updateHostPickerMouse(msg)
		}
		if m.mode == modeCatalogAssistant {
			if !(m.catalogAsking && msg.Y == 1 && msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft) {
				m.scrollCatalogAssistant(msg)
				return m, nil
			}
		}
		// Before hover: a drag over the timeline selects, and must redraw.
		if handled, cmd := m.chatSelectMouse(msg); handled {
			return m, cmd
		}
		if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft && m.pixelCanvasHit(msg.X, msg.Y) {
			m.sidebarFocused = false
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
			// Click on the top-bar ◈ HQ mode pill (row Y == 0) switches directly to HQ mode.
			if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft && msg.Y == 0 &&
				m.catalogHQPillEndX >= m.catalogHQPillX && msg.X >= m.catalogHQPillX && msg.X <= m.catalogHQPillEndX {
				_, _, flat := m.buildCatalog()
				return m, m.openHQFromCatalog(flat)
			}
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
			// Clicking inside/outside the floating Notes delete confirmation popover beside the Notes box.
			if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft && m.noteDelConfirmID != "" {
				if m.noteDelYesY >= 0 && msg.Y == m.noteDelYesY && msg.X >= m.noteDelYesXStart && msg.X <= m.noteDelYesXEnd {
					m.confirmNoteFloatDelete()
					return m, nil
				}
				if m.noteDelNoY >= 0 && msg.Y == m.noteDelNoY && msg.X >= m.noteDelNoXStart && msg.X <= m.noteDelNoXEnd {
					m.cancelNoteFloatDelete()
					return m, nil
				}
				if m.noteDelPopEndY >= m.noteDelPopTopY && msg.X >= m.noteDelPopX && msg.X <= m.noteDelPopEndX && msg.Y >= m.noteDelPopTopY && msg.Y <= m.noteDelPopEndY {
					return m, nil
				}
				m.cancelNoteFloatDelete()
				return m, nil
			}
			// Clicking outside the floating window returns focus to the composer.
			if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft {
				if m.sidebarActive() && msg.X >= m.sidebarX && msg.X <= m.sidebarEndX && msg.Y >= m.sidebarTopY && msg.Y <= m.sidebarEndY {
					if m.inSessionChat() && m.sessionsBoxCollapsed() {
						m.sidebarFocused = true
						m.sidebarSection = sidebarNotes
						return m, nil
					}
					for _, hit := range m.notesFloatRows {
						if msg.Y >= hit.yStart && msg.Y <= hit.yEnd {
							if hit.delY >= 0 && msg.Y == hit.delY && msg.X >= hit.delXStart && msg.X <= hit.delXEnd {
								if item, ok := m.mgr.GetParked(hit.parkedID); ok {
									m.notesFloatCursor = hit.idx
									m.startNoteFloatDeleteConfirm(item)
									return m, nil
								}
							}
							if m.inSessionChat() {
								m.sidebarFocused = true
								m.sidebarSection = sidebarNotes
							}
							m.notesFloatCursor = hit.idx
							return m, nil
						}
					}
					if m.inSessionChat() {
						m.sidebarFocused = true
						m.sidebarSection = sidebarNotes
					}
					return m, nil
				}
				if m.tipEndY >= m.tipTopY && m.tipEndX >= m.tipX && msg.X >= m.tipX && msg.X <= m.tipEndX && msg.Y >= m.tipTopY && msg.Y <= m.tipEndY {
					if m.sidebarFocused {
						m.sidebarFocused = false
					}
					m.nextRandomTip()
					return m, nil
				}
				if m.sidebarFocused {
					m.sidebarFocused = false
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
			chatX := msg.X - m.chatPaneXOffset()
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

// --- Unified Catalog logic ---

// autoSelectInitialFolder keeps Catalog on the global "All" inbox ("") at startup so
// YOUR TURN and WORKING sessions across every project are immediately visible.
// Only selects the Notes & Parked tab if there are literally zero sessions anywhere.
func (m *Model) autoSelectInitialFolder() {
	if m.catalogFolderChosen || m.catalogFolder != "" {
		return
	}
	tabs, _, _ := m.buildCatalog()
	if len(tabs) == 2 && tabs[0].Cwd == catalogTabNotes {
		m.catalogFolder = catalogTabNotes
		m.catalogCursor = 0
	}
}

func (m *Model) toggleFolderPin(cwd string) {
	if isPeerCatalogFolder(cwd) {
		m.setToast("Pin this folder from its host")
		return
	}
	if cwd == "" || isVirtualFolderTab(cwd) {
		m.setToast("Select a project folder tab to pin")
		return
	}
	root := projectRootForTab(cwd)
	label := filepath.Base(shortenPath(root))
	if label == "" || label == "." {
		label = shortenPath(root)
	}
	if m.mgr.ToggleFolderPin(root) {
		m.setToast("📌 Pinned folder: " + truncateDisplay(label, 28))
	} else {
		m.setToast("Unpinned folder: " + truncateDisplay(label, 28))
	}
}

// toggleFolderArchive archives a project folder (its tab leaves the folder bar and its
// sessions move to the ⊘ Archived tab) or restores an archived one. It returns the new archive state.
func (m *Model) toggleFolderArchive(cwd string) bool {
	if isPeerCatalogFolder(cwd) {
		m.setToast("Archive this folder from its host")
		return false
	}
	if cwd == "" || isVirtualFolderTab(cwd) {
		m.setToast("Select a project folder (or one of its sessions) to archive")
		return false
	}
	root := projectRootForTab(cwd)
	label := filepath.Base(shortenPath(root))
	if label == "" || label == "." {
		label = shortenPath(root)
	}
	label = truncateDisplay(label, 28)
	archived := m.mgr.ToggleFolderArchive(root)
	if archived {
		if !isVirtualFolderTab(m.catalogFolder) && m.catalogFolder != "" && projectRootForTab(m.catalogFolder) == root {
			m.catalogFolder = ""
		}
		if m.mode == modeChat && m.inHQChat() {
			hint := "a then H to restore"
			if m.hqFoldersShowArchived {
				hint = "H restores"
			}
			m.setToast("⊘ Archived · " + hint + " · " + label)
		} else {
			m.setToast("⊘ Archived folder: " + label + " · restore from the ⊘ Archived tab (H)")
		}
	} else {
		m.setToast("Restored folder: " + label)
	}
	if _, _, flat := m.buildCatalog(); m.catalogCursor >= len(flat) {
		m.catalogCursor = max(0, len(flat)-1)
	}
	return archived
}

// archiveTargetCwd picks the folder H / - acts on: the selected session's folder, else the
// active folder tab.
func (m *Model) archiveTargetCwd(flat []catalogEntry) string {
	if len(flat) > 0 && m.catalogCursor < len(flat) {
		if sel := flat[m.catalogCursor]; sel.Parked == nil && !sel.isToggleRow() && sel.Cwd != "" {
			if sel.RemoteTaskID != "" {
				return peerCatalogFolder(sel)
			}
			return sel.Cwd
		}
	}
	return m.catalogFolder
}

func (m *Model) ensureSelectedPeekCmd() tea.Cmd {
	if m.mode != modeCatalog || !m.peekActive() {
		return nil
	}
	_, _, flat := m.buildCatalog()
	if len(flat) == 0 {
		return nil
	}
	cur := m.catalogCursor
	if cur >= len(flat) {
		cur = len(flat) - 1
	}
	if cur < 0 {
		cur = 0
	}
	return m.ensurePeekCmd(flat[cur])
}

func (m *Model) hasBulkReads() bool {
	if cb, ok := m.mgr.(interface{ HasBulkReads() bool }); ok {
		return cb.HasBulkReads()
	}
	return true
}

func (m *Model) catalogEntries() []catalogEntry {
	snaps := m.mgr.SortedSnapshots()
	sessions := m.catalogNativeSessions()
	bulk := m.hasBulkReads()
	remote := m.onRemoteHost()
	metaFor := m.sessionMetaLookup()
	isKilled := m.isKilledNativeLookup()
	checkLocalScratch := !remote
	var interruptedMap map[string]manager.InterruptedWork
	checkedInterrupted := false
	hasInterrupted := false
	if bulk {
		interruptedMap = m.mgr.AllInterruptedWork()
	}

	// Index discovered native sessions so imported dxh tasks inherit the authoritative
	// native last-message timestamp, title, subagents, and summary.
	discoveredByKey := make(map[string]discover.Session, len(sessions))
	for _, ds := range sessions {
		discoveredByKey[string(ds.Harness)+":"+ds.SessionID] = ds
	}

	classifyInbox := func(e *catalogEntry) {
		// Merge any freshly loaded Peek cache (useful for Codex sessions whose summary/question
		// isn't returned by thread/list until peeked).
		if cached, ok := m.peekCache[e.SessionKey]; ok {
			if e.Model == "" && cached.Model != "" {
				e.Model = cached.Model
			}
			if e.Effort == "" && cached.Effort != "" {
				e.Effort = cached.Effort
			}
			if e.Summary == "" && cached.Summary != "" {
				e.Summary = cached.Summary
			}
			if e.LastUser == "" && cached.LastUser != "" && (e.PromptPreview == "" || cached.UpdatedAt.After(e.UpdatedAt)) {
				e.PromptPreview = cached.LastUser
			}
			if e.LastUser == "" && e.LastAssistant == "" && !e.UpdatedAt.After(cached.UpdatedAt) && cached.NeedsReply {
				e.NeedsReply = true
			}
			if len(e.Steps) == 0 && len(cached.Steps) > 0 {
				e.Steps = cached.Steps
			}
			if e.TaskID == "" && len(e.Subagents) == 0 && len(cached.Subagents) > 0 {
				e.Subagents = cached.Subagents
				e.RunningSubagents = cached.RunningSubagents
			}
		}

		meta := metaFor(e.SessionKey)
		e.Pinned = meta.Pinned
		e.Working = e.Status == core.StateRunning || e.RunningSubagents > 0
		if e.Working && e.RunningSubagents > 0 && e.Summary == "" {
			_, e.Summary = discover.FormatSubagentsOneLine(e.Subagents)
		}

		// Reading and dismissing a question are independent actions.
		isNewSinceSeen := false
		if !e.UpdatedAt.IsZero() {
			if !meta.LastSeenAt.IsZero() {
				isNewSinceSeen = e.UpdatedAt.After(meta.LastSeenAt.Add(time.Second))
			} else {
				// Unseen sessions only light up as unread if they finished recently (<= 2h),
				// keeping older history calm in RECENT.
				isNewSinceSeen = time.Since(e.UpdatedAt) <= 2*time.Hour
			}
		}
		e.Failed = false
		if e.Working || e.Status == core.StateNeedsInput {
			e.Unread = false
			e.NeedsReply = false
		} else {
			e.Unread = meta.MarkedUnread || isNewSinceSeen
			e.NeedsReply = e.NeedsReply && meta.PendingReply(e.UpdatedAt, m.currentNow())
			e.Failed = e.Status == core.StateError && isNewSinceSeen
		}
		// YOUR TURN = the agent is blocked on you. Pins and plain unread replies are markers,
		// not blockers (they used to pin sessions into YOUR TURN forever).
		e.YourTurn = entryAttention(*e).blocked()
	}

	// Track which native sessions are already backed by a dxh Task so we never show duplicates.
	seenNative := m.mgr.AllLinkedNativeKeys()
	if seenNative == nil {
		seenNative = make(map[string]bool)
	}
	var all []catalogEntry
	subagentParent := manager.SubagentParents(snaps)
	m.indexHQParents(snaps, subagentParent)

	for _, s := range snaps {
		if checkLocalScratch && expiredCatalogScratch(s.Task.Cwd) {
			continue
		}
		ts := s.LastMessageAt
		if ts.IsZero() {
			ts = s.Task.UpdatedAt
		}
		title := m.hqTitle(s.Task)
		nativeTitle := ""
		modelName := s.Task.Model
		effortName := s.Task.Effort
		summary := s.Summary
		var promptPreview string
		needsReply := s.NeedsReply
		// Use the same activity as the chat for managed sessions. Discovery can lag a completed turn.
		status := s.Task.State
		if status == core.StateIdle && len(s.BgTasks) > 0 {
			status = core.StateRunning
		}

		if s.NativeID != "" {
			key := string(s.Task.ActiveHarness) + ":" + s.NativeID
			seenNative[key] = true
			if ds, ok := discoveredByKey[key]; ok {
				nativeTitle = ds.Title
				promptPreview = ds.PromptPreview
				if !s.Task.CustomName && strings.TrimSpace(ds.Title) != "" {
					title = ds.Title
				}
				if modelName == "" && ds.Model != "" {
					modelName = ds.Model
					if effortName == "" {
						effortName = ds.Effort
					}
				}
				if summary == "" && ds.Summary != "" {
					summary = ds.Summary
				}
				if !needsReply && ds.NeedsReply && status == core.StateIdle && !ds.UpdatedAt.Before(ts) && !s.LastLocalTurnAt.After(ds.UpdatedAt) {
					needsReply = true
				}
				if !ds.UpdatedAt.IsZero() && !s.LastLocalTurnAt.After(ds.UpdatedAt) {
					ts = ds.UpdatedAt
				}
			}
		}
		act := s.LastActivity
		if status == core.StateNeedsInput && s.Task.AttentionNote != "" {
			act = s.Task.AttentionNote
		}
		if summary == "" && (status == core.StateNeedsInput || status == core.StateRunning) {
			summary = act
		}
		e := catalogEntry{
			SessionKey:       sessionKeyFor(s.Task.ActiveHarness, s.NativeID, s.Task.ID),
			Harness:          s.Task.ActiveHarness,
			Title:            title,
			Cwd:              s.Task.Cwd,
			Status:           status,
			Activity:         act,
			Summary:          summary,
			Model:            modelName,
			Effort:           effortName,
			UpdatedAt:        ts,
			RunningSince:     s.RunningSince,
			NeedsReply:       needsReply,
			RunningSubagents: s.RunningSubagents,
			Subagents:        s.Subagents,
			Steps:            s.Steps,
			LastUser:         s.LastUser,
			LastAssistant:    s.LastAssistant,
			PromptPreview:    promptPreview,
			TaskID:           s.Task.ID,
			PermissionMode:   s.Task.PermissionMode,
			ForkedFrom:       s.Task.ForkedFrom,
			NativeID:         s.NativeID,
			NativeTitle:      nativeTitle,
		}
		if s.ProjectRoot != "" && s.ProjectRoot != filepath.Clean(s.Task.Cwd) {
			e.Project = s.ProjectRoot
		}
		if p, ok := subagentParent[s.Task.ID]; ok {
			e.ParentTaskID, e.ParentName, e.ParentRootCwd = s.Task.ParentTaskID, p.Name, p.RootCwd
		}
		if !remote && m.hqRootID(s.Task.ID) != "" {
			// HQ sessions and their delegated workers live in HQ mode rather than
			// mixing into Catalog's regular session list; Catalog surfaces HQ status
			// via its top-bar ◈ HQ mode pill.
			continue
		}
		if hqRoot := m.hqRootID(s.Task.ID); hqRoot != "" {
			e.HQRootID = hqRoot
			e.IsHQRoot = hqRoot == s.Task.ID
			e.HQRootName = hqDisplayName(subagentParent[s.Task.ID].RootName, e.ParentRootCwd)
		}
		if m.scopeDir != "" {
			scopeCwd := e.Cwd
			if e.ParentRootCwd != "" {
				scopeCwd = e.ParentRootCwd
			}
			if !m.matchesScopeDir(scopeCwd) {
				continue
			}
		}
		classifyInbox(&e)
		if e.HQRootID != "" && s.IsEmpty() {
			e.Unread = false
		}
		if !e.Working && e.Status != core.StateNeedsInput {
			var stopped bool
			if bulk {
				_, stopped = interruptedMap[s.Task.ID]
			} else if remote {
				stopped = m.remoteInterrupted[s.Task.ID]
			} else {
				if !checkedInterrupted {
					hasInterrupted = m.mgr.InterruptedSessions() > 0
					checkedInterrupted = true
				}
				if hasInterrupted {
					_, stopped = m.mgr.InterruptedWork(s.Task.ID)
				}
			}
			if stopped {
				// A restart/crash stopped work here: surface it under YOUR TURN until resumed.
				e.Stopped = true
				e.YourTurn = entryAttention(e).blocked()
				e.Summary = "⏸ Work stopped by restart · /reload"
			}
		}
		all = append(all, e)
	}

	for _, ds := range sessions {
		key := string(ds.Harness) + ":" + ds.SessionID
		if seenNative[key] || isKilled(ds.Harness, ds.SessionID, ds.UpdatedAt) || (checkLocalScratch && expiredCatalogScratch(ds.Cwd)) {
			continue
		}
		if m.scopeDir != "" && !m.matchesScopeDir(ds.Cwd) {
			continue
		}
		dsCopy := ds
		e := discoveredCatalogEntry(&dsCopy)
		classifyInbox(&e)
		all = append(all, e)
	}

	// Include self-contained /park discussion briefs so they appear under PARKED per project.
	for _, p := range m.mgr.ListParked() {
		if m.scopeDir != "" && p.Cwd != "" && !m.matchesScopeDir(p.Cwd) {
			continue
		}
		pCopy := p
		sum := p.Note
		if sum == "" {
			sum = discover.ExtractQuestionOrTakeaway(p.Content)
		}
		all = append(all, catalogEntry{
			SessionKey: "parked:" + p.ID,
			Harness:    p.SourceHarness,
			Title:      p.Title,
			Cwd:        p.Cwd,
			Status:     core.StateIdle,
			Summary:    sum,
			UpdatedAt:  p.UpdatedAt,
			Parked:     &pCopy,
		})
	}
	return all
}

func discoveredCatalogEntry(ds *discover.Session) catalogEntry {
	st := core.StateIdle
	switch ds.Status {
	case "needs_input":
		st = core.StateNeedsInput
	case "running":
		st = core.StateRunning
	}
	return catalogEntry{
		SessionKey: string(ds.Harness) + ":" + ds.SessionID, Harness: ds.Harness,
		Title: core.CleanAgentLabel(ds.Title), Cwd: ds.Cwd, Status: st, Activity: ds.Status,
		Summary: ds.Summary, PromptPreview: ds.PromptPreview, Model: ds.Model, Effort: ds.Effort,
		UpdatedAt: ds.UpdatedAt, NeedsReply: ds.NeedsReply, RunningSubagents: ds.RunningSubagents,
		Subagents: ds.Subagents, NativeID: ds.SessionID, Discovered: ds,
	}
}

func (m *Model) buildCatalog() ([]folderTab, []catalogGroup, []catalogEntry) {
	if m.onRemoteHost() {
		return m.buildCatalogFrom(m.catalogEntries())
	}
	return m.buildCatalogFrom(append(m.catalogEntries(), m.remoteCatalogEntries()...))
}

// buildCatalogFrom groups the given Catalog entries into folder tabs and list sections.
func (m *Model) buildCatalogFrom(all []catalogEntry) ([]folderTab, []catalogGroup, []catalogEntry) {
	q := strings.ToLower(strings.TrimSpace(string(m.catalogQuery)))

	// Apply harness filter first (keeps folder tabs stable during / search), then search query.
	var harnessFiltered []catalogEntry
	var baseFiltered []catalogEntry
	for _, e := range all {
		hostID := localCatalogHost
		if e.RemoteTaskID != "" {
			hostID = catalogPeerKey(e.Host)
		}
		if (!m.onRemoteHost() && m.catalogHostFilter != "" && m.catalogHostFilter != hostID) ||
			(m.catalogFilterH != "" && e.Harness != m.catalogFilterH) {
			continue
		}
		harnessFiltered = append(harnessFiltered, e)
		if q != "" {
			hay := strings.ToLower(e.Title + " " + e.NativeTitle + " " + e.Cwd + " " + e.Host.Name + " " + string(e.Harness) + " " + string(e.Status) + " " + e.NativeID + " " + e.Activity + " " + e.Summary)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		baseFiltered = append(baseFiltered, e)
	}

	// Hide idle sessions untouched for >3 days by default (unless searching or user toggled Load more).
	now := time.Now()
	isStale := func(e catalogEntry) bool {
		if e.Parked != nil || e.YourTurn || e.Working || e.Pinned || e.HostOffline {
			return false
		}
		if e.TaskID != "" && e.TaskID == m.activeTaskID {
			return false
		}
		if e.UpdatedAt.IsZero() {
			return false
		}
		return now.Sub(e.UpdatedAt) > catalogStaleCutoff
	}

	// Archived project folders: their sessions live in the Archived tab (shown in full,
	// regardless of age) instead of a folder tab / the All inbox.
	archived := m.mgr.ArchivedFolders()
	isArchived := func(e catalogEntry) bool {
		return e.RemoteTaskID == "" && e.Parked == nil && inArchivedFolder(e.Cwd, archived)
	}

	// Only auto-expand >3d history for a folder opened via folder search when that folder
	// has no recent/active sessions of its own (so jumping to an old-only project isn't blank).
	// Active projects with recent sessions always collapse >3d behind "Load older sessions".
	showFolderHistory := m.catalogFolderHistory.opened != "" && m.catalogFolderHistory.opened == m.catalogFolder
	if showFolderHistory {
		wantDir := projectRootForTab(m.catalogFolder)
		for _, e := range harnessFiltered {
			if e.Parked == nil && catalogTabDir(e) == wantDir && !isStale(e) {
				showFolderHistory = false
				break
			}
		}
	}
	var tabSource []catalogEntry
	if q != "" || m.catalogShowOlder || len(m.catalogFolderQuery) > 0 {
		tabSource = harnessFiltered
	} else {
		for _, e := range harnessFiltered {
			if !isStale(e) || isArchived(e) || (showFolderHistory && catalogTabDir(e) == projectRootForTab(m.catalogFolder)) {
				tabSource = append(tabSource, e)
			}
		}
	}

	var tabs []folderTab
	if m.browsingPeerHost() {
		tabs = buildFolderTabs(tabSource, nil, nil)
	} else {
		tabs = append(buildFolderTabs(tabSource, m.mgr.PinnedFolders(), archived), folderTab{Cwd: catalogTabTopics, Label: "Topics"})
	}

	// Apply active top-level project folder filter (preserved during / search so searching
	// under one folder shows matches for just that folder; All searches across every folder).
	activeFolder := m.catalogFolder
	if activeFolder == catalogTabTopics {
		if q == "" {
			return tabs, nil, nil
		}
		activeFolder = ""
	} else if activeFolder != "" {
		// A folder with no tab (its sessions hidden by a harness filter, or all stale) shows
		// All, with or without a search: searching it would only ever find nothing.
		foundTab := false
		for _, t := range tabs {
			if t.Cwd == activeFolder {
				foundTab = true
				break
			}
		}
		if !foundTab {
			activeFolder = ""
		}
	}

	var filtered []catalogEntry
	hiddenOlderCount := 0
	shownOlderCount := 0
	switch {
	case activeFolder == catalogTabNotes:
		// Dedicated Notes & Parked tab: show all cross-project parked briefs & notes (current project ranked on top).
		for _, e := range baseFiltered {
			if e.Parked != nil {
				filtered = append(filtered, e)
			}
		}
	case activeFolder == catalogTabArchived:
		// Archived tab: every session from archived folders (grouped by folder below).
		for _, e := range baseFiltered {
			if isArchived(e) {
				filtered = append(filtered, e)
			}
		}
	case activeFolder == "":
		if q != "" {
			// Active search on All finds matching sessions, parked briefs, and notes across every project (including >3d).
			filtered = baseFiltered
		} else {
			// All tab: 100% pure sessions (parked & notes live in their own tab). Archived folders
			// stay out, except sessions waiting on your input so blocked work is never hidden.
			for _, e := range baseFiltered {
				if e.Parked != nil {
					continue
				}
				if isArchived(e) && e.Status != core.StateNeedsInput {
					continue
				}
				if isStale(e) {
					if !m.catalogShowOlder {
						hiddenOlderCount++
						continue
					}
					shownOlderCount++
				}
				filtered = append(filtered, e)
			}
		}
	default:
		// Project folder tab: 100% pure sessions for that folder (including >3d during / search).
		wantDir := projectRootForTab(activeFolder)
		for _, e := range baseFiltered {
			if e.Parked != nil || catalogTabDir(e) != wantDir {
				continue
			}
			if q == "" && isStale(e) {
				if !m.catalogShowOlder && !showFolderHistory {
					hiddenOlderCount++
					continue
				}
				shownOlderCount++
			}
			filtered = append(filtered, e)
		}
	}

	// Split out YOUR TURN (blocked: approval / unseen error / question), UNREAD (finished since you
	// looked), WORKING (parent or subagents active), PARKED (self-contained /park briefs), and
	// NOTES (/note quick notes). Pinned sessions stay in their natural group, ranked first.
	var yourTurn, unread, working, parked, notes, rest, subagents []catalogEntry
	for _, e := range filtered {
		switch {
		case e.ParentTaskID != "" && !e.YourTurn && q == "":
			// Sessions another session started keep out of the user's own: one section, below.
			// One that needs you still goes to NEEDS YOU; a search shows them where they match.
			subagents = append(subagents, e)
		case e.Parked != nil && e.Parked.Kind == "note":
			notes = append(notes, e)
		case e.Parked != nil:
			parked = append(parked, e)
		case e.YourTurn:
			yourTurn = append(yourTurn, e)
		case e.Working:
			working = append(working, e)
		case e.Unread:
			unread = append(unread, e)
		default:
			rest = append(rest, e)
		}
	}

	sort.Slice(yourTurn, func(i, j int) bool {
		ri, rj := yourTurnRank(yourTurn[i]), yourTurnRank(yourTurn[j])
		if ri != rj {
			return ri < rj
		}
		if !yourTurn[i].UpdatedAt.Equal(yourTurn[j].UpdatedAt) {
			return yourTurn[i].UpdatedAt.After(yourTurn[j].UpdatedAt)
		}
		return yourTurn[i].SessionKey < yourTurn[j].SessionKey
	})
	pinnedThenRecent := func(list []catalogEntry) {
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].Pinned != list[j].Pinned {
				return list[i].Pinned
			}
			if !list[i].UpdatedAt.Equal(list[j].UpdatedAt) {
				return list[i].UpdatedAt.After(list[j].UpdatedAt)
			}
			return list[i].SessionKey < list[j].SessionKey
		})
	}
	pinnedThenRecent(unread)
	sortCatalogSessions(working)
	pinnedThenRecent(rest)
	rankCwd := activeFolder
	if rankCwd == "" || isVirtualFolderTab(rankCwd) {
		rankCwd = m.activeTaskCwd()
	}
	sort.Slice(parked, func(i, j int) bool {
		si, sj := isSameProjectCwd(parked[i].Cwd, rankCwd), isSameProjectCwd(parked[j].Cwd, rankCwd)
		if si != sj {
			return si
		}
		return parked[i].UpdatedAt.After(parked[j].UpdatedAt)
	})
	sort.Slice(notes, func(i, j int) bool {
		si, sj := isSameProjectCwd(notes[i].Cwd, rankCwd), isSameProjectCwd(notes[j].Cwd, rankCwd)
		if si != sj {
			return si
		}
		return notes[i].UpdatedAt.After(notes[j].UpdatedAt)
	})

	var groups []catalogGroup
	modeName := catalogGroupOrder[m.catalogGroupIdx%len(catalogGroupOrder)]
	// Inside a specific project folder tab, grouping by folder is redundant — keep the
	// standard NEEDS YOU / UNREAD / WORKING / RECENT sections instead.
	if modeName == "folder" && activeFolder != "" && !isVirtualFolderTab(activeFolder) {
		modeName = "inbox"
	}
	if modeName == "folder" && m.catalogHostFilter != "" {
		rest = append(append(append(yourTurn, unread...), working...), rest...)
		yourTurn, unread, working = nil, nil, nil
	}
	if len(yourTurn) > 0 {
		groups = append(groups, catalogGroup{
			Label:   "▲ NEEDS YOU",
			Kind:    "your_turn",
			Pinned:  true,
			Entries: yourTurn,
		})
	}
	if len(unread) > 0 {
		groups = append(groups, catalogGroup{
			Label:   "● UNREAD",
			Kind:    "unread",
			Pinned:  true,
			Entries: unread,
		})
	}
	if len(working) > 0 {
		groups = append(groups, catalogGroup{
			Label:   "WORKING",
			Kind:    "working",
			Pinned:  true,
			Entries: working,
		})
	}

	// Group remaining idle sessions by inbox (flat recent), folder, or provider.
	if activeFolder == catalogTabArchived && q == "" {
		modeName = "folder" // Archived is browsed by folder.
	}
	if modeName == "inbox" {
		if len(rest) > 0 {
			groups = append(groups, catalogGroup{
				Label:   "RECENT",
				Kind:    "recent",
				Entries: rest,
			})
		}
	} else {
		buckets := make(map[string][]catalogEntry)
		var keys []string
		for _, e := range rest {
			var k string
			if modeName == "folder" {
				k = catalogProjectDir(e)
				if k == "" {
					k = "(no folder)"
				}
			} else {
				k = string(e.Harness)
			}
			if _, ok := buckets[k]; !ok {
				keys = append(keys, k)
			}
			buckets[k] = append(buckets[k], e)
		}
		sort.Slice(keys, func(i, j int) bool {
			if modeName == "provider" {
				return harnessIndex(core.Harness(keys[i])) < harnessIndex(core.Harness(keys[j]))
			}
			// Folder order ranks by each folder's most recent session; after pinnedThenRecent
			// the first entry may be an older pinned session.
			ti, tj := newestUpdatedAt(buckets[keys[i]]), newestUpdatedAt(buckets[keys[j]])
			if !ti.Equal(tj) {
				return ti.After(tj)
			}
			return keys[i] < keys[j]
		})
		for _, k := range keys {
			groups = append(groups, catalogGroup{
				Label:   k,
				Kind:    modeName,
				Entries: buckets[k],
			})
		}
	}
	if len(subagents) > 0 {
		sort.Slice(subagents, func(i, j int) bool {
			if subagents[i].UpdatedAt.Equal(subagents[j].UpdatedAt) {
				return subagents[i].SessionKey < subagents[j].SessionKey
			}
			return subagents[i].UpdatedAt.After(subagents[j].UpdatedAt)
		})
		groups = append(groups, catalogGroup{
			Label:   "SUB-AGENTS",
			Kind:    "subagents",
			Entries: capSubagents(subagents, m.catalogSubagentsAll),
			Total:   len(subagents),
		})
	}
	if len(parked) > 0 {
		groups = append(groups, catalogGroup{
			Label:   "❖ PARKED",
			Kind:    "parked",
			Entries: parked,
		})
	}
	if len(notes) > 0 {
		groups = append(groups, catalogGroup{
			Label:   "✎ NOTES",
			Kind:    "notes",
			Entries: notes,
		})
	}
	if q == "" && !isVirtualFolderTab(activeFolder) {
		if !m.catalogShowOlder && (hiddenOlderCount > 0 || (!m.browsingPeerHost() && m.catalogUsedMaxAge && !m.catalogLoading)) {
			title := "Load older sessions (>3d)"
			count := 1
			if hiddenOlderCount > 0 {
				noun := "sessions"
				if hiddenOlderCount == 1 {
					noun = "session"
				}
				title = fmt.Sprintf("Load %d older %s (>3d)", hiddenOlderCount, noun)
				count = hiddenOlderCount
			}
			groups = append(groups, catalogGroup{
				Kind: "load_more",
				Entries: []catalogEntry{{
					SessionKey:    "__load_more__",
					Title:         title,
					LoadMoreOlder: count,
				}},
			})
		} else if m.catalogShowOlder && shownOlderCount > 0 {
			noun := "sessions"
			if shownOlderCount == 1 {
				noun = "session"
			}
			groups = append(groups, catalogGroup{
				Kind: "load_more",
				Entries: []catalogEntry{{
					SessionKey:    "__hide_older__",
					Title:         fmt.Sprintf("Hide %d older %s (>3d)", shownOlderCount, noun),
					LoadMoreOlder: -1,
				}},
			})
		}
	}

	var flat []catalogEntry
	for _, g := range groups {
		flat = append(flat, g.Entries...)
	}
	return tabs, groups, flat
}

// Activity can change on every tick. Use the session identity to break title ties
// so even identically named sessions keep their positions as they stream.
func sortCatalogSessions(entries []catalogEntry) {
	sort.Slice(entries, func(i, j int) bool {
		a, b := &entries[i], &entries[j]
		if a.Pinned != b.Pinned {
			return a.Pinned
		}
		left, right := strings.ToLower(strings.TrimSpace(a.Title)), strings.ToLower(strings.TrimSpace(b.Title))
		if left != right {
			return left < right
		}
		return a.SessionKey < b.SessionKey
	})
}

// catalogSubagentCap is how many sub-agents the SUB-AGENTS section shows before the rest
// fold into one "N more sub-agents" row; working ones are always shown on top of it.
const catalogSubagentCap = 5

// capSubagents trims the SUB-AGENTS section (newest first) to every working sub-agent plus
// the newest others up to catalogSubagentCap, in their recency order, and closes with a
// toggle row: "N more sub-agents", or "Show fewer" while all are shown. Nothing hidden, no row.
func capSubagents(subagents []catalogEntry, showAll bool) []catalogEntry {
	keep := make([]bool, len(subagents))
	budget := catalogSubagentCap
	for i, e := range subagents {
		if e.Working {
			keep[i] = true
			budget--
		}
	}
	for i := range subagents {
		if !keep[i] && budget > 0 {
			keep[i] = true
			budget--
		}
	}
	var shown []catalogEntry
	for i, e := range subagents {
		if keep[i] {
			shown = append(shown, e)
		}
	}
	hidden := len(subagents) - len(shown)
	if hidden == 0 {
		return subagents
	}
	if showAll {
		return append(append([]catalogEntry(nil), subagents...), catalogEntry{
			SessionKey:    "__subagents_fewer__",
			Title:         "Show fewer",
			SubagentsMore: -1,
		})
	}
	noun := "sub-agents"
	if hidden == 1 {
		noun = "sub-agent"
	}
	return append(shown, catalogEntry{
		SessionKey:    "__subagents_more__",
		Title:         fmt.Sprintf("%d more %s", hidden, noun),
		SubagentsMore: hidden,
	})
}

// toggleCatalogSubagents expands or collapses the SUB-AGENTS section from its toggle row. A
// collapse hides the rows below the cursor's, so the cursor follows the row to its new place.
func (m *Model) toggleCatalogSubagents(sel catalogEntry) tea.Cmd {
	m.catalogSubagentsAll = sel.SubagentsMore > 0
	if !m.catalogSubagentsAll {
		_, _, flat := m.buildCatalog()
		for i, e := range flat {
			if e.SubagentsMore != 0 {
				m.catalogCursor = i
				break
			}
		}
	}
	return m.ensureSelectedPeekCmd()
}

// needsYouWord is the header label for n sessions blocked on the user ("1 needs you").
func needsYouWord(n int) string {
	if n == 1 {
		return "needs you"
	}
	return "need you"
}

func newestUpdatedAt(entries []catalogEntry) time.Time {
	var newest time.Time
	for _, e := range entries {
		if e.UpdatedAt.After(newest) {
			newest = e.UpdatedAt
		}
	}
	return newest
}

func (m *Model) openCatalog() tea.Cmd {
	m.mode = modeCatalog
	m.catalogHostPicker = false
	m.catalogAsking = false
	m.sidebarFocused = false
	m.sidebarSection = sidebarSessions
	m.hqSideFocused = false
	m.hqDrawerOpen = false
	m.hqVisitTaskID, m.hqVisitRootID = "", ""
	m.closeHQFolders()
	m.catalogSearchMode = false
	// A search is transient: coming back to the Catalog starts from the full inbox.
	var clearSearch tea.Cmd
	if len(m.catalogQuery) > 0 {
		m.catalogQuery = nil
		clearSearch = m.exitCatalogSearch()
	}
	m.catalogFolderFocus = false
	m.catalogFolderQuery = nil
	_, _, flat := m.buildCatalog()
	m.catalogCursor = 0
	found := false
	for i, e := range flat {
		if e.TaskID != "" && e.TaskID == m.activeTaskID {
			m.catalogCursor = i
			found = true
			break
		}
	}
	if !found {
		if rootID := m.activeHQRootID(); rootID != "" {
			if rootSnap, ok := m.mgr.SnapshotMeta(rootID); ok && rootSnap.Task.Cwd != "" {
				hqDir := hqProjectRoot(rootSnap.Task.Cwd)
				for i, e := range flat {
					if !e.isToggleRow() && e.RemoteTaskID == "" && e.Cwd != "" && hqProjectRoot(e.Cwd) == hqDir {
						m.catalogCursor = i
						break
					}
				}
			}
		}
	}
	var cmds []tea.Cmd
	if cmd := m.refreshCatalogHosts(false); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if !m.catalogHostChosen && !m.catalogHostPicker {
		m.openCatalogHostPicker()
	}
	if clearSearch != nil {
		cmds = append(cmds, clearSearch)
	}
	if cmd := m.ensureSelectedPeekCmd(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if !m.catalogLoading && !m.lastCatalogScan.IsZero() && time.Since(m.lastCatalogScan) > 5*time.Second {
		cmds = append(cmds, m.startCatalogScanCmd())
	}
	if len(cmds) == 0 {
		return nil
	}
	return tea.Batch(cmds...)
}

func (m *Model) updateCatalog(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.catalogImporting {
		return m, nil
	}
	if m.catalogHostPicker {
		return m.updateCatalogHostPicker(msg)
	}

	if m.catalogSearchMode {
		switch msg.String() {
		case "ctrl+c":
			return m.requestQuit("Ctrl+C")
		case "esc":
			m.catalogSearchMode = false
			m.catalogQuery = nil
			m.catalogCursor = 0
			return m, m.exitCatalogSearch()
		case "tab", "shift+tab":
			tabs, _, _ := m.buildCatalog()
			var searchTabs []folderTab
			for _, t := range tabs {
				if t.Cwd != catalogTabTopics {
					searchTabs = append(searchTabs, t)
				}
			}
			if len(searchTabs) > 1 {
				idx := 0
				for i, t := range searchTabs {
					if t.Cwd == m.catalogFolder {
						idx = i
						break
					}
				}
				if msg.String() == "tab" {
					idx = (idx + 1) % len(searchTabs)
				} else {
					idx = (idx - 1 + len(searchTabs)) % len(searchTabs)
				}
				m.catalogFolder = searchTabs[idx].Cwd
				m.catalogFolderChosen = true
				m.catalogCursor = 0
			}
			return m, m.ensureSelectedPeekCmd()
		case "down", "ctrl+n":
			_, _, flat := m.buildCatalog()
			if len(flat) == 0 {
				m.catalogCursor = 0
			} else if m.catalogCursor >= len(flat) {
				m.catalogCursor = len(flat) - 1
			} else if m.catalogCursor < len(flat)-1 {
				m.catalogCursor++
			}
			return m, m.ensureSelectedPeekCmd()
		case "up", "ctrl+p":
			_, _, flat := m.buildCatalog()
			if len(flat) == 0 {
				m.catalogCursor = 0
			} else if m.catalogCursor >= len(flat) {
				m.catalogCursor = len(flat) - 1
			} else if m.catalogCursor > 0 {
				m.catalogCursor--
			}
			return m, m.ensureSelectedPeekCmd()
		case "pgdown":
			_, _, flat := m.buildCatalog()
			if len(flat) > 0 {
				step := max(1, (m.height-8)/2)
				m.catalogCursor = min(len(flat)-1, m.catalogCursor+step)
			}
			return m, m.ensureSelectedPeekCmd()
		case "pgup":
			if m.catalogCursor > 0 {
				step := max(1, (m.height-8)/2)
				m.catalogCursor = max(0, m.catalogCursor-step)
			}
			return m, m.ensureSelectedPeekCmd()
		case "enter":
			m.catalogSearchMode = false
			// Open the highlighted match straight away (the search clears when you come back).
			if _, _, flat := m.buildCatalog(); len(flat) > 0 && len(m.catalogQuery) > 0 {
				return m.updateCatalog(msg)
			}
		default:
			prev := string(m.catalogQuery)
			m.catalogQuery = editLineBuf(m.catalogQuery, msg)
			if string(m.catalogQuery) != prev {
				m.catalogCursor = 0
				return m, m.ensureSelectedPeekCmd()
			}
		}
		return m, nil
	}

	if m.briefFocus && m.briefDrawn && !m.catalogFolderFocus {
		if cmd, ok := m.updateBriefPane(msg); ok {
			return m, cmd
		}
	}

	if len(m.catalogFolderQuery) == 0 {
		switch msg.String() {
		case "alt+t":
			m.catalogFolder = catalogTabTopics
			m.catalogFolderChosen = true
			m.catalogFolderFocus = false
			m.catalogCursor = 0
			return m, nil
		case "B", "F":
			return m, m.toggleBriefPane()
		case "A":
			m.openCatalogAsk()
			return m, nil
		}
	}

	tabs, _, flat := m.buildCatalog()
	if m.catalogCursor >= len(flat) && len(flat) > 0 {
		m.catalogCursor = len(flat) - 1
	}
	if len(flat) > 0 && m.catalogCursor >= 0 && flat[m.catalogCursor].RemoteTaskID != "" {
		switch msg.String() {
		case " ", "*", "b", "ctrl+o", "o", "f", "r", "p", "x", "d", "H", "-":
			if !m.catalogFolderFocus {
				m.setToast("Open the session on its host with Enter")
				return m, nil
			}
		}
	}

	cycleFolder := func(delta int) tea.Cmd {
		if len(tabs) <= 1 {
			return nil
		}
		cur := 0
		for i, t := range tabs {
			if t.Cwd == m.catalogFolder {
				cur = i
				break
			}
		}
		next := (cur + delta + len(tabs)) % len(tabs)
		return m.selectCatalogFolder(tabs[next].Cwd)
	}

	// Folder-bar focus mode: ←/→ pick folders or start typing any characters to filter folders live.
	if m.catalogFolderFocus {
		if len(tabs) == 0 && len(m.catalogFolderQuery) == 0 {
			m.catalogFolderFocus = false
		} else {
			visibleTabs := tabs
			if len(m.catalogFolderQuery) > 0 {
				visibleTabs = filterFolderTabs(tabs, string(m.catalogFolderQuery))
			}
			cycleVisibleFolder := func(delta int) tea.Cmd {
				if len(visibleTabs) == 0 {
					return nil
				}
				cur := 0
				for i, t := range visibleTabs {
					if t.Cwd == m.catalogFolder {
						cur = i
						break
					}
				}
				next := (cur + delta + len(visibleTabs)) % len(visibleTabs)
				return m.selectCatalogFolder(visibleTabs[next].Cwd)
			}
			applyFolderQuery := func() tea.Cmd {
				if m.browsingPeerHost() {
					return m.selectFolderSearchMatch(false)
				}
				return tea.Batch(m.selectFolderSearchMatch(false), m.scanCatalogFolderHistory())
			}

			switch msg.String() {
			case "ctrl+c":
				return m.requestQuit("Ctrl+C")
			case "left", "shift+tab", "[":
				return m, cycleVisibleFolder(-1)
			case "right", "tab", "]":
				return m, cycleVisibleFolder(1)
			case "up":
				// ↑ from the bar goes all the way out, to the leftmost tab (All).
				if len(visibleTabs) > 0 {
					return m, m.selectCatalogFolder(visibleTabs[0].Cwd)
				}
				return m, nil
			case "down":
				m.catalogFolderFocus = false
				m.catalogFolderQuery = nil
				return m, m.ensureSelectedPeekCmd()
			case "enter":
				if len(m.catalogFolderQuery) > 0 && len(visibleTabs) == 0 {
					if m.browsingPeerHost() {
						m.setToast("No matching folder on this host")
						return m, nil
					}
					if m.catalogFolderHistory.loading {
						return m, nil
					}
					m.openNewFolderSession(string(m.catalogFolderQuery))
					return m, nil
				}
				m.catalogFolderFocus = false
				m.catalogFolderQuery = nil
				return m, m.ensureSelectedPeekCmd()
			case "+", "ctrl+n":
				if m.browsingPeerHost() {
					m.setToast("Choose This host to start a local session")
					return m, nil
				}
				m.openNewFolderSession(string(m.catalogFolderQuery))
				return m, nil
			case "esc":
				if len(m.catalogFolderQuery) > 0 {
					m.catalogFolderQuery = nil
				} else {
					m.catalogFolderFocus = false
				}
				return m, nil
			case "backspace", "ctrl+h":
				if len(m.catalogFolderQuery) > 0 {
					m.catalogFolderQuery = m.catalogFolderQuery[:len(m.catalogFolderQuery)-1]
					if len(m.catalogFolderQuery) > 0 {
						return m, applyFolderQuery()
					}
				}
				return m, nil
			case "ctrl+u":
				if len(m.catalogFolderQuery) > 0 {
					m.catalogFolderQuery = nil
					return m, nil
				}
				return m, nil
			case "0":
				if len(m.catalogFolderQuery) == 0 {
					m.catalogFilterH = ""
					m.catalogFolder = ""
					m.catalogFolderChosen = true
					m.catalogCursor = 0
					return m, m.ensureSelectedPeekCmd()
				}
				m.catalogFolderQuery = append(m.catalogFolderQuery, '0')
				return m, applyFolderQuery()
			case "*":
				m.toggleFolderPin(m.catalogFolder)
				return m, nil
			case "-":
				if len(m.catalogFolderQuery) > 0 {
					m.catalogFolderQuery = append(m.catalogFolderQuery, '-')
					return m, applyFolderQuery()
				}
				if m.catalogFolder == catalogTabArchived {
					m.setToast("Pick a session in ⊘ Archived and press H to restore its folder")
					return m, nil
				}
				m.toggleFolderArchive(m.catalogFolder)
				return m, m.ensureSelectedPeekCmd()
			case "/":
				m.catalogFolderFocus = false
				m.catalogFolderQuery = nil
				return m, m.enterCatalogSearch()
			case "?":
				m.openHelp(modeCatalog)
				return m, nil
			default:
				if msg.Type == tea.KeyRunes && len(msg.Runes) > 0 {
					m.catalogFolderQuery = append(m.catalogFolderQuery, msg.Runes...)
					return m, applyFolderQuery()
				}
				if msg.Type == tea.KeySpace {
					m.catalogFolderQuery = append(m.catalogFolderQuery, ' ')
					return m, applyFolderQuery()
				}
			}
			return m, nil
		}
	}

	if m.catalogTopicsActive() {
		if cmd, handled := m.updateCatalogTopics(msg); handled {
			return m, cmd
		}
	}

	switch msg.String() {
	case "ctrl+c":
		return m.requestQuit("Ctrl+C")

	case "esc":
		if m.cancelPendingHostSwitch(true) {
			return m, nil
		}
		if len(m.catalogQuery) > 0 {
			// A search is still filtering the list: Esc clears it first.
			m.catalogQuery = nil
			m.catalogCursor = 0
			return m, m.exitCatalogSearch()
		}
		if m.catalogFilterH != "" {
			// So is a harness filter (1/2/3).
			m.catalogFilterH = ""
			m.catalogCursor = 0
			m.setToast("Showing every harness's sessions")
			return m, m.ensureSelectedPeekCmd()
		}
		if len(m.catalogHosts) > 0 {
			m.openCatalogHostPicker()
			return m, nil
		}
		if m.activeTaskID != "" {
			if _, ok := m.mgr.Snapshot(m.activeTaskID); ok {
				m.mode = modeChat
				m.scrollFromBottom = 0
				return m, nil
			}
		}
		return m, nil

	case "left", "h", "t":
		// Even a single folder tab: the bar also holds "+" (a new folder) and type-to-filter.
		// In standalone folder-scoped mode there is no multi-folder bar to climb into.
		if m.scopeDir == "" && len(tabs) > 0 {
			m.catalogFolderFocus, m.briefFocus = true, false
		}
		return m, nil

	case "tab", "]":
		return m, cycleFolder(1)

	case "shift+tab", "[":
		return m, cycleFolder(-1)

	case "M":
		m.openCatalogHostPickerExplicit()
		return m, nil

	case "Q", "D":
		return m, m.openHQFromCatalog(flat)

	case "up", "k":
		if m.catalogCursor > 0 {
			m.catalogCursor--
			return m, m.ensureSelectedPeekCmd()
		}
		if m.scopeDir == "" && len(tabs) > 0 {
			m.catalogFolderFocus, m.briefFocus = true, false
		}
		return m, nil

	case "down", "j":
		if m.catalogCursor < len(flat)-1 {
			m.catalogCursor++
		}
		return m, m.ensureSelectedPeekCmd()

	case "g":
		m.catalogGroupIdx = (m.catalogGroupIdx + 1) % len(catalogGroupOrder)
		m.catalogCursor = 0
		return m, m.ensureSelectedPeekCmd()

	case "v":
		m.showPeek = !m.showPeek
		if m.showPeek {
			return m, m.ensureSelectedPeekCmd()
		}
		return m, nil

	case " ":
		if len(flat) > 0 {
			sel := flat[m.catalogCursor]
			if sel.isToggleRow() {
				return m, nil
			}
			if sel.NeedsReply {
				if m.onRemoteHost() {
					mgr, key, at := m.mgr, sel.SessionKey, sel.UpdatedAt
					m.enqueueRemoteMetaMutation(key, func(meta *core.SessionMeta) {
						meta.QuestionDismissedAt = at
					}, "DismissSessionQuestion", func() { mgr.DismissSessionQuestion(key, at) }, key, at)
				} else {
					m.mgr.DismissSessionQuestion(sel.SessionKey, sel.UpdatedAt)
				}
				m.setToast("Dismissed question: " + truncateDisplay(sel.Title, 28))
			} else if sel.Unread || sel.Failed {
				seenAt := time.Now()
				if sel.UpdatedAt.After(seenAt) {
					seenAt = sel.UpdatedAt
				}
				if m.onRemoteHost() {
					mgr, key := m.mgr, sel.SessionKey
					m.enqueueRemoteMetaMutation(key, func(meta *core.SessionMeta) {
						meta.LastSeenAt = seenAt
						meta.MarkedUnread = false
					}, "MarkSessionSeen", func() { mgr.MarkSessionSeen(key, seenAt) }, key, seenAt)
				} else {
					m.mgr.MarkSessionSeen(sel.SessionKey, seenAt)
				}
				m.setToast("Marked seen: " + truncateDisplay(sel.Title, 28))
			} else {
				if m.onRemoteHost() {
					mgr, key := m.mgr, sel.SessionKey
					m.enqueueRemoteMetaMutation(key, func(meta *core.SessionMeta) {
						meta.MarkedUnread = true
					}, "MarkSessionUnread", func() { mgr.MarkSessionUnread(key) }, key)
				} else {
					m.mgr.MarkSessionUnread(sel.SessionKey)
				}
				m.setToast("Marked unread: " + truncateDisplay(sel.Title, 28))
			}
		}
		return m, m.ensureSelectedPeekCmd()

	case "*", "b":
		if len(flat) > 0 {
			sel := flat[m.catalogCursor]
			if sel.isToggleRow() {
				return m, nil
			}
			pinned := m.mgr.ToggleSessionPin(sel.SessionKey)
			m.updateRemoteMetaCache(sel.SessionKey, func(meta *core.SessionMeta) {
				meta.Pinned = pinned
			})
			if pinned {
				m.setToast("📌 Pinned: " + truncateDisplay(sel.Title, 28))
			} else {
				m.setToast("Unpinned: " + truncateDisplay(sel.Title, 28))
			}
		}
		return m, m.ensureSelectedPeekCmd()

	case "m":
		m.catalogShowOlder = !m.catalogShowOlder
		if m.catalogShowOlder {
			if m.catalogUsedMaxAge {
				m.setToast("Loading older sessions (>3d)…")
				return m, m.startCatalogScanCmd()
			}
			m.setToast("Showing older sessions (>3d)")
		} else {
			m.catalogCursor = 0
			m.setToast("Hiding sessions older than 3 days")
		}
		return m, m.ensureSelectedPeekCmd()

	case "P":
		m.toggleFolderPin(m.catalogFolder)
		return m, nil

	case "H", "-":
		m.toggleFolderArchive(m.archiveTargetCwd(flat))
		return m, m.ensureSelectedPeekCmd()

	case "ctrl+o":
		if m.onRemoteHost() {
			m.setToast("Native CLI works on this computer's sessions, not on @" + m.activeHost.Name)
			return m, nil
		}
		if len(flat) > 0 && !flat[m.catalogCursor].isToggleRow() {
			sel := flat[m.catalogCursor]
			seenAt := time.Now()
			if sel.UpdatedAt.After(seenAt) {
				seenAt = sel.UpdatedAt
			}
			m.mgr.MarkSessionSeen(sel.SessionKey, seenAt)
			if sel.TaskID != "" {
				return m, m.launchNativeCLI(sel.TaskID)
			}
			cmd, err := adapter.NativeResumeCommand(sel.Harness, sel.NativeID, sel.Cwd)
			if err != nil {
				m.setErrorToast("Native CLI error: " + err.Error())
				return m, nil
			}
			m.clearHover()
			if cmd.Stdout == nil {
				cmd.Stdout = os.Stdout
			}
			return m, tea.ExecProcess(cmd, func(err error) tea.Msg {
				return nativeExitMsg{err: err}
			})
		}
		return m, nil

	case "0":
		m.catalogFilterH = ""
		m.catalogFolder = ""
		m.catalogFolderChosen = true
		m.catalogCursor = 0
		return m, m.ensureSelectedPeekCmd()
	case "1", "2", "3":
		m.catalogFilterH = map[string]core.Harness{"1": core.HarnessAgy, "2": core.HarnessCodex, "3": core.HarnessClaude}[msg.String()]
		m.catalogCursor = 0
		m.setToast("Showing only " + harnessDisplayName(m.catalogFilterH) + " sessions · 0 or Esc shows all")
		return m, m.ensureSelectedPeekCmd()

	case "/":
		return m, m.enterCatalogSearch()

	case "?":
		m.openHelp(modeCatalog)
		return m, nil

	case "u":
		return m, m.openUsagePanel()

	case "L":
		m.openLog(modeCatalog)
		return m, nil

	case "R":
		return m, m.openRemotePanel()

	case "T":
		m.openThemePanel("")
		return m, nil

	case "ctrl+r":
		return m, tea.Batch(m.startCatalogScanCmd(), m.refreshCatalogHosts(true))

	case "alt+p", "π":
		for _, t := range tabs {
			if t.Cwd == catalogTabNotes {
				m.catalogFolder = catalogTabNotes
				m.catalogFolderChosen = true
				m.catalogFolderFocus = false
				m.catalogCursor = 0
				return m, m.ensureSelectedPeekCmd()
			}
		}
		m.setToast("No notes or parked items yet (/note or /park in a chat)")
		return m, nil

	case "enter", "right":
		if len(flat) == 0 {
			if m.browsingPeerHost() {
				m.setToast("No sessions available on " + m.catalogHostLabel())
				return m, nil
			}
			cwd := m.catalogFolder
			if isVirtualFolderTab(cwd) {
				cwd = m.activeTaskCwd()
			}
			m.openNewTaskModal(false, "", cwd)
			return m, nil
		}
		sel := flat[m.catalogCursor]
		if sel.SubagentsMore != 0 {
			return m, m.toggleCatalogSubagents(sel)
		}
		if sel.LoadMoreOlder != 0 {
			m.catalogShowOlder = sel.LoadMoreOlder > 0
			if m.catalogShowOlder && m.catalogUsedMaxAge {
				m.setToast("Loading older sessions (>3d)…")
				return m, m.startCatalogScanCmd()
			}
			if !m.catalogShowOlder {
				m.catalogCursor = 0
			}
			return m, m.ensureSelectedPeekCmd()
		}
		if sel.Parked != nil {
			m.openDelegateParked(*sel.Parked)
			return m, nil
		}
		return m, m.openCatalogSession(sel)

	case "n":
		cwd := m.catalogFolder
		if isPeerCatalogFolder(cwd) || m.browsingPeerHost() {
			m.setToast("Choose This host to start a local session")
			return m, nil
		}
		if isVirtualFolderTab(cwd) {
			cwd = m.activeTaskCwd()
		}
		if cwd == "" && len(flat) > 0 && flat[m.catalogCursor].RemoteTaskID == "" {
			cwd = flat[m.catalogCursor].Cwd
		}
		m.openNewTaskModal(false, "", cwd)
		return m, nil

	case "f":
		if len(flat) > 0 && !flat[m.catalogCursor].isToggleRow() {
			sel := flat[m.catalogCursor]
			return m, m.openForkModal(sel.TaskID, sel.Discovered, sel.Cwd)
		}
		m.openNewTaskModal(false, "", "")
		return m, nil

	case "r":
		if len(flat) == 0 || flat[m.catalogCursor].isToggleRow() {
			return m, nil
		}
		sel := flat[m.catalogCursor]
		if sel.TaskID != "" {
			m.prevMode = modeCatalog
			m.renameTaskID = sel.TaskID
			m.renameBuf = []rune(sel.Title)
			m.mode = modeRename
			return m, nil
		}
		// Import external session first, then immediately open rename prompt.
		m.prevMode = modeCatalog
		return m, m.importEntryCmd(sel, true)

	case "y":
		if m.onRemoteHost() {
			m.setToast("Provider permission defaults can only be changed on @" + m.activeHost.Name + " directly")
			return m, nil
		}
		var targetH core.Harness
		if len(flat) > 0 && m.catalogCursor < len(flat) {
			targetH = flat[m.catalogCursor].Harness
		}
		m.openPermissionsPanel(targetH)
		return m, nil

	case "p":
		if len(flat) > 0 && flat[m.catalogCursor].TaskID != "" {
			sel := flat[m.catalogCursor]
			if next, err := m.mgr.TogglePermissionMode(sel.TaskID); err != nil {
				m.setErrorToast(err.Error())
			} else {
				m.setToast(fmt.Sprintf("%s permissions: %s", sel.Title, next))
			}
		} else if len(flat) > 0 {
			m.setToast("Open session first (Enter) to change permission mode")
		}
		return m, nil

	case "x", "d":
		if len(flat) > 0 && flat[m.catalogCursor].Parked != nil {
			sel := flat[m.catalogCursor]
			m.prevMode = modeCatalog
			m.killParkedID = sel.Parked.ID
			m.killTaskID = ""
			m.killTaskName = sel.Title
			m.mode = modeConfirmKill
		} else if len(flat) > 0 && flat[m.catalogCursor].TaskID != "" {
			sel := flat[m.catalogCursor]
			m.prevMode = modeCatalog
			m.killParkedID = ""
			m.killTaskID = sel.TaskID
			m.killTaskName = sel.Title
			m.mode = modeConfirmKill
		} else if len(flat) > 0 {
			m.setToast("External session — only dxh-managed sessions can be killed here")
		}
		return m, nil

	case "o":
		if len(flat) == 0 {
			return m, nil
		}
		sel := flat[m.catalogCursor]
		if sel.SubagentsMore != 0 {
			return m, m.toggleCatalogSubagents(sel)
		}
		if sel.LoadMoreOlder != 0 {
			m.catalogShowOlder = sel.LoadMoreOlder > 0
			if m.catalogShowOlder && m.catalogUsedMaxAge {
				m.setToast("Loading older sessions (>3d)…")
				return m, m.startCatalogScanCmd()
			}
			if !m.catalogShowOlder {
				m.catalogCursor = 0
			}
			return m, m.ensureSelectedPeekCmd()
		}
		if sel.Parked != nil {
			if sel.Parked.SourceTaskID != "" {
				if _, ok := m.mgr.Snapshot(sel.Parked.SourceTaskID); ok {
					m.setActiveTask(sel.Parked.SourceTaskID)
					m.mode = modeChat
					return m, m.syncHistoryCmd(sel.Parked.SourceTaskID, false, false)
				}
			}
			m.setToast("Press Enter to delegate this parked discussion to an agent")
			return m, nil
		}
		if m.onRemoteHost() {
			m.setToast("Native CLI works on this computer's sessions, not on @" + m.activeHost.Name)
			return m, nil
		}
		if sel.TaskID != "" {
			m.activeTaskID = sel.TaskID
			return m, m.launchNativeCLI(sel.TaskID)
		}
		cmd, err := adapter.NativeResumeCommand(sel.Harness, sel.NativeID, sel.Cwd)
		if err != nil {
			m.setErrorToast("Native CLI error: " + err.Error())
			return m, nil
		}
		m.clearHover()
		if cmd.Stdout == nil {
			cmd.Stdout = os.Stdout
		}
		return m, tea.ExecProcess(cmd, func(err error) tea.Msg {
			return nativeExitMsg{err: err}
		})
	}
	return m, nil
}

func (m *Model) syncHistoryCmd(taskID string, force, manual bool) tea.Cmd {
	if snap, ok := m.mgr.Snapshot(taskID); ok {
		hasMsgs := false
		for _, it := range snap.Timeline {
			if it.Kind == "user" || it.Kind == "assistant" {
				hasMsgs = true
				break
			}
		}
		if force || (!hasMsgs && snap.NativeID != "") {
			m.historyLoading = true
		}
	}
	mgr := m.mgr
	hostSeq := m.hostSwitchSeq
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		n, err := mgr.SyncHistory(ctx, taskID, force)
		return historySyncMsg{hostSeq: hostSeq, taskID: taskID, count: n, manual: manual, err: err}
	}
}

func (m *Model) loadOlderHistoryCmd(taskID string) tea.Cmd {
	if taskID == "" || m.mgr == nil {
		return nil
	}
	if m.olderHistoryLoading && m.olderHistoryTaskID == taskID {
		return nil
	}
	if !m.olderHistoryBlockedUntil.IsZero() && time.Now().Before(m.olderHistoryBlockedUntil) {
		return nil
	}
	m.olderHistoryLoading = true
	m.olderHistoryTaskID = taskID
	mgr := m.mgr
	hostSeq := m.hostSwitchSeq
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		added, hasMore, err := mgr.LoadOlderHistory(ctx, taskID)
		return olderHistoryLoadedMsg{hostSeq: hostSeq, taskID: taskID, added: added, hasMore: hasMore, err: err}
	}
}

func (m *Model) maybeTrimTimelineWindow() {
	if m.activeTaskID == "" || m.mgr == nil || m.scrollFromBottom > 0 {
		return
	}
	if m.onRemoteHost() {
		mgr, id := m.mgr, m.activeTaskID
		m.enqueueRemoteAsync(func() { mgr.TrimTimelineWindow(id) })
		return
	}
	m.mgr.TrimTimelineWindow(m.activeTaskID)
}

func (m *Model) maybeLoadOlderOnScrollUp() tea.Cmd {
	taskID := m.activeTaskID
	if taskID == "" || m.mgr == nil {
		return nil
	}
	if m.olderHistoryLoading && m.olderHistoryTaskID == taskID {
		return nil
	}
	if !m.olderHistoryBlockedUntil.IsZero() && time.Now().Before(m.olderHistoryBlockedUntil) {
		return nil
	}
	if m.scrollAnchorTaskID != taskID || m.scrollAnchorTotal <= 0 {
		return nil
	}
	maxScroll := max(0, m.scrollAnchorTotal-m.chatViewRows)
	if m.scrollFromBottom < max(0, maxScroll-2) {
		return nil
	}
	if m.onRemoteHost() {
		if sn, ok := m.mgr.SnapshotMeta(taskID); !ok || !sn.HasOlderHistory {
			return nil
		}
	} else if !m.mgr.HasOlderHistory(taskID) {
		return nil
	}
	return m.loadOlderHistoryCmd(taskID)
}

func (m *Model) openCatalogSession(e catalogEntry) tea.Cmd {
	if e.RemoteTaskID != "" {
		if e.HostOffline {
			m.setErrorToast(e.Host.Name + " is offline")
			return nil
		}
		return m.attachRemoteHost(e.Host, e.RemoteTaskID, e.SessionKey, m.catalogHostFilter == "", false)
	}
	seenAt := time.Now()
	if e.UpdatedAt.After(seenAt) {
		seenAt = e.UpdatedAt
	}
	if m.onRemoteHost() {
		mgr, key := m.mgr, e.SessionKey
		m.enqueueRemoteMetaMutation(key, func(meta *core.SessionMeta) {
			meta.LastSeenAt = seenAt
			meta.MarkedUnread = false
		}, "MarkSessionSeen", func() { mgr.MarkSessionSeen(key, seenAt) }, key, seenAt)
	} else {
		m.mgr.MarkSessionSeen(e.SessionKey, seenAt)
	}
	if e.TaskID == "" {
		return m.importEntryCmd(e, false)
	}
	m.setActiveTask(e.TaskID)
	m.mode = modeChat
	return tea.Batch(m.syncHistoryCmd(e.TaskID, false, false), m.ensureGitStatusCmd(e.Cwd))
}

func (m *Model) importEntryCmd(e catalogEntry, openRename bool) tea.Cmd {
	if e.Discovered == nil {
		return nil
	}
	m.catalogImporting = true
	ds := *e.Discovered
	mgr := m.mgr
	hostSeq := m.hostSwitchSeq
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		t, err := mgr.ImportSession(ctx, ds, "")
		return importDoneMsg{hostSeq: hostSeq, task: t, openRename: openRename, err: err}
	}
}

// --- Chat mode ---

// chatCardVisible reports whether a /peer, /btw, or shell card is open (Esc closes it first).
func (m *Model) chatCardVisible() bool {
	if m.peerCard != nil && m.peerCard.Visible {
		return true
	}
	if st := m.activeShell(); st != nil && st.Visible {
		return true
	}
	if st := m.activeBtw(); st != nil && st.Visible {
		return true
	}
	return false
}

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

	// A focused !cmd card takes every key, as a terminal would (Esc hands them back).
	if handled, cmd := m.shellKey(msg); handled {
		return m, cmd
	}

	// If keyboard focus is currently on the HQ folders left pane, handle its navigation.
	if m.hqFoldersFocused {
		if !m.inHQChat() {
			m.closeHQFolders()
		} else {
			return m.updateHQFoldersFocus(msg)
		}
	}

	// If keyboard focus is currently on the HQ side list, handle its navigation.
	if m.hqSideFocused {
		if !m.inHQChat() {
			m.hqSideFocused = false
			m.hqDrawerOpen = false
		} else {
			return m.updateHQSideFocus(msg)
		}
	}

	// If keyboard focus is currently in the unified top-right floating window, handle its navigation.
	if m.sidebarFocused {
		if !m.sidebarActive() {
			m.sidebarFocused = false
		} else {
			return m.updateSidebarFocus(msg)
		}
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
			return m, m.jumpToHQTask(id)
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
		if m.inHQChat() {
			return m, m.cycleHQSession(-1)
		}
		m.cycleActiveSession(-1)
		return m, nil
	}
	if key == "alt+down" || key == "alt+j" {
		if m.inHQChat() {
			return m, m.cycleHQSession(1)
		}
		m.cycleActiveSession(1)
		return m, nil
	}
	if key == "alt+0" && m.inHQChat() {
		return m, m.returnToHQ()
	}
	if strings.HasPrefix(key, "alt+") && len(key) == 5 && key[4] >= '1' && key[4] <= '9' {
		if m.inHQChat() {
			if node, ok := hqNumberedAgent(m.hqSideNodes(m.activeHQRootID()), int(key[4]-'0')); ok {
				return m, m.jumpToHQTask(node.session.snap.Task.ID)
			}
			return m, nil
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

	if key == "ctrl+p" {
		return m, m.returnToCatalog()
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

	if handled, cmd := m.chatNavigationKey(key); handled {
		return m, cmd
	}
	if key == "esc" {
		if m.cancelPendingHostSwitch(true) {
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
		if m.inHQWorker() {
			return m, m.returnToHQ()
		}
		if m.inHQChat() {
			m.focusHQFolders()
			return m, nil
		}
		return m, m.returnToCatalog()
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
			if err := m.mgr.SendPromptNowWithAttachments(m.activeTaskID, m.hqPrompt(snap, txt), atts); err != nil {
				m.setErrorToast("Error: " + err.Error())
				return m, nil
			}
			m.inputRunes = nil
			m.inputPos = 0
			m.attachments = nil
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
		sendErr = m.mgr.SendPromptForceWithAttachments(m.activeTaskID, m.hqPrompt(snap, txt), atts)
	} else {
		sendErr = m.mgr.SendPromptWithAttachments(m.activeTaskID, m.hqPrompt(snap, txt), atts)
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
	m.sidebarFocused = true
	m.sidebarSection = sidebarNotes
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
	_ = m.mgr.DeleteParked(id)
	if kind == "note" {
		m.setToast("Removed note " + title)
	} else {
		m.setToast("Removed parked discussion " + title)
	}
	if len(m.mgr.ListParked()) == 0 {
		m.sidebarFocused = false
	} else {
		m.sidebarFocused = true
		m.sidebarSection = sidebarNotes
	}
}

// updateSidebarFocus handles keyboard navigation when focus is on the top-right floating Notes window.
func (m *Model) updateSidebarFocus(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	m.sidebarSection = sidebarNotes

	key := msg.String()
	if m.noteDelConfirmID != "" {
		switch strings.ToLower(key) {
		case "ctrl+c":
			return m.onChatCtrlCIdle()
		case "y", "enter":
			m.confirmNoteFloatDelete()
			return m, nil
		case "n", "esc", "left", "h":
			m.cancelNoteFloatDelete()
		}
		return m, nil
	}

	switch key {
	case "ctrl+c":
		return m.onChatCtrlCIdle()

	case "left", "h", "esc", "tab", "shift+tab":
		m.sidebarFocused = false
		return m, nil

	case "ctrl+\\", "q":
		m.sidebarFocused = false
		m.showSidebar = false
		return m, nil
	}

	return m.updateSidebarNotesFocus(msg)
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

func (m *Model) executeSlashCommand(snap manager.TaskSnapshot, name, args string) (tea.Model, tea.Cmd) {
	if run := windowCommands[name]; run != nil {
		run(m, args)
		return m, nil
	}
	if snap.TimelineOmitted && m.mgr != nil {
		if fullSnap, ok := m.mgr.Snapshot(snap.Task.ID); ok {
			snap = fullSnap
		}
	}

	switch name {
	case "local", "back":
		if m.cancelPendingHostSwitch(true) {
			return m, nil
		}
		if !m.onRemoteHost() {
			m.setToast("Already on this computer")
			return m, nil
		}
		return m, m.detachRemoteHost("⑂ Returned to local view", false)

	case "pull":
		if !m.onRemoteHost() {
			m.setToast("Use /fork pull @<peer> <task_id> from local view")
			return m, nil
		}
		localCwd := ""
		if m.hostReturnTaskID != "" {
			if lsnap, ok := m.local().Snapshot(m.hostReturnTaskID); ok {
				localCwd = lsnap.Task.Cwd
			}
		}
		if localCwd == "" {
			// Try an unambiguous local repo match by project basename.
			wantBase := filepath.Base(snap.Task.Cwd)
			if snap.ProjectRoot != "" {
				wantBase = filepath.Base(snap.ProjectRoot)
			}
			var match string
			ambiguous := false
			for _, lsn := range m.local().SortedSnapshots() {
				root := lsn.ProjectRoot
				if root == "" {
					root = lsn.Task.Cwd
				}
				if root != "" && filepath.Base(root) == wantBase {
					if match != "" && match != root {
						ambiguous = true
						break
					}
					match = root
				}
			}
			if !ambiguous && match != "" {
				localCwd = match
			}
		}
		if localCwd == "" {
			m.setToast(fmt.Sprintf("Switch to the destination local repo first and run /fork pull @%s %s", m.activeHost.Name, m.activeTaskID))
			return m, nil
		}
		m.setToast(fmt.Sprintf("⑂ Pulling %s from @%s…", m.activeTaskID, m.activeHost.Name))
		return m, m.remotePullCmd(m.activeHost.Name, m.activeTaskID, localCwd)
	case "hq":
		return m, m.hqCommand(snap, args)
	case "sessions", "catalog":
		return m, m.returnToCatalog()

	case "new":
		fields := strings.Fields(args)
		if len(fields) > 0 {
			if h, ok := core.ParseHarness(fields[0]); ok {
				taskName := ""
				if len(fields) > 1 {
					taskName = strings.Join(fields[1:], " ")
				}
				t, err := m.mgr.CreateTask(taskName, h, snap.Task.Cwd)
				if err != nil {
					m.setErrorToast("Create error: " + err.Error())
					return m, nil
				}
				m.setActiveTask(t.ID)
				m.setToast(fmt.Sprintf("Created %s [%s]", t.Name, t.ActiveHarness))
				return m, nil
			}
		}
		m.openNewTaskModal(false, "", snap.Task.Cwd)
		return m, nil

	case "peer":
		return m.handlePeerCommand(args)

	case "fork":
		parsed := parseForkArgs(args)
		if parsed.Err != "" {
			m.setErrorToast("Fork error: " + parsed.Err)
			return m, nil
		}
		if !parsed.HasAnyInput {
			return m, m.openForkModal(m.activeTaskID, nil, snap.Task.Cwd)
		}
		if parsed.IsGC {
			m.setToast("⑂ Cleaning orphaned fork worktrees…")
			return m, m.forkGCCmd(snap.Task.Cwd, parsed.ForceGC)
		}
		if parsed.IsPull {
			if m.onRemoteHost() {
				m.setToast("Use /pull here (or /local first to run /fork pull)")
				return m, nil
			}
			m.setToast(fmt.Sprintf("⑂ Pulling delta from @%s (%s)…", parsed.Peer, parsed.PullTaskID))
			return m, m.remotePullCmd(parsed.Peer, parsed.PullTaskID, snap.Task.Cwd)
		}
		if parsed.Peer != "" {
			if m.onRemoteHost() {
				m.setToast("Use /local first before /fork @<peer> — /fork here forks directly on @" + m.activeHost.Name)
				return m, nil
			}
			m.setToast(fmt.Sprintf("⑂ Forking session to @%s…", parsed.Peer))
			return m, m.remoteForkCmd(backend.PeerRef{Name: parsed.Peer},
				m.activeTaskID,
				nil,
				snap.Task.Cwd,
				parsed.Name,
				parsed.Harness,
				"",
				"",
				parsed.PermMode,
				!parsed.NoContext,
				parsed.Prompt,
				parsed.DestMode,
				parsed.DestPath,
			)
		}
		isOtherHarness := parsed.Harness != "" && parsed.Harness != snap.Task.ActiveHarness
		if parsed.Harness != "" && !m.harnessInstalled(parsed.Harness) {
			m.setErrorToast(harnessNotInstalledHint(parsed.Harness, "pick another harness"))
			return m, nil
		}
		sourceEmpty := snap.IsEmpty()
		// Unused 0-turn session switching harnesses without explicit -w/--shared or custom --name:
		// switch in-place instead of creating a second session or prompting for a worktree.
		if sourceEmpty && isOtherHarness && parsed.WorktreeMode == "" && parsed.Name == "" {
			req := manager.ForkRequest{
				SourceTaskID:   m.activeTaskID,
				Cwd:            snap.Task.Cwd,
				Harness:        parsed.Harness,
				PermissionMode: parsed.PermMode,
				Worktree:       false,
				CarryContext:   false,
				ReuseIfEmpty:   true,
				Prompt:         parsed.Prompt,
			}
			m.newForkSubmitting = true
			m.setToast("Switching empty session to " + string(req.Harness) + "…")
			return m, m.forkToHarnessCmd(req)
		}
		req := manager.ForkRequest{
			SourceTaskID:   m.activeTaskID,
			Cwd:            snap.Task.Cwd,
			Name:           parsed.Name,
			Harness:        parsed.Harness,
			PermissionMode: parsed.PermMode,
			Worktree:       parsed.WorktreeMode == "worktree",
			CarryContext:   !parsed.NoContext && !sourceEmpty,
			Prompt:         parsed.Prompt,
		}
		// Explicit -w/--worktree or --shared/--no-worktree: execute immediately without confirmation.
		if parsed.WorktreeMode != "" {
			m.newForkSubmitting = true
			if isOtherHarness {
				m.setToast("⑂ Forking to " + string(req.Harness) + "…")
				return m, m.forkToHarnessCmd(req)
			}
			m.setToast("⑂ Forking session…")
			return m, m.forkTaskCmd(req)
		}
		// Smart default: inspect repo cleanliness first, then ask user to confirm whether a worktree will be created.
		m.confirmForkSeq++
		plan := forkConfirmPlan{
			Req:            req,
			SourceHarness:  snap.Task.ActiveHarness,
			SourceName:     snap.Task.Name,
			SourceNativeID: snap.NativeID,
			SourceEmpty:    sourceEmpty,
			OtherHarness:   isOtherHarness,
		}
		m.setToast("⑂ Checking repository state…")
		return m, m.forkConfirmPreflightCmd(m.confirmForkSeq, plan)

	case "parallel":
		fields := strings.Fields(args)
		if len(fields) > 0 {
			if h, ok := core.ParseHarness(fields[0]); ok {
				taskName := ""
				if len(fields) > 1 {
					taskName = strings.Join(fields[1:], " ")
				}
				t, err := m.mgr.SpawnParallelInDir(m.activeTaskID, taskName, h, "", "", "")
				if err != nil {
					m.setErrorToast("Spawn error: " + err.Error())
					return m, nil
				}
				m.setActiveTask(t.ID)
				m.setToast(fmt.Sprintf("Spawned %s [%s]", t.Name, t.ActiveHarness))
				return m, nil
			}
		}
		return m, m.openForkModal(m.activeTaskID, nil, snap.Task.Cwd)

	case "draft":
		switch strings.ToLower(strings.TrimSpace(args)) {
		case "", "edit", "review", "load", "send", "clear", "discard", "delete", "mode":
			args = ""
		}
		return m.executeSlashCommand(snap, "note", args)

	case "note", "notes":
		if strings.TrimSpace(args) == "" {
			m.openNoteDrawer(snap.Task.Cwd)
			return m, nil
		}
		item, err := m.mgr.SaveNote(m.activeTaskID, args)
		if err != nil {
			m.setErrorToast("Note error: " + err.Error())
			return m, nil
		}
		m.setToast(fmt.Sprintf("✎ Saved note %q — /note to view", truncateDisplay(item.Title, 36)))
		return m, nil

	case "park":
		if strings.TrimSpace(args) == "" {
			m.openParkedDrawer(snap.Task.Cwd)
			return m, nil
		}
		if snap.Task.State == core.StateRunning || (snap.TimelineLen == 0 && len(snap.Timeline) == 0) {
			item, err := m.mgr.QuickPark(m.activeTaskID, args)
			if err != nil {
				m.setErrorToast("Park error: " + err.Error())
				return m, nil
			}
			m.setToast(fmt.Sprintf("❖ Parked %q — /park or Alt+P to pick up", truncateDisplay(item.Title, 32)))
			return m, nil
		}
		if err := m.mgr.ParkTask(m.activeTaskID, args); err != nil {
			m.setErrorToast("Park error: " + err.Error())
			return m, nil
		}
		m.scrollFromBottom = 0
		m.setToast(fmt.Sprintf("❖ Asking %s to summarize & park this discussion…", snap.Task.ActiveHarness))
		return m, nil

	case "btw":
		q := strings.TrimSpace(args)
		if strings.EqualFold(q, "connection") {
			m.openConnectionPicker(btwConnectionSetting)
			return m, nil
		}
		if q == "" {
			if st := m.activeBtw(); st != nil {
				st.Visible = !st.Visible
				if st.Visible {
					m.hidePeerCard()
					m.btwOpened()
				}
				return m, nil
			}
			m.setToast("Usage: /btw <side question>")
			return m, nil
		}
		if strings.EqualFold(q, "close") || strings.EqualFold(q, "clear") {
			if st := m.activeBtw(); st != nil {
				st.Visible = false
			}
			return m, nil
		}
		if strings.EqualFold(q, "copy") {
			st := m.activeBtw()
			if st == nil || strings.TrimSpace(st.Answer) == "" {
				m.setToast("No /btw answer to copy")
				return m, nil
			}
			if err := clipboardWriter(st.Answer); err != nil {
				m.setErrorToast("Clipboard error: " + err.Error())
			} else {
				m.setToast("Copied /btw answer to clipboard")
			}
			return m, nil
		}
		return m, m.startBtwCmd(snap, q)

	case "brief":
		q := strings.TrimSpace(args)
		if strings.EqualFold(q, "connection") {
			m.openConnectionPicker(catalogConnectionSetting)
			return m, nil
		}
		if strings.EqualFold(q, "close") || strings.EqualFold(q, "clear") {
			if st := m.activeBtw(); st != nil {
				st.Visible = false
			}
			return m, nil
		}
		if strings.EqualFold(q, "copy") {
			st := m.activeBtw()
			if st == nil || strings.TrimSpace(st.Answer) == "" {
				m.setToast("No /brief summary to copy")
				return m, nil
			}
			if err := clipboardWriter(st.Answer); err != nil {
				m.setErrorToast("Clipboard error: " + err.Error())
			} else {
				m.setToast("Copied /brief summary to clipboard")
			}
			return m, nil
		}
		return m, m.startSessionBriefCmd(snap, q)

	case "review":
		parsed := m.parseReviewArgsForHost(args)
		if parsed.Err != "" {
			m.setErrorToast("Review error: " + parsed.Err)
			return m, nil
		}
		hs := make([]string, len(parsed.Harnesses))
		for i, h := range parsed.Harnesses {
			hs[i] = string(h)
		}
		m.setToast(fmt.Sprintf("⑂ Spawning %d reviewer(s): %s…", len(parsed.Harnesses), strings.Join(hs, ", ")))
		return m, m.startReviewCmd(snap, parsed.Harnesses, parsed.Focus)

	case "sub", "side":
		harness, prompt := manager.ParseSubagentArgs(args, snap.Task.ActiveHarness)
		atts := append([]core.Attachment(nil), m.attachments...)
		if prompt == "" && len(atts) == 0 {
			m.setToast("Usage: /sub [agy|codex|claude] <prompt> · or press Ctrl+G from the composer")
			return m, nil
		}
		if m.onRemoteHost() && len(atts) > 0 {
			return m, m.sendRemoteAttachmentsCmd(remoteSendSideSubagent, m.activeTaskID, prompt, atts, harness)
		}
		return m, m.spawnLocalSideSubagent(snap, harness, prompt, atts)

	case "copy":
		m.executeCopyCommand(snap, args)
		return m, nil

	case "find":
		m.openFindDrawer(args)
		return m, nil

	case "usage", "limits", "quota":
		return m, m.openUsagePanel()

	case "remote":
		return m, m.executeRemoteCommand(args)

	case "parked":
		if q := strings.TrimSpace(args); q != "" {
			if item, ok := m.mgr.GetParked(q); ok {
				return m.pickupParkedIntoActiveChat(item)
			}
			m.openParkedDrawer(snap.Task.Cwd)
			m.setToast("No parked item matching " + q)
			return m, nil
		}
		m.openParkedDrawer(snap.Task.Cwd)
		return m, nil

	case "rename":
		if args != "" {
			if err := m.mgr.RenameTask(m.activeTaskID, args); err != nil {
				m.setErrorToast(err.Error())
			} else {
				m.setToast("Renamed to " + args)
			}
			return m, nil
		}
		m.prevMode = modeChat
		m.renameTaskID = m.activeTaskID
		m.renameBuf = []rune(snap.Task.Name)
		m.mode = modeRename
		return m, nil

	case "model":
		return m.runLocalModelCommand(snap, args)

	case "switch": // active sessions keep their harness; empty sessions can switch in-place
		h := core.HarnessCodex
		hasArg := false
		if f := strings.Fields(args); len(f) > 0 {
			if p, ok := core.ParseHarness(f[0]); ok {
				h = p
				hasArg = true
			}
		}
		if hasArg && snap.IsEmpty() {
			if h == snap.Task.ActiveHarness {
				m.setToast("Already on " + string(h))
				return m, nil
			}
			if !m.harnessInstalled(h) {
				m.setErrorToast(harnessNotInstalledHint(h, "pick another harness"))
				return m, nil
			}
			req := manager.ForkRequest{
				SourceTaskID: m.activeTaskID,
				Cwd:          snap.Task.Cwd,
				Harness:      h,
				ReuseIfEmpty: true,
			}
			m.newForkSubmitting = true
			m.setToast("Switching empty session to " + string(h) + "…")
			return m, m.forkToHarnessCmd(req)
		}
		m.setToast("/switch is now /fork — /fork " + string(h) + " --shared continues on " + string(h) + " in this folder")
		return m, nil

	case "permission", "permissions", "perms":
		arg := strings.ToLower(strings.TrimSpace(args))
		switch arg {
		case "auto":
			m.applyPermissionMode(snap, core.PermAuto)
			return m, nil
		case "ask":
			m.applyPermissionMode(snap, core.PermAsk)
			return m, nil
		default:
			if m.onRemoteHost() {
				m.setToast("Provider permission settings can only be changed on @" + m.activeHost.Name + " directly — use /permission auto or /permission ask for this session")
				return m, nil
			}
			targetH := snap.Task.ActiveHarness
			if h, ok := core.ParseHarness(arg); ok {
				targetH = h
			}
			m.openPermissionsPanel(targetH)
			return m, nil
		}

	case "diff":
		return m, m.openDiffPanel(snap.Task.Cwd)

	case "skills", "skill":
		return m, m.openSkillsPanel(snap.Task.Cwd, args)

	case "theme", "themes":
		m.openThemePanel(args)
		return m, nil

	case "update", "self-update":
		if m.onRemoteHost() {
			return m.remoteHostUpdateCommand(args)
		}
		return m.executeUpdateCommand(args)

	case "reload":
		if m.onRemoteHost() {
			m.setToast("Use /local before /reload (or /update to update & reload @" + m.activeHost.Name + ")")
			return m, nil
		}
		return m.executeReloadCommand(args)

	case "clear":
		if strings.TrimSpace(args) != "" {
			m.setToast("Usage: /clear")
			return m, nil
		}
		if m.inHQChat() {
			return m, m.hqCommand(snap, "clear")
		}
		task, err := m.mgr.CreateFreshTask(snap.Task.ID)
		if err != nil {
			m.setErrorToast("Clear error: " + err.Error())
			return m, nil
		}
		m.setActiveTask(task.ID)
		m.scrollFromBottom = 0
		m.setToast("Fresh conversation · previous session is in Catalog")
		return m, nil

	case "compact":
		if err := m.mgr.CompactTask(m.activeTaskID, args); err != nil {
			m.setErrorToast("Compact error: " + err.Error())
		} else {
			m.scrollFromBottom = 0
			m.setToast("Compacted context — fresh thread ready for your next prompt")
		}
		return m, nil

	case "notify":
		arg := strings.ToLower(strings.TrimSpace(args))
		switch arg {
		case "on", "true", "1":
			m.notifyEnabled = true
		case "off", "false", "0":
			m.notifyEnabled = false
		default:
			m.notifyEnabled = !m.notifyEnabled
		}
		if m.notifyEnabled {
			m.setToast("Unfocused alerts: on (notifies on finish & input prompts)")
		} else {
			m.setToast("Unfocused alerts: off")
		}
		return m, nil

	case "auto":
		m.applyPermissionMode(snap, core.PermAuto)
		return m, nil

	case "ask":
		m.applyPermissionMode(snap, core.PermAsk)
		return m, nil

	case "send":
		parts := strings.SplitN(strings.TrimSpace(args), " ", 2)
		if len(parts) < 2 || strings.TrimSpace(parts[1]) == "" {
			m.setToast("Usage: /send <session-name> <message>")
			return m, nil
		}
		target, ok := m.mgr.FindTaskByNameOrID(parts[0])
		if !ok {
			m.setToast("Session not found: " + parts[0])
			return m, nil
		}
		fromName := snap.Task.Name
		msgBody := strings.TrimSpace(parts[1])
		m.setToast(fmt.Sprintf("→ Sending to %s [%s]…", target.Name, target.ActiveHarness))
		return m, m.sendAgentMessageCmd(fromName, target, msgBody, "/send "+args)

	case "tips":
		m.setTipsCommand(args)
		return m, nil

	case "log":
		m.openLog(m.mode)
		return m, nil

	case "background":
		on := !m.mgr.BackgroundFirst()
		switch strings.ToLower(strings.TrimSpace(args)) {
		case "on":
			on = true
		case "off":
			on = false
		}
		if err := m.mgr.SetBackgroundFirst(on); err != nil {
			m.setErrorToast("Save failed: " + err.Error())
			return m, nil
		}
		if on {
			m.setToast("Background-first ON · claude sessions started or resumed from now on (/reload restarts them)")
		} else {
			m.setToast("Background-first OFF · from the next claude session start or resume (/reload restarts them)")
		}
		return m, nil

	case "subagents":
		m.setSubagentsCommand(args)
		return m, nil

	case "history":
		m.setToast("Reloading native history…")
		return m, m.syncHistoryCmd(m.activeTaskID, true, true)

	case "native":
		if m.onRemoteHost() {
			m.setToast("/native works on this computer's sessions, not on @" + m.activeHost.Name)
			return m, nil
		}
		return m, m.launchNativeCLI(m.activeTaskID)

	case "term":
		return m, m.openSessionTerm(snap)

	case "cancel":
		_ = m.mgr.CancelTurn(m.activeTaskID)
		m.setToast("Cancelling turn…")
		return m, nil

	case "kill":
		m.prevMode = modeChat
		m.killParkedID = ""
		m.killTaskID = m.activeTaskID
		m.killTaskName = snap.Task.Name
		m.mode = modeConfirmKill
		return m, nil

	case "quit", "exit":
		return m, tea.Quit
	}
	return m, nil
}

func (m *Model) applyPermissionMode(snap manager.TaskSnapshot, mode core.PermissionMode) {
	if err := m.mgr.SetPermissionMode(m.activeTaskID, mode); err != nil {
		m.setErrorToast(err.Error())
		return
	}
	effective := mode
	if latest, ok := m.mgr.SnapshotMeta(m.activeTaskID); ok && latest.Task.PermissionMode != "" {
		effective = latest.Task.PermissionMode
	}
	if effective == core.PermAuto {
		if m.taskPermissions(snap.Task).SideEffectGuard {
			m.setToast("Permissions: auto-approve (side-effect guard active)")
		} else {
			m.setToast("Permissions: auto-approve (safety guard off)")
		}
	} else {
		m.setToast("Permissions: ask before every tool")
	}
}

func (m *Model) runLocalModelCommand(snap manager.TaskSnapshot, args string) (tea.Model, tea.Cmd) {
	if args != "" {
		parts := strings.Fields(args)
		modelArg := parts[0]
		effortArg := ""
		if len(parts) > 1 {
			effortArg = parts[1]
		} else {
			// Allow bare effort shortcuts like "/model xhigh" or "/model low" for this session.
			switch strings.ToLower(modelArg) {
			case "low", "medium", "high", "xhigh", "max":
				effortArg = strings.ToLower(modelArg)
				modelArg = snap.Task.Model
			}
		}
		prof := discover.ProfileFor(snap.Task.ActiveHarness)
		normModel, normEffort := prof.NormalizeModelEffort(modelArg, effortArg)
		if normModel == "" {
			// "/model default", or a bare effort on a session with no model yet:
			// pin the harness's preselected model explicitly instead of inheriting.
			if opts := m.modelOptionsForHarness(snap.Task.ActiveHarness); len(opts) > 0 {
				eff := normEffort
				if eff == "" {
					eff = opts[0].DefaultEffort
				}
				normModel, normEffort = prof.ResolveOption(opts[0], eff)
			}
		}
		if err := m.mgr.SetTaskModelEffort(m.activeTaskID, normModel, normEffort); err != nil {
			m.setErrorToast("Model error: " + err.Error())
		} else {
			m.setToast("Session model: " + sessionModelLabel(prof, normModel, normEffort) + m.deferredApplyNote(m.activeTaskID, snap.Task.ActiveHarness))
		}
		return m, nil
	}
	m.prevMode = modeChat
	m.openModelModal(snap.Task)
	return m, nil
}

func questionKey(q core.InputQuestion) string {
	if q.ID != "" {
		return q.ID
	}
	return q.Question
}

func (m *Model) syncQuestionState(req *core.InputRequest) {
	if req == nil {
		return
	}
	if m.qReqID != req.ID {
		m.qReqID = req.ID
		m.qStepIdx = 0
		m.qOptionIdx = 0
		m.qAnswers = make(map[string]string)
		m.qMultiSel = make(map[string]map[int]bool)
	}
	curQ := m.activeQuestion(req)
	nOpts := min(9, len(curQ.Options))
	if nOpts == 0 {
		m.qOptionIdx = 0
	} else if m.qOptionIdx < 0 || m.qOptionIdx >= nOpts {
		m.qOptionIdx = 0
	}
}

func (m *Model) restoreQuestionCursor(req *core.InputRequest) {
	curQ := m.activeQuestion(req)
	m.qOptionIdx = 0
	if prev := m.qAnswers[questionKey(curQ)]; prev != "" {
		for i, o := range curQ.Options {
			if i >= 9 {
				break
			}
			if o.Label == prev || o.ID == prev {
				m.qOptionIdx = i
				break
			}
		}
	}
}

func (m *Model) toggleQuestionOption(q core.InputQuestion, idx int) {
	if m.qMultiSel == nil {
		m.qMultiSel = make(map[string]map[int]bool)
	}
	k := questionKey(q)
	if m.qMultiSel[k] == nil {
		m.qMultiSel[k] = make(map[int]bool)
	}
	m.qMultiSel[k][idx] = !m.qMultiSel[k][idx]
}

func (m *Model) selectedMultiAnswer(q core.InputQuestion) (string, string) {
	k := questionKey(q)
	sel := m.qMultiSel[k]
	var ids, labels []string
	for i, o := range q.Options {
		if i >= 9 {
			break
		}
		if sel[i] {
			id := o.ID
			if id == "" {
				id = o.Label
			}
			ids = append(ids, id)
			labels = append(labels, o.Label)
		}
	}
	if len(labels) == 0 && m.qOptionIdx >= 0 && m.qOptionIdx < len(q.Options) {
		o := q.Options[m.qOptionIdx]
		return o.ID, o.Label
	}
	return strings.Join(ids, ", "), strings.Join(labels, ", ")
}

func (m *Model) activeQuestion(req *core.InputRequest) core.InputQuestion {
	if len(req.Questions) > 0 {
		idx := m.qStepIdx
		if idx < 0 || idx >= len(req.Questions) {
			idx = 0
		}
		return req.Questions[idx]
	}
	return core.InputQuestion{
		ID:        "0",
		Header:    req.Title,
		Question:  req.Details,
		Options:   req.Options,
		AllowText: req.AllowTxt,
	}
}

func (m *Model) submitQuestionAnswer(req *core.InputRequest, q core.InputQuestion, optID, answerText string) tea.Cmd {
	if m.qAnswers == nil {
		m.qAnswers = make(map[string]string)
	}
	m.qAnswers[questionKey(q)] = answerText

	total := len(req.Questions)
	if total > 1 && m.qStepIdx < total-1 {
		m.qStepIdx++
		m.restoreQuestionCursor(req)
		return nil
	}

	answersCopy := make(map[string]string, len(m.qAnswers))
	for k, v := range m.qAnswers {
		answersCopy[k] = v
	}
	m.qReqID = ""
	m.qStepIdx = 0
	m.qOptionIdx = 0
	m.qAnswers = nil
	m.qMultiSel = nil
	m.qOptHits = nil

	if err := m.mgr.RespondInput(m.activeTaskID, core.InputDecision{
		RequestID: req.ID,
		Action:    "answer",
		OptionID:  optID,
		Text:      answerText,
		Answers:   answersCopy,
	}); err != nil {
		m.setErrorToast(err.Error())
	}
	return nil
}

func (m *Model) resetPromptHistory() {
	m.histIdx = -1
	m.histDraft = ""
	m.histTaskID = ""
}

// navigatePromptHistory cycles up (-1) and down (+1) through user prompts scoped to the active session.
func (m *Model) navigatePromptHistory(snap manager.TaskSnapshot, delta int) {
	// Reset if the user switched sessions since last history navigation.
	if m.histTaskID != "" && m.histTaskID != snap.Task.ID {
		m.resetPromptHistory()
	}
	if snap.TimelineOmitted && m.mgr != nil {
		if fullSnap, ok := m.mgr.Snapshot(snap.Task.ID); ok {
			snap = fullSnap
		}
	}

	var prompts []string
	for _, it := range snap.Timeline {
		if txt := timelineUserPrompt(it); txt != "" {
			prompts = append(prompts, txt)
		}
	}
	if len(prompts) == 0 {
		return
	}

	if delta < 0 { // Up: go older
		if m.histIdx < 0 {
			m.histDraft = string(m.inputRunes)
			m.histTaskID = snap.Task.ID
			m.histIdx = len(prompts) - 1
		} else if m.histIdx > 0 {
			m.histIdx--
		}
		m.inputRunes = []rune(prompts[m.histIdx])
		m.inputPos = len(m.inputRunes)
		m.slashHidden = true
		return
	}

	// Down: go newer, or restore draft past the newest entry
	if m.histIdx < 0 {
		return
	}
	if m.histIdx < len(prompts)-1 {
		m.histIdx++
		m.inputRunes = []rune(prompts[m.histIdx])
		m.inputPos = len(m.inputRunes)
		m.slashHidden = true
	} else {
		draft := m.histDraft
		m.resetPromptHistory()
		m.inputRunes = []rune(draft)
		m.inputPos = len(m.inputRunes)
		m.slashHidden = false
	}
}

func (m *Model) insertInputRune(r rune) {
	m.inputRunes = append(m.inputRunes[:m.inputPos], append([]rune{r}, m.inputRunes[m.inputPos:]...)...)
	m.inputPos++
	m.noteTypingActivity(0.14)
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func (m *Model) moveWordLeft() {
	i := m.inputPos
	for i > 0 && !isWordRune(m.inputRunes[i-1]) {
		i--
	}
	for i > 0 && isWordRune(m.inputRunes[i-1]) {
		i--
	}
	m.inputPos = i
}

func (m *Model) moveWordRight() {
	n := len(m.inputRunes)
	i := m.inputPos
	for i < n && !isWordRune(m.inputRunes[i]) {
		i++
	}
	for i < n && isWordRune(m.inputRunes[i]) {
		i++
	}
	m.inputPos = i
}

func (m *Model) deleteWordForward() {
	n := len(m.inputRunes)
	if m.inputPos >= n {
		return
	}
	end := m.inputPos
	for end < n && !isWordRune(m.inputRunes[end]) {
		end++
	}
	for end < n && isWordRune(m.inputRunes[end]) {
		end++
	}
	m.inputRunes = append(m.inputRunes[:m.inputPos], m.inputRunes[end:]...)
}

func (m *Model) deleteWordBackward() {
	if m.inputPos == 0 {
		return
	}
	i := m.inputPos - 1
	for i > 0 && m.inputRunes[i] == ' ' {
		i--
	}
	for i > 0 && m.inputRunes[i-1] != ' ' {
		i--
	}
	m.inputRunes = append(m.inputRunes[:i], m.inputRunes[m.inputPos:]...)
	m.inputPos = i
}

func (m *Model) jumpToNeedsInput() bool {
	snaps := m.mgr.SortedSnapshots()
	for _, s := range snaps {
		if s.Task.State == core.StateNeedsInput && s.Task.ID != m.activeTaskID {
			m.setActiveTask(s.Task.ID)
			m.mode = modeChat
			return true
		}
	}
	for _, s := range snaps {
		if s.Task.State == core.StateNeedsInput {
			m.setActiveTask(s.Task.ID)
			m.mode = modeChat
			return true
		}
	}
	return false
}

// --- Shortcuts help modal ---

// --- New / Parallel / Delegate Parked inline panel ---

func (m *Model) openForkModal(sourceTaskID string, sourceSession *discover.Session, fallbackCwd string) tea.Cmd {
	m.openNewTaskModal(true, sourceTaskID, fallbackCwd)
	m.newWorktreeTouched = false
	m.newSourceHarness = ""
	m.newSourceNativeID = ""
	m.newSourceEmpty = false
	if sourceTaskID != "" {
		if snap, ok := m.mgr.Snapshot(sourceTaskID); ok {
			m.newSourceHarness = snap.Task.ActiveHarness
			m.newSourceNativeID = snap.NativeID
			m.newSourceEmpty = snap.IsEmpty()
		}
	}
	if sourceSession != nil {
		cp := *sourceSession
		m.newSourceSession = &cp
		if sourceTaskID == "" {
			m.newSourceHarness = cp.Harness
			m.newSourceNativeID = cp.SessionID
			if cp.Harness != "" {
				m.newHarnessIdx = harnessIndex(cp.Harness)
				m.newModelIdx, m.newEffortIdx = discover.ProfileFor(cp.Harness).MatchOption(m.currentModelOptions(), cp.Model, cp.Effort)
			}
			if cp.Cwd != "" {
				m.newCwd = []rune(cp.Cwd)
			}
		}
	}
	m.newCarryContext = !m.newSourceEmpty
	m.newForkPreflight = nil
	m.newPeerResolve = nil
	m.newPeerIdx = 0
	m.newPeerDestIdx = 0
	m.newPeerDestPath = nil
	m.newPeerNames = []string{"local"}
	m.newPeerRecords = []backend.PeerEntry{{}}
	if !m.onRemoteHost() {
		for _, e := range m.peerEntries() {
			if e.URL != "" {
				m.newPeerNames = append(m.newPeerNames, e.Name)
				m.newPeerRecords = append(m.newPeerRecords, e)
			}
		}
	}
	m.newForkPreflightSeq++
	cwd := strings.TrimSpace(string(m.newCwd))
	if cwd == "" {
		return nil
	}
	if !m.onRemoteHost() {
		cwd = core.ExpandHome(cwd)
	}
	return m.forkPreflightCmd(m.newForkPreflightSeq, cwd)
}

func (m *Model) openNewTaskModal(parallel bool, parentID, fallbackCwd string) {
	if m.mode == modeChat || m.mode == modeCatalog {
		m.prevMode = m.mode
	}
	m.mode = modeNewTask
	m.newIsParallel = parallel
	m.newParentID = parentID
	m.newSourceSession = nil
	m.newParkedID = ""
	m.newField = 0
	m.newName = nil
	m.newCarryContext = parallel
	m.newForkPreflight = nil
	m.newForkSubmitting = false

	cwd := fallbackCwd
	m.preferInstalledNewHarness()
	m.resetNewModelSelection()
	if parallel && parentID != "" {
		if snap, ok := m.mgr.Snapshot(parentID); ok {
			cwd = snap.Task.Cwd
			m.newHarnessIdx = harnessIndex(snap.Task.ActiveHarness)
			// Preselect the parent's explicit model & effort for the fork.
			m.newModelIdx, m.newEffortIdx = discover.ProfileFor(snap.Task.ActiveHarness).MatchOption(m.currentModelOptions(), snap.Task.Model, snap.Task.Effort)
		}
	}
	if cwd == "" && m.scopeDir != "" && !m.onRemoteHost() {
		cwd = m.scopeDir
	}
	if cwd == "" && !m.onRemoteHost() {
		cwd, _ = os.Getwd()
	}
	m.newCwd = []rune(cwd)
	m.newWorktree = false
	m.newCanWorktree = false
}

func (m *Model) openDelegateParked(p core.ParkedItem) {
	if m.mode == modeChat || m.mode == modeCatalog {
		m.prevMode = m.mode
	}
	m.mode = modeNewTask
	m.newIsParallel = false
	m.newParentID = ""
	m.newParkedID = p.ID
	m.newField = 0
	if p.SourceHarness != "" {
		m.newHarnessIdx = harnessIndex(p.SourceHarness)
	}
	m.preferInstalledNewHarness()
	m.resetNewModelSelection()
	m.newName = []rune(p.Title)
	cwd := p.Cwd
	if cwd == "" && m.scopeDir != "" && !m.onRemoteHost() {
		cwd = m.scopeDir
	}
	if cwd == "" && !m.onRemoteHost() {
		cwd, _ = os.Getwd()
	}
	m.newCwd = []rune(cwd)
	m.newWorktree = false
	m.newCanWorktree = false
}

func (m *Model) currentModelOptions() []discover.ModelOption {
	h := allHarnesses[m.newHarnessIdx]
	pm, ok := m.providerModels[h]
	if !ok || len(pm.Models) == 0 {
		pm = discover.DefaultProviderModels(h)
	}
	return m.withAccountChoice(h, pm.Models)
}

func (m *Model) currentSelectedModel() discover.ModelOption {
	opts := m.currentModelOptions()
	if m.newModelIdx >= len(opts) {
		m.newModelIdx = 0
	}
	return opts[m.newModelIdx]
}

// resetNewModelSelection preselects the harness's first (provider-default) model
// and that model's default effort, so New Session always starts explicit.
func (m *Model) resetNewModelSelection() {
	m.newModelIdx = 0
	m.newEffortIdx = defaultEffortIndex(m.currentSelectedModel())
}

// harnessInstalled reports whether h's CLI is installed on the active host.
func (m *Model) harnessInstalled(h core.Harness) bool {
	if m.mgr != nil {
		for _, inst := range m.mgr.InstalledHarnesses() {
			if inst == h {
				return true
			}
		}
		return false
	}
	return discover.HarnessInstalled(h)
}

// preferInstalledNewHarness moves the New Session harness off one whose CLI isn't installed.
func (m *Model) preferInstalledNewHarness() {
	if m.newHarnessIdx < 0 || m.newHarnessIdx >= len(allHarnesses) {
		m.newHarnessIdx = 0
	}
	if m.harnessInstalled(allHarnesses[m.newHarnessIdx]) {
		return
	}
	for i, h := range allHarnesses {
		if m.harnessInstalled(h) {
			m.newHarnessIdx = i
			return
		}
	}
}

// modelListLive reports whether h's model list can be pinned as is: confirmed by the harness
// for this account (codex / agy model lists), or Claude's built-in list (aliases that work on
// every plan; a refused model still falls back at runtime).
func (m *Model) modelListLive(h core.Harness) bool {
	if h == core.HarnessClaude {
		return true
	}
	pm, ok := m.providerModels[h]
	return ok && pm.Live && len(pm.Models) > 0
}

// accountChoiceOption is the first model choice when a harness hasn't confirmed its model
// list: the harness picks what this account can use (nothing is forced).
func accountChoiceOption(h core.Harness) discover.ModelOption {
	return discover.ModelOption{ID: "", Label: "chosen by " + string(h) + " for this account"}
}

// withAccountChoice prepends accountChoiceOption when h's list isn't confirmed.
func (m *Model) withAccountChoice(h core.Harness, opts []discover.ModelOption) []discover.ModelOption {
	if m.modelListLive(h) {
		return opts
	}
	return append([]discover.ModelOption{accountChoiceOption(h)}, opts...)
}

func defaultEffortIndex(mod discover.ModelOption) int {
	if len(mod.Efforts) == 0 {
		return 0
	}
	if mod.DefaultEffort != "" {
		for i, e := range mod.Efforts {
			if strings.EqualFold(e, mod.DefaultEffort) {
				return i
			}
		}
	}
	return 0
}

func (m *Model) currentEffortOptions() []string {
	mod := m.currentSelectedModel()
	return mod.Efforts
}

// peerDest is one remote-fork destination in the fork modal.
type peerDest struct {
	mode  string // "" (auto: the peer decides once resolve-repo answers) | "existing" | "isolated" | "new_dir"
	path  string // the peer's repo for "existing"
	label string
}

// peerDestOptions lists the remote-fork destinations, the default first: the peer's own
// clones that match by origin URL (most recently used first), then the isolated mirror,
// then any root_commit-only clones (offered explicitly but never chosen silently), and
// always last a new folder. Until resolve-repo answers, the first option is "auto", which
// lets ForkToPeer pick the same default.
func (m *Model) peerDestOptions() []peerDest {
	var opts []peerDest
	if m.newPeerResolve == nil {
		opts = append(opts, peerDest{label: "auto (its own clone if origin matches, else isolated)"})
	} else {
		var rootOnly []peer.RepoMatch
		for _, match := range m.newPeerResolve.Matches {
			if match.MatchBy == "origin" {
				opts = append(opts, peerDest{mode: "existing", path: match.Path, label: "its clone " + match.Path})
			} else {
				rootOnly = append(rootOnly, match)
			}
		}
		opts = append(opts, peerDest{mode: "isolated", label: "isolated mirror (⑂ Remote tab)"})
		for _, match := range rootOnly {
			opts = append(opts, peerDest{mode: "existing", path: match.Path, label: "same history " + match.Path + " (different origin)"})
		}
	}
	return append(opts, peerDest{mode: "new_dir", label: "new folder on peer"})
}

// forkWorktreeName predicts the worktree folder name <name> (and branch dxh/fork-<name>)
// from the modal's name or the default fork name, before any -2/-3 collision suffix.
func (m *Model) forkWorktreeName() string {
	name := strings.TrimSpace(string(m.newName))
	if name == "" {
		sourceName := ""
		if m.newParentID != "" {
			if snap, ok := m.mgr.Snapshot(m.newParentID); ok {
				sourceName = snap.Task.Name
			}
		} else if m.newSourceSession != nil {
			sourceName = m.newSourceSession.Title
		}
		cwd := core.ExpandHome(strings.TrimSpace(string(m.newCwd)))
		name = manager.DefaultForkName(sourceName, cwd, allHarnesses[m.newHarnessIdx])
	}
	return peer.ForkWorktreeName("dxh/fork-"+name, name)
}

func (m *Model) localWorktreeContainerPreview() string {
	repoName := ""
	rootCommit := ""
	if m.newForkPreflight != nil {
		if m.newForkPreflight.MainRepoRoot != "" {
			repoName = filepath.Base(m.newForkPreflight.MainRepoRoot)
		}
		rootCommit = m.newForkPreflight.RootCommit
	}
	if repoName == "" {
		repoName = filepath.Base(core.ExpandHome(strings.TrimSpace(string(m.newCwd))))
	}
	return manager.WorktreeContainerDir("~/.dxh/worktrees", repoName, rootCommit)
}

// peerDestPreview is where a remote fork to d will land, as "<peer>: <path> (branch …)",
// or "" while that isn't known yet.
func (m *Model) peerDestPreview(peerName string, d peerDest) string {
	wtName := m.forkWorktreeName()
	branch := "dxh/fork-" + wtName
	wtContainer := ""
	if m.newPeerResolve != nil {
		wtContainer = m.newPeerResolve.WorktreesDir
	}
	if wtContainer == "" {
		wtContainer = m.localWorktreeContainerPreview()
	}
	switch d.mode {
	case "existing":
		return formatPeerDest(peerName, filepath.Join(wtContainer, wtName), branch+"; suffix added if taken")
	case "isolated":
		return formatPeerDest(peerName, filepath.Join(wtContainer, wtName), branch+"; suffix added if taken")
	case "new_dir":
		if p := strings.TrimSpace(string(m.newPeerDestPath)); p != "" {
			return formatPeerDest(peerName, p, branch)
		}
	}
	return ""
}

// formatPeerDest renders a remote fork's location the same way in the modal and the toast.
func formatPeerDest(peerName, path, branch string) string {
	s := peerName + ": " + path
	if branch != "" {
		s += " (branch " + branch + ")"
	}
	return s
}

// remoteForkToast is the success toast: where the fork landed first (toasts truncate), then
// how to open it, then the notes.
func remoteForkToast(peerName string, resp peer.ForkResponse) string {
	where := resp.WorktreePath
	if where == "" {
		where = resp.Cwd // an older peer
	}
	s := "⑂ Forked to " + formatPeerDest(peerName, where, resp.Branch)
	if resp.Duplicate {
		s += " (already created)"
	}
	s += fmt.Sprintf(" · /peer view %s %s", peerName, resp.TaskID)
	if len(resp.Notes) > 0 {
		s += " · " + strings.Join(resp.Notes, " · ")
	}
	return s
}

func (m *Model) updateNewTask(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	isRemoteFork := m.newIsParallel && m.newPeerIdx > 0 && m.newPeerIdx < len(m.newPeerNames)
	hasPeers := m.newIsParallel && len(m.newPeerNames) > 1
	destOpts := m.peerDestOptions()
	isNewDirDest := isRemoteFork && m.newPeerDestIdx == len(destOpts)-1

	totalFields := 5
	if m.newIsParallel {
		totalFields = 6 // field 5 = context
		if isRemoteFork || m.newCanWorktree {
			totalFields = 7 // field 6 = worktree (local) or dest (remote)
		}
		if hasPeers {
			totalFields = 8 // field 7 = target (local / @peer)
		}
		if isNewDirDest {
			totalFields = 9 // field 8 = new folder path on peer
		}
	}
	hasEfforts := len(m.currentEffortOptions()) > 0
	skipField := func(f int) bool {
		if f == 2 && !hasEfforts {
			return true
		}
		if f == 6 && m.newIsParallel && !isRemoteFork && !m.newCanWorktree {
			return true
		}
		return false
	}
	switch msg.String() {
	case "ctrl+c":
		return m.requestQuit("Ctrl+C")
	case "esc":
		if m.prevMode == modeChat && m.activeTaskID != "" {
			m.mode = modeChat
		} else {
			m.mode = modeCatalog
		}
		return m, nil
	case "tab", "down":
		for i := 0; i < totalFields; i++ {
			m.newField = (m.newField + 1) % totalFields
			if !skipField(m.newField) {
				break
			}
		}
		return m, nil
	case "shift+tab":
		for i := 0; i < totalFields; i++ {
			m.newField = (m.newField + totalFields - 1) % totalFields
			if !skipField(m.newField) {
				break
			}
		}
		return m, nil
	case "up":
		for m.newField > 0 {
			m.newField--
			if !skipField(m.newField) {
				return m, nil
			}
		}
		if m.prevMode == modeChat && m.activeTaskID != "" {
			m.mode = modeChat
		} else {
			m.mode = modeCatalog
		}
		return m, nil
	case "enter":
		h := allHarnesses[m.newHarnessIdx]
		if !isRemoteFork && !m.harnessInstalled(h) {
			m.setErrorToast(harnessNotInstalledHint(h, "pick another harness"))
			return m, nil
		}
		mod := m.currentSelectedModel()
		effs := m.currentEffortOptions()
		rawEff := ""
		if len(effs) > 0 {
			if m.newEffortIdx >= len(effs) {
				m.newEffortIdx = defaultEffortIndex(mod)
			}
			rawEff = effs[m.newEffortIdx]
		}
		resolvedModel, effort := discover.ProfileFor(h).ResolveOption(mod, rawEff)
		if mod.ID == "" {
			effort = "" // the harness chooses for this account
		}
		name := strings.TrimSpace(string(m.newName))
		rawCwd := strings.TrimSpace(string(m.newCwd))
		cwd := rawCwd
		if !m.onRemoteHost() {
			cwd = core.ExpandHome(rawCwd)
		}
		createdDir := false
		if !m.onRemoteHost() && cwd != "" && !(m.newIsParallel && m.newParentID != "") {
			if st, statErr := os.Stat(cwd); statErr != nil {
				if errors.Is(statErr, os.ErrNotExist) {
					if mkErr := os.MkdirAll(cwd, 0o755); mkErr != nil {
						m.setErrorToast("Create folder error: " + mkErr.Error())
						return m, nil
					}
					createdDir = true
				} else {
					m.setErrorToast("Dir error: " + statErr.Error())
					return m, nil
				}
			} else if !st.IsDir() {
				m.setErrorToast("Dir error: path is a file, not a folder")
				return m, nil
			}
		}
		var (
			task core.Task
			err  error
		)
		if m.newParkedID != "" {
			task, err = m.mgr.CreateTaskFromParked(m.newParkedID, name, h, cwd, resolvedModel, effort)
			if err == nil {
				m.newParkedID = ""
				m.setToast("❖ Loaded parked discussion — send your direction to continue")
			}
		} else if m.newIsParallel {
			if m.newForkSubmitting {
				return m, nil
			}
			if isRemoteFork {
				peerName := m.newPeerNames[m.newPeerIdx]
				var pinned backend.PeerEntry
				if m.newPeerIdx < len(m.newPeerRecords) {
					pinned = m.newPeerRecords[m.newPeerIdx]
				}
				selDest := destOpts[min(m.newPeerDestIdx, len(destOpts)-1)]
				destPath := selDest.path
				if selDest.mode == "new_dir" {
					destPath = strings.TrimSpace(string(m.newPeerDestPath))
					if destPath == "" {
						m.setErrorToast("Enter a destination folder path on @" + peerName)
						return m, nil
					}
				}
				m.newForkSubmitting = true
				m.mode = m.prevMode
				where := m.peerDestPreview(peerName, selDest)
				if where == "" {
					where = peerName + ": its own clone if it has one, else the isolated mirror"
				}
				m.setToast("⑂ Forking to " + where + "…")
				target := backend.PeerRef{Name: peerName}
				if pinned.URL != "" {
					target = pinned.Ref()
				}
				return m, m.remoteForkCmd(target, m.newParentID, m.newSourceSession, cwd, name, h, resolvedModel, effort, "", m.newCarryContext, "", selDest.mode, destPath)
			}
			// Guard against submitting before git preflight finishes (avoids silently sharing the original checkout).
			if m.newForkPreflight == nil && cwd != "" {
				m.setToast("⑂ Checking repository state… press Enter again in a moment")
				return m, nil
			}
			if m.newForkPreflight != nil && (m.newForkPreflight.HasConflicts || m.newForkPreflight.IsShallow) && m.newWorktree {
				m.setErrorToast("Cannot isolate worktree: " + strings.Join(m.newForkPreflight.Warnings, " · "))
				return m, nil
			}
			req := manager.ForkRequest{
				SourceTaskID:  m.newParentID,
				SourceSession: m.newSourceSession,
				Cwd:           cwd,
				Name:          name,
				Harness:       h,
				Model:         resolvedModel,
				Effort:        effort,
				Worktree:      m.newWorktree && m.newCanWorktree,
				CarryContext:  m.newCarryContext,
			}
			m.newForkSubmitting = true
			m.setToast("⑂ Forking session…")
			return m, m.forkTaskCmd(req)
		} else {
			task, err = m.mgr.CreateTaskWithOptions(name, h, cwd, resolvedModel, effort)
			if err == nil && createdDir {
				m.setToast("Created folder " + shortenPath(cwd))
			}
		}
		if err != nil {
			m.setErrorToast("Create error: " + err.Error())
			return m, nil
		}
		if task.Cwd != "" {
			m.catalogFolder = projectRootForTab(task.Cwd)
			m.catalogFolderChosen = true
		}
		m.activeTaskID = task.ID
		m.scrollFromBottom = 0
		m.mode = modeChat
		return m, m.ensureGitStatusCmd(task.Cwd)
	}

	switch m.newField {
	case 0: // Harness
		prev := m.newHarnessIdx
		switch msg.String() {
		case "left", "h":
			m.newHarnessIdx = (m.newHarnessIdx + len(allHarnesses) - 1) % len(allHarnesses)
		case "right", "l":
			m.newHarnessIdx = (m.newHarnessIdx + 1) % len(allHarnesses)
		case "1":
			m.newHarnessIdx = 0
		case "2":
			m.newHarnessIdx = 1
		case "3":
			m.newHarnessIdx = 2
		}
		if m.newHarnessIdx != prev {
			m.resetNewModelSelection()
		}
	case 1: // Model
		opts := m.currentModelOptions()
		switch msg.String() {
		case "left", "h":
			m.newModelIdx = (m.newModelIdx + len(opts) - 1) % len(opts)
			m.newEffortIdx = defaultEffortIndex(opts[m.newModelIdx])
		case "right", "l":
			m.newModelIdx = (m.newModelIdx + 1) % len(opts)
			m.newEffortIdx = defaultEffortIndex(opts[m.newModelIdx])
		}
	case 2: // Reasoning Effort
		effs := m.currentEffortOptions()
		if len(effs) > 0 {
			switch msg.String() {
			case "left", "h":
				m.newEffortIdx = (m.newEffortIdx + len(effs) - 1) % len(effs)
			case "right", "l":
				m.newEffortIdx = (m.newEffortIdx + 1) % len(effs)
			}
		}
	case 3: // Name
		m.newName = editLineBuf(m.newName, msg)
	case 4: // Dir
		m.newCwd = editLineBuf(m.newCwd, msg)
	case 5: // Context carry toggle (fork mode)
		switch msg.String() {
		case "left", "right", "h", "l", " ":
			m.newCarryContext = !m.newCarryContext
		}
	case 6: // Isolated Git Worktree toggle (local) OR Destination picker (remote peer)
		if isRemoteFork {
			switch msg.String() {
			case "left", "h":
				m.newPeerDestIdx = (m.newPeerDestIdx + len(destOpts) - 1) % len(destOpts)
			case "right", "l", " ":
				m.newPeerDestIdx = (m.newPeerDestIdx + 1) % len(destOpts)
			}
		} else {
			switch msg.String() {
			case "left", "right", "h", "l", " ":
				m.newWorktree = !m.newWorktree
				m.newWorktreeTouched = true
			}
		}
	case 7: // Target peer selector (local vs registered @peers)
		if len(m.newPeerNames) > 1 {
			prev := m.newPeerIdx
			switch msg.String() {
			case "left", "h":
				m.newPeerIdx = (m.newPeerIdx + len(m.newPeerNames) - 1) % len(m.newPeerNames)
			case "right", "l", " ":
				m.newPeerIdx = (m.newPeerIdx + 1) % len(m.newPeerNames)
			}
			if m.newPeerIdx != prev {
				m.newPeerResolve = nil
				m.newPeerDestIdx = 0
				if m.newPeerIdx > 0 {
					m.newForkPreflightSeq++
					cwd := core.ExpandHome(strings.TrimSpace(string(m.newCwd)))
					if m.newPeerIdx < len(m.newPeerRecords) && m.newPeerRecords[m.newPeerIdx].URL != "" {
						return m, m.peerResolveRepoCmd(m.newForkPreflightSeq, m.newPeerRecords[m.newPeerIdx].Ref(), cwd)
					}
					return m, m.peerResolveRepoCmd(m.newForkPreflightSeq, backend.PeerRef{Name: m.newPeerNames[m.newPeerIdx]}, cwd)
				}
			}
		}
	case 8: // New folder path on peer (when dest_mode == new_dir)
		m.newPeerDestPath = editLineBuf(m.newPeerDestPath, msg)
	}
	return m, nil
}

// --- Rename modal ---

func (m *Model) updateRename(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	retMode := modeCatalog
	if m.prevMode == modeChat && m.activeTaskID != "" {
		retMode = modeChat
	}
	switch msg.String() {
	case "up", "esc":
		m.mode = retMode
		return m, nil
	case "enter":
		if err := m.mgr.RenameTask(m.renameTaskID, string(m.renameBuf)); err != nil {
			m.setErrorToast(err.Error())
		}
		m.mode = retMode
		return m, nil
	default:
		m.renameBuf = editLineBuf(m.renameBuf, msg)
	}
	return m, nil
}

// --- Switch harness modal / inline panel ---

// --- Confirm kill modal ---

func (m *Model) updateConfirmKill(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch strings.ToLower(msg.String()) {
	case "y", "enter":
		if m.killParkedID != "" {
			isNote := false
			if item, ok := m.mgr.GetParked(m.killParkedID); ok && item.Kind == "note" {
				isNote = true
			}
			_ = m.mgr.DeleteParked(m.killParkedID)
			if isNote {
				m.setToast("Removed note " + m.killTaskName)
			} else {
				m.setToast("Removed parked discussion " + m.killTaskName)
			}
			m.killParkedID = ""
			retParked := m.killReturnParked
			retSidebar := m.killReturnSidebar
			m.killReturnParked = false
			m.killReturnSidebar = false
			if retParked && m.activeTaskID != "" {
				m.mode = modeParked
			} else if m.prevMode == modeChat && m.activeTaskID != "" {
				m.mode = modeChat
				if retSidebar && m.sidebarActive() && len(m.mgr.ListParked()) > 0 {
					m.sidebarFocused = true
					m.sidebarSection = sidebarNotes
				}
			} else {
				m.mode = modeCatalog
			}
			return m, nil
		}
		var killedHarness core.Harness
		var killedNativeID string
		if m.onRemoteHost() && !m.hasBulkReads() {
			if sn, ok := m.mgr.SnapshotMeta(m.killTaskID); ok {
				killedHarness = sn.Task.ActiveHarness
				killedNativeID = sn.NativeID
			}
		}
		if err := m.mgr.KillTask(m.killTaskID); err != nil {
			m.setErrorToast(err.Error())
			m.mode = m.prevMode
			return m, nil
		}
		m.stopSessionTerm(m.killTaskID)
		m.recordRemoteKilledNative(killedHarness, killedNativeID)
		if m.activeTaskID == m.killTaskID {
			if snaps := m.mgr.SortedSnapshots(); len(snaps) > 0 {
				m.activeTaskID = snaps[0].Task.ID
			} else {
				m.activeTaskID = ""
			}
		}
		m.setToast("Killed session " + m.killTaskName)
		m.mode = modeCatalog
		if m.onRemoteHost() && !m.hasBulkReads() {
			return m, m.startCatalogScanCmd()
		}
	case "n", "up", "esc":
		m.killParkedID = ""
		retParked := m.killReturnParked
		retSidebar := m.killReturnSidebar
		m.killReturnParked = false
		m.killReturnSidebar = false
		if retParked && m.activeTaskID != "" {
			m.mode = modeParked
		} else if m.prevMode == modeChat && m.activeTaskID != "" {
			m.mode = modeChat
			if retSidebar && m.sidebarActive() {
				m.sidebarFocused = true
				m.sidebarSection = sidebarNotes
			}
		} else {
			m.mode = modeCatalog
		}
	}
	return m, nil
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
	m.hqHoverY = -1
	m.setPointerHover(false)
}

func (m *Model) updateMouseHover(x, y int) {
	m.pixelHovered = m.pixelCanvasHit(x, y)
	m.hqHoverKey = ""
	m.hqHoverY = -1
	wantPointer := m.pixelHovered
	hoverURL := ""

	// 1. Check rendered OSC 8 hyperlink under the pointer (works in both Catalog Peek and Chat).
	if y >= 0 && y < len(m.lastFrameLines) {
		if linkURL, ok := extractOSC8LinkAt(m.lastFrameLines[y], x); ok {
			wantPointer = true
			hoverURL = linkURL
		}
	}

	// 1b. Check HQ side panes for hover peek and pointer affordance.
	if m.mode == modeChat && m.inHQChat() {
		if m.inHQSideRect(x, y) {
			for _, hit := range m.hqSideRows {
				if y >= hit.yStart && y <= hit.yEnd {
					m.hqHoverKey = hit.key
					m.hqHoverY = hit.yStart
					wantPointer = true
					break
				}
			}
		} else if m.inHQFoldersRect(x, y) {
			for _, hit := range m.hqFoldersRows {
				if y >= hit.yStart && y <= hit.yEnd {
					wantPointer = true
					break
				}
			}
		} else if y == 0 && m.hqCatalogPillEndX >= m.hqCatalogPillX && x >= m.hqCatalogPillX && x <= m.hqCatalogPillEndX {
			wantPointer = true
		}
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
			} else if m.sidebarActive() && x >= m.sidebarX && x <= m.sidebarEndX && y >= m.sidebarTopY && y <= m.sidebarEndY {
				wantPointer = m.sessionsBoxCollapsed() // the collapsed badge is clickable
				for _, hit := range m.sidebarRows {
					if y >= hit.yStart && y <= hit.yEnd {
						wantPointer = true
						break
					}
				}
				if !wantPointer {
					for _, hit := range m.notesFloatRows {
						if y >= hit.yStart && y <= hit.yEnd {
							wantPointer = true
							break
						}
					}
				}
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

func (m *Model) viewCatalog() string {
	if m.catalogHostPicker {
		return m.viewCatalogHostPicker()
	}
	m.briefDrawn, m.briefRoom = false, false // until this frame has room for the brief pane, and draws it
	spin := spinnerFrames[m.spinnerIdx]
	groupMode := catalogGroupOrder[m.catalogGroupIdx%len(catalogGroupOrder)]
	tabs, groups, flat := m.buildCatalog()

	yourTurnCount := 0
	unreadCount := 0
	workingCount := 0
	for _, g := range groups {
		switch g.Kind {
		case "your_turn":
			yourTurnCount = len(g.Entries)
		case "unread":
			unreadCount = len(g.Entries)
		case "working":
			workingCount = len(g.Entries)
		case "folder":
			for _, e := range g.Entries {
				switch {
				case e.YourTurn:
					yourTurnCount++
				case e.Working:
					workingCount++
				case e.Unread:
					unreadCount++
				}
			}
		}
	}

	// Right-side status, most important first. On narrow terminals fitHeaderRight switches to
	// short forms and drops the tail, but always keeps the your-turn count.
	var rightParts []headerPart
	if yourTurnCount > 0 {
		rightParts = append(rightParts, headerPart{
			full:  styleWarnBadge.Render(fmt.Sprintf("▲ %d %s", yourTurnCount, needsYouWord(yourTurnCount))),
			short: styleWarnBadge.Render(fmt.Sprintf("▲%d", yourTurnCount)),
			keep:  true,
		})
	}
	if unreadCount > 0 {
		rightParts = append(rightParts, headerPart{
			full:  styleUnreadBadge.Render(fmt.Sprintf("● %d unread", unreadCount)),
			short: styleUnreadBadge.Render(fmt.Sprintf("•%d", unreadCount)),
		})
	}
	if workingCount > 0 {
		rightParts = append(rightParts, headerPart{
			full:  styleRunBadge.Render(fmt.Sprintf("%s %d working", spin, workingCount)),
			short: styleRunBadge.Render(fmt.Sprintf("%s%d", spin, workingCount)),
		})
	}
	if rb := m.remoteHeaderBadge(); rb != "" {
		rightParts = append(rightParts, headerPart{full: rb})
	}
	if m.catalogFilterH != "" {
		// A harness filter hides whole providers' sessions, so it always shows, scanning or not.
		name := harnessDisplayName(m.catalogFilterH)
		rightParts = append(rightParts, headerPart{
			full:  styleWarnBadge.Render("▼ "+name+" only") + styleDim.Render(" (0 shows all)"),
			short: styleWarnBadge.Render("▼ " + name),
			keep:  true,
		})
	}
	if m.catalogLoading && !m.browsingPeerHost() {
		rightParts = append(rightParts, headerPart{full: styleRunBadge.Render(spin + " scanning…"), short: styleRunBadge.Render(spin)})
	} else {
		meta := fmt.Sprintf("by:%s · %d", groupMode, len(flat))
		short := fmt.Sprintf("%d", len(flat))
		rightParts = append(rightParts, headerPart{full: styleMuted.Render(meta), short: styleMuted.Render(short)})
	}

	m.catalogHQPillX, m.catalogHQPillEndX = 0, -1
	leftHead := " " + m.brandTitle()
	if len(m.catalogHosts) > 0 {
		status := ""
		if m.catalogHostsLoading {
			status = " " + spin
		}
		leftHead = " " + styleBold.Render("Catalog › "+m.catalogHostLabel()) + styleMuted.Render(status+"  Esc Hosts")
	}
	if !m.browsingPeerHost() {
		hqBlocked, hqWorking, hqUnread, _ := m.hqFleetCounts()
		hqPill := stylePromptCaret.Render("◈ HQ")
		switch {
		case hqBlocked > 0:
			hqPill += " " + styleWarnBadge.Render(fmt.Sprintf("▲%d", hqBlocked))
		case hqWorking > 0:
			hqPill += " " + styleRunBadge.Render(fmt.Sprintf("%s%d", spin, hqWorking))
		case hqUnread > 0:
			hqPill += " " + styleUnreadBadge.Render(fmt.Sprintf("●%d", hqUnread))
		default:
			hqPill += styleDim.Render(" (Q)")
		}
		sep := styleDim.Render("  │  ")
		if lipgloss.Width(leftHead)+lipgloss.Width(sep)+lipgloss.Width(hqPill) <= m.width-10 {
			m.catalogHQPillX = lipgloss.Width(leftHead) + lipgloss.Width(sep)
			leftHead += sep + hqPill
			m.catalogHQPillEndX = lipgloss.Width(leftHead) - 1
		}
	}
	if lipgloss.Width(leftHead) > m.width-8 {
		leftHead = clipANSIWidth(leftHead, max(1, m.width-8))
		m.catalogHQPillX, m.catalogHQPillEndX = 0, -1
	}
	rightHead := fitHeaderRight(rightParts, m.width-lipgloss.Width(leftHead)-4) + " "
	gap := max(1, m.width-lipgloss.Width(leftHead)-lipgloss.Width(rightHead))
	header := leftHead + strings.Repeat(" ", gap) + rightHead
	if lipgloss.Width(header) > m.width {
		header = clipANSIWidth(header, m.width)
	}

	folderBar := m.renderFolderBar(tabs, m.width, spin)
	if m.catalogTopicsActive() {
		top := m.renderFolderBarDivider(m.width, -1)
		return strings.Join([]string{header, folderBar, top, m.viewCatalogAssistant(m.width, m.height-3)}, "\n")
	}
	askOpen := m.mode == modeCatalogAssistant && m.catalogAsking
	listW := m.catalogListWidth()
	peekOn := m.peekActive()
	if askOpen && m.width >= 90 {
		listW, peekOn = m.width*55/100, true
	}
	peekW := 0
	if peekOn {
		peekW = m.width - listW - 1
	}

	splitX := -1
	if peekOn {
		splitX = listW
	}
	topDivider := m.renderFolderBarDivider(m.width, splitX)
	bottomDivider := styleDivider.Render(strings.Repeat("─", m.width))
	if peekOn {
		bottomDivider = styleDivider.Render(strings.Repeat("─", listW) + "┴" + strings.Repeat("─", peekW))
	}

	var footerLines []string
	if askOpen && !peekOn {
		footerLines = []string{bottomDivider}
		footerLines = append(footerLines, strings.Split(m.viewCatalogAssistant(m.width, max(5, m.height/2)), "\n")...)
	} else if inlineLines := m.renderActiveInlinePanel(m.width); len(inlineLines) > 0 {
		footerLines = append([]string{bottomDivider}, inlineLines...)
	} else if m.catalogFolderFocus {
		ctx := "noquery"
		if len(m.catalogFolderQuery) > 0 {
			ctx = "query"
		}
		footerLines = []string{
			bottomDivider,
			" " + renderKeyHints([]keySection{{Binds: catalogFolderBinds()}}, ctx, m.width-2),
			"",
		}
	} else if m.catalogSearchMode {
		footerLines = []string{
			bottomDivider,
			" " + styleDim.Render(truncateDisplay("↑/↓ move · Tab switch folder · Enter open · Esc clear search", max(16, m.width-2))),
			"",
		}
	} else {
		sections := catalogKeymap()[:4]
		if m.scopeDir != "" {
			// In standalone folder mode, omit the "← folders" bar-focus hint.
			filtered := make([]keySection, len(sections))
			for i, sec := range sections {
				var binds []keyBinding
				for _, b := range sec.Binds {
					if b.HintKey == "←" && b.Hint == "folders" {
						continue
					}
					binds = append(binds, b)
				}
				filtered[i] = keySection{Title: sec.Title, Binds: binds}
			}
			sections = filtered
		}
		footerLines = []string{
			bottomDivider,
			" " + renderKeyHints(sections, m.catalogFilterCtx(), m.width-2),
			"",
		}
	}

	bodyBudget := max(1, m.height-3-len(footerLines))
	// The brief pane takes the lower half of the list's column, under a divider.
	m.briefRoom = bodyBudget >= briefPaneMinBody && !askOpen
	paneH := m.briefPaneHeight(bodyBudget)
	listBudget := bodyBudget
	if paneH > 0 {
		listBudget = bodyBudget - paneH - 1
	}
	var leftBody []string
	if m.catalogLoading && !m.browsingPeerHost() {
		leftBody = append(leftBody, m.renderScanBanner(spin, listW))
	}
	if m.catalogSearchMode || len(m.catalogQuery) > 0 {
		qStr := styleText.Render(string(m.catalogQuery))
		if m.catalogSearchMode {
			qStr += m.endCursor()
		}
		scope := "in All"
		if m.catalogFolder != "" && m.catalogFolder != catalogTabTopics {
			scopeLbl := filepath.Base(shortenPath(m.catalogFolder))
			for _, t := range tabs {
				if t.Cwd == m.catalogFolder && t.Label != "" {
					scopeLbl = t.Label
					if t.Pinned {
						scopeLbl = "📌 " + scopeLbl
					}
					break
				}
			}
			scope = "in " + scopeLbl
		}
		leftBody = append(leftBody, "  "+stylePromptCaret.Render("/ ")+qStr+"  "+styleDim.Render(scope))
	}

	var selectedEntry *catalogEntry
	cur := 0
	if len(flat) > 0 {
		cur = m.catalogCursor
		if cur >= len(flat) {
			cur = len(flat) - 1
		}
		if cur < 0 {
			cur = 0
		}
		m.catalogCursor = cur
		eCopy := flat[cur]
		selectedEntry = &eCopy
	}

	switch {
	case m.catalogImporting:
		leftBody = append(leftBody, "", fmt.Sprintf("  %s %s", styleRunBadge.Render(spin), styleMuted.Render("Attaching session & loading recent history…")))
	case len(flat) == 0 && m.browsingPeerHost() && len(m.catalogQuery) == 0:
		label := "No sessions on " + m.catalogHostLabel()
		h := m.catalogHosts[m.catalogHostFilter]
		if !h.online || h.failed {
			label = m.catalogHostLabel() + " is offline"
		} else if m.catalogHostsLoading {
			label = "Loading sessions…"
		} else if m.catalogFilterH != "" || m.catalogFolder != "" {
			label = "No matching sessions"
		}
		leftBody = append(leftBody, "", "  "+styleMuted.Render(label))
	case len(flat) == 0 && m.catalogLoading:
		leftBody = append(leftBody, "", "  "+styleDim.Render("Waiting for first provider to respond…"))
	case len(tabs) == 1 && len(m.catalogQuery) == 0 && m.catalogFilterH == "" && onlyGenericLoadOlderRow(flat):
		leftBody = append(leftBody, m.renderCatalogWelcome(listW, len(flat) > 0)...)
	case len(flat) == 0:
		if m.catalogSearchMode || len(m.catalogQuery) > 0 {
			if m.catalogFolder != "" && m.catalogFolder != catalogTabTopics {
				leftBody = append(leftBody, "", "  "+styleMuted.Render("No matches in this folder · Tab to switch folder · Esc to clear"))
			} else {
				leftBody = append(leftBody, "", "  "+styleMuted.Render("No matching sessions · Esc to clear search"))
			}
		} else {
			leftBody = append(leftBody, "", "  "+styleMuted.Render("No matching sessions. Press [n] new or [0] all folders."))
		}
	default:
		type cRow struct{ text string }
		var rows []cRow
		selectedEndLine := 0
		flatIdx := 0

		for _, g := range groups {
			rows = append(rows, cRow{text: ""})
			if g.Kind == "load_more" {
				for _, e := range g.Entries {
					isSel := flatIdx == m.catalogCursor && !m.catalogFolderFocus
					rowLines := m.renderCatalogRowLines(e, isSel, spin, g.Kind, listW)
					for _, rl := range rowLines {
						rows = append(rows, cRow{text: rl})
					}
					if isSel {
						selectedEndLine = len(rows) - 1
					}
					flatIdx++
				}
				continue
			}
			var head string
			switch g.Kind {
			case "your_turn":
				head = fmt.Sprintf("  %s %s", styleWarnBadge.Render(g.Label), styleDim.Render(fmt.Sprintf("(%d)", len(g.Entries))))
			case "unread":
				head = fmt.Sprintf("  %s %s", styleUnreadBadge.Render(g.Label), styleDim.Render(fmt.Sprintf("(%d)", len(g.Entries))))
			case "working":
				head = fmt.Sprintf("  %s %s", styleRunBadge.Render(spin+" "+g.Label), styleDim.Render(fmt.Sprintf("(%d)", len(g.Entries))))
			case "parked", "notes":
				head = fmt.Sprintf("  %s %s", styleSectionHead.Render(g.Label), styleDim.Render(fmt.Sprintf("(%d)", len(g.Entries))))
			case "provider":
				head = fmt.Sprintf("  %s %s", harnessStyle(core.Harness(g.Label)).Render(strings.ToUpper(harnessDisplayName(core.Harness(g.Label)))), styleDim.Render(fmt.Sprintf("(%d)", len(g.Entries))))
			case "folder":
				lbl := g.Label
				if lbl != "(no folder)" {
					lbl = truncateLeft(shortenPath(lbl), max(12, listW-12))
				}
				head = fmt.Sprintf("  %s %s", styleSectionHead.Render(lbl), styleDim.Render(fmt.Sprintf("(%d)", len(g.Entries))))
			default:
				n := len(g.Entries)
				if g.Total > 0 {
					n = g.Total
				}
				head = fmt.Sprintf("  %s %s", styleSectionHead.Render(strings.ToUpper(g.Label)), styleDim.Render(fmt.Sprintf("(%d)", n)))
			}
			rows = append(rows, cRow{text: head})

			for _, e := range g.Entries {
				isSel := flatIdx == m.catalogCursor && !m.catalogFolderFocus
				rowLines := m.renderCatalogRowLines(e, isSel, spin, g.Kind, listW)
				for _, rl := range rowLines {
					rows = append(rows, cRow{text: rl})
				}
				if isSel {
					selectedEndLine = len(rows) - 1
				}
				flatIdx++
			}
		}

		for _, h := range allHarnesses {
			if !m.harnessInstalled(h) {
				continue // the header already says it isn't installed; its scan error is noise
			}
			if errMsg, ok := m.discoverRes.Errors[h]; ok && errMsg != "" {
				rows = append(rows, cRow{text: ""})
				rows = append(rows, cRow{text: "  " + styleDim.Render(fmt.Sprintf("(%s scan note: %s)", h, catalogInsightLine(errMsg, max(16, listW-22))))})
			}
		}

		budget := max(1, listBudget-len(leftBody))
		if m.toast != "" {
			budget = max(1, budget-2)
		}
		start := 0
		if selectedEndLine >= budget {
			start = selectedEndLine - budget + 1
		}
		if start+budget > len(rows) {
			start = max(0, len(rows)-budget)
		}
		end := min(len(rows), start+budget)
		for _, r := range rows[start:end] {
			leftBody = append(leftBody, r.text)
		}
	}

	if m.toast != "" {
		leftBody = append(leftBody, "", m.renderToastLine(listW))
	}
	if len(leftBody) > listBudget {
		leftBody = leftBody[:listBudget]
	}
	for len(leftBody) < listBudget {
		leftBody = append(leftBody, "")
	}
	if paneH > 0 {
		divider := styleDivider
		if m.briefFocus {
			divider = styleRunBadge
		}
		leftBody = append(leftBody, divider.Render(strings.Repeat("─", listW)))
		leftBody = append(leftBody, m.renderBriefPane(listW, paneH)...)
		// Screen rows: the header, folder bar and top divider come first.
		m.briefDrawn, m.briefTop, m.briefEnd, m.briefRight = true, 3+listBudget+1, 3+bodyBudget-1, listW-1
	}

	var body []string
	if peekOn {
		var rightBody []string
		if askOpen {
			rightBody = strings.Split(m.viewCatalogAssistant(peekW, bodyBudget), "\n")
		} else {
			rightBody = m.renderPeekPane(selectedEntry, peekW, bodyBudget, spin)
		}
		vBar := styleDivider.Render("│")
		body = make([]string, bodyBudget)
		for i := 0; i < bodyBudget; i++ {
			bar := vBar
			if paneH > 0 && i == listBudget {
				bar = styleDivider.Render("┤")
			}
			body[i] = padStyledWidth(leftBody[i], listW) + bar
			if i < len(rightBody) {
				body[i] += clipANSIWidth(rightBody[i], peekW)
			}
		}
	} else {
		body = leftBody
	}

	out := make([]string, 0, m.height)
	out = append(out, header, folderBar, topDivider)
	out = append(out, body...)
	out = append(out, footerLines...)
	if len(out) > m.height {
		out = out[:m.height]
	}
	return strings.Join(out, "\n")
}

// catalogFilterCtx picks the footer's hint for the harness filter: how to set one, or how to
// clear the one that's on.
func (m *Model) catalogFilterCtx() string {
	if m.catalogFilterH != "" {
		return "filtered"
	}
	return "unfiltered"
}

func (m *Model) renderScanBanner(spin string, maxW int) string {
	// Smooth bouncing progress bar (width 8) driven by spinnerIdx.
	const barLen = 8
	cycle := (barLen - 1) * 2
	pos := m.spinnerIdx % cycle
	if pos >= barLen {
		pos = cycle - pos
	}
	var bar strings.Builder
	for i := 0; i < barLen; i++ {
		if i == pos {
			bar.WriteString(styleRunBadge.Render("●"))
		} else {
			bar.WriteString(styleDivider.Render("─"))
		}
	}

	var provs []string
	for _, h := range allHarnesses {
		switch {
		case !m.harnessInstalled(h) && len(m.provSessions[h]) == 0:
			provs = append(provs, styleDim.Render("· "+string(h)+" not installed"))
		case m.loadingProvs[h]:
			provs = append(provs, styleRunBadge.Render(spin)+" "+styleMuted.Render(string(h)))
		case m.discoverRes.Errors[h] != "":
			provs = append(provs, styleDim.Render("· "+string(h)))
		default:
			provs = append(provs, styleToolOK.Render("✓")+" "+harnessStyle(h).Render(string(h))+styleDim.Render(fmt.Sprintf("(%d)", len(m.provSessions[h]))))
		}
	}

	line := fmt.Sprintf("  %s %s   %s   %s",
		styleRunBadge.Render(spin),
		styleMuted.Render("Scanning"),
		bar.String(),
		strings.Join(provs, "  "),
	)
	if lipgloss.Width(line) > maxW {
		return fmt.Sprintf("  %s %s  %s", styleRunBadge.Render(spin), styleMuted.Render("Scanning"), bar.String())
	}
	return line
}

func (m *Model) renderCatalogRowLines(e catalogEntry, selected bool, spin string, groupKind string, rowWidth int) []string {
	bg := func(st lipgloss.Style) lipgloss.Style {
		if selected {
			return st.Background(colorSelectBg)
		}
		return st
	}
	sp := func(n int) string {
		if n <= 0 {
			return ""
		}
		s := strings.Repeat(" ", n)
		if selected {
			return bg(lipgloss.NewStyle()).Render(s)
		}
		return s
	}

	bar := sp(1)
	if selected {
		bar = bg(styleSelectBar).Render("▌")
	}

	// Interactive "Load N older sessions (>3d)" / "Hide older sessions (>3d)" footer row.
	// The SUB-AGENTS section's "N more sub-agents" / "Show fewer" row works the same way.
	if e.isToggleRow() {
		arrow := "▸"
		if e.LoadMoreOlder < 0 || e.SubagentsMore < 0 {
			arrow = "▾"
		}
		lblStyle := styleMuted
		if selected {
			lblStyle = styleSelectName
		}
		hint := " (Enter · m)"
		if e.SubagentsMore != 0 {
			hint = " (Enter)"
		}
		maxLbl := max(10, rowWidth-lipgloss.Width(hint)-8)
		row := sp(1) + bar + sp(1) + bg(styleRunBadge).Render(arrow) + sp(1) + bg(lblStyle).Render(truncateDisplay(e.Title, maxLbl)) + bg(styleDim).Render(hint)
		if rem := rowWidth - lipgloss.Width(row); rem > 0 {
			row += sp(rem)
		}
		return []string{row}
	}

	// Inbox glyph (see inbox.go): ❖ parked, ✗ error > ▲ approval > ? question > spinner working >
	// ● unread > ★ pinned > ○ idle. A pinned row whose glyph shows something louder keeps a ★
	// marker in front of its title.
	var glyph string
	attn := entryAttention(e)
	pinMarker := false
	switch {
	case e.Parked != nil:
		glyph = bg(styleRunBadge).Render(parkedItemGlyph(*e.Parked))
	case attn > attnUnread:
		g, st := attentionGlyph(attn)
		glyph = bg(st).Render(g)
		pinMarker = e.Pinned
	case e.Working:
		glyph = bg(styleRunBadge).Render(spin)
		pinMarker = e.Pinned
	case e.Status == core.StateError:
		// Seen failure: no longer blocking, but still marked (a pin shows as the ★ marker).
		glyph = bg(styleErrBadge).Render("✗")
		pinMarker = e.Pinned
	case attn != attnNone:
		g, st := attentionGlyph(attn)
		glyph = bg(st).Render(g)
		pinMarker = e.Pinned && attn != attnPinned
	default:
		if selected {
			glyph = bg(styleMuted).Render("○")
		} else {
			glyph = styleIdleBadge.Render("○")
		}
	}

	hLabel := harnessDisplayName(e.Harness)
	if rowWidth < 56 {
		hLabel = string(e.Harness)
	}
	hCell := hLabel
	if rowWidth >= 56 {
		hCell = padRightDisplay(hLabel, 11)
	}
	hTag := bg(harnessStyle(e.Harness)).Render(hCell)

	ageStr := fmt.Sprintf("%4s", relativeAge(e.UpdatedAt))
	ageStyle := styleMuted
	if e.Working && !e.RunningSince.IsZero() {
		el := formatElapsed(e.RunningSince, time.Now())
		if len(el) < 4 {
			ageStr = fmt.Sprintf("%4s", el)
		} else {
			ageStr = el
		}
		ageStyle = styleRunBadge
	} else if selected {
		ageStyle = styleText
	}
	age := bg(ageStyle).Render(ageStr)
	tag := ""
	if rowWidth >= 78 {
		tag = sp(6)
		if e.TaskID != "" && e.TaskID == m.activeTaskID {
			tag = bg(styleRunBadge).Render("open") + sp(2)
		}
	}
	right := tag + age + sp(1)
	if len(m.catalogHosts) != 0 && e.Parked == nil && m.catalogHostFilter == "" {
		hostID, hostLabel := localCatalogHost, m.catalogLocalName
		if hostLabel == "" {
			hostLabel = "This host"
		}
		if e.RemoteTaskID != "" {
			hostID, hostLabel = catalogPeerKey(e.Host), e.Host.Name
		}
		lead := sp(1) + bar + sp(1)
		hostLead := lead + sp(lipgloss.Width(glyph)+1)
		if groupKind != "provider" {
			right = hTag + sp(2) + right
		}
		// Put metadata beside the host so the title gets the full second line.
		hostWidth := rowWidth - lipgloss.Width(hostLead) - lipgloss.Width(right) - 2
		if hostWidth < 12 {
			right = ""
			hostWidth = rowWidth - lipgloss.Width(hostLead)
		}
		hostStyle := bg(styleBold.Foreground(catalogHostColor(hostID)))
		suffix := ""
		if e.HostOffline {
			suffix = " · offline"
		}
		hostText := truncateDisplay(hostLabel, hostWidth-lipgloss.Width(suffix)) + suffix
		hostRow := hostLead + hostStyle.Render(truncateDisplay(hostText, hostWidth))
		hostRow += sp(rowWidth-lipgloss.Width(hostRow)-lipgloss.Width(right)) + right

		titleLead := lead + glyph + sp(1)
		if pinMarker {
			titleLead += bg(stylePinBadge).Render("★") + sp(1)
		}
		titleStyle := styleText
		if selected {
			titleStyle = styleSelectName
		}
		titleRow := titleLead + bg(titleStyle).Render(truncateDisplay(e.Title, rowWidth-lipgloss.Width(titleLead)))
		titleRow += sp(rowWidth - lipgloss.Width(titleRow))
		return []string{hostRow, titleRow}
	}
	if len(m.catalogHosts) != 0 && e.Parked == nil && e.HostOffline {
		hostLabel := "This host"
		if e.RemoteTaskID != "" {
			hostLabel = e.Host.Name
		}
		width := min(16, max(7, rowWidth/5))
		if e.HostOffline {
			hostLabel = truncateDisplay(hostLabel, max(1, width-8)) + " offline"
		}
		right = sp(1) + bg(styleMuted).Render(padRightDisplay(truncateDisplay(hostLabel, width), width)) + sp(2) + age + sp(1)
	}
	rightW := lipgloss.Width(right)

	showHarness := groupKind != "provider"
	showFolder := (m.catalogFolder == "" || isVirtualFolderTab(m.catalogFolder) || len(m.catalogQuery) > 0 || (e.Parked != nil && otherProjectTag(e.Cwd, m.catalogFolder) != "")) && groupKind != "folder" && rowWidth >= 68

	titleMax := 28
	switch {
	case rowWidth < 66:
		titleMax = max(12, rowWidth-rightW-lipgloss.Width(hCell)-11)
	case rowWidth < 90:
		titleMax = 24
	default:
		// Wide rows: the title is the flexible column, so long titles are no longer cut at ~30
		// cells while full paths sit beside them. Groups that show a last-prompt preview
		// (RECENT, folder/provider) give the title less so the preview keeps ~24 cells.
		flexible := rowWidth - rightW - lipgloss.Width(hCell) - 9
		pct := 45
		if groupKind == "your_turn" || groupKind == "unread" || groupKind == "working" || groupKind == "parked" || groupKind == "notes" || groupKind == "subagents" {
			pct = 60
		}
		titleMax = min(80, max(28, flexible*pct/100))
	}
	glyphExtra := max(0, lipgloss.Width(glyph)-1)
	rawTitle := padRightDisplay(e.Title, max(1, titleMax-glyphExtra))
	if pinMarker {
		rawTitle = padRightDisplay(e.Title, max(1, titleMax-glyphExtra-3))
	}
	titleStyled := bg(styleText).Render(rawTitle)
	if selected {
		titleStyled = bg(styleSelectName).Render(rawTitle)
	}
	if pinMarker {
		titleStyled = bg(stylePinBadge).Render("📌") + sp(1) + titleStyled
	}

	left := sp(1) + bar + sp(1) + glyph + sp(1) + titleStyled
	if showHarness {
		left += sp(2) + hTag
	}
	avail := rowWidth - lipgloss.Width(left) - rightW - 3
	// A sub-agent or HQ session always gets the detail line: it says whose it is / shows blockers, however narrow the row.
	showSummary := groupKind == "your_turn" || groupKind == "unread" || groupKind == "working" || groupKind == "parked" || groupKind == "notes" || e.ParentTaskID != "" || e.HQRootID != ""
	preview := ""
	if e.Parked == nil && !showSummary {
		preview = e.LastUser
		if preview == "" {
			preview = e.PromptPreview
		}
		if preview == "" {
			preview = e.Summary
		}
		preview = strings.Join(strings.Fields(preview), " ")
	}

	detailDim := styleDim
	if selected {
		detailDim = styleMuted
	}
	if showFolder && e.Cwd != "" && avail >= 8 {
		folderWidth := avail
		if preview != "" && avail >= 24 {
			folderWidth = min(22, avail/3)
		}
		folder := truncateLeft(shortenPath(e.Cwd), folderWidth)
		left += sp(2) + bg(detailDim).Render(padRightDisplay(folder, folderWidth))
		avail -= folderWidth + 2
	} else if tag := catalogWorktreeTag(e); !showFolder && tag != "" && avail >= 8 {
		tag = truncateDisplay(tag, min(22, avail))
		left += sp(2) + bg(detailDim).Render(tag)
		avail -= lipgloss.Width(tag) + 2
	}
	if preview != "" && avail >= 12 {
		previewStyle := styleMuted
		if selected {
			previewStyle = styleText
		}
		left += sp(2) + bg(previewStyle).Render(truncateDisplay(preview, avail))
	}

	row1 := left
	if gap := rowWidth - lipgloss.Width(left) - rightW; gap >= 1 {
		row1 = left + sp(gap) + right
	}

	// For YOUR TURN, WORKING, PARKED, and NOTES items, render a crisp 1-line summary subtitle right underneath!
	if showSummary {
		sub := strings.TrimSpace(e.Summary)
		if sub == "" && e.Working {
			sub = e.Activity
		}
		if e.Working && sub != "" {
			sub = formatCompactActivity(sub)
		}
		if sub == "" && e.Failed {
			sub = "Turn failed — open to see the error"
		} else if sub == "" && e.NeedsReply {
			sub = "Waiting on your reply"
		} else if sub == "" && e.Unread {
			sub = "Finished while you were away"
		}
		if e.HQRootID != "" {
			if e.IsHQRoot {
				sub = strings.TrimSuffix("HQ · "+sub, " · ")
			} else {
				owner := strings.TrimPrefix(e.HQRootName, "HQ · ")
				if owner == "" {
					owner = e.ParentName
				}
				if owner != "" {
					sub = strings.TrimSuffix("HQ agent · "+owner+" · "+sub, " · ")
				} else {
					sub = strings.TrimSuffix("HQ agent · "+sub, " · ")
				}
			}
		} else if e.ParentTaskID != "" {
			sub = strings.TrimSuffix("for "+e.ParentName+" · "+sub, " · ")
		}
		if sub != "" {
			subStyle := styleDim
			if e.Working {
				subStyle = styleRunBadge
			} else if e.Status == core.StateNeedsInput || e.NeedsReply || e.Failed {
				subStyle = styleMuted
			}
			if selected {
				subStyle = styleMuted
				if e.Working {
					subStyle = styleRunBadge
				}
			}
			maxSub := max(12, rowWidth-8)
			subText := catalogInsightLine(sub, maxSub)
			row2 := sp(1) + bar + sp(3) + bg(subStyle).Render(subText)
			if rem := rowWidth - lipgloss.Width(row2); rem > 0 {
				row2 += sp(rem)
			}
			return []string{row1, row2}
		}
	}

	return []string{row1}
}

func (m *Model) cycleActiveSession(delta int) {
	ordered := m.orderedSidebarSnapshots()
	if len(ordered) <= 1 {
		return
	}
	cur := 0
	for i, it := range ordered {
		if it.snap.Task.ID == m.activeTaskID {
			cur = i
			break
		}
	}
	next := (cur + delta + len(ordered)) % len(ordered)
	nextSnap := ordered[next].snap
	m.setActiveTask(nextSnap.Task.ID)
	// Mark the newly focused session as read and leave its question open.
	key := sessionKeyFor(nextSnap.Task.ActiveHarness, nextSnap.NativeID, nextSnap.Task.ID)
	seenAt := time.Now()
	if nextSnap.LastMessageAt.After(seenAt) {
		seenAt = nextSnap.LastMessageAt
	}
	if m.onRemoteHost() {
		mgr := m.mgr
		m.enqueueRemoteMetaMutation(key, func(meta *core.SessionMeta) {
			meta.LastSeenAt = seenAt
			meta.MarkedUnread = false
		}, "MarkSessionSeen", func() { mgr.MarkSessionSeen(key, seenAt) }, key, seenAt)
	} else {
		m.mgr.MarkSessionSeen(key, seenAt)
	}
}

// sessionUnreadOrQuestion reports whether an idle non-active session finished with an
// unread reply (●) or asked a question waiting for the user (?), matching Catalog's inbox rules.
func (m *Model) sessionUnreadOrQuestion(s manager.TaskSnapshot) (unread bool, needsReply bool) {
	return m.sessionUnreadOrQuestionWithMeta(s, m.sessionMetaLookup())
}

func (m *Model) sessionUnreadOrQuestionWithMeta(s manager.TaskSnapshot, metaFor func(string) core.SessionMeta) (unread bool, needsReply bool) {
	if s.Task.ID == m.activeTaskID || s.Task.State != core.StateIdle {
		return false, false
	}
	if countRunningSubagents(s.Subagents) > 0 || len(s.BgTasks) > 0 {
		return false, false
	}
	// Empty sessions with zero messages haven't finished a turn yet — don't mark them unread.
	if s.LastMessageAt.IsZero() && len(s.Timeline) == 0 && !s.NeedsReply && s.Summary == "" {
		return false, false
	}
	ts := s.LastMessageAt
	if ts.IsZero() {
		ts = s.Task.UpdatedAt
	}
	if ts.IsZero() {
		return false, false
	}
	key := sessionKeyFor(s.Task.ActiveHarness, s.NativeID, s.Task.ID)
	meta := metaFor(key)
	needsReply = s.NeedsReply
	if cached, ok := m.peekCache[key]; ok && s.LastUser == "" && s.LastAssistant == "" && !ts.After(cached.UpdatedAt) && cached.NeedsReply {
		needsReply = true
	}
	needsReply = needsReply && meta.PendingReply(ts, m.currentNow())
	if meta.LastSeenAt.IsZero() {
		unread = time.Since(ts) <= 2*time.Hour
	} else {
		unread = ts.After(meta.LastSeenAt.Add(time.Second))
	}
	return meta.MarkedUnread || unread, needsReply
}

type sidebarItem struct {
	snap         manager.TaskSnapshot
	depth        int
	otherProject bool
}

// orderedSidebarSnapshots arranges current-folder tasks first (with child sessions indented
// under their parent), followed by any actively running or waiting sessions from other folders
// so live cross-repo work never disappears while you chat.
func (m *Model) orderedSidebarSnapshots() []sidebarItem {
	allSnaps := m.mgr.SortedSnapshots()
	metaFor := m.sessionMetaLookup()
	activeRoot := ""
	for _, s := range allSnaps {
		if s.Task.ID == m.activeTaskID {
			activeRoot = projectRootForTab(s.Task.Cwd)
			break
		}
	}
	var snaps []manager.TaskSnapshot
	var otherActive []manager.TaskSnapshot
	if activeRoot == "" {
		snaps = allSnaps
	} else {
		for _, s := range allSnaps {
			if projectRootForTab(s.Task.Cwd) == activeRoot {
				snaps = append(snaps, s)
				continue
			}
			// Surface cross-project sessions that are actively working or waiting on you.
			isLiveOrWaiting := s.Task.State == core.StateRunning ||
				s.Task.State == core.StateNeedsInput ||
				s.Task.State == core.StateError ||
				countRunningSubagents(s.Subagents) > 0 ||
				len(s.BgTasks) > 0
			if !isLiveOrWaiting {
				if u, q := m.sessionUnreadOrQuestionWithMeta(s, metaFor); u || q {
					isLiveOrWaiting = true
				}
			}
			if isLiveOrWaiting {
				otherActive = append(otherActive, s)
			}
		}
	}

	byID := make(map[string]manager.TaskSnapshot, len(snaps))
	children := make(map[string][]manager.TaskSnapshot)
	for _, s := range snaps {
		byID[s.Task.ID] = s
	}
	var roots []manager.TaskSnapshot
	for _, s := range snaps {
		if s.Task.ParentTaskID != "" {
			if _, hasParent := byID[s.Task.ParentTaskID]; hasParent {
				children[s.Task.ParentTaskID] = append(children[s.Task.ParentTaskID], s)
				continue
			}
		}
		roots = append(roots, s)
	}
	var out []sidebarItem
	var walk func(s manager.TaskSnapshot, depth int)
	walk = func(s manager.TaskSnapshot, depth int) {
		out = append(out, sidebarItem{snap: s, depth: depth})
		for _, ch := range children[s.Task.ID] {
			walk(ch, min(depth+1, 2))
		}
	}
	for _, r := range roots {
		walk(r, 0)
	}
	for _, s := range otherActive {
		out = append(out, sidebarItem{snap: s, depth: 0, otherProject: true})
	}
	return out
}

func (m *Model) sidebarActive() bool {
	return m.showSidebar && m.width >= 76 && m.height >= 12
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
	return m.renderSessionChat(snap)
}

func (m *Model) renderSessionChat(snap manager.TaskSnapshot) string {
	if m.inHQChat() {
		return m.renderHQChat(snap)
	}
	m.clearHQHitboxes()
	spin := spinnerFrames[m.spinnerIdx%len(spinnerFrames)]
	mainLines := m.renderChatMainPane(snap, m.width, spin)

	const topY = 2
	overlayLimitY := m.chatComposerTopY - 1
	if overlayLimitY <= 0 || overlayLimitY > len(mainLines)-4 {
		overlayLimitY = len(mainLines) - 4
	}
	if m.chatProseEndY >= topY && m.chatProseEndY < overlayLimitY {
		overlayLimitY = m.chatProseEndY
	}

	floatW := m.floatingBoxWidth()
	m.tipX, m.tipEndX, m.tipTopY, m.tipEndY = 0, -1, 0, -1
	m.noteDelPopX, m.noteDelPopEndX, m.noteDelPopTopY, m.noteDelPopEndY = 0, -1, 0, -1
	m.noteDelYesY, m.noteDelNoY = -1, -1
	if !m.sidebarActive() || floatW == 0 {
		m.sidebarRows = nil
		m.sidebarX, m.sidebarEndX, m.sidebarTopY, m.sidebarEndY = 0, -1, 0, -1
		m.notesFloatRows = nil
		return strings.Join(mainLines, "\n")
	}

	// Narrower than sessionsBoxExpandMinWidth the box would cover the prose column, so it
	// collapses to a badge in the top divider until focused (→ or a click on the badge).
	if m.sessionsBoxCollapsed() && len(mainLines) > 1 {
		m.sidebarRows = nil
		m.notesFloatRows = nil
		line, x0, x1 := m.renderSessionsBadgeDivider(snap, m.width, spin)
		mainLines[1] = line
		m.sidebarX, m.sidebarEndX, m.sidebarTopY, m.sidebarEndY = x0, x1, 1, 1
		if x1 < x0 {
			m.sidebarX, m.sidebarEndX, m.sidebarTopY, m.sidebarEndY = 0, -1, 0, -1
		}
		return strings.Join(mainLines, "\n")
	}

	// Unified top-right floating window (Sessions on top + hairline divider + Parked & Notes below),
	// anchored below the top divider (topY = 2) and strictly above the bottom composer. It never
	// covers a pending permission/question box, /btw or shell card: it stays within the prose rows.
	floatX := max(1, m.width-floatW-1)
	availOverlay := overlayLimitY - topY + 1
	maxInner := min(m.height-8, availOverlay-2)
	if maxInner < 1 && len(mainLines) > 1 {
		// No room for the box above the prompt/composer (short terminal, pending prompt):
		// show the badge instead — never nothing, or other sessions' ▲/✗ go unseen — and
		// give keys back to the composer instead of steering an invisible box.
		m.sidebarFocused = false
		m.sidebarRows = nil
		m.notesFloatRows = nil
		line, x0, x1 := m.renderSessionsBadgeDivider(snap, m.width, spin)
		mainLines[1] = line
		m.sidebarX, m.sidebarEndX, m.sidebarTopY, m.sidebarEndY = x0, x1, 1, 1
		if x1 < x0 {
			m.sidebarX, m.sidebarEndX, m.sidebarTopY, m.sidebarEndY = 0, -1, 0, -1
		}
		return strings.Join(mainLines, "\n")
	}
	if maxInner < 1 {
		m.sidebarRows = nil
		m.sidebarX, m.sidebarEndX, m.sidebarTopY, m.sidebarEndY = 0, -1, 0, -1
		m.notesFloatRows = nil
		return strings.Join(mainLines, "\n")
	}

	// Preserve untouched prose lines so a left-adjacent review popover can compose
	// cleanly alongside the right floating window without slicing into ANSI escapes.
	origMainLines := append([]string(nil), mainLines...)
	rightBoxByY := make(map[int]string, len(mainLines))

	floatLines := m.renderFloatingSidePanel(snap.Task.Cwd, floatW, maxInner, topY, floatX)
	if len(floatLines) > 0 {
		m.sidebarX = floatX
		m.sidebarEndX = floatX + floatW - 1
		m.sidebarTopY = topY
		rendered := 0
		for i, boxLine := range floatLines {
			y := topY + i
			if y > overlayLimitY {
				break
			}
			mainLines[y] = overlayRightBox(mainLines[y], floatX, boxLine, m.width)
			rightBoxByY[y] = boxLine
			rendered++
		}
		if rendered > 0 {
			m.sidebarEndY = topY + rendered - 1
		} else {
			m.sidebarRows = nil
			m.sidebarX, m.sidebarEndX, m.sidebarTopY, m.sidebarEndY = 0, -1, 0, -1
			m.notesFloatRows = nil
		}
	} else {
		m.sidebarRows = nil
		m.sidebarX, m.sidebarEndX, m.sidebarTopY, m.sidebarEndY = 0, -1, 0, -1
		m.notesFloatRows = nil
	}

	// Render subtle random tip card directly below the top-right floating window (or at topY
	// when there are no notes) when there is comfortable breathing room above the composer.
	if m.tipCardAllowed(snap) {
		tipTopY := topY
		if m.sidebarEndY >= topY {
			tipTopY = m.sidebarEndY + 2 // 1 blank breathing row below top-right floating window
		}
		tipLimitY := overlayLimitY
		if m.chatProseEndY > 0 && m.chatProseEndY < tipLimitY {
			tipLimitY = m.chatProseEndY
		}
		tipMaxBottom := tipLimitY - 1 // leave 1 blank row above composer / pending box / /btw
		tipLines := renderFloatingTipBox(m.currentTip(), floatW)
		if len(tipLines) > 0 && tipTopY+len(tipLines)-1 <= tipMaxBottom {
			for i, boxLine := range tipLines {
				y := tipTopY + i
				mainLines[y] = overlayRightBox(mainLines[y], floatX, boxLine, m.width)
				rightBoxByY[y] = boxLine
			}
			m.tipX = floatX
			m.tipEndX = floatX + floatW - 1
			m.tipTopY = tipTopY
			m.tipEndY = tipTopY + len(tipLines) - 1
		}
	}

	// Floating delete confirmation popover anchored right beside the selected item in the
	// top-right Notes box (takes precedence over the read-only left review card).
	if m.noteDelConfirmID != "" && m.sidebarFocused && m.sidebarEndY >= topY {
		popLimitY := overlayLimitY
		if m.chatProseEndY > 0 && m.chatProseEndY < popLimitY {
			popLimitY = m.chatProseEndY
		}
		anchorY := m.sidebarTopY + 1
		for _, hit := range m.notesFloatRows {
			if hit.parkedID == m.noteDelConfirmID {
				anchorY = hit.yStart
				break
			}
		}
		placeLeft := floatX >= 29
		var popW, popX, popTopY int
		if placeLeft {
			popW = min(38, floatX-2)
			popX = floatX - popW - 1
			popTopY = anchorY - 1
		} else {
			popW = min(floatW, max(26, m.width-2))
			popX = max(1, m.width-popW-1)
			popTopY = m.sidebarEndY + 1
		}
		popLines, yesRelStart, yesRelEnd, noRelStart, noRelEnd := renderNoteDeleteConfirmBox(m.noteDelConfirmTitle, m.noteDelConfirmKind, popW)
		if popTopY+len(popLines)-1 > popLimitY {
			popTopY = popLimitY - len(popLines) + 1
		}
		if popTopY < topY {
			popTopY = topY
		}
		for i, popLine := range popLines {
			y := popTopY + i
			if y < topY || y > popLimitY || y >= len(mainLines) {
				break
			}
			if placeLeft {
				if rBox, hasRight := rightBoxByY[y]; hasRight {
					left := clipANSIWidth(origMainLines[y], max(0, popX-1))
					if lw := lipgloss.Width(left); lw < popX {
						left += strings.Repeat(" ", popX-lw)
					}
					combined := left + popLine + " " + rBox
					if rem := m.width - lipgloss.Width(combined); rem > 0 {
						combined += strings.Repeat(" ", rem)
					}
					mainLines[y] = combined
				} else {
					mainLines[y] = overlayRightBox(origMainLines[y], popX, popLine, m.width)
				}
			} else {
				mainLines[y] = overlayRightBox(mainLines[y], popX, popLine, m.width)
			}
		}
		m.noteDelPopX = popX
		m.noteDelPopEndX = popX + popW - 1
		m.noteDelPopTopY = popTopY
		m.noteDelPopEndY = popTopY + len(popLines) - 1
		if popTopY+2 <= popLimitY {
			m.noteDelYesY = popTopY + 2
			m.noteDelYesXStart = popX + yesRelStart
			m.noteDelYesXEnd = popX + yesRelEnd
			m.noteDelNoY = popTopY + 2
			m.noteDelNoXStart = popX + noRelStart
			m.noteDelNoXEnd = popX + noRelEnd
		}
	} else if m.sidebarFocused && m.sidebarEndY >= topY && floatX >= 36 {
		// When the top-right floating Notes & Parked window is focused and the selected item is
		// long (truncated or multi-line/parked brief), render a spacious review card immediately
		// to the left of the floating window!
		notesItems, _, _, _ := m.floatingNotesParkedItems(snap.Task.Cwd)
		if len(notesItems) > 0 && m.notesFloatCursor >= 0 && m.notesFloatCursor < len(notesItems) {
			sel := notesItems[m.notesFloatCursor]
			if shouldShowLeftNoteReview(sel, floatW) {
				popW := min(56, floatX-3)
				popX := floatX - popW - 1 // 1-column gap between review card and right floating box
				popLimitY := overlayLimitY
				if m.chatProseEndY > 0 && m.chatProseEndY < popLimitY {
					popLimitY = m.chatProseEndY
				}
				availPopH := popLimitY - topY + 1
				maxPopInner := min(16, availPopH-2)
				if popLines := renderNoteLeftReviewBox(sel, snap.Task.Cwd, popW, maxPopInner); len(popLines) > 0 {
					anchorY := m.sidebarTopY
					for _, hit := range m.notesFloatRows {
						if hit.idx == m.notesFloatCursor {
							anchorY = hit.yStart
							break
						}
					}
					popTopY := anchorY - 1
					if popTopY+len(popLines)-1 > popLimitY {
						popTopY = popLimitY - len(popLines) + 1
					}
					if popTopY < topY {
						popTopY = topY
					}
					for i, popLine := range popLines {
						y := popTopY + i
						if y < topY || y > popLimitY || y >= len(mainLines) {
							break
						}
						if rBox, hasRight := rightBoxByY[y]; hasRight {
							left := clipANSIWidth(origMainLines[y], max(0, popX-1))
							if lw := lipgloss.Width(left); lw < popX {
								left += strings.Repeat(" ", popX-lw)
							}
							combined := left + popLine + " " + rBox
							if rem := m.width - lipgloss.Width(combined); rem > 0 {
								combined += strings.Repeat(" ", rem)
							}
							mainLines[y] = combined
						} else {
							mainLines[y] = overlayRightBox(origMainLines[y], popX, popLine, m.width)
						}
					}
				}
			}
		}
	}

	return strings.Join(mainLines, "\n")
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

func (m *Model) renderFloatingSidePanel(cwd string, boxW, maxInnerRows, topY, floatX int) []string {
	m.sidebarRows = nil
	m.notesFloatRows = nil
	innerW := max(20, boxW-2)

	notesItems, _, parkCount, noteCount := m.floatingNotesParkedItems(cwd)
	if len(notesItems) == 0 && !m.sidebarFocused {
		return nil
	}

	m.sidebarSection = sidebarNotes
	bStyle := styleDivider
	titleStyle := styleDrawerTitle
	if m.sidebarFocused {
		bStyle = stylePromptCaret
		titleStyle = styleUserLabel
	}

	leadGlyph, baseTitle := floatingNotesHeaderMeta(parkCount, noteCount)
	focusTag := ""
	if m.sidebarFocused {
		focusTag = " " + stylePromptCaret.Render("· focus")
	}
	countSuffix := ""
	if len(notesItems) > 0 {
		countSuffix = fmt.Sprintf(" (%d)", len(notesItems))
	}
	titleMax := max(6, innerW-len(countSuffix)-lipgloss.Width(focusTag)-7)
	headLabel := truncateDisplay(baseTitle, titleMax) + countSuffix
	topLabel := " " + leadGlyph + " " + titleStyle.Render(headLabel) + focusTag + " "
	topFill := max(0, innerW-1-lipgloss.Width(topLabel))
	topBorder := bStyle.Render("╭─") + topLabel + bStyle.Render(strings.Repeat("─", topFill)+"╮")

	notesCap := 12
	if m.sidebarFocused {
		notesCap = 14
	}
	notesBudget := min(notesCap, maxInnerRows)
	var notesBody []string
	var notesHidden int
	if len(notesItems) == 0 {
		notesBody = []string{padStyledWidth("  "+styleDim.Render("(no notes yet · press n)"), innerW)}
	} else if notesBudget >= 1 {
		notesStartY := topY + 1
		var noteHits []notesFloatHitRow
		notesBody, noteHits, notesHidden = m.renderFloatingNotesRows(cwd, notesItems, innerW, notesBudget, notesStartY, floatX, m.sidebarFocused)
		m.notesFloatRows = noteHits
	}

	// Build bottom border with readable contextual hints (always surfacing x del for notes!).
	hintText := "→ focus · Ctrl+\\"
	switch {
	case m.sidebarFocused && len(notesItems) == 0:
		hintText = "n add note · ← chat · q hide"
	case m.sidebarFocused:
		if m.notesFloatCursor >= 0 && m.notesFloatCursor < len(notesItems) && notesItems[m.notesFloatCursor].Kind == "note" {
			if innerW >= 33 {
				hintText = "↵ use · e edit · x del · n new"
			} else {
				hintText = "↵use e:edit x:del n:new"
			}
		} else if innerW >= 33 {
			hintText = "↵ use · v view · d new · x del"
		} else {
			hintText = "↵use v:view d:new x:del"
		}
	case notesHidden > 0:
		hintText = fmt.Sprintf("+%d · → focus · Ctrl+\\", notesHidden)
	}
	hintStyled := " " + styleDim.Render(truncateDisplay(hintText, max(6, innerW-3))) + " "
	botFill := max(0, innerW-1-lipgloss.Width(hintStyled))
	botBorder := bStyle.Render("╰─") + hintStyled + bStyle.Render(strings.Repeat("─", botFill)+"╯")

	vBar := bStyle.Render("│")
	out := make([]string, 0, len(notesBody)+2)
	out = append(out, topBorder)
	for _, row := range notesBody {
		out = append(out, vBar+padStyledWidth(row, innerW)+vBar)
	}
	out = append(out, botBorder)
	return out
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

	var reloadBoxLines []string
	if m.reloadConfirmPending {
		reloadBoxLines = m.renderReloadConfirmBox(paneWidth)
	}

	composerLines := m.renderComposer(snap, paneWidth)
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
	aboveComposerRows := 2 + len(inputBoxLines) + len(reloadBoxLines) + len(queuedLines) + attachRows + 1 + len(composerLines) + 1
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
			belowComposerLines = renderSlashArgDropdown(argCmd, argQuery, argOpts, cur, paneWidth)
		} else if mActive, _, mQuery, mMatches, mLoading := m.mentionDropdownState(snap); mActive {
			cur := min(m.mentionCursor, max(0, len(mMatches)-1))
			belowComposerLines = renderMentionDropdown(mQuery, mMatches, cur, mLoading, paneWidth)
		} else if argActive, argCmd, argQuery, argOpts := m.slashArgDropdown(input); argActive && !m.slashHidden {
			belowComposerLines = renderSlashArgDropdown(argCmd, argQuery, argOpts, 0, paneWidth)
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

	// Render docked status blocks (live subagents + child sessions + parked shelf) directly below the composer
	// when no transient inline panel or slash dropdown is occupying the below-composer slot.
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
			hasSubagents := shouldShowSubagentsDock(snap.Subagents, childTasks)
			hasBgTasks := len(snap.BgTasks) > 0
			// Only fall back to the bottom composer dock on truly narrow terminals where the
			// unified top-right floating window cannot fit (never re-clutter when hidden via Ctrl+\).
			showBottomNotesParked := m.floatingBoxWidth() == 0
			var parkedItems, notesItems []core.ParkedItem
			var parkedTotal, notesTotal int
			if showBottomNotesParked {
				parkedItems, _, parkedTotal = m.parkedForCwd(snap.Task.Cwd)
				notesItems, _, notesTotal = m.notesForCwd(snap.Task.Cwd)
			}

			if hasBgTasks {
				bgBudget := availDock
				if (hasSubagents || parkedTotal > 0) && availDock >= 3 {
					bgBudget = availDock - 1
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
			if remSub := availDock - len(dockLines); hasSubagents && remSub >= 1 {
				subBudget := remSub
				if parkedTotal > 0 && remSub >= 3 {
					subBudget = remSub - 1
				}
				maxRows := min(8, subBudget-1)
				subStart := len(dockLines)
				subLines, subHits := renderSubagentsDock(snap.Subagents, childTasks, paneWidth, spin, maxRows, m.currentNow(), len(snap.BgTasks))
				for i := range subHits {
					subHits[i].y += subStart
				}
				dockHits = append(dockHits, subHits...)
				dockLines = append(dockLines, subLines...)
			}
			remDock := availDock - len(dockLines)
			if parkedTotal > 0 && remDock >= 1 {
				compact := hasSubagents || hasBgTasks || notesTotal > 0 || remDock < 2
				maxParkedRows := min(3, remDock-1)
				dockLines = append(dockLines, renderParkedDock(parkedItems, snap.Task.Cwd, paneWidth, compact, maxParkedRows)...)
			}
			if remNotes := availDock - len(dockLines); notesTotal > 0 && remNotes >= 1 {
				dockLines = append(dockLines, renderNotesDock(notesItems, snap.Task.Cwd, paneWidth))
			}
			if len(dockLines) > 0 {
				fixedHeight += len(dockLines) + 1
			}
		}
	}

	var backgroundStatus string
	if len(dockLines) == 0 && snap.Task.State == core.StateIdle && (len(snap.BgTasks) > 0 || shouldShowSubagentsDock(snap.Subagents, childTasks)) {
		backgroundStatus = "  " + styleRunBadge.Render(spin) + " " + styleThinking.Render(truncateDisplay("Background work running", paneWidth-4))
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
		proseLines = []string{"", fmt.Sprintf("  %s %s", styleRunBadge.Render(spin), styleMuted.Render("Loading conversation history…"))}
	} else if m.inHQChat() && snap.IsEmpty() && snap.TimelineLen == 0 && len(snap.Timeline) == 0 {
		proseLines = m.hqWelcome(snap.Task, paneWidth)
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
			if !m.inHQChat() && m.sidebarActive() && !m.sessionsBoxCollapsed() {
				maxRight = max(0, paneWidth-m.floatingBoxWidth()-2)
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
	if snap.Task.State == core.StateRunning && len(m.inputRunes) > 0 && m.inputRunes[0] != '/' && m.inputRunes[0] != '!' && paneWidth >= 46 {
		hint := " " + styleKeyHint.Render("Enter") + styleDim.Render(" queue · ") + styleKeyHint.Render("Ctrl+G") + styleDim.Render(" side /sub ")
		hintW := lipgloss.Width(hint)
		if hintW+4 < paneWidth {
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
		out = append(out, attachLine)
	}
	if backgroundStatus != "" {
		out = append(out, backgroundStatus)
	}
	m.chatComposerTopY = len(out)
	out = append(out, composerTopRule)
	out = append(out, composerLines...)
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
		shiftBox(&m.btwBoxTopY, &m.btwBoxEndY)
		shiftBox(&m.peerCardTopY, &m.peerCardEndY)
		shiftBox(&m.shellBoxTopY, &m.shellBoxEndY)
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
	return out
}

type linkOpenedMsg struct {
	label string
	err   error
}

// openClickedLinkCmd opens web URLs and direct stat hits synchronously (zero lag) and
// runs slow repo WalkDir fallback asynchronously so Bubble Tea's UI loop never freezes.
func (m *Model) openClickedLinkCmd(linkURL, cwd string) tea.Cmd {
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

// Inline borderless panels rendered directly beneath the composer (in Chat) or
// beneath the Catalog divider (in Catalog), pushing content up with zero popups.
func (m *Model) renderActiveInlinePanel(width int) []string {
	switch m.mode {
	case modeNewTask:
		return m.renderInlineNewTaskPanel(width)
	case modeSelectModel:
		return m.renderInlineModelPanel(width)
	case modeRename:
		return m.renderInlineRenamePanel(width)
	case modeConfirmKill:
		return m.renderInlineConfirmKillPanel(width)
	case modeConfirmFork:
		return m.renderInlineConfirmForkPanel(width)
	case modeParked:
		return m.renderInlineParkedPanel(width)
	case modeFind:
		return m.renderInlineFindPanel(width)
	case modeUsage:
		return m.renderInlineUsagePanel(width)
	case modePermissions:
		return m.renderInlinePermissionsPanel(width)
	case modeDiff:
		return m.renderInlineDiffPanel(width)
	case modeSkills:
		return m.renderInlineSkillsPanel(width)
	case modeTheme:
		return m.renderInlineThemePanel(width)
	case modeDockInspect:
		return m.renderInlineDockPanel(width)
	case modeRemote:
		return m.renderInlineRemotePanel(width)
	case modeRemoteServer:
		return m.renderInlineRemoteServerPanel(width)
	case modeHelp:
		return m.renderInlineHelpPanel(width)
	default:
		return nil
	}
}

func (m *Model) renderInlineNewTaskPanel(width int) []string {
	heading := "New Session"
	subtitle := "  (provider, model, effort)"
	if m.newParkedID != "" {
		heading = "Delegate Parked Discussion"
		subtitle = "  (choose any agent, model, effort)"
	} else if m.newIsParallel {
		heading = "⑂ Fork Session"
		subtitle = "  (independent branch · source checkout stays untouched)"
	}
	head := "  " + styleDrawerTitle.Render(heading)
	if sub := styleDim.Render(subtitle); lipgloss.Width(head)+lipgloss.Width(sub) <= width {
		head += sub
	}

	cur := func(idx int) string {
		if m.newField == idx {
			return " " + styleSelectBar.Render("▌") + " "
		}
		return "   "
	}

	var pills []string
	for i, h := range allHarnesses {
		label := fmt.Sprintf("%d:%s", i+1, h)
		if !m.harnessInstalled(h) {
			label += " (not installed)"
		}
		if i == m.newHarnessIdx {
			pills = append(pills, stylePillActive.Foreground(harnessColor(h)).Render(label))
		} else {
			pills = append(pills, stylePillIdle.Render(label))
		}
	}
	harnessLine := cur(0) + styleMuted.Render(padRightDisplay("Harness:", 11)) + strings.Join(pills, " ")

	models := m.currentModelOptions()
	selMod := m.currentSelectedModel()
	idxSuffix := fmt.Sprintf(" (%d/%d)", m.newModelIdx+1, len(models))
	maxModelW := max(12, width-16-len(idxSuffix))
	modelText := fmt.Sprintf("‹ %s ›", truncateDisplay(selMod.Label, maxModelW))
	if m.newField == 1 {
		modelText = styleBold.Render(modelText) + styleDim.Render(idxSuffix)
	} else {
		modelText = styleText.Render(modelText)
	}
	modelLine := cur(1) + styleMuted.Render(padRightDisplay("Model:", 11)) + modelText

	effs := m.currentEffortOptions()
	effFieldLabel := padRightDisplay(discover.ProfileFor(allHarnesses[m.newHarnessIdx]).EffortLabel()+":", 11)
	var effortRow string
	if len(effs) == 0 {
		effortRow = cur(2) + styleMuted.Render(effFieldLabel) + styleDim.Render("(built into model)")
	} else {
		if m.newEffortIdx >= len(effs) {
			m.newEffortIdx = defaultEffortIndex(selMod)
		}
		var effPills []string
		for i, e := range effs {
			lbl := e
			if i == m.newEffortIdx {
				if m.newField == 2 {
					effPills = append(effPills, stylePillActive.Foreground(colorAccent).Render(lbl))
				} else {
					effPills = append(effPills, styleBold.Render(lbl))
				}
			} else {
				effPills = append(effPills, styleDim.Render(lbl))
			}
		}
		effLine := strings.Join(effPills, " ")
		if lipgloss.Width(effLine) > max(16, width-14) {
			selLbl := effs[m.newEffortIdx]
			effLine = styleBold.Render(fmt.Sprintf("‹ %s ›", truncateDisplay(selLbl, max(12, width-18))))
		}
		effortRow = cur(2) + styleMuted.Render(effFieldLabel) + effLine
	}

	valMax := max(12, width-14)
	nameStr := string(m.newName)
	var nameVal string
	if nameStr == "" {
		if m.newField == 3 {
			ph := truncateDisplay(" (optional — auto-named)", max(0, valMax-2))
			nameVal = m.endCursor() + styleDim.Render(ph)
		} else {
			nameVal = styleDim.Render(truncateDisplay("(auto-named from dir + harness)", valMax))
		}
	} else {
		shown := truncateLeft(nameStr, max(8, valMax-1))
		if m.newField == 3 {
			nameVal = styleText.Render(shown) + m.endCursor()
		} else {
			nameVal = styleText.Render(shown)
		}
	}
	nameRow := cur(3) + styleMuted.Render(padRightDisplay("Name:", 11)) + nameVal

	rawDirStr := strings.TrimSpace(string(m.newCwd))
	willCreateTag := ""
	if !m.onRemoteHost() && rawDirStr != "" && !strings.HasSuffix(rawDirStr, string(filepath.Separator)) {
		if expanded := core.ExpandHome(rawDirStr); expanded != "" {
			if _, err := os.Stat(expanded); errors.Is(err, os.ErrNotExist) {
				willCreateTag = " " + styleToolOK.Render("(will create)")
			}
		}
	}
	cwdBudget := max(8, valMax-1-lipgloss.Width(willCreateTag))
	cwdShown := truncateLeft(string(m.newCwd), cwdBudget)
	var cwdVal string
	if m.newField == 4 {
		cwdVal = styleText.Render(cwdShown) + m.endCursor()
	} else {
		cwdVal = styleMuted.Render(cwdShown)
	}
	dirRow := cur(4) + styleMuted.Render(padRightDisplay("Dir:", 11)) + cwdVal
	if willCreateTag != "" && lipgloss.Width(dirRow)+lipgloss.Width(willCreateTag) <= width {
		dirRow += willCreateTag
	}

	rows := []string{head, harnessLine, modelLine, effortRow, nameRow, dirRow}
	if m.newIsParallel {
		isRemoteFork := m.newPeerIdx > 0 && m.newPeerIdx < len(m.newPeerNames)
		willNativeFork := !isRemoteFork && !m.newWorktree && m.newSourceNativeID != "" && allHarnesses[m.newHarnessIdx] == m.newSourceHarness
		carryLabel := "carry (recent turns + transcript)"
		if willNativeFork {
			carryLabel = "carry (native full history)"
		} else if isRemoteFork || m.newWorktree {
			carryLabel = "carry (recent turns + diff)"
		}
		freshLabel := "fresh (blank thread)"
		if m.newSourceEmpty {
			freshLabel = "fresh (empty session)"
		}
		var ctxVal string
		if m.newCarryContext {
			if m.newField == 5 {
				ctxVal = stylePillActive.Foreground(colorGreen).Render(carryLabel) + "  " + styleDim.Render("fresh")
			} else {
				ctxVal = styleToolOK.Render(carryLabel) + "  " + styleDim.Render("fresh")
			}
		} else {
			if m.newField == 5 {
				ctxVal = styleDim.Render("carry") + "  " + stylePillActive.Foreground(colorAccent).Render(freshLabel)
			} else {
				ctxVal = styleDim.Render("carry  ") + styleBold.Render("fresh") + styleDim.Render(strings.TrimPrefix(freshLabel, "fresh"))
			}
		}
		rows = append(rows, truncateANSIWidth(cur(5)+styleMuted.Render(padRightDisplay("Context:", 11))+ctxVal, width))

		if isRemoteFork {
			destOpts := m.peerDestOptions()
			sel := destOpts[min(m.newPeerDestIdx, len(destOpts)-1)]
			destText := fmt.Sprintf("‹ %s ›", truncateDisplay(sel.label, max(14, width-20)))
			if m.newField == 6 {
				destText = stylePillActive.Foreground(colorGreen).Render(destText)
			} else {
				destText = styleToolOK.Render(destText)
			}
			rows = append(rows, truncateANSIWidth(cur(6)+styleMuted.Render(padRightDisplay("Dest:", 11))+destText, width))
			// Where it will land, in full: wrap rather than cut the path.
			if where := m.peerDestPreview(m.newPeerNames[m.newPeerIdx], sel); where != "" {
				lines := wrapPlain("→ "+where, max(16, width-15))
				for i, ln := range lines[:min(3, len(lines))] {
					if i > 0 {
						ln = "  " + ln
					}
					rows = append(rows, strings.Repeat(" ", 13)+styleDim.Render(ln))
				}
			}
		} else if m.newCanWorktree {
			hasChanges := m.newForkPreflight != nil && m.newForkPreflight.HasLocalChanges()
			wtOnNote := "on — will create worktree"
			if hasChanges {
				if m.newForkPreflight.UntrackedCount > 0 {
					wtOnNote = fmt.Sprintf("on — will create worktree (local changes · +%d untracked, %s)",
						m.newForkPreflight.UntrackedCount, formatBytesShort(m.newForkPreflight.UntrackedBytes))
				} else {
					wtOnNote = "on — will create worktree (local changes)"
				}
			}
			wtOffNote := "off — shared folder (no local changes)"
			if hasChanges {
				wtOffNote = "off — shared folder (no worktree)"
			}
			var wtVal string
			if m.newWorktree {
				if m.newField == 6 {
					wtVal = styleDim.Render("off") + "  " + stylePillActive.Foreground(colorGreen).Render(wtOnNote)
				} else {
					wtVal = styleDim.Render("off") + "  " + styleToolOK.Render(wtOnNote)
				}
			} else {
				if m.newField == 6 {
					wtVal = stylePillActive.Foreground(colorAccent).Render(wtOffNote) + "  " + styleDim.Render("on")
				} else {
					wtVal = styleBold.Render("off") + styleDim.Render(strings.TrimPrefix(wtOffNote, "off")+"  on")
				}
			}
			rows = append(rows, truncateANSIWidth(cur(6)+styleMuted.Render(padRightDisplay("Worktree:", 11))+wtVal, width))
			if m.newWorktree {
				wtName := m.forkWorktreeName()
				where := filepath.Join(m.localWorktreeContainerPreview(), wtName) + " (branch dxh/fork-" + wtName + "; suffix added if taken)"
				lines := wrapPlain("→ "+where, max(16, width-15))
				for i, ln := range lines[:min(3, len(lines))] {
					if i > 0 {
						ln = "  " + ln
					}
					rows = append(rows, strings.Repeat(" ", 13)+styleDim.Render(ln))
				}
			}
		}
		if len(m.newPeerNames) > 1 {
			var peerPills []string
			for i, pn := range m.newPeerNames {
				lbl := pn
				if i > 0 {
					lbl = "@" + pn
				}
				if i == m.newPeerIdx {
					if m.newField == 7 {
						peerPills = append(peerPills, stylePillActive.Foreground(colorAccent).Render(lbl))
					} else {
						peerPills = append(peerPills, styleBold.Render(lbl))
					}
				} else {
					peerPills = append(peerPills, styleDim.Render(lbl))
				}
			}
			rows = append(rows, truncateANSIWidth(cur(7)+styleMuted.Render(padRightDisplay("Target:", 11))+strings.Join(peerPills, " "), width))
		}
		if isRemoteFork {
			destOpts := m.peerDestOptions()
			if m.newPeerDestIdx == len(destOpts)-1 {
				pdShown := truncateLeft(string(m.newPeerDestPath), max(8, valMax-1))
				var pdVal string
				if m.newField == 8 {
					pdVal = styleText.Render(pdShown) + m.endCursor()
				} else if pdShown == "" {
					pdVal = styleDim.Render("~/code/<repo>")
				} else {
					pdVal = styleMuted.Render(pdShown)
				}
				rows = append(rows, truncateANSIWidth(cur(8)+styleMuted.Render(padRightDisplay("Peer Dir:", 11))+pdVal, width))
			}
		}
		if m.newForkPreflight != nil && len(m.newForkPreflight.Warnings) > 0 {
			warnLine := "   " + styleWarnBadge.Render("⚠ "+truncateDisplay(strings.Join(m.newForkPreflight.Warnings, " · "), max(16, width-6)))
			rows = append(rows, warnLine)
		}
	}
	hintRow := "  " + styleDim.Render(truncateDisplay("←/→ option · Tab/↑↓ field · Enter start · Esc cancel", max(12, width-4)))
	rows = append(rows, hintRow)
	return rows
}

func (m *Model) renderInlineConfirmKillPanel(width int) []string {
	if m.killParkedID != "" {
		isNote := false
		if item, ok := m.mgr.GetParked(m.killParkedID); ok && item.Kind == "note" {
			isNote = true
		}
		promptTitle := "Remove parked discussion?"
		promptSub := "Deletes the saved Markdown brief from ~/.dxh/parked."
		if isNote {
			promptTitle = "Remove note?"
			promptSub = "Deletes the saved note from ~/.dxh/notes."
		}
		prefix := "  " + styleErrBadge.Render(promptTitle) + "  "
		nameMax := max(8, width-lipgloss.Width(prefix)-1)
		row1 := prefix + styleBold.Render(truncateDisplay(m.killTaskName, nameMax))
		row2 := "  " + styleDim.Render(truncateDisplay(promptSub, max(12, width-4)))
		row3 := "  " + styleKeyHint.Render("[y]") + styleMuted.Render(" Remove   ") + styleKeyHint.Render("[n]") + styleMuted.Render(" Cancel")
		return []string{row1, row2, row3}
	}
	prefix := "  " + styleErrBadge.Render("Kill & archive session?") + "  "
	nameMax := max(8, width-lipgloss.Width(prefix)-1)
	row1 := prefix + styleBold.Render(truncateDisplay(m.killTaskName, nameMax))
	row2 := "  " + styleDim.Render(truncateDisplay("Terminates any running subprocess and removes it from active sessions.", max(12, width-4)))
	row3 := "  " + styleKeyHint.Render("[y]") + styleMuted.Render(" Kill   ") + styleKeyHint.Render("[n]") + styleMuted.Render(" Cancel")
	return []string{row1, row2, row3}
}

func (m *Model) updateConfirmFork(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	retMode := modeChat
	if m.prevMode == modeCatalog || m.activeTaskID == "" {
		retMode = modeCatalog
	}
	if m.confirmFork == nil {
		m.mode = retMode
		return m, nil
	}
	switch msg.String() {
	case "ctrl+c":
		return m.requestQuit("Ctrl+C")
	case "esc", "n":
		m.confirmFork = nil
		m.mode = retMode
		return m, nil
	case "w", " ", "left", "right", "h", "l":
		if m.confirmFork.CanWorktree {
			m.confirmFork.Worktree = !m.confirmFork.Worktree
			m.confirmFork.Touched = true
		}
		return m, nil
	case "enter", "y":
		if m.newForkSubmitting {
			return m, nil
		}
		plan := *m.confirmFork
		m.confirmFork = nil
		m.mode = retMode
		req := plan.Req
		req.Worktree = plan.Worktree && plan.CanWorktree
		m.newForkSubmitting = true
		if plan.OtherHarness {
			m.setToast("⑂ Forking to " + string(req.Harness) + "…")
			return m, m.forkToHarnessCmd(req)
		}
		m.setToast("⑂ Forking session…")
		return m, m.forkTaskCmd(req)
	}
	return m, nil
}

func (m *Model) renderInlineConfirmForkPanel(width int) []string {
	if m.confirmFork == nil {
		return nil
	}
	plan := m.confirmFork
	targetHarness := plan.Req.Harness
	if targetHarness == "" {
		targetHarness = plan.SourceHarness
	}
	heading := "⑂ Fork session"
	if plan.OtherHarness && targetHarness != "" {
		heading = "⑂ Fork to " + string(targetHarness)
	}
	var histTag string
	switch {
	case !plan.Req.CarryContext:
		if plan.SourceEmpty {
			histTag = "  (fresh — empty session)"
		} else {
			histTag = "  (fresh thread)"
		}
	case !plan.Worktree && !plan.OtherHarness && plan.SourceNativeID != "":
		histTag = "  (native full history)"
	default:
		histTag = "  (carried history + transcript)"
	}
	row1 := "  " + styleDrawerTitle.Render(heading) + styleDim.Render(histTag)
	rows := []string{truncateANSIWidth(row1, width)}

	hasChanges := plan.Preflight.HasLocalChanges()
	if plan.Worktree {
		reason := ""
		if hasChanges {
			if plan.Preflight.UntrackedCount > 0 {
				reason = fmt.Sprintf(" (local changes · +%d untracked, %s)",
					plan.Preflight.UntrackedCount, formatBytesShort(plan.Preflight.UntrackedBytes))
			} else {
				reason = " (local changes detected)"
			}
		}
		rows = append(rows, truncateANSIWidth("  "+styleToolOK.Render("Will create a git worktree")+styleDim.Render(reason), width))
		forkName := strings.TrimSpace(plan.Req.Name)
		if forkName == "" {
			forkName = manager.DefaultForkName(plan.SourceName, plan.Req.Cwd, targetHarness)
		}
		wtName := peer.ForkWorktreeName("dxh/fork-"+forkName, forkName)
		repoName := filepath.Base(plan.Req.Cwd)
		if plan.Preflight.MainRepoRoot != "" {
			repoName = filepath.Base(plan.Preflight.MainRepoRoot)
		}
		container := manager.WorktreeContainerDir("~/.dxh/worktrees", repoName, plan.Preflight.RootCommit)
		where := filepath.Join(container, wtName) + " (branch dxh/fork-" + wtName + ")"
		rows = append(rows, truncateANSIWidth("  "+styleDim.Render("→ "+where), width))
	} else {
		reason := " (no local changes)"
		if hasChanges {
			reason = " (local changes stay in shared folder)"
		}
		rows = append(rows, truncateANSIWidth("  "+styleBold.Render("Will NOT create a worktree")+styleDim.Render(reason), width))
		where := shortenPath(plan.Req.Cwd)
		rows = append(rows, truncateANSIWidth("  "+styleDim.Render("→ sharing "+where), width))
	}

	if prompt := strings.TrimSpace(plan.Req.Prompt); prompt != "" {
		rows = append(rows, truncateANSIWidth("  "+styleMuted.Render("Prompt: ")+styleText.Render(truncateDisplay(prompt, max(12, width-12))), width))
	}
	if plan.Worktree && len(plan.Preflight.Warnings) > 0 {
		warnLine := "  " + styleWarnBadge.Render("⚠ "+truncateDisplay(strings.Join(plan.Preflight.Warnings, " · "), max(16, width-6)))
		rows = append(rows, warnLine)
	}

	toggleLabel := " Create worktree instead   "
	if plan.Worktree {
		toggleLabel = " Share folder instead   "
	}
	hint := "  " + styleKeyHint.Render("[Enter]") + styleMuted.Render(" Confirm   ") +
		styleKeyHint.Render("[w]") + styleMuted.Render(toggleLabel) +
		styleKeyHint.Render("[Esc]") + styleMuted.Render(" Cancel")
	rows = append(rows, truncateANSIWidth(hint, width))
	return rows
}

func (m *Model) renderInlineModelPanel(width int) []string {
	models := m.modelOptionsForHarness(m.modelHarness)
	if m.modelOptIdx >= len(models) {
		m.modelOptIdx = 0
	}
	sel := models[m.modelOptIdx]
	effs := sel.Efforts
	if len(effs) == 0 && m.modelField == 1 {
		m.modelField = 0
	}
	if len(effs) > 0 && m.modelEffortIdx >= len(effs) {
		m.modelEffortIdx = defaultEffortIndex(sel)
	}

	cur := func(idx int) string {
		if m.modelField == idx {
			return " " + styleSelectBar.Render("▌") + " "
		}
		return "   "
	}

	prof := discover.ProfileFor(m.modelHarness)
	effLabelPad := padRightDisplay(prof.EffortLabel()+":", 10)
	modelLabelPad := padRightDisplay("Model:", 10)

	var panelTask core.Task
	var havePanelTask bool
	if m.mgr != nil {
		if s, ok := m.mgr.SnapshotMeta(m.modelTaskID); ok {
			panelTask, havePanelTask = s.Task, true
		}
	}
	where := "this session"
	if m.onRemoteHost() {
		where = "on @" + m.activeHost.Name
	}
	scopeLabel := string(m.modelHarness) + " · " + where
	if havePanelTask && strings.TrimSpace(panelTask.Name) != "" {
		scopeLabel = fmt.Sprintf("%s (%s · %s)", truncateDisplay(panelTask.Name, 22), m.modelHarness, where)
	}
	head := fmt.Sprintf("  %s", styleDrawerTitle.Render("Model & Effort · "+scopeLabel))
	if havePanelTask {
		curLbl := "chosen by " + string(m.modelHarness) + " for this account"
		if bm, ef := prof.DisplayModelEffort(panelTask.Model, panelTask.Effort); bm != "" {
			curLbl = bm
			if ef != "" {
				curLbl += " · " + ef
			}
		}
		extra := styleDim.Render("  (current: " + curLbl + ")")
		if lipgloss.Width(head)+lipgloss.Width(extra) <= width {
			head += extra
		}
	}

	maxModelW := max(14, width-28)
	modelText := fmt.Sprintf("‹ %s ›", truncateDisplay(sel.Label, maxModelW))
	if m.modelField == 0 {
		modelText = styleBold.Render(modelText) + styleDim.Render(fmt.Sprintf(" (%d/%d)", m.modelOptIdx+1, len(models)))
	} else {
		modelText = styleText.Render(modelText)
	}

	if len(effs) == 0 {
		return []string{
			head,
			cur(0) + styleMuted.Render(modelLabelPad) + modelText,
			"   " + styleMuted.Render(effLabelPad) + styleDim.Render("(built into model)"),
			"  " + styleDim.Render(truncateDisplay("←/→ change model · Enter apply (this session) · Esc close", max(12, width-4))),
		}
	}

	var effPills []string
	for i, e := range effs {
		lbl := e
		if i == m.modelEffortIdx {
			if m.modelField == 1 {
				effPills = append(effPills, stylePillActive.Foreground(colorAccent).Render(lbl))
			} else {
				effPills = append(effPills, styleBold.Render(lbl))
			}
		} else {
			effPills = append(effPills, styleMuted.Render(lbl))
		}
	}
	effLine := strings.Join(effPills, " ")
	if lipgloss.Width(effLine) > max(18, width-16) {
		effLine = styleBold.Render(fmt.Sprintf("‹ %s ›", effs[m.modelEffortIdx]))
	}

	lines := []string{
		head,
		cur(0) + styleMuted.Render(modelLabelPad) + modelText,
		cur(1) + styleMuted.Render(effLabelPad) + effLine,
	}
	if !m.modelListLive(m.modelHarness) {
		lines = append(lines, "  "+styleDim.Render(truncateDisplay(string(m.modelHarness)+" hasn't confirmed which of these models this account can use", max(12, width-4))))
	}
	return append(lines, "  "+styleDim.Render(truncateDisplay("←/→ change · ↑/↓ row · Enter apply · Esc close", max(12, width-4))))
}

func (m *Model) renderInlineRenamePanel(width int) []string {
	buf := truncateLeft(string(m.renameBuf), max(12, width-24))
	return []string{
		"  " + styleDrawerTitle.Render("Rename session:") + "  " + styleText.Render(buf) + m.endCursor(),
		"  " + styleDim.Render(truncateDisplay("Enter save · Esc cancel", max(12, width-4))),
	}
}

func countsFromSnapshots(snaps []manager.TaskSnapshot) (needsInput, running, total int) {
	total = len(snaps)
	for _, s := range snaps {
		switch s.Task.State {
		case core.StateNeedsInput:
			needsInput++
		case core.StateRunning:
			running++
		default:
			if countRunningSubagents(s.Subagents) > 0 || len(s.BgTasks) > 0 {
				running++
			}
		}
	}
	return needsInput, running, total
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
	inHQ := !remote && m.inHQChat()
	inHQWorker := !remote && m.inHQWorker()
	if remote {
		if m.hostReturnMode == modeChat && m.hostReturnCatalogKey == "" {
			back = "Esc back"
		}
	} else {
		if inHQWorker {
			if width >= 68 {
				back = "Esc · HQ"
			} else {
				back = "← Esc HQ"
			}
		} else if inHQ {
			back = "Ctrl+P catalog"
		}
		if rb := m.remoteHeaderBadge(); rb != "" {
			badges = append(badges, rb)
		}
	}
	if needs > 0 {
		badges = append(badges, styleWarnBadge.Render(fmt.Sprintf("▲ %d waiting", needs)))
	}
	if running > 0 {
		badges = append(badges, styleRunBadge.Render(fmt.Sprintf("● %d running", running)))
	}
	if width >= 84 && !remote && !inHQ {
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
		if inHQ {
			hqTag := styleDim.Render(" · ") + stylePromptCaret.Render("◈ HQ")
			if lipgloss.Width(left)+lipgloss.Width(hqTag)+rightW+1 <= width {
				left += hqTag
			}
		} else {
			hint := styleDim.Render(" · ? shortcuts")
			if width >= 72 && lipgloss.Width(left)+lipgloss.Width(hint)+rightW+1 <= width {
				left += hint
			}
		}
	}

	gap := width - lipgloss.Width(left) - rightW
	if gap < 1 {
		return truncateDisplay(right, width)
	}
	if inHQ && !inHQWorker {
		backW := lipgloss.Width(styleMuted.Render(back))
		endX := m.chatPaneXOffset() + width - 2
		m.hqCatalogPillX = max(m.chatPaneXOffset(), endX-backW+1)
		m.hqCatalogPillEndX = endX
	}
	return left + strings.Repeat(" ", gap) + right
}

func (m *Model) renderBottomDivider(width int) string {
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
	if !m.focused || (m.mode == modeChat && (m.sidebarFocused || m.hqSideFocused || m.hqFoldersFocused)) {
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

func (m *Model) renderAttachmentLine(width int) string {
	var totalBytes int64
	for _, att := range m.attachments {
		totalBytes += att.Size
	}
	summary := fmt.Sprintf("▸ 📎 %d image(s)", len(m.attachments))
	if sz := formatByteSize(totalBytes); sz != "" {
		summary += fmt.Sprintf(" (%s)", sz)
	}
	hint := styleDim.Render("  (Ctrl+X to clear)")
	line := " " + styleMuted.Render(summary)
	if lipgloss.Width(line)+lipgloss.Width(hint) <= width {
		line += hint
	}
	if lipgloss.Width(line) > width {
		line = " " + styleMuted.Render(truncateDisplay(summary, max(10, width-2)))
	}
	return line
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
	composerCursor := m.mode == modeChat && !m.shellHasKeys()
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
	glyph := stateGlyph(snap.Task.State, spin)
	if snap.Task.State == core.StateIdle && (countRunningSubagents(snap.Subagents) > 0 || runningChildren > 0 || len(snap.BgTasks) > 0) {
		glyph = styleRunBadge.Render(spin)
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
		cancelStr := ""
		if snap.Task.State == core.StateRunning && width >= 112 {
			cancelStr = styleDim.Render("Ctrl+C cancel")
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

		buildRight := func(withCancel, withUsage, withCtx, withGitFull, withGitCompact, withElapsed, withPermBadge, withModel, withEffort bool) string {
			var parts []string
			if withElapsed && elapsedStr != "" {
				parts = append(parts, elapsedStr)
			}
			if withCancel && cancelStr != "" {
				parts = append(parts, cancelStr)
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
			cancel, usage, ctx, gitFull, gitCompact, elapsed, permBadge, model, effort bool
		}{
			{true, true, true, true, false, true, true, width >= 62, width >= 72},
			{false, true, true, true, false, true, true, width >= 62, width >= 72},
			{false, false, true, true, false, true, true, width >= 62, width >= 72},
			{false, false, true, false, true, true, true, width >= 62, width >= 72},
			{false, false, true, false, true, true, false, width >= 62, width >= 72},
			{false, false, true, false, false, true, false, width >= 62, width >= 72},
			{false, false, false, false, false, true, false, width >= 62, width >= 72},
			{false, false, false, false, false, true, false, width >= 62, false},
			{false, false, false, false, false, false, false, width >= 62, false},
			{false, false, false, false, false, false, false, false, false},
		}
		for _, c := range candidates {
			r := buildRight(c.cancel, c.usage, c.ctx, c.gitFull, c.gitCompact, c.elapsed, c.permBadge, c.model, c.effort)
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
	prefix := "  " + glyph + " "
	prefixW := lipgloss.Width(prefix)
	hSuffix := " " + hPill
	hSuffixW := lipgloss.Width(hSuffix)
	availLeft := width - rightW - 2 // at least 2-space breathing gap before right
	name := strings.TrimSpace(m.hqTitle(snap.Task))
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

func (m *Model) openModelModal(t core.Task) {
	if m.mode == modeChat || m.mode == modeCatalog {
		m.prevMode = m.mode
	}
	m.modelTaskID = t.ID
	m.modelHarness = t.ActiveHarness
	m.modelField = 0
	m.modelOptIdx = 0
	m.modelEffortIdx = 0

	models := m.modelOptionsForHarness(t.ActiveHarness)
	m.modelOptIdx, m.modelEffortIdx = discover.ProfileFor(t.ActiveHarness).MatchOption(models, t.Model, t.Effort)
	m.mode = modeSelectModel
}

func (m *Model) updateSelectModel(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	models := m.modelOptionsForHarness(m.modelHarness)
	if m.modelOptIdx >= len(models) {
		m.modelOptIdx = 0
	}
	effs := models[m.modelOptIdx].Efforts
	if len(effs) == 0 {
		m.modelField = 0
		m.modelEffortIdx = 0
	} else if m.modelEffortIdx >= len(effs) {
		m.modelEffortIdx = 0
	}

	retMode := modeCatalog
	if m.prevMode == modeChat && m.activeTaskID != "" {
		retMode = modeChat
	}
	closePanel := func() {
		m.mode = retMode
	}

	switch msg.String() {
	case "esc":
		closePanel()
		return m, nil
	case "tab", "shift+tab":
		if len(effs) > 0 {
			m.modelField = (m.modelField + 1) % 2
		}
		return m, nil
	case "down", "j":
		if len(effs) > 0 && m.modelField < 1 {
			m.modelField++
		}
		return m, nil
	case "up", "k":
		if m.modelField > 0 {
			m.modelField--
			return m, nil
		}
		closePanel()
		return m, nil
	case "left", "h":
		if m.modelField == 0 && len(models) > 0 {
			m.modelOptIdx = (m.modelOptIdx - 1 + len(models)) % len(models)
			m.modelEffortIdx = defaultEffortIndex(models[m.modelOptIdx])
		} else if m.modelField == 1 && len(effs) > 0 {
			m.modelEffortIdx = (m.modelEffortIdx - 1 + len(effs)) % len(effs)
		}
		return m, nil
	case "right", "l":
		if m.modelField == 0 && len(models) > 0 {
			m.modelOptIdx = (m.modelOptIdx + 1) % len(models)
			m.modelEffortIdx = defaultEffortIndex(models[m.modelOptIdx])
		} else if m.modelField == 1 && len(effs) > 0 {
			m.modelEffortIdx = (m.modelEffortIdx + 1) % len(effs)
		}
		return m, nil
	case "enter":
		chosen := models[m.modelOptIdx]
		rawEff := ""
		if len(effs) > 0 {
			rawEff = effs[m.modelEffortIdx]
		}
		prof := discover.ProfileFor(m.modelHarness)
		resolvedModel, resolvedEff := prof.ResolveOption(chosen, rawEff)
		if err := m.mgr.SetTaskModelEffort(m.modelTaskID, resolvedModel, resolvedEff); err != nil {
			m.setErrorToast("Model error: " + err.Error())
		} else {
			m.setToast("Session model: " + sessionModelLabel(prof, resolvedModel, resolvedEff) + m.deferredApplyNote(m.modelTaskID, m.modelHarness))
		}
		closePanel()
		return m, nil
	}
	return m, nil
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
