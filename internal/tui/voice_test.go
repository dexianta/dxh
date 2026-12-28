package tui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
	"github.com/dexianta/dxh/internal/voice"
)

type fakeVoiceRec struct {
	mu        sync.Mutex
	snap      voice.RecorderSnapshot
	pcm       []byte
	stopErr   error
	cancelled bool
	stopped   bool
}

func (f *fakeVoiceRec) Stop() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = true
	return append([]byte(nil), f.pcm...), f.stopErr
}

func (f *fakeVoiceRec) Cancel() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancelled = true
}

func (f *fakeVoiceRec) Snapshot() voice.RecorderSnapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snap
}

func newVoiceTestModel(t *testing.T) (*Model, *manager.Manager, core.Task) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mgr.Close() })
	task, err := mgr.CreateTask("voice-chat", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := newTestModel(mgr)
	t.Cleanup(func() { m.Close() })
	m.width = 110
	m.height = 30
	m.mode = modeChat
	m.activeTaskID = task.ID
	return m, mgr, task
}

func TestTUIVoiceRecordStopTranscribeAndAppendToDraft(t *testing.T) {
	m, _, _ := newVoiceTestModel(t)
	rec := &fakeVoiceRec{
		pcm: []byte("fake-audible-pcm"),
		snap: voice.RecorderSnapshot{
			Elapsed: 4 * time.Second,
			Samples: []voice.LevelSample{
				{Level: 0.05}, {Level: 0.35}, {Level: 0.72}, {Level: 0.95, Hot: true}, {Level: 0.4},
			},
			HasAudio: true,
		},
	}
	m.voiceHooks = &voiceDriver{
		start: func(context.Context) (voiceRecorder, error) { return rec, nil },
		transcribe: func(_ context.Context, pcm []byte) (string, error) {
			if string(pcm) != "fake-audible-pcm" {
				t.Errorf("unexpected pcm %q", string(pcm))
			}
			return "check the login handler", nil
		},
	}

	// Pre-populate an existing draft; dictation should append cleanly with a space.
	m.inputRunes = []rune("Please")
	m.inputPos = len(m.inputRunes)

	// Start voice via Alt+M.
	_, tickCmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("m"), Alt: true})
	if m.voice == nil || m.voice.phase != voiceRecording || tickCmd == nil {
		t.Fatalf("expected active recording after Alt+M, got voice=%+v cmd=%v", m.voice, tickCmd != nil)
	}
	// Drive one tick so live waveform & timer update.
	m.Update(voiceTickMsg{id: m.voice.id})

	// Render at all standard terminal sizes and verify layout fits with zero overflow.
	for _, sz := range [][2]int{{76, 24}, {100, 32}, {140, 36}} {
		m.width, m.height = sz[0], sz[1]
		view := m.View()
		plain := stripANSI(view)
		if !strings.Contains(plain, "0:04") || !strings.Contains(plain, "Enter stop") {
			t.Fatalf("expected timer and stop hint at %dx%d:\n%s", sz[0], sz[1], plain)
		}
		assertLayoutFits(t, "voice-recording", view, sz[0], sz[1])
	}

	// Stop recording with Enter -> transitions to transcribing, then inserts text cleanly.
	_, stopCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.voice == nil || m.voice.phase != voiceTranscribing || stopCmd == nil {
		t.Fatalf("expected transcribing after Enter, got voice=%+v", m.voice)
	}
	viewTrans := m.View()
	if !strings.Contains(stripANSI(viewTrans), "Transcribing") {
		t.Fatalf("expected Transcribing bar:\n%s", stripANSI(viewTrans))
	}
	assertLayoutFits(t, "voice-transcribing", viewTrans, m.width, m.height)

	_, trCmd := m.Update(stopCmd())
	if trCmd == nil {
		t.Fatal("expected transcribe command after recorder stopped")
	}
	m.Update(trCmd())

	if m.voice != nil {
		t.Fatalf("expected voice mode closed after transcription, got %+v", m.voice)
	}
	if got := string(m.inputRunes); got != "Please check the login handler" {
		t.Fatalf("composer = %q, want %q", got, "Please check the login handler")
	}
}

