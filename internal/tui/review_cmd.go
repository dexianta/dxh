package tui

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
)

var reviewHarnessOrder = []core.Harness{
	core.HarnessAgy,
	core.HarnessCodex,
	core.HarnessClaude,
}

type parsedReviewArgs struct {
	Harnesses []core.Harness
	Focus     string
	Err       string
}

// parseReviewArgs parses `/review [agy|codex|claude...] [focus]`.
// Leading harness tokens (space- or comma-separated) select a subset; if none are given,
// every installed harness is used (all 3 when available, else whichever are installed).
func parseReviewArgs(raw string) parsedReviewArgs {
	return parseReviewArgsWith(raw, discover.HarnessInstalled)
}

func (m *Model) parseReviewArgsForHost(raw string) parsedReviewArgs {
	return parseReviewArgsWith(raw, m.harnessInstalled)
}

func parseReviewArgsWith(raw string, installed func(core.Harness) bool) parsedReviewArgs {
	fields := strings.Fields(strings.TrimSpace(raw))
	var chosen []core.Harness
	seen := make(map[core.Harness]bool)

	idx := 0
	for idx < len(fields) {
		tok := fields[idx]
		parts := strings.Split(tok, ",")
		allHarnesses := len(parts) > 0
		var batch []core.Harness
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p == "" {
				allHarnesses = false
				break
			}
			h, ok := core.ParseHarness(p)
			if !ok {
				allHarnesses = false
				break
			}
			batch = append(batch, h)
		}
		if !allHarnesses {
			break
		}
		for _, h := range batch {
			if !seen[h] {
				seen[h] = true
				chosen = append(chosen, h)
			}
		}
		idx++
	}

	focus := strings.TrimSpace(strings.Join(fields[idx:], " "))

	if len(chosen) > 0 {
		var missing []string
		for _, h := range chosen {
			if !installed(h) {
				missing = append(missing, string(h))
			}
		}
		if len(missing) > 0 {
			return parsedReviewArgs{
				Err: fmt.Sprintf("harness not installed: %s", strings.Join(missing, ", ")),
			}
		}
		return parsedReviewArgs{Harnesses: chosen, Focus: focus}
	}

	for _, h := range reviewHarnessOrder {
		if installed(h) {
			chosen = append(chosen, h)
		}
	}
	if len(chosen) == 0 {
		return parsedReviewArgs{Err: "no harnesses installed (need agy, codex, or claude)"}
	}
	return parsedReviewArgs{Harnesses: chosen, Focus: focus}
}

func reviewSlug(taskName string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(taskName)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevDash = false
		} else if b.Len() > 0 && !prevDash {
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= 20 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		return "work"
	}
	return slug
}

func reviewChildName(taskName string, harness core.Harness, existingNames map[string]bool) string {
	base := fmt.Sprintf("review-%s-%s", reviewSlug(taskName), string(harness))
	if !existingNames[base] {
		return base
	}
	for round := 2; round <= 99; round++ {
		cand := fmt.Sprintf("%s-%d", base, round)
		if !existingNames[cand] {
			return cand
		}
	}
	return fmt.Sprintf("%s-%d", base, time.Now().Unix()%1000)
}

type reviewGitContext struct {
	Branch    string
	Status    string
	DiffStat  string
	RecentLog string
}

