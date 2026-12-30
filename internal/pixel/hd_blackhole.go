package pixel

import "math"

// HD pixel-art renderer for /pixel blackhole.
// Reuses the exact Schwarzschild RK4 geodesic lensing (blackhole_lens.go), Novikov-Thorne flux,
// relativistic Doppler redshift, orbiting companion red giant, crescent world, polar jets,
// and slingshot visitors, rendered onto a high-resolution straight-RGBA pixel-art canvas with
// hue-shifted 11-stop cosmic palette, 4×4 Bayer dithering, crisp photon ring bloom, and true
// opaque pitch-black event horizon shadow.

// bhHDRamp is a curated 11-stop hue-shifted blackbody pixel-art ramp from shadowy outer
// burgundy-crimson through blazing orange-gold to incandescent white-gold.
var bhHDRamp = []rgb{
	{0x24, 0x08, 0x0D}, // 0: deep outer dust burgundy
	{0x4D, 0x13, 0x13}, // 1: ember crimson
	{0x80, 0x24, 0x15}, // 2: burnt rust
	{0xB6, 0x3C, 0x18}, // 3: fiery vermilion
	{0xDF, 0x5E, 0x1F}, // 4: glowing orange
	{0xF4, 0x89, 0x2C}, // 5: rich amber
	{0xFA, 0xB4, 0x48}, // 6: molten gold
	{0xFD, 0xD3, 0x76}, // 7: bright gold
	{0xFF, 0xE8, 0xAA}, // 8: warm cream
	{0xFF, 0xF5, 0xD8}, // 9: incandescent cream-white
	{0xFF, 0xFD, 0xF2}, // 10: white-hot core
}

var bhGiantRamp = []rgb{
	{0x5A, 0x15, 0x12}, // dark red limb
	{0x96, 0x28, 0x16}, // crimson limb
	{0xCE, 0x4E, 0x1C}, // orange photosphere
	{0xF2, 0x88, 0x2E}, // warm granulation
	{0xFC, 0xC4, 0x5A}, // bright golden core
	{0xFF, 0xEE, 0xBE}, // hot center
}

func bhStretchForHD(opt HDOptions, scaleX, scaleY float64) float64 {
	// Physical pixel aspect = (cellPxH / cellArtH) / (cellPxW / cellArtW)
	//                       = (CellAspect / 2.0) * (scaleX / scaleY).
	// On 18×34 cells at 9×17 ExactRetina, CellAspect=34/18 and scaleX/scaleY=(9/2)/(17/4)=18/17,
	// yielding an exact 1.000 square pixel!
	return clampF((opt.CellAspect/2.0)*(scaleX/scaleY), 0.85, 1.35)
}

func bhViewForHD(c *rgbaCanvas, an spaceAnchor, opt HDOptions, scaleX, scaleY float64) (bhView, float64) {
	han := scaleAnchorXY(an, scaleX, scaleY)
	stretch := bhStretchForHD(opt, scaleX, scaleY)
	// Respect the canvas's active window (c.ox..c.ox+c.bw, c.oy..c.oy+c.bh) so compact
	// dioramas (MaxBoxCols/MaxBoxRows) frame the companion star & planet cleanly inside the box.
	cx := float64(c.ox) + float64(c.bw)/2
	half := float64(c.bw) / 2
	top := math.Max(han.chatTop, float64(c.oy))
	bottom := math.Min(han.chatBottom, float64(c.oy+c.bh))
	if han.r >= 30*scaleX && han.bottom-han.top >= 40*scaleY && han.cx > float64(c.w)*0.55 {
		cx, half = han.cx, math.Min(han.r, float64(c.bw)/2)
		top, bottom = math.Max(han.top, float64(c.oy)), math.Min(han.bottom, float64(c.oy+c.bh))
	}
	fit := math.Min(half/(bhHalfW*stretch), (bottom-top)/(2*bhHalfH))
	// Slightly bolder presence in HD so the shadow, photon ring and orbital lanes shine cleanly.
	minS, maxS := 1.1*scaleY, 4.0*scaleY
	if opt.HalfBlock {
		minS, maxS = 0.85, 2.8
	}
	scale := clampF(fit*bhScale*1.12, minS, maxS)
	v := bhView{
		w:  roundInt(2 * half),
		h:  roundInt(bottom - top),
		cx: math.Round(cx),
		cy: math.Round((top + bottom) / 2),
		s:  scale,
	}
	return v, stretch
}

func (v bhView) lensHD(stretch float64) bhView {
	x := math.Ceil(30 * stretch * v.s)
	y := math.Ceil(30 * v.s)
	return bhView{w: int(2 * x), h: int(2 * y), cx: x, cy: y, s: v.s}
}

func (s *holeScene) drawHD(c *rgbaCanvas, an spaceAnchor, st ambientState, tick int, opt HDOptions, scaleX, scaleY float64) {
	_, k, f := bhCamera(s.camNow(st))
	now := float64(tick) + st.part
	field, stretch := bhViewForHD(c, an, opt, scaleX, scaleY)
	v := field
	scale, _, _ := bhGridLook(v, k)
	if f > 0 {
		next, _, _ := bhGridLook(v, k+1)
		scale = lerpF(scale, next, f)
	}
	v.s = scale

	spots := s.spots(st, tick)
	ambientFlares := field.ambientDiskFlares(st, now)
	jetPower := field.jetPower(st, now, spots)

	// 1. Deep-space lensed Milky Way dust band & multi-temperature starfield (vignetted around the cosmic system).
	field.drawStarsHD(c, v, st, now, stretch)
	// 2. Tangentially sheared Einstein-ring background spiral galaxy.
	v.drawLensedGalaxyHD(c, st, stretch)
	// 3. Far-side companion red giant + tidal stream.
	if c.flat { // (its star hides the jet behind it)
		v.drawJetsHD(c, st, now, jetPower, stretch)
	}
	field.drawCompanionHD(c, v, st, now, false, stretch, scaleY)
	// 4. Relativistic polar jets (pulsing on infall/hot spots).
	if !c.flat {
		v.drawJetsHD(c, st, now, jetPower, stretch)
	}
	// 5. Far-side orbiting crescent world + moon.
	field.drawPlanetHD(c, v, st, now, false, stretch, scaleY)
	// 6. Schwarzschild ray-traced accretion disk, crisp photon ring & pitch-black shadow.
	s.drawDiskHD(c, field.lensHD(stretch), int(v.cx), int(v.cy), st, tick, k, f, ambientFlares, stretch)
	// 7. Near-side companion, crescent world, and passing slingshot visitors.
	field.drawCompanionHD(c, v, st, now, true, stretch, scaleY)
	field.drawPlanetHD(c, v, st, now, true, stretch, scaleY)
	field.drawPassHD(c, v, st, now, stretch, scaleY)
}

