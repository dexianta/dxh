package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/pixel"
)

// The scene's note shows just above its corner caption, never over the chat's text, and
// /pixel trivia hides it, remembered across restarts.
func TestSceneNoteShowsAboveTheCaptionAndCanBeHidden(t *testing.T) {
	m := pixelChatModel(t)
	m.width, m.height = 170, 44
	m.pix.Send(pixel.SceneHole, true)
	m.Update(tickMsg(time.Now()))
	view := strings.Split(stripANSI(m.View()), "\n")
	caption, note := -1, -1
	for y, line := range view {
		if strings.Contains(line, "✦ event horizon") {
			caption = y
		}
		if strings.Contains(line, "Hot spot: gas your message lit") {
			note = y
		}
	}
	if caption < 0 || note < 0 || note >= caption || caption-note > 5 {
		t.Fatalf("the note should sit just above the caption (note row %d, caption row %d):\n%s", note, caption, strings.Join(view, "\n"))
	}

	m.setPixelCommand("trivia")
	if strings.Contains(stripANSI(m.View()), "Hot spot: gas") || m.mgr.Setting(pixelTriviaSettingKey) != "off" {
		t.Fatal("/pixel trivia should hide the note and remember that")
	}
	if again := NewModel(m.mgr); !again.pixelTriviaOff {
		t.Fatal("a restarted dxh should keep the notes hidden")
	}
	m.setPixelCommand("trivia")
	if !strings.Contains(stripANSI(m.View()), "Hot spot: gas") {
		t.Fatal("/pixel trivia again should bring the note back")
	}
}

// Where the chat's text reaches the rows above the caption, the note stays out of its way.
func TestSceneNoteNeverCoversTheChat(t *testing.T) {
	m := replyChatModel(t, 100, 24)
	m.pixelScene, m.pixelArtOff, m.focused = pixel.SceneHole, false, true
	m.pix.Send(pixel.SceneHole, true)
	m.Update(tickMsg(time.Now()))
	view := stripANSI(m.View())
	if strings.Contains(view, "Hot spot: gas") {
		t.Fatalf("the note shouldn't be drawn where the chat's text runs:\n%s", view)
	}
}
