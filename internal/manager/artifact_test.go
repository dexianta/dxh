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

func TestSentUserImageSurvivesSourceRemovalRestartAndHydration(t *testing.T) {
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
	imgDir := t.TempDir()
	makePNG := func(name string, w, h int) (string, []byte) {
		var buf bytes.Buffer
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(imgDir, name)
		if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		return p, buf.Bytes()
	}
	p1, b1 := makePNG("bug-shot.png", 24, 16)
	p2, b2 := makePNG("detail.png", 18, 12)

	m, st := start()
	m.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, _ string) {
			f.events <- core.Event{Type: core.EventTextDelta, Text: "Got both images."}
			f.events <- core.Event{Type: core.EventTurnDone}
		}, nil), nil
	})
	task, err := m.CreateTask("img-persist", core.HarnessClaude, project)
	if err != nil {
		t.Fatal(err)
	}
	err = m.SendPromptWithAttachments(task.ID, "check these two", []core.Attachment{
		{Path: p1, MimeType: "image/png", Name: "bug-shot.png", Size: int64(len(b1))},
		{Path: p2, MimeType: "image/png", Name: "detail.png", Size: int64(len(b2))},
	})
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 3*time.Second, func() bool {
		snap, ok := m.Snapshot(task.ID)
		return ok && snap.Task.State == core.StateIdle && len(snap.Timeline) >= 2
	})
	snap, _ := m.Snapshot(task.ID)
	var sentTS time.Time
	var sentAtts []core.Attachment
	for _, it := range snap.Timeline {
		if it.Kind == "user" {
			sentTS = it.Timestamp
			sentAtts = it.Attachments
			break
		}
	}
	if len(sentAtts) != 2 || !strings.HasPrefix(sentAtts[0].Ref, core.ArtifactPrefix) || !strings.HasPrefix(sentAtts[1].Ref, core.ArtifactPrefix) {
		t.Fatalf("expected 2 captured artifact refs on user item, got %+v", sentAtts)
	}
	m.Close()
	st.Close()

	// Remove original source files on disk, then restart Manager.
	_ = os.Remove(p1)
	_ = os.Remove(p2)
	m, st = start()
	defer st.Close()
	defer m.Close()

	snap2, _ := m.Snapshot(task.ID)
	if len(snap2.Timeline) == 0 || len(snap2.Timeline[0].Attachments) != 2 || snap2.Timeline[0].Attachments[0].Ref != sentAtts[0].Ref {
		t.Fatalf("restarted timeline lost sent attachments: %+v", snap2.Timeline)
	}
	art1, err := m.ReadArtifact(task.ID, sentAtts[0].Ref)
	if err != nil || art1.Name != "bug-shot.png" || !bytes.Equal(art1.Data, b1) {
		t.Fatalf("ReadArtifact(1) failed after source removal: %+v err=%v", art1.Name, err)
	}
	art2, err := m.ReadArtifact(task.ID, sentAtts[1].Ref)
	if err != nil || art2.Name != "detail.png" || !bytes.Equal(art2.Data, b2) {
		t.Fatalf("ReadArtifact(2) failed after source removal: %+v err=%v", art2.Name, err)
	}

	// Native transcript re-hydration restores remembered attachments ONLY on the matching turn
	// and never bleeds onto an unrelated later turn with the same text.
	hist := []discover.HistoryMessage{
		{Role: "user", Text: "▸ 📎 2 image(s)\ncheck these two", Timestamp: sentTS.Add(2 * time.Second)},
		{Role: "user", Text: "check these two", Timestamp: sentTS.Add(10 * time.Minute)},
		// Inline base64 user image imported from outside dxh (e.g. Claude CLI).
		{Role: "user", Text: "▸ 📎 1 image(s)", Images: []discover.HistoryImage{{Name: "external.png", MimeType: "image/png", Data: b1}}, Timestamp: sentTS.Add(15 * time.Minute)},
	}
	m.hydrateArtifactLinksForSession(task.ID, project, "native-1", hist)
	if len(hist[0].Attachments) != 2 || hist[0].Attachments[0].Ref != sentAtts[0].Ref {
		t.Fatalf("hydrated turn 0 missed remembered attachments: %+v", hist[0].Attachments)
	}
	if len(hist[1].Attachments) != 0 {
		t.Fatalf("unrelated turn 1 should not inherit attachments: %+v", hist[1].Attachments)
	}
	if len(hist[2].Attachments) != 1 || !strings.HasPrefix(hist[2].Attachments[0].Ref, core.ArtifactPrefix) {
		t.Fatalf("inline base64 external image not imported: %+v", hist[2].Attachments)
	}
	if len(hist[2].Images) != 0 {
		t.Fatal("raw HistoryImage bytes should be cleared after artifact import")
	}

	// Oversized image is cleanly downscaled to fit within core.MaxArtifactBytes.
	big := image.NewRGBA(image.Rect(0, 0, 1800, 1200))
	for y := 0; y < 1200; y++ {
		for x := 0; x < 1800; x++ {
			off := big.PixOffset(x, y)
			big.Pix[off] = uint8((x*37 + y*17) ^ (x >> 2))
			big.Pix[off+1] = uint8((x*13 + y*53) ^ (y >> 1))
			big.Pix[off+2] = uint8((x*71 + y*29) ^ ((x + y) >> 3))
			big.Pix[off+3] = 255
		}
	}
	var bigBuf bytes.Buffer
	if err := png.Encode(&bigBuf, big); err != nil {
		t.Fatal(err)
	}
	if bigBuf.Len() <= core.MaxArtifactBytes {
		t.Fatalf("expected test PNG > MaxArtifactBytes, got %d", bigBuf.Len())
	}
	scaledArt, err := prepareUserArtifactBytes(bigBuf.Bytes(), "retina.png")
	if err != nil {
		t.Fatalf("prepareUserArtifactBytes oversized failed: %v", err)
	}
	if scaledArt.MIME != "image/jpeg" || len(scaledArt.Data) > core.MaxArtifactBytes || !strings.HasSuffix(scaledArt.Name, ".jpg") {
		t.Fatalf("unexpected scaled artifact: mime=%q name=%q bytes=%d", scaledArt.MIME, scaledArt.Name, len(scaledArt.Data))
	}
}