// lensAtHD traces or retrieves the cached HD Schwarzschild lensing map with exact aspect stretch.
func (s *holeScene) lensAtHD(v bhView, k int, stretch float64) *bhMap {
	s.uses++
	for _, m := range s.memo {
		if m != nil && m.v == v && m.k == k {
			m.used = s.uses
			return m
		}
	}
	m := bhReuseMap(s.victim(), v, k)
	bhBuildHDRows(m, stretch)
	m.used = s.uses
	s.keep(m)
	return m
}

func bhBuildHDRows(m *bhMap, stretch float64) {
	v := m.v
	si, ci, sr, cr := m.si, m.ci, m.sr, m.cr
	sc := m.s
	dot := 1 / sc
	bright := func(h bhHit) float64 {
		g2 := float64(h.g * h.g)
		return float64(g2*g2) * bhFlux(h.r)
	}
	for y := 0; y < v.h; y++ {
		m.next = y + 1
		for x := 0; x < v.w; x++ {
			dx := (float64(x) + 0.5 - v.cx) / float64(sc*stretch)
			dy := (v.cy - float64(y) - 0.5) / sc
			a := float64(dx*cr) + float64(dy*sr)
			be := float64(dy*cr) - float64(dx*sr)
			b := math.Hypot(a, be)
			k := int32(y*v.w + x)
			m.at[k] = bhNothing
			if b > bhRout*1.25 {
				m.at[k] = bhSky
				continue
			}
			h, ok := bhTraceRay(a, be, si, ci)
			if d := b - bhBc; d > -dot && d < dot && (!ok || h.ord > 0) {
				for _, db := range [...]float64{-0.5, -0.25, 0.25, 0.5, 1e-1, 1e-2, 1e-3, 1e-4} {
					nb := b + float64(db*dot)
					if db < 0.2 && db > 0 {
						nb = bhBc + db
						if nb < b-0.5*dot || nb > b+0.5*dot {
							continue
						}
					}
					hs, oks := bhTraceRay(float64(a*nb)/b, float64(be*nb)/b, si, ci)
					if oks && (!ok || bright(hs) > bright(h)) {
						h, ok = hs, true
					}
				}
			}
			if !ok {
				if b > bhBc {
					m.at[k] = bhSky
				}
				continue
			}
			m.addDisk(k, h)
		}
	}
}

