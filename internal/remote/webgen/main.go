// Command webgen assembles internal/remote/web/index.html from internal/remote/web/src/.
// Run via: go generate ./internal/remote (or make pwa-build).
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/dexianta/dxh/internal/remote"
)

func main() {
	srcDir := filepath.Join("web", "src")
	outPath := filepath.Join("web", "index.html")
	data, err := remote.AssembleWebIndex(srcDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "webgen: %v\n", err)
		os.Exit(1)
	}
	tmp := outPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "webgen: write %s: %v\n", tmp, err)
		os.Exit(1)
	}
	if err := os.Rename(tmp, outPath); err != nil {
		_ = os.Remove(tmp)
		fmt.Fprintf(os.Stderr, "webgen: rename %s -> %s: %v\n", tmp, outPath, err)
		os.Exit(1)
	}
}
