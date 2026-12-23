package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
)

// Add the viewer's display controls to the commands supported by the host.
var peerViewSlashCommands = withWindowCommands([]slashCommand{
	{
		Name:    "model",
		Args:    "[model-id] [effort]",
		Desc:    "View or change this session's model on its host",
		Details: "No arg opens the picker with the host's own models; or give a model ID and/or an effort (e.g. /model xhigh).",
	},
	{Name: "cancel", Desc: "Cancel the running turn on its host"},
	{Name: "auto", Desc: "Auto-approve tool calls on its host (side-effect guard on)"},
	{Name: "ask", Desc: "Ask before every tool call on its host"},
	{Name: "pull", Desc: "Copy this session to this computer"},
	{Name: "note", Args: "[text]", Desc: "Browse the folder's notes or save a note on this host"},
	{
		Name:    "update",
		Args:    "[check|force|vX.Y.Z]",
		Desc:    "Update dxh on this session's host",
		Details: "Installs the latest dxh release on the host (as /peer update does from your local view); it reloads, so this view closes until you open it again.",
		Options: []slashArgOption{
			{Value: "check", Desc: "Only check whether the host is up to date"},
			{Value: "force", Desc: "Reinstall the latest release even if up to date"},
		},
	},
	{Name: "local", Desc: "Leave this session for your local view"},
	{Name: "back", Desc: "Leave this session (alias for /local)", HiddenWhenEmpty: true},
})

func isPeerViewSlashCommand(name string) bool {
	for _, c := range peerViewSlashCommands {
		if c.Name == name {
			return true
		}
	}
	return false
}

func (m *Model) sendPeerNoteCmd(id, text string) tea.Cmd {
	return m.sendPeerActionCmd(peer.StreamAction{Type: "save_note", TaskID: m.peerViewTaskID, ID: id, Text: text})
}

// sendPeerNoteEditCmd sends update_note (text set) or delete_parked for noteID.
func (m *Model) sendPeerNoteEditCmd(id, typ, noteID, text string) tea.Cmd {
	return m.sendPeerActionCmd(peer.StreamAction{Type: typ, TaskID: m.peerViewTaskID, ID: id, NoteID: noteID, Text: text})
}

// peerViewSlashMenu is the remote view's slash menu: its commands run through handlePeerViewSubmit.
func (m *Model) peerViewSlashMenu() slashMenu {
	return slashMenu{
		cmds: peerViewSlashCommands,
		args: m.peerSlashArgDropdown,
		run: func(name, args string) (tea.Model, tea.Cmd) {
			txt := "/" + name
			if args != "" {
				txt += " " + args
			}
			m.inputRunes = nil
			m.inputPos = 0
			m.slashCursor = 0
			m.slashHidden = false
			return m.handlePeerViewSubmit(txt)
		},
	}
}

// peerSlashArgDropdown offers, after "/model ", the host's models and the efforts of the
// session's current model, once the host has sent its list.
func (m *Model) peerSlashArgDropdown(input string) (bool, slashCommand, string, []slashArgOption) {
	active, cmd, query, opts := slashArgDropdownStateIn(input, peerViewSlashCommands)
	if !active || cmd.Name != "model" || m.peerViewTask == nil || strings.Contains(query, " ") {
		return active, cmd, query, opts
	}
	h := m.peerViewTask.Task.ActiveHarness
	models := m.peerModelOptions(h)
	if len(models) == 0 {
		return active, cmd, query, nil
	}
	q := strings.ToLower(strings.TrimSpace(query))
	for _, o := range models {
		if o.ID == "" {
			continue
		}
		if q == "" || strings.Contains(strings.ToLower(o.ID), q) || strings.Contains(strings.ToLower(o.Label), q) {
			opts = append(opts, slashArgOption{Value: o.ID, Desc: o.Label})
		}
	}
	task := m.peerViewTask.Task
	mi, _ := discover.ProfileFor(h).MatchOption(models, task.Model, task.Effort)
	if cur := models[mi]; cur.ID != "" {
		for _, e := range cur.Efforts {
			if q == "" || strings.HasPrefix(e, q) {
				opts = append(opts, slashArgOption{Value: e, Desc: "effort, keeping " + cur.Label})
			}
		}
	}
	return true, cmd, query, opts
}

