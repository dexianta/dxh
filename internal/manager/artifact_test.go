package manager

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/store"
)

func TestSessionImageSurvivesSourceRemovalAndRestart(t *testing.T) {
	db := filepath.Join(t.TempDir(), "dxh.db")
	start := func() (*Manager, *store.Store) {
		st, err := store.Open(db)
		if err != nil {
			t.Fatal(err)
		}
		m, err := New(st, "")
		if err != nil {
			t.Fatal(err)
		}
		return m, st
	}
	project := t.TempDir()
	file := filepath.Join(t.TempDir(), "review screen.png")
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 20, 10))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	raw := "Open [Phone mockup](<" + file + ">)"
	m, st := start()
	m.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, _ string) {
			f.events <- core.Event{Type: core.EventTextDelta, Text: raw[:15]}
			f.events <- core.Event{Type: core.EventTextDelta, Text: raw[15:]}
			f.events <- core.Event{Type: core.EventTurnDone}
		}, nil), nil
	})
	task, err := m.CreateTask("preview", core.HarnessCodex, project)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.SendPrompt(task.ID, "Show the mockup"); err != nil {
		t.Fatal(err)
	}
	find := func(m *Manager) string {
		snap, _ := m.Snapshot(task.ID)
		for _, it := range snap.Timeline {
			if strings.Contains(it.Text, core.ArtifactPrefix) {
				return strings.TrimSuffix(strings.SplitN(it.Text, "](", 2)[1], ")")
			}
		}
		return ""
	}
	waitUntil(t, 3*time.Second, func() bool { return find(m) != "" })
	ref := find(m)
	m.Close()
	st.Close()
	if err = os.Remove(file); err != nil {
		t.Fatal(err)
	}
	m, st = start()
	defer st.Close()
	defer m.Close()
	if got := find(m); got != ref {
		t.Fatalf("restored link = %q, want %q", got, ref)
	}
	a, err := m.ReadArtifact(task.ID, ref)
	if err != nil || a.Name != "review screen.png" || !bytes.Equal(a.Data, data.Bytes()) {
		t.Fatalf("restored attachment %q: %v", a.Name, err)
	}
	if _, err = m.ReadArtifact("other-session", ref); err == nil {
		t.Fatal("cross-session read")
	}
	hist := []discover.HistoryMessage{{Role: "assistant", Text: raw}}
	m.hydrateArtifactLinks(task.ID, project, hist)
	if !strings.Contains(hist[0].Text, ref) {
		t.Fatal("native history refresh lost attachment")
	}
}
