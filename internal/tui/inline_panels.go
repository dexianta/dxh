package tui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
)

// --- Shortcuts help modal ---

// --- New / Parallel / Delegate Parked inline panel ---

func (m *Model) openForkModal(sourceTaskID string, sourceSession *discover.Session, fallbackCwd string) tea.Cmd {
	m.openNewTaskModal(true, sourceTaskID, fallbackCwd)
	m.newWorktreeTouched = false
	m.newSourceHarness = ""
	m.newSourceNativeID = ""
	m.newSourceEmpty = false
	if sourceTaskID != "" {
		if snap, ok := m.mgr.Snapshot(sourceTaskID); ok {
			m.newSourceHarness = snap.Task.ActiveHarness
			m.newSourceNativeID = snap.NativeID
			m.newSourceEmpty = snap.IsEmpty()
		}
	}
	if sourceSession != nil {
		cp := *sourceSession
		m.newSourceSession = &cp
		if sourceTaskID == "" {
			m.newSourceHarness = cp.Harness
			m.newSourceNativeID = cp.SessionID
			if cp.Harness != "" {
				m.newHarnessIdx = harnessIndex(cp.Harness)
				m.newModelIdx, m.newEffortIdx = discover.ProfileFor(cp.Harness).MatchOption(m.currentModelOptions(), cp.Model, cp.Effort)
			}
			if cp.Cwd != "" {
				m.newCwd = []rune(cp.Cwd)
			}
		}
	}
	m.newCarryContext = !m.newSourceEmpty
	m.newForkPreflight = nil
	m.newPeerResolve = nil
	m.newPeerIdx = 0
	m.newPeerDestIdx = 0
	m.newPeerDestPath = nil
	m.newPeerNames = []string{"local"}
	m.newPeerRecords = []backend.PeerEntry{{}}
	if !m.onRemoteHost() {
		for _, e := range m.peerEntries() {
			if e.URL != "" {
				m.newPeerNames = append(m.newPeerNames, e.Name)
				m.newPeerRecords = append(m.newPeerRecords, e)
			}
		}
	}
	m.newForkPreflightSeq++
	cwd := strings.TrimSpace(string(m.newCwd))
	if cwd == "" {
		return nil
	}
	if !m.onRemoteHost() {
		cwd = core.ExpandHome(cwd)
	}
	return m.forkPreflightCmd(m.newForkPreflightSeq, cwd)
}

func (m *Model) openNewTaskModal(parallel bool, parentID, fallbackCwd string) {
	if m.mode == modeChat || m.mode == modeCatalog {
		m.prevMode = m.mode
	}
	m.mode = modeNewTask
	m.newIsParallel = parallel
	m.newParentID = parentID
	m.newSourceSession = nil
	m.newParkedID = ""
	m.newField = 0
	m.newName = nil
	m.newCarryContext = parallel
	m.newForkPreflight = nil
	m.newForkSubmitting = false

	cwd := fallbackCwd
	m.preferInstalledNewHarness()
	m.resetNewModelSelection()
	if parallel && parentID != "" {
		if snap, ok := m.mgr.Snapshot(parentID); ok {
			cwd = snap.Task.Cwd
			m.newHarnessIdx = harnessIndex(snap.Task.ActiveHarness)
			// Preselect the parent's explicit model & effort for the fork.
			m.newModelIdx, m.newEffortIdx = discover.ProfileFor(snap.Task.ActiveHarness).MatchOption(m.currentModelOptions(), snap.Task.Model, snap.Task.Effort)
		}
	}
	if cwd == "" && m.scopeDir != "" && !m.onRemoteHost() {
		cwd = m.scopeDir
	}
	if cwd == "" && !m.onRemoteHost() {
		cwd, _ = os.Getwd()
	}
	m.newCwd = []rune(cwd)
	m.newWorktree = false
	m.newCanWorktree = false
}

func (m *Model) openDelegateParked(p core.ParkedItem) {
	if m.mode == modeChat || m.mode == modeCatalog {
		m.prevMode = m.mode
	}
	m.mode = modeNewTask
	m.newIsParallel = false
	m.newParentID = ""
	m.newParkedID = p.ID
	m.newField = 0
	if p.SourceHarness != "" {
		m.newHarnessIdx = harnessIndex(p.SourceHarness)
	}
	m.preferInstalledNewHarness()
	m.resetNewModelSelection()
	m.newName = []rune(p.Title)
	cwd := p.Cwd
	if cwd == "" && m.scopeDir != "" && !m.onRemoteHost() {
		cwd = m.scopeDir
	}
	if cwd == "" && !m.onRemoteHost() {
		cwd, _ = os.Getwd()
	}
	m.newCwd = []rune(cwd)
	m.newWorktree = false
	m.newCanWorktree = false
}

func (m *Model) currentModelOptions() []discover.ModelOption {
	h := allHarnesses[m.newHarnessIdx]
	pm, ok := m.providerModels[h]
	if !ok || len(pm.Models) == 0 {
		pm = discover.DefaultProviderModels(h)
	}
	return m.withAccountChoice(h, pm.Models)
}

func (m *Model) currentSelectedModel() discover.ModelOption {
	opts := m.currentModelOptions()
	if m.newModelIdx >= len(opts) {
		m.newModelIdx = 0
	}
	return opts[m.newModelIdx]
}

// resetNewModelSelection preselects the harness's first (provider-default) model
// and that model's default effort, so New Session always starts explicit.
func (m *Model) resetNewModelSelection() {
	m.newModelIdx = 0
	m.newEffortIdx = defaultEffortIndex(m.currentSelectedModel())
}

// harnessInstalled reports whether h's CLI is installed on the active host.
func (m *Model) harnessInstalled(h core.Harness) bool {
	if m.mgr != nil {
		for _, inst := range m.mgr.InstalledHarnesses() {
			if inst == h {
				return true
			}
		}
		return false
	}
	return discover.HarnessInstalled(h)
}

// preferInstalledNewHarness moves the New Session harness off one whose CLI isn't installed.
func (m *Model) preferInstalledNewHarness() {
	if m.newHarnessIdx < 0 || m.newHarnessIdx >= len(allHarnesses) {
		m.newHarnessIdx = 0
	}
	if m.harnessInstalled(allHarnesses[m.newHarnessIdx]) {
		return
	}
	for i, h := range allHarnesses {
		if m.harnessInstalled(h) {
			m.newHarnessIdx = i
			return
		}
	}
}

// modelListLive reports whether h's model list can be pinned as is: confirmed by the harness
// for this account (codex / agy model lists), or Claude's built-in list (aliases that work on
// every plan; a refused model still falls back at runtime).
func (m *Model) modelListLive(h core.Harness) bool {
	if h == core.HarnessClaude {
		return true
	}
	pm, ok := m.providerModels[h]
	return ok && pm.Live && len(pm.Models) > 0
}

