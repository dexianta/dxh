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

	// Verify MaxRawBytes caps oversized frames BOTH when pixelScale > 1 AND when pixelScale == 1 (ExactRetina).
	big := NewRGBACanvas(800, 800)
	big.FillRect(0, 0, 799, 799, 10, 20, 30, 255)
	capped := big.ToHDFrame(200, 100, 4, 8, 3, 0, 99, 4<<20)
	if capped.Empty() || capped.PixelScale != 1 || len(capped.Image.Pix) > 4<<20 {
		t.Fatalf("expected PixelScale capped under 4MiB raw budget, got scale=%d raw=%d", capped.PixelScale, len(capped.Image.Pix))
	}
	cappedDown := big.ToHDFrame(200, 100, 4, 8, 1, 0, 99, 1<<20)
	if cappedDown.Empty() || len(cappedDown.Image.Pix) > 1<<20 {
		t.Fatalf("expected pixelScale=1 downsampled under 1MiB cap, got raw=%d", len(cappedDown.Image.Pix))
	}

	// Verify 327x95 ExactRetina (18x34) stays strictly within MaxRawBytes for rain, snow, blackhole, embers.
	const rawCap = 6 << 20
	bigAn := NewAnchor(218*2, 44*4, 105*2, 2*4, 87*4, 2*4, 87*4)
	for _, sc := range []Scene{SceneHole, SceneEmbers, SceneRain, SceneSnow} {
		var mo Motion
		mo.Seed = 7
		mo.Step(sc, true)
		f := mo.FrameHD(sc, 327, 95, bigAn, HDOptions{
			ArtScale:    2,
			PixelScale:  2,
			ExactRetina: true,
			CellPxW:     18,
			CellPxH:     34,
			CropTop:     2,
			CropBottom:  87,
			MaxRawBytes: rawCap,
			HeroHex:     "#D97757",
		})
		if f.Empty() {
			t.Fatalf("327x95 %s produced empty frame", sc)
		}
		if len(f.Image.Pix) > rawCap {
			t.Fatalf("327x95 %s exceeded MaxRawBytes: got %d > %d", sc, len(f.Image.Pix), rawCap)
		}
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

func TestFrameHDLightThemeAndGenericHalfBlockReuse(t *testing.T) {
	// LightTheme should compress bright neutral white for legibility on pale backgrounds
	// while keeping dark wood/shadows uncrushed and preserving warm saturation.
	c := NewRGBACanvas(4, 2)
	c.SetOpaque(0, 0, 255, 255, 255) // pure white highlight
	c.SetOpaque(1, 0, 244, 137, 44)  // vivid amber-orange
	c.SetOpaque(2, 0, 75, 36, 20)    // dark wood log
	c.applyPostTheme(HDOptions{LightTheme: true, HeroHex: "#58A6FF"})

	// White must darken enough to remain visible on #f6f8fa (< 200).
	if r := c.pix[0]; r >= 200 || r < 140 {
		t.Fatalf("light-theme white highlight out of crisp range: rgb=(%d,%d,%d)", c.pix[0], c.pix[1], c.pix[2])
	}
	// Amber must stay vibrant (R - B > 180) rather than turning muddy brown.
	ar, ag, ab := c.pix[4], c.pix[5], c.pix[6]
	if int(ar)-int(ab) < 180 || ar < 210 {
		t.Fatalf("light-theme amber lost vibrancy: rgb=(%d,%d,%d)", ar, ag, ab)
	}
	// Dark wood must stay uncrushed (close to original R=75).
	dr := c.pix[8]
	if dr < 68 {
		t.Fatalf("light-theme crushed dark detail: r=%d want >=68", dr)
	}

	// Verify generic half-block scene scratch-buffer reuse across steps and CropTop/CropBottom bounds.
	var mo Motion
	mo.Seed = 3
	an := CenteredAnchor(80, 24)
	opt := HDOptions{HalfBlock: true, CropTop: 4, CropBottom: 19, HeroHex: "#58A6FF"}
	var prevPix []byte
	changed := false
	for i := 0; i < 6; i++ {
		mo.Step(SceneTrain, true)
		f := mo.FrameHD(SceneTrain, 80, 24, an, opt)
		if f.Empty() {
			t.Fatalf("step %d: expected non-empty halfblock train frame", i)
		}
		if f.MinRow < opt.CropTop || f.MinRow+f.BoxRows-1 > opt.CropBottom {
			t.Fatalf("step %d: frame rows [%d..%d] escaped crop [%d..%d]",
				i, f.MinRow, f.MinRow+f.BoxRows-1, opt.CropTop, opt.CropBottom)
		}
		snap := append([]byte(nil), f.Image.Pix...)
		if prevPix != nil && string(snap) != string(prevPix) {
			changed = true
		}
		prevPix = snap
	}
	if !changed {
		t.Fatalf("expected halfblock generic scene pixels to advance across steps")
	}
}
