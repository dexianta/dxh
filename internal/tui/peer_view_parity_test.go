package tui

import (
	"bytes"
	"crypto/rand"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
)

func hostUserPrompts(m *Model) int {
	n := 0
	for _, it := range m.peerViewTask.Timeline {
		if it.Kind == "user" {
			n++
		}
	}
	return n
}

// TestPeerViewPromptHistoryIsTheHostSessions: ↑/↓ in a session on another host walks that
// session's own prompts, as the local chat does, and leaves this computer's alone.
func TestPeerViewPromptHistoryIsTheHostSessions(t *testing.T) {
	f := startPeerViewOnMini(t, miniOpts{})
	m := f.m
	if err := f.localMgr.SendPrompt(f.localTask.ID, "laptop only"); err != nil {
		t.Fatal(err)
	}
	f.localAgent.waitPrompts(t, 1)
	for i, p := range []string{"first on mini", "second on mini"} {
		if err := f.remoteMgr.SendPrompt(f.remoteTask.ID, p); err != nil {
			t.Fatal(err)
		}
		f.remoteAgent.waitPrompts(t, i+1)
	}
	pumpPeerUntil(t, m, "both prompts on the host", func() bool { return hostUserPrompts(m) == 2 })

	steps := []struct {
		key  tea.KeyType
		want string
	}{
		{tea.KeyUp, "second on mini"},
		{tea.KeyUp, "first on mini"},
		{tea.KeyUp, "first on mini"},
		{tea.KeyDown, "second on mini"},
		{tea.KeyDown, ""},
	}
	for i, s := range steps {
		pressPeer(m, s.key)
		if got := string(m.inputRunes); got != s.want {
			t.Fatalf("step %d: composer %q, want %q", i, got, s.want)
		}
	}
	// A draft comes back after walking past the newest prompt.
	runPeerCmd(typePeer(m, "dra"))
	pressPeer(m, tea.KeyUp)
	pressPeer(m, tea.KeyDown)
	if got := string(m.inputRunes); got != "dra" {
		t.Fatalf("draft after ↑↓ = %q, want %q", got, "dra")
	}

	// Back in the local chat, ↑ is this computer's session's history again.
	pressPeer(m, tea.KeyCtrlC)
	if m.mode != modeChat {
		t.Fatalf("Ctrl+C should return to the local chat, mode=%v", m.mode)
	}
	m.inputRunes, m.inputPos = nil, 0
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if got := string(m.inputRunes); got != "laptop only" {
		t.Fatalf("local ↑ = %q, want the local session's prompt", got)
	}
}