// accountChoiceOption is the first model choice when a harness hasn't confirmed its model
// list: the harness picks what this account can use (nothing is forced).
func accountChoiceOption(h core.Harness) discover.ModelOption {
	return discover.ModelOption{ID: "", Label: "chosen by " + string(h) + " for this account"}
}

// withAccountChoice prepends accountChoiceOption when h's list isn't confirmed.
func (m *Model) withAccountChoice(h core.Harness, opts []discover.ModelOption) []discover.ModelOption {
	if m.modelListLive(h) {
		return opts
	}
	return append([]discover.ModelOption{accountChoiceOption(h)}, opts...)
}

func defaultEffortIndex(mod discover.ModelOption) int {
	if len(mod.Efforts) == 0 {
		return 0
	}
	if mod.DefaultEffort != "" {
		for i, e := range mod.Efforts {
			if strings.EqualFold(e, mod.DefaultEffort) {
				return i
			}
		}
	}
	return 0
}

func (m *Model) currentEffortOptions() []string {
	mod := m.currentSelectedModel()
	return mod.Efforts
}

// peerDest is one remote-fork destination in the fork modal.
type peerDest struct {
	mode  string // "" (auto: the peer decides once resolve-repo answers) | "existing" | "isolated" | "new_dir"
	path  string // the peer's repo for "existing"
	label string
}

// peerDestOptions lists the remote-fork destinations, the default first: the peer's own
// clones that match by origin URL (most recently used first), then the isolated mirror,
// then any root_commit-only clones (offered explicitly but never chosen silently), and
// always last a new folder. Until resolve-repo answers, the first option is "auto", which
// lets ForkToPeer pick the same default.
func (m *Model) peerDestOptions() []peerDest {
	var opts []peerDest
	if m.newPeerResolve == nil {
		opts = append(opts, peerDest{label: "auto (its own clone if origin matches, else isolated)"})
	} else {
		var rootOnly []peer.RepoMatch
		for _, match := range m.newPeerResolve.Matches {
			if match.MatchBy == "origin" {
				opts = append(opts, peerDest{mode: "existing", path: match.Path, label: "its clone " + match.Path})
			} else {
				rootOnly = append(rootOnly, match)
			}
		}
		opts = append(opts, peerDest{mode: "isolated", label: "isolated mirror (⑂ Remote tab)"})
		for _, match := range rootOnly {
			opts = append(opts, peerDest{mode: "existing", path: match.Path, label: "same history " + match.Path + " (different origin)"})
		}
	}
	return append(opts, peerDest{mode: "new_dir", label: "new folder on peer"})
}

// forkWorktreeName predicts the worktree folder name <name> (and branch dxh/fork-<name>)
// from the modal's name or the default fork name, before any -2/-3 collision suffix.
func (m *Model) forkWorktreeName() string {
	name := strings.TrimSpace(string(m.newName))
	if name == "" {
		sourceName := ""
		if m.newParentID != "" {
			if snap, ok := m.mgr.Snapshot(m.newParentID); ok {
				sourceName = snap.Task.Name
			}
		} else if m.newSourceSession != nil {
			sourceName = m.newSourceSession.Title
		}
		cwd := core.ExpandHome(strings.TrimSpace(string(m.newCwd)))
		name = manager.DefaultForkName(sourceName, cwd, allHarnesses[m.newHarnessIdx])
	}
	return peer.ForkWorktreeName("dxh/fork-"+name, name)
}

func (m *Model) localWorktreeContainerPreview() string {
	repoName := ""
	rootCommit := ""
	if m.newForkPreflight != nil {
		if m.newForkPreflight.MainRepoRoot != "" {
			repoName = filepath.Base(m.newForkPreflight.MainRepoRoot)
		}
		rootCommit = m.newForkPreflight.RootCommit
	}
	if repoName == "" {
		repoName = filepath.Base(core.ExpandHome(strings.TrimSpace(string(m.newCwd))))
	}
	return manager.WorktreeContainerDir("~/.dxh/worktrees", repoName, rootCommit)
}

// peerDestPreview is where a remote fork to d will land, as "<peer>: <path> (branch …)",
// or "" while that isn't known yet.
func (m *Model) peerDestPreview(peerName string, d peerDest) string {
	wtName := m.forkWorktreeName()
	branch := "dxh/fork-" + wtName
	wtContainer := ""
	if m.newPeerResolve != nil {
		wtContainer = m.newPeerResolve.WorktreesDir
	}
	if wtContainer == "" {
		wtContainer = m.localWorktreeContainerPreview()
	}
	switch d.mode {
	case "existing":
		return formatPeerDest(peerName, filepath.Join(wtContainer, wtName), branch+"; suffix added if taken")
	case "isolated":
		return formatPeerDest(peerName, filepath.Join(wtContainer, wtName), branch+"; suffix added if taken")
	case "new_dir":
		if p := strings.TrimSpace(string(m.newPeerDestPath)); p != "" {
			return formatPeerDest(peerName, p, branch)
		}
	}
	return ""
}

// formatPeerDest renders a remote fork's location the same way in the modal and the toast.
func formatPeerDest(peerName, path, branch string) string {
	s := peerName + ": " + path
	if branch != "" {
		s += " (branch " + branch + ")"
	}
	return s
}

// remoteForkToast is the success toast: where the fork landed first (toasts truncate), then
// how to open it, then the notes.
func remoteForkToast(peerName string, resp peer.ForkResponse) string {
	where := resp.WorktreePath
	if where == "" {
		where = resp.Cwd // an older peer
	}
	s := "⑂ Forked to " + formatPeerDest(peerName, where, resp.Branch)
	if resp.Duplicate {
		s += " (already created)"
	}
	s += fmt.Sprintf(" · /peer view %s %s", peerName, resp.TaskID)
	if len(resp.Notes) > 0 {
		s += " · " + strings.Join(resp.Notes, " · ")
	}
	return s
}

