package pixel

import "math"

// HD pixel-art renderer for /pixel embers.
// Renders a rich, cozy campfire at 4×8 (or 6×12) square logical art pixels per terminal cell:
//   - soft Bayer-dithered warm firelight pool cast across the dark ground;
//   - subtle curling translucent charcoal smoke wisps rising off the flame tips;
//   - 3D articulated firelit cat (embers_cat.go) shaded at full HD resolution with golden rim light;
//   - rounded river stones catching warm orange highlights around the fire ring;
//   - deep pulsing bed of dark charcoal lumps and molten red-orange-yellow glowing coals;
//   - properly depth-layered charred logs (back logs, flames licking around leaning logs,
//     front logs with warm firelight rims and glowing pulsing ember cracks);
//   - 8-stop hue-shifted pixel-art turbulent flames with curling hooks, torn-off wisps,
//     and subtle luminous pixel glow;
//   - rising incandescent sparks with eddies, swirls, and Enter's wind-gust spark torrent.

var fireHDRamp = []rgb{
	{0x64, 0x13, 0x0F}, // 0: smoky crimson outer wisp
	{0x9E, 0x22, 0x14}, // 1: deep scarlet
	{0xD6, 0x41, 0x18}, // 2: vibrant vermilion
	{0xF2, 0x6C, 0x1E}, // 3: vivid orange
	{0xFA, 0x9C, 0x2A}, // 4: rich marigold
	{0xFF, 0xCC, 0x48}, // 5: golden yellow
	{0xFF, 0xEB, 0x8E}, // 6: pale lemon core
	{0xFF, 0xFB, 0xE2}, // 7: white-hot heart
}

var coalHDRamp = []rgb{
	{0x1A, 0x10, 0x0F}, // 0: dark charcoal
	{0x38, 0x14, 0x0E}, // 1: dull glowing char
	{0x6C, 0x1D, 0x11}, // 2: deep red ember
	{0xAE, 0x33, 0x16}, // 3: glowing coal red
	{0xE8, 0x68, 0x20}, // 4: bright orange coal
	{0xFF, 0xB8, 0x44}, // 5: blazing molten yellow-orange
}

var emberSparkRamp = []rgb{
	{0x5A, 0x1C, 0x12}, // 0: dying dark red
	{0xAC, 0x34, 0x18}, // 1: cooling red
	{0xF0, 0x7A, 0x24}, // 2: glowing orange
	{0xFF, 0xCC, 0x5C}, // 3: golden spark
	{0xFF, 0xF6, 0xD8}, // 4: fresh white-hot spark
}

func emberLayoutHD(c *rgbaCanvas, an spaceAnchor, st ambientState, scaleX, scaleY float64) emberView {
	han := scaleAnchorXY(an, scaleX, scaleY)
	v := emberView{w: float64(c.w), top: han.chatTop, bottom: math.Min(han.chatBottom, float64(c.h))}
	band := v.bottom - v.top
	v.H = clampF(band*0.58, 16*scaleY, 125*scaleY)
	v.Wb = clampF(math.Min(han.r*0.6, v.H*0.6*(scaleX/scaleY)), 12*scaleX, 72*scaleX)
	v.H = math.Min(v.H, v.Wb*2.6*(scaleY/scaleX))
	v.P = v.H * 0.34
	v.R = v.Wb * 0.65
	v.W = v.Wb * 0.52
	v.fx = clampF(han.cx+0.06*han.r*st.vary(emberSalt+1, 0), v.Wb, v.w-v.Wb)
	v.gy = v.bottom - clampF(v.P*0.36, 3*scaleY, 14*scaleY)
	v.by = v.gy - v.P*0.3
	v.tipY = v.by - v.H*0.7
	v.spread = v.W * 0.55
	v.mirror = st.pick(emberSalt+3, 0, 2) == 1
	return v
}

func (v emberView) pileHD(sc float64) []fireLog {
	th := clampF(v.P*0.27, 4*sc, 11*sc)
	out := make([]fireLog, len(pileLogs))
	for i, p := range pileLogs {
		x0, x1 := p.x0, p.x1
		if v.mirror {
			x0, x1 = -x0, -x1
		}
		out[i] = fireLog{
			x0:    v.fx + x0*v.Wb,
			y0:    v.gy - p.y0*v.P,
			x1:    v.fx + x1*v.Wb,
			y1:    v.gy - p.y1*v.P,
			th:    th * p.th,
			hideY: v.gy - p.hide*v.P,
			k:     i,
		}
	}
	return out
}

// hdLogMask stores per-pixel log occlusion strictly within the tight bounding box of the
// campfire log pile (~160×120 px) instead of the entire 327×95 terminal canvas.
type hdLogMask struct {
	x0, y0, w, h int
	id           []uint8
	cov          []float32
}

func (m *hdLogMask) idAt(x, y int) uint8 {
	lx, ly := x-m.x0, y-m.y0
	if lx < 0 || ly < 0 || lx >= m.w || ly >= m.h {
		return 0
	}
	return m.id[ly*m.w+lx]
}

func (m *hdLogMask) covAt(x, y int) float64 {
	lx, ly := x-m.x0, y-m.y0
	if lx < 0 || ly < 0 || lx >= m.w || ly >= m.h {
		return 0
	}
	return float64(m.cov[ly*m.w+lx])
}

