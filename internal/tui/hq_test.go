package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

type hqFixture struct {
	mgr       *manager.Manager
	m         *Model
	cwd       string
	coordID   string
	blockedID string
	runningID string
	errorID   string
	idleID    string
	regularID string
}

func newHQTestFixture(t *testing.T) *hqFixture {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	t.Cleanup(func() { mgr.Close() })

	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		ad := &stubAdapter{
			h:      h,
			events: make(chan core.Event, 32),
			onSend: func(s *stubAdapter, text string) {
				switch {
				case strings.Contains(text, "BLOCK_ME"):
					s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
					s.events <- core.Event{
						Type: core.EventInputRequest,
						InputReq: &core.InputRequest{
							ID:      "req-push",
							Kind:    core.InputKindPermission,
							Title:   "Allow git push origin main?",
							Details: "git push origin main",
						},
					}
				case strings.Contains(text, "RUN_ME"):
					s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
					s.events <- core.Event{
						Type:      core.EventToolActivity,
						ToolID:    "t-run",
						ToolName:  "shell",
						ToolInfo:  "go test ./internal/tui",
						ToolState: core.ToolRunning,
					}
				case strings.Contains(text, "FAIL_ME"):
					s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
					s.events <- core.Event{Type: core.EventError, Error: "migration checksum mismatch"}
					s.events <- core.Event{Type: core.EventStateChanged, State: core.StateError}
				default:
					s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
					s.events <- core.Event{Type: core.EventTextDelta, Text: "Completed worker pass."}
					s.events <- core.Event{Type: core.EventTurnDone}
				}
			},
		}
		return ad, nil
	})

	cwd := t.TempDir()
	coord, err := mgr.CreateTask("project-hq", core.HarnessClaude, cwd)
	if err != nil {
		t.Fatalf("CreateTask coord: %v", err)
	}
	blocked, err := mgr.SpawnSession(manager.SpawnRequest{
		ParentTaskID: coord.ID,
		Name:         "deploy-release",
		Harness:      core.HarnessCodex,
		Cwd:          cwd,
	})
	if err != nil {
		t.Fatalf("SpawnSession blocked: %v", err)
	}
	if err := mgr.SetPermissionMode(blocked.ID, core.PermAsk); err != nil {
		t.Fatalf("SetPermissionMode blocked: %v", err)
	}
	running, err := mgr.SpawnSession(manager.SpawnRequest{
		ParentTaskID: coord.ID,
		Name:         "test-runner",
		Harness:      core.HarnessAgy,
		Cwd:          cwd,
	})
	if err != nil {
		t.Fatalf("SpawnSession running: %v", err)
	}
	errored, err := mgr.SpawnSession(manager.SpawnRequest{
		ParentTaskID: coord.ID,
		Name:         "db-migrate",
		Harness:      core.HarnessClaude,
		Cwd:          cwd,
	})
	if err != nil {
		t.Fatalf("SpawnSession errored: %v", err)
	}
	idle, err := mgr.SpawnSession(manager.SpawnRequest{
		ParentTaskID: coord.ID,
		Name:         "docs-polish",
		Harness:      core.HarnessCodex,
		Cwd:          cwd,
	})
	if err != nil {
		t.Fatalf("SpawnSession idle: %v", err)
	}
	regular, err := mgr.CreateTask("ad-hoc-chat", core.HarnessAgy, cwd)
	if err != nil {
		t.Fatalf("CreateTask regular: %v", err)
	}

	if err := mgr.SendPrompt(blocked.ID, "BLOCK_ME"); err != nil {
		t.Fatalf("SendPrompt blocked: %v", err)
	}
	if err := mgr.SendPrompt(running.ID, "RUN_ME"); err != nil {
		t.Fatalf("SendPrompt running: %v", err)
	}
	if err := mgr.SendPrompt(errored.ID, "FAIL_ME"); err != nil {
		t.Fatalf("SendPrompt errored: %v", err)
	}
	if err := mgr.SendPrompt(idle.ID, "DONE_ME"); err != nil {
		t.Fatalf("SendPrompt idle: %v", err)
	}

	waitForTaskSnapshot(t, mgr, blocked.ID, "blocked worker needs_input", func(s manager.TaskSnapshot) bool {
		return s.Task.State == core.StateNeedsInput && s.PendingInput != nil
	})
	waitForTaskSnapshot(t, mgr, running.ID, "running worker tool activity", func(s manager.TaskSnapshot) bool {
		return s.Task.State == core.StateRunning && strings.Contains(s.LastActivity, "go test ./internal/tui")
	})
	waitForTaskSnapshot(t, mgr, errored.ID, "errored worker state", func(s manager.TaskSnapshot) bool {
		return s.Task.State == core.StateError
	})
	waitForTaskSnapshot(t, mgr, idle.ID, "idle worker finished", func(s manager.TaskSnapshot) bool {
		return s.Task.State == core.StateIdle && strings.Contains(s.LastAssistant, "Completed worker pass.")
	})

	f := &hqFixture{
		mgr:       mgr,
		cwd:       cwd,
		coordID:   coord.ID,
		blockedID: blocked.ID,
		runningID: running.ID,
		errorID:   errored.ID,
		idleID:    idle.ID,
		regularID: regular.ID,
	}
	if err := mgr.SaveSetting(hqRootPrefix+coord.ID, "1"); err != nil {
		t.Fatal(err)
	}
	m := newTestModel(mgr)
	m.mode = modeChat
	m.setActiveTask(coord.ID)
	f.m = m
	return f
}

