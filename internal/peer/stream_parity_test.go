package peer

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/workspace"
)

// streamCatcher is an agent that records each prompt (with its images) and ends the turn.
type streamCatcher struct {
	events chan core.Event
	mu     sync.Mutex
	texts  []string
	atts   [][]core.Attachment
}

func (c *streamCatcher) Harness() core.Harness     { return core.HarnessClaude }
func (c *streamCatcher) Events() <-chan core.Event { return c.events }
func (c *streamCatcher) Start(context.Context, adapter.StartOptions) (string, error) {
	return "native-1", nil
}
func (c *streamCatcher) Resume(context.Context, string, adapter.StartOptions) error { return nil }
func (c *streamCatcher) Cancel(context.Context) error                               { return nil }
func (c *streamCatcher) Respond(context.Context, core.InputDecision) error          { return nil }
func (c *streamCatcher) Close() error                                               { return nil }
func (c *streamCatcher) Prompt(ctx context.Context, text string) error {
	return c.PromptMultimodal(ctx, text, nil)
}
func (c *streamCatcher) PromptMultimodal(_ context.Context, text string, atts []core.Attachment) error {
	c.mu.Lock()
	c.texts = append(c.texts, text)
	c.atts = append(c.atts, append([]core.Attachment(nil), atts...))
	c.mu.Unlock()
	go func() { c.events <- core.Event{Type: core.EventTurnDone, Timestamp: time.Now()} }()
	return nil
}

func (c *streamCatcher) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.texts)
}

// pngBytes is n bytes that sniff as a PNG.
func pngBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	copy(b, "\x89PNG\r\n\x1a\n")
	return b
}

