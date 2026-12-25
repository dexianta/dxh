package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	rootID    string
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
	root, err := mgr.CreateTask("project-hq", core.HarnessClaude, cwd)
	if err != nil {
		t.Fatalf("CreateTask root: %v", err)
	}
	blocked, err := mgr.SpawnSession(manager.SpawnRequest{
		ParentTaskID: root.ID,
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
		ParentTaskID: root.ID,
		Name:         "test-runner",
		Harness:      core.HarnessAgy,
		Cwd:          cwd,
	})
	if err != nil {
		t.Fatalf("SpawnSession running: %v", err)
	}
	errored, err := mgr.SpawnSession(manager.SpawnRequest{
		ParentTaskID: root.ID,
		Name:         "db-migrate",
		Harness:      core.HarnessClaude,
		Cwd:          cwd,
	})
	if err != nil {
		t.Fatalf("SpawnSession errored: %v", err)
	}
	idle, err := mgr.SpawnSession(manager.SpawnRequest{
		ParentTaskID: root.ID,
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
		rootID:    root.ID,
		blockedID: blocked.ID,
		runningID: running.ID,
		errorID:   errored.ID,
		idleID:    idle.ID,
		regularID: regular.ID,
	}
	if err := mgr.SaveSetting(core.HQRootPrefix+root.ID, "1"); err != nil {
		t.Fatal(err)
	}
	m := newTestModel(mgr)
	m.mode = modeChat
	m.setActiveTask(root.ID)
	f.m = m
	return f
}

