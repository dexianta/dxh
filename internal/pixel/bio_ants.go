package pixel

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel ants: an ant colony foraging on dark soil, seen from above. Foragers stream out of a
// small crater nest, scouts fan out to search, and food that's found (a sugar cube, a pile of
// seeds, a crumb) is carried home a grain at a time along pheromone trails that strengthen,
// fade and re-form as food runs out and new food turns up. A fallen twig lies between the
// nest and one food source: round one end is the short way, round the other a way about 1.8
// times as long. The colony opens using both, and over the first few minutes its traffic
// settles on the short one. Typing stirs the colony: more foragers come out and walk faster.
// Enter drops a crumb near the nest; scouts find it and a new trail forms to it.
//
// What it gets right:
//   - Recruitment trails. A forager that has found food marks its way home, and nestmates
//     follow the trail out. The more traffic a trail has, the stronger it gets.
//   - Steering by scent. Ants steer by comparing the scent at their two antennae
//     (osmotropotaxis): each samples the trail ahead-left, ahead and ahead-right and turns
//     towards the stronger side.
//   - Choosing between trails. Leaving the nest, an ant picks a trail with the choice
//     function Deneubourg and colleagues fitted to Argentine ants (1990): weight (k + c)² for
//     scent c. Because the weight grows faster than the trail, a slightly stronger trail
//     draws more than its share, and the difference amplifies itself.
//   - Shortest path from simple rules (Goss, Aron, Deneubourg & Pasteels 1989, double-bridge
//     experiments with the Argentine ant). Ants that take the short way get back sooner, so
//     it is reinforced more often and its scent at the fork is fresher. No ant compares the
//     two lengths, yet traffic converges on the short way. The pheromone alone does it: with
//     the ants' sense of direction switched off for that food, it still converges, only more
//     slowly.
//   - Evaporation. Trails evaporate (and spread a little, but not through the twig or the
//     pebbles), so a trail nobody reinforces fades. That happens when food runs out, since
//     ants coming back from an empty source don't mark, and to the long way round the twig.
//   - Less marking on strong trails. Ants lay less pheromone on a path that is already well
//     marked (Beckers et al. 1992; Czaczkes and colleagues). Here deposits saturate, which
//     leaves room for a new trail to compete.
//   - Fidelity and memory. Ants U-turn at the food. Foragers return to the source they
//     found, and mostly by the route they used before. Homing ants keep track of
//     the nest's direction (path integration) and lean on it when the trail is faint.
//   - Exploration. A few scouts keep searching round the nest. Ants smell food at close
//     range. Searchers that find nothing give up and go home.
//   - Laden ants carry their load (a white grain of sugar, a pale seed) in their mandibles.
//
// Liberties taken:
//   - Two pheromones. A "home" trail laid by outgoing ants (teal) and a "food" trail laid by
//     laden ants (amber) are a standard modelling device. Real foragers mostly home by path
//     integration and landmarks, and Argentine ants lay one trail pheromone whichever way
//     they walk.
//   - Deposits fade with distance. Each ant's deposit fades with how far it has walked since
//     the nest or the food. This gives every trail a direction, and is a simulation device.
//   - The fork is at the nest. Ants choose between trails at the nest entrance rather than
//     at a fork out on the ground.
//   - Time is compressed. Trails fade within a minute or two, far faster than real trail
//     pheromones, so the colony re-routes readily. Goss et al. saw the opposite when the
//     short branch was added after a long one had become established: most colonies stayed
//     on the long branch.
//   - Staging. The colony opens with trails painted in, both ways round the twig equally
//     strong. New food never lands in the twig's sector, so other trails don't tangle with
//     the two ways round it. Scouts set off on evenly spread bearings (a golden-angle
//     sequence).
//   - Recruitment from the nest. A forager back from a new find brings a couple of resting
//     nestmates straight out with it. Some species do rouse nestmates inside the nest, but in
//     a mass-recruiting species the trail does most of that work.
//   - The crumb. Enter drops it a short walk from the nest and off the existing trails. Its
//     scent carries unusually far at first, and its thump sends a burst of scouts out, so a
//     new trail forms within a minute.
//   - Numbers. Food amounts and the number of ants out at once are tuned for the picture.
//
// The colony has memory: Motion steps it each tick. Arithmetic rounds the same everywhere
// (the pheromone grids are integers; float products are wrapped in explicit conversions so
// no multiply-add gets fused), so the browser build's frames match native byte for byte.

const (
	antsToast    = "✦ ants · typing brings out more foragers · Enter drops a crumb"
	antsAnimated = true // the ants walk every tick

	antN          = 360    // the colony's foragers
	antG          = 128    // pheromone grid cells per side (the world is [-1, 1]²)
	antOne        = 65536  // pheromone level 1.0 in grid units
	antCap        = 90000  // pheromone saturation (~1.4): ants lay less on a strong trail
	antSpeed      = 0.0060 // world units per step at rest (under a dot)
	antSense      = 0.042  // how far ahead the antennae reach…
	antSenseAng   = 0.55   // …and how far apart they point (radians)
	antTurn       = 0.20   // the sharpest turn in a step (radians)
	antMarkKeep   = 0.9955 // an ant's deposit fades by this much each step since nest or food
	antGiveUp     = 600    // steps a searching ant keeps looking before it heads home
	antNestR      = 0.032  // an ant this close to the nest is home
	antWorld      = 0.80   // ants keep within ±this
	antFoods      = 6      // food sources at once: three slots that respawn, the rest Enter's
	antWarm       = 90     // steps a fresh colony is run on from its painted start
	antExits      = 32     // directions a recruit leaving the nest smells for trails…
	antExitR      = 0.075  // …this far out
	antChoiceK    = 0.12   // the choice function's k: how strong a trail must be to count
	antScoutShare = 7      // one forager in this many out is a scout…
	antMinScouts  = 12     // …and at least this many
	antScoutSteps = 260    // a scout ignores trails for about this many steps
	antFidelity   = 0.85   // the chance a forager goes back to the food it found before…
	antRouteCone  = 0.4    // …choosing among the trails within this angle (radians) of its route
	antFresh      = 400    // steps a new food's scent takes to settle to its usual reach
	antNewFind    = 50     // loads home from a food while it still counts as a new find
	antIdleOut    = 110    // foragers out at rest…
	antBusyOut    = 320    // …and typing flat out

	antIn    = 0 // resting in the nest
	antOut   = 1 // searching, or following a food trail out
	antCarry = 2 // carrying food home
	antHome  = 3 // giving up, going home empty

	foodSugar = 0
	foodSeeds = 1
	foodCrumb = 2

	// The layout, in world units (y down): the nest and the food behind the twig.
	antNestX, antNestY     = -0.15, 0.12
	antBridgeX, antBridgeY = 0.30, -0.48
	antSugarX, antSugarY   = -0.48, 0.45
	antSpot                = 0.52 // new food lands within ±this (every view shows it)
)

