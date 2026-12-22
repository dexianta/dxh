package tui

import (
	"fmt"
	"time"

	"github.com/dexianta/dxh/internal/backend"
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
	m.setToast("Reconnected to the dxh server")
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
