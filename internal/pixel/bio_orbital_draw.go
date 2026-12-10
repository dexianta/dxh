package pixel

import "math"

// Drawing the orbital scene. Positions are in "world" units — vertical dots, with x divided
// by the dots' aspect (dnaAspect) so spheres stay round — with X right, Y up and Z towards
// the viewer. Every cloud point is turned rigidly by the atom's rotation, scaled so the
// orbital fills the view, and plotted as one dot behind a depth buffer: nearer dots win, and
// their depth picks their shade.

// --- the tumble ----------------------------------------------------------------------------

// orbRot is a rotation from the orbital's own frame (z its axis) to the world.
type orbRot struct{ m [3][3]float64 }

func (r orbRot) apply(x, y, z float64) (X, Y, Z float64) {
	X = float64(r.m[0][0]*x) + float64(r.m[0][1]*y) + float64(r.m[0][2]*z)
	Y = float64(r.m[1][0]*x) + float64(r.m[1][1]*y) + float64(r.m[1][2]*z)
	Z = float64(r.m[2][0]*x) + float64(r.m[2][1]*y) + float64(r.m[2][2]*z)
	return X, Y, Z
}

// back turns a world vector back into the orbital's frame.
func (r orbRot) back(X, Y, Z float64) (x, y, z float64) {
	x = float64(r.m[0][0]*X) + float64(r.m[1][0]*Y) + float64(r.m[2][0]*Z)
	y = float64(r.m[0][1]*X) + float64(r.m[1][1]*Y) + float64(r.m[2][1]*Z)
	z = float64(r.m[0][2]*X) + float64(r.m[1][2]*Y) + float64(r.m[2][2]*Z)
	return x, y, z
}

// The tumble's rates, in turns per unit of the scene's clock (orbClock): at rest the atom
// precesses about the vertical about once in 80 s, spins about its own axis once in ~110 s,
// and nods towards and away from you over ~2½ minutes.
const (
	orbPrecess   = 0.0375
	orbSpin      = 0.02725
	orbNod       = 0.02
	orbTypeClock = 0.05 // clock per unit typed: flat out, ~4× the idle pace
	orbLean      = 0.16 // the axis leans this far (radians) to the right, like the dna's
)

// orbClock is the scene's clock: idle drift, and typing on top.
func orbClock(st ambientState) float64 { return st.drift + float64(st.pos*orbTypeClock) }

// orbRotation is the atom's orientation now: spin about its own axis; that axis stood up the
// screen, tipped towards you by a slowly nodding angle, precessing round the vertical, and
// leaning a little to the right.
func orbRotation(st ambientState) orbRot {
	t := orbClock(st)
	turn := func(rate, off float64) float64 { return 2 * math.Pi * wrapModF(float64(t*rate)+off, 1) }
	spin := turn(orbSpin, 0.1+float64(0.5*st.vary(orbSaltTurn, 0)))
	prec := turn(orbPrecess, 0.06+float64(0.5*st.vary(orbSaltTurn, 1)))
	tip := 0.8 + float64(0.42*math.Sin(turn(orbNod, 0.1+float64(0.5*st.vary(orbSaltTurn, 2)))))
	cs, ss := math.Cos(spin), math.Sin(spin)
	ct, stp := math.Cos(tip), math.Sin(tip)
	cp, sp := math.Cos(prec), math.Sin(prec)
	cl, sl := math.Cos(orbLean), math.Sin(orbLean)
	var r orbRot
	for k := 0; k < 3; k++ {
		var v [3]float64
		v[k] = 1
		// Spin about the orbital's z.
		x := float64(cs*v[0]) - float64(ss*v[1])
		y := float64(ss*v[0]) + float64(cs*v[1])
		z := v[2]
		// Its z up the screen: (x, y, z) → (x, z, −y).
		X, Y, Z := x, z, -y
		// Tip the top towards the viewer.
		Y, Z = float64(Y*ct)-float64(Z*stp), float64(Y*stp)+float64(Z*ct)
		// Precess about the vertical.
		X, Z = float64(X*cp)+float64(Z*sp), float64(Z*cp)-float64(X*sp)
		// Lean the top to the right.
		X, Y = float64(X*cl)+float64(Y*sl), float64(Y*cl)-float64(X*sl)
		r.m[0][k], r.m[1][k], r.m[2][k] = X, Y, Z
	}
	return r
}

