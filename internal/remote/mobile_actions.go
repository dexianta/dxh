package remote

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
)

type hostSessionCounts struct {
	sessions   int
	running    int
	needsInput int
}

func computeHostCounts(sessions []SessionSummary) hostSessionCounts {
	var c hostSessionCounts
	c.sessions = len(sessions)
	for _, s := range sessions {
		if s.State == core.StateRunning || s.Working {
			c.running++
		}
		if s.NeedsInput {
			c.needsInput++
		}
	}
	return c
}

const (
	maxRemoteDiffFiles      = 40
	maxRemoteDiffFileBytes  = 24 << 10
	maxRemoteDiffTotalBytes = 180 << 10
	maxRemoteUntrackedBytes = 8 << 10
)

func runRemoteGit(ctx context.Context, cwd string, args ...string) (string, error) {
	full := append([]string{"--no-optional-locks", "-C", cwd}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.WaitDelay = 300 * time.Millisecond
	out, err := cmd.Output()
	return string(out), err
}

// collectGitDiffForRemote gathers a bounded working-tree diff for mobile /diff review.
func collectGitDiffForRemote(ctx context.Context, cwd string) (*DiffResultView, error) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return nil, errors.New("no working directory for this session")
	}
	gctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	topOut, err := runRemoteGit(gctx, cwd, "rev-parse", "--show-toplevel")
	if err != nil || strings.TrimSpace(topOut) == "" {
		return nil, errors.New("not a git repository")
	}
	repoRoot := strings.TrimSpace(topOut)

	branchOut, err := runRemoteGit(gctx, cwd, "rev-parse", "--abbrev-ref", "HEAD")
	branch := strings.TrimSpace(branchOut)
	hasHead := err == nil && branch != ""
	if !hasHead {
		branch = "HEAD (unborn)"
	}

	statusOut, err := runRemoteGit(gctx, repoRoot, "status", "--porcelain=v1", "-uall")
	if err != nil {
		return nil, fmt.Errorf("git status failed: %v", err)
	}

	res := &DiffResultView{
		Branch: branch,
		Cwd:    cwd,
	}

	rawLines := strings.Split(strings.TrimRight(statusOut, "\r\n"), "\n")
	totalBytes := 0
	for _, line := range rawLines {
		if len(line) < 4 {
			continue
		}
		if len(res.Files) >= maxRemoteDiffFiles {
			res.Truncated = true
			break
		}
		xy := line[:2]
		rawPath := strings.TrimSpace(line[3:])
		// Handle renames ("old -> new").
		if idx := strings.Index(rawPath, " -> "); idx >= 0 && (xy[0] == 'R' || xy[1] == 'R' || xy[0] == 'C') {
			rawPath = strings.TrimSpace(rawPath[idx+4:])
		}
		// Unquote simple C-quoted paths if present.
		if len(rawPath) >= 2 && rawPath[0] == '"' && rawPath[len(rawPath)-1] == '"' {
			rawPath = rawPath[1 : len(rawPath)-1]
		}
		if rawPath == "" {
			continue
		}

		statusCode := normalizeGitStatusCode(xy)
		df := DiffFileView{
			Path:   rawPath,
			Status: statusCode,
		}

		if totalBytes < maxRemoteDiffTotalBytes {
			var diffText string
			if statusCode == "??" {
				diffText = renderUntrackedDiff(filepath.Join(repoRoot, rawPath), rawPath)
			} else if hasHead {
				out, _ := runRemoteGit(gctx, repoRoot, "diff", "--no-color", "HEAD", "--", rawPath)
				diffText = out
			} else {
				staged, _ := runRemoteGit(gctx, repoRoot, "diff", "--no-color", "--cached", "--", rawPath)
				unstaged, _ := runRemoteGit(gctx, repoRoot, "diff", "--no-color", "--", rawPath)
				diffText = strings.TrimSpace(staged + "\n" + unstaged)
			}
			df.Additions, df.Deletions = countUnifiedDiffLines(diffText)
			budget := min(maxRemoteDiffFileBytes, maxRemoteDiffTotalBytes-totalBytes)
			if len(diffText) > budget {
				diffText = truncateUTF8Bytes(diffText, budget) + "\n… (diff truncated)"
				df.Truncated = true
			}
			df.Diff = diffText
			totalBytes += len(diffText)
		} else {
			df.Truncated = true
			res.Truncated = true
		}

		res.Files = append(res.Files, df)
	}

	return res, nil
}

func normalizeGitStatusCode(xy string) string {
	if xy == "??" {
		return "??"
	}
	for _, ch := range []byte{xy[0], xy[1]} {
		switch ch {
		case 'A', 'D', 'R', 'M', 'C', 'U':
			return string(ch)
		}
	}
	return "M"
}

func renderUntrackedDiff(absPath, relPath string) string {
	f, err := os.Open(absPath)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return ""
	}
	buf := make([]byte, maxRemoteUntrackedBytes+1)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return ""
	}
	data := buf[:n]
	truncated := n > maxRemoteUntrackedBytes
	if truncated {
		data = data[:maxRemoteUntrackedBytes]
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return fmt.Sprintf("Binary untracked file %s (%d bytes)", relPath, info.Size())
	}
	var b strings.Builder
	fmt.Fprintf(&b, "--- /dev/null\n+++ b/%s\n", relPath)
	for _, ln := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		b.WriteByte('+')
		b.WriteString(ln)
		b.WriteByte('\n')
	}
	if truncated {
		b.WriteString("… (untracked file preview truncated)\n")
	}
	return b.String()
}