func (m *Model) updateNewTask(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	isRemoteFork := m.newIsParallel && m.newPeerIdx > 0 && m.newPeerIdx < len(m.newPeerNames)
	hasPeers := m.newIsParallel && len(m.newPeerNames) > 1
	destOpts := m.peerDestOptions()
	isNewDirDest := isRemoteFork && m.newPeerDestIdx == len(destOpts)-1

	totalFields := 5
	if m.newIsParallel {
		totalFields = 6 // field 5 = context
		if isRemoteFork || m.newCanWorktree {
			totalFields = 7 // field 6 = worktree (local) or dest (remote)
		}
		if hasPeers {
			totalFields = 8 // field 7 = target (local / @peer)
		}
		if isNewDirDest {
			totalFields = 9 // field 8 = new folder path on peer
		}
	}
	hasEfforts := len(m.currentEffortOptions()) > 0
	skipField := func(f int) bool {
		if f == 2 && !hasEfforts {
			return true
		}
		if f == 6 && m.newIsParallel && !isRemoteFork && !m.newCanWorktree {
			return true
		}
		return false
	}
	switch msg.String() {
	case "ctrl+c":
		return m.requestQuit("Ctrl+C")
	case "esc":
		if m.prevMode == modeChat && m.activeTaskID != "" {
			m.mode = modeChat
		} else {
			m.mode = modeCatalog
		}
		return m, nil
	case "tab", "down":
		for i := 0; i < totalFields; i++ {
			m.newField = (m.newField + 1) % totalFields
			if !skipField(m.newField) {
				break
			}
		}
		return m, nil
	case "shift+tab":
		for i := 0; i < totalFields; i++ {
			m.newField = (m.newField + totalFields - 1) % totalFields
			if !skipField(m.newField) {
				break
			}
		}
		return m, nil
	case "up":
		for m.newField > 0 {
			m.newField--
			if !skipField(m.newField) {
				return m, nil
			}
		}
		if m.prevMode == modeChat && m.activeTaskID != "" {
			m.mode = modeChat
		} else {
			m.mode = modeCatalog
		}
		return m, nil
	case "enter":
		h := allHarnesses[m.newHarnessIdx]
		if !isRemoteFork && !m.harnessInstalled(h) {
			m.setErrorToast(harnessNotInstalledHint(h, "pick another harness"))
			return m, nil
		}
		mod := m.currentSelectedModel()
		effs := m.currentEffortOptions()
		rawEff := ""
		if len(effs) > 0 {
			if m.newEffortIdx >= len(effs) {
				m.newEffortIdx = defaultEffortIndex(mod)
			}
			rawEff = effs[m.newEffortIdx]
		}
		resolvedModel, effort := discover.ProfileFor(h).ResolveOption(mod, rawEff)
		if mod.ID == "" {
			effort = "" // the harness chooses for this account
		}
		name := strings.TrimSpace(string(m.newName))
		rawCwd := strings.TrimSpace(string(m.newCwd))
		cwd := rawCwd
		if !m.onRemoteHost() {
			cwd = core.ExpandHome(rawCwd)
		}
		createdDir := false
		if !m.onRemoteHost() && cwd != "" && !(m.newIsParallel && m.newParentID != "") {
			if st, statErr := os.Stat(cwd); statErr != nil {
				if errors.Is(statErr, os.ErrNotExist) {
					if mkErr := os.MkdirAll(cwd, 0o755); mkErr != nil {
						m.setErrorToast("Create folder error: " + mkErr.Error())
						return m, nil
					}
					createdDir = true
				} else {
					m.setErrorToast("Dir error: " + statErr.Error())
					return m, nil
				}
			} else if !st.IsDir() {
				m.setErrorToast("Dir error: path is a file, not a folder")
				return m, nil
			}
		}
		var (
			task core.Task
			err  error
		)
		if m.newParkedID != "" {
			task, err = m.mgr.CreateTaskFromParked(m.newParkedID, name, h, cwd, resolvedModel, effort)
			if err == nil {
				m.newParkedID = ""
				m.setToast("❖ Loaded parked discussion — send your direction to continue")
			}
		} else if m.newIsParallel {
			if m.newForkSubmitting {
				return m, nil
			}
			if isRemoteFork {
				peerName := m.newPeerNames[m.newPeerIdx]
				var pinned backend.PeerEntry
				if m.newPeerIdx < len(m.newPeerRecords) {
					pinned = m.newPeerRecords[m.newPeerIdx]
				}
				selDest := destOpts[min(m.newPeerDestIdx, len(destOpts)-1)]
				destPath := selDest.path
				if selDest.mode == "new_dir" {
					destPath = strings.TrimSpace(string(m.newPeerDestPath))
					if destPath == "" {
						m.setErrorToast("Enter a destination folder path on @" + peerName)
						return m, nil
					}
				}
				m.newForkSubmitting = true
				m.mode = m.prevMode
				where := m.peerDestPreview(peerName, selDest)
				if where == "" {
					where = peerName + ": its own clone if it has one, else the isolated mirror"
				}
				m.setToast("⑂ Forking to " + where + "…")
				target := backend.PeerRef{Name: peerName}
				if pinned.URL != "" {
					target = pinned.Ref()
				}
				return m, m.remoteForkCmd(target, m.newParentID, m.newSourceSession, cwd, name, h, resolvedModel, effort, "", m.newCarryContext, "", selDest.mode, destPath)
			}
			// Guard against submitting before git preflight finishes (avoids silently sharing the original checkout).
			if m.newForkPreflight == nil && cwd != "" {
				m.setToast("⑂ Checking repository state… press Enter again in a moment")
				return m, nil
			}
			if m.newForkPreflight != nil && (m.newForkPreflight.HasConflicts || m.newForkPreflight.IsShallow) && m.newWorktree {
				m.setErrorToast("Cannot isolate worktree: " + strings.Join(m.newForkPreflight.Warnings, " · "))
				return m, nil
			}
			req := manager.ForkRequest{
				SourceTaskID:  m.newParentID,
				SourceSession: m.newSourceSession,
				Cwd:           cwd,
				Name:          name,
				Harness:       h,
				Model:         resolvedModel,
				Effort:        effort,
				Worktree:      m.newWorktree && m.newCanWorktree,
				CarryContext:  m.newCarryContext,
			}
			m.newForkSubmitting = true
			m.setToast("⑂ Forking session…")
			return m, m.forkTaskCmd(req)
		} else {
			task, err = m.mgr.CreateTaskWithOptions(name, h, cwd, resolvedModel, effort)
			if err == nil && createdDir {
				m.setToast("Created folder " + shortenPath(cwd))
			}
		}
		if err != nil {
			m.setErrorToast("Create error: " + err.Error())
			return m, nil
		}
		if task.Cwd != "" {
			m.catalogFolder = projectRootForTab(task.Cwd)
			m.catalogFolderChosen = true
		}
		m.activeTaskID = task.ID
		m.scrollFromBottom = 0
		m.mode = modeChat
		return m, m.ensureGitStatusCmd(task.Cwd)
	}

	switch m.newField {
	case 0: // Harness
		prev := m.newHarnessIdx
		switch msg.String() {
		case "left", "h":
			m.newHarnessIdx = (m.newHarnessIdx + len(allHarnesses) - 1) % len(allHarnesses)
		case "right", "l":
			m.newHarnessIdx = (m.newHarnessIdx + 1) % len(allHarnesses)
		case "1":
			m.newHarnessIdx = 0
		case "2":
			m.newHarnessIdx = 1
		case "3":
			m.newHarnessIdx = 2
		}
		if m.newHarnessIdx != prev {
			m.resetNewModelSelection()
		}
	case 1: // Model
		opts := m.currentModelOptions()
		switch msg.String() {
		case "left", "h":
			m.newModelIdx = (m.newModelIdx + len(opts) - 1) % len(opts)
			m.newEffortIdx = defaultEffortIndex(opts[m.newModelIdx])
		case "right", "l":
			m.newModelIdx = (m.newModelIdx + 1) % len(opts)
			m.newEffortIdx = defaultEffortIndex(opts[m.newModelIdx])
		}
	case 2: // Reasoning Effort
		effs := m.currentEffortOptions()
		if len(effs) > 0 {
			switch msg.String() {
			case "left", "h":
				m.newEffortIdx = (m.newEffortIdx + len(effs) - 1) % len(effs)
			case "right", "l":
				m.newEffortIdx = (m.newEffortIdx + 1) % len(effs)
			}
		}
	case 3: // Name
		m.newName = editLineBuf(m.newName, msg)
	case 4: // Dir
		m.newCwd = editLineBuf(m.newCwd, msg)
	case 5: // Context carry toggle (fork mode)
		switch msg.String() {
		case "left", "right", "h", "l", " ":
			m.newCarryContext = !m.newCarryContext
		}
	case 6: // Isolated Git Worktree toggle (local) OR Destination picker (remote peer)
		if isRemoteFork {
			switch msg.String() {
			case "left", "h":
				m.newPeerDestIdx = (m.newPeerDestIdx + len(destOpts) - 1) % len(destOpts)
			case "right", "l", " ":
				m.newPeerDestIdx = (m.newPeerDestIdx + 1) % len(destOpts)
			}
		} else {
			switch msg.String() {
			case "left", "right", "h", "l", " ":
				m.newWorktree = !m.newWorktree
				m.newWorktreeTouched = true
			}
		}
	case 7: // Target peer selector (local vs registered @peers)
		if len(m.newPeerNames) > 1 {
			prev := m.newPeerIdx
			switch msg.String() {
			case "left", "h":
				m.newPeerIdx = (m.newPeerIdx + len(m.newPeerNames) - 1) % len(m.newPeerNames)
			case "right", "l", " ":
				m.newPeerIdx = (m.newPeerIdx + 1) % len(m.newPeerNames)
			}
			if m.newPeerIdx != prev {
				m.newPeerResolve = nil
				m.newPeerDestIdx = 0
				if m.newPeerIdx > 0 {
					m.newForkPreflightSeq++
					cwd := core.ExpandHome(strings.TrimSpace(string(m.newCwd)))
					if m.newPeerIdx < len(m.newPeerRecords) && m.newPeerRecords[m.newPeerIdx].URL != "" {
						return m, m.peerResolveRepoCmd(m.newForkPreflightSeq, m.newPeerRecords[m.newPeerIdx].Ref(), cwd)
					}
					return m, m.peerResolveRepoCmd(m.newForkPreflightSeq, backend.PeerRef{Name: m.newPeerNames[m.newPeerIdx]}, cwd)
				}
			}
		}
	case 8: // New folder path on peer (when dest_mode == new_dir)
		m.newPeerDestPath = editLineBuf(m.newPeerDestPath, msg)
	}
	return m, nil
}

