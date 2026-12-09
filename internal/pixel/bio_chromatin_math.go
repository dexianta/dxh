package pixel

import "math"

// The chromatin scene's small toolkit: 3-vectors, rotations (matrices and quaternions), FMA-safe
// easing and noise, and a depth-buffered painter. Every product that feeds a sum is rounded on
// its own (float64(a*b)), so native builds (which fuse multiply-adds on arm64) and the wasm
// gallery agree to the bit.

type cv3 struct{ x, y, z float64 }

func (a cv3) add(b cv3) cv3 { return cv3{a.x + b.x, a.y + b.y, a.z + b.z} }
func (a cv3) sub(b cv3) cv3 { return cv3{a.x - b.x, a.y - b.y, a.z - b.z} }
func (a cv3) mul(s float64) cv3 {
	return cv3{float64(a.x * s), float64(a.y * s), float64(a.z * s)}
}

// madd is a + b·s.
func (a cv3) madd(b cv3, s float64) cv3 {
	return cv3{a.x + float64(b.x*s), a.y + float64(b.y*s), a.z + float64(b.z*s)}
}

func (a cv3) dot(b cv3) float64 {
	return float64(a.x*b.x) + float64(a.y*b.y) + float64(a.z*b.z)
}

func (a cv3) cross(b cv3) cv3 {
	return cv3{
		float64(a.y*b.z) - float64(a.z*b.y),
		float64(a.z*b.x) - float64(a.x*b.z),
		float64(a.x*b.y) - float64(a.y*b.x),
	}
}

func (a cv3) length() float64 { return math.Sqrt(a.dot(a)) }

func (a cv3) norm() cv3 {
	l := a.length()
	if l == 0 {
		return a
	}
	return a.mul(1 / l)
}

// lerp3 is a + (b - a)·t.
func lerp3(a, b cv3, t float64) cv3 { return a.madd(b.sub(a), t) }

// lerpF is a + (b - a)·t.
func lerpF(a, b, t float64) float64 { return a + float64((b-a)*t) }

// cmat3 is a 3×3 matrix by rows.
type cmat3 [3]cv3

func (m cmat3) apply(v cv3) cv3 { return cv3{m[0].dot(v), m[1].dot(v), m[2].dot(v)} }

func (m cmat3) col(i int) cv3 {
	switch i {
	case 0:
		return cv3{m[0].x, m[1].x, m[2].x}
	case 1:
		return cv3{m[0].y, m[1].y, m[2].y}
	}
	return cv3{m[0].z, m[1].z, m[2].z}
}

func (m cmat3) times(n cmat3) cmat3 {
	c0, c1, c2 := n.col(0), n.col(1), n.col(2)
	var out cmat3
	for i := 0; i < 3; i++ {
		out[i] = cv3{m[i].dot(c0), m[i].dot(c1), m[i].dot(c2)}
	}
	return out
}

// cRotY turns about the vertical (y) axis.
func cRotY(a float64) cmat3 {
	s, c := math.Sin(a), math.Cos(a)
	return cmat3{{c, 0, s}, {0, 1, 0}, {-s, 0, c}}
}

// cquat is a unit quaternion (a rotation).
type cquat struct{ w, x, y, z float64 }

func cquatAxis(axis cv3, ang float64) cquat {
	a := axis.norm()
	s, c := math.Sin(ang/2), math.Cos(ang/2)
	return cquat{c, float64(a.x * s), float64(a.y * s), float64(a.z * s)}
}

func (a cquat) times(b cquat) cquat {
	return cquat{
		w: float64(a.w*b.w) - float64(a.x*b.x) - float64(a.y*b.y) - float64(a.z*b.z),
		x: float64(a.w*b.x) + float64(a.x*b.w) + float64(a.y*b.z) - float64(a.z*b.y),
		y: float64(a.w*b.y) - float64(a.x*b.z) + float64(a.y*b.w) + float64(a.z*b.x),
		z: float64(a.w*b.z) + float64(a.x*b.y) - float64(a.y*b.x) + float64(a.z*b.w),
	}
}

func (q cquat) normed() cquat {
	l := math.Sqrt(float64(q.w*q.w) + float64(q.x*q.x) + float64(q.y*q.y) + float64(q.z*q.z))
	if l == 0 {
		return cquat{w: 1}
	}
	return cquat{q.w / l, q.x / l, q.y / l, q.z / l}
}

func (q cquat) mat() cmat3 {
	w, x, y, z := q.w, q.x, q.y, q.z
	xx, yy, zz := float64(x*x), float64(y*y), float64(z*z)
	xy, xz, yz := float64(x*y), float64(x*z), float64(y*z)
	wx, wy, wz := float64(w*x), float64(w*y), float64(w*z)
	return cmat3{
		{1 - float64(2*(yy+zz)), 2 * (xy - wz), 2 * (xz + wy)},
		{2 * (xy + wz), 1 - float64(2*(xx+zz)), 2 * (yz - wx)},
		{2 * (xz - wy), 2 * (yz + wx), 1 - float64(2*(xx+yy))},
	}
}