// --- placing it ----------------------------------------------------------------------------

// orbGeom places the atom: its centre (world units) and the radius its cloud fills.
type orbGeom struct {
	cx, cy      float64
	r           float64
	top, bottom float64 // the open area (dots)
}

// orbFrame centres the atom in the open column beside the chat when there is one, else in
// the middle of the chat, as big as the space allows.
func orbFrame(c *dotCanvas, an spaceAnchor) orbGeom {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	cx, half := w/2, w/2
	if openH := an.bottom - an.top; an.r >= 30 && openH >= 40 && an.cx > w*0.55 {
		cx, half, top, bottom = an.cx, an.r, an.top, math.Min(an.bottom, float64(c.h))
	}
	r := 0.95 * math.Min(half/dnaAspect, (bottom-top)/2)
	return orbGeom{cx: cx / dnaAspect, cy: (top + bottom) / 2, r: math.Max(r, 10), top: top, bottom: bottom}
}

// orbPoints is how many points a stationary cloud shows at radius r (dots): the same
// density of dots at any size.
func orbPoints(r float64) int {
	return max(1200, min(orbPoolSize/2, int(1.25*r*r)))
}

// --- drawing ------------------------------------------------------------------------------

type orbView struct {
	c     *dotCanvas
	g     orbGeom
	rot   orbRot
	scale float64 // world units per Bohr radius
	z     []int16
	glow  float64 // the light sheet's exposure (1, more as a photon is absorbed or born)
}

const orbZNone = math.MinInt16

// orbJumpZoom is the most Enter's jump zooms out (log of the factor, 3×).
const orbJumpZoom = 1.0986

// plot sets a dot at world (X, Y) at depth Z if nothing nearer holds it.
func (v *orbView) plot(X, Y, Z float64, ink uint8) {
	x, y := roundInt((v.g.cx+X)*dnaAspect), roundInt(v.g.cy-Y)
	if x < 0 || y < 0 || x >= v.c.w || y >= v.c.h || float64(y) < v.g.top || float64(y) >= v.g.bottom {
		return
	}
	q := int16(clampF(math.Round(Z*64), -32000, 32000))
	k := y*v.c.w + x
	if q < v.z[k] {
		return
	}
	v.z[k] = q
	v.c.set(x, y, ink)
}

// orbVolume is the share of a cloud's points drawn as its translucent volume (the light
// sheet through the middle carries the detail).
const orbVolume = 0.6

// orbSigns are the lobes' colours by sign (−, +): bright, middle and deep.
var orbSigns = [2][3]pixelMat{
	{matOrbMinusHi, matOrbMinus, matOrbMinusDeep},
	{matOrbPlusHi, matOrbPlus, matOrbPlusDeep},
}

func orbSign(plus bool) int {
	if plus {
		return 1
	}
	return 0
}

// orbShade is a volume dot's ink and material: its sign's colour, by depth (d is Z over
// the cloud's radius, +1 nearest).
func orbShade(plus bool, d float64) (uint8, pixelMat) {
	m := orbSigns[orbSign(plus)]
	if d > 0.15 {
		return inkMid, m[1]
	}
	return inkFar, m[2]
}

// fit is the radius (Bohr radii) the view's disc shows for this mix. The zoom eases
// geometrically, so a cloud growing or shrinking tenfold does it evenly.
func (s *orbitalBio) fit(mix orbMix) float64 {
	fit := s.clouds.pool(mix.za).rFit
	if mix.zb != mix.za {
		fit *= orbExp(float64(mix.zw * math.Log(s.clouds.pool(mix.zb).rFit/fit)))
	}
	if mix.jb != mix.ja && mix.jw > 0 {
		// Enter's jump zooms out at most 3×: an electron lifted further swells past the view
		// (as the excited atom really is huge), rather than the zoom racing.
		ja := s.clouds.pool(mix.ja).rFit
		grow := math.Min(math.Log(s.clouds.pool(mix.jb).rFit/ja), orbJumpZoom)
		fit *= orbExp(float64(mix.jw * grow))
	}
	return fit
}