type ant struct {
	x, y, th float64
	mark     float64 // deposit strength, fading since the nest or the food
	age      int     // steps since leaving the nest or the food
	rest     int     // steps left resting in the nest
	scout    int     // steps left scouting (ignoring food trails)
	site     int8    // the food it last took from, plus one (0: none)…
	siteBorn int     // …and when that food appeared (a slot is reused by later food)
	route    float64 // the heading it leaves the nest on to get there (its route memory)
	left     float64 // the heading it left the nest on this trip
	scouted  bool    // this trip began as a scout's
	state    uint8
	load     uint8 // the kind of food carried
}

type antFood struct {
	x, y   float64
	kind   uint8
	amount int
	max    int
	born   int // step it appeared
	active bool
	slot   int8 // 0 behind the twig, 1 and 2 anywhere, -1 dropped with Enter
	home   int  // loads of it carried home so far
}

type antSeg struct{ x0, y0, x1, y1, r float64 }
type antDisc struct{ x, y, r float64 }

// antsBio is the colony: every forager, the two pheromone grids, the food, and the clocks.
type antsBio struct {
	started   bool
	seed      uint32     // the showing the colony was set up for
	lay       *antLayout // where the nest, the twig and the food behind it lie
	step      int
	ants      [antN]ant
	home      []int32 // pheromone laid by outgoing ants
	food      []int32 // pheromone laid by laden ants
	tmp       []int32
	blocked   []bool
	foods     [antFoods]antFood
	respawn   [3]int // step each slot's next food appears (0: none pending)
	spawns    int
	drops     int
	delivered int
	out       int
	arousal   float64
	scoutN    int     // scouts sent out so far
	burst     int     // scouts still to rush out after a crumb lands
	scouting  int     // scouts out now
	short     float64 // smoothed share of the twig's traffic taking the short way
	bridge    float64 // smoothed number of ants on the twig's two ways
}

// antLayout is where things lie: the nest, the food behind the twig and the sugar, the twig
// (a gently bowed stick, as a chain of segments) and the pebbles. The twig crosses the line
// from the nest to the food behind it, near one end: round that end is the short way. The
// classic layout (seed 0) is the one the constants give; a varied showing moves the nest a
// little and lays the twig across the way at its own spot and angle, near one end as ever.
type antLayout struct {
	nestX, nestY       float64
	bridgeX, bridgeY   float64
	sugarX, sugarY     float64
	sugarVia           [2]float64 // where the opening route to the sugar bends
	mx, my, ux, uy     float64    // where the twig crosses the way, and the unit along it…
	nx, ny             float64    // …and across it, pointing to the nest's side
	sectorLo, sectorHi float64    // the twig's sector, as bearings from the nest
	twig               []antSeg
	pebbles            []antDisc
}

const antTwigSegs = 8

// antClassic is the classic layout.
var antClassic = antLayoutFor(0)

func antLayoutFor(seed uint32) *antLayout {
	l := &antLayout{nestX: antNestX, nestY: antNestY, bridgeX: antBridgeX, bridgeY: antBridgeY,
		sugarX: antSugarX, sugarY: antSugarY, sugarVia: [2]float64{-0.36, 0.22}, sectorLo: -1.75, sectorHi: 0.45}
	if seed != 0 {
		dx, dy := float64(0.05*varyJitter(seed, 1601, 0)), float64(0.05*varyJitter(seed, 1601, 1))
		l.nestX, l.nestY = antNestX+dx, antNestY+dy
		l.sugarVia = [2]float64{-0.36 + dx, 0.22 + dy}
		turn := math.Atan2(antBridgeY-l.nestY, antBridgeX-l.nestX) - math.Atan2(antBridgeY-antNestY, antBridgeX-antNestX)
		l.sectorLo, l.sectorHi = l.sectorLo+turn, l.sectorHi+turn
	}
	// The midpoint of nest→bridge food, the unit along the twig (u), and the unit across it
	// pointing to the nest's side (n).
	dx, dy := l.bridgeX-l.nestX, l.bridgeY-l.nestY
	d := math.Sqrt(float64(dx*dx) + float64(dy*dy))
	l.mx, l.my = (l.nestX+l.bridgeX)/2, (l.nestY+l.bridgeY)/2
	l.ux, l.uy = -dy/d, dx/d
	l.nx, l.ny = -dx/d, -dy/d
	if slide := varyJitter(seed, 1602, 0); slide != 0 { // where along the way it lies…
		f := 0.5 + float64(0.07*slide)
		l.mx, l.my = l.nestX+float64(dx*f), l.nestY+float64(dy*f)
	}
	if turn := float64(0.25 * varyJitter(seed, 1602, 1)); turn != 0 { // …and at what angle
		c, s := math.Cos(turn), math.Sin(turn)
		l.ux, l.uy = float64(l.ux*c)-float64(l.uy*s), float64(l.ux*s)+float64(l.uy*c)
		l.nx, l.ny = float64(l.nx*c)-float64(l.ny*s), float64(l.nx*s)+float64(l.ny*c)
	}
	mx, my, ux, uy, nx, ny := l.mx, l.my, l.ux, l.uy, l.nx, l.ny
	e1x, e1y := mx-float64(0.11*ux), my-float64(0.11*uy)
	e2x, e2y := mx+float64(0.58*ux), my+float64(0.58*uy)
	px, py := e1x, e1y
	for k := 1; k <= antTwigSegs; k++ {
		t := float64(k) / antTwigSegs
		bow := float64(0.05 * float64(4*float64(t*(1-t)))) // bowing away from the nest
		x := e1x + float64((e2x-e1x)*t) - float64(bow*nx)
		y := e1y + float64((e2y-e1y)*t) - float64(bow*ny)
		r := 0.013 - float64(0.004*t) // thicker at the butt
		l.twig = append(l.twig, antSeg{px, py, x, y, r})
		px, py = x, y
	}
	// A short side shoot off the twig, on the far side from the nest.
	bx, by := l.twig[5].x0, l.twig[5].y0
	l.twig = append(l.twig, antSeg{bx, by, bx + float64(0.07*ux) - float64(0.06*nx), by + float64(0.07*uy) - float64(0.06*ny), 0.006})
	l.pebbles = []antDisc{{0.30, 0.44, 0.036}, {-0.46, -0.30, 0.022}, {0.56, -0.24, 0.015}, {-0.02, 0.50, 0.012}}
	return l
}