func runReviewGit(ctx context.Context, cwd string, args ...string) string {
	full := append([]string{"--no-optional-locks", "-C", cwd}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.WaitDelay = 300 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func collectReviewGitContext(ctx context.Context, cwd string) reviewGitContext {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return reviewGitContext{}
	}
	gctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	branch := runReviewGit(gctx, cwd, "rev-parse", "--abbrev-ref", "HEAD")
	if branch == "" {
		return reviewGitContext{}
	}
	status := runReviewGit(gctx, cwd, "status", "--short")
	if len(status) > 1200 {
		status = status[:1200] + "\n..."
	}
	var diffParts []string
	if unstaged := runReviewGit(gctx, cwd, "diff", "--stat"); unstaged != "" {
		diffParts = append(diffParts, "Unstaged:\n"+unstaged)
	}
	if staged := runReviewGit(gctx, cwd, "diff", "--cached", "--stat"); staged != "" {
		diffParts = append(diffParts, "Staged:\n"+staged)
	}
	diffStat := strings.Join(diffParts, "\n")
	if len(diffStat) > 1600 {
		diffStat = diffStat[:1600] + "\n..."
	}
	recentLog := runReviewGit(gctx, cwd, "log", "-n", "5", "--oneline")
	return reviewGitContext{
		Branch:    branch,
		Status:    status,
		DiffStat:  diffStat,
		RecentLog: recentLog,
	}
}

// buildReviewPrompt builds a self-contained read-only review brief carrying the main
// implementation idea from the parent session plus current git context.
func buildReviewPrompt(snap manager.TaskSnapshot, gitCtx reviewGitContext, focus string) string {
	type ctxLine struct {
		role string
		text string
	}
	var items []ctxLine
	var firstUser string
	for _, it := range snap.Timeline {
		switch it.Kind {
		case "user":
			if txt := strings.TrimSpace(discover.CleanUserPrompt(it.Text)); txt != "" {
				if firstUser == "" {
					firstUser = txt
				}
				items = append(items, ctxLine{role: "User", text: txt})
			}
		case "assistant":
			if txt := trimAssistantText(it.Text); txt != "" {
				items = append(items, ctxLine{role: "Assistant", text: txt})
			}
		}
	}

	// Keep the newest conversation turns within budget so the latest implementation idea
	// and decisions are never truncated away.
	const maxItems = 16
	if len(items) > maxItems {
		items = items[len(items)-maxItems:]
	}
	const maxContextBytes = 8500
	var chosen []string
	used := 0
	for i := len(items) - 1; i >= 0; i-- {
		txt := items[i].text
		if len(txt) > 1200 {
			txt = headTail(txt, 1200)
		}
		entry := fmt.Sprintf("[%s] %s\n", items[i].role, txt)
		if used+len(entry) > maxContextBytes && len(chosen) > 0 {
			break
		}
		chosen = append(chosen, entry)
		used += len(entry)
	}
	for i, j := 0, len(chosen)-1; i < j; i, j = i+1, j-1 {
		chosen[i], chosen[j] = chosen[j], chosen[i]
	}

	var b strings.Builder
	b.WriteString("You are an independent read-only code reviewer spawned via `/review` from the main implementation session.\n")
	b.WriteString("Rules:\n")
	b.WriteString("- STRICTLY READ-ONLY: inspect files, diffs, git history, and run read-only checks/tests if helpful, but do NOT edit files, stage changes, or commit.\n")
	b.WriteString("- Do NOT send messages back to the parent session automatically; write your full review right here.\n\n")

	b.WriteString("## Main Implementation Context\n")
	fmt.Fprintf(&b, "- Session: %s (%s)\n", snap.Task.Name, snap.Task.ActiveHarness)
	if snap.Task.Cwd != "" {
		fmt.Fprintf(&b, "- Directory: %s\n", snap.Task.Cwd)
	}
	if gitCtx.Branch != "" {
		fmt.Fprintf(&b, "- Git branch: %s\n", gitCtx.Branch)
	}
	if firstUser != "" {
		lead := firstUser
		if len(lead) > 900 {
			lead = headTail(lead, 900)
		}
		fmt.Fprintf(&b, "\n### Initial Goal / Idea\n%s\n", lead)
	}
	if len(chosen) > 0 {
		b.WriteString("\n### Recent Discussion & Implementation Details (oldest to newest)\n")
		for _, entry := range chosen {
			b.WriteString(entry)
		}
	}
	if gitCtx.RecentLog != "" || gitCtx.Status != "" || gitCtx.DiffStat != "" {
		b.WriteString("\n## Repository State\n")
		if gitCtx.RecentLog != "" {
			b.WriteString("Recent commits:\n```\n" + gitCtx.RecentLog + "\n```\n")
		}
		if gitCtx.Status != "" {
			b.WriteString("Working tree (`git status --short`):\n```\n" + gitCtx.Status + "\n```\n")
		}
		if gitCtx.DiffStat != "" {
			b.WriteString("Diff summary:\n```\n" + gitCtx.DiffStat + "\n```\n")
		}
	}

	if focus = strings.TrimSpace(focus); focus != "" {
		b.WriteString("\n## Specific Review Focus\n")
		b.WriteString(focus + "\n")
	}

	b.WriteString("\n## What to Review\n")
	b.WriteString("1. Inspect the actual changed files and git diff in the directory above (do not rely solely on the summary).\n")
	b.WriteString("2. Verify alignment with the main implementation idea — flag any missed requirements, subtle drift, or unverified assumptions.\n")
	b.WriteString("3. Check correctness, edge cases, concurrency/races, security, error handling, regressions, and test coverage.\n\n")
	b.WriteString("## Output Format\n")
	b.WriteString("- **Verdict**: `Ship` | `Fix first` | `Blocker`\n")
	b.WriteString("- **Alignment with implementation idea**: 1–3 concise bullets\n")
	b.WriteString("- **Findings**: prioritized `P0` / `P1` / `P2` with exact `file:line` references and concrete fixes (say \"None\" if clean)\n")
	b.WriteString("- **Test / Verification gaps**: any important untested paths\n")
	return b.String()
}

type reviewSpawnedItem struct {
	TaskID  string
	Name    string
	Harness core.Harness
}

type reviewSpawnedMsg struct {
	hostSeq      int
	parentTaskID string
	spawned      []reviewSpawnedItem
	failed       []string
}

func (m *Model) startReviewCmd(snap manager.TaskSnapshot, harnesses []core.Harness, focus string) tea.Cmd {
	mgr := m.mgr
	hostSeq := m.hostSwitchSeq
	remote := m.onRemoteHost()
	parentID := snap.Task.ID
	existing := make(map[string]bool)
	for _, ch := range m.childTasksOf(parentID) {
		existing[ch.Task.Name] = true
	}

	return func() tea.Msg {
		var gitCtx reviewGitContext
		if remote {
			gctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			summary := mgr.GitDiffSummary(gctx, snap.Task.Cwd)
			cancel()
			gitCtx.Branch = summary.Branch
		} else {
			gitCtx = collectReviewGitContext(context.Background(), snap.Task.Cwd)
		}
		prompt := buildReviewPrompt(snap, gitCtx, focus)

		var spawned []reviewSpawnedItem
		var failed []string
		for _, h := range harnesses {
			name := reviewChildName(snap.Task.Name, h, existing)
			existing[name] = true
			child, err := mgr.SpawnSession(manager.SpawnRequest{
				ParentTaskID: parentID,
				Name:         name,
				Harness:      h,
				Cwd:          snap.Task.Cwd,
			})
			if err != nil {
				failed = append(failed, fmt.Sprintf("%s: %v", h, err))
				continue
			}
			if err := mgr.SendPrompt(child.ID, prompt); err != nil {
				failed = append(failed, fmt.Sprintf("%s (%s): %v", h, child.Name, err))
				continue
			}
			spawned = append(spawned, reviewSpawnedItem{
				TaskID:  child.ID,
				Name:    child.Name,
				Harness: h,
			})
		}
		if len(spawned) > 0 {
			names := make([]string, len(spawned))
			for i, it := range spawned {
				names[i] = it.Name
			}
			note := fmt.Sprintf("⑂ Started %d-harness review: %s — inspect live in the sub-agent dock or ask this session to read their findings.", len(spawned), strings.Join(names, ", "))
			if len(failed) > 0 {
				note += " (failed: " + strings.Join(failed, "; ") + ")"
			}
			mgr.AddSystemNote(parentID, note)
		}
		return reviewSpawnedMsg{
			hostSeq:      hostSeq,
			parentTaskID: parentID,
			spawned:      spawned,
			failed:       failed,
		}
	}
}

func (m *Model) handleReviewSpawned(msg reviewSpawnedMsg) {
	if len(msg.spawned) == 0 {
		errText := "no reviewers started"
		if len(msg.failed) > 0 {
			errText = strings.Join(msg.failed, "; ")
		}
		m.setErrorToast("Review error: " + errText)
		return
	}
	hs := make([]string, len(msg.spawned))
	for i, it := range msg.spawned {
		hs[i] = string(it.Harness)
	}
	label := "reviewer"
	if len(msg.spawned) > 1 {
		label = "reviewers"
	}
	toast := fmt.Sprintf("⑂ Started %d %s (%s) — watch live in the sub-agent dock", len(msg.spawned), label, strings.Join(hs, ", "))
	if len(msg.failed) > 0 {
		toast += fmt.Sprintf(" (%d failed)", len(msg.failed))
	}
	m.setToastFor(toast, 6*time.Second)
}
