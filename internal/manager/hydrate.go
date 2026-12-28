package manager

import (
	"encoding/binary"
	"hash/fnv"
	"io"
	"time"

	"github.com/dexianta/dxh/internal/discover"
)

// hydrationMark records the history a task's timeline was last rebuilt from and what the
// timeline looked like right after, so the transcript watcher can skip rebuilding the
// timeline and rewriting the event store when a transcript change (tool output, bookkeeping
// rows) leaves the hydrated history unchanged.
type hydrationMark struct {
	sig      uint64
	n        int
	lastKind string
	lastText string
	lastTS   time.Time
}

// historySignature fingerprints hydrated history items.
func historySignature(hist []discover.HistoryMessage) uint64 {
	h := fnv.New64a()
	var num [8]byte
	str := func(s string) {
		binary.LittleEndian.PutUint64(num[:], uint64(len(s)))
		_, _ = h.Write(num[:])
		_, _ = io.WriteString(h, s)
	}
	for _, m := range hist {
		str(m.Role)
		str(m.Text)
		str(m.ToolName)
		str(m.ToolInfo)
		str(string(m.ToolState))
		binary.LittleEndian.PutUint64(num[:], uint64(m.Timestamp.UnixNano()))
		_, _ = h.Write(num[:])
		for _, st := range m.Steps {
			str(st.Title)
			str(st.Status)
		}
		for _, att := range m.Attachments {
			str(att.Ref)
			str(att.Name)
		}
	}
	return h.Sum64() | 1 // never 0, so a zero mark never matches
}

func (mt *managedTask) markHydrated(sig uint64) {
	mt.hydrated = hydrationMark{sig: sig, n: len(mt.timeline)}
	if n := len(mt.timeline); n > 0 {
		last := mt.timeline[n-1]
		mt.hydrated.lastKind, mt.hydrated.lastText, mt.hydrated.lastTS = last.Kind, last.Text, last.Timestamp
	}
}

// hydrationUnchanged reports whether re-applying history with signature sig would rebuild
// exactly the timeline the task already shows (what came before the thread never changes).
func (mt *managedTask) hydrationUnchanged(sig uint64) bool {
	h := mt.hydrated
	if h.sig == 0 || h.sig != sig || len(mt.timeline) != h.n {
		return false
	}
	if h.n == 0 {
		return true
	}
	last := mt.timeline[h.n-1]
	return last.Kind == h.lastKind && last.Text == h.lastText && last.Timestamp.Equal(h.lastTS)
}