// --- Rename modal ---

func (m *Model) updateRename(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	retMode := modeCatalog
	if m.prevMode == modeChat && m.activeTaskID != "" {
		retMode = modeChat
	}
	switch msg.String() {
	case "up", "esc":
		m.mode = retMode
		return m, nil
	case "enter":
		if err := m.mgr.RenameTask(m.renameTaskID, string(m.renameBuf)); err != nil {
			m.setErrorToast(err.Error())
		}
		m.mode = retMode
		return m, nil
	default:
		m.renameBuf = editLineBuf(m.renameBuf, msg)
	}
	return m, nil
}

// --- Switch harness modal / inline panel ---

// --- Confirm kill modal ---

func (m *Model) updateConfirmKill(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch strings.ToLower(msg.String()) {
	case "y", "enter":
		if m.killParkedID != "" {
			isNote := false
			if item, ok := m.mgr.GetParked(m.killParkedID); ok && item.Kind == "note" {
				isNote = true
			}
			_ = m.mgr.DeleteParked(m.killParkedID)
			if isNote {
				m.setToast("Removed note " + m.killTaskName)
			} else {
				m.setToast("Removed parked discussion " + m.killTaskName)
			}
			m.killParkedID = ""
			retParked := m.killReturnParked

			m.killReturnParked = false

			if retParked && m.activeTaskID != "" {
				m.mode = modeParked
			} else if m.prevMode == modeChat && m.activeTaskID != "" {
				m.mode = modeChat

			} else {
				m.mode = modeCatalog
			}
			return m, nil
		}
		var killedHarness core.Harness
		var killedNativeID string
		if m.onRemoteHost() && !m.hasBulkReads() {
			if sn, ok := m.mgr.SnapshotMeta(m.killTaskID); ok {
				killedHarness = sn.Task.ActiveHarness
				killedNativeID = sn.NativeID
			}
		}
		if err := m.mgr.KillTask(m.killTaskID); err != nil {
			m.setErrorToast(err.Error())
			m.mode = m.prevMode
			return m, nil
		}
		m.stopSessionTerm(m.killTaskID)
		m.recordRemoteKilledNative(killedHarness, killedNativeID)
		if m.activeTaskID == m.killTaskID {
			if snaps := m.mgr.SortedSnapshots(); len(snaps) > 0 {
				m.activeTaskID = snaps[0].Task.ID
			} else {
				m.activeTaskID = ""
			}
		}
		m.setToast("Killed session " + m.killTaskName)
		m.mode = modeCatalog
		if m.onRemoteHost() && !m.hasBulkReads() {
			return m, m.startCatalogScanCmd()
		}
	case "n", "up", "esc":
		m.killParkedID = ""
		retParked := m.killReturnParked

		m.killReturnParked = false

		if retParked && m.activeTaskID != "" {
			m.mode = modeParked
		} else if m.prevMode == modeChat && m.activeTaskID != "" {
			m.mode = modeChat

		} else {
			m.mode = modeCatalog
		}
	}
	return m, nil
}

// Inline borderless panels rendered directly beneath the composer (in Chat) or
// beneath the Catalog divider (in Catalog), pushing content up with zero popups.
func (m *Model) renderActiveInlinePanel(width int) []string {
	switch m.mode {
	case modeNewTask:
		return m.renderInlineNewTaskPanel(width)
	case modeSelectModel:
		return m.renderInlineModelPanel(width)
	case modeRename:
		return m.renderInlineRenamePanel(width)
	case modeConfirmKill:
		return m.renderInlineConfirmKillPanel(width)
	case modeConfirmFork:
		return m.renderInlineConfirmForkPanel(width)
	case modeParked:
		return m.renderInlineParkedPanel(width)
	case modeFind:
		return m.renderInlineFindPanel(width)
	case modeUsage:
		return m.renderInlineUsagePanel(width)
	case modePermissions:
		return m.renderInlinePermissionsPanel(width)
	case modeDiff:
		return m.renderInlineDiffPanel(width)
	case modeSkills:
		return m.renderInlineSkillsPanel(width)
	case modeTheme:
		return m.renderInlineThemePanel(width)
	case modeSpinner:
		return m.renderInlineSpinnerPanel(width)
	case modeDockInspect:
		return m.renderInlineDockPanel(width)
	case modeRemote:
		return m.renderInlineRemotePanel(width)
	case modeRemoteServer:
		return m.renderInlineRemoteServerPanel(width)
	case modeCronForm:
		return m.renderInlineCronForm(width)
	case modeHelp:
		return m.renderInlineHelpPanel(width)
	default:
		return nil
	}
}