// renderPeerSlashMenu draws the remote view's slash menus below its composer.
func (m *Model) renderPeerSlashMenu(width int) []string {
	if m.peerModelOpen || m.slashHidden || m.peerViewTask == nil {
		return nil
	}
	input := string(m.inputRunes)
	if active, prefix, matches := slashDropdownStateIn(input, peerViewSlashCommands); active {
		if len(matches) == 0 && isBuiltinSlashCommand(prefix) {
			msg := fmt.Sprintf("  /%s works on this computer's sessions, not on @%s", prefix, m.peerViewPeer)
			return []string{styleDim.Render(truncateDisplay(msg, max(12, width-2)))}
		}
		cur := min(m.slashCursor, max(0, len(matches)-1))
		return renderSlashDropdown(prefix, matches, cur, string(m.peerViewTask.Task.ActiveHarness), width)
	}
	if active, cmd, query, opts := m.peerSlashArgDropdown(input); active {
		cur := min(m.slashCursor, max(0, len(opts)-1))
		return renderSlashArgDropdown(cmd, query, opts, cur, width)
	}
	if active, _, query, matches, loading, note := m.peerMentionDropdownState(); active {
		if note != "" && len(matches) == 0 {
			return []string{styleDim.Render(truncateDisplay("  "+note, max(12, width-2)))}
		}
		cur := min(m.mentionCursor, max(0, len(matches)-1))
		return renderMentionDropdown(query, matches, cur, loading, width)
	}
	return nil
}

// peerModelOptions is the host's own model list for h ("" options first when the host
// couldn't confirm it, as modelOptionsForHarness does locally). nil until it arrives.
func (m *Model) peerModelOptions(h core.Harness) []discover.ModelOption {
	pm, ok := m.peerModels[h]
	if !ok || len(pm.Models) == 0 {
		return nil
	}
	if !pm.Live && h != core.HarnessClaude {
		return append([]discover.ModelOption{accountChoiceOption(h)}, pm.Models...)
	}
	return pm.Models
}

// modelPanelOptions is what the model picker offers: the host's list for a session on
// another host, this computer's otherwise.
func (m *Model) modelPanelOptions() []discover.ModelOption {
	if m.peerModelOpen {
		if opts := m.peerModelOptions(m.modelHarness); len(opts) > 0 {
			return opts
		}
		return []discover.ModelOption{accountChoiceOption(m.modelHarness)}
	}
	return m.modelOptionsForHarness(m.modelHarness)
}

// modelPanelTask is the session the model picker describes.
func (m *Model) modelPanelTask() (core.Task, bool) {
	if m.peerModelOpen {
		if m.peerViewTask == nil || m.peerViewTask.Task.ID != m.modelTaskID {
			return core.Task{}, false
		}
		return m.peerViewTask.Task, true
	}
	snap, ok := m.mgr.Snapshot(m.modelTaskID)
	return snap.Task, ok
}

// peerSupportsModels reports whether the host's stream answers set_model / list_models: it
// says so in its state frames (peer.PeerFeatureModels).
func (m *Model) peerSupportsModels() bool {
	return m.peerHasModels
}

// peerModelsUnsupportedNote tells the user to update a host whose dxh can't change models.
func (m *Model) peerModelsUnsupportedNote() string {
	return m.peerOlderHostNote("change models")
}

// peerOlderHostNote tells the user to update a host whose dxh can't do something from here.
func (m *Model) peerOlderHostNote(cant string) string {
	runs := "an older dxh"
	if m.peerViewVersion != "" {
		runs = "dxh " + m.peerViewVersion
	}
	return fmt.Sprintf("@%s runs %s, which can't %s from here: update it with /peer update %s (from your local view)", m.peerViewPeer, runs, cant, m.peerViewPeer)
}