// cnlerp blends two rotations (the shorter way round), normalised: smooth, and exact at
// t = 0 and 1.
func cnlerp(a, b cquat, t float64) cquat {
	d := float64(a.w*b.w) + float64(a.x*b.x) + float64(a.y*b.y) + float64(a.z*b.z)
	if d < 0 {
		b = cquat{-b.w, -b.x, -b.y, -b.z}
	}
	return cquat{lerpF(a.w, b.w, t), lerpF(a.x, b.x, t), lerpF(a.y, b.y, t), lerpF(a.z, b.z, t)}.normed()
}

// cquatFromMat is the rotation a (proper, orthonormal) matrix makes, as a quaternion.
func cquatFromMat(m cmat3) cquat {
	tr := m[0].x + m[1].y + m[2].z
	switch {
	case tr > 0:
		s := float64(math.Sqrt(tr+1) * 2)
		return cquat{s / 4, (m[2].y - m[1].z) / s, (m[0].z - m[2].x) / s, (m[1].x - m[0].y) / s}.normed()
	case m[0].x > m[1].y && m[0].x > m[2].z:
		s := float64(math.Sqrt(1+m[0].x-m[1].y-m[2].z) * 2)
		return cquat{(m[2].y - m[1].z) / s, s / 4, (m[0].y + m[1].x) / s, (m[0].z + m[2].x) / s}.normed()
	case m[1].y > m[2].z:
		s := float64(math.Sqrt(1+m[1].y-m[0].x-m[2].z) * 2)
		return cquat{(m[0].z - m[2].x) / s, (m[0].y + m[1].x) / s, s / 4, (m[1].z + m[2].y) / s}.normed()
	}
	s := float64(math.Sqrt(1+m[2].z-m[0].x-m[1].y) * 2)
	return cquat{(m[1].x - m[0].y) / s, (m[0].z + m[2].x) / s, (m[1].z + m[2].y) / s, s / 4}.normed()
}

// cquatBetween is the shortest rotation taking direction a onto direction b.
func cquatBetween(a, b cv3) cquat {
	a, b = a.norm(), b.norm()
	ax := a.cross(b)
	s := ax.length()
	if s < 1e-12 {
		if a.dot(b) > 0 {
			return cquat{w: 1}
		}
		return cquatAxis(cv3{1, 0, 0}, math.Pi)
	}
	return cquatAxis(ax, math.Atan2(s, a.dot(b)))
}

// cEuler is roll (about the view axis) · pitch (top towards the viewer) · yaw (about the
// vertical), applied yaw first.
func cEuler(yaw, pitch, roll float64) cquat {
	return cquatAxis(cv3{0, 0, 1}, roll).times(cquatAxis(cv3{1, 0, 0}, pitch)).times(cquatAxis(cv3{0, 1, 0}, yaw))
}

// chrSmooth is smoothstep, FMA-safe.
func chrSmooth(e0, e1, x float64) float64 {
	t := clampF((x-e0)/(e1-e0), 0, 1)
	return float64(t*t) * (3 - float64(2*t))
}

// chrBump rises over [a, b] and falls over [c, d].
func chrBump(a, b, c, d, x float64) float64 {
	return chrSmooth(a, b, x) * (1 - chrSmooth(c, d, x))
}

// chrNoise is smooth 1-D value noise in [0, 1), FMA-safe.
func chrNoise(x float64, salt uint32) float64 {
	i := math.Floor(x)
	t := chrSmooth(0, 1, x-i)
	a, b := hash01(int(i), salt), hash01(int(i)+1, salt)
	return a + float64((b-a)*t)
}

// chrNoise2 is smooth 2-D value noise in [0, 1), FMA-safe.
func chrNoise2(x, y float64, salt uint32) float64 {
	xi, yi := math.Floor(x), math.Floor(y)
	sx, sy := chrSmooth(0, 1, x-xi), chrSmooth(0, 1, y-yi)
	ix, iy := int(xi), int(yi)
	h := func(i, j int) float64 { return hash01(i*73856093^j*19349663, salt) }
	top := lerpF(h(ix, iy), h(ix+1, iy), sx)
	bot := lerpF(h(ix, iy+1), h(ix+1, iy+1), sx)
	return lerpF(top, bot, sy)
}

// chrGrain is a fixed per-dot threshold in [0, 1): a dot shows when its weight beats it, so a
// fading layer loses (or gains) dots one by one, never flickering.
func chrGrain(x, y int, salt uint32) float64 { return hash01(x*7919+y*104729, salt) }

// --- the depth-buffered painter --------------------------------------------------------------

type chrPainter struct {
	c          *dotCanvas
	z          []float32
	top, bot   float64 // the structure fades out over the open area's top and bottom
	fadeTop    float64
	fadeBottom float64
	front      []int32 // near backbone dots, for the crossing gaps
	// fade (0…1) brings what's drawn in (or out) by brightness, not by thinning it out: dim
	// grey first, then mid grey, then (from 0.5) its own colours — so a fading shape stays whole.
	fade float64
	// keyed fades pick each dot's moment from key (a patch of the object being drawn) rather
	// than from its place on screen, so a fading object that moves dissolves without shimmer.
	keyed   bool
	key     int
	keyBase int
}