func drawEmbersHD(c *rgbaCanvas, an spaceAnchor, st ambientState, opt HDOptions, scaleX, scaleY float64, scratch *hdScratch) {
	sc := scaleY
	v := emberLayoutHD(c, an, st, scaleX, scaleY)
	if v.bottom-v.top < 12*sc {
		return
	}
	T := fireClock(st)
	te := st.typedEnergyEased()
	gu := emberGustOf(st)
	logs := v.pileHD(sc)

	// Tight bounding box around the 5 logs (~96 KB reused across frames vs 24 MB full screen!).
	bx0, by0 := c.w, c.h
	bx1, by1 := -1, -1
	for _, l := range logs {
		bx0 = min(bx0, max(0, int(math.Min(l.x0, l.x1)-l.th)-1))
		bx1 = max(bx1, min(c.w-1, int(math.Max(l.x0, l.x1)+l.th)+1))
		by0 = min(by0, max(0, int(math.Min(l.y0, l.y1)-l.th)-1))
		by1 = max(by1, min(c.h-1, int(math.Max(l.y0, l.y1)+l.th)+1))
	}
	bw, bh := max(1, bx1-bx0+1), max(1, by1-by0+1)
	lm := hdLogMask{x0: bx0, y0: by0, w: bw, h: bh}
	if scratch != nil {
		scratch.logID = reuseBytes(scratch.logID, bw*bh)
		scratch.logCov = reuseFloat32s(scratch.logCov, bw*bh)
		lm.id, lm.cov = scratch.logID, scratch.logCov
	} else {
		lm.id = make([]uint8, bw*bh)
		lm.cov = make([]float32, bw*bh)
	}
	for i, l := range logs {
		x0 := max(bx0, int(math.Min(l.x0, l.x1)-l.th))
		x1 := min(bx1, int(math.Max(l.x0, l.x1)+l.th))
		y0 := max(by0, int(math.Min(l.y0, l.y1)-l.th))
		y1 := min(by1, int(math.Max(l.y0, l.y1)+l.th))
		isFront := i >= 3 // logs 3 and 4 lie across the front of the campfire
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				if l.insideHD(float64(x)+0.5, float64(y)+0.5, sc) {
					idx := (y-by0)*bw + (x - bx0)
					lm.id[idx] = uint8(i + 1)
					if isFront {
						lm.cov[idx] = 999
					} else {
						need := float64(fireBehind)*sc + math.Max(0, (float64(y)+0.5-l.hideY)*0.9)
						lm.cov[idx] = float32(need)
					}
				}
			}
		}
	}

	// 1. Soft translucent warm firelight pool cast onto the dark ground (smooth top fade).
	v.drawGlowHD(c, st, T, te, gu)
	// 2. Subtle dark smoke wisps drifting gently above the flames.
	v.drawSmokeHD(c, st, T, te, gu, sc)
	// 3. Rounded fire-ring river stones hugging the coal ring (drawn before the cat so stones never overlap paws).
	v.drawStonesHD(c, st, T, te, gu, sc)
	// 4. Articulated 3D firelit cat (when visiting, or forced in demo).
	drawCatHD(c, an, st, v, scaleX, scaleY, opt.ForceCat)
	// 5. Deep pulsing bed of dark char and molten glowing coals.
	v.drawCoalsHD(c, &lm, st, T, gu, sc)
	// 6. Back & leaning charred logs (indices 0..2).
	v.drawLogsHD(c, &lm, logs, 0, 2, st, T, sc)
	// 7. Volumetric multi-tongue pixel-art flames (fuller tongues breaking cleanly into sparks).
	v.drawFlamesHD(c, &lm, st, T, te, gu, sc)
	// 8. Front charred logs (indices 3..4) cleanly overlapping the flame base with bright firelit rims.
	v.drawLogsHD(c, &lm, logs, 3, len(logs)-1, st, T, sc)
	// 9. Rising glowing sparks & embers + Enter's wind-gust spark torrent.
	v.drawEmbersHD(c, st, te, sc)
	if st.event > 0 {
		v.drawGustEmbersHD(c, scaleAnchorXY(an, scaleX, scaleY), st, gu, sc)
	}
}

func (l fireLog) radiusHD(u, sc float64) float64 {
	return l.th * 0.5 * (0.9 + 0.2*chrNoise(u/(3.5*sc)+float64(l.k)*9.1, emberSalt+61))
}

func (l fireLog) insideHD(x, y, sc float64) bool {
	u, s, n := l.local(x, y)
	e := 1.4 * sc * chrNoise(s*0.8/sc+float64(l.k)*7.3, emberSalt+62)
	return u >= e-0.7*sc && u <= n+0.7*sc-e && math.Abs(s) <= l.radiusHD(u, sc)
}

func (v emberView) drawGlowHD(c *rgbaCanvas, st ambientState, T, te float64, gu fireGust) {
	salt := st.mix(emberSalt + 2)
	rx := v.Wb * (2.05 + 0.16*te + 0.18*gu.g*gu.s)
	ry := rx * 0.22
	breath := 0.88 + 0.24*chrNoise(T*0.55, salt) + 0.22*te + 0.30*gu.g*gu.s
	x0 := max(c.ox, int(math.Floor(v.fx-rx)))
	x1 := min(c.ox+c.bw-1, int(math.Ceil(v.fx+rx)))
	// Span the full ellipse height so the back edge fades organically instead of cutting off flat.
	y0 := max(max(c.oy, int(v.top)), int(math.Floor(v.gy-ry)))
	y1 := min(min(c.oy+c.bh-1, int(v.bottom)-1), int(math.Ceil(v.gy+ry)))
	poolRamp := []rgb{
		{0x4A, 0x1A, 0x0C},
		{0x86, 0x35, 0x14},
		{0xC4, 0x5A, 0x1C},
		{0xEB, 0x86, 0x2A},
	}
	for y := y0; y <= y1; y++ {
		ey := (float64(y) + 0.5 - v.gy) / ry
		ey2 := ey * ey
		if ey2 >= 1 {
			continue
		}
		// Perspective feather on the far (top) half of the ground ellipse for a seamless fade.
		topFade := smoothstep(-1.0, -0.10, ey)
		if topFade <= 0.01 {
			continue
		}
		for x := x0; x <= x1; x++ {
			ex := (float64(x) + 0.5 - v.fx) / rx
			d2 := ex*ex + ey2
			if d2 >= 1 {
				continue
			}
			d := math.Sqrt(d2)
			fall := (1.0 - d)
			fall = fall * fall * breath * topFade
			lvl := math.Floor(fall * 5.0)
			if fall*5.0-lvl > (bayer4[wrapMod(y, 4)][wrapMod(x, 4)]+0.5)/16.0 {
				lvl++
			}
			if lvl <= 0 {
				continue
			}
			frac := clampF(lvl/5.0, 0, 1)
			col := rampPick(poolRamp, frac, x, y)
			a := clampU8(24 + 98*frac)
			c.blend(x, y, rgba{col.r, col.g, col.b, a})
		}
	}
}

