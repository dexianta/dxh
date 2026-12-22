package host

import (
	"testing"

	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

// TestPhoneFollowsTheAlertingWindow: the phone's default session is the open session of the
// window that alerts (last focused, else newest), not of whichever window moved last; when that
// window closes, the next one's takes over.
func TestPhoneFollowsTheAlertingWindow(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	l := Wrap(mgr, WrapOptions{})
	t.Cleanup(l.StopNetwork)
	phone := func() string {
		l.network.mu.Lock()
		defer l.network.mu.Unlock()
		return l.network.openTask
	}

	a, b := l.Connect(), l.Connect()
	b.SetOpenTask("t-b")
	a.SetOpenTask("t-a") // a isn't the one alerting: b is newer
	if phone() != "t-b" || !b.AlertsHere() || a.AlertsHere() {
		t.Fatalf("phone %q; a alerts %v, b %v", phone(), a.AlertsHere(), b.AlertsHere())
	}
	a.SetFocused(true)
	if phone() != "t-a" || !a.AlertsHere() || b.AlertsHere() {
		t.Fatalf("after a's focus: phone %q; a alerts %v, b %v", phone(), a.AlertsHere(), b.AlertsHere())
	}
	a.SetFocused(false) // still the last focused
	b.SetOpenTask("t-b2")
	if phone() != "t-a" || !a.AlertsHere() {
		t.Fatalf("after a's blur: phone %q, a alerts %v", phone(), a.AlertsHere())
	}
	a.Close()
	if phone() != "t-b2" || !b.AlertsHere() {
		t.Fatalf("after a closed: phone %q, b alerts %v", phone(), b.AlertsHere())
	}
	b.Close()
	if b.AlertsHere() {
		t.Fatal("a closed window alerts")
	}
}