// twigEnds: the twig's near end (round which is the short way) and its far end.
func (l *antLayout) twigEnds() (nx, ny, fx, fy float64) {
	return l.twig[0].x0, l.twig[0].y0, l.twig[antTwigSegs-1].x1, l.twig[antTwigSegs-1].y1
}

func antSegDist2(s antSeg, x, y float64) float64 {
	dx, dy := s.x1-s.x0, s.y1-s.y0
	l2 := float64(dx*dx) + float64(dy*dy)
	t := clampF((float64((x-s.x0)*dx)+float64((y-s.y0)*dy))/l2, 0, 1)
	ex, ey := x-s.x0-float64(t*dx), y-s.y0-float64(t*dy)
	return float64(ex*ex) + float64(ey*ey)
}

// blocked reports whether (x, y) is within margin of the twig or a pebble.
func (l *antLayout) blocked(x, y, margin float64) bool {
	for _, s := range l.twig {
		r := s.r + margin
		if antSegDist2(s, x, y) < float64(r*r) {
			return true
		}
	}
	for _, p := range l.pebbles {
		dx, dy, r := x-p.x, y-p.y, p.r+margin
		if float64(dx*dx)+float64(dy*dy) < float64(r*r) {
			return true
		}
	}
	return false
}

// antNoise is smooth 1-D value noise in [0, 1), written so it rounds the same everywhere.
func antNoise(x float64, salt uint32) float64 {
	i := math.Floor(x)
	f := x - i
	a, b := hash01(int(i), salt), hash01(int(i)+1, salt)
	t := float64(f*f) * (3 - 2*f)
	return a + float64((b-a)*t)
}

// antAngle wraps an angle into (-π, π].
func antAngle(a float64) float64 {
	for a > math.Pi {
		a -= 2 * math.Pi
	}
	for a <= -math.Pi {
		a += 2 * math.Pi
	}
	return a
}

func antCell(x, y float64) int {
	ix := int(math.Floor(float64((x + 1) * (antG / 2))))
	iy := int(math.Floor(float64((y + 1) * (antG / 2))))
	if ix < 0 || iy < 0 || ix >= antG || iy >= antG {
		return -1
	}
	return iy*antG + ix
}

// antSample reads a pheromone grid at a world point (bilinear; 1.0 = antOne).
func antSample(g []int32, x, y float64) float64 {
	gx := float64((x+1)*(antG/2)) - 0.5
	gy := float64((y+1)*(antG/2)) - 0.5
	ix, iy := int(math.Floor(gx)), int(math.Floor(gy))
	fx, fy := gx-float64(ix), gy-float64(iy)
	at := func(i, j int) float64 {
		if i < 0 || j < 0 || i >= antG || j >= antG {
			return 0
		}
		return float64(g[j*antG+i])
	}
	top := float64(at(ix, iy)*(1-fx)) + float64(at(ix+1, iy)*fx)
	bot := float64(at(ix, iy+1)*(1-fx)) + float64(at(ix+1, iy+1)*fx)
	return (float64(top*(1-fy)) + float64(bot*fy)) / antOne
}

// antDeposit adds pheromone at a world point, saturating towards antCap.
func antDeposit(g []int32, x, y, amount float64) {
	i := antCell(x, y)
	if i < 0 {
		return
	}
	add := int64(float64(amount * antOne))
	v := int64(g[i])
	v += add * (antCap - v) / antCap
	g[i] = int32(v)
}

// antPaint raises a grid cell to at least level (used to paint the opening trails).
func antPaint(g []int32, x, y, level float64) {
	i := antCell(x, y)
	if i < 0 {
		return
	}
	v := int32(math.Min(float64(level*antOne), antCap))
	if v > g[i] {
		g[i] = v
	}
}

// antPow is keep^n by repeated squaring (the same everywhere).
func antPow(keep float64, n int) float64 {
	r := 1.0
	for b := keep; n > 0; n >>= 1 {
		if n&1 == 1 {
			r *= b
		}
		b *= b
	}
	return r
}

