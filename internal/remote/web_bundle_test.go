package remote

import (
	"bytes"
	"path/filepath"
	"testing"
)

// TestWebIndexMatchesSources ensures the checked-in web/index.html stays in sync with
// its modular source files under web/src/. Edit files in web/src/ and run
// `go generate ./internal/remote` (or `make pwa-build`) to regenerate web/index.html.
func TestWebIndexMatchesSources(t *testing.T) {
	assembled, err := AssembleWebIndex(filepath.Join("web", "src"))
	if err != nil {
		t.Fatalf("AssembleWebIndex: %v", err)
	}
	embedded, err := webFS.ReadFile("web/index.html")
	if err != nil {
		t.Fatalf("read embedded web/index.html: %v", err)
	}
	if !bytes.Equal(assembled, embedded) {
		t.Fatalf("internal/remote/web/index.html is out of sync with internal/remote/web/src/ (assembled %d bytes vs embedded %d bytes); run `go generate ./internal/remote` or `make pwa-build`", len(assembled), len(embedded))
	}
}
