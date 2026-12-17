package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
)

type peekLoadedMsg struct {
	key  string
	data discover.PeekData
}

const (
	catalogTabNotes       = "__notes__"
	catalogTabArchived    = "__archived__"
	catalogTabTopics      = "__topics__"
	catalogTabRemoteForks = "__remote_forks__"
	catalogTabNewFolder   = "__new_folder__"
)

// isVirtualFolderTab reports whether a tab represents a view instead of a folder.
func isVirtualFolderTab(cwd string) bool {
	return cwd == catalogTabNotes || cwd == catalogTabArchived || cwd == catalogTabTopics || cwd == catalogTabRemoteForks
}

var (
	remoteForkPathCacheMu sync.RWMutex
	remoteForkPathCache   = make(map[string]bool)

	wtBaseRealCacheMu sync.RWMutex
	wtBaseRealCache   = make(map[string]string)

	outsideWTPathCacheMu sync.RWMutex
	outsideWTPathCache   = make(map[string]string)
)

func cachedRealWTBase(wtBase string) string {
	wtBaseRealCacheMu.RLock()
	if real, ok := wtBaseRealCache[wtBase]; ok {
		wtBaseRealCacheMu.RUnlock()
		return real
	}
	wtBaseRealCacheMu.RUnlock()

	real, err := filepath.EvalSymlinks(wtBase)
	if err != nil {
		return ""
	}
	real = filepath.Clean(real)
	wtBaseRealCacheMu.Lock()
	if len(wtBaseRealCache) >= 32 {
		clear(wtBaseRealCache)
	}
	wtBaseRealCache[wtBase] = real
	wtBaseRealCacheMu.Unlock()
	return real
}

// outsideForkWorktreeRoot returns the worktree root (~/.dxh/worktrees/<container>/<name>)
// if dir sits inside ~/.dxh/worktrees/, or "" otherwise. Uses a cached real base path so
// normal project paths never run EvalSymlinks on render.
func outsideForkWorktreeRoot(dir string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	clean := filepath.Clean(dir)
	wtBase := filepath.Clean(filepath.Join(home, ".dxh", "worktrees"))
	extract := func(base, target string) string {
		prefix := base + string(filepath.Separator)
		if !strings.HasPrefix(target, prefix) {
			return ""
		}
		rest := strings.TrimPrefix(target, prefix)
		parts := strings.Split(rest, string(filepath.Separator))
		if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
			return ""
		}
		return filepath.Join(base, parts[0], parts[1])
	}
	if root := extract(wtBase, clean); root != "" {
		return root
	}
	if realBase := cachedRealWTBase(wtBase); realBase != "" && realBase != wtBase {
		if root := extract(realBase, clean); root != "" {
			return root
		}
	}
	return ""
}

// resolveOutsideForkTab maps a worktree under ~/.dxh/worktrees/<repo>-<root8>/<name> to
// its Catalog tab (its attached repo's project root, or catalogTabRemoteForks when
// attached to an isolated bare mirror under ~/.dxh/repos/) without spawning git.
// Keys on the .git file's mtime+size so path reuse after GC immediately reflects the new repo.
func resolveOutsideForkTab(wtRoot string) string {
	gitFile := filepath.Join(wtRoot, ".git")
	st, err := os.Stat(gitFile)
	if err != nil || st.IsDir() {
		return ""
	}
	cacheKey := fmt.Sprintf("%s\x00%d\x00%d", wtRoot, st.ModTime().UnixNano(), st.Size())
	outsideWTPathCacheMu.RLock()
	if cached, ok := outsideWTPathCache[cacheKey]; ok {
		outsideWTPathCacheMu.RUnlock()
		return cached
	}
	outsideWTPathCacheMu.RUnlock()

	projRoot, gitDir := manager.ReadWorktreeProjectRoot(wtRoot)
	var tab string
	switch {
	case gitDir != "" && isIsolatedRemoteForkPath(gitDir):
		tab = catalogTabRemoteForks
	case projRoot != "":
		tab = projRoot
	}
	if tab == "" {
		return ""
	}

	outsideWTPathCacheMu.Lock()
	if len(outsideWTPathCache) >= 512 {
		clear(outsideWTPathCache)
	}
	outsideWTPathCache[cacheKey] = tab
	outsideWTPathCacheMu.Unlock()
	return tab
}

// isIsolatedRemoteForkPath reports whether cwd lives inside the canonical ~/.dxh/repos/ directory.
func isIsolatedRemoteForkPath(cwd string) bool {
	dir := strings.TrimSpace(cwd)
	if dir == "" {
		return false
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return false
	}
	reposDir := filepath.Clean(filepath.Join(home, ".dxh", "repos"))
	clean := filepath.Clean(dir)
	if strings.HasPrefix(clean, reposDir+string(filepath.Separator)) {
		return true
	}
	cacheKey := reposDir + "\x00" + clean
	remoteForkPathCacheMu.RLock()
	if cached, ok := remoteForkPathCache[cacheKey]; ok {
		remoteForkPathCacheMu.RUnlock()
		return cached
	}
	remoteForkPathCacheMu.RUnlock()

	res := false
	if realRepos, err := filepath.EvalSymlinks(reposDir); err == nil {
		if realDir, err := filepath.EvalSymlinks(clean); err == nil {
			if strings.HasPrefix(filepath.Clean(realDir), filepath.Clean(realRepos)+string(filepath.Separator)) {
				res = true
			}
		}
	}
	remoteForkPathCacheMu.Lock()
	if len(remoteForkPathCache) >= 512 {
		clear(remoteForkPathCache)
	}
	remoteForkPathCache[cacheKey] = res
	remoteForkPathCacheMu.Unlock()
	return res
}

