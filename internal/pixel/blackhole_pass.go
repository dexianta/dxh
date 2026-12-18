package pixel

import "math"

// A visitor gets one time slot, with a different wait, flight time and
// approach on every pass. Sampling its path from the clock lets the web
// gallery, resizes and the terminal all replay the same encounter.
const (
	bhSlot = 116 // ~14 seconds between visitors on average
	bhTail = 9   // ticks for the last scraps to follow the head
)

const (
	bhComet = iota
	bhRock
	bhSatellite
)

type bhPass struct {
	kind                int
	start, duration     float64
	reach, angle, sweep float64
}

func (field bhView) visitor(st ambientState, now float64) (bhPass, bool) {
	slot := int(now / bhSlot)
	rand := func(salt uint32) float64 { return hash01(slot, st.mix(salt)) }
	p := bhPass{
		start:    float64(slot*bhSlot) + 6 + float64(26*rand(9140)),
		duration: 60 + float64(15*rand(9141)),
		sweep:    5.9 + float64(2.1*rand(9142)),
	}
	if slot == 0 {
		p.start *= 0.5 // first glimpse within a couple of seconds
	}
	if now < p.start || now >= p.start+p.duration+bhTail {
		return bhPass{}, false
	}
	switch r := rand(9143); {
	case r < 0.41:
		p.kind = bhComet
	case r < 0.8:
		p.kind = bhRock
	default:
		p.kind = bhSatellite
	}
	if rand(9144) < 0.5 {
		p.sweep = -p.sweep
	}

	// Start outside an edge of the open field, even when the hole has
	// wandered to the far side. Approach tall columns mostly from above/below.
	at := field.move(st, p.start)
	side := math.Copysign(1, rand(9145)-0.5)
	offset := float64(1.5*rand(9146)) - 0.75
	x, y := side, offset
	if rand(9147)*float64(field.w+field.h) < float64(field.h) {
		x, y = offset, side
	}
	dx := (field.cx - at.cx + float64(x*(float64(field.w)/2+10))) / bhStretch
	dy := field.cy - at.cy + float64(y*(float64(field.h)/2+10))
	p.angle = math.Atan2(dy, dx)
	p.reach = math.Hypot(dx, dy)
	return p, true
}

// A grazing approach curls into a tight spiral. The angular speed rises
// sharply as the radius falls. This is a stylised capture, independent of
// the photon trajectories used to image the disk.
func (p bhPass) point(v bhView, u float64) (x, y float64) {
	u2 := u * u
	theta := p.angle + float64(p.sweep*(float64(0.3*u2)+float64(0.7*u2*u2)))
	rim := bhBc * v.s
	turn := math.Min(p.reach-rim, 24*v.s)
	r := lerpF(rim, p.reach, (1-u)*(1-u)) + float64(turn*u*(1-u))
	return v.cx + float64(bhStretch*r*math.Cos(theta)), v.cy + float64(r*math.Sin(theta))
}

