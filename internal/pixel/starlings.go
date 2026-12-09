package pixel

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel starlings: a murmuration of starlings over a reed bed at dusk. A real flocking simulation in three
// dimensions: each bird steers by its seven nearest neighbours — a fixed number, not everyone
// within some distance, which is what field studies of real murmurations found and why the
// flock holds together while it constantly changes shape — matching their heading, keeping
// near them and out of their way, at a steady flying speed. Seen from the ground, the flock's
// folds, where it overlaps itself, glow denser. Over an evening the birds gather from the
// sides, swirl as the sunset fades, then pour down into the reeds to roost; night falls, and
// the next evening begins. Typing makes the flock restless (faster, more turns, time running
// quicker). Enter sends a peregrine falcon diving through: the birds near it scatter, and the
// alarm spreads bird to bird as a wave across the flock.
//
// The flock has memory (it can't be computed from the clock alone): Motion steps it each tick.
// Arithmetic is written so it rounds the same everywhere (explicit float64 conversions stop a
// compiler fusing multiply-adds), keeping the browser build's frames identical to native.

const (
	murBirds       = 1200
	murK           = 7    // neighbours each bird steers by
	murEvening     = 4000 // simulation steps per evening
	murStart       = 0.15 // a fresh scene opens with the flock already up
	murGather      = 0.12 // birds arriving…
	murRoost       = 0.80 // …the flock heads down to roost…
	murNight       = 0.92 // …and night falls
	murDT          = 0.04 // seconds per step: small, so a tick moves a bird a dot or two
	murCell        = 5.0  // neighbour-grid cell (world units ≈ metres)
	murTable       = 4096 // neighbour-grid hash buckets
	murGround      = 24.0 // the reed tops (world y; y points down)
	murHalfW       = 60.0 // the world's half-width
	murFalconSteps = 60
	murWallX       = 26.0 // birds turn back beyond this far out (world units)…
	murWallTop     = 26.0 // …this high…
	murWallLow     = 6.0  // …and this low, until it's time to roost
)

// flock is the murmuration's state: every bird's position and velocity (x right, y down, z
// towards the viewer), how alarmed it is, and whether it has landed.
type flock struct {
	evening int
	step    int // steps into this evening
	p, v    []float64
	nv      []float64 // next velocities (double buffer)
	agit    []float64
	landed  []bool
	alive   int
	falcon  int // steps of the falcon's dive left
	fp, fv  [3]float64
	head    []int32
	next    []int32
}

// ensure sets up the first evening's flock, already in the air.
func (f *flock) ensure() {
	if f.p == nil {
		f.reset(0, int(murStart*murEvening))
	}
}

// reset starts evening e at step: before the flock has gathered, the birds come in from the
// sides in small groups; after, they're already one flock.
func (f *flock) reset(e, step int) {
	f.evening, f.step, f.falcon = e, step, 0
	f.p = make([]float64, murBirds*3)
	f.v = make([]float64, murBirds*3)
	f.nv = make([]float64, murBirds*3)
	f.agit = make([]float64, murBirds)
	f.landed = make([]bool, murBirds)
	f.alive = murBirds
	salt := uint32(8000 + (e&0xFFFF)*7)
	gathering := float64(step)/murEvening < murGather
	for i := 0; i < murBirds; i++ {
		h := func(k uint32) float64 { return hash01(i, salt+k) }
		var x, y, z, vx, vy float64
		if gathering {
			g := i % 12
			side := 1.0
			if hash01(g, salt+20) < 0.5 {
				side = -1
			}
			x = side * (75 + 25*hash01(g, salt+21))
			y = -18 + 24*hash01(g, salt+22)
			z = -15 + 30*hash01(g, salt+23)
			vx, vy = -side*10, 1-2*hash01(g, salt+24)
		} else {
			vx, vy = 10, 0.5
		}
		if gathering {
			// A loose ball around the group's centre.
			r := math.Cbrt(h(1))
			th, ph := 2*math.Pi*h(2), math.Acos(2*h(3)-1)
			f.p[i*3] = x + float64(r*5*math.Sin(ph)*math.Cos(th))
			f.p[i*3+1] = y - 4 + float64(r*3*math.Cos(ph))
			f.p[i*3+2] = z + float64(r*5*math.Sin(ph)*math.Sin(th))
		} else {
			// Already one flock: a twisting ribbon, thick in the middle and thin at the ends,
			// the shape murmurations so often take.
			t := h(1)
			bulge := math.Sin(math.Pi * t)
			ang := 2 * math.Pi * h(2)
			rad := math.Sqrt(h(3)) * (0.8 + 5.5*bulge)
			x = -24 + 48*t
			y = -9 + 7*math.Sin(2*math.Pi*t*1.2)
			z = 9 * math.Cos(2*math.Pi*t)
			f.p[i*3] = x + float64(rad*0.6*math.Cos(ang))
			f.p[i*3+1] = y + float64(rad*0.55*math.Sin(ang))
			f.p[i*3+2] = z + float64(rad*math.Sin(ang))
			vy = 1.5 * math.Cos(2*math.Pi*t*1.2) // following the ribbon's curve, gently
		}
		f.v[i*3] = vx + 2*(h(4)-0.5)
		f.v[i*3+1] = vy + 2*(h(5)-0.5)
		f.v[i*3+2] = 2 * (h(6) - 0.5)
	}
}