// Harness transcripts can outlive their scratch directories, including directories created by tests
// and pruned fork worktrees under ~/.dxh/worktrees/, .dxh/worktrees/, or ~/.dxh/repos/.
func expiredCatalogScratch(cwd string) bool {
	if !filepath.IsAbs(cwd) {
		return false
	}
	dir := filepath.Clean(cwd)
	if isIsolatedRemoteForkPath(dir) || outsideForkWorktreeRoot(dir) != "" || strings.Contains(dir, string(filepath.Separator)+".dxh"+string(filepath.Separator)+"worktrees"+string(filepath.Separator)) {
		_, err := os.Stat(dir)
		return os.IsNotExist(err)
	}
	for _, root := range []string{os.TempDir(), "/tmp", "/private/tmp", "/var/folders", "/private/var/folders"} {
		if !strings.HasPrefix(dir, filepath.Clean(root)+string(filepath.Separator)) {
			continue
		}
		_, err := os.Stat(dir)
		return os.IsNotExist(err)
	}
	return false
}

// catalogTabDir is the folder tab a session belongs to: its own project folder, or for a
// sub-agent its top-level parent's, so a sub-agent's worktree doesn't get a tab of its own.
func catalogTabDir(e catalogEntry) string {
	if e.ParentRootCwd != "" {
		return projectRootForTab(e.ParentRootCwd)
	}
	return projectRootForTab(e.Cwd)
}

// subagentParent is who started a sub-agent: its parent's name, and its top-level
// ancestor's folder.
type subagentParent struct {
	name    string
	rootCwd string
}

// subagentParents maps each sub-agent (a task whose parent is still a live task) to its
// parent. A task whose parent is gone is an ordinary session again.
func subagentParents(snaps []manager.TaskSnapshot) map[string]subagentParent {
	byID := make(map[string]core.Task, len(snaps))
	for _, s := range snaps {
		byID[s.Task.ID] = s.Task
	}
	out := make(map[string]subagentParent)
	for _, s := range snaps {
		parent, ok := byID[s.Task.ParentTaskID]
		if s.Task.ParentTaskID == "" || !ok {
			continue
		}
		root := parent
		for hops := 0; hops < 16 && root.ParentTaskID != ""; hops++ {
			up, ok := byID[root.ParentTaskID]
			if !ok || up.ID == s.Task.ID {
				break
			}
			root = up
		}
		out[s.Task.ID] = subagentParent{name: parent.Name, rootCwd: root.Cwd}
	}
	return out
}

// inArchivedFolder reports whether a session's project folder is archived.
func inArchivedFolder(cwd string, archived map[string]time.Time) bool {
	if len(archived) == 0 {
		return false
	}
	_, ok := archived[projectRootForTab(cwd)]
	return ok
}

func (m *Model) defaultNewFolderBase() string {
	home, _ := os.UserHomeDir()
	homeClean := ""
	if home != "" {
		homeClean = filepath.Clean(home)
	}
	parentFrom := func(dir string) string {
		dir = strings.TrimSpace(dir)
		if dir == "" || isVirtualFolderTab(dir) || dir == catalogTabNewFolder {
			return ""
		}
		clean := filepath.Clean(dir)
		if clean == "/" || (homeClean != "" && clean == homeClean) {
			if homeClean != "" {
				codeDir := filepath.Join(homeClean, "code")
				if st, err := os.Stat(codeDir); err == nil && st.IsDir() {
					return codeDir
				}
				return homeClean
			}
			return clean
		}
		return filepath.Dir(clean)
	}
	if base := parentFrom(m.catalogFolder); base != "" {
		return base
	}
	if base := parentFrom(m.activeTaskCwd()); base != "" {
		return base
	}
	if wd, err := os.Getwd(); err == nil && wd != "" {
		return filepath.Clean(wd)
	}
	return homeClean
}

func (m *Model) resolveNewFolderCandidate(raw string) string {
	raw = strings.TrimSpace(raw)
	base := m.defaultNewFolderBase()
	if raw == "" {
		if base == "" {
			return ""
		}
		short := shortenPath(base)
		if !strings.HasSuffix(short, string(filepath.Separator)) {
			short += string(filepath.Separator)
		}
		return short
	}
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "~") {
		return raw
	}
	if base == "" {
		return raw
	}
	return shortenPath(filepath.Join(base, raw))
}

func (m *Model) openNewFolderSession(rawQuery string) {
	m.catalogFolderFocus = false
	m.catalogFolderQuery = nil
	m.openNewTaskModal(false, "", "")
	candidate := m.resolveNewFolderCandidate(rawQuery)
	m.newCwd = []rune(candidate)
	if strings.TrimSpace(rawQuery) == "" {
		// Jump straight to Dir field so user can immediately type the new folder name/path.
		m.newField = 4
	} else {
		// Dir is already prefilled from their typed query; land on Harness so Enter starts immediately.
		m.newField = 0
	}
}

type folderTab struct {
	Cwd      string // "" means All projects
	Label    string
	Count    int
	YourTurn int
	Unread   int
	Working  int
	Latest   time.Time
	Pinned   bool
}

type folderTabHit struct {
	xStart int
	xEnd   int
	cwd    string
}

func sessionKeyFor(harness core.Harness, nativeID, taskID string) string {
	if nativeID != "" {
		return string(harness) + ":" + nativeID
	}
	if taskID != "" {
		return "task:" + taskID
	}
	return ""
}

func (m *Model) peekActive() bool {
	return m.showPeek && m.width >= 116
}

func (m *Model) catalogListWidth() int {
	if !m.peekActive() {
		return m.width
	}
	w := (m.width * 52) / 100
	if w < 56 {
		w = 56
	}
	if m.width-w-1 < 44 {
		w = m.width - 45
	}
	return max(40, w)
}