func (v emberView) drawSmokeHD(c *rgbaCanvas, st ambientState, T, te float64, gu fireGust, sc float64) {
	salt := st.mix(emberSalt + 88)
	topY := math.Max(v.top, v.by-v.H*1.55)
	botY := v.by - v.H*0.52
	if botY-topY < 8*sc {
		return
	}
	lean := gu.dir * fireLean * gu.g * gu.s
	flow := T * 7.5 * sc
	halfSpan := v.W * 1.45
	x0 := max(0, int(v.fx-halfSpan-math.Abs(lean)*v.H*1.2))
	x1 := min(c.w-1, int(v.fx+halfSpan+math.Abs(lean)*v.H*1.2))
	y0 := max(0, int(topY))
	y1 := min(c.h-1, int(botY))
	for y := y0; y <= y1; y++ {
		u := clampF((botY-float64(y))/(botY-topY), 0, 1) // 0 at tips -> 1 high up
		sway := math.Sin(u*4.2-T*0.9)*v.W*0.35*(0.4+u) + lean*(v.by-float64(y))*0.65
		cx := v.fx + sway
		rad := v.W * (0.48 + 0.72*u)
		envY := smoothstep(0, 0.25, u) * (1 - smoothstep(0.45, 1.0, u))
		if envY <= 0.02 {
			continue
		}
		for x := x0; x <= x1; x++ {
			dx := (float64(x) - cx) / rad
			if math.Abs(dx) >= 1 {
				continue
			}
			envX := 1 - dx*dx
			n := chrNoise2(float64(x)/(6.5*sc), (float64(y)+flow)/(8.5*sc), salt)
			dens := envX * envY * (n - 0.38) * (1.35 + 0.3*te)
			if dens <= 0.05 {
				continue
			}
			if !bayerPass(x, y, clampF(dens*1.4, 0, 1)) {
				continue
			}
			col := rgb{0x2B, 0x22, 0x26}
			if u < 0.35 {
				// Subtle warm under-lit smoke near the flame tips.
				col = rgb{0x44, 0x29, 0x24}
			}
			c.blend(x, y, rgba{col.r, col.g, col.b, clampU8(22 + 34*dens)})
		}
	}
}

func (v emberView) drawStonesHD(c *rgbaCanvas, st ambientState, T, te float64, gu fireGust, sc float64) {
	salt := st.mix(emberSalt + 55)
	rx := v.Wb * 1.07
	ry := rx * 0.20
	lightBoost := 0.85 + 0.18*chrNoise(T*0.7, salt+9) + 0.15*te + 0.25*gu.g*gu.s
	stoneRamp := []rgb{
		{0x1A, 0x15, 0x16}, // deep shadow face
		{0x2C, 0x22, 0x20}, // cool stone mid
		{0x47, 0x31, 0x28}, // warm lit rock
		{0x7A, 0x45, 0x2A}, // fire-facing amber edge
		{0xB8, 0x67, 0x34}, // brightest firelight rim
	}
	angles := [...]float64{-1.45, -1.02, 1.15, 2.08}
	for i, a := range angles {
		a += 0.10 * (hash01(i, salt) - 0.5)
		sn, cs := mbSinCos(a)
		sx, sy := v.fx+rx*sn, v.gy+ry*cs
		srx := v.Wb * (0.11 + 0.03*hash01(i, salt+1))
		sry := srx * 0.58
		// Direction from stone toward fire heart for warm pixel-art lighting.
		lx, ly := v.fx-sx, (v.by-v.P*0.2)-sy
		ld := math.Hypot(lx, ly)
		if ld < 1 {
			ld = 1
		}
		lx, ly = lx/ld, ly/ld

		x0 := max(0, int(math.Floor(sx-srx-1)))
		x1 := min(c.w-1, int(math.Ceil(sx+srx+1)))
		y0 := max(int(v.top), int(math.Floor(sy-sry-1)))
		y1 := min(int(v.bottom)-1, int(math.Ceil(sy+sry*0.45+1)))
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				nx := (float64(x) + 0.5 - sx) / srx
				ny := (float64(y) + 0.5 - sy) / sry
				// Flattened cobble silhouette (slightly flatter on the bottom).
				if ny > 0 {
					ny *= 2.1
				}
				bump := 0.08 * (chrNoise2(nx*3+float64(i)*5, ny*3, salt+3) - 0.5)
				r2 := nx*nx + ny*ny + bump
				if r2 > 1.0 {
					continue
				}
				nz := math.Sqrt(math.Max(0, 1.0-r2))
				face := nx*lx + ny*ly + 0.25*nz
				lit := clampF((0.18+0.78*math.Max(0, face))*lightBoost, 0, 1)
				// Warm specular pixel rim along the top/inner edge facing the fire.
				if r2 > 0.72 && face > 0.25 {
					lit = math.Min(1.0, lit+0.25)
				}
				col := rampPick(stoneRamp, lit, x, y)
				c.setOpaque(x, y, col)
			}
		}
	}
}