// keyTo anchors the fade to object k; sub narrows it to patch i of that object; unkey
// returns to the screen.
func (p *chrPainter) keyTo(k int) { p.keyed, p.key, p.keyBase = true, k, k }
func (p *chrPainter) sub(i int)   { p.key = p.keyBase*1021 + i }
func (p *chrPainter) unkey()      { p.keyed = false }

const chrZNone = -1e30

func newChrPainter(c *dotCanvas, scratch []float32, top, bottom float64) *chrPainter {
	if cap(scratch) < c.w*c.h {
		scratch = make([]float32, c.w*c.h)
	}
	p := &chrPainter{c: c, z: scratch[:c.w*c.h], top: top, bot: bottom, fade: 1}
	for i := range p.z {
		p.z[i] = chrZNone
	}
	p.front = p.front[:0]
	return p
}

// edge is the fade at the open area's top and bottom.
func (p *chrPainter) edge(y int) float64 {
	f := float64(y)
	if f >= p.top+10 && f <= p.bot-10 {
		return 1
	}
	return chrSmooth(p.top, p.top+10, f) * chrSmooth(p.bot, p.bot-10, f)
}

// plot sets a dot (z in dots, nearer is larger) unless something nearer holds it; dens < 1
// thins it with a grain fixed to the screen.
func (p *chrPainter) plot(x, y int, z float64, ink uint8, dens float64) bool {
	if x < 0 || y < 0 || x >= p.c.w || y >= p.c.h {
		return false
	}
	dens *= p.edge(y)
	if dens <= 0 || dens < 1 && chrGrain(x, y, 4451) >= dens {
		return false
	}
	k := y*p.c.w + x
	if float32(z) < p.z[k] {
		return false
	}
	if p.fade < 0.5 {
		if p.fade <= 0 {
			return false
		}
		g, lvl := chrGrain(x, y, 4457), float64(p.fade*6)
		if p.keyed {
			g = hash01(p.key, 4457)
		}
		stage := uint8(inkNone)
		switch {
		case lvl < 1:
			if g >= float64(lvl*2.5) {
				return false
			}
			stage = inkFar
		case lvl < 2:
			stage = inkFar
			if g < lvl-1 {
				stage = inkMid
			}
		case g >= lvl-2:
			stage = inkMid
		}
		if stage != inkNone {
			p.z[k] = float32(z)
			pen := p.c.use(matNone)
			p.c.set(x, y, min(ink, stage))
			p.c.use(pen)
			return true
		}
	}
	p.z[k] = float32(z)
	p.c.set(x, y, ink)
	return true
}

// hole marks a dot as covered by something at depth z that shows nothing there (a groove):
// it hides whatever lies behind without lighting the dot.
func (p *chrPainter) hole(x, y int, z float64) {
	if x < 0 || y < 0 || x >= p.c.w || y >= p.c.h {
		return
	}
	k := y*p.c.w + x
	if float32(z) < p.z[k] {
		return
	}
	p.z[k] = float32(z)
	p.c.clear(x, y)
}

// gaps opens a dot's gap beside each near backbone dot over whatever lies well behind it, so
// crossings read as over and under.
func (p *chrPainter) gaps(depth float64) {
	w := p.c.w
	for _, k := range p.front {
		zf := float64(p.z[k])
		x, y := int(k)%w, int(k)/w
		for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			nx, ny := x+d[0], y+d[1]
			if nx < 0 || ny < 0 || nx >= w || ny >= p.c.h {
				continue
			}
			if zn := float64(p.z[ny*w+nx]); zn > chrZNone/2 && zn < zf-depth {
				p.c.clear(nx, ny)
				p.z[ny*w+nx] = chrZNone
			}
		}
	}
}

// glow is a soft bead (radius r vertical dots at cx, cy): a bright core and a dithered halo,
// in front of everything.
func (p *chrPainter) glow(cx, cy, r, vis float64, core, halo pixelMat) {
	if vis <= 0 || r <= 0 {
		return
	}
	rx := float64(r * chrAspect)
	for y := int(math.Floor(cy - r)); y <= int(math.Ceil(cy+r)); y++ {
		for x := int(math.Floor(cx - rx)); x <= int(math.Ceil(cx+rx)); x++ {
			dx, dy := (float64(x)-cx)/chrAspect, float64(y)-cy
			rr := math.Sqrt(float64(dx*dx)+float64(dy*dy)) / r
			switch {
			case rr > 1:
			case rr < 0.4:
				p.c.use(core)
				p.plot(x, y, 1e6, inkLight, vis)
			default:
				f := (1 - rr) / 0.6
				p.c.use(halo)
				p.plot(x, y, 1e6-1, inkNear, float64(vis*0.8*f*f))
			}
		}
	}
}