func drawOrbital(c *dotCanvas, an spaceAnchor, st ambientState, s *orbitalBio) {
	drawOrbBackdrop(c, orbClock(st), st.mix(orbSaltSky)^orbSaltSky)
	g := orbFrame(c, an)
	mix := s.mixAt(st)
	pa, pb := s.clouds.pool(mix.a), s.clouds.pool(mix.b)
	fit := s.fit(mix)
	if cap(s.zbuf) < c.w*c.h {
		s.zbuf = make([]int16, c.w*c.h)
	}
	v := &orbView{c: c, g: g, rot: orbRotation(st), scale: g.r / fit, z: s.zbuf[:c.w*c.h], glow: 1}
	j, jumping := s.active(st)
	if jumping {
		v.glow = 1 + float64(0.7*(orbFlare(j.age-orbJFlight)+orbFlare(j.age-j.emitAt-orbJEmit/2+3)))
	}
	for i := range v.z {
		v.z[i] = orbZNone
	}
	n := 2 * orbPoints(g.r)
	if mix.single() {
		v.cloud(pa, n, nil, 1, 0, 0)
	} else {
		v.cloud(pa, n, s.clouds.crossPsi(mix.a, mix.b), 1-mix.w, mix.w, mix.phi)
		v.cloud(pb, n, s.clouds.crossPsi(mix.b, mix.a), mix.w, 1-mix.w, mix.phi)
	}
	v.sheet(mix, pa, pb)
	v.nucleus()
	if jumping {
		v.photons(j)
	}
}

// cloud plots n of pool p's points as the translucent volume. Alone (other == nil) a
// stationary state shows those whose threshold is under ½·orbVolume. In a superposition with
// weight w of this state and wo of the other (whose ψ at these points is other), point i
// shows if its threshold is under orbVolume·w·(1 + I)/2, I = 2√(w·wo)ψψₒcos φ / (wψ² + woψₒ²)
// — the interference — so the two clouds together show |√w ψ + √wo ψₒ e^(∓iφ)|² exactly,
// and each end matches the stationary state.
func (v *orbView) cloud(p *orbPool, n int, other []float32, w, wo, phi float64) {
	salt := uint32(6400 + 17*p.st.slot())
	cosPhi := math.Cos(phi)
	R := v.g.r
	for i := 0; i < n && i < len(p.pts); i++ {
		q := p.pts[i]
		u := hash01(i, salt)
		psi := float64(q.psi)
		re := psi
		if other == nil {
			if u >= 0.5*orbVolume {
				continue
			}
		} else {
			po := float64(other[i])
			if !orbShows(u, w, wo, psi, po, cosPhi) {
				continue
			}
			re = orbLobeSign(w, wo, psi, po)
		}
		X, Y, Z := v.rot.apply(float64(q.x), float64(q.y), float64(q.z))
		X, Y, Z = float64(X*v.scale), float64(Y*v.scale), float64(Z*v.scale)
		// The view is a disc: a cloud magnified past it (mid-zoom) thins out at its edge
		// rather than spilling across the screen.
		if rr := float64(X*X) + float64(Y*Y); rr > float64(1.1*R*1.1*R) {
			if rr > float64(1.35*R*1.35*R) || u >= float64(orbVolume*dnaSmooth(1.35*R, 1.1*R, math.Sqrt(rr))) {
				continue
			}
		}
		ink, mat := orbShade(re > 0, Z/R)
		v.c.use(mat)
		v.plot(X, Y, Z, ink)
	}
}

