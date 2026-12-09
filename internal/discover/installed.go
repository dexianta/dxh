package discover

import (
	"sync"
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

// HarnessInstalledFn reports whether a harness's CLI is installed. Swapped in tests.
var HarnessInstalledFn = harnessInstalled

// HarnessInstalled reports whether the harness's CLI (agy, codex, claude) can be found on
// PATH or in the usual install locations.
func HarnessInstalled(h core.Harness) bool { return HarnessInstalledFn(h) }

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