func TestTUIVoiceAutoSendRetryLimitAndCancel(t *testing.T) {
	m, mgr, task := newVoiceTestModel(t)
	rec := &fakeVoiceRec{
		pcm:  []byte("pcm-bytes"),
		snap: voice.RecorderSnapshot{Elapsed: 2 * time.Second, HasAudio: true},
	}
	attempts := 0
	m.voiceHooks = &voiceDriver{
		start: func(context.Context) (voiceRecorder, error) { return rec, nil },
		transcribe: func(context.Context, []byte) (string, error) {
			attempts++
			if attempts == 1 {
				return "", errors.New("whisper busy")
			}
			return "ship the release now", nil
		},
	}

	// Start via `/voice` slash command.
	_, cmd := m.executeSlashCommand(manager.TaskSnapshot{Task: task}, "voice", "")
	if m.voice == nil || cmd == nil {
		t.Fatal("expected /voice to start recording")
	}
	// Simulate hitting the 2:00 recording cap: audio must be preserved in voiceRecorded.
	rec.mu.Lock()
	rec.snap = voice.RecorderSnapshot{Elapsed: voice.MaxRecordDuration, Done: true, ReachedLimit: true, HasAudio: true}
	rec.mu.Unlock()
	m.Update(voiceTickMsg{id: m.voice.id})
	if m.voice == nil || m.voice.phase != voiceRecorded || len(m.voice.pcm) == 0 {
		t.Fatalf("expected audio preserved in voiceRecorded at 2:00 cap, got %+v", m.voice)
	}
	if !strings.Contains(stripANSI(m.View()), "Recorded 2:00") {
		t.Fatalf("expected Recorded 2:00 bar:\n%s", stripANSI(m.View()))
	}

	// Press Alt+S to transcribe & auto-send -> first attempt fails -> enters voiceRetry keeping PCM.
	_, trCmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s"), Alt: true})
	if trCmd == nil {
		t.Fatal("expected transcribe cmd on Alt+S from voiceRecorded")
	}
	m.Update(trCmd())
	if m.voice == nil || m.voice.phase != voiceRetry || len(m.voice.pcm) == 0 {
		t.Fatalf("expected voiceRetry preserving PCM after failure, got %+v", m.voice)
	}
	retryView := m.View()
	if !strings.Contains(stripANSI(retryView), "Enter retry") {
		t.Fatalf("expected Enter retry prompt:\n%s", stripANSI(retryView))
	}

	// Retry via mouse click on "Enter retry" -> succeeds and auto-sends prompt!
	_, retryCmd := m.Update(tea.MouseMsg{
		X: m.voice.stopX0 + 1, Y: m.voice.barY,
		Action: tea.MouseActionPress, Button: tea.MouseButtonLeft,
	})
	if retryCmd == nil {
		t.Fatal("expected retry command from clicking Enter retry")
	}
	m.Update(retryCmd())
	if m.voice != nil {
		t.Fatalf("expected voice closed after auto-send, got %+v", m.voice)
	}
	snap, _ := mgr.Snapshot(task.ID)
	found := false
	for _, it := range snap.Timeline {
		if it.Kind == "user" && strings.Contains(it.Text, "ship the release now") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected auto-sent transcript in timeline, got %+v", snap.Timeline)
	}

	// Start again and cancel via Esc: existing draft is preserved and recorder is cancelled.
	rec2 := &fakeVoiceRec{snap: voice.RecorderSnapshot{Elapsed: time.Second}}
	m.voiceHooks.start = func(context.Context) (voiceRecorder, error) { return rec2, nil }
	m.inputRunes = []rune("keep me")
	m.inputPos = len(m.inputRunes)
	m.startVoice(false)
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.voice != nil {
		t.Fatal("expected Esc to close voice mode")
	}
	if string(m.inputRunes) != "keep me" {
		t.Fatalf("Esc corrupted existing draft: %q", string(m.inputRunes))
	}
	// Verify chat keymap documents Alt+M and /voice.
	if !keymapHas(chatKeymap(), "Alt+M") || !keymapHas(chatKeymap(), "/voice") {
		t.Fatal("chatKeymap must list Alt+M and /voice")
	}
}