func (m *Model) renderInlineNewTaskPanel(width int) []string {
	heading := "New Session"
	subtitle := "  (provider, model, effort)"
	if m.newParkedID != "" {
		heading = "Delegate Parked Discussion"
		subtitle = "  (choose any agent, model, effort)"
	} else if m.newIsParallel {
		heading = "⑂ Fork Session"
		subtitle = "  (independent branch · source checkout stays untouched)"
	}
	head := "  " + styleDrawerTitle.Render(heading)
	if sub := styleDim.Render(subtitle); lipgloss.Width(head)+lipgloss.Width(sub) <= width {
		head += sub
	}

	cur := func(idx int) string {
		if m.newField == idx {
			return " " + styleSelectBar.Render("▌") + " "
		}
		return "   "
	}

	var pills []string
	for i, h := range allHarnesses {
		label := fmt.Sprintf("%d:%s", i+1, h)
		if !m.harnessInstalled(h) {
			label += " (not installed)"
		}
		if i == m.newHarnessIdx {
			pills = append(pills, stylePillActive.Foreground(harnessColor(h)).Render(label))
		} else {
			pills = append(pills, stylePillIdle.Render(label))
		}
	}
	harnessLine := cur(0) + styleMuted.Render(padRightDisplay("Harness:", 11)) + strings.Join(pills, " ")

	models := m.currentModelOptions()
	selMod := m.currentSelectedModel()
	idxSuffix := fmt.Sprintf(" (%d/%d)", m.newModelIdx+1, len(models))
	maxModelW := max(12, width-16-len(idxSuffix))
	modelText := fmt.Sprintf("‹ %s ›", truncateDisplay(selMod.Label, maxModelW))
	if m.newField == 1 {
		modelText = styleBold.Render(modelText) + styleDim.Render(idxSuffix)
	} else {
		modelText = styleText.Render(modelText)
	}
	modelLine := cur(1) + styleMuted.Render(padRightDisplay("Model:", 11)) + modelText

	effs := m.currentEffortOptions()
	effFieldLabel := padRightDisplay(discover.ProfileFor(allHarnesses[m.newHarnessIdx]).EffortLabel()+":", 11)
	var effortRow string
	if len(effs) == 0 {
		effortRow = cur(2) + styleMuted.Render(effFieldLabel) + styleDim.Render("(built into model)")
	} else {
		if m.newEffortIdx >= len(effs) {
			m.newEffortIdx = defaultEffortIndex(selMod)
		}
		var effPills []string
		for i, e := range effs {
			lbl := e
			if i == m.newEffortIdx {
				if m.newField == 2 {
					effPills = append(effPills, stylePillActive.Foreground(colorAccent).Render(lbl))
				} else {
					effPills = append(effPills, styleBold.Render(lbl))
				}
			} else {
				effPills = append(effPills, styleDim.Render(lbl))
			}
		}
		effLine := strings.Join(effPills, " ")
		if lipgloss.Width(effLine) > max(16, width-14) {
			selLbl := effs[m.newEffortIdx]
			effLine = styleBold.Render(fmt.Sprintf("‹ %s ›", truncateDisplay(selLbl, max(12, width-18))))
		}
		effortRow = cur(2) + styleMuted.Render(effFieldLabel) + effLine
	}

	valMax := max(12, width-14)
	nameStr := string(m.newName)
	var nameVal string
	if nameStr == "" {
		if m.newField == 3 {
			ph := truncateDisplay(" (optional — auto-named)", max(0, valMax-2))
			nameVal = m.endCursor() + styleDim.Render(ph)
		} else {
			nameVal = styleDim.Render(truncateDisplay("(auto-named from dir + harness)", valMax))
		}
	} else {
		shown := truncateLeft(nameStr, max(8, valMax-1))
		if m.newField == 3 {
			nameVal = styleText.Render(shown) + m.endCursor()
		} else {
			nameVal = styleText.Render(shown)
		}
	}
	nameRow := cur(3) + styleMuted.Render(padRightDisplay("Name:", 11)) + nameVal

	rawDirStr := strings.TrimSpace(string(m.newCwd))
	willCreateTag := ""
	if !m.onRemoteHost() && rawDirStr != "" && !strings.HasSuffix(rawDirStr, string(filepath.Separator)) {
		if expanded := core.ExpandHome(rawDirStr); expanded != "" {
			if _, err := os.Stat(expanded); errors.Is(err, os.ErrNotExist) {
				willCreateTag = " " + styleToolOK.Render("(will create)")
			}
		}
	}
	cwdBudget := max(8, valMax-1-lipgloss.Width(willCreateTag))
	cwdShown := truncateLeft(string(m.newCwd), cwdBudget)
	var cwdVal string
	if m.newField == 4 {
		cwdVal = styleText.Render(cwdShown) + m.endCursor()
	} else {
		cwdVal = styleMuted.Render(cwdShown)
	}
	dirRow := cur(4) + styleMuted.Render(padRightDisplay("Dir:", 11)) + cwdVal
	if willCreateTag != "" && lipgloss.Width(dirRow)+lipgloss.Width(willCreateTag) <= width {
		dirRow += willCreateTag
	}

	rows := []string{head, harnessLine, modelLine, effortRow, nameRow, dirRow}
	if m.newIsParallel {
		isRemoteFork := m.newPeerIdx > 0 && m.newPeerIdx < len(m.newPeerNames)
		willNativeFork := !isRemoteFork && !m.newWorktree && m.newSourceNativeID != "" && allHarnesses[m.newHarnessIdx] == m.newSourceHarness
		carryLabel := "carry (recent turns + transcript)"
		if willNativeFork {
			carryLabel = "carry (native full history)"
		} else if isRemoteFork || m.newWorktree {
			carryLabel = "carry (recent turns + diff)"
		}
		freshLabel := "fresh (blank thread)"
		if m.newSourceEmpty {
			freshLabel = "fresh (empty session)"
		}
		var ctxVal string
		if m.newCarryContext {
			if m.newField == 5 {
				ctxVal = stylePillActive.Foreground(colorGreen).Render(carryLabel) + "  " + styleDim.Render("fresh")
			} else {
				ctxVal = styleToolOK.Render(carryLabel) + "  " + styleDim.Render("fresh")
			}
		} else {
			if m.newField == 5 {
				ctxVal = styleDim.Render("carry") + "  " + stylePillActive.Foreground(colorAccent).Render(freshLabel)
			} else {
				ctxVal = styleDim.Render("carry  ") + styleBold.Render("fresh") + styleDim.Render(strings.TrimPrefix(freshLabel, "fresh"))
			}
		}
		rows = append(rows, truncateANSIWidth(cur(5)+styleMuted.Render(padRightDisplay("Context:", 11))+ctxVal, width))

		if isRemoteFork {
			destOpts := m.peerDestOptions()
			sel := destOpts[min(m.newPeerDestIdx, len(destOpts)-1)]
			destText := fmt.Sprintf("‹ %s ›", truncateDisplay(sel.label, max(14, width-20)))
			if m.newField == 6 {
				destText = stylePillActive.Foreground(colorGreen).Render(destText)
			} else {
				destText = styleToolOK.Render(destText)
			}
			rows = append(rows, truncateANSIWidth(cur(6)+styleMuted.Render(padRightDisplay("Dest:", 11))+destText, width))
			// Where it will land, in full: wrap rather than cut the path.
			if where := m.peerDestPreview(m.newPeerNames[m.newPeerIdx], sel); where != "" {
				lines := wrapPlain("→ "+where, max(16, width-15))
				for i, ln := range lines[:min(3, len(lines))] {
					if i > 0 {
						ln = "  " + ln
					}
					rows = append(rows, strings.Repeat(" ", 13)+styleDim.Render(ln))
				}
			}
		} else if m.newCanWorktree {
			hasChanges := m.newForkPreflight != nil && m.newForkPreflight.HasLocalChanges()
			wtOnNote := "on — will create worktree"
			if hasChanges {
				if m.newForkPreflight.UntrackedCount > 0 {
					wtOnNote = fmt.Sprintf("on — will create worktree (local changes · +%d untracked, %s)",
						m.newForkPreflight.UntrackedCount, formatBytesShort(m.newForkPreflight.UntrackedBytes))
				} else {
					wtOnNote = "on — will create worktree (local changes)"
				}
			}
			wtOffNote := "off — shared folder (no local changes)"
			if hasChanges {
				wtOffNote = "off — shared folder (no worktree)"
			}
			var wtVal string
			if m.newWorktree {
				if m.newField == 6 {
					wtVal = styleDim.Render("off") + "  " + stylePillActive.Foreground(colorGreen).Render(wtOnNote)
				} else {
					wtVal = styleDim.Render("off") + "  " + styleToolOK.Render(wtOnNote)
				}
			} else {
				if m.newField == 6 {
					wtVal = stylePillActive.Foreground(colorAccent).Render(wtOffNote) + "  " + styleDim.Render("on")
				} else {
					wtVal = styleBold.Render("off") + styleDim.Render(strings.TrimPrefix(wtOffNote, "off")+"  on")
				}
			}
			rows = append(rows, truncateANSIWidth(cur(6)+styleMuted.Render(padRightDisplay("Worktree:", 11))+wtVal, width))
			if m.newWorktree {
				wtName := m.forkWorktreeName()
				where := filepath.Join(m.localWorktreeContainerPreview(), wtName) + " (branch dxh/fork-" + wtName + "; suffix added if taken)"
				lines := wrapPlain("→ "+where, max(16, width-15))
				for i, ln := range lines[:min(3, len(lines))] {
					if i > 0 {
						ln = "  " + ln
					}
					rows = append(rows, strings.Repeat(" ", 13)+styleDim.Render(ln))
				}
			}
		}
		if len(m.newPeerNames) > 1 {
			var peerPills []string
			for i, pn := range m.newPeerNames {
				lbl := pn
				if i > 0 {
					lbl = "@" + pn
				}
				if i == m.newPeerIdx {
					if m.newField == 7 {
						peerPills = append(peerPills, stylePillActive.Foreground(colorAccent).Render(lbl))
					} else {
						peerPills = append(peerPills, styleBold.Render(lbl))
					}
				} else {
					peerPills = append(peerPills, styleDim.Render(lbl))
				}
			}
			rows = append(rows, truncateANSIWidth(cur(7)+styleMuted.Render(padRightDisplay("Target:", 11))+strings.Join(peerPills, " "), width))
		}
		if isRemoteFork {
			destOpts := m.peerDestOptions()
			if m.newPeerDestIdx == len(destOpts)-1 {
				pdShown := truncateLeft(string(m.newPeerDestPath), max(8, valMax-1))
				var pdVal string
				if m.newField == 8 {
					pdVal = styleText.Render(pdShown) + m.endCursor()
				} else if pdShown == "" {
					pdVal = styleDim.Render("~/code/<repo>")
				} else {
					pdVal = styleMuted.Render(pdShown)
				}
				rows = append(rows, truncateANSIWidth(cur(8)+styleMuted.Render(padRightDisplay("Peer Dir:", 11))+pdVal, width))
			}
		}
		if m.newForkPreflight != nil && len(m.newForkPreflight.Warnings) > 0 {
			warnLine := "   " + styleWarnBadge.Render("⚠ "+truncateDisplay(strings.Join(m.newForkPreflight.Warnings, " · "), max(16, width-6)))
			rows = append(rows, warnLine)
		}
	}
	hintRow := "  " + styleDim.Render(truncateDisplay("←/→ option · Tab/↑↓ field · Enter start · Esc cancel", max(12, width-4)))
	rows = append(rows, hintRow)
	return rows
}