func TestHQWideSplitLayoutAndLiveWorkerStates(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m

	items := m.hqItems(f.rootID)
	if len(items) != 5 || items[0].snap.Task.ID != f.rootID {
		t.Fatal("expected pinned HQ and 4 agents")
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
			"project-hq",
			"AGENTS (4)",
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

	// Type a draft on the HQ to verify it survives inspecting a worker and returning.
	m.inputRunes = []rune("follow up with release notes")
	m.inputPos = len(m.inputRunes)
	index := func(id string) string {
		for i, it := range m.hqItems(f.rootID) {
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
	if !strings.Contains(workerView, "Esc · HQ") {
		t.Fatalf("worker view header should show easy return to HQ:\n%s", workerView)
	}
	if !strings.Contains(workerView, "Allow git push origin main?") {
		t.Fatalf("opened blocked worker should show its pending permission prompt:\n%s", workerView)
	}

	// Alt+0 returns straight to HQ even while typing in worker composer.
	m.inputRunes = []rune("worker draft")
	m.inputPos = len(m.inputRunes)
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("0"), Alt: true})
	if m.activeTaskID != f.rootID {
		t.Fatalf("Alt+0 should return to HQ, got %s", m.activeTaskID)
	}
	if string(m.inputRunes) != "follow up with release notes" {
		t.Fatalf("HQ draft should be preserved, got %q", string(m.inputRunes))
	}

	// Clear HQ draft, press → to focus HQ side list, navigate & inspect, then Enter to open.
	m.inputRunes, m.inputPos = nil, 0
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	if !m.hqSideFocused || m.hqSideCursor != 0 {
		t.Fatalf("→ on empty composer should focus HQ side list at HQ (0), got focused=%v cursor=%d", m.hqSideFocused, m.hqSideCursor)
	}

	// Move down to the newest agent and verify inline inspect preview renders.
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.hqSideCursor != 1 {
		t.Fatalf("↓ in HQ side list should move to index 1, got %d", m.hqSideCursor)
	}
	focusedView := stripANSI(m.View())
	assertLayoutFits(t, "hq-side-focused", m.View(), 130, 34)
	if !strings.Contains(focusedView, "INSPECT · AGENT") {
		t.Fatalf("focused HQ side list should render inline inspect preview:\n%s", focusedView)
	}

	// b should find a blocker even if recent messages moved it down.
	m.Update(key('b'))
	target := m.hqItems(f.rootID)[m.hqSideCursor]
	if !target.blocked() {
		t.Fatal("b missed blockers")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.activeTaskID != target.snap.Task.ID || m.hqSideFocused {
		t.Fatal("Enter should open selected agent")
	}

	// Esc on empty worker composer returns directly to HQ (not Catalog!).
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat || m.activeTaskID != f.rootID {
		t.Fatalf("Esc from HQ worker should return to HQ, got mode=%v active=%s", m.mode, m.activeTaskID)
	}

	// Open a worker via → + number quick-jump, then return via ← on empty composer.
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(index(f.runningID))})
	if m.activeTaskID != f.runningID {
		t.Fatalf("number should open the running agent (%s), got %s", f.runningID, m.activeTaskID)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if m.mode != modeChat || m.activeTaskID != f.rootID {
		t.Fatalf("← on empty composer in HQ worker should return to HQ, got mode=%v active=%s", m.mode, m.activeTaskID)
	}

	// Ctrl+P from a worker jumps directly to Catalog; Esc from HQ also returns to Catalog.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(index(f.blockedID)), Alt: true})
	if m.activeTaskID != f.blockedID {
		t.Fatalf("expected worker active before Ctrl+P")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.mode != modeCatalog {
		t.Fatalf("Ctrl+P from HQ worker should return to Catalog, got mode=%v", m.mode)
	}

	// Return to HQ and verify Esc stays in HQ mode (focusing Left Folders),
	// while Ctrl+P switches explicitly back to Catalog.
	m.jumpToHQTask(f.rootID)
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat || !m.hqFoldersFocused {
		t.Fatalf("Esc from HQ should focus HQ folders (stay in HQ mode), got mode=%v foldersFocused=%v", m.mode, m.hqFoldersFocused)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.hqFoldersFocused || m.mode != modeChat {
		t.Fatalf("Esc from focused HQ folders should return to HQ dialog, got mode=%v foldersFocused=%v", m.mode, m.hqFoldersFocused)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.mode != modeCatalog {
		t.Fatalf("Ctrl+P from HQ should switch to Catalog, got mode=%v", m.mode)
	}
}

func TestHQMouseInteraction(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	m.Update(tea.WindowSizeMsg{Width: 130, Height: 34})
	_ = m.View()

	// Find the hitbox for the running worker and click it.
	var runHit *hqHitRow
	var rootHit *hqHitRow
	for i := range m.hqSideRows {
		h := &m.hqSideRows[i]
		if h.key == "agent:"+f.runningID {
			runHit = h
		}
		if h.key == "hq:"+f.rootID {
			rootHit = h
		}
	}
	if runHit == nil || rootHit == nil {
		t.Fatalf("expected hitboxes for HQ and running worker, got %+v", m.hqSideRows)
	}

	clickX := m.hqSideX + 2
	m.Update(tea.MouseMsg{X: clickX, Y: runHit.yStart, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.activeTaskID != f.runningID {
		t.Fatalf("clicking worker row should open %s, got %s", f.runningID, m.activeTaskID)
	}

	// Re-render and click HQ row to return.
	_ = m.View()
	m.Update(tea.MouseMsg{X: clickX, Y: rootHit.yStart, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.activeTaskID != f.rootID {
		t.Fatalf("clicking HQ row should return to %s, got %s", f.rootID, m.activeTaskID)
	}
}

func TestHQNarrowFallbackLayoutAndDrawer(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m

	for _, sz := range [][2]int{{60, 20}, {72, 22}, {80, 24}, {91, 24}} {
		m.hqDrawerOpen = false
		m.hqSideFocused = false
		m.setActiveTask(f.rootID)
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
		if !strings.Contains(drawerPlain, "▲") || !strings.Contains(drawerPlain, "HQ") {
			t.Fatalf("%dx%d: narrow HQ drawer should list HQ and workers:\n%s", sz[0], sz[1], drawerPlain)
		}

		// Open the most recent agent.
		newest := m.hqItems(f.rootID)[1].snap.Task.ID
		m.Update(tea.KeyMsg{Type: tea.KeyDown})
		m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		if m.activeTaskID != newest || m.hqDrawerOpen || m.hqSideFocused {
			t.Fatalf("%dx%d: Enter in narrow drawer should open blocked worker and close drawer, got active=%s open=%v focus=%v", sz[0], sz[1], m.activeTaskID, m.hqDrawerOpen, m.hqSideFocused)
		}

		// Narrow worker view fits and Esc returns to HQ.
		wView := m.View()
		assertLayoutFits(t, fmt.Sprintf("hq-narrow-worker-%dx%d", sz[0], sz[1]), wView, sz[0], sz[1])
		m.Update(tea.KeyMsg{Type: tea.KeyEsc})
		if m.activeTaskID != f.rootID {
			t.Fatalf("%dx%d: Esc in narrow HQ worker should return to HQ, got %s", sz[0], sz[1], m.activeTaskID)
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

	// Catalog stays focused on regular sessions & ordinary sub-agents, hiding HQ
	// HQ sessions and HQ workers from the session list while surfacing HQ status
	// in the top-bar ◈ HQ switcher pill.
	if _, err := m.mgr.SpawnSession(manager.SpawnRequest{ParentTaskID: f.regularID, Name: "ordinary-agent", Harness: core.HarnessClaude}); err != nil {
		t.Fatal(err)
	}
	_, groups, _ := m.buildCatalog()
	got := groupKinds(groups)
	if strings.Join(got["subagents"], ",") != "ordinary-agent" {
		t.Fatalf("Catalog sub-agents should include only ordinary sub-agents (not HQ workers), got: %v", got)
	}
	for kind, titles := range got {
		joined := strings.Join(titles, ",")
		for _, hqName := range []string{"project-hq", "deploy-release", "db-migrate", "test-runner", "docs-polish"} {
			if strings.Contains(joined, hqName) {
				t.Fatalf("Catalog %s should hide HQ session %q, got: %v", kind, hqName, got)
			}
		}
	}
	for _, sz := range [][2]int{{60, 20}, {80, 24}, {120, 30}, {160, 40}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		view := m.View()
		assertLayoutFits(t, fmt.Sprintf("catalog-hq-%dx%d", sz[0], sz[1]), view, sz[0], sz[1])
		plain := stripANSI(view)
		if !strings.Contains(plain, "◈ HQ") || !strings.Contains(plain, "▲2") {
			t.Fatalf("%dx%d: Catalog header missing ◈ HQ mode pill with blocked count (▲2):\n%s", sz[0], sz[1], plain)
		}
		if strings.Contains(plain, "HQ agent ·") {
			t.Fatalf("%dx%d: Catalog rows should not leak HQ sessions/agents:\n%s", sz[0], sz[1], plain)
		}
	}

	// Clicking the top-bar ◈ HQ pill enters HQ mode cleanly.
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 30})
	_ = m.View()
	if m.catalogHQPillEndX < m.catalogHQPillX {
		t.Fatalf("expected clickable top-bar ◈ HQ pill hitbox, got [%d..%d]", m.catalogHQPillX, m.catalogHQPillEndX)
	}
	m.Update(tea.MouseMsg{X: m.catalogHQPillX + 1, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.mode != modeChat || m.activeTaskID != f.rootID {
		t.Fatalf("clicking top-bar ◈ HQ pill should open HQ %s, got mode=%v active=%s", f.rootID, m.mode, m.activeTaskID)
	}

	// Clicking "Ctrl+P catalog" in HQ mode switches cleanly back to Catalog.
	_ = m.View()
	if m.hqCatalogPillEndX < m.hqCatalogPillX {
		t.Fatalf("expected clickable HQ header catalog pill hitbox, got [%d..%d]", m.hqCatalogPillX, m.hqCatalogPillEndX)
	}
	m.Update(tea.MouseMsg{X: m.hqCatalogPillX + 1, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.mode != modeCatalog {
		t.Fatalf("clicking HQ header catalog pill should return to Catalog, got mode=%v", m.mode)
	}

	// Legacy Catalog behavior returns when a task is no longer marked as HQ.
	if err := m.mgr.SaveSetting(core.HQRootPrefix+f.rootID, ""); err != nil {
		t.Fatal(err)
	}
	_, legacyGroups, _ := m.buildCatalog()
	legacyGot := groupKinds(legacyGroups)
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
	nodes := make([]hqSideNode, 25)
	for i := range nodes {
		it := &hqSessionItem{}
		it.snap.Task.ID = fmt.Sprintf("task-%02d", i)
		it.title = it.snap.Task.ID
		nodes[i] = hqSideNode{kind: hqNodeAgent, session: it, key: hqSessionKey("task-00", it.snap.Task.ID)}
	}
	nodes[0].kind = hqNodeHQ
	for budget := 2; budget <= 26; budget++ {
		for i, node := range nodes {
			m.hqSelectionKey = node.key
			lines, hits := m.renderHQListBody(nodes, "task-00", 40, budget, 0, "*")
			visible := map[string]bool{}
			for _, hit := range hits {
				if hit.yEnd >= len(lines) {
					t.Fatalf("budget %d, hit outside drawer: %+v", budget, hit)
				}
				visible[hit.key] = true
			}
			if !visible["hq:task-00"] || !visible[m.hqSelectionKey] {
				t.Errorf("budget %d, selected %d hidden: %+v", budget, i, hits)
				break
			}
		}
	}
}

func TestHQThreePaneFoldersAndRightMetadata(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m

	// Create a second project folder with an ordinary session (no HQ yet) and a third pinned folder.
	secondDir := t.TempDir()
	thirdDir := t.TempDir()
	if _, err := f.mgr.CreateTask("second-regular-chat", core.HarnessCodex, secondDir); err != nil {
		t.Fatalf("CreateTask second: %v", err)
	}
	if _, err := f.mgr.CreateTask("third-regular-chat", core.HarnessAgy, thirdDir); err != nil {
		t.Fatalf("CreateTask third: %v", err)
	}
	if !f.mgr.ToggleFolderPin(thirdDir) {
		t.Fatal("expected thirdDir to be pinned")
	}

	// Populate cached git status and a folder note so right-pane metadata has rich context.
	m.gitCache = map[string]gitStatusInfo{
		f.cwd: {Branch: "feat/hq-3pane", Dirty: true},
	}
	if _, err := f.mgr.SaveNote(f.rootID, "Release checklist note"); err != nil {
		t.Fatalf("SaveNote: %v", err)
	}

	// 1. Wide (>=124) renders all 3 panes: Left (folders only) | Center | Right (metadata + agents).
	for _, sz := range [][2]int{{124, 28}, {140, 32}, {160, 40}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		if !m.hqFoldersSplitActive() || !m.hqSplitActive() {
			t.Fatalf("%dx%d: expected 3-pane HQ split active", sz[0], sz[1])
		}
		if m.chatPaneXOffset() <= 0 {
			t.Fatalf("%dx%d: expected positive chatPaneXOffset in 3-pane mode", sz[0], sz[1])
		}
		view := m.View()
		assertLayoutFits(t, fmt.Sprintf("hq-3pane-%dx%d", sz[0], sz[1]), view, sz[0], sz[1])
		plain := stripANSI(view)

		// Verify Left folders header, Right lightweight metadata (git branch + notes), and agents.
		for _, want := range []string{"FOLDERS", "feat/hq-3pane*", "1 note", "HQ", "AGENTS (4)"} {
			if !strings.Contains(plain, want) {
				t.Errorf("%dx%d: 3-pane HQ view missing %q:\n%s", sz[0], sz[1], want, plain)
			}
		}

		// Left pane must contain ONLY folders (never sub-agent or regular session names).
		leftLines := make([]string, 0, sz[1])
		for _, line := range strings.Split(plain, "\n") {
			if len(line) >= m.hqFoldersEndX+1 {
				leftLines = append(leftLines, line[:m.hqFoldersEndX+1])
			}
		}
		leftText := strings.Join(leftLines, "\n")
		for _, forbidden := range []string{"deploy-release", "test-runner", "docs-polish", "second-regular-chat", "ad-hoc-chat"} {
			if strings.Contains(leftText, forbidden) {
				t.Errorf("%dx%d: left folders pane must not leak session/sub-agent %q:\n%s", sz[0], sz[1], forbidden, leftText)
			}
		}
	}

	// Verify pinned folder ranks first and active folder rolls up its 2 blockers.
	folders := m.hqFolderItems(f.rootID)
	if len(folders) != 3 {
		t.Fatalf("expected 3 local folders in HQ list, got %d: %+v", len(folders), folders)
	}
	if folders[0].cwd != thirdDir || !folders[0].pinned {
		t.Fatalf("expected pinned folder %s first, got %+v", thirdDir, folders[0])
	}
	var activeFolder *hqFolderItem
	for i := range folders {
		if folders[i].cwd == f.cwd {
			activeFolder = &folders[i]
		}
	}
	if activeFolder == nil || !activeFolder.active || activeFolder.blocked != 2 || activeFolder.workers != 4 {
		t.Fatalf("expected active folder with rolled-up blocked=2 workers=4, got %+v", activeFolder)
	}

	// 2. Keyboard navigation: ← on empty HQ composer focuses Left Folders, Enter switches HQ.
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 32})
	_ = m.View()
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if !m.hqFoldersFocused {
		t.Fatal("← on empty HQ composer should focus HQ folders pane")
	}
	targetIdx := -1
	for i, it := range folders {
		if it.cwd == secondDir {
			targetIdx = i
			break
		}
	}
	if targetIdx < 0 {
		t.Fatal("secondDir missing from HQ folders list")
	}
	m.hqFoldersCursor = targetIdx
	m.hqFoldersSelectionCwd = secondDir
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.hqFoldersFocused {
		t.Fatal("Enter in HQ folders pane should unfocus back to chat")
	}
	secondRoot := m.activeTaskID
	if secondRoot == "" || secondRoot == f.rootID || m.hqRootID(secondRoot) != secondRoot {
		t.Fatalf("expected new HQ for secondDir, got %s", secondRoot)
	}
	if snap, ok := f.mgr.SnapshotMeta(secondRoot); !ok || snap.Task.Cwd != secondDir {
		t.Fatalf("expected secondDir HQ cwd=%s, got %+v", secondDir, snap.Task.Cwd)
	}

	// 3. Mouse click on the original folder row in Left pane switches directly back to f.cwd's existing HQ.
	_ = m.View()
	var origHit *hqFolderHitRow
	for i := range m.hqFoldersRows {
		if m.hqFoldersRows[i].cwd == f.cwd {
			origHit = &m.hqFoldersRows[i]
			break
		}
	}
	if origHit == nil {
		t.Fatalf("missing mouse hitbox for %s in %+v", f.cwd, m.hqFoldersRows)
	}
	m.Update(tea.MouseMsg{X: m.hqFoldersX + 2, Y: origHit.yStart, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.activeTaskID != f.rootID {
		t.Fatalf("clicking original folder in left pane should reopen %s, got %s", f.rootID, m.activeTaskID)
	}

	// 4. Medium (100x26) & narrow (76x22) show folder drawer on ← and fit cleanly.
	for _, sz := range [][2]int{{100, 26}, {76, 22}} {
		m.hqFoldersFocused = false
		m.hqFoldersDrawerOpen = false
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		if m.hqFoldersSplitActive() {
			t.Fatalf("%dx%d: expected folders drawer fallback rather than 3-pane split", sz[0], sz[1])
		}
		view := m.View()
		assertLayoutFits(t, fmt.Sprintf("hq-folders-closed-%dx%d", sz[0], sz[1]), view, sz[0], sz[1])
		if m.hqFolderBadgeY != 1 || m.hqFolderBadgeEndX < m.hqFolderBadgeX {
			t.Fatalf("%dx%d: expected clickable folder badge on row 1, got y=%d x=[%d..%d]", sz[0], sz[1], m.hqFolderBadgeY, m.hqFolderBadgeX, m.hqFolderBadgeEndX)
		}

		// Open folders drawer via ←
		m.Update(tea.KeyMsg{Type: tea.KeyLeft})
		if !m.hqFoldersDrawerOpen || !m.hqFoldersFocused {
			t.Fatalf("%dx%d: ← should open & focus HQ folders drawer", sz[0], sz[1])
		}
		drawerView := m.View()
		assertLayoutFits(t, fmt.Sprintf("hq-folders-drawer-%dx%d", sz[0], sz[1]), drawerView, sz[0], sz[1])
		if !strings.Contains(stripANSI(drawerView), "◈ HQ FOLDERS") {
			t.Fatalf("%dx%d: folders drawer missing title:\n%s", sz[0], sz[1], stripANSI(drawerView))
		}
		// Close via Esc
		m.Update(tea.KeyMsg{Type: tea.KeyEsc})
		if m.hqFoldersDrawerOpen || m.hqFoldersFocused {
			t.Fatalf("%dx%d: Esc should close folders drawer", sz[0], sz[1])
		}
	}
}

func TestHQFolderPinKeepsSelection(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	if _, err := f.mgr.CreateTask("another project", core.HarnessCodex, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 32})
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	m.Update(tea.KeyMsg{Type: tea.KeyEnd})
	target := m.hqFoldersSelectionCwd

	check := func(wantPin bool, wantIndex int) {
		t.Helper()
		if _, pinned := f.mgr.PinnedFolders()[target]; pinned != wantPin {
			t.Fatalf("pin state = %v, want %v", pinned, wantPin)
		}
		if m.hqFoldersSelectionCwd != target || m.hqFoldersCursor != wantIndex || m.activeTaskID != f.rootID {
			t.Fatalf("selection = %q at %d, want %q at %d in original HQ", m.hqFoldersSelectionCwd, m.hqFoldersCursor, target, wantIndex)
		}
	}

	m.Update(key('*'))
	check(true, 0)
	m.Update(key('P'))
	check(false, 1)

	// Right-click a row that was not selected, in both the wide rail and narrow drawer.
	m.Update(tea.KeyMsg{Type: tea.KeyHome})
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	for _, tc := range []struct {
		width, wantIndex int
		wantPin          bool
	}{{140, 0, true}, {70, 1, false}} {
		m.Update(tea.WindowSizeMsg{Width: tc.width, Height: 28})
		if tc.width < hqFoldersSplitMinWidth {
			m.Update(tea.KeyMsg{Type: tea.KeyLeft})
			m.Update(tea.KeyMsg{Type: tea.KeyDown})
		}
		view := m.View()
		var row *hqFolderHitRow
		for i := range m.hqFoldersRows {
			if m.hqFoldersRows[i].cwd == target {
				row = &m.hqFoldersRows[i]
				break
			}
		}
		if row == nil {
			t.Fatalf("%d: missing mouse hitbox for %q:\n%s", tc.width, target, stripANSI(view))
		}
		_, before := f.mgr.PinnedFolders()[target]
		click := tea.MouseMsg{X: m.hqFoldersX + 2, Y: row.yStart, Button: tea.MouseButtonRight}
		click.Action = tea.MouseActionRelease
		m.Update(click)
		if _, after := f.mgr.PinnedFolders()[target]; after != before {
			t.Fatal("right release toggled pin")
		}
		click.Action = tea.MouseActionPress
		m.Update(click)
		check(tc.wantPin, tc.wantIndex)
	}
}

func TestHQFolderArchiveRestoreAndOpen(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	target, next, archivedOnly := t.TempDir(), t.TempDir(), t.TempDir()
	for _, dir := range []string{target, next} {
		if _, err := f.mgr.CreateTask("another project", core.HarnessCodex, dir); err != nil {
			t.Fatal(err)
		}
		f.mgr.ToggleFolderPin(dir)
	}
	f.mgr.ToggleFolderArchive(archivedOnly)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 26})
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	m.Update(tea.KeyMsg{Type: tea.KeyHome})
	if m.hqFoldersSelectionCwd != target {
		t.Fatalf("expected first pin to be selected, got %q", m.hqFoldersSelectionCwd)
	}

	m.Update(key('-'))
	folders := m.hqFolderItems(f.rootID)
	if len(folders) != 2 || m.hqFoldersSelectionCwd != next || m.hqFoldersCursor != 0 || !m.hqFoldersFocused || m.activeTaskID != f.rootID {
		t.Fatalf("archiving should hide the folder and select the next row, got folders=%+v selection=%q", folders, m.hqFoldersSelectionCwd)
	}
	if _, ok := f.mgr.ArchivedFolders()[target]; !ok {
		t.Fatal("folder archive was not persisted")
	}

	m.Update(key('a'))
	folders = m.hqFolderItems(f.rootID)
	if !m.hqFoldersShowArchived || len(folders) != 4 || folders[0].cwd != next || folders[1].cwd != f.cwd ||
		folders[2].cwd != target || !folders[2].archived || !folders[2].pinned ||
		folders[3].cwd != archivedOnly || !folders[3].archived {
		t.Fatalf("expected archived folders, including a folder with only archive metadata, after active folders: %+v", folders)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m.Update(key('H'))
	if _, ok := f.mgr.ArchivedFolders()[target]; ok || m.hqFoldersSelectionCwd != target || m.hqFoldersCursor != 0 {
		t.Fatalf("H should restore the selected folder to its pinned position, got %q at %d", m.hqFoldersSelectionCwd, m.hqFoldersCursor)
	}

	m.Update(key('H'))
	if m.hqFoldersSelectionCwd != target || m.hqFoldersCursor != 2 {
		t.Fatalf("archiving while visible should keep selection on %q, got %q at %d", target, m.hqFoldersSelectionCwd, m.hqFoldersCursor)
	}
	m.Update(key('-'))
	if _, ok := f.mgr.ArchivedFolders()[target]; ok {
		t.Fatal("- should restore an archived folder")
	}
	m.Update(key('-'))
	m.Update(key('a'))
	if m.hqFoldersShowArchived || m.hqFoldersSelectionCwd != f.cwd {
		t.Fatalf("hiding archived rows should move selection back to current HQ, got %q", m.hqFoldersSelectionCwd)
	}
	m.Update(key('a'))
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if _, ok := f.mgr.ArchivedFolders()[target]; ok {
		t.Fatal("opening an archived folder should restore it")
	}
	if m.activeHQRootID() != m.activeTaskID || m.activeTaskCwd() != target || m.hqFoldersFocused || m.hqFoldersDrawerOpen {
		t.Fatalf("Enter should restore and open the selected folder, got %q", m.activeTaskCwd())
	}
}

func TestHQFolderArchiveActive(t *testing.T) {
	t.Run("switch to first remaining folder", func(t *testing.T) {
		f := newHQTestFixture(t)
		m := f.m
		next, other := t.TempDir(), t.TempDir()
		stale := filepath.Join(t.TempDir(), "stale-HQ")
		task, err := f.mgr.CreateTask("missing project HQ", core.HarnessCodex, stale)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.mgr.SaveSetting(core.HQRootPrefix+task.ID, "1"); err != nil {
			t.Fatal(err)
		}
		m.indexHQSessions(f.mgr.SortedSnapshots())
		f.mgr.ToggleFolderPin(stale)
		for _, dir := range []string{next, other} {
			if _, err := f.mgr.CreateTask("another project", core.HarnessCodex, dir); err != nil {
				t.Fatal(err)
			}
		}
		f.mgr.ToggleFolderPin(next)
		m.Update(tea.WindowSizeMsg{Width: 140, Height: 32})
		m.Update(tea.KeyMsg{Type: tea.KeyLeft})
		m.Update(key('H'))
		if m.mode != modeChat || m.activeTaskCwd() != next || m.activeHQRootID() != m.activeTaskID {
			t.Fatalf("expected HQ in first remaining folder %q, got %q", next, m.activeTaskCwd())
		}
		if _, ok := f.mgr.ArchivedFolders()[f.cwd]; !ok {
			t.Fatal("previous HQ folder was not archived")
		}
	})
	t.Run("keep last HQ and offer restore", func(t *testing.T) {
		f := newHQTestFixture(t)
		m := f.m
		m.Update(tea.WindowSizeMsg{Width: 70, Height: 24})
		m.Update(tea.KeyMsg{Type: tea.KeyLeft})
		m.Update(key('-'))
		if m.activeTaskID != f.rootID || !m.hqFoldersFocused || len(m.hqFolderItems(f.rootID)) != 0 {
			t.Fatal("archiving the last HQ folder should stay in HQ with an empty rail")
		}
		if view := stripANSI(m.View()); !strings.Contains(view, "a then H to restore") {
			t.Fatalf("missing restore guidance in last-folder view:\n%s", view)
		}
		m.Update(key('a'))
		if m.hqFoldersSelectionCwd != f.cwd {
			t.Fatalf("showing archived folders should select the current HQ, got %q", m.hqFoldersSelectionCwd)
		}
		m.Update(key('H'))
		if _, ok := f.mgr.ArchivedFolders()[f.cwd]; ok || m.activeTaskID != f.rootID {
			t.Fatal("H should restore the current HQ without switching")
		}
		m.Update(key('-'))
		if folders := m.hqFolderItems(f.rootID); len(folders) != 1 || !folders[0].archived || m.activeTaskID != f.rootID {
			t.Fatalf("archiving while archived rows are shown should keep the active HQ and its row, got %+v", folders)
		}
	})
}

func TestHQFolderCreateAndOpen(t *testing.T) {
	for _, tc := range []struct {
		name  string
		key   tea.KeyMsg
		width int
	}{
		{"+", key('+'), 140},
		{"ctrl+n", tea.KeyMsg{Type: tea.KeyCtrlN}, 76},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHQTestFixture(t)
			m := f.m
			scope := filepath.Dir(f.cwd)
			m.SetScopeDir(scope)
			m.Update(tea.WindowSizeMsg{Width: tc.width, Height: 28})
			m.Update(tea.KeyMsg{Type: tea.KeyLeft})
			m.Update(tc.key)
			if !m.hqFolderNewMode || !m.hqFoldersFocused || string(m.hqFolderNewBuf) != m.resolveNewFolderCandidate("") {
				t.Fatalf("expected prefilled new-folder prompt, got %q", string(m.hqFolderNewBuf))
			}

			// Edit the prefilled path with ordinary keys and verify Esc discards it.
			m.Update(key('x'))
			m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
			m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("cancelled"), Paste: true})
			m.Update(tea.KeyMsg{Type: tea.KeyEsc})
			if m.hqFolderNewMode || len(m.hqFolderNewBuf) != 0 || !m.hqFoldersFocused ||
				m.hqFoldersDrawerOpen != (tc.width < hqFoldersSplitMinWidth) || m.activeTaskID != f.rootID {
				t.Fatal("Esc should discard input and return focus to the folder rail or drawer")
			}
			if _, err := os.Stat(filepath.Join(scope, "cancelled")); !os.IsNotExist(err) {
				t.Fatalf("cancelled path should not exist, got %v", err)
			}

			m.Update(tc.key)
			m.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
			relative := filepath.Join("new", "project folder")
			m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(relative), Paste: true})
			m.Update(tea.KeyMsg{Type: tea.KeyEnter})
			dir := filepath.Join(scope, relative)
			if info, err := os.Stat(dir); err != nil || !info.IsDir() {
				t.Fatalf("expected newly created directory %q, got %v", dir, err)
			}
			if m.mode != modeChat || m.activeHQRootID() != m.activeTaskID || m.activeTaskCwd() != dir ||
				m.hqFolderNewMode || m.hqFoldersFocused || m.hqFoldersDrawerOpen {
				t.Fatalf("expected to open HQ at %q and close new-folder prompt, got %q", dir, m.activeTaskCwd())
			}
		})
	}
}

func TestHQFolderCreateChecksScopeAndPath(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	m.SetScopeDir(f.cwd)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 30})
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	m.Update(key('+'))

	outside := filepath.Join(t.TempDir(), "outside-scope")
	file := filepath.Join(f.cwd, "existing-file")
	if err := os.WriteFile(file, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, message string }{
		{"", "Enter a folder path"},
		{outside, "Choose a folder in this window"},
		{file, "Create folder error"},
	} {
		m.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(tc.path), Paste: true})
		m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		if !m.hqFolderNewMode || m.activeTaskID != f.rootID || !m.toastErr || !strings.Contains(m.toast, tc.message) {
			t.Fatalf("%q: expected editable prompt and error %q, got %q", tc.path, tc.message, m.toast)
		}
	}
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Fatalf("out-of-scope path should not exist, got %v", err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "keep" {
		t.Fatalf("existing file should stay intact, got %q, %v", data, err)
	}

	m.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(f.cwd), Paste: true})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.activeTaskID != f.rootID || m.hqFolderNewMode || m.hqFoldersFocused {
		t.Fatal("entering an existing folder should open its existing HQ")
	}
}