// antResample walks a polyline in steps of d: x, y and the unit direction at each point.
func antResample(pts [][2]float64, d float64) [][4]float64 {
	var out [][4]float64
	start := 0.0
	for i := 0; i+1 < len(pts); i++ {
		x0, y0, x1, y1 := pts[i][0], pts[i][1], pts[i+1][0], pts[i+1][1]
		dx, dy := x1-x0, y1-y0
		l := math.Sqrt(float64(dx*dx) + float64(dy*dy))
		ux, uy := dx/l, dy/l
		t := start
		for ; t < l; t += d {
			out = append(out, [4]float64{x0 + float64(ux*t), y0 + float64(uy*t), ux, uy})
		}
		start = t - l
	}
	last := pts[len(pts)-1]
	if n := len(out); n > 0 {
		out = append(out, [4]float64{last[0], last[1], out[n-1][2], out[n-1][3]})
	}
	return out
}

// ensure sets the colony up the first time it is drawn, read or stepped: a painted start
// (trails to the sugar and both ways round the twig, ants mid-journey on them), then a few
// seconds of real steps so it is already alive. The same every time, whatever the clock, for
// a showing; each showing (seed) lays the twig and the nest out its own way.
func (s *antsBio) ensure(st ambientState) {
	if s.started && s.seed == st.seed {
		return
	}
	*s = antsBio{started: true, seed: st.seed, lay: antClassic}
	if st.seed != 0 {
		s.lay = antLayoutFor(st.seed)
	}
	s.home = make([]int32, antG*antG)
	s.food = make([]int32, antG*antG)
	s.tmp = make([]int32, antG*antG)
	s.blocked = make([]bool, antG*antG)
	for j := 0; j < antG; j++ {
		for i := 0; i < antG; i++ {
			x := float64(i)*(2.0/antG) - 1 + 1.0/antG
			y := float64(j)*(2.0/antG) - 1 + 1.0/antG
			s.blocked[j*antG+i] = s.lay.blocked(x, y, 0)
		}
	}
	s.short = 0.5
	// The food: seeds behind the twig, the sugar cube part eaten; the third source turns up
	// a little later.
	s.foods[0] = antFood{x: s.lay.bridgeX, y: s.lay.bridgeY, kind: foodSeeds, amount: 420, max: 420, active: true, slot: 0, born: -1000, home: antNewFind}
	s.foods[1] = antFood{x: s.lay.sugarX, y: s.lay.sugarY, kind: foodSugar, amount: 560, max: 800, active: true, slot: 1, born: -1000, home: antNewFind}
	s.respawn[2] = 520

	// The routes: to the sugar (gently bending), and both ways round the twig.
	ux, uy, nx, ny := s.lay.ux, s.lay.uy, s.lay.nx, s.lay.ny
	n1x, n1y, f1x, f1y := s.lay.twigEnds()
	short := [][2]float64{{s.lay.nestX, s.lay.nestY}, {n1x - float64(0.05*ux), n1y - float64(0.05*uy)}, {s.lay.bridgeX, s.lay.bridgeY}}
	long := [][2]float64{{s.lay.nestX, s.lay.nestY},
		{f1x + float64(0.05*ux) + float64(0.04*nx), f1y + float64(0.05*uy) + float64(0.04*ny)},
		{f1x + float64(0.07*ux) - float64(0.03*nx), f1y + float64(0.07*uy) - float64(0.03*ny)},
		{s.lay.bridgeX, s.lay.bridgeY}}
	sugar := [][2]float64{{s.lay.nestX, s.lay.nestY}, s.lay.sugarVia, {s.lay.sugarX, s.lay.sugarY}}
	routes := []struct {
		pts   [][2]float64
		ants  int
		level float64
		kind  uint8
		site  int8
	}{{sugar, 44, 1.3, foodSugar, 2}, {short, 16, 0.7, foodSeeds, 1}, {long, 20, 0.7, foodSeeds, 1}}
	k := 0
	for ri, r := range routes {
		pts := antResample(r.pts, antSpeed)
		n := len(pts)
		// Food trail: strongest at the food, fading with the steps walked from it; the home
		// trail the other way.
		for j := 0; j < n; j++ {
			wob := 0.7 + float64(0.6*antNoise(float64(float64(j)*0.04)+float64(ri*9), 1301))
			lf := float64(float64(r.level*antPow(antMarkKeep, n-1-j)) * wob)
			lh := float64(float64(0.8*antPow(antMarkKeep, j)) * wob)
			for d := -1.0; d <= 1; d++ { // the trail and its shoulders, a cell either side
				w := 1 - float64(0.55*math.Abs(d))
				ox, oy := float64(float64(d/antG*2)*pts[j][3]), float64(float64(-d/antG*2)*pts[j][2])
				antPaint(s.food, pts[j][0]+ox, pts[j][1]+oy, float64(lf*w))
				antPaint(s.home, pts[j][0]+ox, pts[j][1]+oy, float64(lh*w))
			}
		}
		// Ants mid-journey: alternately carrying home and heading out.
		for a := 0; a < r.ants; a++ {
			j := int(float64(n-1) * (float64(a) + hash01(a+ri*100, 1311)) / float64(r.ants))
			p := pts[j]
			an := &s.ants[k]
			an.x = p[0] + float64((hash01(k, 1312)-0.5)*0.012)
			an.y = p[1] + float64((hash01(k, 1313)-0.5)*0.012)
			th := math.Atan2(p[3], p[2])
			if a%2 == 0 {
				an.state, an.load = antCarry, r.kind
				an.th = antAngle(th + math.Pi)
				an.age = n - 1 - j
			} else {
				an.state = antOut
				an.th = th
				an.age = j
			}
			an.mark = antPow(antMarkKeep, an.age)
			an.site, an.route = r.site, math.Atan2(pts[0][3], pts[0][2])
			an.siteBorn = s.foods[r.site-1].born
			an.left = an.route
			if s.lay.blocked(an.x, an.y, 0.004) {
				an.x, an.y = p[0], p[1]
			}
			k++
		}
	}
	// Scouts fanning out round the nest, and the faint trails they have laid.
	for ; k < 108; k++ {
		an := &s.ants[k]
		th := float64(2*math.Pi) * hash01(k, 1321)
		d := 0.05 + float64(0.32*hash01(k, 1322))
		steps := int(d / 0.008)
		px, py := s.lay.nestX, s.lay.nestY
		for j := 1; j <= steps; j++ {
			t := float64(j) / float64(steps)
			curl := float64(0.9 * (antNoise(float64(t*2.5)+float64(k), 1324) - 0.5))
			qx := s.lay.nestX + float64(float64(d*t)*math.Cos(th+curl))
			qy := s.lay.nestY + float64(float64(d*t)*math.Sin(th+curl))
			if s.lay.blocked(qx, qy, 0.004) || math.Abs(qx) > antWorld || math.Abs(qy) > antWorld {
				break
			}
			antPaint(s.home, qx, qy, float64(0.35*antPow(antMarkKeep, int(float64(d*t)/antSpeed))))
			if j == steps {
				an.th = antAngle(math.Atan2(qy-py, qx-px))
			}
			px, py = qx, qy
		}
		an.x, an.y = px, py
		an.state = antOut
		an.age = int(d / antSpeed)
		an.mark = antPow(antMarkKeep, an.age)
	}
	s.out = k
	for ; k < antN; k++ {
		s.ants[k] = ant{x: s.lay.nestX, y: s.lay.nestY, state: antIn, rest: int(hash01(k, 1331) * 200)}
	}
	for i := 0; i < antWarm; i++ {
		s.stepSim(0)
	}
	s.delivered = 0
}