// TestPeerStreamListsTheSessionsFilesOnTheHost: list_files answers with the files in the
// session's folder as this host lists them; the viewer names only the session.
func TestPeerStreamListsTheSessionsFilesOnTheHost(t *testing.T) {
	srv, st, mgr, _ := startTestPeerNode(t, "mini")
	var mu sync.Mutex
	var listed []string
	srv.listFiles = func(cwd string) []string {
		mu.Lock()
		listed = append(listed, cwd)
		mu.Unlock()
		return []string{"mini-only/plan.md", "cmd/mini/main.go"}
	}
	task, err := mgr.CreateTask("mini-work", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stream := pairedStream(t, srv, st, "laptop", "", task.ID)

	// Its state frames say it lists files and takes images.
	if err := stream.Send(StreamAction{Type: "select_task", TaskID: task.ID}); err != nil {
		t.Fatal(err)
	}
	if env := nextFrame(t, stream, "state"); !slices.Contains(env.Features, PeerFeatureFiles) || !slices.Contains(env.Features, PeerFeatureImages) {
		t.Fatalf("state frame features = %v, want files and images", env.Features)
	}

	if err := stream.Send(StreamAction{Type: "list_files", TaskID: task.ID}); err != nil {
		t.Fatal(err)
	}
	env := nextFrame(t, stream, "files")
	if env.Error != "" || env.SelectedTaskID != task.ID || strings.Join(env.Files, ",") != "mini-only/plan.md,cmd/mini/main.go" {
		t.Fatalf("files frame = %+v", env)
	}
	mu.Lock()
	got := append([]string(nil), listed...)
	mu.Unlock()
	if len(got) != 1 || got[0] != task.Cwd {
		t.Fatalf("listed %v, want the session's own folder %q", got, task.Cwd)
	}

	// A viewer capped at ask can't prompt an auto session, so it gets no file list for it.
	capped := pairedStream(t, srv, st, "phone-ish", core.PermAsk, task.ID)
	if err := mgr.SetPermissionMode(task.ID, core.PermAuto); err != nil {
		t.Fatal(err)
	}
	if err := capped.Send(StreamAction{Type: "list_files", TaskID: task.ID}); err != nil {
		t.Fatal(err)
	}
	if env := nextFrame(t, capped, "files"); env.Error == "" || len(env.Files) != 0 {
		t.Fatalf("an ask-capped viewer got files of an auto session: %+v", env)
	}
}

func TestCapFileListStaysInsideAFrame(t *testing.T) {
	many := make([]string, workspace.MaxFiles+100)
	for i := range many {
		many[i] = "a.go"
	}
	if got := capFileList(many); len(got) != workspace.MaxFiles {
		t.Fatalf("kept %d paths, want %d", len(got), workspace.MaxFiles)
	}
	long := make([]string, 3000)
	for i := range long {
		long[i] = strings.Repeat("d/", 300) + "f.go"
	}
	got := capFileList(long)
	size := 0
	for _, f := range got {
		size += len(f) + 3
	}
	if size > maxPeerFilesReplyBytes || len(got) == 0 || len(got) == len(long) {
		t.Fatalf("kept %d long paths (%d bytes), want some, within %d bytes", len(got), size, maxPeerFilesReplyBytes)
	}
}

// TestPeerStreamPromptWithImages: images go as bytes, bigger than the stream's old 2 MB message
// limit; the host checks and saves them under names of its own and hands the session the
// saved files.
func TestPeerStreamPromptWithImages(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	srv, st, mgr, _ := startTestPeerNode(t, "mini")
	agent := &streamCatcher{events: make(chan core.Event, 16)}
	mgr.SetAdapterFactory(func(core.Harness) (adapter.Adapter, error) { return agent, nil })
	task, err := mgr.CreateTask("mini-work", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stream := pairedStream(t, srv, st, "laptop", "", task.ID)

	shot := pngBytes(t, 5<<20)
	if err := stream.Send(StreamAction{Type: "send_prompt_images", ID: "img-1", TaskID: task.ID, Text: "what is this", Images: []StreamImage{
		{Name: "../../elsewhere/shot.png", Data: shot},
	}}); err != nil {
		t.Fatal(err)
	}
	if env := nextFrame(t, stream, "action_result"); !env.OK || env.ReplyTo != "img-1" {
		t.Fatalf("expected the prompt's OK, naming it, got %+v", env)
	}
	deadline := time.Now().Add(5 * time.Second)
	for agent.count() < 1 {
		if time.Now().After(deadline) {
			t.Fatal("the session never got the prompt")
		}
		time.Sleep(10 * time.Millisecond)
	}
	agent.mu.Lock()
	text, atts := agent.texts[0], agent.atts[0]
	agent.mu.Unlock()
	if text != "what is this" || len(atts) != 1 {
		t.Fatalf("session got %q with %d images", text, len(atts))
	}
	saved := atts[0]
	if filepath.Dir(saved.Path) != filepath.Join(home, ".dxh", "remote-uploads") || saved.Name != "shot.png" || saved.MimeType != "image/png" {
		t.Fatalf("saved as %+v", saved)
	}
	if b, err := os.ReadFile(saved.Path); err != nil || !bytes.Equal(b, shot) {
		t.Fatalf("saved image differs (err %v)", err)
	}
	if fi, err := os.Stat(saved.Path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("saved image mode = %v (err %v), want 0600", fi.Mode().Perm(), err)
	}

	// Refused, and nothing sent: no images (a relay that dropped them), not an image, too many.
	nine := make([]StreamImage, MaxStreamImages+1)
	for i := range nine {
		nine[i] = StreamImage{Data: pngBytes(t, 64)}
	}
	for i, act := range []StreamAction{
		{Type: "send_prompt_images", TaskID: task.ID, Text: "images got lost"},
		{Type: "send_prompt_images", TaskID: task.ID, Images: []StreamImage{{Name: "x.png", Data: []byte("<html>not an image</html>")}}},
		{Type: "send_prompt_images", TaskID: task.ID, Images: nine},
	} {
		act.ID = "refused-" + string(rune('a'+i))
		if err := stream.Send(act); err != nil {
			t.Fatal(err)
		}
		if env := nextFrame(t, stream, "action_result"); env.OK || env.Error == "" || env.ReplyTo != act.ID {
			t.Fatalf("expected %q with %d images refused, naming %s, got %+v", act.Text, len(act.Images), act.ID, env)
		}
	}

	// A viewer capped at ask can't prompt an auto session, with images either.
	capped := pairedStream(t, srv, st, "phone-ish", core.PermAsk, task.ID)
	if err := mgr.SetPermissionMode(task.ID, core.PermAuto); err != nil {
		t.Fatal(err)
	}
	if err := capped.Send(StreamAction{Type: "send_prompt_images", TaskID: task.ID, Images: []StreamImage{{Data: pngBytes(t, 64)}}}); err != nil {
		t.Fatal(err)
	}
	if env := nextFrame(t, capped, "action_result"); env.OK || !strings.Contains(env.Error, "max_permission=ask") {
		t.Fatalf("expected the ask cap to refuse, got %+v", env)
	}
	time.Sleep(50 * time.Millisecond)
	if n := agent.count(); n != 1 {
		t.Fatalf("refused prompts reached the session: %d prompts", n)
	}
	entries, _ := os.ReadDir(filepath.Join(home, ".dxh", "remote-uploads"))
	if len(entries) != 1 {
		t.Fatalf("refused prompts left files behind: %d in the upload folder", len(entries))
	}
}