// orbLobeSign is the colour of a point in a superposition: the sign of whichever state
// contributes more there (the boundary between them moves smoothly as the weights shift;
// colouring by the phase instead would flash whole lobes at every beat).
func orbLobeSign(w, wo, psi, po float64) float64 {
	if float64(w*psi*psi) >= float64(wo*po*po) {
		return psi
	}
	return po
}

// orbEase turns a state's amplitude √w into one proportional to w below w = 0.3.
func orbEase(w float64) float64 { return math.Min(1, math.Sqrt(w/0.3)) }

// orbFlare is a flash's strength age ticks after it: up over 3 ticks, gone in ~1.5 s.
func orbFlare(age int) float64 {
	if age < 0 || age >= 13 {
		return 0
	}
	if age < 3 {
		return float64(age+1) / 4
	}
	f := 1 - float64(age-3)/10
	return float64(f * f)
}

// orbShows reports whether a superposition shows a cloud point with threshold u: weight w
// of its own state (ψ there psi), wo of the other (ψ there po), relative phase cos φ.
func orbShows(u, w, wo, psi, po, cosPhi float64) bool {
	dens := float64(w*psi*psi) + float64(wo*po*po)
	if dens <= 0 {
		return false
	}
	inter := float64(2*math.Sqrt(float64(w*wo))*psi*po*cosPhi) / dens
	return u < float64(orbVolume*w*(1+inter))/2
}

// sheet draws the light sheet: the plane through the nucleus facing you, lit where the
// electron is likely — |Ψ|² there, dithered with a grain fixed to the screen — so the
// cloud's inside shows: radial nodes as dark rings, angular nodes as dark lines.
func (v *orbView) sheet(mix orbMix, pa, pb *orbPool) {
	g := v.g
	reach := 1.15 * g.r
	// Each state is exposed for its own typical density (a 1s cloud is ~1000× denser than a
	// 4p one), so in a change both show — and their interference, which is the beat.
	sa, sb := 1/math.Sqrt(pa.ref), 1/math.Sqrt(pb.ref)
	wa, wb := 1-mix.w, mix.w
	ca, cb := math.Sqrt(wa), math.Sqrt(wb)
	// …and a state coming or going shows in proportion to its weight (not its amplitude,
	// √w, which would snap its lobes in and out at the ends of a change).
	ca, cb = ca*orbEase(wa), cb*orbEase(wb)
	cosPhi := math.Cos(mix.phi)
	y0, y1 := int(math.Max(g.top, math.Floor(g.cy-reach))), int(math.Min(g.bottom-1, math.Ceil(g.cy+reach)))
	x0, x1 := int(math.Floor((g.cx-reach)*dnaAspect)), int(math.Ceil((g.cx+reach)*dnaAspect))
	x0, x1 = max(x0, 0), min(x1, v.c.w-1)
	inv := 1 / v.scale
	for y := y0; y <= y1; y++ {
		Y := g.cy - float64(y)
		for x := x0; x <= x1; x++ {
			X := float64(x)/dnaAspect - g.cx
			rr := float64(X*X) + float64(Y*Y)
			if rr > float64(reach*reach) {
				continue
			}
			bx, by, bz := v.rot.back(float64(X*inv), float64(Y*inv), 0)
			psa := pa.psi(bx, by, bz) * sa
			dens, re := float64(psa*psa), psa
			if !mix.single() {
				psb := pb.psi(bx, by, bz) * sb
				pa, pb := float64(ca*psa), float64(cb*psb)
				dens = float64(pa*pa) + float64(pb*pb) + float64(2*pa*pb*cosPhi)
				re = orbLobeSign(1, 1, pa, pb)
			}
			lv := math.Sqrt(math.Max(0, dens)) * float64(orbSheetGain*v.glow)
			if rr > float64(0.64*reach*reach) { // the sheet fades out at its edge
				lv *= dnaSmooth(reach, 0.8*reach, math.Sqrt(rr))
			}
			h := hash01(x*7919+y*104729, 6701)
			if lv <= h {
				continue
			}
			m := orbSigns[orbSign(re > 0)]
			mat := m[0]
			switch {
			case lv < 0.3:
				mat = m[2]
			case lv < 0.62:
				mat = m[1]
			}
			v.c.use(mat)
			v.c.set(x, y, inkNear)
		}
	}
}

