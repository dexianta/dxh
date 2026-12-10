package tui

import (
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
)

const (
	toastInfoDuration  = 3 * time.Second
	toastErrorDuration = 8 * time.Second
	toastHistoryMax    = 60
)

// toastEntry is one remembered toast, viewable via /log (or L in Catalog).
type toastEntry struct {
	At   time.Time
	Text string
	Err  bool
}

// showToast is the single funnel for every toast: it sets the visible line, resets the
// error flag and records the message in the in-memory history.
func (m *Model) showToast(msg string, d time.Duration, isErr bool) {
	// Toasts and /log rows are one line each: flatten multi-line messages (e.g. raw git
	// stderr "fatal: …\nhint: …") so they can't push the layout past the screen.
	msg = strings.Join(strings.Fields(msg), " ")
	m.toast = msg
	m.toastErr = isErr
	m.toastUntil = time.Now().Add(d)
	if msg == "" {
		return
	}
	if n := len(m.toastLog); n > 0 && m.toastLog[n-1].Text == msg && m.toastLog[n-1].Err == isErr {
		m.toastLog[n-1].At = time.Now()
		return
	}
	m.toastLog = append(m.toastLog, toastEntry{At: time.Now(), Text: msg, Err: isErr})
	if len(m.toastLog) > toastHistoryMax {
		m.toastLog = append([]toastEntry(nil), m.toastLog[len(m.toastLog)-toastHistoryMax:]...)
	}
}

func (m *Model) setToast(msg string) { m.showToast(msg, toastInfoDuration, false) }

func (m *Model) setToastFor(msg string, d time.Duration) { m.showToast(msg, d, false) }

// setErrorToast shows a failure in the error style for long enough to read (8s); it also
// stays in the /log history.
func (m *Model) setErrorToast(msg string) { m.showToast(msg, toastErrorDuration, true) }

// renderToastLine renders the current toast for a pane of the given width ("" when none).
func (m *Model) renderToastLine(width int) string {
	if m.toast == "" {
		return ""
	}
	return "  " + m.renderToastText(max(10, width-4))
}

// renderToastText is the toast, styled, in at most width cells.
func (m *Model) renderToastText(width int) string {
	if m.toastErr {
		return styleErrBadge.Render(truncateDisplay("✗ "+m.toast, width))
	}
	return styleWarnBadge.Render(truncateDisplay(m.toast, width))
}

// headerPart is one status segment on the right of the Catalog header.
type headerPart struct {
	full, short string
	keep        bool // never dropped (the your-turn count)
}

// fitHeaderRight joins parts with " · " into at most maxW cells. When it doesn't fit it
// shortens parts from the least important (last) end, then drops droppable parts from the
// end, and finally clips — so the your-turn count survives on narrow terminals instead of
// the whole right side vanishing.
func fitHeaderRight(parts []headerPart, maxW int) string {
	if maxW <= 0 || len(parts) == 0 {
		return ""
	}
	sep := styleDim.Render(" · ")
	ps := append([]headerPart(nil), parts...)
	useShort := make([]bool, len(ps))
	join := func() string {
		out := ""
		for i, p := range ps {
			s := p.full
			if useShort[i] && p.short != "" {
				s = p.short
			}
			if i > 0 {
				out += sep
			}
			out += s
		}
		return out
	}
	if s := join(); lipgloss.Width(s) <= maxW {
		return s
	}
	for i := len(ps) - 1; i >= 0; i-- {
		useShort[i] = true
		if s := join(); lipgloss.Width(s) <= maxW {
			return s
		}
	}
	for i := len(ps) - 1; i >= 0; i-- {
		if ps[i].keep {
			continue
		}
		ps = append(ps[:i], ps[i+1:]...)
		useShort = append(useShort[:i], useShort[i+1:]...)
		if s := join(); lipgloss.Width(s) <= maxW {
			return s
		}
	}
	return clipANSIWidth(join(), maxW)
}