// phase is how far through the evening the flock is (0..1).
func (f *flock) phase() float64 { return float64(f.step) / murEvening }

// murSteps is how many simulation steps a tick runs: typing makes time run quicker.
func murSteps(vel float64) int { return 1 + int(math.Min(1, vel*0.45)) }

// murHome is where the flock is drawn to at phase u: a target wandering the sky, so the flock
// roams, settling to the roost over the reeds as the evening ends.
func murHome(u float64, e int) (x, y, z float64) {
	k := 2 * math.Pi * u
	o := float64(e%7) * 0.9
	x = 16*math.Sin(k*1.7+1+o) + 6*math.Sin(k*4.3+o)
	y = -7 + 5*math.Sin(k*2.9+2*o)
	z = 10 * math.Sin(k*1.3+o)
	if w := smoothstep(murRoost, murRoost+0.05, u); w > 0 {
		x, y, z = x*(1-w), y*(1-w)+(murGround+4)*w, z*(1-w)
	}
	return x, y, z
}

func murHash(ix, iy, iz int) int {
	return int(uint32(ix*73856093^iy*19349663^iz*83492791) & (murTable - 1))
}

func murCellOf(v float64) int { return int(math.Floor(v / murCell)) }

// advance runs n simulation steps; energy (0..1) is how restless typing has made the flock.
func (f *flock) advance(n int, energy float64) {
	f.ensure()
	for ; n > 0; n-- {
		f.stepOnce(energy)
	}
}