// advance steps the colony one tick on.
func (s *antsBio) advance(st ambientState, tick int) {
	s.ensure(st)
	s.stepSim(st.energy())
}

// send drops a crumb somewhere open, near enough to be found.
func (s *antsBio) send(st ambientState, tick int) {
	s.ensure(st)
	s.drops++
	// Where it falls: Enter's own spot, and another in another showing.
	seed := int(wrapModF(st.eventPos*7.31, 1<<20)) + s.drops*977 + st.pick(1414, s.drops, 1<<20)
	// Somewhere open, a short walk from the nest and off the existing trails, so you can
	// watch a new trail form to it.
	var x, y float64
	ok := false
	for try := 0; try < 48 && !ok; try++ {
		a := float64(2*math.Pi) * hash01(seed*53+try, 1411)
		d := 0.28 + float64(0.2*hash01(seed*53+try, 1412))
		x, y = s.lay.nestX+float64(d*math.Cos(a)), s.lay.nestY+float64(d*math.Sin(a))
		ok = math.Abs(x) <= antSpot && math.Abs(y) <= antSpot && s.spotOK(x, y, 0.26, 0.15, false) && s.offTrail(x, y)
	}
	if !ok {
		if x, y, ok = s.findSpot(seed, 0.26, 0.12); !ok {
			return
		}
	}
	slot := -1
	for i := 3; i < antFoods; i++ {
		if !s.foods[i].active {
			slot = i
			break
		}
	}
	if slot < 0 { // all taken: the most eaten dropped crumb is replaced
		slot = 3
		for i := 4; i < antFoods; i++ {
			if s.foods[i].amount < s.foods[slot].amount {
				slot = i
			}
		}
	}
	s.foods[slot] = antFood{x: x, y: y, kind: foodCrumb, amount: 360, max: 360, born: s.step, active: true, slot: -1}
	// The thump stirs the colony: a few more scouts come out.
	s.arousal = math.Max(s.arousal, 0.5)
	s.burst = 12
}

// findSpot picks an open place for food: inside the part of the world every view shows,
// clear of the twig, the pebbles and other food, and at least minNest from the nest.
func (s *antsBio) findSpot(seed int, minNest, minFood float64) (float64, float64, bool) {
	for try := 0; try < 24; try++ {
		x := -antSpot + float64(2*antSpot*hash01(seed*31+try, 1401))
		y := -antSpot + float64(2*antSpot*hash01(seed*31+try, 1402))
		if s.spotOK(x, y, minNest, minFood, false) {
			return x, y, true
		}
	}
	return 0, 0, false
}

func (s *antsBio) spotOK(x, y, minNest, minFood float64, behindTwig bool) bool {
	dx, dy := x-s.lay.nestX, y-s.lay.nestY
	if float64(dx*dx)+float64(dy*dy) < float64(minNest*minNest) || s.lay.blocked(x, y, 0.06) {
		return false
	}
	// Not in the twig's sector, where a trail would tangle with the two ways round it.
	if a := math.Atan2(dy, dx); !behindTwig && a > s.lay.sectorLo && a < s.lay.sectorHi {
		return false
	}
	for _, f := range s.foods {
		ex, ey := x-f.x, y-f.y
		if f.active && float64(ex*ex)+float64(ey*ey) < float64(minFood*minFood) {
			return false
		}
	}
	return true
}

// offTrail reports whether there's no food trail at or close round (x, y).
func (s *antsBio) offTrail(x, y float64) bool {
	for k := 0; k < 9; k++ {
		dx, dy := float64(float64(k%3-1)*0.06), float64(float64(k/3-1)*0.06)
		if antSample(s.food, x+dx, y+dy) > 0.08 {
			return false
		}
	}
	return true
}

// antFoodRadius is how close an ant must come to take from a source.
func antFoodRadius(f *antFood) float64 {
	switch f.kind {
	case foodSugar:
		return 0.034
	case foodSeeds:
		return 0.036
	}
	return 0.03
}

func (s *antsBio) target() int { return antIdleOut + int(float64((antBusyOut-antIdleOut)*s.arousal)) }