// TestPeerViewMentionsTheHostsFiles: @ in a session on another host offers the files in that
// session's folder as the host lists them (never this computer's listing of a same-named path).
func TestPeerViewMentionsTheHostsFiles(t *testing.T) {
	var mu sync.Mutex
	var listed []string
	f := startPeerViewOnMini(t, miniOpts{listFiles: func(cwd string) []string {
		mu.Lock()
		listed = append(listed, cwd)
		mu.Unlock()
		// Names that exist only on the host: nothing on this disk could produce them.
		return []string{"mini-only/plan.md", "cmd/mini/main.go"}
	}})
	m := f.m
	if !m.peerHasFiles || !m.peerHasImages {
		t.Fatalf("this build's host should list its files and take images (files=%v images=%v)", m.peerHasFiles, m.peerHasImages)
	}

	runPeerCmd(typePeer(m, "look at @pla"))
	key := peerFilesKey("mini", f.remoteTask.ID)
	pumpPeerUntil(t, m, "the host's files", func() bool { e := m.fileCache[key]; return !e.Loading && len(e.Files) > 0 })
	view := stripANSI(m.View())
	if !strings.Contains(view, "mini-only/plan.md") {
		t.Fatalf("expected the host's file in the @ dropdown:\n%s", view)
	}
	// The host session's folder is a real folder on this disk in the test (it holds the
	// host's dxh.db); listing it here instead of asking the host would show that.
	if strings.Contains(view, "dxh.db") {
		t.Fatalf("the dropdown lists this computer's view of the folder:\n%s", view)
	}
	if _, ok := m.fileCache[f.remoteTask.Cwd]; ok {
		t.Fatal("the window listed the host session's folder path itself")
	}
	assertPeerFrameFits(t, m)
	mu.Lock()
	gotListed := append([]string(nil), listed...)
	mu.Unlock()
	if len(gotListed) != 1 || gotListed[0] != f.remoteTask.Cwd {
		t.Fatalf("host listed %v, want the session's folder %q", gotListed, f.remoteTask.Cwd)
	}

	// Tab inserts it; Enter sends the prompt to the host session.
	pressPeer(m, tea.KeyTab)
	if got := string(m.inputRunes); got != "look at @mini-only/plan.md " {
		t.Fatalf("after Tab the composer is %q", got)
	}
	runPeerCmd(typePeer(m, "now"))
	runPeerCmd(pressPeer(m, tea.KeyEnter))
	if got := f.remoteAgent.waitPrompts(t, 1)[0].text; got != "look at @mini-only/plan.md now" {
		t.Fatalf("host session got %q", got)
	}

	// Esc hides the dropdown without leaving the session.
	runPeerCmd(typePeer(m, "@cmd"))
	pressPeer(m, tea.KeyEsc)
	if m.mode != modePeerView || strings.Contains(stripANSI(m.View()), "cmd/mini/main.go") {
		t.Fatalf("Esc should hide the dropdown and stay (mode=%v)", m.mode)
	}
}

// writeTestPNG writes n bytes that sniff as a PNG.
func writeTestPNG(t *testing.T, path string, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	copy(b, "\x89PNG\r\n\x1a\n")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return b
}