func TestHQWideSplitLayoutAndLiveWorkerStates(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m

	items := m.hqItems(f.coordID)
	if len(items) != 5 || items[0].snap.Task.ID != f.coordID {
		t.Fatal("expected pinned coordinator and 4 agents")
	}
	for i := 2; i < len(items); i++ {
		if items[i].snap.LastMessageAt.After(items[i-1].snap.LastMessageAt) {
			t.Fatal("expected newest activity first")
		}
	}

	for _, sz := range [][2]int{{92, 24}, {120, 30}, {160, 40}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		if !m.hqSplitActive() {
			t.Fatalf("expected hqSplitActive() at %dx%d", sz[0], sz[1])
		}
		view := m.View()
		assertLayoutFits(t, fmt.Sprintf("hq-wide-%dx%d", sz[0], sz[1]), view, sz[0], sz[1])

		plain := stripANSI(view)
		for _, want := range []string{
			"HQ",
			"COORDINATOR",
			"project-hq",
			"HQ AGENTS (4)",
			"deploy-release",
			"db-migrate",
			"test-runner",
			"docs-polish",
			"Allow git push",
		} {
			if !strings.Contains(plain, want) {
				t.Errorf("%dx%d: wide HQ view missing %q:\n%s", sz[0], sz[1], want, plain)
			}
		}
		// Providers must be visible (full or short tags).
		if !strings.Contains(plain, "codex") && !strings.Contains(plain, "cdx") {
			t.Errorf("%dx%d: expected codex provider tag in HQ side list:\n%s", sz[0], sz[1], plain)
		}
		if !strings.Contains(plain, "claude") && !strings.Contains(plain, "cld") {
			t.Errorf("%dx%d: expected claude provider tag in HQ side list:\n%s", sz[0], sz[1], plain)
		}
		if !strings.Contains(plain, "agy") {
			t.Errorf("%dx%d: expected agy provider tag in HQ side list:\n%s", sz[0], sz[1], plain)
		}
		// HQ workers must not be duplicated into the bottom subagent dock while in wide split mode.
		if strings.Contains(plain, "subagents active") {
			t.Errorf("%dx%d: HQ workers should not duplicate into bottom subagent dock:\n%s", sz[0], sz[1], plain)
		}
	}
}