func (m *Model) renderInlineConfirmKillPanel(width int) []string {
	if m.killParkedID != "" {
		isNote := false
		if item, ok := m.mgr.GetParked(m.killParkedID); ok && item.Kind == "note" {
			isNote = true
		}
		promptTitle := "Remove parked discussion?"
		promptSub := "Deletes the saved Markdown brief from ~/.dxh/parked."
		if isNote {
			promptTitle = "Remove note?"
			promptSub = "Deletes the saved note from ~/.dxh/notes."
		}
		prefix := "  " + styleErrBadge.Render(promptTitle) + "  "
		nameMax := max(8, width-lipgloss.Width(prefix)-1)
		row1 := prefix + styleBold.Render(truncateDisplay(m.killTaskName, nameMax))
		row2 := "  " + styleDim.Render(truncateDisplay(promptSub, max(12, width-4)))
		row3 := "  " + styleKeyHint.Render("[y]") + styleMuted.Render(" Remove   ") + styleKeyHint.Render("[n]") + styleMuted.Render(" Cancel")
		return []string{row1, row2, row3}
	}
	prefix := "  " + styleErrBadge.Render("Kill & archive session?") + "  "
	nameMax := max(8, width-lipgloss.Width(prefix)-1)
	row1 := prefix + styleBold.Render(truncateDisplay(m.killTaskName, nameMax))
	row2 := "  " + styleDim.Render(truncateDisplay("Terminates any running subprocess and removes it from active sessions.", max(12, width-4)))
	row3 := "  " + styleKeyHint.Render("[y]") + styleMuted.Render(" Kill   ") + styleKeyHint.Render("[n]") + styleMuted.Render(" Cancel")
	return []string{row1, row2, row3}
}