func (s *holeScene) drawDiskHD(c *rgbaCanvas, v bhView, cx, cy int, st ambientState, tick, k int, f float64, ambientFlares []bhSpot, stretch float64) {
	s.view, s.seen = v, true
	a := s.lensAtHD(v, k, stretch)
	b := a
	if f > 0 {
		b = s.lensAtHD(v, k+1, stretch)
	}
	t := bhClock(st)
	var lay [2]struct {
		tau, w float64
		salt   uint32
	}
	for L := range lay {
		x := (t + float64(L)*bhShearT/2) / bhShearT
		cyc := math.Floor(x)
		frac := x - cyc
		sn := math.Sin(math.Pi * frac)
		lay[L].tau = float64(frac * bhShearT)
		lay[L].w = float64(sn * sn)
		lay[L].salt = st.mix(7100) + uint32(int64(wrapModF(cyc, 1<<20)))*2 + uint32(L)
	}
	wavePhase := t * (2 * math.Pi / 145.0)
	tidePhase := t * (2 * math.Pi / 220.0)
	streakSalt, alongSalt := st.mix(7177), st.mix(7178)
	spots := s.spots(st, tick)
	ox, oy := cx-int(v.cx), cy-int(v.cy)

	// Subtle warm cosmic atmospheric halo behind the disk & shadow rim.
	c.addGlowDisc(float64(cx)+v.s*1.2*stretch, float64(cy), 22.0*v.s*stretch, 9.5*v.s, rgb{0xC8, 0x4A, 0x1A}, 34)
	c.addGlowDisc(float64(cx)+v.s*1.8*stretch, float64(cy), 11.5*v.s*stretch, 10.5*v.s, rgb{0xF2, 0x8C, 0x2E}, 40)

	shadowCol := rgba{0x04, 0x04, 0x07, 255}
	darkLaneCol := rgb{0x12, 0x06, 0x08}

	// Track photon-ring & flare pixels for crisp post-pass pixel bloom (without touching the shadow).
	type glowPt struct {
		x, y int
		col  rgb
		a    uint8
	}
	var ringGlow []glowPt

	for d := range a.at {
		x, y := ox+d%v.w, oy+d/v.w
		if x < 0 || y < 0 || x >= c.w || y >= c.h {
			continue
		}
		g, e := bhGasAt(a, b, d, f)
		if e == bhSky {
			continue
		}
		if e == bhNothing {
			// True light-eating event horizon void: solid opaque pitch black.
			c.set(x, y, shadowCol)
			continue
		}

		hot, warm := 0.0, 0.0
		for _, sp := range spots {
			glow := bhSpotGlow(&g, sp)
			hot += glow
			if sp.warm {
				warm += glow
			}
		}
		surge := 0.0
		for _, sp := range ambientFlares {
			surge += bhSpotGlow(&g, sp)
		}

		// Razor-sharp photon ring right at the critical curve.
		if g.ring {
			if hot > 0.18 {
				col := rgb{0xFF, 0xFF, 0xFF}
				if warm > 0.5*hot && hot < 0.55 {
					col = rgb{0xFF, 0xF2, 0xC6}
				}
				c.setOpaque(x, y, col)
				ringGlow = append(ringGlow, glowPt{x, y, rgb{0xD8, 0xE8, 0xFF}, 96})
				continue
			}
			// Doppler-shaded incandescent photon ring (brighter on the approaching right limb).
			ringT := clampF(0.62+0.34*(float64(g.col)/float64(len(bhRamp)-1))+0.25*surge, 0.55, 1.0)
			col := c.shadePick(bhHDRamp, ringT, x, y)
			c.setOpaque(x, y, col)
			ringGlow = append(ringGlow, glowPt{x, y, rgb{0xFA, 0xB8, 0x4E}, 58})
			continue
		}

		// Co-moving orbital angle for Keplerian shear streaks.
		th := g.phiT - float64(g.omT*t)
		th -= math.Floor(th)

		spiral := 1.0 +
			0.22*math.Sin(float64(2*math.Pi*g.phiT)-float64(3.2*g.lr)+wavePhase) +
			0.12*math.Sin(float64(4*math.Pi*g.phiT)-float64(5.0*g.lr)+tidePhase)

		clumps := bhClumps(&g, &lay)

		// Layered orbital plasma filaments + dark magneto-rotational lanes.
		// Using smooth co-moving streaks gives rich pixel-art texture with zero screen shimmer.
		ringIdx := g.lr * 24.0
		laneLong := bhNoiseP(ringIdx, th*6.0, 6, streakSalt)
		laneFine := bhNoiseP(g.lr*58.0, th*15.0, 15, alongSalt)
		streak := 0.22 + 0.78*(0.62*laneLong+0.38*laneFine)
		// Subtle dark orbital grooves that carve crisp pixel lanes through the disk.
		groove := 0.5 + 0.5*math.Sin(g.lr*34.0+laneLong*2.4)
		streak *= 0.62 + 0.38*groove
		if c.flat { // broad bands of gas, each one flat colour, not a fine grain
			broad := bhNoiseP(g.lr*11.0, th*3.0, 3, streakSalt)
			lane := bhNoiseP(g.lr*21.0, th*5.0, 5, alongSalt)
			streak = 0.34 + 0.5*broad + 0.22*lane
			if lane < 0.3 {
				streak *= 0.72 // a dark lane between them
			}
		}

		intensity := 0.96*(1.0-math.Exp(-1.95*g.tone*clumps*spiral*streak)) + hot + 0.65*surge

		// Soft outer-rim transparency fade past ~22M so the disk dissolves gracefully into stars.
		rimFade := 1.0 - smoothstep(bhRout-6.5, bhRout, g.r)
		alphaF := clampF(rimFade*clampF((intensity-0.04)/0.22, 0, 1), 0, 1)

		// Enter's hot spot blazes electric blue-white across all lensed image orders.
		if hot > 0.14 {
			var col rgb
			switch {
			case hot > 0.52:
				col = rgb{0xFF, 0xFF, 0xFF}
			case warm > 0.5*hot:
				col = c.shadePick(bhHDRamp, clampF(0.86+hot*0.25, 0, 1), x, y)
			default:
				col = lerpRGB(rgb{0xB8, 0xD8, 0xFF}, rgb{0xFF, 0xFF, 0xFF}, clampF((hot-0.14)/0.40, 0, 1))
			}
			c.setOpaque(x, y, col)
			if hot > 0.28 && (x+y)%2 == 0 {
				ringGlow = append(ringGlow, glowPt{x, y, rgb{0xC8, 0xE2, 0xFF}, 96})
			}
			continue
		}

		// Inner dark dust lanes are still opaque (occluding stars behind the disk).
		if alphaF < 0.08 {
			if rimFade > 0.45 && g.ord == 0 {
				// Faint dark silhouette of cool dust crossing in front of the background.
				if bayerPass(x, y, rimFade*0.55) {
					c.set(x, y, rgba{darkLaneCol.r, darkLaneCol.g, darkLaneCol.b, 195})
				}
			}
			continue
		}

		// Map combined observed colour temperature (g.col) + local plasma brightness into
		// the 11-stop hue-shifted pixel ramp with 4×4 Bayer dithering!
		tempNorm := float64(g.col) / float64(len(bhRamp)-1)
		rampT := clampF(0.42*tempNorm+0.64*intensity+0.18*surge-0.06, 0, 1)
		col := c.shadePick(bhHDRamp, rampT, x, y)
		if alphaF >= 0.92 || c.flat && alphaF > 0.5 {
			c.setOpaque(x, y, col)
		} else if c.flat {
			if bayerPass(x, y, (alphaF-0.3)*5) {
				c.setOpaque(x, y, col)
			}
		} else {
			// Crisp quantized alpha at the outer rim so edges read as pixel art, not fog.
			if bayerPass(x, y, alphaF) {
				c.blend(x, y, rgba{col.r, col.g, col.b, clampU8(120 + 135*alphaF)})
			}
		}
	}

	// Subtle 1-2px luminous pixel bloom off the photon ring and hot spots — never bleeding
	// back into the pitch-black event horizon shadow.
	for _, p := range ringGlow {
		for _, off := range [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
			nx, ny := p.x+off[0], p.y+off[1]
			// Keep the event horizon edge crisp: don't bloom inside b < b_c.
			dx := (float64(nx) + 0.5 - float64(cx)) / (v.s * stretch)
			dy := (float64(cy) - float64(ny) - 0.5) / v.s
			if dx*dx+dy*dy < bhBc*bhBc*0.97 {
				continue
			}
			c.addGlow(nx, ny, p.col, p.a)
		}
	}
}

