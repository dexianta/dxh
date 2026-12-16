package pixel

import "math"

// Drawing /pixel ripple: maps the 160×104 wave heightfield across the canvas (centred on
// the open space beside the chat prose when wide, or centred cleanly in the viewport).
//
// Each braille dot evaluates the wave height h and gradient (dh/dx, dh/dy), computes a 3D
// surface normal N = normalize(-dh/dx, -dh/dy, zScale), and shades it against a moonlight
// direction from the upper left. Ordered 4×4 Bayer dithering turns smooth wave curvature
// into crisp concentric liquid rings, leaving calm water dark so chat prose stays readable.
// Falling teardrops and arcing splash-crown beads render cleanly above the surface.

func ripMapGeometry(c *dotCanvas, an spaceAnchor) (cx, cy, scaleX, scaleY, fadeRX, fadeRY float64) {
	w, h := float64(c.w), float64(c.h)
	top, bottom := an.top, math.Min(an.bottom, h)
	if an.r >= 28 && bottom-top >= 36 && an.cx > w*0.52 {
		cx = an.cx
		cy = (top + bottom) / 2
		fadeRX = math.Max(an.r*1.25, w*0.44)
		fadeRY = math.Max((bottom-top)*0.56, h*0.44)
	} else {
		top, bottom = an.chatTop, math.Min(an.chatBottom, h)
		cx = w / 2
		cy = (top + bottom) / 2
		fadeRX = w * 0.52
		fadeRY = math.Max((bottom-top)*0.52, h*0.45)
	}
	// Map the active inner basin (excluding sponge rim) across the canvas while keeping circles
	// visually round (braille dots are ~1:1 aspect ratio on standard terminal fonts).
	usableW := float64(ripW - 2*ripSponge)
	usableH := float64(ripH - 2*ripSponge)
	span := math.Max(w/usableW, h/usableH)
	if span < 0.85 {
		span = 0.85
	}
	scaleX = span
	scaleY = span
	return cx, cy, scaleX, scaleY, fadeRX, fadeRY
}