func (m *Model) updateConfirmFork(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	retMode := modeChat
	if m.prevMode == modeCatalog || m.activeTaskID == "" {
		retMode = modeCatalog
	}
	if m.confirmFork == nil {
		m.mode = retMode
		return m, nil
	}
	switch msg.String() {
	case "ctrl+c":
		return m.requestQuit("Ctrl+C")
	case "esc", "n":
		m.confirmFork = nil
		m.mode = retMode
		return m, nil
	case "w", " ", "left", "right", "h", "l":
		if m.confirmFork.CanWorktree {
			m.confirmFork.Worktree = !m.confirmFork.Worktree
			m.confirmFork.Touched = true
		}
		return m, nil
	case "enter", "y":
		if m.newForkSubmitting {
			return m, nil
		}
		plan := *m.confirmFork
		m.confirmFork = nil
		m.mode = retMode
		req := plan.Req
		req.Worktree = plan.Worktree && plan.CanWorktree
		m.newForkSubmitting = true
		if plan.OtherHarness {
			m.setToast("⑂ Forking to " + string(req.Harness) + "…")
			return m, m.forkToHarnessCmd(req)
		}
		m.setToast("⑂ Forking session…")
		return m, m.forkTaskCmd(req)
	}
	return m, nil
}

func (m *Model) renderInlineConfirmForkPanel(width int) []string {
	if m.confirmFork == nil {
		return nil
	}
	plan := m.confirmFork
	targetHarness := plan.Req.Harness
	if targetHarness == "" {
		targetHarness = plan.SourceHarness
	}
	heading := "⑂ Fork session"
	if plan.OtherHarness && targetHarness != "" {
		heading = "⑂ Fork to " + string(targetHarness)
	}
	var histTag string
	switch {
	case !plan.Req.CarryContext:
		if plan.SourceEmpty {
			histTag = "  (fresh — empty session)"
		} else {
			histTag = "  (fresh thread)"
		}
	case !plan.Worktree && !plan.OtherHarness && plan.SourceNativeID != "":
		histTag = "  (native full history)"
	default:
		histTag = "  (carried history + transcript)"
	}
	row1 := "  " + styleDrawerTitle.Render(heading) + styleDim.Render(histTag)
	rows := []string{truncateANSIWidth(row1, width)}

	hasChanges := plan.Preflight.HasLocalChanges()
	if plan.Worktree {
		reason := ""
		if hasChanges {
			if plan.Preflight.UntrackedCount > 0 {
				reason = fmt.Sprintf(" (local changes · +%d untracked, %s)",
					plan.Preflight.UntrackedCount, formatBytesShort(plan.Preflight.UntrackedBytes))
			} else {
				reason = " (local changes detected)"
			}
		}
		rows = append(rows, truncateANSIWidth("  "+styleToolOK.Render("Will create a git worktree")+styleDim.Render(reason), width))
		forkName := strings.TrimSpace(plan.Req.Name)
		if forkName == "" {
			forkName = manager.DefaultForkName(plan.SourceName, plan.Req.Cwd, targetHarness)
		}
		wtName := peer.ForkWorktreeName("dxh/fork-"+forkName, forkName)
		repoName := filepath.Base(plan.Req.Cwd)
		if plan.Preflight.MainRepoRoot != "" {
			repoName = filepath.Base(plan.Preflight.MainRepoRoot)
		}
		container := manager.WorktreeContainerDir("~/.dxh/worktrees", repoName, plan.Preflight.RootCommit)
		where := filepath.Join(container, wtName) + " (branch dxh/fork-" + wtName + ")"
		rows = append(rows, truncateANSIWidth("  "+styleDim.Render("→ "+where), width))
	} else {
		reason := " (no local changes)"
		if hasChanges {
			reason = " (local changes stay in shared folder)"
		}
		rows = append(rows, truncateANSIWidth("  "+styleBold.Render("Will NOT create a worktree")+styleDim.Render(reason), width))
		where := shortenPath(plan.Req.Cwd)
		rows = append(rows, truncateANSIWidth("  "+styleDim.Render("→ sharing "+where), width))
	}

	if prompt := strings.TrimSpace(plan.Req.Prompt); prompt != "" {
		rows = append(rows, truncateANSIWidth("  "+styleMuted.Render("Prompt: ")+styleText.Render(truncateDisplay(prompt, max(12, width-12))), width))
	}
	if plan.Worktree && len(plan.Preflight.Warnings) > 0 {
		warnLine := "  " + styleWarnBadge.Render("⚠ "+truncateDisplay(strings.Join(plan.Preflight.Warnings, " · "), max(16, width-6)))
		rows = append(rows, warnLine)
	}

	toggleLabel := " Create worktree instead   "
	if plan.Worktree {
		toggleLabel = " Share folder instead   "
	}
	hint := "  " + styleKeyHint.Render("[Enter]") + styleMuted.Render(" Confirm   ") +
		styleKeyHint.Render("[w]") + styleMuted.Render(toggleLabel) +
		styleKeyHint.Render("[Esc]") + styleMuted.Render(" Cancel")
	rows = append(rows, truncateANSIWidth(hint, width))
	return rows
}