func (f *flock) stepOnce(energy float64) {
	u := f.phase()
	if u >= 1 {
		f.reset(f.evening+1, 0)
		u = 0
	}
	if f.head == nil {
		f.head = make([]int32, murTable)
		f.next = make([]int32, murBirds)
	}
	for i := range f.head {
		f.head[i] = -1
	}
	for i := 0; i < murBirds; i++ {
		if f.landed[i] {
			continue
		}
		b := murHash(murCellOf(f.p[i*3]), murCellOf(f.p[i*3+1]), murCellOf(f.p[i*3+2]))
		f.next[i] = f.head[b]
		f.head[b] = int32(i)
	}
	hx, hy, hz := murHome(u, f.evening)
	// The whole flock's centre: a weak pull towards it lets fragments find each other again.
	var gx, gy, gz float64
	if f.alive > 0 {
		for i := 0; i < murBirds; i++ {
			if !f.landed[i] {
				gx, gy, gz = gx+f.p[i*3], gy+f.p[i*3+1], gz+f.p[i*3+2]
			}
		}
		inv := 1 / float64(f.alive)
		gx, gy, gz = float64(gx*inv), float64(gy*inv), float64(gz*inv)
	}
	roost := smoothstep(murRoost, murRoost+0.05, u)
	speed := 10 + 3*energy
	wall := 2 * float64(speed/10) * float64(speed/10) // faster birds need firmer walls to turn in time
	var nbr [murK]int32
	var nd [murK]float64
	var seen [27]int
	for i := 0; i < murBirds; i++ {
		if f.landed[i] {
			continue
		}
		px, py, pz := f.p[i*3], f.p[i*3+1], f.p[i*3+2]
		vx, vy, vz := f.v[i*3], f.v[i*3+1], f.v[i*3+2]
		// The seven nearest birds (searching the 27 grid cells around this one).
		n := 0
		cx, cy, cz := murCellOf(px), murCellOf(py), murCellOf(pz)
		ns := 0
		for dx := -1; dx <= 1; dx++ {
			for dy := -1; dy <= 1; dy++ {
				for dz := -1; dz <= 1; dz++ {
					b := murHash(cx+dx, cy+dy, cz+dz)
					dup := false
					for _, s := range seen[:ns] {
						if s == b {
							dup = true
							break
						}
					}
					if dup {
						continue
					}
					seen[ns] = b
					ns++
					for j := f.head[b]; j >= 0; j = f.next[j] {
						if int(j) == i {
							continue
						}
						ex, ey, ez := f.p[j*3]-px, f.p[j*3+1]-py, f.p[j*3+2]-pz
						d := float64(ex*ex) + float64(ey*ey) + float64(ez*ez)
						if n < murK || d < nd[n-1] {
							k := min(n, murK-1)
							for k > 0 && nd[k-1] > d {
								nd[k], nbr[k] = nd[k-1], nbr[k-1]
								k--
							}
							nd[k], nbr[k] = d, j
							n = min(n+1, murK)
						}
					}
				}
			}
		}
		var ax, ay, az, alarm float64
		if n > 0 {
			var mx, my, mz, ux, uy, uz float64
			for k := 0; k < n; k++ {
				j := int(nbr[k])
				mx, my, mz = mx+f.p[j*3], my+f.p[j*3+1], mz+f.p[j*3+2]
				ux, uy, uz = ux+f.v[j*3], uy+f.v[j*3+1], uz+f.v[j*3+2]
				alarm = math.Max(alarm, f.agit[j])
				if d := math.Sqrt(nd[k]); d < 0.8 && d > 1e-6 {
					push := float64((0.8 - d) / d * 6)
					ax -= float64((f.p[j*3] - px) * push)
					ay -= float64((f.p[j*3+1] - py) * push)
					az -= float64((f.p[j*3+2] - pz) * push)
				}
			}
			inv := 1 / float64(n)
			ax += float64((float64(mx*inv)-px)*0.9) + float64((float64(ux*inv)-vx)*1.5)
			ay += float64((float64(my*inv)-py)*0.9) + float64((float64(uy*inv)-vy)*1.5)
			az += float64((float64(mz*inv)-pz)*0.9) + float64((float64(uz*inv)-vz)*1.5)
		}
		ax += float64((gx - px) * 0.08)
		ay += float64((gy - py) * 0.08)
		az += float64((gz - pz) * 0.08)
		// Home: the wandering target, gently; harder walls at the edges of the sky.
		ax += float64((hx - px) * 0.03)
		ay += float64((hy - py) * (0.035 + 0.4*roost))
		az += float64((hz - pz) * 0.02)
		// The edges of the sky: birds turn back before they leave the view (the whole flock
		// banks round, as murmurations do at the edge of their airspace).
		if over := math.Abs(px) - murWallX; over > 0 {
			ax -= math.Copysign(float64(over*wall), px)
		}
		if over := -murWallTop - py; over > 0 {
			ay += float64(over * wall)
		}
		if over := py - murWallLow; over > 0 && roost == 0 {
			ay -= float64(over * wall)
		}
		if over := math.Abs(pz) - 22; over > 0 {
			az -= math.Copysign(float64(over*0.6), pz)
		}
		// A little individual wandering, smooth in time (not re-rolled every step).
		nt := float64(f.step)*0.03 + float64(i)*7.31 + float64(f.evening)*31
		ax += 1.2 * (noise1(nt, 1801) - 0.5)
		ay += 0.8 * (noise1(nt, 1802) - 0.5)
		az += 1.2 * (noise1(nt, 1803) - 0.5)
		// The falcon: birds near it flee, and are alarmed.
		a := math.Max(f.agit[i]*0.93, alarm*0.86)
		if f.falcon > 0 {
			ex, ey, ez := px-f.fp[0], py-f.fp[1], pz-f.fp[2]
			if d := math.Sqrt(float64(ex*ex) + float64(ey*ey) + float64(ez*ez)); d < 12 && d > 1e-6 {
				flee := float64(160 / (d + 1) / d)
				ax, ay, az = ax+float64(ex*flee), ay+float64(ey*flee), az+float64(ez*flee)
				a = 1
			}
		}
		// Alarmed birds roll away: a sharp turn across their heading.
		if a > 0.05 {
			ax += float64(-vz * a * 0.5)
			az += float64(vx * a * 0.5)
		}
		f.agit[i] = a
		nvx := vx + float64(ax*murDT)
		nvy := vy + float64(ay*murDT)
		nvz := vz + float64(az*murDT)
		// Steady flying speed (a little faster when alarmed).
		sp := math.Sqrt(float64(nvx*nvx) + float64(nvy*nvy) + float64(nvz*nvz))
		want := speed + 3*a
		if sp > 1e-6 {
			k := float64((sp + float64((want-sp)*0.25)) / sp)
			nvx, nvy, nvz = float64(nvx*k), float64(nvy*k), float64(nvz*k)
		}
		f.nv[i*3], f.nv[i*3+1], f.nv[i*3+2] = nvx, nvy, nvz
	}
	for i := 0; i < murBirds; i++ {
		if f.landed[i] {
			continue
		}
		for k := 0; k < 3; k++ {
			f.v[i*3+k] = f.nv[i*3+k]
			f.p[i*3+k] += float64(f.v[i*3+k] * murDT)
		}
		if roost > 0.3 && f.p[i*3+1] > murGround {
			f.landed[i] = true
			f.alive--
		}
	}
	if f.falcon > 0 {
		f.falcon--
		for k := 0; k < 3; k++ {
			f.fp[k] += float64(f.fv[k] * murDT)
		}
	}
	f.step++
}

