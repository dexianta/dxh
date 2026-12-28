package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestExtractImageAttachmentsFromPasteAndTrailingInput(t *testing.T) {
	dir := t.TempDir()
	img1 := filepath.Join(dir, "pasted-image-20261201-130438-ABC.png")
	img2 := filepath.Join(dir, "Screen Shot 2026.png")
	pngBytes := []byte("\x89PNG\r\n\x1a\nfake-png-payload-1234567890")
	if err := os.WriteFile(img1, pngBytes, 0o644); err != nil {
		t.Fatalf("write img1: %v", err)
	}
	if err := os.WriteFile(img2, pngBytes, 0o644); err != nil {
		t.Fatalf("write img2: %v", err)
	}

	// 1. Direct paste of temp screenshot path.
	atts, ok := extractPastedImageAttachments(img1)
	if !ok || len(atts) != 1 || atts[0].MimeType != "image/png" || atts[0].Name != "" {
		t.Fatalf("expected clean auto-named png attachment, got ok=%v atts=%+v", ok, atts)
	}

	// 2. Finder drag-and-drop with backslash-escaped spaces + file:// URI.
	escaped := strings.ReplaceAll(img2, " ", `\ `)
	atts, ok = extractPastedImageAttachments(escaped)
	if !ok || len(atts) != 1 || atts[0].Name != "Screen Shot 2026.png" {
		t.Fatalf("expected escaped path attachment, got ok=%v atts=%+v", ok, atts)
	}
	atts, ok = extractPastedImageAttachments("file://" + img1)
	if !ok || len(atts) != 1 {
		t.Fatalf("expected file:// attachment, got ok=%v atts=%+v", ok, atts)
	}

	// 3. Normal prose is NOT misclassified as an attachment.
	if _, ok := extractPastedImageAttachments("check foo.png in the repo"); ok {
		t.Fatalf("expected prose mentioning foo.png NOT to be treated as image paste")
	}

	// 4. Character-by-character paste inside tmux (trailing path after existing prompt text).
	rem, att, ok := extractTrailingImagePath([]rune("look at this " + img1))
	if !ok || string(rem) != "look at this " || att.MimeType != "image/png" {
		t.Fatalf("expected trailing path extracted, got ok=%v rem=%q att=%+v", ok, string(rem), att)
	}
}

func TestComposerImagePasteChipsAndRemoval(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	task, err := mgr.CreateTask("img-test", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	m := newTestModel(mgr)
	m.width = 110
	m.height = 28
	m.mode = modeChat
	m.activeTaskID = task.ID

	imgPath := filepath.Join(t.TempDir(), "login-bug.png")
	if err := os.WriteFile(imgPath, []byte("\x89PNG\r\n\x1a\n1234567890"), 0o644); err != nil {
		t.Fatalf("write img: %v", err)
	}

	// Simulate bracketed paste of image path.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(imgPath), Paste: true})
	if len(m.attachments) != 1 {
		t.Fatalf("expected 1 attachment after paste, got %d (input=%q)", len(m.attachments), string(m.inputRunes))
	}
	if len(m.inputRunes) != 0 {
		t.Fatalf("expected raw path NOT left in inputRunes, got %q", string(m.inputRunes))
	}

	// Verify rendered view shows "▸ 📎 login-bug.png" line ABOVE the composer divider, left-aligned, with no yellow toast.
	view := m.View()
	plain := stripANSI(view)
	idxAtt := strings.Index(plain, "\n ▸ 📎 login-bug.png")
	idxPrompt := strings.Index(plain, "\n > ")
	if idxAtt < 0 || idxPrompt < 0 || idxAtt > idxPrompt {
		t.Fatalf("expected left-aligned ' ▸ 📎 login-bug.png' line ABOVE '> ' prompt in view (att=%d prompt=%d):\n%s", idxAtt, idxPrompt, plain)
	}
	if !strings.Contains(plain[idxAtt:idxPrompt], "────") {
		t.Fatalf("expected composer divider line between attachment row and '> ' prompt:\n%s", plain[idxAtt:idxPrompt])
	}
	if strings.Contains(plain, "Attached Image") || m.toast != "" {
		t.Fatalf("expected no yellow toast when attaching image, got toast=%q", m.toast)
	}
	assertLayoutFits(t, "chat-with-image-chip", view, m.width, m.height)

	// Backspace on empty input pops the attachment chip.
	m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	if len(m.attachments) != 0 {
		t.Fatalf("expected backspace on empty input to remove attachment, got %d", len(m.attachments))
	}
}

func TestSentAttachmentChipsClickableAndListedInF6(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	task, err := mgr.CreateTask("sent-img-test", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	imgDir := t.TempDir()
	imgPath := filepath.Join(imgDir, "ui-shot.png")
	var pngBuf strings.Builder
	_ = pngBuf
	// Write a tiny valid 1x1 PNG.
	tinyPNG := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53,
		0xde, 0x00, 0x00, 0x00, 0x0c, 0x49, 0x44, 0x41,
		0x54, 0x08, 0xd7, 0x63, 0xf8, 0xcf, 0xc0, 0x00,
		0x00, 0x03, 0x01, 0x01, 0x00, 0x18, 0xdd, 0x8d,
		0xb0, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4e,
		0x44, 0xae, 0x42, 0x60, 0x82,
	}
	if err := os.WriteFile(imgPath, tinyPNG, 0o600); err != nil {
		t.Fatalf("write png: %v", err)
	}
	if err := mgr.SendPromptWithAttachments(task.ID, "inspect this layout", []core.Attachment{
		{Path: imgPath, MimeType: "image/png", Name: "ui-shot.png", Size: int64(len(tinyPNG))},
	}); err != nil {
		t.Fatalf("SendPromptWithAttachments: %v", err)
	}

	m := newTestModel(mgr)
	defer m.Close()
	m.width = 110
	m.height = 28
	m.mode = modeChat
	m.activeTaskID = task.ID

	view := m.View()
	plain := stripANSI(view)
	if !strings.Contains(plain, "📎 ui-shot.png") {
		t.Fatalf("expected clickable sent attachment chip '📎 ui-shot.png' in chat view:\n%s", plain)
	}
	if strings.Contains(plain, "1 image(s)") {
		t.Fatalf("expected redundant '1 image(s)' badge replaced by attachment chip:\n%s", plain)
	}

	// Verify the rendered chip carries a clickable OSC 8 dxh-attach:// link.
	foundURL := ""
	for _, rawLine := range m.lastFrameLines {
		pl := stripANSI(rawLine)
		col := strings.Index(pl, "ui-shot.png")
		if col < 0 {
			continue
		}
		// Compute visual column before "ui-shot.png".
		visCol := len([]rune(pl[:col])) + 2
		if u, ok := extractOSC8LinkAt(rawLine, visCol); ok {
			foundURL = u
			break
		}
	}
	if !strings.HasPrefix(foundURL, sentAttachmentLinkPrefix) {
		t.Fatalf("expected OSC 8 %s link on sent chip, got %q", sentAttachmentLinkPrefix, foundURL)
	}

	// Verify F6 lists the sent image in Session images.
	m.Update(tea.KeyMsg{Type: tea.KeyF6})
	if m.artifacts == nil || len(m.artifacts.refs) != 1 || !strings.HasSuffix(m.artifacts.refs[0], "/ui-shot.png") {
		t.Fatalf("expected F6 to list sent image, got artifacts=%+v", m.artifacts)
	}
}
