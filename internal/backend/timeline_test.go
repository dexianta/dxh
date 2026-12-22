package backend

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

func tlItems(texts ...string) []manager.TimelineItem {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	out := make([]manager.TimelineItem, len(texts))
	for i, t := range texts {
		out[i] = manager.TimelineItem{Kind: "assistant", Harness: core.HarnessClaude, Text: t, Timestamp: at.Add(time.Duration(i) * time.Second)}
	}
	return out
}

func cloneItems(in []manager.TimelineItem) []manager.TimelineItem {
	out := make([]manager.TimelineItem, len(in))
	for i, it := range in {
		if it.Tool != nil {
			t := *it.Tool
			it.Tool = &t
		}
		out[i] = it
	}
	return out
}

// The patch from any timeline to any other rebuilds the other exactly, carries only what
// changed in the usual cases, and never touches the base the window still shows.
func TestTimelinePatchRebuildsTheTimeline(t *testing.T) {
	base := tlItems("q1", "a1", "q2", "a2 so far")
	base = append(base, manager.TimelineItem{Kind: "tool", Tool: &manager.ToolEntry{ID: "t1", Name: "read", Status: core.ToolRunning}})
	withTool := func(items []manager.TimelineItem, status core.ToolStatus) []manager.TimelineItem {
		out := cloneItems(items)
		out[4].Tool.Status = status
		return out
	}
	grown := cloneItems(base)
	grown[3].Text += " and more"
	streamingLast := cloneItems(base[:4])
	streamingNow := cloneItems(streamingLast)
	streamingNow[3].Text += " and more"

	cases := []struct {
		name       string
		base, now  []manager.TimelineItem
		keep       int
		grow       string
		sentLength int // items sent
	}{
		{"unchanged", base, cloneItems(base), 5, "", 0},
		{"the last message grew", streamingLast, streamingNow, 3, " and more", 0},
		{"a message before the last grew", base, grown, 3, " and more", 1},
		{"items appended", base, append(cloneItems(base), tlItems("q3")...), 5, "", 1},
		{"a tool finished", base, withTool(base, core.ToolCompleted), 4, "", 1},
		{"older turns loaded in front", base, append(tlItems("q0", "a0"), cloneItems(base)...), 0, "", 7},
		{"trimmed in front", base, cloneItems(base[2:]), 0, "", 3},
		{"emptied", base, nil, 0, "", 0},
		{"from nothing", nil, base, 0, "", 5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before, _ := json.Marshal(tc.base)
			p := DiffTimeline(7, tc.base, tc.now)
			if p.Keep != tc.keep || p.Grow != tc.grow || len(p.Items) != tc.sentLength {
				t.Fatalf("patch keep=%d grow=%q items=%d, want keep=%d grow=%q items=%d", p.Keep, p.Grow, len(p.Items), tc.keep, tc.grow, tc.sentLength)
			}
			var wire TimelinePatch
			roundTrip(t, p, &wire)
			got, ok := ApplyTimeline(7, tc.base, wire)
			if !ok {
				t.Fatal("patch didn't apply to its own base")
			}
			want, _ := json.Marshal(tc.now)
			have, _ := json.Marshal(got)
			if string(have) != string(want) {
				t.Fatalf("rebuilt\n%s\nwant\n%s", have, want)
			}
			if after, _ := json.Marshal(tc.base); string(after) != string(before) {
				t.Fatal("applying the patch wrote into the base")
			}
		})
	}
}

func TestTimelinePatchOnlyAppliesToItsBase(t *testing.T) {
	base := tlItems("a", "b")
	p := DiffTimeline(3, base, append(cloneItems(base), tlItems("c")...))
	if _, ok := ApplyTimeline(4, base, p); ok {
		t.Fatal("a patch applied to a base it wasn't made from")
	}
	if _, ok := ApplyTimeline(3, base[:1], p); ok {
		t.Fatal("a patch applied to a base too short for it")
	}
	whole := TimelinePatch{Items: base}
	if got, ok := ApplyTimeline(99, nil, whole); !ok || len(got) != 2 {
		t.Fatal("a whole timeline should apply over anything")
	}
}

// The text fields that hold the message being written travel as what they gained.
func TestSnapshotTextsTravelAsGrowth(t *testing.T) {
	base := manager.TaskSnapshot{LastAssistant: "Hello", LatestThought: "thinking", Summary: "s"}
	now := manager.TaskSnapshot{LastAssistant: "Hello world", LatestThought: "other", Summary: "s2"}
	sent := now
	p := DiffSnapshot(1, base, &sent)
	if sent.LastAssistant != "" || sent.LatestThought != "other" {
		t.Fatalf("sent LastAssistant=%q LatestThought=%q: only the grown field should be emptied", sent.LastAssistant, sent.LatestThought)
	}
	var wire TimelinePatch
	roundTrip(t, p, &wire)
	var got manager.TaskSnapshot
	roundTrip(t, sent, &got)
	if !growTexts(base, &got, wire.Grown) || !reflect.DeepEqual(got, now) {
		t.Fatalf("rebuilt %+v, want %+v", got, now)
	}
}

func roundTrip(t *testing.T, v, into any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatal(err)
	}
}
