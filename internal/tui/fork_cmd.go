package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

type forkPreflightMsg struct {
	hostSeq   int
	seq       int
	preflight manager.ForkPreflight
	err       error
}

type forkDoneMsg struct {
	hostSeq      int
	res          manager.ForkResult
	err          error
	otherHarness bool // the fork runs on another harness than its source
}

type forkGCDoneMsg struct {
	hostSeq int
	res     manager.GCResult
	err     error
}

// forkConfirmPlan holds a pending local /fork command awaiting user confirmation of
// whether to create a git worktree or share the current folder.
type forkConfirmPlan struct {
	Req            manager.ForkRequest
	SourceHarness  core.Harness
	SourceName     string
	SourceNativeID string
	SourceEmpty    bool
	OtherHarness   bool
	Preflight      manager.ForkPreflight
	CanWorktree    bool
	Worktree       bool
	Touched        bool
}

type forkConfirmPreflightMsg struct {
	hostSeq int
	seq     int
	plan    forkConfirmPlan
	err     error
}

type parsedForkCommand struct {
	IsGC         bool
	ForceGC      bool
	IsPull       bool
	PullTaskID   string
	Peer         string // without leading '@'
	DestMode     string // "" (default: the peer's own clone, else isolated) | "isolated" | "existing" | "new_dir"
	DestPath     string
	Harness      core.Harness
	PermMode     core.PermissionMode
	NoContext    bool
	SharedDir    bool   // true when --shared / --no-worktree was passed explicitly
	WorktreeMode string // "" (smart default) | "worktree" (-w/--worktree) | "shared" (--shared/--no-worktree)
	Name         string
	Prompt       string
	HasAnyInput  bool
	Err          string
}

func parseForkArgs(raw string) parsedForkCommand {
	var out parsedForkCommand
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return out
	}
	out.HasAnyInput = true
	fields := strings.Fields(raw)
	if len(fields) > 0 && strings.EqualFold(fields[0], "gc") {
		out.IsGC = true
		for _, f := range fields[1:] {
			if f == "--force" || f == "-f" {
				out.ForceGC = true
			}
		}
		return out
	}
	if len(fields) > 0 && strings.EqualFold(fields[0], "pull") {
		out.IsPull = true
		if len(fields) < 3 {
			out.Err = "usage: /fork pull @<peer> <remote_task_id>"
			return out
		}
		out.Peer = strings.TrimPrefix(fields[1], "@")
		out.PullTaskID = fields[2]
		return out
	}

	var promptParts []string
	parsingFlags := true
	for i := 0; i < len(fields); i++ {
		tok := fields[i]
		if parsingFlags && tok == "--" {
			parsingFlags = false
			continue
		}
		if parsingFlags && strings.HasPrefix(tok, "@") && len(tok) > 1 && out.Peer == "" && len(promptParts) == 0 {
			out.Peer = strings.TrimPrefix(tok, "@")
			continue
		}
		if parsingFlags {
			switch tok {
			case "--no-context", "--fresh":
				out.NoContext = true
				continue
			case "-w", "--worktree":
				if out.WorktreeMode == "shared" {
					out.Err = "cannot combine --worktree (-w) and --shared"
					return out
				}
				out.WorktreeMode = "worktree"
				continue
			case "--shared", "--no-worktree":
				if out.WorktreeMode == "worktree" {
					out.Err = "cannot combine --worktree (-w) and --shared"
					return out
				}
				out.WorktreeMode = "shared"
				out.SharedDir = true
				continue
			case "--auto":
				out.PermMode = core.PermAuto
				continue
			case "--ask":
				out.PermMode = core.PermAsk
				continue
			case "--harness", "-h":
				if i+1 >= len(fields) {
					out.Err = "--harness requires agy, codex, or claude"
					return out
				}
				i++
				h, ok := core.ParseHarness(fields[i])
				if !ok {
					out.Err = fmt.Sprintf("unknown harness %q (use agy, codex, or claude)", fields[i])
					return out
				}
				out.Harness = h
				continue
			case "--name", "-n":
				if i+1 >= len(fields) {
					out.Err = "--name requires a value"
					return out
				}
				i++
				out.Name = fields[i]
				continue
			case "--isolated":
				out.DestMode = "isolated"
				out.DestPath = ""
				continue
			case "--existing":
				if i+1 >= len(fields) {
					out.Err = "--existing requires a repository path on the peer"
					return out
				}
				i++
				out.DestMode = "existing"
				out.DestPath = fields[i]
				continue
			case "--new-dir":
				if i+1 >= len(fields) {
					out.Err = "--new-dir requires a destination folder path on the peer"
					return out
				}
				i++
				out.DestMode = "new_dir"
				out.DestPath = fields[i]
				continue
			}
		}
		// "/fork codex …": a harness name as the first word picks the harness ("--" before it
		// keeps it as part of the instruction).
		if h, ok := core.ParseHarness(tok); ok && parsingFlags && out.Harness == "" {
			out.Harness = h
			continue
		}
		parsingFlags = false
		promptParts = append(promptParts, tok)
	}
	out.Prompt = strings.Join(promptParts, " ")
	return out
}

func (m *Model) forkPreflightCmd(seq int, cwd string) tea.Cmd {
	mgr := m.mgr
	hostSeq := m.hostSwitchSeq
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		pf, err := mgr.PreflightFork(ctx, cwd)
		return forkPreflightMsg{hostSeq: hostSeq, seq: seq, preflight: pf, err: err}
	}
}

func (m *Model) forkConfirmPreflightCmd(seq int, plan forkConfirmPlan) tea.Cmd {
	mgr := m.mgr
	hostSeq := m.hostSwitchSeq
	cwd := plan.Req.Cwd
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		pf, err := mgr.PreflightFork(ctx, cwd)
		plan.Preflight = pf
		plan.CanWorktree = err == nil && pf.IsGitRepo && pf.HasCommits && !pf.HasConflicts && !pf.IsShallow
		plan.Worktree = plan.CanWorktree && pf.HasLocalChanges()
		return forkConfirmPreflightMsg{hostSeq: hostSeq, seq: seq, plan: plan, err: err}
	}
}

func (m *Model) forkTaskCmd(req manager.ForkRequest) tea.Cmd {
	mgr := m.mgr
	hostSeq := m.hostSwitchSeq
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := mgr.ForkTask(ctx, req)
		return forkDoneMsg{hostSeq: hostSeq, res: res, err: err}
	}
}

func (m *Model) forkGCCmd(repoDir string, force bool) tea.Cmd {
	mgr := m.mgr
	hostSeq := m.hostSwitchSeq
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := mgr.GCWorktrees(ctx, repoDir, force)
		return forkGCDoneMsg{hostSeq: hostSeq, res: res, err: err}
	}
}

func formatForkOriginLabel(f *core.ForkedFrom) string {
	if f == nil {
		return ""
	}
	repo := strings.TrimSpace(f.SourceRepo)
	if repo == "" && f.SourceCwd != "" {
		repo = filepath.Base(f.SourceCwd)
	}
	if f.IsRemote() {
		lbl := "⑂ " + f.SourcePeer + ":" + shortenPath(f.SourceCwd)
		if f.SourceBranch != "" {
			lbl += " (" + f.SourceBranch + ")"
		}
		return lbl
	}
	if repo != "" {
		return "⑂ " + repo
	}
	return "⑂ fork"
}

func formatBytesShort(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KiB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