func (field bhView) drawPass(c *dotCanvas, v bhView, st ambientState, now float64) {
	p, ok := field.visitor(st, now)
	if !ok {
		return
	}
	age := now - p.start
	u := age / p.duration
	// The dark centre swallows each fragment at the rim. Keep Enter's
	// white hot spot distinct from the visitor's amber trail.
	dot := func(x, y float64, ink uint8, mat pixelMat) {
		ix, iy := int(math.Floor(x)), int(math.Floor(y))
		dx, dy := (float64(ix)+0.5-v.cx)/bhStretch, float64(iy)+0.5-v.cy
		if dx*dx+dy*dy < bhBc*bhBc*v.s*v.s {
			return
		}
		c.use(mat)
		c.set(ix, iy, ink)
	}
	size := clampF(0.57*field.s, 0.82, 1.42)
	// Comet dust streams behind the nucleus from the outset. Rocks and
	// satellites begin shedding fragments on the turn. Stagger the delay
	// across the trail so the last sparks stretch out and fall in one by one.
	for i := 55; i > 0; i-- {
		lag := float64(i) / 55
		t := (age - float64(bhTail*lag)) / p.duration
		if t < 0 || t >= 1 {
			continue
		}
		heat := smoothstep(0.53, 0.85, t)
		if p.kind != bhComet && heat < lag {
			continue
		}
		x, y := p.point(v, t)
		width := size * math.Sqrt(lag) * (1 - 0.8*heat)
		x += float64(width * 6 * (hash01(i, 9150) - 0.5))
		y += float64(width * 6 * (hash01(i, 9151) - 0.5))
		ink, mat := inkNear, matCometIon
		if lag > 0.5 {
			ink, mat = inkMid, matBHStar
		}
		if lag > 0.8 {
			ink, mat = inkFar, matBHStarDim
		}
		// Incandescent fragments make a thin, bright arc even over the disk.
		if heat > hash01(i, 9152) {
			ink, mat = inkLight, matCometComa
			if lag > 0.62 {
				ink, mat = inkNear, matBHGold
			}
		}
		dot(x, y, ink, mat)
	}
	if u >= 1 {
		return
	}
	x, y := p.point(v, u)
	heat := smoothstep(0.65, 1, u)
	size *= 1 - float64(0.94*heat)
	if size < 0.24 {
		dot(x, y, inkLight, matCometComa)
		return
	}
	// Sample the rotating silhouette in object coordinates. The two
	// solar panels tumble more slowly than the irregular, pitted rock.
	roll := float64(0.095 * age)
	if p.kind == bhSatellite {
		roll = float64(0.042*age) - 1.2
	}
	sn, cs := math.Sin(roll), math.Cos(roll)
	extent := int(math.Ceil(9 * size))
	for j := -extent; j <= extent; j++ {
		for i := -extent; i <= extent; i++ {
			a := (float64(float64(i)*cs) + float64(float64(j)*sn)) / size
			b := (float64(float64(j)*cs) - float64(float64(i)*sn)) / size
			lit := float64(i)*(v.cx-x)+float64(j)*(v.cy-y) > 0
			ink, mat := p.sample(a, b, lit)
			if ink == inkNone {
				continue
			}
			if heat > 0.08 && ink < inkLight {
				mat = matBHPale
			}
			if heat > 0.34 {
				ink, mat = inkLight, matCometComa
			}
			dot(x+float64(i), y+float64(j), ink, mat)
		}
	}
}

// sample returns a dot of the visitor before it heats up. The lit side
// of the rock faces the disk even as its craters rotate.
func (p bhPass) sample(a, b float64, lit bool) (uint8, pixelMat) {
	switch p.kind {
	case bhSatellite:
		r := math.Abs(a)
		switch {
		case r <= 1.6 && math.Abs(b) <= 2:
			return inkHero, matCometDust
		case r <= 0.55 && b < -2 && b >= -4.1:
			return inkLight, matBHPale
		case r > 3 && r < 8.6 && math.Abs(b) < 2.3:
			if math.Abs(b) > 1.3 || math.Abs(r-6) < 0.55 {
				return inkNear, matApBlue
			}
			return inkHero, matCometIon
		case r <= 3.4 && math.Abs(b) < 0.65:
			return inkHero, matBHStar
		}
	case bhRock:
		if a*a+float64(1.45*b*b) > 18 || a+b > 4.5 || a-0.6*b < -3.4 {
			break
		}
		if (a-1)*(a-1)+(b+1)*(b+1) < 1.9 || a+b < -3.2 {
			return inkNear, matBHStarDim
		}
		if lit {
			return inkHero, matCometDust
		}
		return inkHero, matBHStar
	case bhComet:
		if a*a+b*b <= 6.5 {
			return inkLight, matCometComa
		}
	}
	return inkNone, matNone
}