// TestPeerViewSendsImagesToTheHost: images pasted in a session on another host go to that
// host as their bytes and reach its session as files saved there; this computer's composer
// keeps its own images for when the view is left.
func TestPeerViewSendsImagesToTheHost(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	shots := t.TempDir()
	localShot := filepath.Join(shots, "local.png")
	writeTestPNG(t, localShot, 2048)
	localAtt := core.Attachment{Path: localShot, MimeType: "image/png", Size: 2048}
	f := startPeerViewOnMini(t, miniOpts{beforeEnter: func(m *Model) {
		m.attachments = []core.Attachment{localAtt}
	}})
	m := f.m
	if len(m.attachments) != 0 {
		t.Fatalf("this computer's image followed into the remote view: %+v", m.attachments)
	}

	// A dragged image path becomes an image for the host.
	remoteShot := filepath.Join(shots, "for-mini.png")
	want := writeTestPNG(t, remoteShot, 300<<10)
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(remoteShot), Paste: true})
	if len(m.attachments) != 1 || len(m.inputRunes) != 0 {
		t.Fatalf("expected the pasted path as an image, got %d images, composer %q", len(m.attachments), string(m.inputRunes))
	}
	if view := stripANSI(m.View()); !strings.Contains(view, "📎 1 image(s)") {
		t.Fatalf("expected the image line under the composer:\n%s", view)
	}
	assertPeerFrameFits(t, m)

	runPeerCmd(typePeer(m, "what is this"))
	cmd := pressPeer(m, tea.KeyEnter)
	if len(m.inputRunes) != 0 || len(m.attachments) != 0 {
		t.Fatalf("composer should clear on send, got %q and %d images", string(m.inputRunes), len(m.attachments))
	}
	runPeerCmd(cmd)
	got := f.remoteAgent.waitPrompts(t, 1)[0]
	if got.text != "what is this" || len(got.atts) != 1 {
		t.Fatalf("host session got %q with %d images", got.text, len(got.atts))
	}
	saved := got.atts[0].Path
	if filepath.Dir(saved) != filepath.Join(home, ".dxh", "remote-uploads") {
		t.Fatalf("host saved the image at %q, want its own upload folder", saved)
	}
	if b, err := os.ReadFile(saved); err != nil || !bytes.Equal(b, want) {
		t.Fatalf("the host's copy differs from the pasted image (err %v)", err)
	}

	// Ctrl+V results land only in the view they were made for.
	att := core.Attachment{Path: remoteShot, MimeType: "image/png", Size: int64(len(want))}
	m.Update(clipboardPasteMsg{peerSeq: m.peerStreamSeq + 1, att: &att})
	m.Update(clipboardPasteMsg{peerSeq: m.peerStreamSeq, taskID: "different-peer-session", att: &att})
	m.Update(clipboardPasteMsg{taskID: f.localTask.ID, att: &att})
	if len(m.attachments) != 0 {
		t.Fatalf("a paste for another view was attached here: %+v", m.attachments)
	}
	huge := core.Attachment{Path: remoteShot, Size: peer.MaxStreamImageBytes + 1}
	m.Update(clipboardPasteMsg{peerSeq: m.peerStreamSeq, att: &huge})
	if len(m.attachments) != 0 || !strings.Contains(m.toast, "up to") {
		t.Fatalf("an image over the limit should be refused with a note, got %d images, toast %q", len(m.attachments), m.toast)
	}
	if runtime.GOOS == "darwin" {
		// Exercise Ctrl+V without touching the actual system clipboard.
		bin := t.TempDir()
		if err := os.WriteFile(filepath.Join(bin, "pngpaste"), []byte("#!/bin/sh\n/bin/cp \"$DXH_TEST_CLIPBOARD_PNG\" \"$1\"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		t.Setenv("DXH_TEST_CLIPBOARD_PNG", remoteShot)
		m.Update(pressPeer(m, tea.KeyCtrlV)())
	} else {
		m.Update(clipboardPasteMsg{peerSeq: m.peerStreamSeq, att: &att})
	}
	if len(m.attachments) != 1 {
		t.Fatalf("Ctrl+V in this view should attach, got %d images", len(m.attachments))
	}

	// Images alone are a prompt too. A server awaiting an upgrade still sends
	// them if its current version supports the image action.
	original := m.mgr
	m.mgr = pendingPeerImageUpgrade{Backend: original}
	runPeerCmd(pressPeer(m, tea.KeyEnter))
	m.mgr = original
	if got := f.remoteAgent.waitPrompts(t, 2)[1]; got.text != "" || len(got.atts) != 1 {
		t.Fatalf("images-only prompt reached the host as %q with %d images", got.text, len(got.atts))
	}
	if n := len(f.localAgent.prompts()); n != 0 {
		t.Fatalf("this computer's session got %d prompts", n)
	}

	// Backspace on an empty composer drops the last image, Ctrl+X all of them.
	m.Update(clipboardPasteMsg{peerSeq: m.peerStreamSeq, att: &att})
	m.Update(clipboardPasteMsg{peerSeq: m.peerStreamSeq, att: &att})
	pressPeer(m, tea.KeyBackspace)
	if len(m.attachments) != 1 {
		t.Fatalf("backspace should drop one image, %d left", len(m.attachments))
	}
	pressPeer(m, tea.KeyCtrlX)
	if len(m.attachments) != 0 {
		t.Fatalf("Ctrl+X should clear the images, %d left", len(m.attachments))
	}

	// Leaving gives the local composer its own image back.
	pressPeer(m, tea.KeyCtrlC)
	if m.mode != modeChat || len(m.attachments) != 1 || m.attachments[0].Path != localShot {
		t.Fatalf("expected the local image back in the local chat, mode=%v images=%+v", m.mode, m.attachments)
	}
}

type pendingPeerImageUpgrade struct{ backend.Backend }

func (pendingPeerImageUpgrade) UpgradeWaiting() (string, bool) { return "0.4.11", true }

func TestPeerViewSharesNotesPanelWithHostFolder(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := startPeerViewOnMini(t, miniOpts{})
	m := f.m
	if _, err := f.localMgr.SaveNote(f.localTask.ID, "Laptop-only note"); err != nil {
		t.Fatal(err)
	}
	other, err := f.remoteMgr.CreateTask("other", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.remoteMgr.SaveNote(other.ID, "Other folder note"); err != nil {
		t.Fatal(err)
	}
	runPeerCmd(typePeer(m, "Mini folder note"))
	runPeerCmd(pressPeer(m, tea.KeyCtrlS))
	pumpPeerUntil(t, m, "the saved note from the host", func() bool {
		return len(m.peerParked) == 1 && len(m.inputRunes) == 0
	})
	item := m.peerParked[0]
	if item.Note != "Mini folder note" || item.SourceTaskID != f.remoteTask.ID || item.FilePath != "" {
		t.Fatalf("unexpected note on the wire: %+v", item)
	}
	pressPeer(m, tea.KeyRight)
	view := stripANSI(m.View())
	if !strings.Contains(view, "Mini folder note") || strings.Contains(view, "Laptop-only note") || strings.Contains(view, "Other folder note") {
		t.Fatalf("expected only notes from the host session's folder:\n%s", view)
	}
	pressPeer(m, tea.KeyEnter)
	if m.sidebarFocused || string(m.inputRunes) != item.Note {
		t.Fatalf("note did not go back to the composer: %q", string(m.inputRunes))
	}
	if n := len(f.remoteAgent.prompts()); n != 0 {
		t.Fatalf("saving a note sent %d prompts", n)
	}
}

// TestPeerViewFilesAndImagesOnAnOlderHost: a host whose stream doesn't list files or take
// images gets an update note, and the composer keeps what was typed.
func TestPeerViewFilesAndImagesOnAnOlderHost(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // a pasted temp image is copied under ~/.dxh
	f := startPeerViewOnMini(t, miniOpts{})
	m := f.m
	shot := filepath.Join(t.TempDir(), "shot.png")
	writeTestPNG(t, shot, 1024)
	// An older host's state frames carry its version but no features.
	m.Update(peerStreamFrameMsg{seq: m.peerStreamSeq, frame: peer.StreamEnvelope{
		Type: "state", DXHVersion: "0.4.8", SelectedTaskID: m.peerViewTaskID, Sessions: m.peerViewSessions, Task: m.peerViewTask,
	}})

	if cmd := typePeer(m, "see @pl"); cmd != nil {
		runPeerCmd(cmd)
	}
	if view := stripANSI(m.View()); !strings.Contains(view, "can't list its files") {
		t.Fatalf("expected an update note in the @ dropdown:\n%s", view)
	}

	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(shot), Paste: true})
	if len(m.attachments) != 0 || !strings.Contains(m.toast, "runs dxh 0.4.8") || !strings.Contains(m.toast, "take images") {
		t.Fatalf("expected the image refused with an update note, got %d images, toast %q", len(m.attachments), m.toast)
	}

	// Images already in the composer stay there, with the text, when the host can't take them.
	m.attachments = []core.Attachment{{Path: shot, MimeType: "image/png", Size: 1024}}
	runPeerCmd(pressPeer(m, tea.KeyEnter))
	if string(m.inputRunes) != "see @pl" || len(m.attachments) != 1 {
		t.Fatalf("the composer should keep the prompt, got %q and %d images", string(m.inputRunes), len(m.attachments))
	}
	if n := len(f.remoteAgent.prompts()); n != 0 {
		t.Fatalf("the host session got %d prompts", n)
	}
}