// projectRootForTab rolls ephemeral worktrees (~/.dxh/worktrees/..., .claude/worktrees/...,
// .dxh/worktrees/...) and Codex scratch date folders (~/Documents/Codex/2026-...) into their
// logical project root so the top-level Project Tab Bar stays clean and focused on real projects.
func projectRootForTab(cwd string) string {
	dir := strings.TrimSpace(cwd)
	if dir == "" {
		return ""
	}
	if dir == catalogTabRemoteForks || isIsolatedRemoteForkPath(dir) {
		return catalogTabRemoteForks
	}
	dir = filepath.Clean(dir)
	if wtRoot := outsideForkWorktreeRoot(dir); wtRoot != "" {
		if tab := resolveOutsideForkTab(wtRoot); tab != "" {
			return tab
		}
		// Never fall through to the legacy "/.dxh/worktrees" marker (which would return $HOME).
		return wtRoot
	}
	for _, marker := range []string{
		string(filepath.Separator) + ".claude" + string(filepath.Separator) + "worktrees",
		string(filepath.Separator) + ".dxh" + string(filepath.Separator) + "worktrees",
	} {
		if idx := strings.Index(dir, marker); idx > 0 {
			return filepath.Clean(dir[:idx])
		}
	}
	// Roll ~/Documents/Codex/<date>/<slug> scratch directories into a single "Codex" tab.
	if idx := strings.Index(dir, "/Documents/Codex/"); idx > 0 {
		return filepath.Clean(dir[:idx+len("/Documents/Codex")])
	}
	return dir
}

// buildFolderTabs computes top-level project tabs with pinned folders fixed first
// (in pin order, never jumping on background activity) followed by unpinned folders
// sorted deterministically by most recent message activity.
// Parked briefs and Notes live in their own dedicated tab at the end so project tabs stay 100% sessions.
// Sessions in archived folders roll into a final "Archived" tab instead of their own folder tab
// (and stay out of All, except ones waiting on your input).
func buildFolderTabs(entries []catalogEntry, pinned, archived map[string]time.Time) []folderTab {
	type agg struct {
		cwd      string
		count    int
		yourTurn int
		unread   int
		working  int
		latest   time.Time
		pinned   bool
		pinnedAt time.Time
	}
	byCwd := make(map[string]*agg)
	allTab := folderTab{Cwd: "", Label: "All"}
	var parkCount, noteCount int
	var latestParked time.Time
	remoteTab := folderTab{Cwd: catalogTabRemoteForks, Label: "⑂ Remote"}
	archTab := folderTab{Cwd: catalogTabArchived, Label: "⊘ Archived"}

	for _, e := range entries {
		if e.Parked != nil {
			if e.Parked.Kind == "note" {
				noteCount++
			} else {
				parkCount++
			}
			if e.UpdatedAt.After(latestParked) {
				latestParked = e.UpdatedAt
			}
			continue
		}
		if inArchivedFolder(e.Cwd, archived) {
			// The Archived tab stays quiet (no ▲/working badges); what truly needs you
			// still surfaces in All below.
			archTab.Count++
			if e.UpdatedAt.After(archTab.Latest) {
				archTab.Latest = e.UpdatedAt
			}
			if e.Status == core.StateNeedsInput {
				// Still surfaced in All so blocked work is never silently hidden.
				allTab.Count++
				allTab.YourTurn++
			}
			continue
		}
		allTab.Count++
		// A sub-agent's unread and working don't light up badges: they're not the user's own
		// sessions. What needs the user (▲) still counts.
		isUnread := e.Unread && !e.YourTurn && !e.Working && e.ParentTaskID == ""
		isWorking := e.Working && e.ParentTaskID == ""
		if e.YourTurn {
			allTab.YourTurn++
		}
		if isUnread {
			allTab.Unread++
		}
		if isWorking {
			allTab.Working++
		}
		dir := catalogTabDir(e)
		if dir == catalogTabRemoteForks {
			remoteTab.Count++
			if e.YourTurn {
				remoteTab.YourTurn++
			}
			if isUnread {
				remoteTab.Unread++
			}
			if isWorking {
				remoteTab.Working++
			}
			if e.UpdatedAt.After(remoteTab.Latest) {
				remoteTab.Latest = e.UpdatedAt
			}
			continue
		}
		a, ok := byCwd[dir]
		if !ok {
			pinAt, isPin := pinned[dir]
			a = &agg{cwd: dir, pinned: isPin, pinnedAt: pinAt}
			byCwd[dir] = a
		}
		a.count++
		if e.YourTurn {
			a.yourTurn++
		}
		if isUnread {
			a.unread++
		}
		if isWorking {
			a.working++
		}
		if e.UpdatedAt.After(a.latest) {
			a.latest = e.UpdatedAt
		}
	}

	var list []*agg
	for _, a := range byCwd {
		list = append(list, a)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].pinned != list[j].pinned {
			return list[i].pinned
		}
		if list[i].pinned {
			if !list[i].pinnedAt.Equal(list[j].pinnedAt) {
				return list[i].pinnedAt.Before(list[j].pinnedAt)
			}
			return list[i].cwd < list[j].cwd
		}
		if !list[i].latest.Equal(list[j].latest) {
			return list[i].latest.After(list[j].latest)
		}
		if list[i].count != list[j].count {
			return list[i].count > list[j].count
		}
		return list[i].cwd < list[j].cwd
	})

	// Compute crisp project basenames, disambiguating collisions with parent/base.
	baseCounts := make(map[string]int)
	baseFor := func(p string) string {
		if p == "" {
			return "(no folder)"
		}
		short := shortenPath(p)
		if short == "~" || short == "/" {
			return short
		}
		return filepath.Base(short)
	}
	for _, a := range list {
		baseCounts[baseFor(a.cwd)]++
	}

	tabs := make([]folderTab, 0, len(list)+3)
	totalBuckets := len(list)
	if remoteTab.Count > 0 {
		totalBuckets++
	}
	if totalBuckets > 1 {
		tabs = append(tabs, allTab)
	}
	for _, a := range list {
		lbl := baseFor(a.cwd)
		if baseCounts[lbl] > 1 && a.cwd != "" {
			parent := filepath.Base(filepath.Dir(a.cwd))
			if parent != "" && parent != "." && parent != "/" {
				lbl = parent + "/" + lbl
			}
		}
		tabs = append(tabs, folderTab{
			Cwd:      a.cwd,
			Label:    lbl,
			Count:    a.count,
			YourTurn: a.yourTurn,
			Unread:   a.unread,
			Working:  a.working,
			Latest:   a.latest,
			Pinned:   a.pinned,
		})
	}
	if remoteTab.Count > 0 {
		tabs = append(tabs, remoteTab)
	}
	if totalNotes := parkCount + noteCount; totalNotes > 0 {
		lbl := "❖ Notes & Parked"
		switch {
		case parkCount > 0 && noteCount == 0:
			lbl = "❖ Parked"
		case noteCount > 0 && parkCount == 0:
			lbl = "✎ Notes"
		}
		tabs = append(tabs, folderTab{
			Cwd:    catalogTabNotes,
			Label:  lbl,
			Count:  totalNotes,
			Latest: latestParked,
		})
	}
	if archTab.Count > 0 {
		tabs = append(tabs, archTab)
	}
	return tabs
}

