package pixel

import (
	"image"
	"os"
	"testing"
	"time"
)

// apState is the dive at loop time T (loops from the opening) with nothing typed.
func apState(T float64) ambientState {
	return ambientState{drift: (T - apOpen) * apIdleLoop}
}

func apFrameAt(cols, rows int, an spaceAnchor, st ambientState, s *apollonianBio) *image.RGBA {
	c := newDotCanvas(cols*2, rows*4)
	if s == nil {
		s = &apollonianBio{}
	}
	s.draw(c, an, st, 0)
	return canvasPNG(c)
}

// TestApollonianStripPNG renders the dive for looking at:
//
//	DXH_BIO_STRIP=/tmp/math-apollonian go test ./internal/pixel -run TestApollonianStripPNG
//
// a loop in the gallery (120×40) and its seam, the TUI's column (184×44 with the prose to
// the left), the narrow fallback (100×30), Enter frame by frame, and a 3× crop.
func TestApollonianStripPNG(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir>")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gallery := CenteredAnchor(120, 40)
	var loop []*image.RGBA
	for k := 0; k < 12; k++ {
		loop = append(loop, apFrameAt(120, 40, gallery, apState(float64(k)/12), nil))
	}
	writePNG(t, dir+"/apollonian_loop.png", mbGrid(loop, 4))
	writePNG(t, dir+"/apollonian_open.png", loop[0])
	var seam []*image.RGBA
	for _, T := range []float64{0.9, 0.95, 0.99, 0.999, 1.0, 1.001, 1.01, 1.05} {
		seam = append(seam, apFrameAt(120, 40, gallery, apState(T), nil))
	}
	writePNG(t, dir+"/apollonian_seam.png", mbGrid(seam, 4))
	column := proseAnchor(184, 2, 42)
	narrow := proseAnchor(100, 2, 28)
	var cols []*image.RGBA
	for k := 0; k < 14; k++ {
		img := apFrameAt(184, 44, column, apState(float64(k)/14), nil)
		cols = append(cols, mbCropScale(img, image.Rect(113*8, 0, 184*8, 44*16), 1))
	}
	writePNG(t, dir+"/apollonian_column.png", mbGrid(cols, 7))
	writePNG(t, dir+"/apollonian_column_full.png", apFrameAt(184, 44, column, apState(0.3), nil))
	var nar []*image.RGBA
	for _, T := range []float64{0, 0.3, 0.6, 0.85} {
		nar = append(nar, apFrameAt(100, 30, narrow, apState(T), nil))
	}
	writePNG(t, dir+"/apollonian_narrow.png", mbGrid(nar, 2))
	for _, sz := range []struct {
		name       string
		cols, rows int
		an         spaceAnchor
		crop       image.Rectangle
	}{
		{"gallery", 120, 40, gallery, image.Rectangle{}},
		{"column", 184, 44, column, image.Rect(113*8, 0, 184*8, 44*16)},
	} {
		var shots []*image.RGBA
		for _, T := range []float64{0, 0.45, 2.8} {
			for _, age := range []int{-1, 0, 2, 4, 6, 8, 10, 13, 16} {
				st := apState(T)
				if age >= 0 {
					st.event = pixelEventTicks - age
					st.eventPos = st.pos
					st.drift += float64(age) * warpIdleDrift
				}
				img := apFrameAt(sz.cols, sz.rows, sz.an, st, nil)
				if !sz.crop.Empty() {
					img = mbCropScale(img, sz.crop, 1)
				}
				shots = append(shots, img)
			}
		}
		writePNG(t, dir+"/apollonian_enter_"+sz.name+".png", mbGrid(shots, 9))
	}
	big := apFrameAt(120, 40, gallery, apState(0.5), nil)
	writePNG(t, dir+"/apollonian_crop.png", mbCropScale(big, image.Rect(300, 160, 660, 480), 3))
}

func TestApollonianFrameTimes(t *testing.T) {
	if testing.Short() {
		t.Skip("timing")
	}
	an := CenteredAnchor(184, 44)
	t0 := time.Now()
	s0 := &apollonianBio{}
	s0.draw(newDotCanvas(368, 176), an, ambientState{}, 0)
	first := time.Since(t0)
	var worst, sum time.Duration
	worstT, most := 0.0, 0
	const n = 60
	s := &apollonianBio{}
	for k := 0; k < n; k++ {
		T := float64(k) / n
		c := newDotCanvas(368, 176)
		t0 := time.Now()
		s.draw(c, an, apState(T), 0)
		d := time.Since(t0)
		sum += d
		if d > worst {
			worst, worstT = d, T
		}
		most = max(most, len(s.discs))
	}
	t.Logf("184×44: first frame %v, mean %v, worst %v (T=%.2f), up to %d circles", first, sum/n, worst, worstT, most)
}
