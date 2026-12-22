package tui

import (
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestSkillsPanelBrowseFilterAndInsert(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	cwd := "/repo/demo"
	task, err := mgr.CreateTask("skills-demo", core.HarnessClaude, cwd)
	if err != nil {
		t.Fatal(err)
	}

	m := newTestModel(mgr)
	m.width = 124
	m.height = 28
	m.mode = modeChat
	m.activeTaskID = task.ID

	sampleSkills := []discover.Skill{
		{
			Name:        "deploy-local",
			Description: "Project-specific deployment runbook for demo service.",
			Path:        "/repo/demo/.agents/skills/deploy-local/SKILL.md",
			Scope:       discover.SkillScopeProject,
			Sources: []discover.SkillSource{
				{Label: "agents", Scope: discover.SkillScopeProject, Path: "/repo/demo/.agents/skills/deploy-local/SKILL.md"},
			},
			Harnesses: []core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude},
		},
		{
			Name:        "agent-status",
			Description: "Scan recent Claude and Codex sessions and summarize attention items.",
			Path:        "/Users/tester/.claude/skills/agent-status/SKILL.md",
			Scope:       discover.SkillScopeUser,
			Sources: []discover.SkillSource{
				{Label: "claude", Scope: discover.SkillScopeUser, Path: "/Users/tester/.claude/skills/agent-status/SKILL.md", Harness: "claude"},
			},
			Harnesses: []core.Harness{core.HarnessClaude},
		},
		{
			Name:        "workspace-cli",
			Description: "Operate a demo workspace through its CLI.",
			Path:        "/Users/tester/.codex/skills/workspace-cli/SKILL.md",
			Scope:       discover.SkillScopeUser,
			Sources: []discover.SkillSource{
				{Label: "codex", Scope: discover.SkillScopeUser, Path: "/Users/tester/.codex/skills/workspace-cli/SKILL.md", Harness: "codex"},
			},
			Harnesses: []core.Harness{core.HarnessCodex},
		},
		{
			Name:        "ci-runner",
			Description: "Discover and inspect self-hosted CI runners and build logs.",
			Path:        "/Users/tester/.agents/skills/ci-runner/SKILL.md",
			Scope:       discover.SkillScopeUser,
			Sources: []discover.SkillSource{
				{Label: "agents", Scope: discover.SkillScopeUser, Path: "/Users/tester/.agents/skills/ci-runner/SKILL.md"},
				{Label: "claude", Scope: discover.SkillScopeUser, Path: "/Users/tester/.claude/skills/ci-runner/SKILL.md", Harness: "claude"},
			},
			Harnesses: []core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude},
		},
	}
	m.skillsLoader = func(string) []discover.Skill { return sampleSkills }

	// 1. Typing "/skills" + Enter opens modeSkills and loads skills asynchronously.
	m.inputRunes = []rune("/skills")
	m.inputPos = len(m.inputRunes)
	m.slashHidden = true
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeSkills || cmd == nil {
		t.Fatalf("expected /skills to enter modeSkills with load cmd, got mode=%v cmd=%v", m.mode, cmd)
	}
	m.Update(cmd())

	viewWide := m.View()
	assertLayoutFits(t, "chat-skills-124x28", viewWide, 124, 28)
	plain := stripANSI(viewWide)
	for _, want := range []string{"Skills", "deploy-local", "agent-status", "workspace-cli", "ci-runner", "4 skills"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected %q in /skills drawer:\n%s", want, plain)
		}
	}

	// Narrow terminal fit check as well.
	m.width = 80
	assertLayoutFits(t, "chat-skills-80x28", m.View(), 80, 28)
	m.width = 124

	// 2. Tab cycles scope filters: all -> project -> agy -> codex -> claude.
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if m.skillsFilter != "project" || len(m.filteredSkills()) != 1 {
		t.Fatalf("expected Tab to switch to project filter (1 skill), got filter=%q count=%d", m.skillsFilter, len(m.filteredSkills()))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyTab}) // agy
	if m.skillsFilter != "agy" || len(m.filteredSkills()) != 2 {
		t.Fatalf("expected agy filter (2 skills), got filter=%q count=%d", m.skillsFilter, len(m.filteredSkills()))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyTab}) // codex
	if m.skillsFilter != "codex" || len(m.filteredSkills()) != 3 {
		t.Fatalf("expected codex filter (3 skills), got filter=%q count=%d", m.skillsFilter, len(m.filteredSkills()))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyTab}) // claude
	if m.skillsFilter != "claude" || len(m.filteredSkills()) != 3 {
		t.Fatalf("expected claude filter (3 skills), got filter=%q count=%d", m.skillsFilter, len(m.filteredSkills()))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyTab}) // wrap back to all
	if m.skillsFilter != "all" {
		t.Fatalf("expected wrap to all, got %q", m.skillsFilter)
	}

	// 3. Typing filters live and Enter inserts the chosen skill into the composer.
	for _, r := range "worksp" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	filtered := m.filteredSkills()
	if len(filtered) != 1 || filtered[0].Name != "workspace-cli" {
		t.Fatalf("expected live search 'worksp' to match workspace-cli, got %+v", filtered)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeChat {
		t.Fatalf("expected Enter in /skills to return to modeChat, got %v", m.mode)
	}
	gotInput := string(m.inputRunes)
	if !strings.Contains(gotInput, "Use the workspace-cli skill") || !strings.Contains(gotInput, "/Users/tester/.codex/skills/workspace-cli/SKILL.md") {
		t.Fatalf("unexpected inserted skill prompt: %q", gotInput)
	}
	if m.inputPos != len(m.inputRunes) {
		t.Fatalf("expected cursor at end of inserted snippet, got pos=%d len=%d", m.inputPos, len(m.inputRunes))
	}

	// 4. Project-local skill uses relative path when inside cwd, and /skill alias + initial query works.
	m.inputRunes = []rune("/skill deploy")
	m.inputPos = len(m.inputRunes)
	m.slashHidden = true
	_, cmd2 := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeSkills || string(m.skillsQuery) != "deploy" {
		t.Fatalf("expected /skill deploy to open modeSkills with query='deploy', got mode=%v q=%q", m.mode, string(m.skillsQuery))
	}
	if cmd2 != nil {
		m.Update(cmd2())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if got := string(m.inputRunes); got != "Use the deploy-local skill (.agents/skills/deploy-local/SKILL.md): " {
		t.Fatalf("expected relative project path in inserted skill prompt, got %q", got)
	}

	// 5. /skills codex opens pre-filtered to codex tab; Esc closes cleanly without mutating composer.
	m.inputRunes = []rune("/skills codex")
	m.inputPos = len(m.inputRunes)
	m.slashHidden = true
	_, cmd3 := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeSkills || m.skillsFilter != "codex" || len(m.skillsQuery) != 0 {
		t.Fatalf("expected /skills codex to set filter=codex, got mode=%v filter=%q q=%q", m.mode, m.skillsFilter, string(m.skillsQuery))
	}
	if cmd3 != nil {
		m.Update(cmd3())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat {
		t.Fatalf("expected Esc to close /skills drawer, got mode=%v", m.mode)
	}
}