// filterFolderTabs filters folder tabs by query (case-insensitive) while ranking
// label prefix matches > label substring > path substring > fuzzy subsequence matches,
// preserving stable pinned/recent order within each tier.
func filterFolderTabs(tabs []folderTab, query string) []folderTab {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return tabs
	}
	var tierPrefix, tierSub, tierPath, tierFuzzy []folderTab
	for _, t := range tabs {
		lbl := strings.ToLower(t.Label)
		shortPath := strings.ToLower(shortenPath(t.Cwd))
		rawPath := strings.ToLower(t.Cwd)
		switch {
		case strings.HasPrefix(lbl, q):
			tierPrefix = append(tierPrefix, t)
		case strings.Contains(lbl, q):
			tierSub = append(tierSub, t)
		case t.Cwd != "" && !isVirtualFolderTab(t.Cwd) && (strings.Contains(shortPath, q) || strings.Contains(rawPath, q)):
			tierPath = append(tierPath, t)
		case fuzzySubseqMatch(lbl, q):
			tierFuzzy = append(tierFuzzy, t)
		}
	}
	out := make([]folderTab, 0, len(tierPrefix)+len(tierSub)+len(tierPath)+len(tierFuzzy))
	out = append(out, tierPrefix...)
	out = append(out, tierSub...)
	out = append(out, tierPath...)
	out = append(out, tierFuzzy...)
	return out
}

func fuzzySubseqMatch(haystack, needle string) bool {
	if needle == "" {
		return true
	}
	nRunes := []rune(needle)
	ni := 0
	for _, r := range haystack {
		if r == nRunes[ni] {
			ni++
			if ni == len(nRunes) {
				return true
			}
		}
	}
	return false
}