// askPeerModels asks the host for its model list for h, once per view.
func (m *Model) askPeerModels(h core.Harness) tea.Cmd {
	if m.peerModelsAsked[h] {
		return nil
	}
	if m.peerModelsAsked == nil {
		m.peerModelsAsked = map[core.Harness]bool{}
	}
	m.peerModelsAsked[h] = true
	return m.sendPeerActionCmd(peer.StreamAction{Type: "list_models", TaskID: m.peerViewTaskID, Harness: h})
}

// maybeAskPeerModels starts fetching the host's models as soon as "/model" is typed, so the
// choices are there by the time they're needed.
func (m *Model) maybeAskPeerModels() tea.Cmd {
	if m.peerViewTask == nil || !strings.HasPrefix(strings.ToLower(string(m.inputRunes)), "/model") || !m.peerSupportsModels() {
		return nil
	}
	return m.askPeerModels(m.peerViewTask.Task.ActiveHarness)
}

// openPeerModelPicker opens the model picker on the host's session, preselecting its model.
func (m *Model) openPeerModelPicker() {
	if m.peerViewTask == nil {
		return
	}
	t := m.peerViewTask.Task
	m.modelTaskID = t.ID
	m.modelHarness = t.ActiveHarness
	m.modelField = 0
	m.peerModelOpen = true
	m.modelOptIdx, m.modelEffortIdx = discover.ProfileFor(t.ActiveHarness).MatchOption(m.modelPanelOptions(), t.Model, t.Effort)
}

// peerModelCommand runs /model [model] [effort] on the host's session.
func (m *Model) peerModelCommand(args string) (tea.Model, tea.Cmd) {
	if m.peerViewTask == nil || m.peerViewTaskID == "" {
		m.setErrorToast("No active session selected on @" + m.peerViewPeer)
		return m, nil
	}
	if !m.peerSupportsModels() {
		m.setErrorToast(m.peerModelsUnsupportedNote())
		return m, nil
	}
	t := m.peerViewTask.Task
	h := t.ActiveHarness
	if args == "" {
		if len(m.peerModelOptions(h)) > 0 {
			m.openPeerModelPicker()
			return m, nil
		}
		m.peerModelWanted = true
		m.setToast(fmt.Sprintf("Asking @%s for its %s models…", m.peerViewPeer, h))
		if cmd := m.askPeerModels(h); cmd != nil {
			return m, cmd
		}
		return m, nil
	}
	parts := strings.Fields(args)
	modelArg, effortArg := parts[0], ""
	if len(parts) > 1 {
		effortArg = parts[1]
	} else {
		switch strings.ToLower(modelArg) {
		case "low", "medium", "high", "xhigh", "max":
			effortArg = strings.ToLower(modelArg)
			modelArg = t.Model
		}
	}
	prof := discover.ProfileFor(h)
	model, effort := prof.NormalizeModelEffort(modelArg, effortArg)
	if model == "" {
		// "/model default", or an effort on a session with no model yet: pin the host's
		// preselected model, as /model does locally.
		if opts := m.peerModelOptions(h); len(opts) > 0 {
			eff := effort
			if eff == "" {
				eff = opts[0].DefaultEffort
			}
			model, effort = prof.ResolveOption(opts[0], eff)
		}
	}
	return m, m.sendPeerActionCmd(peer.StreamAction{Type: "set_model", TaskID: m.peerViewTaskID, Model: model, Effort: effort})
}

// peerUpdateCommand runs /update [check|force|vX.Y.Z] for the session's host: the same request
// as /peer update <host>. Its result arrives as a toast (peerUpdateDoneMsg).
func (m *Model) peerUpdateCommand(args string) (tea.Model, tea.Cmd) {
	var req peer.UpdatePeerRequest
	for _, tok := range strings.Fields(args) {
		switch strings.ToLower(tok) {
		case "check", "--check":
			req.CheckOnly = true
		case "force", "--force":
			req.Force = true
		default:
			req.TargetVersion = tok
		}
	}
	what := "Updating dxh on @" + m.peerViewPeer + "…"
	if req.CheckOnly {
		what = "Checking dxh on @" + m.peerViewPeer + "…"
	}
	m.setToast("⑂ " + what)
	// seq -1 never matches the peer card, so the result is a toast here.
	return m, m.updatePeerCmd(-1, m.peerViewPeer, req)
}