// TestPeerViewRefusedImagePromptComesBack: when the host refuses a prompt with images, the
// prompt goes back in the composer; another action's error doesn't count as that refusal.
func TestPeerViewRefusedImagePromptComesBack(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := startPeerViewOnMini(t, miniOpts{})
	m := f.m
	// Named like an image, but its bytes aren't one: the host refuses it.
	fake := filepath.Join(t.TempDir(), "fake.png")
	if err := os.WriteFile(fake, []byte("<html>not an image</html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(fake), Paste: true})
	runPeerCmd(typePeer(m, "look"))
	runPeerCmd(pressPeer(m, tea.KeyEnter))
	pumpPeerUntil(t, m, "the prompt back after the host refused it", func() bool {
		return string(m.inputRunes) == "look" && len(m.attachments) == 1
	})
	if m.peerPendingImages != nil || !strings.Contains(m.toast, "didn't take the prompt") || !strings.Contains(m.toast, "unsupported image") {
		t.Fatalf("expected the refusal explained, pending=%v toast %q", m.peerPendingImages != nil, m.toast)
	}

	// Another action's error arriving meanwhile leaves the prompt with the host.
	shot := filepath.Join(t.TempDir(), "shot.png")
	writeTestPNG(t, shot, 1024)
	m.attachments = []core.Attachment{{Path: shot, MimeType: "image/png", Size: 1024}}
	pressPeer(m, tea.KeyEnter) // sent: the command isn't run, so no answer comes from the host
	if m.peerPendingImages == nil {
		t.Fatal("the prompt with images should be kept until the host answers")
	}
	m.Update(peerStreamFrameMsg{seq: m.peerStreamSeq, frame: peer.StreamEnvelope{Type: "action_result", Error: "set_model failed"}})
	if m.peerPendingImages == nil || len(m.inputRunes) != 0 || len(m.attachments) != 0 {
		t.Fatalf("another action's error took the prompt back: composer %q, %d images", string(m.inputRunes), len(m.attachments))
	}

	// An older dxh server on this computer drops the images (and the answer's ID): the
	// host's refusal still brings the prompt back, with what to do about it.
	m.Update(peerStreamFrameMsg{seq: m.peerStreamSeq, frame: peer.StreamEnvelope{Type: "action_result", Error: "the prompt's images didn't arrive, so it wasn't sent"}})
	if len(m.attachments) != 1 || m.peerPendingImages != nil || !strings.Contains(m.toast, "older than this window") {
		t.Fatalf("expected the images back with a note, got %d images, toast %q", len(m.attachments), m.toast)
	}
	if n := len(f.remoteAgent.prompts()); n != 0 {
		t.Fatalf("the host session got %d prompts", n)
	}
}

// TestPeerViewHistorySkipsPromptsCutShort: a prompt the stream sent cut short isn't recalled
// (sending it again would send a truncated prompt).
func TestPeerViewHistorySkipsPromptsCutShort(t *testing.T) {
	f := startPeerViewOnMini(t, miniOpts{})
	m := f.m
	long := strings.Repeat("x", 40<<10)
	cut := long[:32<<10] + "\n…" // as the host trims a long item for the stream
	if !peer.TrimmedForWire(cut) || peer.TrimmedForWire("short one") {
		t.Fatal("TrimmedForWire should know the host's cut")
	}
	snap := *m.peerViewTask
	snap.Timeline = []manager.TimelineItem{{Kind: "user", Text: "short one"}, {Kind: "user", Text: cut}}
	m.peerViewTask = &snap
	pressPeer(m, tea.KeyUp)
	if got := string(m.inputRunes); got != "short one" {
		t.Fatalf("↑ recalled %q…, want the whole prompt before it", truncateDisplay(got, 20))
	}
}

func TestPeerViewWindowCommandsAndPixel(t *testing.T) {
	f := startPeerViewOnMini(t, miniOpts{})
	m := f.m
	m.width, m.height, m.showSidebar = 160, 45, false
	m.pixelArtOff = true
	m.activeTaskID = "" // A window can open a remote session without a local one.
	runPeerCmd(typePeer(m, "/pixel"))
	runPeerCmd(pressPeer(m, tea.KeyTab))
	if string(m.inputRunes) != "/pixel " || !strings.Contains(stripANSI(m.View()), "blackhole") {
		t.Fatal("remote chat must offer the same pixel scene menu")
	}
	runPeerCmd(typePeer(m, "po"))
	if view := stripANSI(m.View()); !strings.ContainsFunc(view, isBrailleRune) || !m.pixelArtOff {
		t.Fatal("expected a live preview without changing the saved setting")
	}
	runPeerCmd(pressPeer(m, tea.KeyEnter))
	if m.pixelArtOff || m.pixelScene != "pond" || f.localMgr.Setting(pixelSceneSettingKey) != "pond" || f.remoteMgr.Setting(pixelSceneSettingKey) != "" {
		t.Fatal("the scene should be set on the viewing terminal only")
	}
	if !m.pixelFramesWanted() || !strings.ContainsFunc(stripANSI(m.View()), isBrailleRune) || !pixelShown(m) {
		t.Fatal("the remote chat should draw and animate the selected scene")
	}
	click(m, m.pixelStripX, m.pixelStripTopY)
	if m.pixelScene == "pond" {
		t.Fatal("clicking the remote chat HUD did not advance the scene")
	}
	runPeerCmd(typePeer(m, "/pixel off"))
	m.slashHidden = true // Also exercise direct submission without the menu.
	runPeerCmd(pressPeer(m, tea.KeyEnter))
	if !m.pixelArtOff || m.pixelFramesWanted() {
		t.Fatal("/pixel off should stop animation")
	}
	wasExpanded := m.expandTools
	runPeerCmd(typePeer(m, "/expand"))
	runPeerCmd(pressPeer(m, tea.KeyEnter))
	if m.expandTools == wasExpanded || len(f.remoteAgent.prompts()) != 0 || len(f.localAgent.prompts()) != 0 {
		t.Fatal("display commands should run in the window without prompting either agent")
	}
}

func TestPeerViewHeaderKeepsViewerVersion(t *testing.T) {
	m, _, _, _ := peerViewOnMini(t)
	m.peerViewVersion = "0.3.4"
	m.pendingReloadVer = "99.0.0"
	m.peerViewSessions = []peer.PeerTaskSummary{{State: core.StateRunning}, {NeedsInput: true}}
	for _, width := range []int{44, 90, 140} {
		m.width = width
		header, _, _ := strings.Cut(stripANSI(m.View()), "\n")
		if !strings.Contains(header, stripANSI(renderBrandTitle())) || !strings.Contains(header, "@mini") ||
			strings.Contains(header, "LIVE") || strings.Contains(header, "sessions)") {
			t.Fatalf("width %d lost the standard version or host: %q", width, header)
		}
		if width > 80 && !strings.Contains(header, "@mini v0.3.4") {
			t.Fatalf("missing distinct host version: %q", header)
		}
	}
}

func TestPeerViewFolderTabLabels(t *testing.T) {
	m := newSearchTestModel(t)
	ref := backend.PeerRef{ID: "host-id", Name: "dexians-mac-mini"}
	m.catalogHostFilter = ref.ID
	m.width, m.height = 74, 26
	m.catalogFolderFocus = true
	entries := []catalogEntry{
		{Host: ref, RemoteTaskID: "1", Title: "Session", Cwd: "/code/dxh", UpdatedAt: time.Now()},
		{Host: ref, RemoteTaskID: "2", Title: "Work", Cwd: "/code/microset", UpdatedAt: time.Now()},
		{Host: ref, RemoteTaskID: "3", Title: "Queue", Cwd: "/code/worker", UpdatedAt: time.Now()},
		{TaskID: "local", Title: "Laptop", Cwd: "/code/dxh", UpdatedAt: time.Now()},
	}
	m.catalogFolder = peerCatalogFolder(entries[0])
	tabs, _, rows := m.buildCatalogFrom(entries)
	if len(rows) != 1 || rows[0].RemoteTaskID != "1" {
		t.Fatalf("folder selection lost its host scope: %+v", rows)
	}
	bar := stripANSI(m.renderFolderBar(tabs, m.width, ""))
	if strings.Contains(bar, "mini") || strings.Contains(bar, " · ") || !strings.Contains(bar, "dxh") || !strings.Contains(bar, "microset") || !strings.Contains(bar, "worker") {
		t.Fatalf("unexpected single-host folder bar: %q", bar)
	}
	m.catalogHostFilter = ""
	tabs, _, _ = m.buildCatalogFrom(entries)
	labels := map[string]string{}
	for _, tab := range tabs {
		labels[tab.Cwd] = tab.Label
	}
	if labels[m.catalogFolder] != "dxh · "+ref.Name || labels["/code/dxh"] != "dxh" || labels[peerCatalogFolder(entries[1])] != "microset" {
		t.Fatalf("All hosts should qualify only ambiguous folders: %+v", labels)
	}
}

// TestPeerViewEditsAndDeletesHostNotes: e puts a host note in the composer and Ctrl+S saves it
// back over the original; x and y delete it on the host. Notes the view isn't shown stay out
// of reach.
func TestPeerViewEditsAndDeletesHostNotes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := startPeerViewOnMini(t, miniOpts{})
	m := f.m
	note, err := f.remoteMgr.SaveNote(f.remoteTask.ID, "First idea")
	if err != nil {
		t.Fatal(err)
	}
	other, err := f.remoteMgr.CreateTask("other", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hidden, err := f.remoteMgr.SaveNote(other.ID, "Other folder note")
	if err != nil {
		t.Fatal(err)
	}
	pumpPeerUntil(t, m, "the host's note", func() bool { return len(m.peerParked) == 1 && m.peerHasNoteEdit })

	pressPeer(m, tea.KeyRight)
	if view := stripANSI(m.View()); !strings.Contains(view, "e:edit x:del") && !strings.Contains(view, "e edit · x del") {
		t.Fatalf("expected edit and delete hints in the notes box:\n%s", view)
	}
	typePeer(m, "e")
	if m.sidebarFocused || string(m.inputRunes) != "First idea" || m.peerNoteEdit != note.ID {
		t.Fatalf("e should load the note for editing: composer %q, editing %q", string(m.inputRunes), m.peerNoteEdit)
	}
	runPeerCmd(typePeer(m, " revised"))
	runPeerCmd(pressPeer(m, tea.KeyCtrlS))
	pumpPeerUntil(t, m, "the edited note", func() bool {
		return len(m.peerParked) == 1 && m.peerParked[0].Note == "First idea revised" && len(m.inputRunes) == 0
	})
	if got, ok := f.remoteMgr.GetParked(note.ID); !ok || got.Note != "First idea revised" || len(f.remoteMgr.ListParked()) != 2 {
		t.Fatalf("expected the host note edited in place, got %+v (%d items)", got, len(f.remoteMgr.ListParked()))
	}
	if m.peerNoteEdit != "" || !strings.Contains(m.toast, "Updated note") {
		t.Fatalf("edit should finish with a toast, editing %q toast %q", m.peerNoteEdit, m.toast)
	}

	// A note from a folder this view isn't shown can't be edited or deleted by ID.
	m.peerNoteSave = &peerNoteSave{id: "probe", noteID: hidden.ID}
	runPeerCmd(m.sendPeerNoteEditCmd("probe", "update_note", hidden.ID, "overwritten"))
	pumpPeerUntil(t, m, "the host refusing a hidden note", func() bool { return m.peerNoteSave == nil })
	if got, _ := f.remoteMgr.GetParked(hidden.ID); got.Note != "Other folder note" || !strings.Contains(m.toast, "note not found") {
		t.Fatalf("hidden note changed or no refusal: %+v toast %q", got, m.toast)
	}

	pressPeer(m, tea.KeyRight)
	typePeer(m, "x")
	if m.noteDelConfirmID != note.ID {
		t.Fatalf("x should ask to confirm deleting %s, got %q", note.ID, m.noteDelConfirmID)
	}
	runPeerCmd(typePeer(m, "y"))
	pumpPeerUntil(t, m, "the note deleted on the host", func() bool { return len(m.peerParked) == 0 })
	if _, ok := f.remoteMgr.GetParked(note.ID); ok || !strings.Contains(m.toast, "Removed") {
		t.Fatalf("expected the host note deleted, toast %q", m.toast)
	}
	if _, ok := f.remoteMgr.GetParked(hidden.ID); !ok {
		t.Fatal("deleting one note removed another folder's note")
	}
	if n := len(f.remoteAgent.prompts()); n != 0 {
		t.Fatalf("note edits sent %d prompts", n)
	}
}

// TestPeerForkWorktreeJoinsItsProjectFolder: a fork on another host runs in a worktree under
// ~/.dxh/worktrees, which this computer can't resolve. The host names the project, and the
// fork gets that project's tab and heading instead of its own.
func TestPeerForkWorktreeJoinsItsProjectFolder(t *testing.T) {
	m := newSearchTestModel(t)
	ref := backend.PeerRef{ID: "host-id", Name: "mac-mini-1"}
	wt := "/Users/mini/.dxh/worktrees/microset-70f19e96/ui"
	m.catalogHosts = map[string]catalogHost{ref.ID: {ref: ref, online: true, tasks: []backend.PeerCatalogSession{
		{TaskID: "1", Name: "fork: UI", Harness: core.HarnessClaude, Cwd: wt, Project: "/Users/mini/code/microset", UpdatedAt: time.Now()},
		{TaskID: "2", Name: "Deploy check", Harness: core.HarnessClaude, Cwd: "/Users/mini/code/microset", UpdatedAt: time.Now()},
		{TaskID: "3", Name: "Server review", Harness: core.HarnessClaude, Cwd: "/Users/mini/code/dxh", UpdatedAt: time.Now()},
	}}}
	entries := m.remoteCatalogEntries()
	m.selectCatalogHost(ref.ID)
	tabs, groups, _ := m.buildCatalogFrom(entries)
	var labels []string
	for _, tab := range tabs {
		labels = append(labels, tab.Label)
	}
	slices.Sort(labels)
	if !slices.Equal(labels, []string{"All", "dxh", "microset"}) {
		t.Fatalf("the fork's worktree should share the microset tab, got %q", labels)
	}
	found := false
	for _, g := range groups {
		if g.Label == wt {
			t.Fatalf("the worktree got a heading of its own: %+v", g)
		}
		found = found || (g.Label == "/Users/mini/code/microset" && len(g.Entries) == 2)
	}
	if !found {
		t.Fatalf("expected both microset sessions under one heading: %+v", groups)
	}
	fork := entries[slices.IndexFunc(entries, func(e catalogEntry) bool { return e.RemoteTaskID == "1" })]
	if fork.Cwd != wt {
		t.Fatalf("the session should keep its real folder, got %q", fork.Cwd)
	}
	if row := stripANSI(strings.Join(m.renderCatalogRowLines(fork, false, "", "folder", 110), "\n")); !strings.Contains(row, "⑂ ui") {
		t.Fatalf("the fork's row should name its worktree: %q", row)
	}
	m.catalogFolder = peerCatalogFolder(fork)
	if _, _, rows := m.buildCatalogFrom(entries); len(rows) != 2 {
		t.Fatalf("the microset tab should list the fork and the ordinary session, got %+v", rows)
	}
}