func (field bhView) drawStarsHD(c *rgbaCanvas, v bhView, st ambientState, now, stretch float64) {
	// Keep the cosmic starfield framed cleanly within the open field around the black hole
	// (avoids scattering stray corner pixels that blow up the Kitty crop box on 327×95 displays).
	spanX := math.Min(float64(field.w)*0.48, math.Max(46*stretch*v.s, float64(field.w)*0.42))
	spanY := math.Min(float64(field.h)*0.48, math.Max(34*v.s, float64(field.h)*0.42))
	inField := func(sx, sy int) float64 {
		ex := (float64(sx) + 0.5 - v.cx) / math.Max(1, spanX)
		ey := (float64(sy) + 0.5 - v.cy) / math.Max(1, spanY)
		d := math.Hypot(ex, ey)
		if d >= 1.0 {
			return 0
		}
		return 1.0 - smoothstep(0.72, 1.0, d)
	}
	paintLensed := func(x, y float64, col rgb, a uint8, sparkle bool, secondary bool) {
		r := math.Hypot(x/stretch, y) / v.s
		if r == 0 {
			return
		}
		scale := bhStarRadius(r) / r
		sx, sy := int(math.Floor(v.cx+x*scale)), int(math.Floor(v.cy+y*scale))
		vig := inField(sx, sy)
		if vig <= 0.05 {
			return
		}
		effA := clampU8(float64(a) * vig)
		if effA == 255 {
			c.setOpaque(sx, sy, col)
		} else if effA > 0 {
			c.blend(sx, sy, rgba{col.r, col.g, col.b, effA})
		}
		if sparkle && vig > 0.5 {
			arm := clampU8(float64(effA) * 0.45)
			c.addGlow(sx-1, sy, col, arm)
			c.addGlow(sx+1, sy, col, arm)
			c.addGlow(sx, sy-1, col, arm)
			c.addGlow(sx, sy+1, col, arm)
		}
		if secondary && r < 24 {
			s2 := -bhStarRadius(-r) / r
			sx2, sy2 := int(math.Floor(v.cx+x*s2)), int(math.Floor(v.cy+y*s2))
			if v2 := inField(sx2, sy2); v2 > 0.05 {
				c.blend(sx2, sy2, rgba{col.r, col.g, col.b, clampU8(float64(a) * 0.42 * v2)})
			}
		}
	}

	// Diagonal Milky Way dust ribbon softly warped around the Einstein ring.
	dustSalt := st.mix(7420)
	area := int(spanX * spanY * 3.14)
	dustN := min(1600, max(160, area/340))
	cosTilt, sinTilt := math.Cos(0.42), math.Sin(0.42)
	bandW := math.Max(20.0, spanY*0.30)
	dustPalette := [4]rgb{
		{0x2D, 0x35, 0x56}, // indigo cosmic dust
		{0x44, 0x38, 0x5C}, // dusty lavender nebula
		{0x5A, 0x42, 0x54}, // warm rose-plum dust
		{0x6E, 0x47, 0x36}, // faint warm star-cloud
	}
	for i := 0; i < dustN; i++ {
		along := (hash01(i, dustSalt) - 0.5) * (spanX + spanY) * 1.15
		spread := (hash01(i, dustSalt+1) + hash01(i, dustSalt+2) - 1.0) * bandW
		x := along*cosTilt - spread*sinTilt
		y := along*sinTilt + spread*cosTilt
		core := 1.0 - math.Abs(spread)/bandW
		col := dustPalette[int(hash01(i, dustSalt+3)*float64(len(dustPalette)))%len(dustPalette)]
		a := clampU8(28 + 68*core*hash01(i, dustSalt+4))
		paintLensed(x, y, col, a, false, hash01(i, dustSalt+5) < 0.25)
	}

	// Multi-temperature crisp pixel stars.
	starColors := [5]rgb{
		{0xB8, 0xD4, 0xFF}, // O/B ice blue
		{0xE8, 0xF0, 0xFF}, // A pure white
		{0xFF, 0xF0, 0xC8}, // G warm cream
		{0xFF, 0xCF, 0x94}, // K amber
		{0x7A, 0x8A, 0xB0}, // distant slate blue
	}
	salt := st.mix(7401)
	starN := min(950, max(120, area/480))
	for i := 0; i < starN; i++ {
		x := (hash01(i, salt)*2 - 1) * spanX
		y := (hash01(i, salt+1)*2 - 1) * spanY
		tier := hash01(i, salt+2)
		col := starColors[int(hash01(i, salt+3)*float64(len(starColors)))%len(starColors)]
		twinkle := 0.82 + 0.18*math.Sin(now*0.18+hash01(i, salt+4)*2*math.Pi)
		switch {
		case tier < 0.08:
			paintLensed(x, y, col, clampU8(255*twinkle), true, true)
		case tier < 0.28:
			paintLensed(x, y, col, clampU8(215*twinkle), false, true)
		default:
			paintLensed(x, y, col, clampU8(115*twinkle), false, tier < 0.65)
		}
	}
}