const orbSheetGain = 0.55

// nucleus draws the proton: a bright point at the centre.
func (v *orbView) nucleus() {
	x, y := roundInt(v.g.cx*dnaAspect-0.5), roundInt(v.g.cy-0.5)
	for dy := -1; dy <= 2; dy++ { // a dark moat, so it reads in the densest cloud
		for dx := -1; dx <= 2; dx++ {
			v.c.clear(x+dx, y+dy)
		}
	}
	v.c.use(matOrbNucleus)
	for _, d := range [4][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
		v.c.set(x+d[0], y+d[1], inkLight)
	}
}

// --- photons -------------------------------------------------------------------------------

// orbPhotonMat is a line's colour: ultraviolet, violet, blue-green, red or infrared.
func orbPhotonMat(nm float64) pixelMat {
	switch {
	case nm < 380:
		return matOrbUV
	case nm < 455:
		return matOrbViolet
	case nm < 560:
		return matOrbCyan
	case nm < 750:
		return matOrbRed
	}
	return matOrbIR
}

// orbWaveLen is a photon's drawn wavelength (world units): longer for longer light, on a log
// scale (97 nm → ~4.7, 122 nm → ~5.4, 656 nm → ~10, 1876 nm → ~13, 4052 nm → ~15.5).
func orbWaveLen(nm float64) float64 {
	return 4.5 + float64(2*math.Log(nm/90)/math.Ln2)
}

// photons draws Enter's photons: the one flying in, the stimulating one, and the emitted
// one (or twins) flying out — and a ripple through the cloud where one is absorbed or born.
func (v *orbView) photons(j orbJump) {
	R := v.g.r
	nm := orbWavelength(j.from.n, j.to.n)
	reach := R*1.25 + 34 // where they start and finish, from the centre
	in := func(age int, ang float64) {
		if age < 0 || age > orbJFlight+6 {
			return
		}
		d := reach * (1 - float64(age)/float64(orbJFlight+2))
		v.wave(ang, d, nm, dnaSmooth(0.1*R, 0.55*R, d), 0, -1)
	}
	in(j.age, j.inAng)
	v.ripple(j.age-orbJFlight, nm)
	if j.stim {
		in(j.age-j.stimAt, j.stimAng)
	}
	born := j.emitAt + orbJEmit/2
	v.ripple(j.age-born+4, nm)
	if out := j.age - born; out >= 0 && out < orbJOut {
		d := 0.3*R + float64((reach-0.3*R)*float64(out)/float64(orbJOut-4))
		vis := dnaSmooth(0.25*R, 0.6*R, d)
		if j.stim {
			A := v.photonAmp(nm)
			v.wave(j.outAng, d, nm, vis, 1.7*A, 1)
			v.wave(j.outAng, d, nm, vis, -1.7*A, 1)
		} else {
			v.wave(j.outAng, d, nm, vis, 0, 1)
		}
	}
}

// photonSize scales photons with the view.
func (v *orbView) photonSize() float64 { return clampF(v.g.r/50, 0.9, 1.6) }

func (v *orbView) photonAmp(nm float64) float64 {
	return float64((1.6 + float64(0.3*orbWaveLen(nm))) * v.photonSize())
}

// ripple is a ring of the photon's colour spreading through the cloud from the nucleus, age
// ticks after a photon is absorbed (or as one is born).
func (v *orbView) ripple(age int, nm float64) {
	const life = 12
	if age < 0 || age >= life {
		return
	}
	t := float64(age) / life
	rad := v.g.r * (0.12 + float64(0.95*t))
	vis := 1 - float64(t*t)
	v.c.use(orbPhotonMat(nm))
	n := int(2 * math.Pi * rad / 2.2)
	for k := 0; k < n; k++ {
		a := 2 * math.Pi * float64(k) / float64(n)
		x := roundInt((v.g.cx + float64(rad*math.Cos(a))) * dnaAspect)
		y := roundInt(v.g.cy + float64(rad*math.Sin(a)))
		if float64(y) < v.g.top || float64(y) >= v.g.bottom || hash01(k*31+age, 6511) >= vis {
			continue
		}
		v.c.set(x, y, inkNear)
	}
}

