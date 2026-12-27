package remote

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// AssembleWebIndex builds web/index.html from the modular source files in srcDir.
// Source files are concatenated in lexicographical order within css/ and js/ so the output
// is deterministic and verified against the checked-in bundle by TestWebIndexMatchesSources.
func AssembleWebIndex(srcDir string) ([]byte, error) {
	read := func(rel string) ([]byte, error) {
		b, err := os.ReadFile(filepath.Join(srcDir, rel))
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", rel, err)
		}
		return b, nil
	}
	concatDir := func(rel, ext, skip string) ([]byte, error) {
		entries, err := os.ReadDir(filepath.Join(srcDir, rel))
		if err != nil {
			return nil, fmt.Errorf("read dir %s: %w", rel, err)
		}
		var names []string
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ext) || e.Name() == skip {
				continue
			}
			names = append(names, e.Name())
		}
		sort.Strings(names)
		if len(names) == 0 {
			return nil, fmt.Errorf("no %s files found in %s", ext, rel)
		}
		var buf bytes.Buffer
		for _, name := range names {
			b, err := read(filepath.Join(rel, name))
			if err != nil {
				return nil, err
			}
			buf.Write(b)
		}
		return buf.Bytes(), nil
	}

	tmpl, err := read("template.html")
	if err != nil {
		return nil, err
	}
	css, err := concatDir("css", ".css", "")
	if err != nil {
		return nil, err
	}
	bootJS, err := read(filepath.Join("js", "00-boot.js"))
	if err != nil {
		return nil, err
	}
	bodyHTML, err := read(filepath.Join("html", "body.html"))
	if err != nil {
		return nil, err
	}
	appJS, err := concatDir("js", ".js", "00-boot.js")
	if err != nil {
		return nil, err
	}

	out := tmpl
	for _, slot := range []struct {
		placeholder string
		content     []byte
	}{
		{"{{CSS}}", css},
		{"{{BOOT_JS}}", bootJS},
		{"{{BODY_HTML}}", bodyHTML},
		{"{{APP_JS}}", appJS},
	} {
		ph := []byte(slot.placeholder)
		if n := bytes.Count(out, ph); n != 1 {
			return nil, fmt.Errorf("template.html: expected 1 %s placeholder, found %d", slot.placeholder, n)
		}
		out = bytes.Replace(out, ph, slot.content, 1)
	}
	return out, nil
}
