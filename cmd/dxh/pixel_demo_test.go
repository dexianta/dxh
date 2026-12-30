package main

import (
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf8"

	"github.com/dexianta/dxh/internal/pixel"
)

func TestPixelDemoDumpDefaultBackgroundMatchesTheme(t *testing.T) {
	dir := t.TempDir()

	darkOut := filepath.Join(dir, "dark.png")
	if err := runPixelDemo([]string{"blackhole", "--cols", "80", "--rows", "24", "--ticks", "6", "--dump", darkOut}, nil, nil); err != nil {
		t.Fatalf("dark dump failed: %v", err)
	}
	lightOut := filepath.Join(dir, "light.png")
	if err := runPixelDemo([]string{"blackhole", "--light", "--cols", "80", "--rows", "24", "--ticks", "6", "--dump", lightOut}, nil, nil); err != nil {
		t.Fatalf("light dump failed: %v", err)
	}
	customOut := filepath.Join(dir, "custom.png")
	if err := runPixelDemo([]string{"blackhole", "--light", "--bg", "#112233", "--cols", "80", "--rows", "24", "--ticks", "6", "--dump", customOut}, nil, nil); err != nil {
		t.Fatalf("custom bg dump failed: %v", err)
	}

	checkCorner := func(path string, want color.RGBA) {
		t.Helper()
		fp, err := os.Open(path)
		if err != nil {
			t.Fatalf("open %s: %v", path, err)
		}
		defer fp.Close()
		img, err := png.Decode(fp)
		if err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
		b := img.Bounds()
		if b.Dx() <= 0 || b.Dy() <= 0 {
			t.Fatalf("empty image %s", path)
		}
		// Check corners; at least one corner in blackhole is transparent sky composited onto bg.
		corners := [][2]int{
			{b.Min.X, b.Min.Y},
			{b.Max.X - 1, b.Min.Y},
			{b.Min.X, b.Max.Y - 1},
			{b.Max.X - 1, b.Max.Y - 1},
		}
		matched := false
		for _, pt := range corners {
			got := color.RGBAModel.Convert(img.At(pt[0], pt[1])).(color.RGBA)
			if got == want {
				matched = true
				break
			}
		}
		if !matched {
			t.Fatalf("%s: expected background color %v in at least one corner", path, want)
		}
	}

	checkCorner(darkOut, color.RGBA{R: 0x0d, G: 0x11, B: 0x17, A: 0xff})
	checkCorner(lightOut, color.RGBA{R: 0xf6, G: 0xf8, B: 0xfa, A: 0xff})
	checkCorner(customOut, color.RGBA{R: 0x11, G: 0x22, B: 0x33, A: 0xff})

	// Ensure defaultDumpBG and truncateRunes handle UTF-8 cleanly.
	if got := defaultDumpBG(false); got != (color.RGBA{R: 0x0d, G: 0x11, B: 0x17, A: 0xff}) {
		t.Fatalf("defaultDumpBG(false) = %v", got)
	}
	if got := defaultDumpBG(true); got != (color.RGBA{R: 0xf6, G: 0xf8, B: 0xfa, A: 0xff}) {
		t.Fatalf("defaultDumpBG(true) = %v", got)
	}
	s := " ✦ dxh pixel-demo · " + pixel.Title(pixel.SceneHole) + " ▶"
	for n := 0; n <= len([]rune(s))+2; n++ {
		tr := truncateRunes(s, n)
		if !utf8.ValidString(tr) {
			t.Fatalf("truncateRunes(%d) produced invalid UTF-8: %q", n, tr)
		}
		if len([]rune(tr)) > n {
			t.Fatalf("truncateRunes(%d) length=%d > %d", n, len([]rune(tr)), n)
		}
	}
}