// handlePeerModelsFrame stores the host's model list and opens a picker that was waiting for it.
func (m *Model) handlePeerModelsFrame(pm *discover.ProviderModels) {
	if pm == nil || len(pm.Models) == 0 {
		if m.peerModelWanted {
			m.peerModelWanted = false
			m.setErrorToast("@" + m.peerViewPeer + " didn't report any models")
		}
		return
	}
	if m.peerModels == nil {
		m.peerModels = map[core.Harness]discover.ProviderModels{}
	}
	m.peerModels[pm.Harness] = *pm
	if m.peerModelWanted && m.peerViewTask != nil && m.peerViewTask.Task.ActiveHarness == pm.Harness {
		m.peerModelWanted = false
		m.openPeerModelPicker()
	}
}

// peerActionErrorNote explains an old host's "unknown action" reply to /model.
func (m *Model) peerActionErrorNote(errText string) string {
	if strings.Contains(errText, `unknown action "set_model"`) || strings.Contains(errText, `unknown action "list_models"`) {
		m.peerModelWanted = false
		m.peerHasModels = false
		return m.peerModelsUnsupportedNote()
	}
	return ""
}

// resetPeerComposerState clears the remote view's menus, history, and what the host is known
// to support (entering or leaving a view).
func (m *Model) resetPeerComposerState() {
	m.slashCursor = 0
	m.slashHidden = false
	m.mentionCursor = 0
	m.mentionHidden = false
	m.resetPromptHistory()
	m.peerHasFiles = false
	m.peerHasImages = false
	m.peerPendingImages = nil
	m.peerHasNotes = false
	m.peerHasNoteEdit = false
	m.peerParked = nil
	m.peerNoteSave = nil
	m.peerNoteEdit = ""
	m.cancelNoteFloatDelete()
	m.sidebarFocused = false
	m.notesFloatCursor = 0
	m.peerViewVersion = ""
	m.peerHasModels = false
	m.peerModels = nil
	m.peerModelsAsked = nil
	m.peerModelWanted = false
	m.peerModelOpen = false
}

// navigatePeerPromptHistory is ↑/↓ through the prompts of the session on the host, from the
// timeline it sent. Prompts the stream cut short are left out, so a recall is always whole.
func (m *Model) navigatePeerPromptHistory(delta int) {
	if m.peerViewTask == nil {
		return
	}
	snap := *m.peerViewTask
	snap.TimelineOmitted = false // never look it up locally: the ID is the host's
	snap.Timeline = slices.DeleteFunc(slices.Clone(snap.Timeline), func(it manager.TimelineItem) bool {
		return it.Kind == "user" && peer.TrimmedForWire(it.Text)
	})
	m.navigatePromptHistory(snap, delta)
}

// peerFilesKey keys a host session's file list in m.fileCache, apart from local folders.
func peerFilesKey(peerName, taskID string) string {
	return "\x00peer:" + peerName + ":" + taskID
}

// askPeerFiles asks the host for its session's files (list_files), unless a fresh list is
// here or one is on its way (given up on after fileCacheTTL).
func (m *Model) askPeerFiles() tea.Cmd {
	if !m.peerHasFiles || m.peerViewTaskID == "" || m.peerViewID == "" {
		return nil
	}
	if m.fileCache == nil {
		m.fileCache = make(map[string]fileCacheEntry)
	}
	key := peerFilesKey(m.peerViewPeer, m.peerViewTaskID)
	cur := m.fileCache[key]
	if cur.Loading && time.Since(cur.AskedAt) < fileCacheTTL {
		return nil
	}
	if !cur.Loading && !cur.LoadedAt.IsZero() && time.Since(cur.LoadedAt) < fileCacheTTL {
		return nil
	}
	cur.Loading = true
	cur.AskedAt = time.Now()
	m.fileCache[key] = cur
	return m.sendPeerActionCmd(peer.StreamAction{Type: "list_files", TaskID: m.peerViewTaskID})
}

