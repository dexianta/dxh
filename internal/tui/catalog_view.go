package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
)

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
		m.setToast("⊘ Archived folder: " + label + " · restore from the ⊘ Archived tab (H)")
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
		e.Working = e.Status == core.StateRunning || e.RunningSubagents > 0 || e.Supervised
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

	for _, s := range snaps {
		if checkLocalScratch && expiredCatalogScratch(s.Task.Cwd) {
			continue
		}
		ts := s.LastMessageAt
		if ts.IsZero() {
			ts = s.Task.UpdatedAt
		}
		title := s.Task.Name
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
		if s.Supervision.On() {
			e.SupervisedBy, e.Supervised = s.Supervision.Harness, s.Supervision.Busy()
		}
		if s.ProjectRoot != "" && s.ProjectRoot != filepath.Clean(s.Task.Cwd) {
			e.Project = s.ProjectRoot
		}
		if p, ok := subagentParent[s.Task.ID]; ok {
			e.ParentTaskID, e.ParentName, e.ParentRootCwd = s.Task.ParentTaskID, p.Name, p.RootCwd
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
			Label:   "NEEDS YOU",
			Kind:    "your_turn",
			Pinned:  true,
			Entries: yourTurn,
		})
	}
	if len(unread) > 0 {
		groups = append(groups, catalogGroup{
			Label:   "UNREAD",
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
	m.closeVoice()
	m.mode = modeCatalog
	m.catalogHostPicker = false
	m.catalogAsking = false
	m.blurHQSide()
	m.blurHQSide()
	rootID := m.activeThreadRootID()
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
	if !found && rootID != "" {
		for i, e := range flat {
			if e.TaskID == rootID {
				m.catalogCursor = i
				break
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

func (m *Model) viewCatalog() string {
	if m.catalogHostPicker {
		return m.viewCatalogHostPicker()
	}
	m.briefDrawn, m.briefRoom = false, false // until this frame has room for the brief pane, and draws it
	spin := m.spinTick()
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
			full:  stateIcon(spinBlocked, nil) + styleWarnBadge.Render(fmt.Sprintf(" %d %s", yourTurnCount, needsYouWord(yourTurnCount))),
			short: stateIcon(spinBlocked, nil) + styleWarnBadge.Render(" "+strconv.Itoa(yourTurnCount)),
			keep:  true,
		})
	}
	if unreadCount > 0 {
		rightParts = append(rightParts, headerPart{
			full:  stateIcon(spinUnread, nil) + styleUnreadBadge.Render(fmt.Sprintf(" %d unread", unreadCount)),
			short: stateIcon(spinUnread, nil) + styleUnreadBadge.Render(" "+strconv.Itoa(unreadCount)),
		})
	}
	if workingCount > 0 {
		rightParts = append(rightParts, headerPart{
			full:  renderSpinner(spin, "working") + styleRunBadge.Render(fmt.Sprintf(" %d working", workingCount)),
			short: renderSpinner(spin, "working") + styleRunBadge.Render(" "+strconv.Itoa(workingCount)),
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
		rightParts = append(rightParts, headerPart{full: renderSpinner(spin, "scan") + styleRunBadge.Render(" scanning…"), short: renderSpinner(spin, "scan")})
	} else {
		meta := fmt.Sprintf("by:%s · %d", groupMode, len(flat))
		short := fmt.Sprintf("%d", len(flat))
		rightParts = append(rightParts, headerPart{full: styleMuted.Render(meta), short: styleMuted.Render(short)})
	}

	leftHead := " " + m.brandTitle()
	if len(m.catalogHosts) > 0 {
		status := ""
		if m.catalogHostsLoading {
			status = " " + renderSpinner(spin, "hosts")
		}
		leftHead = " " + styleBold.Render("Catalog › "+m.catalogHostLabel()) + status + styleMuted.Render("  Esc Hosts")
	}
	if lipgloss.Width(leftHead) > m.width-8 {
		leftHead = clipANSIWidth(leftHead, max(1, m.width-8))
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
		leftBody = append(leftBody, "", fmt.Sprintf("  %s %s", renderSpinner(spin, "attach"), styleMuted.Render("Attaching session & loading recent history…")))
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
				head = fmt.Sprintf("  %s %s %s", stateIcon(spinBlocked, nil), styleWarnBadge.Render(g.Label), styleDim.Render(fmt.Sprintf("(%d)", len(g.Entries))))
			case "unread":
				head = fmt.Sprintf("  %s %s %s", stateIcon(spinUnread, nil), styleUnreadBadge.Render(g.Label), styleDim.Render(fmt.Sprintf("(%d)", len(g.Entries))))
			case "working":
				head = fmt.Sprintf("  %s %s %s", renderSpinner(spin, "working"), styleRunBadge.Render(g.Label), styleDim.Render(fmt.Sprintf("(%d)", len(g.Entries))))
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
	pos := (m.spinnerIdx + spinnerLap*len(spinnerFrames)) % cycle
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
			provs = append(provs, renderSpinner(spin, string(h))+" "+styleMuted.Render(string(h)))
		case m.discoverRes.Errors[h] != "":
			provs = append(provs, styleDim.Render("· "+string(h)))
		default:
			provs = append(provs, styleToolOK.Render("✓")+" "+harnessStyle(h).Render(string(h))+styleDim.Render(fmt.Sprintf("(%d)", len(m.provSessions[h]))))
		}
	}

	line := fmt.Sprintf("  %s %s   %s   %s",
		renderSpinner(spin, "scan"),
		styleMuted.Render("Scanning"),
		bar.String(),
		strings.Join(provs, "  "),
	)
	if lipgloss.Width(line) > maxW {
		return fmt.Sprintf("  %s %s  %s", renderSpinner(spin, "scan"), styleMuted.Render("Scanning"), bar.String())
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
		maxLbl := max(10, rowWidth-lipgloss.Width(hint)-9)
		row := sp(1) + bar + sp(2) + bg(styleRunBadge).Render(arrow) + sp(1) + bg(lblStyle).Render(truncateDisplay(e.Title, maxLbl)) + bg(styleDim).Render(hint)
		if rem := rowWidth - lipgloss.Width(row); rem > 0 {
			row += sp(rem)
		}
		return []string{row}
	}

	// Inbox icon (see inbox.go), two columns: ❖ parked, error > needs you > spinner working >
	// unread > pinned > idle. A pinned row whose glyph shows something louder keeps a ★
	// marker in front of its title.
	var glyph string
	attn := entryAttention(e)
	pinMarker := false
	switch {
	case e.Parked != nil:
		glyph = bg(styleRunBadge).Render(padRightDisplay(parkedItemGlyph(*e.Parked), pixelSpinWidth))
	case attn > attnUnread:
		glyph = attentionIcon(attn, spinnerSelectBg(selected))
		pinMarker = e.Pinned
	case e.Working:
		glyph = renderSpinnerOn(spin, e.SessionKey, spinnerSelectBg(selected))
		pinMarker = e.Pinned
	case e.Status == core.StateError:
		// Seen failure: no longer blocking, but still marked (a pin shows as the ★ marker).
		glyph = stateIcon(spinError, spinnerSelectBg(selected))
		pinMarker = e.Pinned
	case attn != attnNone:
		glyph = attentionIcon(attn, spinnerSelectBg(selected))
		pinMarker = e.Pinned && attn != attnPinned
	default:
		glyph = stateIcon(spinIdle, spinnerSelectBg(selected))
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
		titleMax = max(12, rowWidth-rightW-lipgloss.Width(hCell)-12)
	case rowWidth < 90:
		titleMax = 24
	default:
		// Wide rows: the title is the flexible column, so long titles are no longer cut at ~30
		// cells while full paths sit beside them. Groups that show a last-prompt preview
		// (RECENT, folder/provider) give the title less so the preview keeps ~24 cells.
		flexible := rowWidth - rightW - lipgloss.Width(hCell) - 10
		pct := 45
		if groupKind == "your_turn" || groupKind == "unread" || groupKind == "working" || groupKind == "parked" || groupKind == "notes" || groupKind == "subagents" {
			pct = 60
		}
		titleMax = min(80, max(28, flexible*pct/100))
	}
	rawTitle := padRightDisplay(e.Title, titleMax)
	if pinMarker {
		rawTitle = padRightDisplay(e.Title, max(1, titleMax-3))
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
	if e.SupervisedBy != "" {
		tag := bg(styleMuted).Render("supervised by ") + bg(harnessStyle(e.SupervisedBy)).Render(string(e.SupervisedBy))
		if rowWidth-lipgloss.Width(left)-rightW-3 >= lipgloss.Width(tag)+2 {
			left += sp(2) + tag
		}
	}
	avail := rowWidth - lipgloss.Width(left) - rightW - 3
	// Sub-agent details include the parent session, even on narrow rows.
	showSummary := groupKind == "your_turn" || groupKind == "unread" || groupKind == "working" || groupKind == "parked" || groupKind == "notes" || e.ParentTaskID != ""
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
		if e.ParentTaskID != "" {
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
			maxSub := max(12, rowWidth-9)
			subText := catalogInsightLine(sub, maxSub)
			row2 := sp(1) + bar + sp(4) + bg(subStyle).Render(subText)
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