func (m *Model) renderInlineModelPanel(width int) []string {
	models := m.modelOptionsForHarness(m.modelHarness)
	if m.modelOptIdx >= len(models) {
		m.modelOptIdx = 0
	}
	sel := models[m.modelOptIdx]
	effs := sel.Efforts
	if len(effs) == 0 && m.modelField == 1 {
		m.modelField = 0
	}
	if len(effs) > 0 && m.modelEffortIdx >= len(effs) {
		m.modelEffortIdx = defaultEffortIndex(sel)
	}

	cur := func(idx int) string {
		if m.modelField == idx {
			return " " + styleSelectBar.Render("▌") + " "
		}
		return "   "
	}

	prof := discover.ProfileFor(m.modelHarness)
	effLabelPad := padRightDisplay(prof.EffortLabel()+":", 10)
	modelLabelPad := padRightDisplay("Model:", 10)

	var panelTask core.Task
	var havePanelTask bool
	if m.mgr != nil {
		if s, ok := m.mgr.SnapshotMeta(m.modelTaskID); ok {
			panelTask, havePanelTask = s.Task, true
		}
	}
	where := "this session"
	if m.onRemoteHost() {
		where = "on @" + m.activeHost.Name
	}
	scopeLabel := string(m.modelHarness) + " · " + where
	if havePanelTask && strings.TrimSpace(panelTask.Name) != "" {
		scopeLabel = fmt.Sprintf("%s (%s · %s)", truncateDisplay(panelTask.Name, 22), m.modelHarness, where)
	}
	head := fmt.Sprintf("  %s", styleDrawerTitle.Render("Model & Effort · "+scopeLabel))
	if havePanelTask {
		curLbl := "chosen by " + string(m.modelHarness) + " for this account"
		if bm, ef := prof.DisplayModelEffort(panelTask.Model, panelTask.Effort); bm != "" {
			curLbl = bm
			if ef != "" {
				curLbl += " · " + ef
			}
		}
		extra := styleDim.Render("  (current: " + curLbl + ")")
		if lipgloss.Width(head)+lipgloss.Width(extra) <= width {
			head += extra
		}
	}

	maxModelW := max(14, width-28)
	modelText := fmt.Sprintf("‹ %s ›", truncateDisplay(sel.Label, maxModelW))
	if m.modelField == 0 {
		modelText = styleBold.Render(modelText) + styleDim.Render(fmt.Sprintf(" (%d/%d)", m.modelOptIdx+1, len(models)))
	} else {
		modelText = styleText.Render(modelText)
	}

	if len(effs) == 0 {
		return []string{
			head,
			cur(0) + styleMuted.Render(modelLabelPad) + modelText,
			"   " + styleMuted.Render(effLabelPad) + styleDim.Render("(built into model)"),
			"  " + styleDim.Render(truncateDisplay("←/→ change model · Enter apply (this session) · Esc close", max(12, width-4))),
		}
	}

	var effPills []string
	for i, e := range effs {
		lbl := e
		if i == m.modelEffortIdx {
			if m.modelField == 1 {
				effPills = append(effPills, stylePillActive.Foreground(colorAccent).Render(lbl))
			} else {
				effPills = append(effPills, styleBold.Render(lbl))
			}
		} else {
			effPills = append(effPills, styleMuted.Render(lbl))
		}
	}
	effLine := strings.Join(effPills, " ")
	if lipgloss.Width(effLine) > max(18, width-16) {
		effLine = styleBold.Render(fmt.Sprintf("‹ %s ›", effs[m.modelEffortIdx]))
	}

	lines := []string{
		head,
		cur(0) + styleMuted.Render(modelLabelPad) + modelText,
		cur(1) + styleMuted.Render(effLabelPad) + effLine,
	}
	if !m.modelListLive(m.modelHarness) {
		lines = append(lines, "  "+styleDim.Render(truncateDisplay(string(m.modelHarness)+" hasn't confirmed which of these models this account can use", max(12, width-4))))
	}
	return append(lines, "  "+styleDim.Render(truncateDisplay("←/→ change · ↑/↓ row · Enter apply · Esc close", max(12, width-4))))
}

func (m *Model) renderInlineRenamePanel(width int) []string {
	buf := truncateLeft(string(m.renameBuf), max(12, width-24))
	return []string{
		"  " + styleDrawerTitle.Render("Rename session:") + "  " + styleText.Render(buf) + m.endCursor(),
		"  " + styleDim.Render(truncateDisplay("Enter save · Esc cancel", max(12, width-4))),
	}
}

func countsFromSnapshots(snaps []manager.TaskSnapshot) (needsInput, running, total int) {
	total = len(snaps)
	for _, s := range snaps {
		switch s.Task.State {
		case core.StateNeedsInput:
			needsInput++
		case core.StateRunning:
			running++
		default:
			if countRunningSubagents(s.Subagents) > 0 || len(s.BgTasks) > 0 {
				running++
			}
		}
	}
	return needsInput, running, total
}

func (m *Model) openModelModal(t core.Task) {
	if m.mode == modeChat || m.mode == modeCatalog {
		m.prevMode = m.mode
	}
	m.modelTaskID = t.ID
	m.modelHarness = t.ActiveHarness
	m.modelField = 0
	m.modelOptIdx = 0
	m.modelEffortIdx = 0

	models := m.modelOptionsForHarness(t.ActiveHarness)
	m.modelOptIdx, m.modelEffortIdx = discover.ProfileFor(t.ActiveHarness).MatchOption(models, t.Model, t.Effort)
	m.mode = modeSelectModel
}

func (m *Model) updateSelectModel(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	models := m.modelOptionsForHarness(m.modelHarness)
	if m.modelOptIdx >= len(models) {
		m.modelOptIdx = 0
	}
	effs := models[m.modelOptIdx].Efforts
	if len(effs) == 0 {
		m.modelField = 0
		m.modelEffortIdx = 0
	} else if m.modelEffortIdx >= len(effs) {
		m.modelEffortIdx = 0
	}

	retMode := modeCatalog
	if m.prevMode == modeChat && m.activeTaskID != "" {
		retMode = modeChat
	}
	closePanel := func() {
		m.mode = retMode
	}

	switch msg.String() {
	case "esc":
		closePanel()
		return m, nil
	case "tab", "shift+tab":
		if len(effs) > 0 {
			m.modelField = (m.modelField + 1) % 2
		}
		return m, nil
	case "down", "j":
		if len(effs) > 0 && m.modelField < 1 {
			m.modelField++
		}
		return m, nil
	case "up", "k":
		if m.modelField > 0 {
			m.modelField--
			return m, nil
		}
		closePanel()
		return m, nil
	case "left", "h":
		if m.modelField == 0 && len(models) > 0 {
			m.modelOptIdx = (m.modelOptIdx - 1 + len(models)) % len(models)
			m.modelEffortIdx = defaultEffortIndex(models[m.modelOptIdx])
		} else if m.modelField == 1 && len(effs) > 0 {
			m.modelEffortIdx = (m.modelEffortIdx - 1 + len(effs)) % len(effs)
		}
		return m, nil
	case "right", "l":
		if m.modelField == 0 && len(models) > 0 {
			m.modelOptIdx = (m.modelOptIdx + 1) % len(models)
			m.modelEffortIdx = defaultEffortIndex(models[m.modelOptIdx])
		} else if m.modelField == 1 && len(effs) > 0 {
			m.modelEffortIdx = (m.modelEffortIdx + 1) % len(effs)
		}
		return m, nil
	case "enter":
		chosen := models[m.modelOptIdx]
		rawEff := ""
		if len(effs) > 0 {
			rawEff = effs[m.modelEffortIdx]
		}
		prof := discover.ProfileFor(m.modelHarness)
		resolvedModel, resolvedEff := prof.ResolveOption(chosen, rawEff)
		if err := m.mgr.SetTaskModelEffort(m.modelTaskID, resolvedModel, resolvedEff); err != nil {
			m.setErrorToast("Model error: " + err.Error())
		} else {
			m.setToast("Session model: " + sessionModelLabel(prof, resolvedModel, resolvedEff) + m.deferredApplyNote(m.modelTaskID, m.modelHarness))
		}
		closePanel()
		return m, nil
	}
	return m, nil
}