// renderFolderBar renders the top-level project/folder filter strip and records click hitboxes.
func (m *Model) renderFolderBar(tabs []folderTab, width int, spin string) string {
	var hits []folderTabHit
	var out strings.Builder
	if m.catalogFolderFocus {
		out.WriteString(styleSelectBar.Render("▌"))
	} else {
		out.WriteString(" ")
	}
	col := 1

	// When typing to filter folders on the folder bar, show an inline query pill and filter tabs live.
	if m.catalogFolderFocus && len(m.catalogFolderQuery) > 0 {
		qText := truncateDisplay(string(m.catalogFolderQuery), max(4, min(20, width/3)))
		pill := stylePromptCaret.Render(" ⌕ ") + styleBold.Render(qText) + styleStreamCur.Render("▍") + " " + styleDivider.Render("│") + " "
		if col+lipgloss.Width(pill) < width {
			out.WriteString(pill)
			col += lipgloss.Width(pill)
		}
		tabs = filterFolderTabs(tabs, string(m.catalogFolderQuery))
		if len(tabs) == 0 {
			m.folderTabHits = nil
			rem := width - col
			if rem > 4 {
				if m.catalogFolderHistory.loading {
					out.WriteString(styleMuted.Render(truncateDisplay("Searching older folders…", rem-1)))
				} else {
					cand := m.resolveNewFolderCandidate(string(m.catalogFolderQuery))
					hint := fmt.Sprintf("+ Enter to create %s", cand)
					out.WriteString(styleToolOK.Render(truncateDisplay(hint, rem-1)))
				}
			}
			return out.String()
		}
	}

	// Reserve room for the global Topics tab when project tabs overflow.
	var topicsTab folderTab
	if width >= 24 && len(m.catalogFolderQuery) == 0 && len(tabs) > 0 && tabs[len(tabs)-1].Cwd == catalogTabTopics {
		topicsTab = tabs[len(tabs)-1]
		tabs = tabs[:len(tabs)-1]
	}
	topicsSelected := topicsTab.Cwd != "" && m.catalogFolder == catalogTabTopics
	// Ensure active tab matches the current filter (falling back cleanly to All if none).
	activeIdx := -1
	for i, t := range tabs {
		if t.Cwd == m.catalogFolder {
			activeIdx = i
			break
		}
	}
	if activeIdx < 0 && len(tabs) > 0 {
		// If searching across all projects (or current folder has no matches for provider filter), highlight All (or last session tab).
		for i, t := range tabs {
			if t.Cwd == "" {
				activeIdx = i
				break
			}
		}
		if activeIdx < 0 {
			activeIdx = len(tabs) - 1
		}
	}

	renderBadges := func(t folderTab, bg *lipgloss.AdaptiveColor) string {
		if t.Cwd == "" {
			return ""
		}
		applyBg := func(st lipgloss.Style) lipgloss.Style {
			if bg != nil {
				return st.Background(*bg)
			}
			return st
		}
		sp := " "
		if bg != nil {
			sp = lipgloss.NewStyle().Background(*bg).Render(" ")
		}
		var parts []string
		if t.YourTurn > 0 {
			parts = append(parts, applyBg(styleWarnBadge).Render(fmt.Sprintf("▲%d", t.YourTurn)))
		}
		if t.Unread > 0 {
			parts = append(parts, applyBg(styleUnreadBadge).Render(fmt.Sprintf("•%d", t.Unread)))
		}
		if t.Working > 0 {
			parts = append(parts, applyBg(styleRunBadge).Render(fmt.Sprintf("%s%d", spin, t.Working)))
		}
		if len(parts) == 0 {
			return ""
		}
		return sp + strings.Join(parts, sp)
	}

	renderOne := func(t folderTab, active bool) string {
		text := t.Label
		if t.Cwd == "" {
			text = fmt.Sprintf("All (%d)", t.Count)
			if m.catalogFilterH != "" {
				text = fmt.Sprintf("All (%d %s)", t.Count, m.catalogFilterH) // the count is one harness's
			}
		} else if isVirtualFolderTab(t.Cwd) && t.Cwd != catalogTabTopics {
			text = fmt.Sprintf("%s (%d)", t.Label, t.Count)
		} else {
			text = truncateMiddle(text, 18)
		}
		if active {
			if m.catalogFolderFocus {
				bgColor := colorSelectBg
				sp := lipgloss.NewStyle().Background(bgColor).Render(" ")
				labelStyle := lipgloss.NewStyle().Background(bgColor).Foreground(colorAccent).Bold(true)
				arrStyle := lipgloss.NewStyle().Background(bgColor).Foreground(colorAccent)
				label := labelStyle.Render(text)
				if t.Pinned {
					label = styleWarnBadge.Background(bgColor).Render("★") + sp + label
				}
				label = arrStyle.Render("‹") + sp + label + sp + arrStyle.Render("›")
				return sp + label + renderBadges(t, &bgColor) + sp
			}
			bgColor := colorPillBg
			labelStyle := lipgloss.NewStyle().Background(bgColor).Bold(true).Foreground(colorAccent)
			sp := lipgloss.NewStyle().Background(bgColor).Render(" ")
			label := labelStyle.Render(text)
			if t.Pinned {
				label = styleWarnBadge.Background(bgColor).Render("★") + sp + label
			}
			return sp + label + renderBadges(t, &bgColor) + sp
		}
		pinPrefix := ""
		if t.Pinned {
			pinPrefix = styleWarnBadge.Render("★") + " "
		}
		return " " + pinPrefix + styleMuted.Render(text) + renderBadges(t, nil) + " "
	}

	// Expand outward from activeIdx so stepping ←/→ always reveals immediate neighbors.
	order := make([]int, 0, len(tabs))
	if activeIdx >= 0 && activeIdx < len(tabs) {
		order = append(order, activeIdx)
		for dist := 1; len(order) < len(tabs); dist++ {
			if activeIdx-dist >= 0 {
				order = append(order, activeIdx-dist)
			}
			if activeIdx+dist < len(tabs) {
				order = append(order, activeIdx+dist)
			}
		}
	} else {
		for i := range tabs {
			order = append(order, i)
		}
	}

	sep := styleDivider.Render("│")
	sepW := lipgloss.Width(sep)
	var topicsSeg string
	if topicsTab.Cwd != "" {
		topicsSeg = renderOne(topicsTab, topicsSelected)
		width -= sepW + lipgloss.Width(topicsSeg)
	}

	var fitIndices []int
	usedW := col
	const overflowReserve = 16 // room for "+N ›" and clickable "+" new-folder pill
	// Once a tab doesn't fit on one side, stop on that side so visible tabs stay contiguous
	// (a shorter tab further out must not hide a wider neighbour without a "+N ›" cue).
	blockedLeft, blockedRight := false, false
	for _, idx := range order {
		if (idx < activeIdx && blockedLeft) || (idx > activeIdx && blockedRight) {
			continue
		}
		seg := renderOne(tabs[idx], idx == activeIdx && !topicsSelected)
		extra := lipgloss.Width(seg)
		if len(fitIndices) > 0 {
			extra += sepW
		}
		if usedW+extra+overflowReserve > width && len(fitIndices) > 0 {
			if idx < activeIdx {
				blockedLeft = true
			} else {
				blockedRight = true
			}
			continue
		}
		fitIndices = append(fitIndices, idx)
		usedW += extra
	}
	sort.Ints(fitIndices)

	hiddenLeft := 0
	hiddenRight := 0
	if len(fitIndices) > 0 {
		hiddenLeft = fitIndices[0]
		hiddenRight = len(tabs) - 1 - fitIndices[len(fitIndices)-1]
	}

	navArrowStyle := styleDim
	if m.catalogFolderFocus {
		navArrowStyle = stylePromptCaret
	}
	if hiddenLeft > 0 && col+3 < width {
		lInd := navArrowStyle.Render("‹") + " "
		out.WriteString(lInd)
		col += lipgloss.Width(lInd)
	}

	for i, idx := range fitIndices {
		if i > 0 {
			if col+sepW > width {
				break
			}
			out.WriteString(sep)
			col += sepW
		}
		t := tabs[idx]
		seg := renderOne(t, idx == activeIdx && !topicsSelected)
		sw := lipgloss.Width(seg)
		if col+sw > width {
			break
		}
		hits = append(hits, folderTabHit{xStart: col, xEnd: col + sw - 1, cwd: t.Cwd})
		out.WriteString(seg)
		col += sw
	}
	if hiddenRight > 0 {
		rInd := sep + " " + navArrowStyle.Render(fmt.Sprintf("+%d ›", hiddenRight))
		if col+lipgloss.Width(rInd) <= width {
			out.WriteString(rInd)
			col += lipgloss.Width(rInd)
		} else if shortInd := " " + navArrowStyle.Render("›"); col+lipgloss.Width(shortInd) <= width {
			out.WriteString(shortInd)
			col += lipgloss.Width(shortInd)
		}
	}
	// Compact clickable "+" pill on the folder bar to create a new folder & start a session there.
	plusStyle := styleDim
	if m.catalogFolderFocus {
		plusStyle = styleRunBadge
	}
	plusSeg := " " + plusStyle.Render("+") + " "
	plusW := lipgloss.Width(plusSeg)
	if len(fitIndices) > 0 && col+sepW+plusW <= width {
		out.WriteString(sep)
		col += sepW
		hits = append(hits, folderTabHit{xStart: col, xEnd: col + plusW - 1, cwd: catalogTabNewFolder})
		out.WriteString(plusSeg)
		col += plusW
	} else if len(fitIndices) == 0 && col+plusW <= width {
		hits = append(hits, folderTabHit{xStart: col, xEnd: col + plusW - 1, cwd: catalogTabNewFolder})
		out.WriteString(plusSeg)
		col += plusW
	}
	if topicsSeg != "" {
		out.WriteString(strings.Repeat(" ", max(0, width-col)))
		out.WriteString(sep)
		out.WriteString(topicsSeg)
		x := width + sepW
		hits = append(hits, folderTabHit{xStart: x, xEnd: x + lipgloss.Width(topicsSeg) - 1, cwd: topicsTab.Cwd})
	}
	m.folderTabHits = hits
	return out.String()
}

