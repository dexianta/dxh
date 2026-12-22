package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestDockInspectDownArrowExpandsBgTaskDetailsAndLogs(t *testing.T) {
	// 1. Write a live background task log file (including ANSI escapes + \r progress overwrites).
	tmp := t.TempDir()
	logPath := filepath.Join(tmp, "task-42.log")
	logContent := strings.Join([]string{
		"Loading dataset...",
		"epoch 1/5 \r\x1b[32mepoch 1/5 loss=0.42\x1b[0m",
		"epoch 2/5 loss=0.31",
		"epoch 3/5 loss=0.22",
		"epoch 4/5 loss=0.18",
		"epoch 5/5 loss=0.14",
		"eval rmse=0.112",
		"saving checkpoint...",
	}, "\n") + "\n"
	if err := os.WriteFile(logPath, []byte(logContent), 0o644); err != nil {
		t.Fatalf("write log: %v", err)
	}

	// 2. Write a synthetic agy transcript.jsonl containing a multi-line `python3 - <<'PY'`
	// background task so DiscoverAgyBgTasks populates Summary, FullCommand, and LogPath.
	trPath := filepath.Join(tmp, "transcript.jsonl")
	cmdLine := "python3 - <<'PY'\nimport pandas as pd\nprint('training')\nPY"
	argsRaw, _ := json.Marshal(map[string]any{
		"CommandLine": cmdLine,
		"toolSummary": "Train XGBoost evaluation script",
	})
	row1, _ := json.Marshal(map[string]any{
		"type": "PLANNER_RESPONSE",
		"tool_calls": []map[string]any{
			{"name": "run_command", "args": json.RawMessage(argsRaw)},
		},
	})
	row2, _ := json.Marshal(map[string]any{
		"type": "GENERIC",
		"content": "Tool is running as a background task with task id: conv-1/task-42\n" +
			"Task Description: python3 - <<'PY'\n" +
			"Task logs are available at: file://" + logPath + "\n",
	})
	if err := os.WriteFile(trPath, append(append(row1, '\n'), append(row2, '\n')...), 0o644); err != nil {
		t.Fatalf("write transcript: %v", err)
	}

	bgs := discover.DiscoverAgyBgTasks(trPath)
	if len(bgs) != 1 {
		t.Fatalf("expected 1 discovered bg task, got %+v", bgs)
	}
	if bgs[0].Summary != "Train XGBoost evaluation script" || !strings.Contains(bgs[0].FullCommand, "import pandas as pd") || bgs[0].LogPath != logPath {
		t.Fatalf("expected Summary, FullCommand, and LogPath populated, got %+v", bgs[0])
	}

	// 3. Import into Manager & open Chat view.
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	task, err := mgr.ImportSession(context.Background(), discover.Session{
		Harness:    core.HarnessAgy,
		SessionID:  "conv-1",
		Title:      "ml",
		Cwd:        tmp,
		Status:     "running",
		Transcript: trPath,
		UpdatedAt:  time.Now(),
	}, "")
	if err != nil {
		t.Fatalf("ImportSession: %v", err)
	}

	m := newTestModel(mgr)
	m.mode = modeChat
	m.setActiveTask(task.ID)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})

	// Collapsed dock shows "1 background task running" + "↓ inspect" hint and records dockTopY..dockEndY.
	collapsedView := m.View()
	assertLayoutFits(t, "chat-dock-collapsed-100x28", collapsedView, 100, 28)
	plainCollapsed := stripANSI(collapsedView)
	if !strings.Contains(plainCollapsed, "1 background task running") || !strings.Contains(plainCollapsed, "↓ inspect") {
		t.Fatalf("expected collapsed dock with ↓ inspect hint:\n%s", plainCollapsed)
	}
	if m.dockEndY < m.dockTopY {
		t.Fatalf("expected dock hit bounds recorded, got %d..%d", m.dockTopY, m.dockEndY)
	}

	// 4. Pressing ↓ on an empty composer opens the expanded dock inspector below and loads live logs!
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.mode != modeDockInspect || !m.dockExpanded {
		t.Fatalf("expected ↓ on empty composer to open expanded modeDockInspect, got mode=%v expanded=%v", m.mode, m.dockExpanded)
	}
	if cmd == nil {
		t.Fatalf("expected async log loader tea.Cmd")
	}
	m.Update(cmd())

	expandedView := m.View()
	assertLayoutFits(t, "chat-dock-expanded-100x28", expandedView, 100, 28)
	plainExpanded := stripANSI(expandedView)
	for _, want := range []string{
		"Train XGBoost evaluation script",
		"import pandas as pd",
		"task-42.log",
		"epoch 1/5 loss=0.42",
		"saving checkpoint...",
	} {
		if !strings.Contains(plainExpanded, want) {
			t.Fatalf("expected %q in expanded dock drawer:\n%s", want, plainExpanded)
		}
	}

	// Narrow screen width safety check while expanded.
	m.Update(tea.WindowSizeMsg{Width: 64, Height: 22})
	assertLayoutFits(t, "chat-dock-expanded-narrow-64x22", m.View(), 64, 22)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})

	// 5. Copy shortcut ('c') copies command + log tail cleanly.
	origClip := clipboardWriter
	var copied string
	clipboardWriter = func(s string) error { copied = s; return nil }
	defer func() { clipboardWriter = origClip }()
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	if !strings.Contains(copied, "import pandas as pd") || !strings.Contains(copied, "saving checkpoint...") {
		t.Fatalf("expected 'c' to copy full command + log tail, got %q", copied)
	}

	// 6. Pressing ↑ at cursor 0 returns cleanly back up to Chat composer!
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if m.mode != modeChat {
		t.Fatalf("expected ↑ at top of dock inspector to return to modeChat, got %v", m.mode)
	}

	// 7. Clicking the collapsed dock row also expands the drawer directly!
	_ = m.View()
	_, clickCmd := m.Update(tea.MouseMsg{X: 8, Y: m.dockTopY, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.mode != modeDockInspect || clickCmd == nil {
		t.Fatalf("expected clicking collapsed dock to open modeDockInspect, got mode=%v cmd=%v", m.mode, clickCmd != nil)
	}
}
