package tui

import (
	"fmt"
	"time"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/manager"
)

// cutOff reports whether the window is cut off from its dxh server, and since when. A window in
// the server's own process never is.
func (m *Model) cutOff() (since time.Time, cut bool) {
	if cs, ok := m.mgr.(backend.Connectivity); ok {
		return cs.Reconnecting()
	}
	return time.Time{}, false
}

// afterReconnect refreshes what the window keeps of its own from the server, once it's back.
// The server may have restarted: its timeline revisions start over, so a rendered timeline
// whose revision happens to match could otherwise stay.
func (m *Model) afterReconnect() {
	m.tlCache.valid = false
	m.refreshRemote()
	m.refreshCachedPeers()
	m.providerUsage = m.mgr.ProviderUsageSnapshot()
	m.draining = m.mgr.Draining()
	m.setToast("Reconnected to the dxh server")
}

// drainBanner is the window's top line while its server finishes its work before stopping or
// restarting, refusing new prompts.
func drainBanner(why string, width int) string {
	what := "stops"
	if why == manager.DrainRestarting {
		what = "restarts"
	}
	text := fmt.Sprintf(" ⏸ The dxh server %s once the work in flight is done · new messages stay here, unsent ", what)
	if width < 70 {
		text = fmt.Sprintf(" ⏸ dxh server %s soon ", what)
	}
	return styleWarnBadge.Render(truncateDisplay(text, max(1, width)))
}

// drainRefusal is the toast for a message the draining server refused.
func drainRefusal(why string) string {
	if why == manager.DrainRestarting {
		return "The dxh server restarts once its current work is done: your message is kept. Send it once it's back."
	}
	return "The dxh server stops once its current work is done: your message is kept."
}

// reconnectBanner is the window's top line while it's cut off from the server.
func reconnectBanner(since time.Time, width int) string {
	secs := int(time.Since(since).Seconds())
	text := fmt.Sprintf(" ⟳ Reconnecting to the dxh server… %ds · what you do now won't reach it ", secs)
	if width < 60 {
		text = fmt.Sprintf(" ⟳ Reconnecting… %ds ", secs)
	}
	text = truncateDisplay(text, max(1, width))
	return styleWarnBadge.Render(text)
}

// upgradeWaiting reports the version of an older server that agreed to leave for this window's
// dxh once its work is done, while it hasn't (backend.Upgrading).
func (m *Model) upgradeWaiting() (serverVersion string, waiting bool) {
	if u, ok := m.local().(backend.Upgrading); ok {
		return u.UpgradeWaiting()
	}
	return "", false
}