// stepSim moves the colony one step; e (0..1) is how much typing has stirred it.
func (s *antsBio) stepSim(e float64) {
	s.step++
	// Arousal follows typing: quickly up, slowly back down.
	if e > s.arousal {
		s.arousal += float64((e - s.arousal) * 0.06)
	} else {
		s.arousal += float64((e - s.arousal) * 0.006)
	}
	speed := antSpeed * (1 + float64(0.75*s.arousal))
	target := s.target()

	s.respawnFood()

	s.scouting = 0
	for i := range s.ants {
		if a := &s.ants[i]; a.state == antOut && a.scout > 0 {
			s.scouting++
		}
	}
	// Foragers leave the nest while fewer are out than the colony's mood calls for.
	release := 1 + int(3*s.arousal)
	if s.step%2 == 0 || s.arousal > 0.3 {
		start := (s.step * 97) % antN // take turns
		for k := 0; k < antN && release > 0 && s.out < target; k++ {
			i := (start + k) % antN
			a := &s.ants[i]
			if a.state != antIn || a.rest > 0 {
				continue
			}
			s.depart(i)
			s.out++
			release--
		}
	}
	// A crumb has just landed: the thump sends scouts rushing out, a couple a step.
	for k := 0; k < antN && s.burst > 0; k++ {
		i := (s.step*31 + k*13) % antN
		if a := &s.ants[i]; a.state == antIn {
			s.depart(i)
			th := s.scoutBearing(i + s.step)
			a.th, a.left, a.scout, a.scouted = th, th, antScoutSteps/2, true
			a.x, a.y = s.lay.nestX+float64(0.02*math.Cos(th)), s.lay.nestY+float64(0.02*math.Sin(th))
			s.out++
			if s.burst--; s.burst%2 == 0 {
				break
			}
		}
	}

	var shortN, longN float64
	n1x, n1y, f1x, f1y := s.lay.twigEnds()
	for i := range s.ants {
		a := &s.ants[i]
		if a.state == antIn {
			if a.rest > 0 {
				a.rest--
			}
			continue
		}
		s.walk(i, a, speed)
		if a.state == antIn {
			continue
		}
		// The traffic to the food behind the twig, near each end of it.
		if a.site != 1 || a.state == antHome {
			continue
		}
		if dx, dy := a.x-n1x, a.y-n1y; float64(dx*dx)+float64(dy*dy) < 0.12*0.12 {
			shortN++
		} else if dx, dy := a.x-f1x, a.y-f1y; float64(dx*dx)+float64(dy*dy) < 0.14*0.14 {
			longN++
		}
	}
	if s.foods[0].active && shortN+longN > 0 {
		s.short += float64((shortN/(shortN+longN) - s.short) * 0.01)
	}
	s.bridge += float64((shortN + longN - s.bridge) * 0.02)

	s.evaporate(s.home, 92, s.step%2 == 0)
	s.evaporate(s.food, 120, s.step%2 == 1)
}