// handlePeerFilesFrame stores the host's answer to list_files.
func (m *Model) handlePeerFilesFrame(f peer.StreamEnvelope) {
	if m.fileCache == nil {
		m.fileCache = make(map[string]fileCacheEntry)
	}
	key := peerFilesKey(m.peerViewPeer, f.SelectedTaskID)
	cur := m.fileCache[key]
	cur.Loading = false
	switch f.Error {
	case "":
		cur.Files, cur.LoadedAt, cur.Err = f.Files, time.Now(), ""
	case "busy": // the host was listing for another request: ask again on the next key
	default:
		cur.Err, cur.LoadedAt = f.Error, time.Now()
	}
	m.fileCache[key] = cur
}

// peerMentionDropdownState is the @ dropdown for a session on another host: the files in
// that session's folder on the host, never this computer's files or sessions. note explains
// why there are none to offer.
func (m *Model) peerMentionDropdownState() (active bool, start int, query string, matches []mentionCandidate, loading bool, note string) {
	if m.mentionHidden || m.peerModelOpen || m.peerViewTask == nil {
		return false, -1, "", nil, false, ""
	}
	active, start, query = mentionTokenAtCursor(m.inputRunes, m.inputPos)
	if !active {
		return false, -1, "", nil, false, ""
	}
	if !m.peerHasFiles {
		return true, start, query, nil, false, m.peerOlderHostNote("list its files")
	}
	entry := m.fileCache[peerFilesKey(m.peerViewPeer, m.peerViewTaskID)]
	if entry.Err != "" {
		note = fmt.Sprintf("Files on @%s: %s", m.peerViewPeer, entry.Err)
	} else if v, waiting := m.upgradeWaiting(); waiting && len(entry.Files) == 0 {
		// An older dxh server on this computer passes the host's answer on without the files.
		note = fmt.Sprintf("This computer's dxh server (%s) restarts once its work is done; @ files from @%s work after that", v, m.peerViewPeer)
	}
	return true, start, query, rankMentionCandidates(fileMentionCandidates(entry.Files, query)), entry.Loading, note
}

// addPeerAttachments attaches images for the session on the host, if the host takes images
// and they fit in one prompt to it (peer.MaxStreamImages, peer.MaxStreamImageBytes).
func (m *Model) addPeerAttachments(atts []core.Attachment) {
	if !m.peerHasImages {
		m.setErrorToast(m.peerOlderHostNote("take images"))
		return
	}
	var total int64
	for _, a := range m.attachments {
		total += a.Size
	}
	for _, a := range atts {
		if len(m.attachments) >= peer.MaxStreamImages {
			m.setErrorToast(fmt.Sprintf("A prompt to @%s can carry up to %d images", m.peerViewPeer, peer.MaxStreamImages))
			return
		}
		if total+a.Size > peer.MaxStreamImageBytes {
			m.setErrorToast(fmt.Sprintf("Images to @%s can be up to %s a prompt; this one is %s", m.peerViewPeer, formatByteSize(peer.MaxStreamImageBytes), formatByteSize(a.Size)))
			return
		}
		total += a.Size
		m.attachments = append(m.attachments, a)
	}
}

// peerImageSendFailedMsg: a prompt with images didn't leave this computer (also what is kept
// of one sent, in peerPendingImages, until the host answers it).
type peerImageSendFailedMsg struct {
	seq      int
	id       string // the action's ID, which the host's answer names (ReplyTo)
	peerName string
	text     string
	atts     []core.Attachment
	err      error
}