func (v bhView) drawLensedGalaxyHD(c *rgbaCanvas, st ambientState, stretch float64) {
	salt := st.mix(7460)
	ang := -0.78 + st.vary(9350, 0)*0.18
	srcR := 14.5 + st.vary(9351, 0)*1.8
	gx0 := math.Cos(ang) * srcR * stretch * v.s
	gy0 := math.Sin(ang) * srcR * v.s
	tx, ty := -math.Sin(ang), math.Cos(ang)
	rx, ry := math.Cos(ang), math.Sin(ang)
	arcLen := 5.6 * v.s
	arcThick := 1.05 * v.s

	for i := 0; i < 160; i++ {
		s := hash01(i, salt) + hash01(i, salt+1) - 1.0
		n := (hash01(i, salt+2) - 0.5) * 2
		x := gx0 + (tx*s*arcLen+rx*n*arcThick)*stretch
		y := gy0 + ty*s*arcLen + ry*n*arcThick
		r := math.Hypot(x/stretch, y) / v.s
		if r < 0.2 {
			continue
		}
		s1 := bhStarRadius(r) / r
		sx, sy := int(math.Floor(v.cx+x*s1)), int(math.Floor(v.cy+y*s1))
		core := (1 - math.Abs(s)) * (1 - 0.6*math.Abs(n))
		var col rgb
		var a uint8
		switch {
		case core > 0.72:
			col, a = rgb{0xEA, 0xF6, 0xFF}, 240
			c.addGlow(sx, sy, rgb{0x7F, 0xC8, 0xFF}, 70)
		case core > 0.44:
			col, a = rgb{0x88, 0xC4, 0xFF}, 195
		case core > 0.22:
			col, a = rgb{0x5A, 0x7A, 0xC2}, 135
		default:
			col, a = rgb{0x3E, 0x4E, 0x86}, 85
		}
		c.blend(sx, sy, rgba{col.r, col.g, col.b, a})

		// Delicate counter-arc on the far side of the Einstein ring.
		if i%3 == 0 && r < 22 {
			s2 := -bhStarRadius(-r) / r
			c.blend(int(math.Floor(v.cx+x*s2)), int(math.Floor(v.cy+y*s2)), rgba{0x62, 0x78, 0xB4, clampU8(float64(a) * 0.48)})
		}
	}
}

func (field bhView) companionPosHD(v bhView, st ambientState, now, stretch, sc float64) (cx, cy, rad float64, front bool, ok bool) {
	if float64(field.w) < 96*sc || float64(field.h) < 70*sc {
		return 0, 0, 0, false, false
	}
	phase := now*(2*math.Pi/bhCompanionPeriod) - 2.38 + st.vary(9301, 0)*math.Pi
	rx := clampF(float64(field.w)*0.40, 21*stretch*v.s, float64(field.w)*0.44)
	ry := clampF(float64(field.h)*0.33, 14*v.s, float64(field.h)*0.39)
	const tilt = 10 * math.Pi / 180
	ct, stilt := math.Cos(tilt), math.Sin(tilt)
	ox := rx * math.Cos(phase)
	oy := ry * math.Sin(phase)
	cx = v.cx + ox*ct - oy*stilt
	cy = v.cy + ox*stilt + oy*ct
	rad = clampF(1.95*v.s, 3.4*sc, 5.4*sc)
	front = math.Sin(phase) >= 0
	if math.Hypot((cx-v.cx)/(stretch*v.s), (cy-v.cy)/v.s) < 12 {
		return 0, 0, 0, false, false
	}
	return cx, cy, rad, front, true
}

func (field bhView) drawCompanionHD(c *rgbaCanvas, v bhView, st ambientState, now float64, front bool, stretch, sc float64) {
	sx, sy, rad, isFront, ok := field.companionPosHD(v, st, now, stretch, sc)
	if !ok || isFront != front {
		return
	}
	if c.flat {
		rad *= 1.6 // (big enough for its light and shade to be seen)
	}
	toX, toY := v.cx-sx, v.cy-sy
	dist := math.Hypot(toX, toY)
	if dist < 1 {
		return
	}
	ux, uy := toX/dist, toY/dist
	px, py := -uy, ux

	// 1. Curved Roche-lobe tidal gas stream sweeping gracefully into the outer accretion disk.
	sr, cr := math.Sin(bhRoll), math.Cos(bhRoll)
	starAngle := math.Atan2((sy-v.cy)/v.s, (sx-v.cx)/(stretch*v.s))
	joinAngle := starAngle + 0.42
	diskX := 13.5 * stretch * v.s * math.Cos(joinAngle)
	diskY := 3.6 * v.s * math.Sin(joinAngle)
	endX := v.cx + diskX*cr - diskY*sr
	endY := v.cy + diskX*sr + diskY*cr

	p0x, p0y := sx+ux*rad*stretch*1.12, sy+uy*rad*1.12
	p1x := lerpF(p0x, endX, 0.36) - px*dist*0.14
	p1y := lerpF(p0y, endY, 0.36) - py*dist*0.14
	p2x := lerpF(p0x, endX, 0.74) - px*dist*0.05
	p2y := lerpF(p0y, endY, 0.74) - py*dist*0.05

	bezier := func(t float64) (x, y float64) {
		it := 1 - t
		b0 := it * it * it
		b1 := 3 * it * it * t
		b2 := 3 * it * t * t
		b3 := t * t * t
		return b0*p0x + b1*p1x + b2*p2x + b3*endX, b0*p0y + b1*p1y + b2*p2y + b3*endY
	}

	flow := bhClock(st) * 0.0085
	streamSalt := st.mix(9310)
	streamN := min(max(int(dist*2.2), 90), 320)
	for i := 0; i < streamN; i++ {
		t := wrapModF(hash01(i, streamSalt)+flow*(0.75+0.5*hash01(i, streamSalt+1)), 1)
		x, y := bezier(t)
		spread := (1.35*(1-t)*(1-t) + 0.55 + 2.4*t*t) * clampF(v.s*0.52, 0.8, 2.2)
		jitter := (hash01(i, streamSalt+2) + hash01(i, streamSalt+4) - 1.0) * spread
		x += px * jitter
		y += py * jitter
		ix, iy := int(math.Floor(x)), int(math.Floor(y))
		if math.Hypot((float64(ix)+0.5-v.cx)/stretch, float64(iy)+0.5-v.cy) < bhBc*v.s*1.12 {
			continue
		}
		core := 1.0 - math.Min(1, math.Abs(jitter)/(spread+0.01))
		col := c.shadePick(bhHDRamp, clampF(0.18+0.42*t+0.20*core, 0, 0.82), ix, iy)
		a := clampU8(95 + 150*core)
		c.blend(ix, iy, rgba{col.r, col.g, col.b, a})
		if core > 0.65 {
			c.addGlow(ix, iy, col, 45)
		}
	}

	// 2. Soft stellar corona glow behind the red giant.
	c.addGlowDisc(sx, sy, rad*stretch*2.15, rad*2.15, rgb{0xE0, 0x52, 0x1E}, 86)

	// 3. Companion red giant sphere with Roche-lobe tidal elongation and convective granulation.
	extX := int(math.Ceil(rad*stretch*1.65)) + 1
	extY := int(math.Ceil(rad*1.65)) + 1
	scx, scy := int(math.Floor(sx)), int(math.Floor(sy))
	for j := -extY; j <= extY; j++ {
		for i := -extX; i <= extX; i++ {
			fx := float64(i) / (rad * stretch)
			fy := float64(j) / rad
			along := fx*ux + fy*uy
			perp := -fx*uy + fy*ux
			if along > 0 {
				along /= 1.32 // Roche-lobe tidal pull toward the black hole
			}
			r2 := along*along + perp*perp
			if r2 > 1.0 {
				continue
			}
			ix, iy := scx+i, scy+j
			// Animated stellar convection granulation.
			gran := chrNoise2(fx*3.4+now*0.015, fy*3.4-now*0.01, streamSalt+21)
			limb := math.Sqrt(math.Max(0, 1.0-r2))
			// Slight tidal brightening near the inner L1 nose facing the black hole.
			l1Heat := math.Max(0, along) * 0.14
			temp := clampF(0.18+0.78*math.Pow(limb, 0.72)+0.18*(gran-0.5)+l1Heat, 0, 1)
			col := c.shadePick(bhGiantRamp, temp, ix, iy)
			c.setOpaque(ix, iy, col)
		}
	}
}