// walk moves one forager a step: sense, steer, move round obstacles, mark, arrive.
func (s *antsBio) walk(i int, a *ant, speed float64) {
	a.age++
	a.mark = float64(a.mark * antMarkKeep)
	field := s.food
	if a.state != antOut {
		field = s.home
	}
	// The antennae: ahead-left, ahead, ahead-right.
	sense := func(off float64) float64 {
		t := a.th + off
		return antSample(field, a.x+float64(antSense*math.Cos(t)), a.y+float64(antSense*math.Sin(t)))
	}
	var cl, cc, cr float64
	if a.scout > 0 && a.state == antOut {
		a.scout--
	} else {
		cl, cc, cr = sense(-antSenseAng), sense(0), sense(antSenseAng)
	}
	trail := math.Max(cc, math.Max(cl, cr)) > 0.03
	steer := 0.0
	if trail {
		const k = 0.08
		wl, wc, wr := float64((k+cl)*(k+cl)), float64((k+cc)*(k+cc)), float64((k+cr)*(k+cr))
		steer = float64(0.6*(wr-wl)) / (wl + wc + wr)
	}
	// Wandering: smooth in time, freer off the trail.
	amp := 0.065
	if trail {
		amp = 0.022
	}
	steer += float64(amp * (2*antNoise(float64(float64(s.step)*0.03)+float64(float64(i)*17.37), 1511) - 1))

	turnTo := func(tx, ty, gain float64) {
		d := antAngle(math.Atan2(ty-a.y, tx-a.x) - a.th)
		steer += float64(clampF(d, -1, 1) * gain)
	}
	switch a.state {
	case antOut:
		// Food smells at close range (a fresh crumb further).
		for fi := range s.foods {
			f := &s.foods[fi]
			if !f.active {
				continue
			}
			// Fresh food smells strongest: a dropped crumb's scent carries a long way at first.
			smell := 0.12
			if age := s.step - f.born; age < antFresh {
				smell += float64(0.15 * float64(antFresh-age) / antFresh)
			}
			dx, dy := f.x-a.x, f.y-a.y
			if float64(dx*dx)+float64(dy*dy) < float64(smell*smell) {
				turnTo(f.x, f.y, 0.35)
				break
			}
		}
		// A forager going back to a food it knows remembers which way it lies (vector memory):
		// with no trail it walks that way, and it won't follow a trail far off it. On a trail
		// heading roughly the right way, the scent alone steers it.
		if f := &s.foods[max(0, int(a.site)-1)]; a.site > 0 && a.scout == 0 && f.active && f.born == a.siteBorn {
			d := math.Abs(antAngle(math.Atan2(f.y-a.y, f.x-a.x) - a.th))
			switch {
			case d > 1.3:
				turnTo(f.x, f.y, 0.2)
			case !trail:
				turnTo(f.x, f.y, 0.1)
			}
		}
		if a.age > antGiveUp {
			a.state, a.age = antHome, 0
		}
	default:
		// Path integration: the ant always knows which way the nest is. It leans on that
		// lightly while it has a trail to follow, harder when the trail is faint, and turns
		// round if it finds itself heading away from home; near the nest it heads straight in.
		dx, dy := s.lay.nestX-a.x, s.lay.nestY-a.y
		gain := 0.03
		switch {
		case float64(dx*dx)+float64(dy*dy) < 0.11*0.11:
			gain = 0.35
		case math.Abs(antAngle(math.Atan2(dy, dx)-a.th)) > 1.25:
			gain = 0.2
		case !trail:
			gain = 0.12
		}
		turnTo(s.lay.nestX, s.lay.nestY, gain)
	}
	// The edge of the world turns ants back.
	if math.Abs(a.x) > antWorld-0.06 || math.Abs(a.y) > antWorld-0.06 {
		turnTo(0, 0, 0.3)
	}
	a.th = antAngle(a.th + clampF(steer, -antTurn, antTurn))

	nx, ny := a.x+float64(speed*math.Cos(a.th)), a.y+float64(speed*math.Sin(a.th))
	if s.lay.blocked(nx, ny, 0.004) || math.Abs(nx) > antWorld || math.Abs(ny) > antWorld {
		// Feel along the obstacle: the smallest turn that clears it, on the side it was
		// already turning to first.
		side := 1.0
		if steer < 0 || (steer == 0 && i%2 == 1) {
			side = -1
		}
		moved := false
		for k := 1; k <= 10 && !moved; k++ {
			for _, sg := range [2]float64{side, -side} {
				t := antAngle(a.th + float64(sg*float64(0.3*float64(k))))
				tx, ty := a.x+float64(speed*math.Cos(t)), a.y+float64(speed*math.Sin(t))
				if !s.lay.blocked(tx, ty, 0.004) && math.Abs(tx) <= antWorld && math.Abs(ty) <= antWorld {
					a.th, nx, ny, moved = t, tx, ty, true
					break
				}
			}
		}
		if !moved {
			a.th = antAngle(a.th + math.Pi)
			nx, ny = a.x, a.y
		}
	}
	a.x, a.y = nx, ny

	switch a.state {
	case antOut:
		antDeposit(s.home, a.x, a.y, float64(0.05*a.mark))
		for fi := range s.foods {
			f := &s.foods[fi]
			r := antFoodRadius(f)
			dx, dy := f.x-a.x, f.y-a.y
			if f.active && f.amount > 0 && float64(dx*dx)+float64(dy*dy) < float64(r*r) {
				f.amount--
				if f.amount == 0 {
					s.exhausted(f)
				}
				a.state, a.load, a.mark, a.age, a.site, a.siteBorn = antCarry, f.kind, 1, 0, int8(fi+1), f.born
				a.route = a.left
				if a.scouted { // a scout learns the straight way
					a.route = math.Atan2(f.y-s.lay.nestY, f.x-s.lay.nestX)
				}
				a.th = antAngle(a.th + math.Pi)
				break
			}
		}
	case antCarry:
		antDeposit(s.food, a.x, a.y, float64(0.09*a.mark))
	}
	if a.state == antOut && a.age > 80 {
		// Back at the nest without food: choose a trail out afresh.
		if dx, dy := a.x-s.lay.nestX, a.y-s.lay.nestY; float64(dx*dx)+float64(dy*dy) < antNestR*antNestR {
			s.depart(i)
		}
	}
	if a.state != antOut {
		dx, dy := a.x-s.lay.nestX, a.y-s.lay.nestY
		if float64(dx*dx)+float64(dy*dy) < antNestR*antNestR {
			excited := false // back from a new find: no rest yet
			if a.state == antCarry {
				s.delivered++
				if a.site > 0 {
					if f := &s.foods[a.site-1]; f.active && f.born == a.siteBorn {
						f.home++
						if f.home <= antNewFind {
							s.recruit(i, int(a.site))
							excited = true
						}
					}
				}
			}
			if (s.out > s.target() && !excited) || a.state == antHome {
				// Into the nest to rest.
				a.state, a.rest = antIn, 30+int(hash01(i*17+s.step, 1521)*160)
				a.x, a.y = s.lay.nestX, s.lay.nestY
				s.out--
				return
			}
			// Back out again.
			s.depart(i)
		}
	}
}

// depart sends ant i out of the nest's entrance on the heading it chooses.
func (s *antsBio) depart(i int) {
	a := &s.ants[i]
	th, scout := s.exitHeading(i)
	*a = ant{x: s.lay.nestX + float64(0.02*math.Cos(th)), y: s.lay.nestY + float64(0.02*math.Sin(th)), th: th,
		mark: 1, state: antOut, scout: scout, site: a.site, siteBorn: a.siteBorn, route: a.route, left: th, scouted: scout > 0}
}