func TestHQFolderActionsFitRailAndDrawer(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	archived := filepath.Join(t.TempDir(), "old-project")
	f.mgr.ToggleFolderArchive(archived)
	for _, sz := range [][2]int{{60, 20}, {100, 26}, {124, 28}, {160, 32}} {
		t.Run(fmt.Sprintf("%dx%d", sz[0], sz[1]), func(t *testing.T) {
			m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			m.Update(tea.KeyMsg{Type: tea.KeyLeft})
			m.Update(key('a'))
			frame := m.View()
			assertLayoutFits(t, "folder actions", frame, sz[0], sz[1])
			for _, want := range []string{"pin", "new", "arch", "⊘ old-project"} {
				if !strings.Contains(stripANSI(frame), want) {
					t.Errorf("missing %q in folder view:\n%s", want, stripANSI(frame))
				}
			}

			m.Update(key('+'))
			m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(strings.Repeat("長", 45) + "leaf"), Paste: true})
			frame = m.View()
			assertLayoutFits(t, "new HQ folder prompt", frame, sz[0], sz[1])
			for _, want := range []string{"+ …", "leaf_", "Esc cancel"} {
				if !strings.Contains(stripANSI(frame), want) {
					t.Errorf("missing %q in new folder view:\n%s", want, stripANSI(frame))
				}
			}
			for _, hit := range m.hqFoldersRows {
				row := strings.Split(stripANSI(frame), "\n")[hit.yStart]
				if strings.Contains(row, "leaf_") {
					t.Fatalf("folder hit overlaps the prompt row: %+v", hit)
				}
			}
			m.Update(tea.KeyMsg{Type: tea.KeyEsc})
			m.Update(key('a'))
			m.Update(tea.KeyMsg{Type: tea.KeyEsc})
		})
	}
	for _, shortcut := range []string{"*", "P", "right-click", "+", "Ctrl+N", "-", "H", "a"} {
		if !keymapHas(chatKeymap(), shortcut) {
			t.Errorf("HQ keymap is missing %q", shortcut)
		}
	}
}