func (v emberView) drawCoalsHD(c *rgbaCanvas, lm *hdLogMask, st ambientState, T float64, gu fireGust, sc float64) {
	salt := st.mix(emberSalt + 50)
	ch, cb := v.P*0.46, v.P*0.30
	flare := 0.42 * gu.g * gu.s
	heat := func(x, y float64) float64 {
		dx := (x - v.fx) / v.Wb
		lump := chrNoise2(x/(2.3*sc), y/(1.6*sc), salt+1)
		g := chrNoise2(x/(7.0*sc)+T*0.05, y/(3.2*sc)-T*0.08, salt+2)
		return (0.56*g+0.50*(1-math.Abs(dx))+0.16)*(0.42+1.15*lump) - 0.10
	}
	x0 := max(c.ox, int(math.Floor(v.fx-v.Wb)))
	x1 := min(c.ox+c.bw-1, int(math.Ceil(v.fx+v.Wb)))
	y0 := max(max(c.oy, int(v.top)), int(math.Floor(v.gy-ch-sc)))
	y1 := min(min(c.oy+c.bh-1, int(v.bottom)-1), int(math.Ceil(v.gy+cb+sc)))

	for y := y0; y <= y1; y++ {
		py := float64(y) + 0.5
		for x := x0; x <= x1; x++ {
			if lm.idAt(x, y) != 0 {
				continue
			}
			px := float64(x) + 0.5
			dx := (px - v.fx) / v.Wb
			e := 1 - dx*dx
			if e <= 0 {
				continue
			}
			se := math.Sqrt(e)
			top := v.gy - ch*se*(0.52+0.88*chrNoise(px/(5.0*sc), salt+3))
			bot := v.gy + cb*se
			if py < top || py > bot {
				continue
			}
			edge := chrSmooth(0, 0.40, e) * chrSmooth(0, 2.6*sc, math.Min(py-top, bot-py)+0.7*sc)
			hd := heat(px, py) + flare
			if edge < 0.85 && !bayerPass(x, y, clampF(edge*1.35, 0, 1)) {
				continue
			}
			// Chunky dark charcoal lumps mixed with glowing orange-yellow crevices!
			lumpMask := chrNoise2(px/(2.2*sc)+11.3, py/(1.7*sc)-4.1, salt+7)
			if lumpMask < 0.30 && hd < 0.72 {
				c.setOpaque(x, y, coalHDRamp[0])
				continue
			}
			t := clampF(hd*0.95+0.12*edge, 0, 1)
			col := rampPick(coalHDRamp, t, x, y)
			c.setOpaque(x, y, col)
			if t > 0.78 && (x+y)%3 == 0 {
				c.addGlow(x, y-1, rgb{0xF2, 0x74, 0x22}, 42)
			}
		}
	}
}

func (v emberView) drawLogsHD(c *rgbaCanvas, lm *hdLogMask, logs []fireLog, fromIdx, toIdx int, st ambientState, T, sc float64) {
	salt := st.mix(emberSalt + 60)
	barkRamp := []rgb{
		{0x13, 0x0C, 0x0B}, // 0: deep charred shadow
		{0x22, 0x13, 0x10}, // 1: charred bark
		{0x38, 0x1D, 0x15}, // 2: warm bark grain
		{0x5A, 0x29, 0x17}, // 3: firelit side bark
		{0x8E, 0x3F, 0x19}, // 4: bright fire-facing top edge
		{0xC8, 0x61, 0x24}, // 5: blazing rim highlight
	}
	for li := fromIdx; li <= toIdx && li < len(logs); li++ {
		l := logs[li]
		_, _, ln := l.local(l.x1, l.y1)
		if ln < 1 {
			continue
		}
		var cracks [4]struct{ u, s, n, g float64 }
		for j := range cracks {
			k := l.k*7 + j
			cr := &cracks[j]
			cr.u = ln * (0.10 + 0.80*hash01(k, salt))
			cr.s = l.th * 0.28 * (2*hash01(k, salt+1) - 1)
			cr.n = (2.2 + 4.2*hash01(k, salt+2)) * sc
			if hash01(k, salt+3) < 0.45 {
				cr.n = 0
			}
			mx := l.x0 + (l.x1-l.x0)*cr.u/ln
			my := l.y0 + (l.y1-l.y0)*cr.u/ln
			cr.g = (0.35 + 0.65*chrNoise(T*0.28+float64(k)*3.1, salt+4)) * v.heatNear(mx, my)
		}

		x0 := max(c.ox, int(math.Min(l.x0, l.x1)-l.th))
		x1 := min(c.ox+c.bw-1, int(math.Max(l.x0, l.x1)+l.th))
		y0 := max(c.oy, int(math.Min(l.y0, l.y1)-l.th))
		y1 := min(c.oy+c.bh-1, int(math.Max(l.y0, l.y1)+l.th))

		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				if int(lm.idAt(x, y)) != li+1 {
					continue
				}
				px, py := float64(x)+0.5, float64(y)+0.5
				u, s, _ := l.local(px, py)
				r := l.radiusHD(u, sc)
				if r <= 0.1 {
					continue
				}

				// Glowing organic ember fissures pulsing only where the fire's heat reaches the wood.
				nearFire := v.heatNear(px, py)
				seam := 0.0
				if nearFire > 0.35 {
					localHeat := math.Pow(clampF((nearFire-0.30)/0.70, 0, 1), 1.6)
					for _, cr := range cracks {
						if cr.g < 0.36 {
							continue
						}
						wob := (chrNoise(u/(2.2*sc)+s/(1.8*sc), salt+11) - 0.5) * 0.85 * sc
						var on bool
						if cr.n == 0 {
							on = math.Abs(u-cr.u-0.35*s+wob) < 0.36*sc && math.Abs(s) < r*0.64
						} else {
							on = math.Abs(s-cr.s+wob*0.7) < 0.34*sc && math.Abs(u-cr.u) < cr.n*0.82
						}
						if on {
							seam = math.Max(seam, cr.g*localHeat)
						}
					}
				}
				if seam > 0.22 {
					t := clampF((seam-0.18)/0.68, 0.20, 0.96)
					col := rampPick(coalHDRamp, t, x, y)
					c.setOpaque(x, y, col)
					continue
				}

				// Cylindrical bark shading + grain striations + warm firelight rim on the top/inner edge.
				topEdge := !l.insideHD(px, py-1.2*sc, sc)
				grain := chrNoise2(u/(4.5*sc)+float64(l.k)*3.7, s/(1.2*sc), salt+5)
				// Normalized position across the log (-1..1); upper face catches flames.
				cyl := 1.0 - math.Abs(s)/r
				lit := 0.10 + 0.24*grain + 0.38*nearFire*cyl
				if topEdge {
					lit = math.Max(lit, 0.55+0.42*nearFire)
				} else if u < 1.2*sc || u > ln-1.2*sc {
					// Sawn log end catching warm orange glow if near the fire.
					lit = math.Max(lit, 0.28+0.48*nearFire)
				}
				col := rampPick(barkRamp, clampF(lit, 0, 1), x, y)
				c.setOpaque(x, y, col)
			}
		}
	}
}

