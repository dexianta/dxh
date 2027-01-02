package manager

import (
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func TestExtractSessionMentionRefs(t *testing.T) {
	in := strings.Join([]string{
		"# Heading should be ignored",
		"## Subheading ignored too",
		"Ask #reviewer, check #\"Audit Runner\" and C# plus #123.",
		"```",
		"#inside-fence should be ignored",
		"```",
		"Also check #reviewer again.",
	}, "\n")
	got := extractSessionMentionRefs(in)
	want := []string{"reviewer", "Audit Runner", "123"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ref[%d] = %q, want %q (all=%v)", i, got[i], want[i], got)
		}
	}
}

func TestSessionMentionWireResolution(t *testing.T) {
	m := newTestManagerForMessaging(t)
	dirA := t.TempDir()
	dirB := t.TempDir()

	cur, err := m.CreateTask("main", core.HarnessCodex, dirA)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := m.CreateTask("reviewer", core.HarnessClaude, dirA)
	if err != nil {
		t.Fatal(err)
	}
	spaced, err := m.CreateTask("Audit Runner", core.HarnessAgy, dirB)
	if err != nil {
		t.Fatal(err)
	}

	m.mu.Lock()
	mt := m.tasks[cur.ID]
	// Matching #session mentions append wire-only context while preserving clean display text.
	wire, ev := m.preparePromptLocked(mt, queuedPrompt{text: `check #reviewer and #"Audit Runner" and #999`}, time.Now())
	m.mu.Unlock()

	if strings.Contains(ev.Text, "[dxh session references:") {
		t.Fatalf("visible timeline event should stay clean, got %q", ev.Text)
	}
	if !strings.Contains(wire, "#reviewer -> id="+rev.ID) {
		t.Fatalf("expected wire prompt to resolve #reviewer (%s), got:\n%s", rev.ID, wire)
	}
	if !strings.Contains(wire, `#"Audit Runner" -> id=`+spaced.ID) {
		t.Fatalf("expected wire prompt to resolve quoted spaced session (%s), got:\n%s", spaced.ID, wire)
	}
	if strings.Contains(wire, "#999") && strings.Contains(wire, "999 ->") {
		t.Fatalf("non-matching #999 should not resolve: %s", wire)
	}

	// Non-matching # text (e.g. PR numbers / headings) leaves wire completely untouched.
	m.mu.Lock()
	plainWire, _ := m.preparePromptLocked(mt, queuedPrompt{text: "fix issue #123 and ## notes"}, time.Now())
	m.mu.Unlock()
	if plainWire != "fix issue #123 and ## notes" {
		t.Fatalf("expected non-matching # prompt unchanged, got %q", plainWire)
	}

	// Work-mode sessions do not receive CLI bridge instructions.
	workTask, err := m.CreateTask("work-chat", core.HarnessWork, dirA)
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	workWire, _ := m.preparePromptLocked(m.tasks[workTask.ID], queuedPrompt{text: "ask #reviewer"}, time.Now())
	m.mu.Unlock()
	if strings.Contains(workWire, "[dxh session references:") {
		t.Fatalf("work-mode session should not receive CLI bridge reference block, got %q", workWire)
	}
}