// ensurePeekCmd returns an async tea.Cmd to load PeekData for entry if not yet freshly cached.
func (m *Model) ensurePeekCmd(e catalogEntry) tea.Cmd {
	if !m.peekActive() || e.SessionKey == "" || e.Parked != nil || e.isToggleRow() {
		return nil
	}
	if cached, ok := m.peekCache[e.SessionKey]; ok {
		// Cache stays fresh until the session's UpdatedAt advances.
		if !e.UpdatedAt.After(cached.UpdatedAt.Add(time.Second)) {
			return nil
		}
	}
	if m.peekPending[e.SessionKey] {
		return nil
	}
	// If already a loaded dxh task with timeline content in memory, seed cache immediately for non-agy/non-stale cases.
	if e.TaskID != "" && (e.LastAssistant != "" || e.LastUser != "") && e.Harness != core.HarnessAgy {
		m.peekCache[e.SessionKey] = discover.PeekData{
			Model:            e.Model,
			Effort:           e.Effort,
			Steps:            e.Steps,
			Subagents:        e.Subagents,
			RunningSubagents: e.RunningSubagents,
			LastUser:         e.LastUser,
			LastAssistant:    e.LastAssistant,
			NeedsReply:       e.NeedsReply,
			Summary:          e.Summary,
			UpdatedAt:        e.UpdatedAt,
		}
		return nil
	}

	m.peekPending[e.SessionKey] = true
	key := e.SessionKey
	sess := discover.Session{
		Harness:   e.Harness,
		SessionID: e.NativeID,
		Cwd:       e.Cwd,
		Status:    string(e.Status),
		Model:     e.Model,
		Effort:    e.Effort,
	}
	if e.Discovered != nil {
		sess.Transcript = e.Discovered.Transcript
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		data := discover.PeekSession(ctx, sess)
		if data.UpdatedAt.IsZero() {
			data.UpdatedAt = e.UpdatedAt
		}
		return peekLoadedMsg{key: key, data: data}
	}
}

