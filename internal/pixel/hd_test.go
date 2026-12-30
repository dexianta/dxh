package pixel

import "testing"

func TestFrameHDBlackholeAndEmbers(t *testing.T) {
	var mo Motion
	mo.Seed = 1
	for range 12 {
		mo.Step(SceneHole, true)
	}
	an := CenteredAnchor(100, 32)

	// 1. Chunky retro 4×8 (×2 NN) blackhole.
	bh := mo.FrameHD(SceneHole, 100, 32, an, HDOptions{
		ArtScale:   2,
		PixelScale: 2,
		HeroHex:    "#58A6FF",
	})
	if bh.Empty() {
		t.Fatalf("expected non-empty HD blackhole frame")
	}
	if bh.BoxCols > 100 || bh.BoxRows > 32 {
		t.Fatalf("unexpected box dims: %dx%d", bh.BoxCols, bh.BoxRows)
	}
	if gotW, wantW := bh.Image.Rect.Dx(), bh.BoxCols*4*2; gotW != wantW {
		t.Fatalf("blackhole image width=%d want %d", gotW, wantW)
	}
	if gotH, wantH := bh.Image.Rect.Dy(), bh.BoxRows*8*2; gotH != wantH {
		t.Fatalf("blackhole image height=%d want %d", gotH, wantH)
	}

	// Verify both opaque pixels (event horizon shadow + disk) and transparent background exist.
	var opaque, transparent int
	for i := 3; i < len(bh.Image.Pix); i += 4 {
		switch bh.Image.Pix[i] {
		case 0:
			transparent++
		case 255:
			opaque++
		}
	}
	if opaque == 0 || transparent == 0 {
		t.Fatalf("expected both opaque and transparent pixels (opaque=%d transparent=%d)", opaque, transparent)
	}

	// 2. ExactRetina 9×17 on 18×34 physical cell.
	bhRetina := mo.FrameHD(SceneHole, 100, 32, an, HDOptions{
		ExactRetina: true,
		CellPxW:     18,
		CellPxH:     34,
		HeroHex:     "#58A6FF",
	})
	if bhRetina.Empty() {
		t.Fatalf("expected non-empty ExactRetina blackhole frame")
	}
	if bhRetina.CellArtW != 9 || bhRetina.CellArtH != 17 || bhRetina.PixelScale != 1 {
		t.Fatalf("expected 9x17x1 ExactRetina grid, got %dx%dx%d", bhRetina.CellArtW, bhRetina.CellArtH, bhRetina.PixelScale)
	}

	// 3. Embers with cat + Enter gust + mono + light themes.
	var moE Motion
	moE.Seed = 1
	moE.Send(SceneEmbers, true)
	for range 6 {
		moE.Step(SceneEmbers, true)
	}
	em := moE.FrameHD(SceneEmbers, 100, 32, an, HDOptions{
		ArtScale:   2,
		PixelScale: 2,
		ForceCat:   true,
		HeroHex:    "#58A6FF",
	})
	if em.Empty() {
		t.Fatalf("expected non-empty HD embers frame")
	}
	emMonoLight := moE.FrameHD(SceneEmbers, 100, 32, an, HDOptions{
		ArtScale:   2,
		PixelScale: 1,
		Mono:       true,
		LightTheme: true,
		HeroHex:    "#58A6FF",
	})
	if emMonoLight.Empty() {
		t.Fatalf("expected non-empty mono/light HD embers frame")
	}
}

func TestFrameHDAllScenesAndRGBACanvasAPI(t *testing.T) {
	// Verify exported scene-independent RGBACanvas API (shared with escalator & future scenes).
	c := NewRGBACanvas(16, 32)
	if c.Width() != 16 || c.Height() != 32 {
		t.Fatalf("unexpected canvas size %dx%d", c.Width(), c.Height())
	}
	c.FillRect(4, 8, 7, 15, 0xFF, 0x80, 0x20, 0xFF)
	c.AddGlow(3, 8, 0xFF, 0xA0, 0x40, 120)
	if c.AlphaAt(4, 8) != 255 || c.AlphaAt(3, 8) != 120 || c.AlphaAt(0, 0) != 0 {
		t.Fatalf("unexpected alphas: (%d, %d, %d)", c.AlphaAt(4, 8), c.AlphaAt(3, 8), c.AlphaAt(0, 0))
	}
	fr := c.ToHDFrame(4, 4, 4, 8, 2, 0, 3, 4<<20)
	if fr.Empty() || fr.MinCol != 0 || fr.MinRow != 1 || fr.BoxCols != 2 || fr.BoxRows != 1 {
		t.Fatalf("unexpected cropped box: min=(%d,%d) box=%dx%d", fr.MinCol, fr.MinRow, fr.BoxCols, fr.BoxRows)
	}

	// Verify MaxRawBytes caps oversized frames by stepping down PixelScale cleanly.
	big := NewRGBACanvas(800, 800)
	big.FillRect(0, 0, 799, 799, 10, 20, 30, 255)
	capped := big.ToHDFrame(200, 100, 4, 8, 3, 0, 99, 4<<20)
	if capped.Empty() || capped.PixelScale != 1 {
		t.Fatalf("expected PixelScale capped to 1 under 4MiB raw budget, got %d", capped.PixelScale)
	}

	// Verify every registered scene renders cleanly through FrameHD.
	an := CenteredAnchor(80, 24)
	for _, sc := range Scenes() {
		var mo Motion
		mo.Seed = 1
		mo.Step(sc, true)
		f := mo.FrameHD(sc, 80, 24, an, HDOptions{ArtScale: 1, PixelScale: 1, HeroHex: "#58A6FF"})
		if f == nil {
			t.Fatalf("scene %s returned nil HDFrame", sc)
		}
	}
}