func (field bhView) planetOrbitHD(v bhView, st ambientState, now, stretch, sc float64) (px, py, rad float64, front bool, ok bool) {
	if float64(field.w) < 78*sc || float64(field.h) < 56*sc {
		return 0, 0, 0, false, false
	}
	phase := now*(2*math.Pi/bhPlanetPeriod) + 1.15 + st.vary(9320, 0)*math.Pi
	rx := math.Min(float64(field.w)*0.40, math.Max(22*stretch*v.s, float64(field.w)*0.33))
	ry := math.Min(float64(field.h)*0.33, math.Max(13.0*v.s, float64(field.h)*0.26))
	const tilt = -8 * math.Pi / 180
	ct, stilt := math.Cos(tilt), math.Sin(tilt)
	ox := rx * math.Cos(phase)
	oy := ry * math.Sin(phase)
	px = v.cx + ox*ct - oy*stilt
	py = v.cy + ox*stilt + oy*ct
	rad = clampF(2.15*v.s, 3.6*sc, 6.2*sc)
	front = math.Sin(phase) >= 0
	return px, py, rad, front, true
}

func (field bhView) drawPlanetHD(c *rgbaCanvas, v bhView, st ambientState, now float64, front bool, stretch, sc float64) {
	px, py, rad, isFront, ok := field.planetOrbitHD(v, st, now, stretch, sc)
	if !ok || isFront != front {
		return
	}
	if c.flat {
		rad *= 1.6 // (big enough for its light and shade to be seen)
	}
	lx, ly := v.cx-px, v.cy-py
	ld := math.Hypot(lx, ly)
	if ld < 1 {
		return
	}
	lx, ly = lx/ld, ly/ld

	moonPhase := now*(2*math.Pi/bhMoonPeriod) + 1.1 + st.vary(9325, 0)*math.Pi
	mx := px + math.Cos(moonPhase)*rad*2.25*stretch
	my := py + math.Sin(moonPhase)*rad*1.15
	moonFront := math.Sin(moonPhase) >= 0

	drawMoon := func() {
		mrad := math.Max(1.6, rad*0.26)
		extX := int(math.Ceil(mrad*stretch)) + 1
		extY := int(math.Ceil(mrad)) + 1
		mcx, mcy := int(math.Floor(mx)), int(math.Floor(my))
		for j := -extY; j <= extY; j++ {
			for i := -extX; i <= extX; i++ {
				nx := float64(i) / (mrad * stretch)
				ny := float64(j) / mrad
				r2 := nx*nx + ny*ny
				if r2 > 1 {
					continue
				}
				ix, iy := mcx+i, mcy+j
				nz := math.Sqrt(math.Max(0, 1-r2))
				lit := nx*lx + ny*ly + 0.14*nz
				switch {
				case lit > 0.35:
					c.setOpaque(ix, iy, rgb{0xFA, 0xDF, 0xA8})
				case lit > 0.05:
					c.setOpaque(ix, iy, rgb{0x9C, 0x8E, 0x82})
				default:
					c.setOpaque(ix, iy, rgb{0x18, 0x1B, 0x26})
				}
			}
		}
	}

	if !moonFront {
		drawMoon()
	}

	// Subtle cool sapphire atmospheric rim glow on the sunlit side.
	c.addGlowDisc(px+lx*rad*0.25*stretch, py+ly*rad*0.25, rad*stretch*1.32, rad*1.32, rgb{0x4C, 0x94, 0xE6}, 46)

	extX := int(math.Ceil(rad*stretch)) + 1
	extY := int(math.Ceil(rad)) + 1
	bcx, bcy := int(math.Floor(px)), int(math.Floor(py))
	planetLitRamp := []rgb{
		{0x1B, 0x3C, 0x6E}, // deep ocean twilight
		{0x3A, 0x7A, 0xBA}, // atmospheric sapphire terminator
		{0xB8, 0x6C, 0x30}, // amber-lit cloud edge
		{0xF2, 0xAE, 0x4E}, // golden accretion-lit hemisphere
		{0xFF, 0xE6, 0xAE}, // bright sunlit crescent
		{0xFF, 0xF8, 0xE0}, // blinding disk-facing limb
	}
	for j := -extY; j <= extY; j++ {
		for i := -extX; i <= extX; i++ {
			nx := float64(i) / (rad * stretch)
			ny := float64(j) / rad
			r2 := nx*nx + ny*ny
			if r2 > 1 {
				continue
			}
			ix, iy := bcx+i, bcy+j
			nz := math.Sqrt(math.Max(0, 1-r2))
			lit := nx*lx + ny*ly + 0.16*nz
			if lit <= 0.04 {
				// Opaque dark night hemisphere with subtle atmospheric horizon rim.
				if r2 > 0.78 {
					c.setOpaque(ix, iy, rgb{0x22, 0x29, 0x40})
				} else {
					c.setOpaque(ix, iy, rgb{0x0B, 0x0E, 0x17})
				}
				continue
			}
			// Cloud bands gently modulated over the ocean world.
			cloud := chrNoise2(nx*3.2+now*0.008, ny*5.5, 9328)
			t := clampF((lit-0.04)/0.85+0.10*(cloud-0.5), 0, 1)
			col := c.shadePick(planetLitRamp, t, ix, iy)
			// Thin bright cyan atmospheric scatter right along the lit outer limb.
			if r2 > 0.80 && lit > 0.12 && lit < 0.48 {
				col = rgb{0x7A, 0xCC, 0xFF}
			}
			c.setOpaque(ix, iy, col)
		}
	}

	if moonFront {
		drawMoon()
	}
}