// strike sends a peregrine falcon diving through the middle of the flock.
func (f *flock) strike() {
	f.ensure()
	if f.alive == 0 {
		return
	}
	var mx, my, mz float64
	for i := 0; i < murBirds; i++ {
		if !f.landed[i] {
			mx, my, mz = mx+f.p[i*3], my+f.p[i*3+1], mz+f.p[i*3+2]
		}
	}
	inv := 1 / float64(f.alive)
	mx, my, mz = mx*inv, my*inv, mz*inv
	f.fp = [3]float64{mx + 36, my - 30, mz}
	f.fv = [3]float64{-36 * 2 / (murFalconSteps * murDT), 30 * 2 / (murFalconSteps * murDT), 0}
	f.falcon = murFalconSteps
}

// murView maps the flock's world to the screen: the reed tops sit near the bottom of the chat,
// and the sky fills the open area above them.
type murView struct {
	cx, cy, k float64 // screen centre of world (0, 0), dots per world unit
	ground    float64 // the reed tops, in dots
}

func starlingsFrame(c *dotCanvas, an spaceAnchor) murView {
	cx, _, _ := astroCentre(c, an)
	bottom := math.Min(an.chatBottom, float64(c.h))
	ground := bottom - 6
	top := an.chatTop
	// The flock's usual height (world y = -8) sits a little above the middle of the sky, the
	// reed tops on the ground line; no wider than lets the flock's roaming fit the screen.
	k := 0.55 * (ground - top) / (murGround + 8)
	k = math.Min(k, float64(c.w)*0.5/(murHalfW*0.7*snStretch))
	return murView{cx: cx, cy: ground - murGround*k, k: k, ground: ground}
}

func (v murView) at(x, y, z float64) (float64, float64) {
	persp := 1 + z*0.006
	return v.cx + x*v.k*snStretch*persp, v.cy + y*v.k*persp
}