func countUnifiedDiffLines(diff string) (add, del int) {
	for _, ln := range strings.Split(diff, "\n") {
		if strings.HasPrefix(ln, "+++") || strings.HasPrefix(ln, "---") {
			continue
		}
		if strings.HasPrefix(ln, "+") {
			add++
		} else if strings.HasPrefix(ln, "-") {
			del++
		}
	}
	return add, del
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	if maxBytes <= 0 {
		return ""
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

var remoteReviewHarnessOrder = []core.Harness{
	core.HarnessAgy,
	core.HarnessCodex,
	core.HarnessClaude,
}

func parseRemoteReviewArgs(raw string) ([]core.Harness, string, string) {
	fields := strings.Fields(strings.TrimSpace(raw))
	var chosen []core.Harness
	seen := make(map[core.Harness]bool)

	idx := 0
	for idx < len(fields) {
		parts := strings.Split(fields[idx], ",")
		allH := len(parts) > 0
		var batch []core.Harness
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p == "" {
				allH = false
				break
			}
			h, ok := core.ParseHarness(p)
			if !ok {
				allH = false
				break
			}
			batch = append(batch, h)
		}
		if !allH {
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
			if !discover.HarnessInstalled(h) {
				missing = append(missing, string(h))
			}
		}
		if len(missing) > 0 {
			return nil, "", fmt.Sprintf("harness not installed: %s", strings.Join(missing, ", "))
		}
		return chosen, focus, ""
	}
	for _, h := range remoteReviewHarnessOrder {
		if discover.HarnessInstalled(h) {
			chosen = append(chosen, h)
		}
	}
	if len(chosen) == 0 {
		return nil, "", "no harnesses installed (need agy, codex, or claude)"
	}
	return chosen, focus, ""
}

func remoteReviewSlug(taskName string) string {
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

func remoteReviewChildName(taskName string, harness core.Harness, existing map[string]bool) string {
	base := fmt.Sprintf("review-%s-%s", remoteReviewSlug(taskName), string(harness))
	if !existing[base] {
		return base
	}
	for round := 2; round <= 99; round++ {
		cand := fmt.Sprintf("%s-%d", base, round)
		if !existing[cand] {
			return cand
		}
	}
	return fmt.Sprintf("%s-%d", base, time.Now().Unix()%1000)
}

func buildRemoteReviewPrompt(ctx context.Context, snap manager.TaskSnapshot, focus string) string {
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
			if txt := strings.TrimSpace(it.Text); txt != "" {
				items = append(items, ctxLine{role: "Assistant", text: txt})
			}
		}
	}
	if len(items) > 14 {
		items = items[len(items)-14:]
	}
	var chosen []string
	used := 0
	for i := len(items) - 1; i >= 0; i-- {
		txt := items[i].text
		if len(txt) > 1000 {
			txt = txt[:500] + "\n…\n" + txt[len(txt)-450:]
		}
		entry := fmt.Sprintf("[%s] %s\n", items[i].role, txt)
		if used+len(entry) > 7500 && len(chosen) > 0 {
			break
		}
		chosen = append(chosen, entry)
		used += len(entry)
	}
	for i, j := 0, len(chosen)-1; i < j; i, j = i+1, j-1 {
		chosen[i], chosen[j] = chosen[j], chosen[i]
	}

	gctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	branch, _ := runRemoteGit(gctx, snap.Task.Cwd, "rev-parse", "--abbrev-ref", "HEAD")
	branch = strings.TrimSpace(branch)
	status, _ := runRemoteGit(gctx, snap.Task.Cwd, "status", "--short")
	status = strings.TrimSpace(status)
	if len(status) > 1200 {
		status = status[:1200] + "\n..."
	}
	diffStat, _ := runRemoteGit(gctx, snap.Task.Cwd, "diff", "--stat")
	diffStat = strings.TrimSpace(diffStat)
	if len(diffStat) > 1400 {
		diffStat = diffStat[:1400] + "\n..."
	}

	var b strings.Builder
	b.WriteString("You are an independent read-only code reviewer spawned via `/review` from the main implementation session.\n")
	b.WriteString("Rules:\n")
	b.WriteString("- STRICTLY READ-ONLY: inspect files, diffs, git history, and run read-only checks/tests if helpful, but do NOT edit files, stage changes, or commit.\n")
	b.WriteString("- Write your full review directly in this session.\n\n")
	b.WriteString("## Main Implementation Context\n")
	fmt.Fprintf(&b, "- Session: %s (%s)\n", snap.Task.Name, snap.Task.ActiveHarness)
	if snap.Task.Cwd != "" {
		fmt.Fprintf(&b, "- Directory: %s\n", snap.Task.Cwd)
	}
	if branch != "" {
		fmt.Fprintf(&b, "- Git branch: %s\n", branch)
	}
	if firstUser != "" {
		lead := firstUser
		if len(lead) > 800 {
			lead = lead[:800] + "…"
		}
		fmt.Fprintf(&b, "\n### Initial Goal\n%s\n", lead)
	}
	if len(chosen) > 0 {
		b.WriteString("\n### Recent Discussion\n")
		for _, entry := range chosen {
			b.WriteString(entry)
		}
	}
	if status != "" || diffStat != "" {
		b.WriteString("\n## Repository State\n")
		if status != "" {
			b.WriteString("Working tree:\n```\n" + status + "\n```\n")
		}
		if diffStat != "" {
			b.WriteString("Diff summary:\n```\n" + diffStat + "\n```\n")
		}
	}
	if focus != "" {
		b.WriteString("\n## Specific Review Focus\n" + focus + "\n")
	}
	b.WriteString("\n## Output Format\n")
	b.WriteString("- **Verdict**: `Ship` | `Fix first` | `Blocker`\n")
	b.WriteString("- **Findings**: prioritized `P0` / `P1` / `P2` with exact `file:line` references and concrete fixes\n")
	b.WriteString("- **Test gaps**: any important untested paths\n")
	return b.String()
}