// exitHeading is the way an ant leaves the nest. The nest is where the trails fork: an ant
// smells the food trails round the entrance and picks one with Deneubourg's choice function,
// weight (k + c)² for scent c, so a stronger trail draws more than its share. A forager that
// has found food remembers the way it went (site and route fidelity) and mostly goes that way
// again, choosing by scent only among trails close to its route, or walking it if there's no
// trail. The colony also keeps a few scouts out, exploring.
func (s *antsBio) exitHeading(i int) (float64, int) {
	a := &s.ants[i]
	n := i*7 + s.step*131
	scout := antScoutSteps/2 + int(hash01(n, 1565)*antScoutSteps)
	site := -1.0e9 // the remembered food's direction (none)
	if a.site > 0 {
		if f := &s.foods[a.site-1]; !f.active || f.born != a.siteBorn {
			a.site = 0 // gone: forget it
		} else if hash01(n, 1566) < antFidelity {
			site = a.route
		}
	}
	if s.scouting < max(antMinScouts, s.target()/antScoutShare) && (site < -10 || hash01(n, 1561) < 0.3) {
		return s.scoutBearing(n), scout
	}
	var w [antExits]float64
	total, floor := 0.0, 0.0
	for k := 0; k < antExits; k++ {
		th := float64(2*math.Pi*float64(k)) / antExits
		if site > -10 && math.Abs(antAngle(th-site)) > antRouteCone {
			continue
		}
		c := antSample(s.food, s.lay.nestX+float64(antExitR*math.Cos(th)), s.lay.nestY+float64(antExitR*math.Sin(th)))
		if c < 0.03 {
			c = 0
		}
		w[k] = float64((antChoiceK + c) * (antChoiceK + c))
		total += w[k]
		floor += float64(antChoiceK * antChoiceK)
	}
	if total <= float64(floor*1.05) {
		if site > -10 {
			return antAngle(site), 0
		}
		return s.scoutBearing(n), scout
	}
	pick := float64(total * hash01(n, 1563))
	for k := 0; k < antExits; k++ {
		if pick -= w[k]; pick < 0 || k == antExits-1 {
			jit := float64((hash01(n, 1564) - 0.5) * (2 * math.Pi / antExits))
			return antAngle(float64(2*math.Pi*float64(k))/antExits + jit), 0
		}
	}
	return 0, 0
}

// recruit: a forager back from a new find rouses a couple of resting nestmates and they set
// out for it too, so a discovery grows into a trail instead of staying one ant's secret.
func (s *antsBio) recruit(from, site int) {
	n := 0
	for k := 0; k < antN && n < 2; k++ {
		j := (from + 1 + k*7) % antN
		b := &s.ants[j]
		if b.state != antIn {
			continue
		}
		b.site, b.route, b.siteBorn = int8(site), s.ants[from].route, s.ants[from].siteBorn
		s.depart(j)
		s.out++
		n++
	}
}

// scoutBearing sends each new scout off a golden angle round from the last, with a little
// jitter, so over a minute the colony's exploration fans out evenly all round the nest.
func (s *antsBio) scoutBearing(n int) float64 {
	s.scoutN++
	s.scouting++
	return antAngle(float64(2.399963*float64(s.scoutN)) + float64(0.5*(hash01(n, 1562)-0.5)))
}

// exhausted retires a spent source; its slot's next food turns up a while later.
func (s *antsBio) exhausted(f *antFood) {
	f.active = false
	if f.slot >= 0 {
		s.respawn[f.slot] = s.step + 260 + int(hash01(s.step, 1531)*300)
	}
}

// respawnFood puts new food out when a slot's wait is over.
func (s *antsBio) respawnFood() {
	for slot := 0; slot < 3; slot++ {
		if s.respawn[slot] == 0 || s.step < s.respawn[slot] {
			continue
		}
		s.respawn[slot] = 0
		s.spawns++
		var x, y float64
		ok := false
		if slot == 0 {
			// Behind the twig again, somewhere near where the last lot was.
			for try := 0; try < 12 && !ok; try++ {
				x = s.lay.bridgeX + float64(0.16*(hash01(s.spawns*13+try, 1541)-0.5))
				y = s.lay.bridgeY + float64(0.12*(hash01(s.spawns*13+try, 1542)-0.5))
				ok = s.spotOK(x, y, 0.3, 0.12, true)
			}
		} else {
			x, y, ok = s.findSpot(s.spawns*7919+slot, 0.34, 0.25)
		}
		if !ok {
			s.respawn[slot] = s.step + 100
			continue
		}
		kind := uint8(foodSeeds)
		amount := 380
		if slot == 1 || (slot == 2 && s.spawns%2 == 0) {
			kind, amount = foodSugar, 640
		}
		s.foods[slot] = antFood{x: x, y: y, kind: kind, amount: amount, max: amount, born: s.step, active: true, slot: int8(slot)}
	}
}

// evaporate lets a pheromone grid fade (by rate/65536 a step) and, when spread is set,
// diffuse a little into its neighbours, but not into the twig or the pebbles.
func (s *antsBio) evaporate(g []int32, rate int64, spread bool) {
	if !spread {
		for i, v := range g {
			if v > 0 {
				d := int32(int64(v) * rate >> 16)
				if d < 1 {
					d = 1
				}
				g[i] = v - d
			}
		}
		return
	}
	out := s.tmp
	for j := 0; j < antG; j++ {
		for i := 0; i < antG; i++ {
			c := j*antG + i
			if s.blocked[c] {
				out[c] = 0
				continue
			}
			v := int64(g[c])
			sum := int64(0)
			for _, k := range [4]int{c - 1, c + 1, c - antG, c + antG} {
				switch {
				case k == c-1 && i == 0, k == c+1 && i == antG-1, k < 0, k >= antG*antG:
					sum += v
				case s.blocked[k]:
					sum += v
				default:
					sum += int64(g[k])
				}
			}
			v += (sum - 4*v) * 3 >> 8
			if v > 0 {
				d := v * rate >> 16
				if d < 1 {
					d = 1
				}
				v -= d
			}
			if v < 0 {
				v = 0
			}
			out[c] = int32(v)
		}
	}
	copy(g, out)
}

// readout: crumbs home and foragers out, and while the twig's food lasts, how the colony
// is choosing between the two ways round it.
func (s *antsBio) readout(st ambientState, tick int) string {
	s.ensure(st)
	for _, f := range s.foods {
		if f.active && f.slot < 0 && s.step-f.born < pixelEventTicks {
			return "a crumb falls · scouts out"
		}
	}
	if s.foods[0].active && s.bridge > 4 && (s.step/60)%2 == 1 {
		return fmt.Sprintf("short way %d%% · %d ants", int(math.Round(100*s.short)), int(math.Round(s.bridge)))
	}
	if s.delivered == 1 {
		return fmt.Sprintf("1 crumb home · %d out", s.out)
	}
	return fmt.Sprintf("%d crumbs home · %d out", s.delivered, s.out)
}