func drawStarlingsField(c *dotCanvas, an spaceAnchor, st ambientState, f *flock) {
	if f == nil {
		f = &flock{}
	}
	f.ensure()
	v := starlingsFrame(c, an)
	u := f.phase()
	dusk := 1 - smoothstep(murRoost-0.1, murNight, u) // how much sunset is left
	drawBackdropStars(c, 1701, 0.0004+0.0014*(1-dusk))
	drawMurSunset(c, v, dusk)
	drawMurReeds(c, v)

	// Birds: each a dot, brighter where the flock is densest (and where the alarm is).
	cols, rows := (c.w+1)/2, (c.h+3)/4
	count := make([]uint8, cols*rows)
	type dot struct {
		x, y int
		a    float64
	}
	dots := make([]dot, 0, f.alive)
	for i := 0; i < murBirds; i++ {
		if f.landed[i] {
			continue
		}
		x, y := v.at(f.p[i*3], f.p[i*3+1], f.p[i*3+2])
		ix, iy := roundInt(x), roundInt(y)
		if ix < 0 || iy < 0 || ix >= c.w || iy >= c.h || float64(iy) >= v.ground {
			continue
		}
		if ci := (iy/4)*cols + ix/2; count[ci] < 255 {
			count[ci]++
		}
		dots = append(dots, dot{ix, iy, f.agit[i]})
	}
	// Brightness follows the flock's local density, averaged over neighbouring cells, so it
	// flows as the flock moves instead of flickering cell by cell.
	at := func(cx, cy int) float64 {
		if cx < 0 || cy < 0 || cx >= cols || cy >= rows {
			return 0
		}
		return float64(count[cy*cols+cx])
	}
	for _, d := range dots {
		cx, cy := d.x/2, d.y/4
		dens := (4*at(cx, cy) + at(cx-1, cy) + at(cx+1, cy) + at(cx, cy-1) + at(cx, cy+1)) / 8
		ink, mat := inkFar, matStarling
		switch {
		case dens > 4.5:
			ink, mat = inkLight, matStarlingDense
		case dens > 2.2:
			ink, mat = inkNear, matStarlingDense
		case dens > 1:
			ink = inkMid
		}
		if d.a > 0.5 { // the alarm wave: a shade brighter as it rolls through
			ink = min(inkLight, ink+1)
			if d.a > 0.75 {
				mat = matStarlingAlarm
			}
		}
		c.use(mat)
		c.set(d.x, d.y, ink)
	}
	// The falcon: a small dark-winged arrowhead, stooping.
	if f.falcon > 0 {
		x, y := v.at(f.fp[0], f.fp[1], f.fp[2])
		fx, fy := roundInt(x), roundInt(y)
		c.use(matFalcon)
		for _, o := range [][2]int{{0, 0}, {1, 0}, {-1, -1}, {-2, -1}, {1, -1}, {2, -2}, {0, 1}} {
			c.set(fx+o[0], fy+o[1], inkLight)
		}
	}
}

// drawMurSunset draws the afterglow over the horizon: warm low down, rose above, violet higher,
// fading as the evening goes. Grain, not a dither pattern, so the faint glow doesn't read as
// a grid.
func drawMurSunset(c *dotCanvas, v murView, dusk float64) {
	if dusk <= 0.02 {
		return
	}
	height := v.ground * 0.2
	for y := int(v.ground - height); y < int(v.ground); y++ {
		h := (v.ground - float64(y)) / height // 0 at the horizon, 1 at the top of the glow
		mat := matDuskLow
		switch {
		case h > 0.6:
			mat = matDuskHigh
		case h > 0.25:
			mat = matDuskMid
		}
		dens := dusk * 0.11 * math.Pow(1-h, 1.6)
		c.use(mat)
		for x := 0; x < c.w; x++ {
			cloud := 0.6 + 0.8*noise2(float64(x)/34, float64(y)/5, 1711)
			if hash01(y*c.w+x, 1712) < dens*cloud {
				c.set(x, y, inkFar)
			}
		}
	}
}

// drawMurReeds draws the reed bed along the bottom: thin stems of different heights, bending
// a little, some with feathery heads.
func drawMurReeds(c *dotCanvas, v murView) {
	base := v.ground + 6
	for x := 0; x < c.w; x++ {
		if hash01(x, 1721) < 0.72 {
			continue
		}
		hgt := 4 + 10*noise1(float64(x)/7, 1723)*(0.5+0.5*hash01(x, 1722))
		bend := (hash01(x, 1724) - 0.5) * 0.5
		c.use(matReed)
		for d := 0.0; d < hgt; d++ {
			off := bend * d * d / hgt // curving over towards the tip
			c.set(roundInt(float64(x)+off), roundInt(base-d), inkFar)
		}
		if hash01(x, 1725) < 0.35 {
			c.use(matReedHead)
			tx, ty := roundInt(float64(x)+bend*hgt), roundInt(base-hgt)
			c.set(tx, ty, inkMid)
			c.set(tx, ty-1, inkMid)
			c.set(tx+1, ty, inkFar)
		}
	}
}

// starlingsReadout is the HUD: the flock's size and time to roost, the falcon, the roost.
func starlingsReadout(st ambientState, f *flock) string {
	if f == nil {
		f = &flock{}
	}
	f.ensure()
	u := f.phase()
	birds := snThousands(f.alive)
	switch {
	case f.falcon > 0:
		return "falcon!"
	case u < murGather:
		return "gathering · " + birds + " birds"
	case u < murRoost:
		left := (murRoost - u) * murEvening / float64(murSteps(st.vel)) * 0.12
		secs := int(left)
		return fmt.Sprintf("%s birds · roost in %d:%02d", birds, secs/60, secs%60)
	case u < murNight && f.alive > 0:
		return "going to roost · " + birds + " still up"
	case u < murNight:
		return "roosting · dusk"
	default:
		return "roosting · night"
	}
}