func (v bhView) drawJetsHD(c *rgbaCanvas, st ambientState, now, power, stretch float64) {
	ax, ay := -math.Sin(bhRoll), -math.Cos(bhRoll)
	px, py := -ay, ax

	minDist := 11.0 * v.s
	maxDist := math.Min(float64(c.h)*0.46, (23.0+15.0*power)*v.s)
	if maxDist <= minDist+6 {
		return
	}
	jetSalt := st.mix(9340)
	flow := now * 0.018

	// Soft collimated synchrotron beam along both poles.
	steps := int(maxDist - minDist)
	for _, dir := range [...]float64{1, -1} {
		for s := 0; s < steps; s++ {
			u := float64(s) / float64(steps)
			d := lerpF(minDist, maxDist, u)
			halfW := (0.45 + 1.8*u) * clampF(v.s*0.36, 0.7, 2.0)
			fade := (1 - smoothstep(0.42, 1.0, u)) * (0.28 + 0.72*power)
			if fade <= 0.03 {
				continue
			}
			wMax := int(math.Ceil(halfW))
			for wi := -wMax; wi <= wMax; wi++ {
				off := float64(wi)
				radial := 1.0 - math.Abs(off)/(halfW+0.5)
				if radial <= 0 {
					continue
				}
				x := v.cx + (dir*ax*d+px*off)*stretch
				y := v.cy + dir*ay*d + py*off
				ix, iy := int(math.Floor(x)), int(math.Floor(y))
				if !bayerPass(ix, iy, fade*radial*0.85) {
					continue
				}
				col := rgb{0x5A, 0x86, 0xE6}
				if radial > 0.6 && power > 0.3 {
					col = rgb{0xB8, 0xE2, 0xFF}
				}
				c.addGlow(ix, iy, col, clampU8(65*fade*radial))
			}
		}

		// Bright plasma knots riding up the jet.
		knots := 18 + int(math.Round(34*power))
		for i := 0; i < knots; i++ {
			id := i
			if dir < 0 {
				id += 100
			}
			u := wrapModF(hash01(id, jetSalt)+flow*(0.8+0.4*hash01(id, jetSalt+1)), 1)
			d := lerpF(minDist, maxDist, u)
			halfW := (0.5 + 1.9*u) * clampF(v.s*0.42, 0.7, 2.1)
			off := (hash01(id, jetSalt+2) - 0.5) * 2 * halfW
			x := v.cx + (dir*ax*d+px*off)*stretch
			y := v.cy + dir*ay*d + py*off
			ix, iy := int(math.Floor(x)), int(math.Floor(y))
			fade := 1 - smoothstep(0.55, 1, u)
			if fade <= 0.05 {
				continue
			}
			col := rgb{0x7C, 0xBA, 0xFA}
			a := clampU8((75 + 160*power) * fade)
			if power > 0.5 && u < 0.35 {
				col = rgb{0xE8, 0xF5, 0xFF}
			}
			c.blend(ix, iy, rgba{col.r, col.g, col.b, a})
		}
	}
}