func addHQTestTopic(t *testing.T, m *Model, project, slug, title string, status core.HQTopicStatus, agents ...string) core.HQTopic {
	t.Helper()
	topic, err := m.mgr.UpsertHQTopic(core.HQTopicPatch{
		ProjectRoot: project, Slug: slug, Title: &title, Status: &status, LinkTaskIDs: agents,
	})
	if err != nil {
		t.Fatal(err)
	}
	return topic
}

func TestHQTopicQuickStatus(t *testing.T) {
	blocked := &hqSessionItem{snap: manager.TaskSnapshot{Task: core.Task{State: core.StateError}}, summary: "Agent error"}
	working := &hqSessionItem{working: true, summary: "Running tests"}
	unread := &hqSessionItem{unread: true, summary: "Reported result"}
	tests := []struct {
		name    string
		topic   core.HQTopic
		agents  []*hqSessionItem
		state   hqTopicState
		summary string
	}{
		{"blocker before summary", core.HQTopic{Status: core.HQTopicBlocked, Summary: "Old update", OpenQuestions: []string{"Who can approve?"}}, []*hqSessionItem{working}, "blocked", "Who can approve?"},
		{"agent blocker before working", core.HQTopic{Status: core.HQTopicActive}, []*hqSessionItem{working, unread, blocked}, "blocked", "Agent error"},
		{"working with summary", core.HQTopic{Status: core.HQTopicParked, Summary: "Halfway through"}, []*hqSessionItem{unread, working}, "working", "Halfway through"},
		{"working activity", core.HQTopic{Status: core.HQTopicActive}, []*hqSessionItem{working}, "working", "Running tests"},
		{"unread with next step", core.HQTopic{Status: core.HQTopicDone, NextStep: "Review result"}, []*hqSessionItem{unread}, "unread", "Next: Review result"},
		{"parked with decision", core.HQTopic{Status: core.HQTopicParked, Decisions: []string{"Old", "Use staging"}}, nil, "parked", "Use staging"},
		{"done with ref", core.HQTopic{Status: core.HQTopicDone, Refs: []string{"main"}}, nil, "done", "main"},
		{"no metadata", core.HQTopic{Status: core.HQTopicActive}, nil, "active", "Active · no summary yet"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			it := buildHQTopicItem(tc.topic, tc.agents)
			if it.state != tc.state || it.summary != tc.summary {
				t.Fatalf("got %s, %q, want %s, %q", it.state, it.summary, tc.state, tc.summary)
			}
		})
	}
}