// renderPeekPane renders the calm right-hand Live Peek preview for the selected Catalog session.
func (m *Model) renderPeekPane(e *catalogEntry, width, height int, spin string) []string {
	out := make([]string, 0, height)
	if e == nil {
		out = append(out, "", "  "+styleDim.Render("Select a session to preview"))
		for len(out) < height {
			out = append(out, "")
		}
		return out
	}

	if e.isToggleRow() {
		title := "Older sessions (>3 days)"
		desc := "Idle sessions untouched for more than 3 days are hidden by default to keep your inbox focused."
		action := "Press Enter (or m) to load them."
		if e.LoadMoreOlder < 0 {
			action = "Press Enter (or m) to hide them again."
		}
		if e.SubagentsMore != 0 {
			title = "More sub-agents"
			desc = fmt.Sprintf("SUB-AGENTS shows every working sub-agent and fills up to %d rows with the newest others, so the list stays short.", catalogSubagentCap)
			action = "Press Enter to show them all."
			if e.SubagentsMore < 0 {
				action = "Press Enter to show fewer."
			}
		}
		out = append(out,
			"",
			"  "+styleDrawerTitle.Render(title),
			"",
		)
		for _, ln := range wrapPlain(desc, max(16, width-4)) {
			out = append(out, "  "+styleMuted.Render(ln))
		}
		out = append(out, "", "  "+styleDim.Render(truncateDisplay(action, max(12, width-4))))
		for len(out) < height {
			out = append(out, "")
		}
		return out
	}

	if e.Parked != nil {
		return m.renderParkedPeekPane(*e.Parked, width, height)
	}

	// Merge cached PeekData with in-memory entry fields so the pane updates immediately.
	peek := discover.PeekData{
		Model:            e.Model,
		Effort:           e.Effort,
		Steps:            e.Steps,
		Subagents:        e.Subagents,
		RunningSubagents: e.RunningSubagents,
		LastUser:         e.LastUser,
		LastAssistant:    e.LastAssistant,
		NeedsReply:       e.NeedsReply,
		Summary:          e.Summary,
	}
	if cached, ok := m.peekCache[e.SessionKey]; ok {
		if cached.Model != "" {
			peek.Model = cached.Model
		}
		if cached.Effort != "" {
			peek.Effort = cached.Effort
		}
		if len(cached.Steps) > 0 {
			peek.Steps = cached.Steps
		}
		if len(cached.Subagents) > 0 {
			peek.Subagents = cached.Subagents
			peek.RunningSubagents = cached.RunningSubagents
		}
		// Merge (LastUser, LastAssistant) atomically so a stale cached answer from turn N-1
		// can never be paired underneath a newer in-memory user prompt from turn N.
		if cached.LastUser != "" || cached.LastAssistant != "" {
			useCachedExchange := (peek.LastUser == "" && peek.LastAssistant == "") ||
				(!cached.UpdatedAt.IsZero() && cached.UpdatedAt.After(e.UpdatedAt)) ||
				(cached.LastUser == peek.LastUser && cached.LastAssistant != "" && peek.LastAssistant == "")
			if useCachedExchange {
				peek.LastUser = cached.LastUser
				peek.LastAssistant = cached.LastAssistant
			}
		}
	}

	innerW := max(20, width-4)

	// 1. Title + model/effort header
	titleLine := "  " + styleHeaderTitle.Render(truncateDisplay(e.Title, innerW))
	out = append(out, titleLine)

	baseModel, eff := discover.SplitModelEffort(peek.Model, peek.Effort)
	metaParts := []string{harnessStyle(e.Harness).Render(harnessDisplayName(e.Harness))}
	if baseModel != "" {
		metaParts = append(metaParts, styleMuted.Render(truncateDisplay(baseModel, min(24, max(10, innerW-16)))))
	}
	if eff != "" {
		metaParts = append(metaParts, styleMuted.Render(eff))
	}
	if age := relativeAge(e.UpdatedAt); age != "" {
		metaParts = append(metaParts, styleMuted.Render(age))
	}
	out = append(out, "  "+strings.Join(metaParts, styleDim.Render(" · ")))

	// 2. Status + folder (carefully bounded to innerW so narrow Peek panes never overflow)
	withHint := func(badge, hint string) string {
		if lipgloss.Width(badge)+lipgloss.Width(hint) <= innerW {
			return badge + hint
		}
		return badge
	}
	var statusBadge string
	switch {
	case e.Status == core.StateNeedsInput:
		statusBadge = styleWarnBadge.Render("▲ Needs approval / input")
	case e.Working:
		elSuffix := ""
		if !e.RunningSince.IsZero() {
			elSuffix = " · " + formatElapsed(e.RunningSince, time.Now())
		}
		if peek.RunningSubagents > 0 {
			noun := "subagents"
			if peek.RunningSubagents == 1 {
				noun = "subagent"
			}
			statusBadge = styleRunBadge.Render(fmt.Sprintf("%s %d %s active%s", spin, peek.RunningSubagents, noun, elSuffix))
		} else {
			statusBadge = styleRunBadge.Render(spin + " Working…" + elSuffix)
		}
	case e.Failed:
		statusBadge = withHint(styleErrBadge.Render("✗ Turn failed"), styleDim.Render("  (Space seen)"))
	case e.NeedsReply:
		statusBadge = withHint(styleAskBadge.Render("? Waiting on your reply"), styleDim.Render("  (Space seen)"))
	case e.Unread:
		statusBadge = withHint(styleUnreadBadge.Render("● New activity"), styleDim.Render("  (Space mark seen)"))
	case e.Status == core.StateError:
		statusBadge = styleErrBadge.Render("✗ Last turn failed")
	case e.Pinned:
		statusBadge = withHint(stylePinBadge.Render("★ Pinned"), styleDim.Render("  (* unpin)"))
	default:
		statusBadge = styleDim.Render("○ Idle")
	}
	if pinnedButLouder := e.Pinned && (e.Status == core.StateNeedsInput || e.Working || e.Failed || e.NeedsReply || e.Unread || e.Status == core.StateError); pinnedButLouder {
		if w := lipgloss.Width(statusBadge); w+2 <= innerW {
			statusBadge = stylePinBadge.Render("★") + " " + statusBadge
		}
	}
	out = append(out, "  "+statusBadge)
	if folder := shortenPath(e.Cwd); folder != "" {
		out = append(out, "  "+styleDim.Render(truncateLeft(folder, innerW)))
	}
	out = append(out, "  "+styleDivider.Render(strings.Repeat("─", innerW)))

	// 3. Steps checklist (if active or present)
	if len(peek.Steps) > 0 {
		doneCount := 0
		for _, sp := range peek.Steps {
			if sp.Status == "done" {
				doneCount++
			}
		}
		out = append(out, "  "+styleSectionHead.Render(fmt.Sprintf("STEPS (%d/%d)", doneCount, len(peek.Steps))))
		maxSteps := min(len(peek.Steps), 5)
		for _, sp := range peek.Steps[:maxSteps] {
			var g, lbl string
			switch sp.Status {
			case "done":
				g = styleToolOK.Render("✓")
				lbl = styleMuted.Render(truncateDisplay(sp.Title, innerW-3))
			case "in_progress":
				g = styleWarnBadge.Render("●")
				lbl = styleWarnBadge.Render(truncateDisplay(sp.Title, innerW-3))
			default:
				g = styleDim.Render("○")
				lbl = styleDim.Render(truncateDisplay(sp.Title, innerW-3))
			}
			out = append(out, "  "+g+" "+lbl)
		}
		if len(peek.Steps) > maxSteps {
			out = append(out, "  "+styleDim.Render(fmt.Sprintf("  +%d more steps", len(peek.Steps)-maxSteps)))
		}
		out = append(out, "")
	}

	// 4. Subagents (only shown while actively running; done subagents stay hidden)
	if len(peek.Subagents) > 0 && shouldShowSubagents(peek.Subagents) {
		var runningSubs []core.SubagentInfo
		for _, sa := range peek.Subagents {
			if sa.Status == "running" {
				runningSubs = append(runningSubs, sa)
			}
		}
		out = append(out, "  "+styleSectionHead.Render(fmt.Sprintf("SUBAGENTS (%d active)", len(runningSubs))))
		maxSubs := min(len(runningSubs), 4)
		for _, sa := range runningSubs[:maxSubs] {
			row := "  " + styleRunBadge.Render(spin) + " " + styleText.Render(truncateDisplay(sa.Role, max(10, innerW/2)))
			if act := formatCompactActivity(sa.Activity); act != "" {
				rem := width - lipgloss.Width(row) - 4
				if rem >= 8 {
					row += styleDim.Render(" · ") + styleDim.Render(truncateDisplay(act, rem))
				}
			}
			out = append(out, row)
		}
		out = append(out, "")
	}

	// 4½. The topics this session is part of (from the running Topics list).
	if topics := m.sessionTopics(e.SessionKey, 3); len(topics) > 0 {
		head := "  " + styleSectionHead.Render("TOPICS")
		if m.topicsBehind(*e) {
			note := " · it has moved on since; open Topics to update"
			if lipgloss.Width("TOPICS"+note) > innerW {
				note = " · moved on since"
			}
			head += styleDim.Render(note)
		}
		out = append(out, head)
		for _, item := range topics {
			badge := topicBadge(item.Status).Render("[" + item.Status + "]")
			out = append(out, "  "+badge+" "+styleText.Render(truncateDisplay(item.Topic, max(8, innerW-lipgloss.Width(badge)-1))))
		}
		out = append(out, "")
	}

	// 5. Last Exchange (fills remaining vertical space cleanly)
	if m.peekPending[e.SessionKey] && peek.LastUser == "" && peek.LastAssistant == "" {
		out = append(out, "  "+styleRunBadge.Render(spin)+" "+styleDim.Render("Loading preview…"))
	} else if peek.LastUser != "" || peek.LastAssistant != "" {
		out = append(out, "  "+styleSectionHead.Render("LAST EXCHANGE"))
		if peek.LastUser != "" {
			uLines := wrapPlain(peek.LastUser, innerW-2)
			if len(uLines) > 3 {
				uLines = append(uLines[:2], truncateDisplay(uLines[2], innerW-4)+"…")
			}
			out = append(out, "  "+styleUserBar.Render("┃")+" "+styleUserLabel.Render("You"))
			for _, ln := range uLines {
				out = append(out, "  "+styleUserBar.Render("┃")+" "+styleText.Render(ln))
			}
			out = append(out, "")
		}
		if peek.LastAssistant != "" {
			out = append(out, "  "+harnessStyle(e.Harness).Render(harnessDisplayName(e.Harness)))
			remHeight := height - len(out) - 1
			if remHeight > 0 {
				rendered := renderMarkdownProse(peek.LastAssistant, max(16, innerW-2))
				if len(rendered) > remHeight {
					rendered = rendered[:remHeight]
				}
				out = append(out, rendered...)
			}
		} else if peek.LastUser != "" {
			out = append(out, "  "+harnessStyle(e.Harness).Render(harnessDisplayName(e.Harness)))
			if e.Working {
				note := "Working on reply…"
				if act := formatCompactActivity(e.Activity); act != "" && act != "running" && act != "Idle" && act != "Ready" {
					note = act
				}
				out = append(out, "  "+styleRunBadge.Render(spin)+" "+styleMuted.Render(truncateDisplay(note, max(12, innerW-3))))
			} else {
				out = append(out, "  "+styleDim.Render("(No reply yet)"))
			}
		}
	} else {
		out = append(out, "  "+styleDim.Render(truncateDisplay("(No turns yet — Enter to open)", innerW)))
	}

	if len(out) > height {
		out = out[:height]
	}
	for len(out) < height {
		out = append(out, "")
	}
	return out
}