func (field bhView) drawPassHD(c *rgbaCanvas, v bhView, st ambientState, now, stretch, sc float64) {
	p, ok := field.visitor(st, now)
	if !ok {
		return
	}
	age := now - p.start
	u := age / p.duration
	point := func(t float64) (x, y float64) {
		if p.slingshot {
			s := 2*t - 1
			peri := math.Max(14.0*v.s, bhBc*v.s*2.6)
			r := lerpF(peri, p.reach, s*s)
			angProg := 0.5 + 0.5*math.Tanh(2.3*s)/math.Tanh(2.3)
			theta := p.angle + p.sweep*angProg
			return v.cx + stretch*r*math.Cos(theta), v.cy + r*math.Sin(theta)
		}
		t2 := t * t
		theta := p.angle + p.sweep*(0.3*t2+0.7*t2*t2)
		rim := bhBc * v.s
		turn := math.Min(p.reach-rim, 24*v.s)
		r := lerpF(rim, p.reach, (1-t)*(1-t)) + turn*t*(1-t)
		return v.cx + stretch*r*math.Cos(theta), v.cy + r*math.Sin(theta)
	}
	put := func(x, y float64, col rgba, glow bool) {
		ix, iy := int(math.Floor(x)), int(math.Floor(y))
		dx, dy := (float64(ix)+0.5-v.cx)/stretch, float64(iy)+0.5-v.cy
		if dx*dx+dy*dy < bhBc*bhBc*v.s*v.s {
			return
		}
		c.blend(ix, iy, col)
		if glow {
			c.addGlow(ix, iy, rgb{col.r, col.g, col.b}, 64)
		}
	}

	size := clampF(0.72*field.s, 1.15*sc, 2.2*sc)

	// Luminous ion / debris trail behind the visitor.
	trailN := 110
	for i := trailN; i > 0; i-- {
		lag := float64(i) / float64(trailN)
		t := (age - bhTail*lag) / p.duration
		if t < 0 || t >= 1 {
			continue
		}
		if p.slingshot {
			burn := math.Exp(-math.Pow((t-0.52)/0.22, 2))
			if burn < 0.15 || lag > 0.78*burn {
				continue
			}
			x, y := point(t)
			width := size * 0.42 * math.Sqrt(lag)
			x += width * 3.0 * (hash01(i, 9150) - 0.5)
			y += width * 3.0 * (hash01(i, 9151) - 0.5)
			col := rgb{0x7F, 0xC8, 0xFF}
			a := clampU8(210 * (1 - lag) * burn)
			if lag < 0.25 && burn > 0.65 {
				col = rgb{0xEA, 0xF8, 0xFF}
				a = 245
			}
			put(x, y, rgba{col.r, col.g, col.b, a}, lag < 0.35)
			continue
		}
		heat := smoothstep(0.53, 0.85, t)
		if p.kind != bhComet && heat < lag {
			continue
		}
		x, y := point(t)
		width := size * math.Sqrt(lag) * (1 - 0.8*heat)
		x += width * 5.0 * (hash01(i, 9150) - 0.5)
		y += width * 5.0 * (hash01(i, 9151) - 0.5)
		col := lerpRGB(rgb{0x7F, 0xC8, 0xFF}, rgb{0xFF, 0xD2, 0x7A}, heat)
		if heat > 0.6 && lag < 0.4 {
			col = rgb{0xFF, 0xF4, 0xDC}
		}
		a := clampU8(220 * (1 - 0.8*lag))
		put(x, y, rgba{col.r, col.g, col.b, a}, heat > 0.45 && lag < 0.3)
	}
	if u >= 1 {
		return
	}

	x, y := point(u)
	heat := 0.0
	if !p.slingshot {
		heat = smoothstep(0.65, 1, u)
		size *= 1 - 0.94*heat
	}
	if size < 0.3*sc {
		put(x, y, rgba{0xFF, 0xFA, 0xE6, 255}, true)
		return
	}
	// Comets look far more natural as a crisp icy nucleus inside a glowing cyan coma halo.
	if p.kind == bhComet {
		rComa := math.Max(2.2, 2.5*size)
		c.addGlowDisc(x, y, rComa*1.7, rComa*1.7, rgb{0x6E, 0xC6, 0xFF}, 105)
		ext := int(math.Ceil(rComa)) + 1
		cxI, cyI := roundInt(x), roundInt(y)
		for j := -ext; j <= ext; j++ {
			for i := -ext; i <= ext; i++ {
				d := math.Hypot(float64(i), float64(j)) / rComa
				if d > 1 {
					continue
				}
				switch {
				case d < 0.38:
					put(float64(cxI+i), float64(cyI+j), rgba{0xFF, 0xFF, 0xFF, 255}, false)
				case d < 0.72:
					put(float64(cxI+i), float64(cyI+j), rgba{0xB8, 0xE6, 0xFF, 225}, false)
				default:
					if bayerPass(cxI+i, cyI+j, (1-d)/0.28) {
						put(float64(cxI+i), float64(cyI+j), rgba{0x74, 0xC0, 0xF8, 155}, false)
					}
				}
			}
		}
		return
	}
	roll := 0.095 * age
	if p.kind == bhSatellite {
		roll = 0.042*age - 1.2
	} else if p.kind == bhShip {
		roll = 0.055 * age
	}
	sn, cs := math.Sin(roll), math.Cos(roll)
	extent := int(math.Ceil(9 * size))
	for j := -extent; j <= extent; j++ {
		for i := -extent; i <= extent; i++ {
			a := (float64(i)*cs + float64(j)*sn) / size
			b := (float64(j)*cs - float64(i)*sn) / size
			lit := float64(i)*(v.cx-x)+float64(j)*(v.cy-y) > 0
			ink, mat := p.sample(a, b, lit)
			if ink == inkNone {
				continue
			}
			var col rgb
			if hex, ok := MatHex(mat); ok {
				if parsed, ok2 := hexToRGB(hex); ok2 {
					col = parsed
				}
			}
			if p.kind == bhShip || p.kind == bhSatellite {
				// Crisp specular edge contrast so the passing ring ship / satellite reads cleanly at real terminal size.
				if lit && ink >= inkHero {
					col = lerpRGB(col, rgb{0xFF, 0xF0, 0xC8}, 0.35)
				}
			}
			if heat > 0.08 {
				col = lerpRGB(col, rgb{0xFF, 0xF2, 0xD0}, clampF(heat*1.3, 0, 1))
			}
			put(x+float64(i), y+float64(j), rgba{col.r, col.g, col.b, 255}, heat > 0.3)
		}
	}
}