func (v emberView) drawFlamesHD(c *rgbaCanvas, lm *hdLogMask, st ambientState, T, te float64, gu fireGust, sc float64) {
	ts := v.tongues(st, T, te)
	// Fuller, wider, slightly shorter sculptural campfire tongues so upper flames read as
	// warm roaring fire breaking into sparks rather than thin zigzag ribbons.
	for i := range ts {
		ts[i].h *= 0.82
		ts[i].w *= 1.28
		ts[i].hook *= 0.42
	}
	salt := st.mix(emberSalt + 41)
	calm := &fireField{v: v, ts: ts, T: T, F: T * fireFlow * sc, salt: salt}
	// Skip detached mid-air ribbon wisps in HD: crisp rising glowing sparks replace them cleanly.
	calm.prepare(nil)

	var gust *fireField
	hMax := calm.reach() + 4*sc
	reach := v.W * 2.7
	lo, hi := v.fx-reach, v.fx+reach
	if gu.g > 0 {
		gts := make([]fireTongue, len(ts))
		for i, t := range ts {
			t.h *= 1 + 0.2*gu.g*gu.s
			t.w *= 1 + 0.1*gu.g*gu.s
			gts[i] = t
		}
		lean := gu.dir * fireLean * gu.g * gu.s
		gust = &fireField{v: v, ts: gts, T: T, F: calm.F, lean: lean, heat: 0.22 * gu.g, salt: salt}
		gust.prepare(nil)
		hMax = math.Max(hMax, gust.reach()+4*sc)
		side := math.Abs(lean) * hMax * 1.5
		if lean > 0 {
			hi += side
		} else {
			lo -= side
		}
	}

	// Atmospheric luminous campfire glow behind the flames.
	c.addGlowDisc(v.fx+gu.dir*gu.g*v.W*0.5, v.by-v.H*0.26, v.W*(1.65+0.25*te), v.H*(0.62+0.12*te), rgb{0xE8, 0x5A, 0x1A}, clampU8(52+22*te+24*gu.g))
	c.addGlowDisc(v.fx, v.by-v.H*0.14, v.W*0.95, v.H*0.34, rgb{0xFF, 0xB8, 0x38}, clampU8(46+18*te))

	y0 := max(max(c.oy, int(v.top)), int(math.Floor(v.by-hMax)))
	y1 := min(min(c.oy+c.bh-1, int(v.bottom)-1), int(math.Ceil(v.gy)))
	x0 := max(c.ox, int(math.Floor(lo)))
	x1 := min(c.ox+c.bw-1, int(math.Ceil(hi)))

	for y := y0; y <= y1; y++ {
		calm.rowHD(y, sc)
		rLo, rHi := calm.rowLo, calm.rowHi
		if gust != nil {
			gust.rowHD(y, sc)
			rLo, rHi = math.Min(rLo, gust.rowLo), math.Max(rHi, gust.rowHi)
		}
		xa := max(x0, int(math.Floor(v.fx+rLo)))
		xb := min(x1, int(math.Ceil(v.fx+rHi)))
		for x := xa; x <= xb; x++ {
			cov := lm.covAt(x, y)
			if cov >= 999 {
				continue
			}
			hv := calm.atHD(x, cov, sc)
			if gust != nil {
				if gv := gust.atHD(x, cov, sc); gv > hv {
					hv = gv
				}
			}
			if hv <= 0 {
				continue
			}
			// Map continuous flame heat into the 8-stop pixel-art flame ramp with Bayer dithering.
			t := clampF(hv*0.92, 0, 1)
			col := rampPick(fireHDRamp, t, x, y)
			c.setOpaque(x, y, col)
		}
	}
}

