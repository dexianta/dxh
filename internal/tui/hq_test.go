package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

type hqFixture struct {
	st        *store.Store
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
	root, err := mgr.CreateTask("project-chat", core.HarnessClaude, cwd)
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
		st:        st,
		mgr:       mgr,
		cwd:       cwd,
		rootID:    root.ID,
		blockedID: blocked.ID,
		runningID: running.ID,
		errorID:   errored.ID,
		idleID:    idle.ID,
		regularID: regular.ID,
	}
	m := newTestModel(mgr)
	m.mode = modeChat
	m.pixelArtOff = true
	m.setActiveTask(root.ID)
	f.m = m
	return f
}

func TestHQWideFloatingBoxAndLiveWorkerStates(t *testing.T) {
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

	for _, sz := range [][2]int{{110, 26}, {140, 36}, {180, 42}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		view := m.View()
		assertLayoutFits(t, fmt.Sprintf("hq-wide-%dx%d", sz[0], sz[1]), view, sz[0], sz[1])

		plain := stripANSI(view)
		for _, want := range []string{
			"◈ ",
			"Notes (0)",
			"SUB-AGENTS (4)",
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
		// HQ workers must not be duplicated into the bottom subagent dock while in the floating box.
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
	if !strings.Contains(workerView, "Esc main · → focus") {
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
	_ = m.View()
	if !m.hqSideFocused || m.hqSideCursor != 1 {
		t.Fatalf("→ on empty composer should focus the first sub-agent, got focused=%v cursor=%d", m.hqSideFocused, m.hqSideCursor)
	}

	// Move down to the newest agent and verify the floating detail card renders.
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.hqSideCursor != 2 {
		t.Fatalf("↓ in HQ side list should move to the next sub-agent, got %d", m.hqSideCursor)
	}
	focusedView := stripANSI(m.View())
	assertLayoutFits(t, "hq-side-focused", m.View(), 130, 34)
	if !strings.Contains(focusedView, "╭─ ◈ SUB-AGENT") {
		t.Fatalf("focused HQ side list should render a floating detail card:\n%s", focusedView)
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

	// ← (empty composer) and typed "<-" + Enter from a sub-agent return to Main; Ctrl+P jumps straight to Catalog.
	m.jumpToThreadTask(f.runningID)
	m.scrollFromBottom = 3
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if m.mode != modeChat || m.activeTaskID != f.rootID {
		t.Fatalf("Left from an agent should return to Main, got mode=%v active=%s", m.mode, m.activeTaskID)
	}
	m.jumpToThreadTask(f.runningID)
	pressKey(m, "<")
	pressKey(m, "-")
	if m.activeTaskID != f.runningID {
		t.Fatal("typing <- should wait for Enter")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeChat || m.activeTaskID != f.rootID {
		t.Fatalf("<- Enter from an agent should return to Main, got mode=%v active=%s", m.mode, m.activeTaskID)
	}
	m.jumpToThreadTask(f.runningID)
	m.scrollFromBottom = 3
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.mode != modeCatalog {
		t.Fatalf("Ctrl+P from an agent should open Catalog, got mode=%v", m.mode)
	}
	for _, key := range []tea.KeyType{tea.KeyLeft, tea.KeyEsc} {
		m.jumpToThreadTask(f.rootID)
		m.scrollFromBottom = 3
		m.Update(tea.KeyMsg{Type: key})
		if m.mode != modeCatalog {
			t.Fatalf("%v from HQ should open Catalog", key)
		}
	}
}

func TestHQMouseInteraction(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	m.Update(tea.WindowSizeMsg{Width: 130, Height: 34})
	_ = m.View()

	// Find the hitbox for the running worker and click it.
	var runHit *hqHitRow
	for i := range m.hqSideRows {
		h := &m.hqSideRows[i]
		if h.key == "agent:"+f.runningID {
			runHit = h
		}
	}
	if runHit == nil {
		t.Fatalf("expected a hitbox for the running sub-agent, got %+v", m.hqSideRows)
	}

	clickX := m.hqSideX + 2
	m.Update(tea.MouseMsg{X: clickX, Y: runHit.yStart, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.activeTaskID != f.runningID {
		t.Fatalf("clicking worker row should open %s, got %s", f.runningID, m.activeTaskID)
	}

	// The Main link should be the first body row once the sub-agent is open.
	view := stripANSI(m.View())
	if !strings.Contains(view, "◈ Main · Esc return") {
		t.Fatalf("missing Main link:\n%s", view)
	}
	m.Update(tea.MouseMsg{X: clickX, Y: m.hqSideTopY + 1, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.activeTaskID != f.rootID {
		t.Fatalf("clicking HQ row should return to %s, got %s", f.rootID, m.activeTaskID)
	}
	m.jumpToThreadTask(f.runningID)
	m.focusHQSide()
	pressKey(m, "g")
	view = stripANSI(m.View())
	if !strings.Contains(view, "╭─ ◈ MAIN ·") {
		t.Fatalf("focused Main link should open a detail card:\n%s", view)
	}
	pressKey(m, "esc")
	if m.hqSideFocused || m.activeTaskID != f.runningID {
		t.Fatalf("first Esc from focused box should blur back to composer in the same session, got focused=%v active=%s", m.hqSideFocused, m.activeTaskID)
	}
	pressKey(m, "esc")
	if m.activeTaskID != f.rootID || m.hqSideFocused {
		t.Fatal("second Esc with nothing open should return to Main")
	}
}

func TestHQCollapsedBadgeAndFloatingBox(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	for _, sz := range [][2]int{{60, 20}, {76, 24}, {100, 32}, {109, 32}} {
		m.blurHQSide()
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		view := m.View()
		assertLayoutFits(t, "Collapsed sub-agents badge", view, sz[0], sz[1])
		divider := strings.Split(stripANSI(view), "\n")[1]
		for _, want := range []string{"◈ 4 sub-agents", "⣠⣄ 2", "· →"} {
			if !strings.Contains(divider, want) {
				t.Fatalf("%v: badge missing %q in %s", sz, want, divider)
			}
		}
		if m.hqBadgeY != 1 || !m.onHQBadge(m.hqBadgeX, 1) || m.hqSideEndY >= m.hqSideTopY || len(m.hqSideRows) != 0 {
			t.Fatalf("%v: collapsed badge should be the only panel hitbox", sz)
		}

		m.Update(tea.KeyMsg{Type: tea.KeyRight})
		view = m.View()
		assertLayoutFits(t, "Expanded sub-agents box", view, sz[0], sz[1])
		if !m.hqSideFocused || m.hqBadgeY != -1 || !m.inHQSideRect(m.hqSideX, 2) {
			t.Fatalf("%v: Right should open and focus the box", sz)
		}
		want := "◈ Agents" // three tabs leave no room for the long name here
		header := strings.Split(view, "\n")[m.hqTabY]
		if label := stripANSI(ansi.Cut(header, m.hqTabStart[hqTabTopics], m.hqTabEnd[hqTabTopics]+1)); label != want {
			t.Fatalf("%v: tab hitbox covers %q, want %q", sz, label, want)
		}
		pressKey(m, "left")
		pressKey(m, "tab")
		if !m.hqNotesFocused() {
			t.Fatalf("%v: Tab from the composer should open Notes", sz)
		}
		pressKey(m, "tab") // Cron
		pressKey(m, "tab")
		pressKey(m, "left")
		_ = m.View()
		click(m, m.hqBadgeX+1, 1)
		if !m.hqSideFocused {
			t.Fatalf("%v: clicking the badge should open and focus the box", sz)
		}
	}
}

func TestCatalogChatHasNoHQBadgeOrShortcut(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	// An existing HQ marker from a previous version should not change Catalog.
	if err := m.mgr.SaveSetting(core.HQRootPrefix+f.rootID, "1"); err != nil {
		t.Fatal(err)
	}
	m.mode, m.catalogHostChosen = modeCatalog, true
	m.catalogFolder = f.cwd
	_, _, flat := m.buildCatalog()
	found := false
	for i, entry := range flat {
		if entry.TaskID == f.rootID {
			m.catalogCursor, found = i, true
		}
	}
	if !found {
		t.Fatal("thread missing from its project folder")
	}
	for _, sz := range [][2]int{{60, 20}, {80, 24}, {120, 30}, {160, 40}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		view := m.View()
		assertLayoutFits(t, "Thread in Catalog", view, sz[0], sz[1])
		if strings.Contains(stripANSI(view), "◈") {
			t.Fatalf("unexpected HQ badge:\n%s", stripANSI(view))
		}
	}
	pressKey(m, "Q")
	if m.mode != modeCatalog {
		t.Fatal("Q should no longer switch from Catalog to Chat")
	}
	pressKey(m, "enter")
	if m.mode != modeChat || m.activeTaskID != f.rootID {
		t.Fatal("Enter should open the selected thread")
	}
	m.View()
	click(m, m.chatBackLinkX, 0)
	if m.mode != modeCatalog {
		t.Fatal("clicking the chat header link should return to Catalog")
	}
}

func TestHQSelectionVisibleInShortBox(t *testing.T) {
	m := &Model{hqSideFocused: true}
	nodes := make([]hqSideNode, 25)
	for i := range nodes {
		it := &hqSessionItem{}
		it.snap.Task.ID = fmt.Sprintf("task-%02d", i)
		it.title = it.snap.Task.ID
		nodes[i] = hqSideNode{kind: hqNodeAgent, session: it, key: hqSessionKey("task-00", it.snap.Task.ID)}
	}
	nodes[0].kind = hqNodeMain
	nodes = append(nodes, hqSideNode{kind: hqNodeHistory, key: "history"})
	for budget := 1; budget <= 26; budget++ {
		for _, node := range nodes[1:] {
			m.hqSelectionKey = node.key
			m.syncHQCursor(nodes)
			lines, hits := m.renderHQListBody(nodes, 40, budget, 0, "*")
			visible := map[string]bool{}
			for _, hit := range hits {
				if hit.yEnd >= len(lines) {
					t.Fatalf("budget %d, hit outside box: %+v", budget, hit)
				}
				visible[hit.key] = true
			}
			if !visible[node.key] || visible[nodes[0].key] || len(lines) > budget {
				t.Fatalf("budget %d, selected %s, rendered %d rows: %+v", budget, node.key, len(lines), hits)
			}
		}
	}
}

func TestHQFullWidthFloatingBoxLayout(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	for _, sz := range [][2]int{{76, 24}, {100, 32}, {140, 36}, {180, 42}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		m.focusHQSide()
		for _, tab := range []hqSideTab{hqTabTopics, hqTabNotes, hqTabCron} {
			m.selectHQTab(tab)
			view := m.View()
			assertLayoutFits(t, "Floating box with full-width chat", view, sz[0], sz[1])
			lines := strings.Split(view, "\n")
			if len(lines) != sz[1] || m.chatPaneWidth() != sz[0] ||
				strings.Contains(view, "FOLDERS") || !strings.HasPrefix(stripANSI(lines[0]), " ❯ DXH") {
				t.Fatalf("%v: expected full-width chat from the left edge:\n%s", sz, stripANSI(view))
			}
			boxW := min(46, max(33, sz[0]/3+1))
			if m.hqSideTopY != 2 || m.hqTabY != 2 || m.hqSideX != sz[0]-boxW-1 ||
				m.hqSideEndX != sz[0]-2 || m.hqSideEndY >= m.chatComposerTopY ||
				m.hqSideEndY > m.chatProseEndY || m.hqSideEndY-m.hqSideTopY+1 > 20 {
				t.Fatalf("%v: unexpected floating box bounds x=%d..%d y=%d..%d", sz, m.hqSideX, m.hqSideEndX, m.hqSideTopY, m.hqSideEndY)
			}
			if tab != hqTabTopics && m.hqSideEndY != 4 {
				t.Fatalf("%v: an empty Notes or Cron box should have one body row", sz)
			}
			for y, corners := range map[int]string{m.hqSideTopY: "╭╮", m.hqSideEndY: "╰╯"} {
				border := stripANSI(ansi.Cut(lines[y], m.hqSideX, m.hqSideEndX+1))
				if !strings.HasPrefix(border, string([]rune(corners)[0])+"─") || !strings.HasSuffix(border, string([]rune(corners)[1])) {
					t.Fatalf("%v: rounded border must match the hitbox: %q", sz, border)
				}
			}
			underBox := m.hqSideEndY + 1
			if m.inHQSideRect(m.hqSideX+1, underBox) ||
				strings.Contains(stripANSI(ansi.Cut(lines[underBox], m.hqSideX, m.hqSideEndX+1)), "│") {
				t.Fatalf("%v: chat below box should have no panel border or hitbox", sz)
			}
		}
	}
}

func TestHQPixelSceneExtendsBelowFloatingBox(t *testing.T) {
	f := newHQTestFixture(t)
	useSpinner(t, "pulse") // so that the only braille on screen is the scene's
	m := f.m
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 42})
	m.tipsOff = false
	_ = m.View()
	if m.tipTopY != m.hqSideEndY+2 || m.tipX != m.hqSideX || m.tipEndY >= m.chatComposerTopY {
		t.Fatal("tip should float below the unfocused box, above the composer")
	}
	m.tipsOff = true
	snap, _ := m.mgr.Snapshot(f.rootID)
	m.executeSlashCommand(snap, "pixel", "blackhole")
	m.pix.Pos, m.pix.Vel = 300, 1.5
	base := strings.Split(m.viewChat(), "\n")
	view := m.View()
	assertLayoutFits(t, "Pixel sky below sub-agents box", view, m.width, m.height)
	lines := strings.Split(view, "\n")
	slice := func(line string) string {
		return stripANSI(ansi.Cut(line, m.hqSideX, m.hqSideEndX+1))
	}
	for y := m.hqSideTopY; y <= m.hqSideEndY; y++ {
		if slice(base[y]) != slice(lines[y]) {
			t.Fatalf("pixel sky changed box row %d: %q", y, slice(lines[y]))
		}
	}
	var sky bool
	for _, line := range lines[m.hqSideEndY+1 : m.chatProseEndY] {
		sky = sky || strings.ContainsFunc(slice(line), isBrailleRune)
	}
	if !sky || m.pixelStripEndX != m.width-warpHUDGapCols-1 || m.pixelStripTopY <= m.hqSideEndY {
		t.Fatalf("expected sky and a right-aligned HUD below the box:\n%s", stripANSI(view))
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
	plan := addHQTestTopic(t, m, f.cwd, "plan", "Planning", core.HQTopicParked, f.rootID)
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
			m.blurHQSide()
			m.hqSelectionKey = hqSessionKey(f.rootID, f.rootID)
			m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			if m.width < hqBoxMinExpandedWidth {
				m.Update(tea.KeyMsg{Type: tea.KeyRight})
			}
			view := m.View()
			assertLayoutFits(t, "HQ topic pane", view, sz[0], sz[1])
			plain := stripANSI(view)
			for _, want := range []string{"TOPICS", "Release rollout", "SUB-AGENTS (4)", "[1]", "[2]", "⣠⣄ 1", "test-runner", "deploy-rele"} {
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
			if !strings.Contains(stripANSI(view), "✓ 2 done · / history") || m.hqSelectionKey != "history" {
				t.Fatalf("history footer inaccessible:\n%s", stripANSI(view))
			}
		})
	}
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	pressKey(m, "g")
	plain := stripANSI(m.View())
	for _, want := range []string{"Who can approve?", "Next: Read agreed scope", "Verified docs", "SUB-AGENTS (4)", "db-migrate", "no topic", "◈ Release rollout", "Canary is ready", "Next: Run canary", "Use staging", "Limit to 5%", "branch: release", "1 entry · / history"} {
		if !strings.Contains(plain, want) {
			t.Errorf("missing %q in topic pane or inspect card:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "Shipped release") || strings.Contains(plain, "Keep old config") {
		t.Fatal("expected done topic in footer and two most recent decisions in inspect")
	}
	// Topics come first, then all sub-agents in their own dedicated section with primary topic attribution.
	nodes := m.hqSideNodes(f.rootID)
	if len(nodes) < 8 || nodes[0].kind != hqNodeMain || nodes[1].key != "topic:release" || nodes[2].key != "topic:plan" || nodes[3].key != "topic:verified" {
		t.Fatalf("topics must come first as a pure topic section: %+v", nodes)
	}
	var sawLinked, sawOrphan bool
	for _, n := range nodes[4 : len(nodes)-1] {
		if n.kind != hqNodeAgent {
			t.Fatalf("expected dedicated sub-agent section after topics, got %+v", n)
		}
		if n.session.snap.Task.ID == f.blockedID && n.topic != nil && n.topic.Slug == "release" {
			sawLinked = true
		}
		if n.session.snap.Task.ID == f.errorID && n.topic == nil {
			sawOrphan = true
		}
	}
	if !sawLinked || !sawOrphan {
		t.Fatalf("expected both topic-linked and orphan sub-agents in SUB-AGENTS section (linked=%v orphan=%v)", sawLinked, sawOrphan)
	}
}

func TestHQTopicNavigationAndMouse(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	addHQTestTopic(t, m, f.cwd, "release", "Release", core.HQTopicBlocked, f.blockedID, f.runningID)
	addHQTestTopic(t, m, f.cwd, "empty", "Empty topic", core.HQTopicParked, f.rootID)
	addHQTestTopic(t, m, f.cwd, "shipped", "Shipped", core.HQTopicDone)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	_ = m.View()
	if m.hqSelectionKey != "topic:release" {
		t.Fatalf("focus selected %q instead of the first topic", m.hqSelectionKey)
	}
	// Topics are informational (agent-managed); s/d must not manually mutate topic status.
	pressKey(m, "s")
	pressKey(m, "d")
	_ = m.View()
	if topic, _, ok := m.mgr.GetHQTopic(f.cwd, "release"); !ok || topic.Status != core.HQTopicBlocked {
		t.Fatalf("topics are informational and should ignore manual status keys: %+v", topic)
	}
	// Legacy parked topic renders as "paused" in the detail card rather than colliding with Parked notes.
	m.hqSelectionKey = "topic:empty"
	if view := stripANSI(m.View()); !strings.Contains(view, "◈ paused") || strings.Contains(view, "◈ parked") {
		t.Fatalf("legacy parked topic should render as paused in detail card:\n%s", view)
	}
	addHQTestTopic(t, m, f.cwd, "release", "Release", core.HQTopicActive, f.blockedID, f.runningID)
	m.hqSelectionKey = "topic:release"
	pressKey(m, "b")
	if m.hqSelectionKey != "agent:"+f.blockedID && m.hqSelectionKey != "agent:"+f.errorID {
		t.Fatalf("b expected a blocked agent, selected %q", m.hqSelectionKey)
	}
	pressKey(m, "g")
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
		m.blurHQSide()
		if m.width < hqBoxMinExpandedWidth {
			m.focusHQSide()
		}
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
		for _, want := range []string{"◈ SUB-AGENT", "Click to open", "docs-polish"} {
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

func TestHQNotesTabActions(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 36})
	note, err := m.mgr.SaveNote(f.rootID, "Read the migration plan before restarting the release")
	if err != nil {
		t.Fatal(err)
	}
	parked, err := m.mgr.QuickPark(f.rootID, "Parked test plan")
	if err != nil {
		t.Fatal(err)
	}
	other, err := m.mgr.CreateTask("Other", core.HarnessCodex, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.mgr.SaveNote(other.ID, "An unrelated note"); err != nil {
		t.Fatal(err)
	}

	frame := func() string {
		t.Helper()
		view := m.View()
		assertLayoutFits(t, "HQ Notes", view, m.width, m.height)
		return stripANSI(view)
	}
	clickTab := func(tab hqSideTab) {
		t.Helper()
		frame()
		m.Update(tea.MouseMsg{X: m.hqTabStart[tab], Y: m.hqTabY, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
		if !m.hqSideFocused || m.hqSideTab != tab {
			t.Fatalf("click did not focus tab %v", tab)
		}
	}
	clickItem := func(id string) {
		t.Helper()
		frame()
		for _, hit := range m.notesFloatRows {
			if hit.parkedID == id {
				m.Update(tea.MouseMsg{X: m.hqSideX + 5, Y: hit.yStart, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
				return
			}
		}
		t.Fatalf("item %s has no hitbox", id)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	pressKey(m, "down")
	hqKey := m.hqSelectionKey
	pressKey(m, "tab")
	if view := frame(); m.hqSideTab != hqTabNotes || !strings.Contains(view, "Notes (2)") || strings.Contains(view, "SUB-AGENTS (4)") || strings.Contains(view, "An unrelated note") {
		t.Fatalf("expected project notes in the right panel:\n%s", view)
	}
	clickItem(note.ID)
	if view := frame(); !strings.Contains(view, "╭─ ✎ Note") || hqTestDetailText(view, m.hqDetailRect) != note.Note {
		t.Fatalf("focused note should have a detail card:\n%s", view)
	}
	clickTab(hqTabTopics)
	if m.hqSelectionKey != hqKey || len(m.notesFloatRows) != 0 {
		t.Fatal("HQ selection or row hitboxes changed when switching tabs")
	}
	clickTab(hqTabNotes)
	noteCursor := m.hqNotesCursor
	if view := frame(); hqTestDetailText(view, m.hqDetailRect) != note.Note {
		t.Fatal("Notes selection did not survive tab switches")
	}

	pressKey(m, "v")
	if m.mode != modeParked || m.parkSubMode != parkSubPreview || !strings.Contains(stripANSI(m.View()), note.Note) {
		t.Fatal("v should open the full note")
	}
	pressKey(m, "esc")
	if m.mode != modeChat || !m.hqNotesFocused() || m.hqNotesCursor != noteCursor {
		t.Fatal("closing the preview should restore the Notes panel")
	}

	pressKey(m, "e")
	if m.mode != modeParked || m.parkSubMode != parkSubNoteEditor || m.parkEditNoteID != note.ID {
		t.Fatal("e should edit the selected note")
	}
	m.parkInput, m.parkInputPos = []rune("Updated migration plan"), 22
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	updated, ok := m.mgr.GetParked(note.ID)
	if !ok || updated.Note != "Updated migration plan" || m.mode != modeChat || !m.hqNotesFocused() {
		t.Fatalf("edited note was not saved and returned to Notes: %+v", updated)
	}
	clickItem(note.ID)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if string(m.inputRunes) != updated.Note || m.hqSideFocused {
		t.Fatal("Enter should insert a note and return focus to the composer")
	}

	m.inputRunes, m.inputPos = nil, 0
	clickItem(parked.ID)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(string(m.inputRunes), "Parked test plan") || m.hqSideFocused {
		t.Fatal("Enter should insert a parked brief into the composer")
	}

	clickItem(note.ID)
	pressKey(m, "d")
	if m.noteDelConfirmID != note.ID || !strings.Contains(frame(), "Delete note?") {
		t.Fatal("d should show inline confirmation for the selected note")
	}
	pressKey(m, "n")
	if _, ok := m.mgr.GetParked(note.ID); !ok || m.noteDelConfirmID != "" {
		t.Fatal("n should cancel deletion")
	}
	pressKey(m, "x")
	_ = frame()
	click(m, m.noteDelYesXStart, m.noteDelYesY)
	if _, ok := m.mgr.GetParked(note.ID); ok || !m.hqNotesFocused() {
		t.Fatal("clicking y in the bottom border should delete the note and preserve Notes focus")
	}

	pressKey(m, "n")
	if m.mode != modeParked || m.parkSubMode != parkSubNoteEditor || m.parkEditNoteID != "" {
		t.Fatal("n should open a new note")
	}
	m.parkInput = []rune("New project note")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeChat || !m.hqNotesFocused() || !strings.Contains(frame(), "New project note") {
		t.Fatal("new note should return to the same panel and appear in the list")
	}
	pressKey(m, "d")
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.mode != modeCatalog || m.noteDelConfirmID != "" {
		t.Fatal("Ctrl+P should open Catalog even during Notes confirmation")
	}
}

func TestHQTabScrollAndHoverState(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	for i := 0; i < 46; i++ {
		if _, err := m.mgr.SaveNote(f.rootID, fmt.Sprintf("Project note %02d", i)); err != nil {
			t.Fatal(err)
		}
		addHQTestTopic(t, m, f.cwd, fmt.Sprintf("topic-%02d", i), fmt.Sprintf("Topic %02d", i), core.HQTopicActive, f.rootID)
	}
	m.hqOtherTopicsExpanded = true // expand overflow topics so the list exercises scrolling
	for _, size := range [][2]int{{76, 24}, {100, 32}, {140, 36}, {180, 42}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m.selectHQTab(hqTabTopics)
		pressKey(m, "G")
		_ = m.View()
		hqKey, hqScroll := m.hqSelectionKey, m.hqSideScroll
		if hqScroll == 0 {
			t.Fatal("expected to scroll the HQ list")
		}
		// Scroll from the first Notes row at each size.
		m.hqNotesCursor, m.hqNotesScroll = 0, 0
		pressKey(m, "tab")
		_ = m.View()
		for i := 0; i < 45; i++ {
			m.Update(tea.MouseMsg{X: m.hqSideX + 2, Y: m.hqSideTopY + 3, Button: tea.MouseButtonWheelDown})
		}
		view := m.View()
		assertLayoutFits(t, "Scrolled HQ Notes", view, size[0], size[1])
		notesCursor, notesScroll := m.hqNotesCursor, m.hqNotesScroll
		if notesCursor != 45 || notesScroll == 0 {
			t.Fatalf("%v: Notes wheel scroll did not move to the last row (%d, %d)", size, notesCursor, notesScroll)
		}
		hit := m.notesFloatRows[0]
		m.Update(tea.MouseMsg{X: m.hqSideX + 4, Y: hit.yStart, Action: tea.MouseActionMotion})
		if m.hqHoverKey != "note:"+hit.parkedID {
			t.Fatal("Notes hover did not pick the row")
		}
		hovered := stripANSI(m.View())
		items := m.hqProjectNotes(f.cwd)
		if !strings.Contains(hovered, "╭─ ✎ Note") || !strings.Contains(hovered, items[hit.idx].Title) || m.notesFloatRows[0] != hit {
			t.Fatal("hovered note should take priority without moving the row")
		}
		pressKey(m, "tab") // Cron
		pressKey(m, "tab")
		_ = m.View()
		if m.hqHoverKey != "" || m.hqSelectionKey != hqKey || m.hqSideScroll != hqScroll {
			t.Fatal("tab switch should clear hover and restore HQ selection and scroll")
		}
		pressKey(m, "tab")
		_ = m.View()
		if m.hqNotesCursor != notesCursor || m.hqNotesScroll != notesScroll {
			t.Fatal("Notes selection and scroll should survive tab switches")
		}
		hit = m.notesFloatRows[0]
		m.Update(tea.MouseMsg{X: m.hqSideX + 4, Y: hit.yStart, Action: tea.MouseActionMotion})
		m.Update(tea.MouseMsg{X: m.hqSideX + 4, Y: hit.yStart, Button: tea.MouseButtonWheelUp})
		if m.hqHoverKey != "" {
			t.Fatal("scroll should clear hover")
		}
		_ = m.View()
		hit = m.notesFloatRows[0]
		m.Update(tea.MouseMsg{X: m.hqSideX + 4, Y: hit.yStart, Action: tea.MouseActionMotion})
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		if m.hqHoverKey != "" {
			t.Fatal("resize should clear hover")
		}
		m.Update(keyMsgFor("ctrl+\\"))
		if m.hqSideFocused || m.showSidebar {
			t.Fatal("Ctrl+backslash should hide the active right panel")
		}
		m.Update(tea.KeyMsg{Type: tea.KeyRight})
		if !m.hqNotesFocused() {
			t.Fatal("Right should reveal and focus the same tab")
		}
		m.Update(tea.KeyMsg{Type: tea.KeyLeft})
		if !m.hqSideFocused || m.hqSideTab != hqTabTopics {
			t.Fatal("Left from Notes should step to Topics & Agents")
		}
		m.Update(tea.KeyMsg{Type: tea.KeyLeft})
		if m.hqSideFocused || m.mode != modeChat {
			t.Fatal("Left from leftmost tab should return focus to the composer")
		}
	}
}

func TestHQDetailWrapAndPanelHeight(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	title := "Unified right panel"
	summary := "The unified right panel shows complete words across line breaks while preserving readable titles and summaries."
	next := "Verify the project settings keep each agent under its owning HQ thread."
	if _, err := m.mgr.UpsertHQTopic(core.HQTopicPatch{ProjectRoot: f.cwd, Slug: "wrap-details", Title: &title, Summary: &summary, NextStep: &next, LinkTaskIDs: []string{f.idleID}}); err != nil {
		t.Fatal(err)
	}
	nodes := m.hqSideNodes(f.rootID)
	topic := nodes[1]
	if topic.key != "topic:wrap-details" {
		t.Fatal("missing test topic")
	}
	for _, width := range []int{24, 34, 56, 74} {
		rows := renderHQInlineDetail(hqNodeDetail(topic, "*"), width, 15)
		assertLayoutFits(t, "Inline detail", strings.Join(rows, "\n"), width, 15)
		text := strings.Join(strings.Fields(stripANSI(strings.Join(rows, " "))), " ")
		if !strings.Contains(text, summary) || !strings.Contains(text, next) {
			t.Fatalf("inline detail should wrap at word boundaries (%d): %s", width, text)
		}
		rows = renderHQInlineDetail(hqNodeDetail(topic, "*"), width, 4)
		if len(rows) != 4 || strings.TrimSpace(stripANSI(rows[3])) != "…" {
			t.Fatalf("short inline detail should end with an ellipsis (%d): %v", width, rows)
		}
	}

	for _, sz := range [][2]int{{76, 24}, {100, 32}, {140, 36}, {180, 42}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		m.blurHQSide()
		m.hqSelectionKey = hqSessionKey(f.rootID, f.rootID)
		if m.width < hqBoxMinExpandedWidth {
			m.focusHQSide()
		}
		_ = m.View()
		before := append([]hqHitRow(nil), m.hqSideRows...)
		if !m.hqSideFocused {
			m.Update(tea.KeyMsg{Type: tea.KeyRight})
		}
		pressKey(m, "g")
		frame := m.View()
		assertLayoutFits(t, "Focused wrapped detail", frame, sz[0], sz[1])
		cardText := func(view string) string {
			t.Helper()
			rect := m.hqDetailRect
			if rect.x1 != m.hqSideX-2 || rect.y0 < m.hqSideTopY || rect.y1 > m.chatProseEndY {
				t.Fatalf("%v: detail card must fit to the left of the box: %+v", sz, rect)
			}
			return hqTestDetailText(view, rect)
		}
		if text := cardText(frame); !strings.Contains(text, summary) || !strings.Contains(text, next) {
			t.Fatalf("%v: keyboard detail should wrap the complete text: %q", sz, text)
		}
		if !slices.Equal(before, m.hqSideRows) {
			t.Fatalf("%v: focusing a visible row should preserve list geometry", sz)
		}
		for _, row := range m.hqSideRows {
			if row.key == "agent:"+f.idleID {
				m.Update(tea.MouseMsg{X: m.hqSideX + 2, Y: row.yStart, Action: tea.MouseActionMotion})
			}
		}
		hovered := m.View()
		if text := cardText(hovered); !strings.Contains(text, "docs-polish") || strings.Contains(text, summary) {
			t.Fatalf("%v: pointer detail should take priority over keyboard focus: %q", sz, text)
		}
		if !slices.Equal(before, m.hqSideRows) {
			t.Fatalf("%v: hover should preserve list geometry", sz)
		}
		m.jumpToThreadTask(f.runningID)
		if m.hqHoverKey != "" {
			t.Fatal("switching tasks should clear hover")
		}
		m.jumpToThreadTask(f.rootID)
	}
	// At 60 columns the detail wraps inside the same box for both keyboard and mouse.
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 24})
	m.focusHQSide()
	pressKey(m, "g")
	view := m.View()
	assertLayoutFits(t, "Inline topic detail", view, m.width, m.height)
	if m.hqDetailRect.x1 >= 0 || !strings.Contains(stripANSI(view), "The unified right panel") {
		t.Fatalf("expected wrapped detail inside the box:\n%s", stripANSI(view))
	}
	for _, hit := range m.hqSideRows {
		if hit.key == "agent:"+f.idleID {
			m.Update(tea.MouseMsg{X: m.hqSideX + 2, Y: hit.yStart, Action: tea.MouseActionMotion})
			break
		}
	}
	view = m.View()
	assertLayoutFits(t, "Inline sub-agent hover", view, m.width, m.height)
	if !strings.Contains(stripANSI(view), "◈ SUB-AGENT ·") {
		t.Fatalf("expected inline hover detail:\n%s", stripANSI(view))
	}
}

func hqTestDetailText(view string, rect warpRect) string {
	if rect.x0 <= 0 {
		return ""
	}
	lines := strings.Split(view, "\n")
	var card []string
	for _, row := range lines[rect.y0+1 : rect.y1] {
		card = append(card, stripANSI(ansi.Cut(row, rect.x0+1, rect.x1)))
	}
	return strings.Join(strings.Fields(strings.Join(card, " ")), " ")
}

func TestFloatingBoxArrowTabNavigation(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 36})
	m.blurHQSide()

	// Composer -> Topics & Agents -> Notes -> Cron (stops at right edge),
	// then <- Notes <- Topics & Agents <- back to Composer.
	pressKey(m, "right")
	if !m.hqSideFocused || m.hqSideTab != hqTabTopics {
		t.Fatalf("first right: focused=%v tab=%v", m.hqSideFocused, m.hqSideTab)
	}
	pressKey(m, "right")
	if !m.hqSideFocused || m.hqSideTab != hqTabNotes {
		t.Fatalf("second right should open Notes: focused=%v tab=%v", m.hqSideFocused, m.hqSideTab)
	}
	pressKey(m, "right")
	if !m.hqSideFocused || m.hqSideTab != hqTabCron {
		t.Fatalf("third right should open Cron: focused=%v tab=%v", m.hqSideFocused, m.hqSideTab)
	}
	pressKey(m, "right")
	if !m.hqSideFocused || m.hqSideTab != hqTabCron {
		t.Fatalf("right at rightmost tab should stay on Cron: focused=%v tab=%v", m.hqSideFocused, m.hqSideTab)
	}
	pressKey(m, "left")
	if !m.hqSideFocused || m.hqSideTab != hqTabNotes {
		t.Fatalf("left from Cron should step to Notes: focused=%v tab=%v", m.hqSideFocused, m.hqSideTab)
	}
	pressKey(m, "left")
	if !m.hqSideFocused || m.hqSideTab != hqTabTopics {
		t.Fatalf("left from Notes should step to Topics & Agents: focused=%v tab=%v", m.hqSideFocused, m.hqSideTab)
	}
	pressKey(m, "left")
	if m.hqSideFocused {
		t.Fatalf("left from leftmost tab should return focus to the composer")
	}
}

func TestChatEscDismissesFloatingBoxAndHoverBeforeLeavingChat(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	addHQTestTopic(t, m, f.cwd, "release", "Release", core.HQTopicActive, f.blockedID, f.runningID, f.idleID, f.errorID)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 36})

	// When every sub-agent belongs to a topic, no empty SUB-AGENTS heading should appear.
	if plain := stripANSI(m.View()); strings.Contains(plain, "SUB-AGENTS (") {
		t.Fatalf("all-nested sub-agents should not show an empty SUB-AGENTS heading:\n%s", plain)
	}

	// Focusing the floating box (on Notes, Cron, or Topics & Agents' HISTORY card) and pressing Esc must blur to the composer without exiting Chat.
	for _, tab := range []hqSideTab{hqTabNotes, hqTabCron, hqTabTopics} {
		m.selectHQTab(tab)
		if tab == hqTabTopics {
			pressKey(m, "G") // select / history row -> opens ◆ HISTORY detail card
		}
		_ = m.View()
		pressKey(m, "esc")
		if m.mode != modeChat || m.hqSideFocused {
			t.Fatalf("tab %v: Esc should blur floating box and stay in Chat, got mode=%v focused=%v", tab, m.mode, m.hqSideFocused)
		}
	}

	// Hovering a row in the floating box opens a detail card while composer stays focused; Esc must dismiss it first.
	_ = m.View()
	var histHit *hqHitRow
	for i := range m.hqSideRows {
		if m.hqSideRows[i].key == "history" {
			histHit = &m.hqSideRows[i]
			break
		}
	}
	if histHit == nil {
		t.Fatalf("expected history hitbox in %+v", m.hqSideRows)
	}
	m.Update(tea.MouseMsg{X: m.hqSideX + 2, Y: histHit.yStart, Action: tea.MouseActionMotion})
	if m.hqHoverKey != "history" || m.hqSideFocused {
		t.Fatalf("expected hover on history without focus, got hover=%q focused=%v", m.hqHoverKey, m.hqSideFocused)
	}
	pressKey(m, "esc")
	if m.mode != modeChat || m.hqHoverKey != "" {
		t.Fatalf("first Esc with hover card open should clear hover and stay in Chat, got mode=%v hover=%q", m.mode, m.hqHoverKey)
	}
	pressKey(m, "esc")
	if m.mode != modeCatalog {
		t.Fatalf("second Esc with nothing open should return to Catalog, got mode=%v", m.mode)
	}
}

func TestOtherTopicsAlwaysRenderAboveSubAgents(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	// Add an open topic linked only to an unrelated task (so it lands in Other topics while SUB-AGENTS has 4 workers).
	addHQTestTopic(t, m, f.cwd, "bird-art", "Pixel Art Drinking Bird", core.HQTopicBlocked, f.regularID)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 36})

	collapsed := stripANSI(m.View())
	idxOther := strings.Index(collapsed, "▸ Other topics (1)")
	idxAgents := strings.Index(collapsed, "SUB-AGENTS (4)")
	if idxOther < 0 || idxAgents < 0 || idxOther > idxAgents {
		t.Fatalf("Other topics must render ABOVE SUB-AGENTS (other=%d agents=%d):\n%s", idxOther, idxAgents, collapsed)
	}

	// Expanding Other topics keeps topics above SUB-AGENTS without inserting a duplicate TOPICS header below Other topics.
	m.hqOtherTopicsExpanded = true
	expanded := stripANSI(m.View())
	idxOtherExp := strings.Index(expanded, "▾ Other topics (1)")
	idxBird := strings.Index(expanded, "Pixel Art Drinking Bird")
	idxAgentsExp := strings.Index(expanded, "SUB-AGENTS (4)")
	if idxOtherExp < 0 || idxBird < 0 || idxAgentsExp < 0 || !(idxOtherExp < idxBird && idxBird < idxAgentsExp) {
		t.Fatalf("expanded Other topics must stay above SUB-AGENTS (other=%d bird=%d agents=%d):\n%s", idxOtherExp, idxBird, idxAgentsExp, expanded)
	}
	if strings.Contains(expanded, "TOPICS\n") {
		t.Fatalf("expanded Other topics should not emit a redundant TOPICS heading underneath it:\n%s", expanded)
	}
}

func TestTopicsShowActiveAndRecentDoneByTimeDesc(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	// Insert 3 done topics + 2 active topics in this thread with deterministic chronological timestamps.
	addHQTestTopic(t, m, f.cwd, "done-oldest", "Oldest Done Topic", core.HQTopicDone, f.rootID)
	time.Sleep(2 * time.Millisecond)
	addHQTestTopic(t, m, f.cwd, "done-second", "Second Recent Done", core.HQTopicDone, f.idleID)
	time.Sleep(2 * time.Millisecond)
	addHQTestTopic(t, m, f.cwd, "done-newest", "Newest Recent Done", core.HQTopicDone, f.rootID)
	time.Sleep(2 * time.Millisecond)
	addHQTestTopic(t, m, f.cwd, "active-older", "Older Active Topic", core.HQTopicActive, f.rootID)
	time.Sleep(2 * time.Millisecond)
	addHQTestTopic(t, m, f.cwd, "active-newest", "Newest Active Topic", core.HQTopicActive, f.blockedID)

	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	plain := stripANSI(m.View())

	// With 2 active topics + sub-agents, active topics come first ordered by time desc,
	// followed by 1 newest recent done topic (staying within the focused 3-topic cap).
	topicsSection := plain
	if idx := strings.Index(plain, "SUB-AGENTS"); idx > 0 {
		topicsSection = plain[:idx]
	}
	idxActNew := strings.Index(topicsSection, "Newest Active Topic")
	idxActOld := strings.Index(topicsSection, "Older Active Topic")
	idxDoneNew := strings.Index(topicsSection, "Newest Recent Done")
	if idxActNew < 0 || idxActOld < 0 || idxDoneNew < 0 {
		t.Fatalf("expected 2 active and 1 newest recent done topic in TOPICS section:\n%s", plain)
	}
	if !(idxActNew < idxActOld && idxActOld < idxDoneNew) {
		t.Fatalf("topics must be ordered active (newest first) then recent done: actNew=%d actOld=%d doneNew=%d\n%s",
			idxActNew, idxActOld, idxDoneNew, plain)
	}
	if strings.Contains(topicsSection, "Oldest Done Topic") || strings.Contains(topicsSection, "Second Recent Done") {
		t.Fatalf("older done topics should stay in / history, not inline in TOPICS:\n%s", plain)
	}
	if !strings.Contains(plain, "✓ 3 done · / history") {
		t.Fatalf("footer should report total done count (3):\n%s", plain)
	}

	// Adding a 3rd active topic fills the 3-topic cap so done topics stay cleanly in / history.
	time.Sleep(2 * time.Millisecond)
	addHQTestTopic(t, m, f.cwd, "active-third", "Third Active Topic", core.HQTopicActive, f.runningID)
	plain3 := stripANSI(m.View())
	topicsSection3 := plain3
	if idx := strings.Index(plain3, "SUB-AGENTS"); idx > 0 {
		topicsSection3 = plain3[:idx]
	}
	if !strings.Contains(topicsSection3, "Third Active Topic") || strings.Contains(topicsSection3, "Newest Recent Done") {
		t.Fatalf("with 3 active topics + sub-agents, done topics should stay in / history:\n%s", plain3)
	}

	// Adding a 4th idle active topic overflows the oldest non-urgent topic cleanly into Other topics (1).
	time.Sleep(2 * time.Millisecond)
	addHQTestTopic(t, m, f.cwd, "active-fourth", "Fourth Active Topic", core.HQTopicActive, f.rootID)
	plain4 := stripANSI(m.View())
	topicsSection4 := plain4
	if idx := strings.Index(plain4, "SUB-AGENTS"); idx > 0 {
		topicsSection4 = plain4[:idx]
	}
	if !strings.Contains(topicsSection4, "Fourth Active Topic") || !strings.Contains(topicsSection4, "▸ Other topics (1)") || strings.Contains(topicsSection4, "Older Active Topic") {
		t.Fatalf("4th idle active topic should overflow oldest idle topic into Other topics:\n%s", plain4)
	}
}

func TestHQMultiTopicSharedAgentsDisplayed(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m

	// Link the same two workers (running + blocked) to two open topics, plus one unique worker on the older topic.
	addHQTestTopic(t, m, f.cwd, "rssb-data", "RSSB Historical Data", core.HQTopicActive, f.runningID, f.blockedID, f.idleID)
	time.Sleep(2 * time.Millisecond)
	addHQTestTopic(t, m, f.cwd, "vsh-slim", "VSH Retirement vs Slim", core.HQTopicActive, f.runningID, f.blockedID)

	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	nodes := m.hqSideNodes(f.rootID)

	var primaryAgent, olderTopic hqSideNode
	for _, n := range nodes {
		if n.kind == hqNodeAgent && n.session.snap.Task.ID == f.runningID {
			primaryAgent = n
		}
		if n.kind == hqNodeTopic && n.topic != nil && n.topic.Slug == "rssb-data" {
			olderTopic = n
		}
	}
	if len(primaryAgent.topics) != 2 {
		t.Fatalf("expected agent in SUB-AGENTS section to track both linked topics, got %d", len(primaryAgent.topics))
	}

	plain := stripANSI(m.View())
	if !strings.Contains(plain, "SUB-AGENTS (4)") || !strings.Contains(plain, "+1") {
		t.Fatalf("expected dedicated SUB-AGENTS (4) section with multi-topic +1 attribution:\n%s", plain)
	}

	// Hover detail for the multi-topic agent lists both topics; topic detail lists all its sub-agents.
	agDetail := hqNodeDetail(primaryAgent, "")
	var agFields []string
	for _, fld := range agDetail.fields {
		agFields = append(agFields, fld.text)
	}
	agJoined := strings.Join(agFields, "\n")
	if !strings.Contains(agJoined, "Topics (2):") || !strings.Contains(agJoined, "RSSB Historical Data") || !strings.Contains(agJoined, "VSH Retirement vs Slim") {
		t.Fatalf("expected agent detail to list both topics, got:\n%s", agJoined)
	}

	tpDetail := hqNodeDetail(olderTopic, "")
	var tpFields []string
	for _, fld := range tpDetail.fields {
		tpFields = append(tpFields, fld.text)
	}
	if !strings.Contains(strings.Join(tpFields, "\n"), "Sub-agents (3):") {
		t.Fatalf("expected topic detail to list linked sub-agents, got:\n%s", strings.Join(tpFields, "\n"))
	}

	// Opening the topic node jumps straight to its most urgent linked sub-agent (blocked > running).
	m.openHQSideNode(f.rootID, olderTopic)
	if m.activeTaskID != f.blockedID {
		t.Fatalf("opening topic node should jump to most urgent linked agent %s, got %s", f.blockedID, m.activeTaskID)
	}
}

func TestStaleIdleOpenTopicsMoveToOtherTopics(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m

	// Seed 2 recent active topics + 2 stale (>24h old) idle topics on root.
	addHQTestTopic(t, m, f.cwd, "stale-old-1", "Stale Two Day Topic", core.HQTopicActive, f.rootID)
	addHQTestTopic(t, m, f.cwd, "stale-old-2", "Stale Three Day Topic", core.HQTopicActive, f.rootID)
	addHQTestTopic(t, m, f.cwd, "recent-live", "Recent Active Topic", core.HQTopicActive, f.rootID)
	// Backdate the two stale topics by >24h directly via the store.
	oldAt := time.Now().Add(-48 * time.Hour)
	for _, slug := range []string{"stale-old-1", "stale-old-2"} {
		tp, _, ok := m.mgr.GetHQTopic(f.cwd, slug)
		if !ok {
			t.Fatalf("missing %s", slug)
		}
		tp.UpdatedAt = oldAt
		if err := f.st.UpsertHQTopic(tp); err != nil {
			t.Fatalf("backdate %s: %v", slug, err)
		}
	}

	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	plain := stripANSI(m.View())
	if !strings.Contains(plain, "Recent Active Topic") {
		t.Fatalf("expected recent active topic inline:\n%s", plain)
	}
	if strings.Contains(plain, "Stale Two Day Topic") || strings.Contains(plain, "Stale Three Day Topic") {
		t.Fatalf("stale >24h idle topics should tuck into Other topics when recent topics exist:\n%s", plain)
	}
	if !strings.Contains(plain, "▸ Other topics (2)") {
		t.Fatalf("expected stale topics counted in Other topics (2):\n%s", plain)
	}

	// Expanding Other topics reveals them on demand.
	m.hqOtherTopicsExpanded = true
	expanded := stripANSI(m.View())
	if !strings.Contains(expanded, "Stale Two Day Topic") || !strings.Contains(expanded, "Stale Three Day Topic") {
		t.Fatalf("expanding Other topics should reveal tucked stale topics:\n%s", expanded)
	}
}

func TestHQAgentOpenTopicBeatsInlineDoneTopic(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m

	// 1 recent open topic (so 1 recent done topic fits inline) + 1 stale overflow open topic
	// that links f.idleID, AND the inline done topic also links f.idleID.
	addHQTestTopic(t, m, f.cwd, "recent-active", "Recent Active", core.HQTopicActive, f.rootID)
	addHQTestTopic(t, m, f.cwd, "overflow-open", "Open Overflow Work", core.HQTopicActive, f.rootID, f.idleID)
	addHQTestTopic(t, m, f.cwd, "recent-done", "Recent Done Work", core.HQTopicDone, f.rootID, f.idleID)

	tp, _, ok := m.mgr.GetHQTopic(f.cwd, "overflow-open")
	if !ok {
		t.Fatal("missing overflow-open")
	}
	tp.UpdatedAt = time.Now().Add(-48 * time.Hour)
	if err := f.st.UpsertHQTopic(tp); err != nil {
		t.Fatalf("backdate overflow-open: %v", err)
	}

	nodes := m.hqSideNodes(f.rootID)
	for _, n := range nodes {
		if n.kind == hqNodeAgent && n.session.snap.Task.ID == f.idleID {
			if n.topic == nil || n.topic.Slug != "overflow-open" {
				got := "<nil>"
				if n.topic != nil {
					got = n.topic.Slug
				}
				t.Fatalf("open topic in Other topics must win over inline done topic; got primary=%s", got)
			}
			return
		}
	}
	t.Fatalf("idle worker %s not found in side nodes", f.idleID)
}

func TestHQShortDockKeepsSectionHeadersAndOrphanDetail(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m

	addHQTestTopic(t, m, f.cwd, "t1", "Auto Reasoning Engine", core.HQTopicActive, f.rootID, f.runningID)
	addHQTestTopic(t, m, f.cwd, "t2", "VSH Exchange Audit", core.HQTopicBlocked, f.rootID, f.blockedID)
	addHQTestTopic(t, m, f.cwd, "t3", "Radar Expand Top", core.HQTopicActive, f.rootID)

	snap, _ := f.mgr.Snapshot(f.rootID)
	panel := m.chatSidePanel(snap)
	nodes := m.hqSideNodesForPanel(panel)

	// Short height (budget=9): both TOPICS and SUB-AGENTS headers must remain visible.
	shortBox := stripANSI(strings.Join(m.renderHQFloatingBox(nodes, nil, panel, 38, 9, 40, 0, "⠋"), "\n"))
	if !strings.Contains(shortBox, "TOPICS") || !strings.Contains(shortBox, "SUB-AGENTS (4)") {
		t.Fatalf("short dock dropped section headers:\n%s", shortBox)
	}

	// Taller box: check orphan sub-agent with long activity does not clip into 1 line when 2 lines fit.
	tallBox := stripANSI(strings.Join(m.renderHQFloatingBox(nodes, nil, panel, 44, 28, 40, 0, "⠋"), "\n"))
	if !strings.Contains(tallBox, "no topic") {
		t.Fatalf("expected orphan sub-agent attribution in tall dock:\n%s", tallBox)
	}
}
