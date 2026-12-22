package backend

import (
	"strings"

	"github.com/dexianta/dxh/internal/manager"
)

// A window shows one session's timeline and reads it on every frame; while the session streams,
// every delta changes it. The socket client keeps the last timeline it got for each session and
// asks for what changed since (TimelineSince): usually the text a delta added to the last item,
// or a few new items, where the whole timeline is tens or hundreds of KB.

// TimelinePatch turns the timeline a window holds for a session into the current one.
type TimelinePatch struct {
	// Token names the timeline this patch produces; the window names it as its base next time.
	Token uint64
	// Base names the timeline the patch applies to; 0: Items is the whole timeline.
	Base uint64
	// Keep counts the base's leading items that stay as they are.
	Keep int
	// Grow, when set, keeps the base's item Keep too, with Grow appended to its text: a delta to
	// the message being written.
	Grow string
	// Items follow.
	Items []manager.TimelineItem
	// Grown lists the snapshot's text fields that only grew since the base. They are sent
	// empty: each is the base's value with Add appended. While a message streams they hold all
	// of it, so sending them whole would cost as much as sending the timeline whole.
	Grown []TextGrowth
}

// TextGrowth is what one of a snapshot's text fields gained.
type TextGrowth struct {
	Field string
	Add   string
}

// growingTexts are the snapshot's text fields that grow with the message being written.
var growingTexts = map[string]func(*manager.TaskSnapshot) *string{
	"LastAssistant": func(s *manager.TaskSnapshot) *string { return &s.LastAssistant },
	"LatestThought": func(s *manager.TaskSnapshot) *string { return &s.LatestThought },
}

// shrinkTexts empties now's text fields that only grew from base's, and says what they gained.
func shrinkTexts(base manager.TaskSnapshot, now *manager.TaskSnapshot) []TextGrowth {
	var out []TextGrowth
	for name, field := range growingTexts {
		was, is := *field(&base), field(now)
		if was != "" && strings.HasPrefix(*is, was) {
			out = append(out, TextGrowth{Field: name, Add: (*is)[len(was):]})
			*is = ""
		}
	}
	return out
}

// growTexts restores the text fields shrinkTexts emptied in snap, from base.
func growTexts(base manager.TaskSnapshot, snap *manager.TaskSnapshot, grown []TextGrowth) bool {
	for _, g := range grown {
		field, ok := growingTexts[g.Field]
		if !ok {
			return false
		}
		*field(snap) = *field(&base) + g.Add
	}
	return true
}

// metaOf is snap as SnapshotMeta and the session list give it: without its timeline.
func metaOf(snap manager.TaskSnapshot) manager.TaskSnapshot {
	snap.TimelineOmitted = len(snap.Timeline) > 0
	snap.Timeline = nil
	return snap
}

// DiffTimeline returns the patch from base, which the window holds as token baseToken, to now.
func DiffTimeline(baseToken uint64, base, now []manager.TimelineItem) TimelinePatch {
	keep := 0
	for keep < len(base) && keep < len(now) && base[keep].Equal(now[keep]) {
		keep++
	}
	p := TimelinePatch{Base: baseToken, Keep: keep}
	if keep < len(base) && keep < len(now) {
		was, is := base[keep], now[keep]
		grown := is
		grown.Text = was.Text
		if len(is.Text) > len(was.Text) && strings.HasPrefix(is.Text, was.Text) && grown.Equal(was) {
			p.Grow = is.Text[len(was.Text):]
			keep++
		}
	}
	p.Items = now[keep:]
	return p
}

// DiffSnapshot returns the patch from base, the snapshot the window holds as token baseToken, to
// now, and empties the text fields of now the patch carries as growth.
func DiffSnapshot(baseToken uint64, base manager.TaskSnapshot, now *manager.TaskSnapshot) TimelinePatch {
	p := DiffTimeline(baseToken, base.Timeline, now.Timeline)
	p.Grown = shrinkTexts(base, now)
	return p
}

// ApplyTimeline applies p to base, the timeline the window holds as token baseToken. It never
// writes into base, which the window may still be showing. ok is false when p applies to a
// timeline other than base.
func ApplyTimeline(baseToken uint64, base []manager.TimelineItem, p TimelinePatch) (items []manager.TimelineItem, ok bool) {
	if p.Base == 0 {
		if len(p.Items) == 0 {
			return nil, true
		}
		return p.Items, true
	}
	grow := 0
	if p.Grow != "" {
		grow = 1
	}
	if p.Base != baseToken || p.Keep+grow > len(base) {
		return nil, false
	}
	n := p.Keep + grow + len(p.Items)
	if n == 0 {
		return nil, true
	}
	items = make([]manager.TimelineItem, 0, n)
	items = append(items, base[:p.Keep]...)
	if grow == 1 {
		it := base[p.Keep]
		it.Text += p.Grow
		items = append(items, it)
	}
	return append(items, p.Items...), true
}