// rowHD scales the flame sway and turbulence margin proportionally for HD artScale.
func (f *fireField) rowHD(y int, sc float64) {
	f.rowY = y
	py := float64(y) + 0.5
	h := f.v.by - py
	q := clampF(h/f.v.H, 0, 1.4)
	f.rowW = q * f.v.W * 0.52 * (chrNoise((py+f.F)/(16.0*sc), f.salt+8) - 0.5)
	for i, t := range f.ts {
		f.rowHW[i] = 0
		if h < -f.v.P*0.3 || h >= t.h {
			continue
		}
		tq := math.Max(0, h) / t.h
		off := f.centreHD(i, h, sc)
		slope := (f.centreHD(i, h+sc, sc) - off) / sc
		f.rowOff[i] = off + f.rowW
		// Fuller teardrop taper (0.85 power) avoids needle-thin ribbon tips.
		hw := t.w * math.Pow(math.Max(0, 1-tq), 0.85) * (1 + 0.35*tq)
		f.rowHW[i] = hw * math.Sqrt(1+slope*slope)
		if h < 0 {
			f.rowHW[i] *= 1 + h/(f.v.P*0.3)
		}
		f.rowQ[i] = tq
		f.rowHot[i] = (1.2 - 1.05*tq) * (0.78 + 0.22*chrSmooth(-0.05, 0.25, h/t.h))
	}
	margin := 6.0 * sc
	f.rowLo, f.rowHi = 1e9, -1e9
	if bh := f.v.P * 0.95; h+f.v.P*0.3 < bh {
		f.rowLo, f.rowHi = -f.v.Wb*0.56-margin, f.v.Wb*0.56+margin
	}
	for i := range f.ts {
		if hw := f.rowHW[i]; hw > 0 {
			if lo := f.rowOff[i] - hw - margin; lo < f.rowLo {
				f.rowLo = lo
			}
			if hi := f.rowOff[i] + hw + margin; hi > f.rowHi {
				f.rowHi = hi
			}
		}
	}
	f.rowArc = f.rowArc[:0]
	for j := range f.arcs {
		a := &f.arcs[j]
		reach := a.r + a.th0 + a.th1
		if py < a.cy-reach || py > a.cy+reach {
			continue
		}
		f.rowArc = append(f.rowArc, j)
		if lo := a.cx - f.v.fx - reach - margin; lo < f.rowLo {
			f.rowLo = lo
		}
		if hi := a.cx - f.v.fx + reach + margin; hi > f.rowHi {
			f.rowHi = hi
		}
	}
}

func (f *fireField) centreHD(i int, h, sc float64) float64 {
	t := f.ts[i]
	q := math.Max(0, h) / t.h
	sw := chrNoise(f.T*0.55-h/(22.0*sc)+t.k*5.7, f.salt+3)
	lk := chrNoise(f.T*1.6-h/(10.0*sc)+t.k*2.3, f.salt+4)
	sway := t.w*(0.22+0.62*q*math.Sqrt(q))*(2*sw-1) + t.w*0.22*q*(2*lk-1)
	in := t.x * 0.34 * math.Min(q, 1)
	return t.x - in + sway + f.lean*(h*h)/f.v.H
}

func (f *fireField) atHD(x int, need, sc float64) float64 {
	px := float64(x) + 0.5 - f.v.fx
	if px < f.rowLo || px > f.rowHi {
		return 0
	}
	py := float64(f.rowY) + 0.5
	h := f.v.by - py
	q := clampF(h/f.v.H, 0, 1.4)
	D, core := -99.0*sc, 0.0
	if need == 0 {
		bw, bh := f.v.Wb*0.56, f.v.P*0.95
		hb := math.Max(0, h+f.v.P*0.3)
		ex, ey := px/bw, hb/bh
		sb := 1 - math.Sqrt(ex*ex+ey*ey)
		D, core = sb*bh, 0.62*sb+0.14
	}
	for i := range f.ts {
		if hw := f.rowHW[i]; hw > 0 {
			d := hw - math.Abs(px-f.rowOff[i])
			if g := f.ts[i].g; g < 1 {
				d -= (1 - g) * (f.ts[i].w + 5*sc)
			}
			if d > D {
				D = d
			}
			if d > 0 {
				s := math.Min(1, d/f.ts[i].w)
				if hs := s*math.Sqrt(s)*f.rowHot[i] + 0.12; hs > core {
					core = hs
				}
			}
		}
	}
	for _, j := range f.rowArc {
		a := &f.arcs[j]
		if d, t := a.depth(px+f.v.fx, py); d > D-sc {
			if d > D {
				D = d
			}
			// Torn-off wisps (mid=true) burn cooler orange-red than the yellow flame core,
			// tapering cleanly so wisps read as glowing curls instead of bright yellow blocks.
			var hs float64
			if a.mid {
				thickFrac := clampF(d/math.Max(0.5, a.th0), 0, 1)
				hs = (0.34 - 0.22*t) * (0.45 + 0.55*thickFrac)
			} else {
				// Hooking tips sit high up (q >= 0.70) where flames burn orange-red, never hotter than the tongue below.
				thickFrac := clampF(d/math.Max(0.5, a.th0), 0, 1)
				hs = (0.38 - 0.24*t) * (0.55 + 0.45*thickFrac)
			}
			if hs > core {
				core = hs
			}
		}
	}
	if D <= -5*sc {
		return 0
	}
	X, Y := px+f.v.fx, py+f.F
	n1 := chrNoise2(X/(3.8*sc), Y/(5.6*sc), f.salt+5) - 0.5
	n2 := chrNoise2(X/(1.8*sc), (py+f.F*0.7)/(2.4*sc), f.salt+6) - 0.5
	I := D + (1.1+1.5*q)*sc*n1 + 1.3*sc*n2
	if I <= 0 || (need > 0 && I < need) {
		return 0
	}
	// Soft ragged pixel-art edges via Bayer dithering on thin flame tips.
	if fr := float64(fireSolid) * sc * (0.65 + 1.6*q); I < fr {
		d := I / fr
		if !bayerPass(x, f.rowY, d*math.Sqrt(d)) {
			return 0
		}
	}
	if core > 0.90 {
		core = 0.90
	}
	if core > 0.48 {
		core += 0.42 * (chrNoise2(X/(2.2*sc), Y/(8.0*sc), f.salt+9) - 0.5)
	}
	return math.Max(0.02, core+0.34*n1+f.heat)
}