func TestHQTopicsPaneLayoutAndInspect(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	release := addHQTestTopic(t, m, f.cwd, "release", "Release rollout", core.HQTopicBlocked, f.blockedID, f.runningID)
	plan := addHQTestTopic(t, m, f.cwd, "plan", "Planning", core.HQTopicParked)
	addHQTestTopic(t, m, f.cwd, "shipped", "Shipped release", core.HQTopicDone)
	addHQTestTopic(t, m, f.cwd, "verified", "Verified docs", core.HQTopicDone, f.idleID)
	summary, next, planNext := "Canary is ready", "Run canary", "Read agreed scope"
	for _, patch := range []core.HQTopicPatch{
		{ProjectRoot: f.cwd, Slug: release.Slug, Summary: &summary, NextStep: &next, AddQuestions: []string{"Who can approve?"}, AddDecisions: []string{"Keep old config", "Use staging", "Limit to 5%"}, AddRefs: []string{"branch: release"}},
		{ProjectRoot: f.cwd, Slug: plan.Slug, NextStep: &planNext},
	} {
		if _, err := m.mgr.UpsertHQTopic(patch); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.mgr.AddHQEntry(core.HQTopicEntry{ProjectRoot: f.cwd, TopicSlug: release.Slug, Kind: "note", Summary: "Release checklist"}); err != nil {
		t.Fatal(err)
	}

	for _, sz := range [][2]int{{140, 40}, {100, 32}, {76, 24}} {
		t.Run(fmt.Sprintf("%dx%d", sz[0], sz[1]), func(t *testing.T) {
			m.hqSideFocused, m.hqDrawerOpen = false, false
			m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			if !m.hqSplitActive() {
				m.Update(tea.KeyMsg{Type: tea.KeyRight})
			}
			view := m.View()
			assertLayoutFits(t, "HQ topic pane", view, sz[0], sz[1])
			plain := stripANSI(view)
			for _, want := range []string{"Release rollout", "├ [1]", "└ [2]", "▲1", "test-runner", "deploy-release"} {
				if !strings.Contains(plain, want) {
					t.Fatalf("missing %q:\n%s", want, plain)
				}
			}
			if !m.hqSideFocused {
				m.Update(tea.KeyMsg{Type: tea.KeyRight})
			}
			pressKey(m, "G")
			view = m.View()
			assertLayoutFits(t, "HQ history footer", view, sz[0], sz[1])
			if !strings.Contains(stripANSI(view), "✓ 1 done topic · / history") || m.hqSelectionKey != "history" {
				t.Fatalf("history footer inaccessible:\n%s", stripANSI(view))
			}
		})
	}
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	pressKey(m, "g")
	pressKey(m, "down")
	plain := stripANSI(m.View())
	for _, want := range []string{"Who can approve?", "Next: Read agreed scope", "AGENTS (1)", "db-migrate", "Verified docs", "Canary is ready", "Next: Run canary", "Use staging", "Limit to 5%", "branch: release", "1 entry · s status · / history"} {
		if !strings.Contains(plain, want) {
			t.Errorf("missing %q in topic pane or inspect card:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "Shipped release") || strings.Contains(plain, "Keep old config") {
		t.Fatal("expected done topic in footer and two most recent decisions in inspect")
	}
	nodes := m.hqSideNodes(f.rootID)
	if len(nodes) < 4 || nodes[0].kind != hqNodeHQ || nodes[1].key != "topic:release" || nodes[2].topic != nodes[1].topic || nodes[3].topic != nodes[1].topic {
		t.Fatalf("nested nodes must follow their topic: %+v", nodes)
	}
}

func TestHQTopicNavigationAndMouse(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	addHQTestTopic(t, m, f.cwd, "release", "Release", core.HQTopicBlocked, f.blockedID, f.runningID)
	addHQTestTopic(t, m, f.cwd, "empty", "Empty topic", core.HQTopicParked)
	addHQTestTopic(t, m, f.cwd, "shipped", "Shipped", core.HQTopicDone)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	pressKey(m, "b")
	if m.hqSelectionKey != "topic:release" {
		t.Fatalf("b selected %q", m.hqSelectionKey)
	}
	for _, status := range []core.HQTopicStatus{core.HQTopicActive, core.HQTopicParked, core.HQTopicDone, core.HQTopicActive} {
		pressKey(m, "s")
		_ = m.View()
		topic, _, ok := m.mgr.GetHQTopic(f.cwd, "release")
		if !ok || topic.Status != status || m.hqSelectionKey != "topic:release" || !strings.Contains(m.toast, string(status)) {
			t.Fatalf("status cycle to %s failed: %+v, %q, %q", status, topic, m.hqSelectionKey, m.toast)
		}
	}
	pressKey(m, "b")
	if m.hqSelectionKey != "agent:"+f.blockedID {
		t.Fatalf("b expected blocked agent, selected %q", m.hqSelectionKey)
	}
	pressKey(m, "g")
	pressKey(m, "j")
	pressKey(m, "/")
	if m.mode != modeHQHistory || string(m.hqSearch.query) != "release" {
		t.Fatal("/ did not search the selected topic")
	}
	pressKey(m, "esc")
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	agents := m.hqSideNodes(f.rootID)
	for _, node := range agents {
		if node.kind == hqNodeAgent && node.session.snap.Task.ID == f.runningID {
			pressKey(m, fmt.Sprint(node.number))
			break
		}
	}
	if m.activeTaskID != f.runningID {
		t.Fatal("number did not open the nested agent")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	pressKey(m, "0")
	if m.activeTaskID != f.rootID {
		t.Fatal("0 did not open HQ")
	}

	click := func(key string, secondLine bool) {
		t.Helper()
		_ = m.View()
		for _, hit := range m.hqSideRows {
			if hit.key == key {
				y := hit.yStart
				if secondLine {
					y = hit.yEnd
				}
				m.Update(tea.MouseMsg{X: m.hqSideX + 2, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
				return
			}
		}
		t.Fatalf("no hitbox for %s", key)
	}
	click("topic:release", true)
	if !m.hqSideFocused || m.hqSelectionKey != "topic:release" || m.activeTaskID != f.rootID {
		t.Fatal("first click did not focus the topic")
	}
	click("topic:release", false)
	if m.activeTaskID != f.blockedID {
		t.Fatal("second click did not open the most urgent linked agent")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	pressKey(m, "c")
	if m.activeTaskID != f.rootID {
		t.Fatal("c did not open HQ")
	}
	click("topic:empty", false)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeHQHistory || string(m.hqSearch.query) != "empty" {
		t.Fatal("Enter on a topic without an agent did not open its history")
	}
	pressKey(m, "esc")
	click("history", false)
	if m.mode != modeHQHistory || len(m.hqSearch.query) != 0 {
		t.Fatal("clicking the footer did not open history")
	}
}

func TestHQDoneTopicWithSeparatelyLinkedSession(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	addHQTestTopic(t, m, f.cwd, "review", "Reviewed", core.HQTopicDone, f.regularID)
	nodes := m.hqSideNodes(f.rootID)
	if len(nodes) < 3 || nodes[1].key != "topic:review" || nodes[2].key != "agent:"+f.regularID {
		t.Fatalf("done topic with a live linked session should stay inline: %+v", nodes)
	}
	m.openHQSideNode(f.rootID, nodes[1])
	if m.activeTaskID != f.regularID || m.activeHQRootID() != f.rootID || m.hqRootID(f.regularID) != "" {
		t.Fatal("opening a linked session should keep the HQ view")
	}
	pressKey(m, "esc")
	if m.activeTaskID != f.rootID {
		t.Fatal("Esc from a linked session should return to HQ")
	}
}

func TestHQRightPaneHoverPeekAndCompactDensity(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	now := time.Date(2026, 12, 25, 11, 30, 0, 0, time.UTC)

	// Seed a rich topic linked to the idle docs agent so hover peek can exercise both topic and agent cards.
	title := "PWA Split"
	summary := "Separate Catalog and HQ modes cleanly across desktop and phone viewports with zero overflow."
	next := "Verify mobile 320px header toggle and reload service worker cache"
	if _, err := f.mgr.UpsertHQTopic(core.HQTopicPatch{
		ProjectRoot:  f.cwd,
		Slug:         "pwa-split",
		Title:        &title,
		Summary:      &summary,
		NextStep:     &next,
		AddDecisions: []string{"Single HQ | Catalog segmented pill"},
		AddRefs:      []string{"internal/remote/web/index.html"},
		LinkTaskIDs:  []string{f.idleID},
	}); err != nil {
		t.Fatalf("UpsertHQTopic: %v", err)
	}

	// Verify compact age formatting frees space compared to verbose "minutes ago" strings.
	if got := hqCompactAge(now.Add(-54*time.Minute), now); got != "54m" {
		t.Fatalf("hqCompactAge(54m) = %q, want 54m", got)
	}
	if got := hqCompactAge(now.Add(-2*time.Hour), now); got != "2h" {
		t.Fatalf("hqCompactAge(2h) = %q, want 2h", got)
	}

	for _, sz := range [][2]int{{100, 32}, {140, 36}, {180, 42}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		baseView := m.View()
		assertLayoutFits(t, fmt.Sprintf("hq-base-%dx%d", sz[0], sz[1]), baseView, sz[0], sz[1])
		beforeRows := append([]hqHitRow(nil), m.hqSideRows...)
		if len(beforeRows) == 0 {
			t.Fatalf("%dx%d: expected right-pane hitboxes", sz[0], sz[1])
		}

		// Hover over the topic row in the right pane.
		var topicHit, agentHit hqHitRow
		for _, hr := range beforeRows {
			if hr.key == "topic:pwa-split" {
				topicHit = hr
			}
			if hr.key == "agent:"+f.idleID {
				agentHit = hr
			}
		}
		if topicHit.key == "" || agentHit.key == "" {
			t.Fatalf("%dx%d: expected topic and agent hitboxes, got %+v", sz[0], sz[1], beforeRows)
		}

		m.Update(tea.MouseMsg{X: m.hqSideX + 2, Y: topicHit.yStart, Action: tea.MouseActionMotion})
		if m.hqHoverKey != "topic:pwa-split" {
			t.Fatalf("%dx%d: expected hqHoverKey topic:pwa-split, got %q", sz[0], sz[1], m.hqHoverKey)
		}
		topicHoverView := m.View()
		assertLayoutFits(t, fmt.Sprintf("hq-topic-hover-%dx%d", sz[0], sz[1]), topicHoverView, sz[0], sz[1])
		plainTopic := stripANSI(topicHoverView)
		for _, want := range []string{"pwa-split", "Single HQ | Catalog segmented pill", "internal/remote/web/index.html"} {
			if !strings.Contains(plainTopic, want) {
				t.Errorf("%dx%d: topic hover peek card missing %q:\n%s", sz[0], sz[1], want, plainTopic)
			}
		}
		// Hovering must not shift any rows under the user's pointer.
		if len(m.hqSideRows) != len(beforeRows) {
			t.Fatalf("%dx%d: hover changed right-pane row count %d -> %d", sz[0], sz[1], len(beforeRows), len(m.hqSideRows))
		}
		for i := range beforeRows {
			if m.hqSideRows[i] != beforeRows[i] {
				t.Fatalf("%dx%d: hover shifted row %d from %+v to %+v", sz[0], sz[1], i, beforeRows[i], m.hqSideRows[i])
			}
		}

		// Hover over the agent row and check the floating agent peek card.
		m.Update(tea.MouseMsg{X: m.hqSideX + 2, Y: agentHit.yStart, Action: tea.MouseActionMotion})
		if m.hqHoverKey != "agent:"+f.idleID {
			t.Fatalf("%dx%d: expected hqHoverKey agent:%s, got %q", sz[0], sz[1], f.idleID, m.hqHoverKey)
		}
		agentHoverView := m.View()
		assertLayoutFits(t, fmt.Sprintf("hq-agent-hover-%dx%d", sz[0], sz[1]), agentHoverView, sz[0], sz[1])
		plainAgent := stripANSI(agentHoverView)
		for _, want := range []string{"◈ AGENT", "Click to open", "docs-polish"} {
			if !strings.Contains(plainAgent, want) {
				t.Errorf("%dx%d: agent hover peek card missing %q:\n%s", sz[0], sz[1], want, plainAgent)
			}
		}

		// Moving mouse back into the center chat clears the hover card cleanly.
		m.Update(tea.MouseMsg{X: max(0, m.hqSideX-5), Y: 5, Action: tea.MouseActionMotion})
		if m.hqHoverKey != "" {
			t.Fatalf("%dx%d: expected hover cleared outside right pane, got %q", sz[0], sz[1], m.hqHoverKey)
		}
	}
}