// sendPeerImagePrompt sends the composer's text and images to the session on the host. The
// checks here keep the composer as it is when they fail; the images go as their bytes, and
// the host saves them itself.
func (m *Model) sendPeerImagePrompt(txt string) (tea.Model, tea.Cmd) {
	if m.peerViewTaskID == "" || m.peerViewID == "" {
		m.setErrorToast("No active session selected on @" + m.peerViewPeer)
		return m, nil
	}
	if !m.peerHasImages {
		m.setErrorToast(m.peerOlderHostNote("take images"))
		return m, nil
	}
	if v, waiting := m.upgradeWaiting(); waiting {
		// Older servers can round-trip the action only since v0.4.11.
		if cmp, ok := core.CompareVersions(v, "0.4.11"); !ok || cmp < 0 {
			m.setErrorToast(fmt.Sprintf("This computer's dxh server (%s) restarts once its work is done; images can go to @%s after that", v, m.peerViewPeer))
			return m, nil
		}
	}
	m.triggerPixelSendEvent()
	atts := append([]core.Attachment(nil), m.attachments...)
	m.inputRunes, m.inputPos = nil, 0
	m.attachments = nil
	m.slashCursor, m.slashHidden = 0, false
	m.scrollFromBottom = 0
	id, taskID, seq, peerName, mgr := m.peerViewID, m.peerViewTaskID, m.peerStreamSeq, m.peerViewPeer, m.mgr
	actID := fmt.Sprintf("img-%d", time.Now().UnixNano())
	m.peerPendingImages = &peerImageSendFailedMsg{seq: seq, id: actID, peerName: peerName, text: txt, atts: atts}
	return m, func() tea.Msg {
		fail := func(err error) tea.Msg {
			return peerImageSendFailedMsg{seq: seq, peerName: peerName, text: txt, atts: atts, err: err}
		}
		imgs := make([]peer.StreamImage, 0, len(atts))
		total := 0
		for _, a := range atts {
			data, err := os.ReadFile(a.Path)
			if err != nil {
				return fail(err)
			}
			if total += len(data); total > peer.MaxStreamImageBytes {
				return fail(fmt.Errorf("the images are over the %s a prompt can carry", formatByteSize(peer.MaxStreamImageBytes)))
			}
			name := a.Name
			if name == "" {
				name = filepath.Base(a.Path)
			}
			imgs = append(imgs, peer.StreamImage{Name: name, Data: data})
		}
		if err := mgr.PeerViewSend(id, peer.StreamAction{Type: "send_prompt_images", ID: actID, TaskID: taskID, Text: txt, Images: imgs}); err != nil {
			return fail(err)
		}
		return nil
	}
}

// handlePeerImageSendFailed says so and puts the prompt back if the composer is still empty.
func (m *Model) handlePeerImageSendFailed(msg peerImageSendFailedMsg) {
	m.setErrorToast(fmt.Sprintf("Couldn't send to @%s: %v", msg.peerName, msg.err))
	if msg.seq == m.peerStreamSeq {
		m.peerPendingImages = nil
	}
	m.restorePeerImagePrompt(msg)
}

func (m *Model) restorePeerImagePrompt(p peerImageSendFailedMsg) {
	if p.seq != m.peerStreamSeq || m.mode != modePeerView || len(m.inputRunes) > 0 || len(m.attachments) > 0 {
		return
	}
	m.inputRunes = []rune(p.text)
	m.inputPos = len(m.inputRunes)
	m.attachments = p.atts
}

// peerImagesLostError is the host's refusal of a prompt whose images didn't reach it.
const peerImagesLostError = "the prompt's images didn't arrive"

// settlePeerImagePrompt takes the host's answer to the prompt with images just sent: on a
// refusal the prompt goes back in the composer. It reports whether f was that answer.
func (m *Model) settlePeerImagePrompt(f peer.StreamEnvelope) bool {
	p := m.peerPendingImages
	if p == nil {
		return false
	}
	// An older dxh server on this computer drops the ID, the answer's ReplyTo and the images
	// alike; the refusal that causes is still known by its text.
	lost := f.ReplyTo == "" && !f.OK && strings.Contains(f.Error, peerImagesLostError)
	if f.ReplyTo != p.id && !lost {
		return false
	}
	m.peerPendingImages = nil
	if f.OK {
		return true
	}
	m.restorePeerImagePrompt(*p)
	if lost || strings.Contains(f.Error, peerImagesLostError) {
		// What an older dxh server on this computer does: it passes the prompt on without
		// the images, which it doesn't know about.
		m.setErrorToast(fmt.Sprintf("The images didn't reach @%s: this computer's dxh server is older than this window. It restarts once its work is done; send them again then.", m.peerViewPeer))
		return true
	}
	m.setErrorToast(fmt.Sprintf("@%s didn't take the prompt: %s", m.peerViewPeer, f.Error))
	return true
}
