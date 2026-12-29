package discover

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// harnessInstalledTTL bounds how long an "installed?" answer is reused (installing a CLI
// while dxh runs is picked up within this window).
const harnessInstalledTTL = 30 * time.Second

var installedCache struct {
	sync.Mutex
	at  map[core.Harness]time.Time
	val map[core.Harness]bool
}

// installedFn replaces harnessInstalled in tests. Atomic, because something an earlier test
// started may still be asking in the background.
var installedFn atomic.Pointer[func(core.Harness) bool]

// HarnessInstalledFn is what answers HarnessInstalled now.
func HarnessInstalledFn() func(core.Harness) bool {
	if fn := installedFn.Load(); fn != nil {
		return *fn
	}
	return harnessInstalled
}

// SetHarnessInstalledFn makes fn answer HarnessInstalled, for tests.
func SetHarnessInstalledFn(fn func(core.Harness) bool) { installedFn.Store(&fn) }

// HarnessInstalled reports whether the harness's CLI (agy, codex, claude) can be found on
// PATH or in the usual install locations.
func HarnessInstalled(h core.Harness) bool { return HarnessInstalledFn()(h) }

func harnessInstalled(h core.Harness) bool {
	installedCache.Lock()
	defer installedCache.Unlock()
	if installedCache.at == nil {
		installedCache.at = map[core.Harness]time.Time{}
		installedCache.val = map[core.Harness]bool{}
	}
	if t, ok := installedCache.at[h]; ok && time.Since(t) < harnessInstalledTTL {
		return installedCache.val[h]
	}
	name := string(h)
	ok := name != "" && resolveBin(name) != name
	installedCache.at[h], installedCache.val[h] = time.Now(), ok
	return ok
}

// InstalledHarnesses lists the installed harnesses in hs order.
func InstalledHarnesses(hs []core.Harness) []core.Harness {
	var out []core.Harness
	for _, h := range hs {
		if HarnessInstalled(h) {
			out = append(out, h)
		}
	}
	return out
}