func (v emberView) drawEmbersHD(c *rgbaCanvas, st ambientState, te, sc float64) {
	clock := emberClock(st)
	rise := v.tipY - v.top
	if rise < 8*sc {
		return
	}
	// More generous spark stream rising cleanly off the shorter, fuller flames.
	n0 := int(clampF((v.R/sc)*1.05, 20, 56))
	n1 := 2 * n0
	cutMax := emberCutRest + (emberCutFed-emberCutRest)*te
	periods, phases, thrs := st.mix(emberSalt+10), st.mix(emberSalt+11), st.mix(emberSalt+12)
	births, heights, sways, swirls, winks := st.mix(emberSalt+13), st.mix(emberSalt+14), st.mix(emberSalt+15), st.mix(emberSalt+16), st.mix(emberSalt+17)
	for i := 0; i < n0+n1; i++ {
		cool := 0.0
		slot, of := i, n0
		if i >= n0 {
			thr := 0.03 + 0.5*hash01(i, thrs)
			r := clampF((te-thr)/0.4, 0, 1)
			if r <= 0 {
				continue
			}
			cool = 0.55 * (1 - r)
			slot, of = i-n0, n1
		}
		cut := cutMax
		path := 60 + 30*hash01(i, periods)
		period := path / emberLifeFrac
		ph := clock + period*((float64(slot)+0.8*hash01(i, phases))/float64(of))
		g := int(math.Floor(ph / period))
		u := wrapModF(ph, period) / path
		k := i*7919 + g
		if hash01(k, winks) < 0.25 {
			cut *= 0.35 + 0.4*hash01(k, winks+1)
		}
		if u+cool >= cut {
			continue
		}
		x0 := v.fx + v.spread*(hash01(k, births)+hash01(k, births+1)-1)
		h := rise * (0.45 + 0.42*hash01(k, heights))
		climb := 1 - math.Pow(1-u, 1.8)
		y := v.tipY + 4*sc - h*climb
		x := x0 + emberDrift(u, path, k, sways, (x0-v.fx)/sc)*sc
		x, y = emberSwirlHD(u, k, swirls, x, y, sc)
		if y < v.top {
			continue
		}
		heatT := clampF(1.0-(u+cool)/(0.88*(1+0.55*te)), 0, 1)
		gx, gy := roundInt(x), roundInt(y)
		col := rampPick(emberSparkRamp, heatT, gx, gy)
		// Subtle 1px warm halo around hot sparks.
		if heatT > 0.35 {
			haloA := clampU8(75 * heatT)
			c.addGlow(gx-1, gy, col, haloA)
			c.addGlow(gx+1, gy, col, haloA)
			c.addGlow(gx, gy-1, col, haloA)
			c.addGlow(gx, gy+1, col, haloA)
		}
		c.setOpaque(gx, gy, col)
		// Larger incandescent spark flake.
		if hash01(k, winks+2) < 0.16+0.15*te && u+cool < 0.48 {
			c.setOpaque(gx, gy+1, col.scale(0.82))
			if sc >= 2 && hash01(k, winks+3) < 0.45 {
				c.setOpaque(gx+1, gy, col.scale(0.88))
			}
		}
	}
}

func emberSwirlHD(u float64, k int, swirls uint32, x, y, sc float64) (float64, float64) {
	if s := hash01(k, swirls); s < 0.2 {
		u0, du := 0.25+0.35*hash01(k, swirls+1), 0.12
		if u > u0 && u < u0+du {
			th := 2 * math.Pi * (u - u0) / du
			r := (2.5 + 2.5*hash01(k, swirls+2)) * sc
			dir := 1.0
			if s < 0.1 {
				dir = -1
			}
			x += dir * r * math.Sin(th)
			y -= r * (1 - math.Cos(th))
		}
	}
	return x, y
}

func (v emberView) drawGustEmbersHD(c *rgbaCanvas, an spaceAnchor, st ambientState, gu fireGust, sc float64) {
	ek := int(st.eventPos)
	salt := st.mix(emberSalt + 70)
	n := 48 + int(16*hash01(ek, salt))
	t := gu.ac + emberGustOn
	down := math.Min(an.r*0.72, v.R*2.45) * gu.s
	rise := math.Max(8*sc, v.tipY-v.top)
	for j := 0; j < n; j++ {
		f := float64(j) / float64(n)
		born := 6*f*f + 0.4*hash01(ek+j, salt+1)
		life := 7 + 3.5*hash01(ek+j, salt+2)
		age := t - born
		if age < 0 || age >= life || born+life > 16.5 {
			continue
		}
		u := age / life
		k := ek*31 + j
		o := hash01(k, salt+7)
		if f < 0.35 {
			o = 0.85 * o * o
		} else {
			o = 0.25 + 0.75*o
		}
		y0 := v.gy - o*(v.gy-v.tipY)
		half := v.Wb*0.85 + o*(v.W*0.55-v.Wb*0.85)
		side := 2*hash01(k, salt+3) - 1
		g0 := chrSmooth(0, 2.2, born-emberGustOn+0.8)
		x0 := v.fx + gu.dir*fireLean*gu.s*g0*o*v.H*0.55 + half*side
		h := rise * (0.25 + 0.32*hash01(k, salt+4))
		if f < 0.35 {
			h *= 1.35
		}
		h += 0.8 * (y0 - v.tipY)
		climb := 1 - math.Pow(1-u, 1.6)
		y := y0 - h*climb
		push := down * (0.55 + 0.45*hash01(k, salt+5)) * (1 - math.Exp(-u*2.4)) / (1 - math.Exp(-2.4))
		fan := 0.0
		if f < 0.35 {
			fan = side * v.W * (1 + 0.8*hash01(k, salt+8)) * climb
		}
		x := x0 + fan + gu.dir*push + emberDrift(u, 60, k, salt+6, 0)*sc
		if y < v.top {
			continue
		}
		heatT := clampF(1.0-u*0.92, 0.15, 1.0)
		gx, gy := roundInt(x), roundInt(y)
		col := rampPick(emberSparkRamp, heatT, gx, gy)
		c.addGlow(gx, gy, col, clampU8(95*heatT))
		c.setOpaque(gx, gy, col)
		if u < 0.45 {
			c.setOpaque(gx-int(gu.dir), gy+1, col.scale(0.75))
		}
	}
}