func TestHQKeyboardNavigationInspectOpenAndEasyReturn(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	m.Update(tea.WindowSizeMsg{Width: 130, Height: 34})
	_ = m.View()

	// Type a draft on the coordinator to verify it survives inspecting a worker and returning.
	m.inputRunes = []rune("follow up with release notes")
	m.inputPos = len(m.inputRunes)
	index := func(id string) string {
		for i, it := range m.hqItems(f.coordID) {
			if it.snap.Task.ID == id {
				return fmt.Sprint(i)
			}
		}
		t.Fatal("missing agent")
		return ""
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(index(f.blockedID)), Alt: true})
	if m.activeTaskID != f.blockedID {
		t.Fatalf("Alt+number should open the blocked agent, got activeTaskID=%s", m.activeTaskID)
	}
	workerView := stripANSI(m.View())
	if !strings.Contains(workerView, "Esc · coordinator") {
		t.Fatalf("worker view header should show easy return to coordinator:\n%s", workerView)
	}
	if !strings.Contains(workerView, "Allow git push origin main?") {
		t.Fatalf("opened blocked worker should show its pending permission prompt:\n%s", workerView)
	}

	// Alt+0 returns straight to coordinator even while typing in worker composer.
	m.inputRunes = []rune("worker draft")
	m.inputPos = len(m.inputRunes)
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("0"), Alt: true})
	if m.activeTaskID != f.coordID {
		t.Fatalf("Alt+0 should return to coordinator, got %s", m.activeTaskID)
	}
	if string(m.inputRunes) != "follow up with release notes" {
		t.Fatalf("coordinator draft should be preserved, got %q", string(m.inputRunes))
	}

	// Clear coordinator draft, press → to focus HQ side list, navigate & inspect, then Enter to open.
	m.inputRunes, m.inputPos = nil, 0
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	if !m.hqSideFocused || m.hqSideCursor != 0 {
		t.Fatalf("→ on empty composer should focus HQ side list at coordinator (0), got focused=%v cursor=%d", m.hqSideFocused, m.hqSideCursor)
	}

	// Move down to the newest agent and verify inline inspect preview renders.
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.hqSideCursor != 1 {
		t.Fatalf("↓ in HQ side list should move to index 1, got %d", m.hqSideCursor)
	}
	focusedView := stripANSI(m.View())
	assertLayoutFits(t, "hq-side-focused", m.View(), 130, 34)
	if !strings.Contains(focusedView, "INSPECT · HQ AGENT") {
		t.Fatalf("focused HQ side list should render inline inspect preview:\n%s", focusedView)
	}

	// b should find a blocker even if recent messages moved it down.
	m.Update(key('b'))
	target := m.hqItems(f.coordID)[m.hqSideCursor]
	if !target.blocked() {
		t.Fatal("b missed blockers")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.activeTaskID != target.snap.Task.ID || m.hqSideFocused {
		t.Fatal("Enter should open selected agent")
	}

	// Esc on empty worker composer returns directly to coordinator (not Catalog!).
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat || m.activeTaskID != f.coordID {
		t.Fatalf("Esc from HQ worker should return to coordinator, got mode=%v active=%s", m.mode, m.activeTaskID)
	}

	// Open a worker via → + number quick-jump, then return via ← on empty composer.
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(index(f.runningID))})
	if m.activeTaskID != f.runningID {
		t.Fatalf("number should open the running agent (%s), got %s", f.runningID, m.activeTaskID)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if m.mode != modeChat || m.activeTaskID != f.coordID {
		t.Fatalf("← on empty composer in HQ worker should return to coordinator, got mode=%v active=%s", m.mode, m.activeTaskID)
	}

	// Ctrl+P from a worker jumps directly to Catalog; Esc from coordinator also returns to Catalog.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(index(f.blockedID)), Alt: true})
	if m.activeTaskID != f.blockedID {
		t.Fatalf("expected worker active before Ctrl+P")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.mode != modeCatalog {
		t.Fatalf("Ctrl+P from HQ worker should return to Catalog, got mode=%v", m.mode)
	}

	// Return to coordinator and verify Esc goes to Catalog.
	m.jumpToHQTask(f.coordID)
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeCatalog {
		t.Fatalf("Esc from HQ coordinator should return to Catalog, got mode=%v", m.mode)
	}
}

func TestHQMouseInteraction(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	m.Update(tea.WindowSizeMsg{Width: 130, Height: 34})
	_ = m.View()

	// Find the hitbox for the running worker and click it.
	var runHit *hqHitRow
	var coordHit *hqHitRow
	for i := range m.hqSideRows {
		h := &m.hqSideRows[i]
		if h.taskID == f.runningID {
			runHit = h
		}
		if h.taskID == f.coordID {
			coordHit = h
		}
	}
	if runHit == nil || coordHit == nil {
		t.Fatalf("expected hitboxes for coordinator and running worker, got %+v", m.hqSideRows)
	}

	clickX := m.hqSideX + 2
	m.Update(tea.MouseMsg{X: clickX, Y: runHit.yStart, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.activeTaskID != f.runningID {
		t.Fatalf("clicking worker row should open %s, got %s", f.runningID, m.activeTaskID)
	}

	// Re-render and click coordinator row to return.
	_ = m.View()
	m.Update(tea.MouseMsg{X: clickX, Y: coordHit.yStart, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.activeTaskID != f.coordID {
		t.Fatalf("clicking coordinator row should return to %s, got %s", f.coordID, m.activeTaskID)
	}
}

func TestHQNarrowFallbackLayoutAndDrawer(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m

	for _, sz := range [][2]int{{60, 20}, {72, 22}, {80, 24}, {91, 24}} {
		m.hqDrawerOpen = false
		m.hqSideFocused = false
		m.setActiveTask(f.coordID)
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		if m.hqSplitActive() {
			t.Fatalf("expected narrow fallback (hqSplitActive=false) at %dx%d", sz[0], sz[1])
		}

		// Closed state: persistent top HQ status strip visible and fits cleanly.
		view := m.View()
		assertLayoutFits(t, fmt.Sprintf("hq-narrow-closed-%dx%d", sz[0], sz[1]), view, sz[0], sz[1])
		plain := stripANSI(view)
		if !strings.Contains(plain, "◈ HQ") {
			t.Fatalf("%dx%d: narrow HQ view missing top HQ badge:\n%s", sz[0], sz[1], plain)
		}
		if m.hqBadgeY != 1 || m.hqBadgeEndX < m.hqBadgeX {
			t.Fatalf("%dx%d: expected clickable narrow HQ badge hitbox on row 1, got y=%d x=[%d..%d]", sz[0], sz[1], m.hqBadgeY, m.hqBadgeX, m.hqBadgeEndX)
		}

		// Open drawer via → on empty composer; verify workers & blockers visible and layout fits.
		m.Update(tea.KeyMsg{Type: tea.KeyRight})
		if !m.hqDrawerOpen || !m.hqSideFocused {
			t.Fatalf("%dx%d: → should open & focus narrow HQ drawer", sz[0], sz[1])
		}
		drawerView := m.View()
		assertLayoutFits(t, fmt.Sprintf("hq-narrow-drawer-%dx%d", sz[0], sz[1]), drawerView, sz[0], sz[1])
		drawerPlain := stripANSI(drawerView)
		if !strings.Contains(drawerPlain, "▲") || !strings.Contains(drawerPlain, "COORDINATOR") {
			t.Fatalf("%dx%d: narrow HQ drawer should list coordinator and workers:\n%s", sz[0], sz[1], drawerPlain)
		}

		// Open the most recent agent.
		newest := m.hqItems(f.coordID)[1].snap.Task.ID
		m.Update(tea.KeyMsg{Type: tea.KeyDown})
		m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		if m.activeTaskID != newest || m.hqDrawerOpen || m.hqSideFocused {
			t.Fatalf("%dx%d: Enter in narrow drawer should open blocked worker and close drawer, got active=%s open=%v focus=%v", sz[0], sz[1], m.activeTaskID, m.hqDrawerOpen, m.hqSideFocused)
		}

		// Narrow worker view fits and Esc returns to coordinator.
		wView := m.View()
		assertLayoutFits(t, fmt.Sprintf("hq-narrow-worker-%dx%d", sz[0], sz[1]), wView, sz[0], sz[1])
		m.Update(tea.KeyMsg{Type: tea.KeyEsc})
		if m.activeTaskID != f.coordID {
			t.Fatalf("%dx%d: Esc in narrow HQ worker should return to coordinator, got %s", sz[0], sz[1], m.activeTaskID)
		}

		// Clicking the top HQ badge toggles the drawer open and closed.
		_ = m.View()
		m.Update(tea.MouseMsg{X: m.hqBadgeX + 1, Y: m.hqBadgeY, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
		if !m.hqDrawerOpen {
			t.Fatalf("%dx%d: clicking narrow HQ badge should open drawer", sz[0], sz[1])
		}
		m.Update(tea.MouseMsg{X: m.hqBadgeX + 1, Y: m.hqBadgeY, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
		if m.hqDrawerOpen {
			t.Fatalf("%dx%d: clicking narrow HQ badge again should close drawer", sz[0], sz[1])
		}
	}
}

func TestCatalogHQGroupingAndVisibleAttention(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	m.mode = modeCatalog
	m.catalogGroupIdx = 0 // default inbox

	// HQ and ordinary agents share the same list, with blockers promoted once.
	if _, err := m.mgr.SpawnSession(manager.SpawnRequest{ParentTaskID: f.regularID, Name: "ordinary-agent", Harness: core.HarnessClaude}); err != nil {
		t.Fatal(err)
	}
	_, groups, _ := m.buildCatalog()
	got := groupKinds(groups)
	names := strings.Join(got["subagents"], ",")
	if len(got["subagents"]) != 3 || !strings.Contains(names, "ordinary-agent") || !strings.Contains(names, "test-runner") || !strings.Contains(names, "docs-polish") {
		t.Fatalf("combined sub-agents: %v", got)
	}
	attention := strings.Join(got["your_turn"], ",")
	if !strings.Contains(attention, "deploy-release") || !strings.Contains(attention, "db-migrate") {
		t.Fatalf("expected blockers in Needs You: %v", got)
	}
	for _, g := range groups {
		if g.Kind == "hq" || g.Kind == "desk" {
			t.Fatal("unexpected separate HQ section")
		}
	}
	for _, sz := range [][2]int{{60, 20}, {80, 24}, {120, 30}, {160, 40}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		view := m.View()
		assertLayoutFits(t, fmt.Sprintf("catalog-hq-%dx%d", sz[0], sz[1]), view, sz[0], sz[1])
		plain := stripANSI(view)
		if sz[0] == 160 && (strings.Count(plain, "SUB-AGENTS (3)") != 1 || !strings.Contains(plain, "HQ agent · project-hq")) {
			t.Fatalf("expected one combined section with HQ attribution:\n%s", plain)
		}
		if strings.Contains(plain, "◈ HQ AGENTS") {
			t.Fatal("duplicate HQ group")
		}
		if !strings.Contains(plain, "▲") {
			t.Fatalf("%dx%d: Catalog missing visible HQ attention (▲):\n%s", sz[0], sz[1], plain)
		}
	}

	// Searching still finds matching HQ sessions normally.
	m.catalogQuery = []rune("deploy-release")
	_, searchGroups, _ := m.buildCatalog()
	searchGot := groupKinds(searchGroups)
	if len(searchGot["hq"]) != 0 || strings.Join(searchGot["your_turn"], ",") != "deploy-release" {
		t.Fatalf("search should surface matching blocked HQ worker in results, got %v", searchGot)
	}
	m.catalogQuery = nil

	// Legacy Catalog is untouched when hqRootID returns empty for all sessions.
	if err := m.mgr.SaveSetting(hqRootPrefix+f.coordID, ""); err != nil {
		t.Fatal(err)
	}
	_, legacyGroups, _ := m.buildCatalog()
	legacyGot := groupKinds(legacyGroups)
	if len(legacyGot["hq"]) != 0 {
		t.Fatalf("legacy Catalog should have no hq group when hqRootID is empty, got %v", legacyGot)
	}
	if !strings.Contains(strings.Join(legacyGot["your_turn"], ","), "deploy-release") {
		t.Fatalf("legacy Catalog should route blocked non-HQ session to your_turn, got %v", legacyGot)
	}
}

func TestCatalogHQShortcutCallsOpenHQForSelectedProject(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	m.mode = modeCatalog
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})

	// Create a second project folder so Catalog has multiple folder tabs + All.
	otherDir := t.TempDir()
	if _, err := f.mgr.CreateTask("other-proj-session", core.HarnessCodex, otherDir); err != nil {
		t.Fatalf("CreateTask other: %v", err)
	}

	// 1. Selecting a specific project folder tab and pressing Q calls openHQ(that project).
	m.catalogFolder = otherDir
	m.catalogFolderChosen = true
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("Q")})
	first := m.activeTaskID
	if s, ok := m.mgr.SnapshotMeta(first); !ok || s.Task.Cwd != otherDir || m.hqRootID(first) != first {
		t.Fatal("did not open the correct HQ")
	}

	// 2. On the All tab, pressing Q resolves the highlighted session's project folder.
	m.mode = modeCatalog
	m.catalogFolder = ""
	_, _, flat := m.buildCatalog()
	targetIdx := -1
	for i, e := range flat {
		if e.Title == "other-proj-session" {
			targetIdx = i
			break
		}
	}
	if targetIdx < 0 {
		t.Fatalf("expected other-proj-session in All Catalog list")
	}
	m.catalogCursor = targetIdx
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("Q")})
	if m.mode != modeChat || m.activeTaskID != first {
		t.Fatal("did not reopen the highlighted project HQ")
	}

	// 3. Pressing Q on a remote session does not invoke openHQ and shows a clear toast.
	m.mode = modeCatalog
	remoteFlat := []catalogEntry{{
		SessionKey:   "remote:1",
		Title:        "remote-job",
		Cwd:          "/remote/proj",
		RemoteTaskID: "r1",
		Host:         backend.PeerRef{Name: "mini"},
	}}
	m.catalogFolder = ""
	m.catalogCursor = 0
	cmd := m.openHQFromCatalog(remoteFlat)
	if cmd != nil || m.mode != modeCatalog || !strings.Contains(m.toast, "local") {
		t.Fatalf("remote session should refuse a local HQ: %s", m.toast)
	}

	// 4. Help keymaps document both Catalog 'Q' and HQ chat navigation.
	if !keymapHas(catalogKeymap(), "Q") {
		t.Fatalf("Catalog keymap must document Q shortcut for HQ")
	}
	if !keymapHas(chatKeymap(), "Alt+0") {
		t.Fatalf("Chat keymap must document HQ return shortcut Alt+0")
	}
}

func TestHQSelectionVisibleInShortDrawer(t *testing.T) {
	m := &Model{hqSideFocused: true}
	items := make([]hqSessionItem, 25)
	for i := range items {
		items[i].snap.Task.ID = fmt.Sprintf("task-%02d", i)
		items[i].title = items[i].snap.Task.ID
		items[i].isCoordinator = i == 0
	}
	for budget := 2; budget <= 26; budget++ {
		for i := range items {
			m.hqSelectionID = items[i].snap.Task.ID
			lines, hits := m.renderHQListBody(items, "task-00", 40, budget, 0, "*", true)
			visible := map[string]bool{}
			for _, hit := range hits {
				if hit.yEnd >= len(lines) {
					t.Fatalf("budget %d, hit outside drawer: %+v", budget, hit)
				}
				visible[hit.taskID] = true
			}
			if !visible["task-00"] || !visible[m.hqSelectionID] {
				t.Errorf("budget %d, selected %d hidden: %+v", budget, i, hits)
				break
			}
		}
	}
}