func (m *Model) renderParkedPeekPane(p core.ParkedItem, width, height int) []string {
	out := make([]string, 0, height)
	innerW := max(20, width-4)

	out = append(out, "  "+styleRunBadge.Render(parkedItemGlyph(p))+" "+styleHeaderTitle.Render(truncateDisplay(p.Title, max(10, innerW-2))))

	var metaParts []string
	if p.SourceHarness != "" {
		metaParts = append(metaParts, styleDim.Render("from ")+harnessStyle(p.SourceHarness).Render(string(p.SourceHarness)))
	}
	if p.Branch != "" {
		metaParts = append(metaParts, styleMuted.Render(truncateDisplay(p.Branch, 20)))
	}
	if age := relativeAge(p.UpdatedAt); age != "" {
		metaParts = append(metaParts, styleMuted.Render(age))
	}
	if len(metaParts) > 0 {
		out = append(out, "  "+strings.Join(metaParts, styleDim.Render(" · ")))
	}

	actionHint := styleKeyHint.Render("Enter") + styleMuted.Render(" delegate  ") + styleKeyHint.Render("x") + styleMuted.Render(" remove")
	if p.SourceTaskID != "" {
		extra := "  " + styleKeyHint.Render("o") + styleMuted.Render(" source")
		if lipgloss.Width(actionHint)+lipgloss.Width(extra) <= innerW {
			actionHint += extra
		}
	}
	out = append(out, "  "+actionHint)

	if p.FilePath != "" {
		out = append(out, "  "+styleDim.Render(truncateLeft(shortenPath(p.FilePath), innerW)))
	} else if folder := shortenPath(p.Cwd); folder != "" {
		out = append(out, "  "+styleDim.Render(truncateLeft(folder, innerW)))
	}
	out = append(out, "  "+styleDivider.Render(strings.Repeat("─", innerW)))

	remHeight := height - len(out)
	if remHeight > 0 && strings.TrimSpace(p.Content) != "" {
		rendered := renderMarkdownProse(p.Content, max(16, innerW-2))
		if len(rendered) > remHeight {
			rendered = rendered[:remHeight]
		}
		out = append(out, rendered...)
	}

	if len(out) > height {
		out = out[:height]
	}
	for len(out) < height {
		out = append(out, "")
	}
	return out
}