// drawCatHD renders embers_cat.go's 3D articulated cat at full HD artScale resolution
// with smooth Bayer-dithered firelit fur, crisp golden fire-facing rim light, and soft ground shadow.
func drawCatHD(c *rgbaCanvas, an spaceAnchor, st ambientState, vHD emberView, scaleX, scaleY float64, forceCat bool) {
	cv := embersCatVisit(st)
	if cv.stage == catGone {
		if !forceCat {
			return
		}
		// Demo override: show a ginger cat peacefully napping beside the fire.
		cv = catVisit{
			stage:  catNapping,
			t:      float64(st.drift * catSecPerDrift),
			arrive: 28,
			nap:    150,
			leave:  24,
			slot:   1,
			salt:   st.mix(catSalt),
			right:  true,
			ginger: true,
		}
	}
	// Run the exact proven Braille-unit spot & path planner so placement is 100% consistent.
	bc := newDotCanvas(max(2, roundInt(float64(c.w)/scaleX)), max(4, roundInt(float64(c.h)/scaleY)))
	bv := emberLayout(bc, an, st)
	blogs := bv.pile()
	bm := newFireMask(bc, blogs)
	sp := bv.catSpot(bc, bm, an, cv)
	if !sp.ok {
		return
	}
	mo := cv.moment(sp)
	if !mo.on || mo.presence <= 0 {
		return
	}

	// Scale the spot & moment linearly by scaleY (and anchor X proportionally) so sp.grid()
	// ray-casts the 3D capsule skeleton directly at full HD pixel resolution!
	sc := scaleY
	spHD := sp
	spHD.s *= sc
	spHD.yg *= sc
	spHD.zs *= sc
	spHD.fx *= scaleX
	spHD.fz *= sc
	spHD.lh *= sc
	moHD := mo
	moHD.g = hp2{mo.g.x * scaleX, mo.g.z * sc}
	moHD.x *= scaleX
	moHD.y *= scaleY
	moHD.sc *= sc

	g := spHD.grid(moHD, moHD.pose)
	lam := moHD.light

	// Soft dark shadow on the ground cast away from the fire.
	if lam >= 0.35 && moHD.presence >= 0.8 {
		away := 1.0
		if spHD.fx > moHD.x {
			away = -1
		}
		sx := moHD.x + away*3.5*moHD.sc
		sy := float64(g.oy) + 0.5*sc
		srx := 7.5 * moHD.sc * (0.7 + 0.3*lam)
		sry := 2.4 * moHD.sc
		x0 := max(0, int(sx-srx))
		x1 := min(c.w-1, int(sx+srx))
		y0 := max(0, int(sy-sry))
		y1 := min(c.h-1, int(sy+sry))
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				dx := (float64(x) - sx) / srx
				dy := (float64(y) - sy) / sry
				d2 := dx*dx + dy*dy
				if d2 < 1 && bayerPass(x, y, (1-d2)*0.75) {
					c.blend(x, y, rgba{0x09, 0x06, 0x07, clampU8(105 * (1 - d2) * lam)})
				}
			}
		}
	}

	var furRamp []rgb
	var rimCol rgb
	if cv.ginger {
		furRamp = []rgb{
			{0x28, 0x16, 0x10}, // deep shadow
			{0x4E, 0x29, 0x17}, // shaded fur
			{0x7C, 0x42, 0x20}, // mid fur
			{0xB2, 0x62, 0x28}, // warm lit coat
			{0xDF, 0x8A, 0x35}, // bright firelit ginger
			{0xFA, 0xBE, 0x64}, // glowing highlight
		}
		rimCol = rgb{0xFF, 0xCE, 0x74}
	} else {
		furRamp = []rgb{
			{0x1A, 0x16, 0x15}, // deep charcoal shadow
			{0x2E, 0x27, 0x24}, // shaded dark coat
			{0x49, 0x3E, 0x38}, // mid coat
			{0x6E, 0x5B, 0x4E}, // fire-warmed fur
			{0x9C, 0x7B, 0x5E}, // lit dark coat
			{0xDB, 0x9C, 0x60}, // warm rim glow
		}
		rimCol = rgb{0xEA, 0xA4, 0x64}
	}

	salt := cv.salt + 40
	for j := 0; j < g.h; j++ {
		for i := 0; i < g.w; i++ {
			idx := j*g.w + i
			part := g.part[idx]
			if part == catOff {
				continue
			}
			x, y := g.x0+i, g.y0+j
			if x < 0 || y < 0 || x >= c.w || y >= c.h {
				continue
			}
			if moHD.presence < 1 && chrGrain(x-g.ox, y-g.oy, salt) >= moHD.presence {
				continue
			}
			// Crease behind near leg / tail becomes crisp dark occlusion pixel instead of empty hole.
			if g.crease[idx] {
				c.setOpaque(x, y, furRamp[0])
				continue
			}
			edge := g.at(x-1, y) == catOff || g.at(x+1, y) == catOff || g.at(x, y-1) == catOff || g.at(x, y+1) == catOff
			f := float64(g.lit[idx])
			b := lam * (0.24 + 0.76*math.Max(0, f))
			if part == catLegFar {
				b -= 0.16
			}
			// Subtle cozy fur texture (tabby/brindle hints on ginger).
			if cv.ginger {
				stripe := chrNoise2(float64(x-g.ox)/(2.2*sc), float64(y-g.oy)/(1.8*sc), salt+9)
				b += 0.10 * (stripe - 0.5)
			}
			col := rampPick(furRamp, clampF(b, 0, 1), x, y)
			if edge && float64(g.edgeLit[idx]) > 0.18 && part != catLegFar && lam > 0.25 {
				col = lerpRGB(col, rimCol, clampF(lam*0.95, 0.35, 1.0))
			} else if edge && b < 0.14 {
				// Subtle dark-outline contour so silhouette reads cleanly out in the dark.
				col = furRamp[1]
			}
			c.setOpaque(x, y, col)
		}
	}
	_ = vHD
}