// wave draws a photon as a wave packet centred at distance d from the nucleus along screen
// angle ang (y down), offset sideways by side, thinned to vis, with a fading streak behind
// it (trail −1: it travels inwards, +1 outwards).
func (v *orbView) wave(ang, d, nm, vis, side, trail float64) {
	if vis <= 0 {
		return
	}
	k := v.photonSize()
	lam := float64(orbWaveLen(nm) * k)
	amp := v.photonAmp(nm)
	half := 2.6 * lam
	ux, uy := math.Cos(ang), math.Sin(ang) // along the path, outwards (y down)
	nx, ny := -uy, ux
	cx, cy := v.g.cx+float64(ux*d), v.g.cy+float64(uy*d)
	v.c.use(orbPhotonMat(nm))
	put := func(px, py float64, ink uint8, dens float64) {
		x, y := roundInt(px*dnaAspect), roundInt(py)
		if float64(y) < v.g.top || float64(y) >= v.g.bottom {
			return
		}
		if dens < 1 && hash01(x*7919+y*104729, 6501) >= dens {
			return
		}
		v.c.set(x, y, ink)
	}
	// The streak: where it has been, behind it.
	for s := half; s < half+float64(3*lam); s += 1.6 {
		f := 1 - (s-half)/float64(3*lam)
		b := s * -trail
		put(cx+float64(ux*b)+float64(nx*side), cy+float64(uy*b)+float64(ny*side), inkMid, float64(vis*f*0.8))
	}
	steps := int(2 * half / 0.25)
	for i := 0; i <= steps; i++ {
		s := -half + float64(float64(i)*0.25)
		e := 1 - float64((s/half)*(s/half))
		env := float64(e * e)
		off := side + float64(amp*env*math.Sin(2*math.Pi*s/lam))
		ink := uint8(inkNear)
		if env > 0.35 {
			ink = inkLight
		}
		dens := float64(vis * math.Min(1, 0.25+env))
		px, py := cx+float64(ux*s)+float64(nx*off), cy+float64(uy*s)+float64(ny*off)
		put(px, py, ink, dens)
		if env > 0.3 { // thicker through its middle
			put(px+float64(nx*0.5), py+float64(ny*0.5), ink, dens)
		}
	}
}

// --- the backdrop -------------------------------------------------------------------------

// drawOrbBackdrop scatters faint specks across the whole canvas, drifting very slowly: the
// vacuum round the atom (and texture for the blank cells of a narrow screen).
func drawOrbBackdrop(c *dotCanvas, clock float64, sm uint32) {
	w, h := float64(c.w), float64(c.h)
	n := int(w * h * 0.0022)
	c.use(matNone)
	for i := 0; i < n; i++ {
		x := wrapModF(float64(hash01(i, 6601^sm)*w)+float64(clock*0.03*(hash01(i, 6602^sm)-0.5)), w)
		y := wrapModF(float64(hash01(i, 6603^sm)*h)+float64(clock*0.02*(hash01(i, 6604^sm)-0.5)), h)
		c.set(int(x), int(y), inkFar)
	}
	c.use(matOrbMinusDeep)
	for i := 0; i < int(w*h*0.0004); i++ {
		x := wrapModF(float64(hash01(i, 6605^sm)*w)+float64(clock*0.05*(hash01(i, 6606^sm)-0.5)), w)
		y := wrapModF(float64(hash01(i, 6607^sm)*h)+float64(clock*0.04*(hash01(i, 6608^sm)-0.5)), h)
		c.set(int(x), int(y), inkFar)
	}
}