func (s *rippleBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	s.ensure(st)
	f := s.fld
	w, h := c.w, c.h
	if w <= 0 || h <= 0 {
		return
	}
	cx, cy, scaleX, scaleY, fadeRX, fadeRY := ripMapGeometry(c, an)
	invSX := 1.0 / scaleX
	invSY := 1.0 / scaleY
	gridCX := float64(ripW) * 0.5
	gridCY := float64(ripH) * 0.5

	// Upper-left moonlight direction L and half-vector H (for crisp specular water glints).
	const (
		lx, ly, lz = -0.46, -0.58, 0.672
		hx, hy, hz = -0.25, -0.32, 0.914
		slopeGain  = 2.1
	)

	// 1. Render the 2D wave surface with 3D normal lighting + Bayer dithering.
	for y := 0; y < h; y++ {
		gy := gridCY + (float64(y)-cy)*invSY
		if gy < 1 || gy > ripH-2.001 {
			continue
		}
		dyF := (float64(y) - cy) / fadeRY
		byRow := bayer4[y&3]
		for x := 0; x < w; x++ {
			gx := gridCX + (float64(x)-cx)*invSX
			if gx < 1 || gx > ripW-2.001 {
				continue
			}
			wh, dhdx, dhdy := f.sampleBilinear(gx, gy)
			// Keep calm and faintly sloshing water clean so rings read sharply and prose stays clear.
			slope2 := dhdx*dhdx + dhdy*dhdy
			absH := math.Abs(wh)
			if slope2 < 0.0028 && absH < 0.070 {
				continue
			}

			// Soft elliptical falloff past the open space so chat prose on the left stays serene.
			dxF := (float64(x) - cx) / fadeRX
			dist := math.Hypot(dxF, dyF)
			vis := 1.0
			if dist > 0.62 {
				vis = 1.0 - 0.78*smoothstep(0.62, 1.32, dist)
			}

			// 3D surface normal N = normalize(-dhdx*gain, -dhdy*gain, 1).
			nx := -dhdx * slopeGain
			ny := -dhdy * slopeGain
			invLen := 1.0 / math.Sqrt(nx*nx+ny*ny+1.0)
			nx *= invLen
			ny *= invLen
			nz := invLen

			// Diffuse shift relative to flat water (flat water has ndotl = lz).
			ndotl := nx*lx + ny*ly + nz*lz
			lit := ndotl - lz // positive on moon-facing crest slope, negative on shadow slope

			// Specular glint on steep moon-facing wave crests.
			ndoth := nx*hx + ny*hy + nz*hz
			spec := 0.0
			if ndoth > 0.91 {
				u := (ndoth - 0.91) / 0.09
				spec = u * u * u
			}

			// Airy, lacier ring shading: emphasises crisp wave slopes over flat fill.
			slopeMag := math.Sqrt(slope2)
			energy := slopeMag*1.38 + absH*0.26 + spec*0.72 - 0.05
			if energy <= 0 {
				continue
			}
			dens := clampF(energy*vis, 0, 0.78)
			thr := (float64(byRow[x&3]) + 0.5) / 16.0
			if dens <= thr {
				continue
			}

			// Choose water material and ink tier from lighting + curvature.
			var mat pixelMat
			var ink uint8
			switch {
			case spec > 0.42 || (lit > 0.24 && wh > 0.18):
				mat, ink = matRippleGlint, inkLight
			case lit > 0.10 || wh > 0.24:
				mat, ink = matRippleCrest, inkNear
			case lit > -0.02 || wh > 0.08:
				mat, ink = matRippleCyan, inkMid
			case lit > -0.14:
				mat, ink = matRippleMid, inkFar
			default:
				mat, ink = matRippleDeep, inkFar
			}
			c.use(mat)
			c.set(x, y, ink)
		}
	}

	// Helper to project a wave-grid position + height z above water into canvas dots.
	// Slight perspective lift (z draws upward on screen) makes drops visibly plunge onto the surface.
	toDot := func(gx, gy, z float64) (float64, float64) {
		px := cx + (gx-gridCX)*scaleX
		py := cy + (gy-gridCY)*scaleY - z*scaleY*0.72
		return px, py
	}

	// 2. Draw falling water droplets above the surface.
	for _, d := range s.drops {
		if !d.active {
			continue
		}
		px, py := toDot(d.gx, d.gy, d.z)
		ix, iy := int(math.Round(px)), int(math.Round(py))
		if d.big {
			// Sculpted heavy Enter teardrop: bright specular belly + tapered vertical tail.
			c.use(matRippleMid)
			c.lineF(px, py-math.Max(3.5, d.vz*0.85), px, py-1.5, inkFar)
			c.use(matRippleDrop)
			c.disc(px, py, 1.8, inkNear, nil)
			c.use(matRippleGlint)
			c.set(ix, iy, inkLight)
		} else {
			// Subtle falling raindrop streak with crisp leading tip.
			tailLen := clampF(d.vz*0.55, 1.5, 3.5)
			c.use(matRippleMid)
			c.lineF(px, py-tailLen, px, py-1, inkFar)
			c.use(matRippleDrop)
			c.set(ix, iy, inkNear)
		}
	}

	// 3. Draw arcing splash crown beads right after impact.
	for _, p := range s.splashes {
		if !p.active || p.z <= 0 {
			continue
		}
		px, py := toDot(p.gx, p.gy, p.z)
		ix, iy := int(math.Round(px)), int(math.Round(py))
		if p.big {
			c.use(matRippleGlint)
			c.set(ix, iy, inkLight)
			c.use(matRippleDrop)
			c.set(ix, iy+1, inkNear)
		} else {
			c.use(matRippleDrop)
			c.set(ix, iy, inkNear)
		}
	}
}
