package pixel

import (
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"math"
	"os"
	"strings"
	"testing"
)

// catNextVisit is the start (real seconds on the drift clock) of the first visit at or after
// from, for seed, and the visit; found with the same helper the picture uses.
func catNextVisit(seed uint32, from float64) (float64, catVisit) {
	for sec := math.Floor(from); sec < from+40*catSlotSecs; sec += 0.25 {
		st := ambientState{seed: seed, drift: sec / catSecPerDrift}
		if cv := embersCatVisit(st); cv.stage == catArriving && cv.t < 0.25 {
			return sec - cv.t, cv
		}
	}
	return -1, catVisit{}
}

// catMotion is a Motion at real second sec of the drift clock.
func catMotion(seed uint32, sec float64) Motion {
	return Motion{Seed: seed, Drift: sec / catSecPerDrift}
}

// catSpotFor lays the scene out and finds the cat's spot, as drawCat does.
func catSpotFor(cols, rows int, an spaceAnchor, st ambientState) (emberView, catSpot, catVisit) {
	c := newDotCanvas(cols*2, rows*4)
	v := emberLayout(c, an, st)
	m := newFireMask(c, v.pile())
	cv := embersCatVisit(st)
	return v, v.catSpot(c, m, an, cv), cv
}

// catMat reports a cat's material.
func catMat(m pixelMat) bool { return m >= matCatDarkRim && m <= matCatGingerDeep }

// catLayout is a size the tests run at.
type catLayout struct {
	name       string
	cols, rows int
	an         spaceAnchor
}

// catLayouts: beside prose at the size the user sees, centred (the widest room), beside
// prose at 120 (the fallback, centred under the prose), narrow (room on one side, mostly) and
// small.
var catLayouts = []catLayout{
	{"184x44 prose", 184, 44, proseAnchor(184, 2, 40)},
	{"120x40", 120, 40, CenteredAnchor(120, 40)},
	{"184x44", 184, 44, CenteredAnchor(184, 44)},
	{"120x40 prose", 120, 40, proseAnchor(120, 2, 36)},
	{"170x44 prose (narrow)", 170, 44, proseAnchor(170, 2, 40)},
	{"72x30", 72, 30, CenteredAnchor(72, 30)},
}

// catOpenAt is the open column the cat keeps to at a layout: beside the prose and inside the
// canvas.
func catOpenAt(cols int, an spaceAnchor) (lo, hi float64) {
	w := float64(cols * 2)
	return math.Max(0, an.cx-an.r/0.95), math.Min(w, an.cx+an.r/0.95)
}

// catShowing is a visit laid out at a size.
type catShowing struct {
	seed  uint32
	start float64
	cv    catVisit
	v     emberView
	sp    catSpot
	lay   catLayout
}

// catSlotVisit is the visit in slot k of seed's showing, if the slot has one: its start (real
// seconds on the drift clock) and the visit.
func catSlotVisit(seed uint32, k int) (float64, catVisit, bool) {
	_, at, ok := catPlan(k, varyMix(seed, catSalt))
	if !ok {
		return 0, catVisit{}, false
	}
	start := float64(k)*catSlotSecs + at
	cv := embersCatVisit(ambientState{seed: seed, drift: (start + 0.5) / catSecPerDrift})
	if cv.stage != catArriving {
		return 0, catVisit{}, false
	}
	return start + 0.5 - cv.t, cv, true
}

// catShowings are the visits in the first slots of each seed laid out at lay (those with room).
func catShowings(lay catLayout, seeds []uint32, slots int) []catShowing {
	var out []catShowing
	for _, seed := range seeds {
		for k := 0; k < slots; k++ {
			start, cv, ok := catSlotVisit(seed, k)
			if !ok {
				continue
			}
			v, sp, _ := catSpotFor(lay.cols, lay.rows, lay.an, ambientState{seed: seed, drift: (start + cv.arrive + 10) / catSecPerDrift})
			if sp.ok {
				out = append(out, catShowing{seed, start, cv, v, sp, lay})
			}
		}
	}
	return out
}

// at is the showing's state t seconds into it.
func (sh catShowing) at(t float64) ambientState {
	return ambientState{seed: sh.seed, drift: (sh.start + t) / catSecPerDrift}
}

// moment is the cat t seconds into the showing.
func (sh catShowing) moment(t float64) catMoment {
	return embersCatVisit(sh.at(t)).moment(sh.sp)
}

// end is when the showing ends, seconds from its start.
func (sh catShowing) end() float64 { return sh.cv.arrive + sh.cv.nap + sh.cv.leave }

// beats are the showing's beats, seconds from its start.
func (sh catShowing) beats() catBeats { return sh.cv.beats(sh.sp) }

// walks are when its walks are, seconds from its start: in [inFrom, inTo), out [outFrom, end).
func (sh catShowing) walks() (inFrom, inTo, outFrom float64) {
	b := sh.beats()
	return b.inFrom, b.inTo, sh.cv.arrive + sh.cv.nap + b.outFrom
}

// moments are moments through a showing (seconds from its start): along both walks, the turn,
// sitting, lying down, the nap, getting up and the turn to go.
func (sh catShowing) moments() []float64 {
	b := sh.beats()
	from, in, out := sh.walks()
	lv, end := sh.cv.arrive+sh.cv.nap, sh.end()
	return []float64{
		lerpF(from, in, 0.1), lerpF(from, in, 0.3), lerpF(from, in, 0.5), lerpF(from, in, 0.7), lerpF(from, in, 0.9), in - 0.1,
		in + float64(0.5*catTurnFor), b.sitFrom + 0.6, b.lieFrom - 0.5, b.lieFrom + float64(0.5*catLieFor), sh.cv.arrive + 20,
		lv + b.riseFrom + float64(0.5*catRiseFor), lv + b.turnFrom + float64(0.5*catTurnFor),
		out + 0.1, lerpF(out, end, 0.3), lerpF(out, end, 0.5), lerpF(out, end, 0.7), lerpF(out, end, 0.9),
	}
}

// kind is how a showing goes: its side, its ways in and out, and whether it walks at all.
func (sh catShowing) kind() [4]int {
	b := func(x bool) int {
		if x {
			return 1
		}
		return 0
	}
	return [4]int{b(sh.sp.side > 0), b(sh.sp.inBehind), b(sh.sp.outBehind), b(sh.sp.still)}
}

// catVariety picks up to n showings that between them cover as many kinds as they can.
func catVariety(all []catShowing, n int) []catShowing {
	var out []catShowing
	seen := map[[2]int]int{}
	used := map[int]bool{}
	for len(out) < n && len(used) < len(all) {
		best, score := -1, math.MinInt
		for i, sh := range all {
			if used[i] {
				continue
			}
			s := 0
			for f, x := range sh.kind() {
				if seen[[2]int{f, x}] == 0 {
					s += 4
				} else {
					s -= seen[[2]int{f, x}]
				}
			}
			if s > score {
				best, score = i, s
			}
		}
		used[best] = true
		for f, x := range all[best].kind() {
			seen[[2]int{f, x}]++
		}
		out = append(out, all[best])
	}
	return out
}

// A visit runs in order (arriving, napping, leaving, gone) and lasts as long as it says; there's
// room for the cat beside the fire at the sizes people use.
func TestEmbersCatVisitsWhole(t *testing.T) {
	for _, seed := range varietySeeds {
		start, cv := catNextVisit(seed, 0)
		if start < 0 {
			t.Fatalf("seed %#x: no visit in 40 slots", seed)
		}
		total := cv.arrive + cv.nap + cv.leave
		if cv.arrive < catArriveLeast || cv.arrive > catArriveLeast+catArriveMore || cv.leave < catLeaveLeast || cv.leave > catLeaveLeast+catLeaveMore ||
			cv.nap < catNapLeast || cv.nap > catNapLeast+catNapMore {
			t.Errorf("seed %#x: stages %.1f / %.1f / %.1f s", seed, cv.arrive, cv.nap, cv.leave)
		}
		stage := catGone
		for sec := start - 1; sec < start+total+1; sec += 0.1 {
			got := embersCatVisit(ambientState{seed: seed, drift: sec / catSecPerDrift}).stage
			if got != stage {
				if want := (stage + 1) % 4; got != want {
					t.Fatalf("seed %#x at %.1f s: stage %d after %d", seed, sec-start, got, stage)
				}
				stage = got
			}
		}
		if stage != catGone {
			t.Fatalf("seed %#x: the visit never ended", seed)
		}
		for _, lay := range catLayouts[:5] {
			_, sp, _ := catSpotFor(lay.cols, lay.rows, lay.an, ambientState{seed: seed, drift: (start + cv.arrive + 5) / catSecPerDrift})
			if !sp.ok {
				t.Errorf("seed %#x: no room for the cat at %s", seed, lay.name)
			}
		}
	}
}

// The walks stay in the open: at every size, for many visits, every dot of the cat's shape at
// every moment of the arrival and departure (every 0.1 s) lies inside the open column beside
// the prose and inside the band, beyond the coal bed's edge, and in no cell a log touches.
func TestEmbersCatWalksStayInTheOpen(t *testing.T) {
	slots := 40
	if testing.Short() {
		slots = 10
	}
	narrow := []catLayout{{"166x44 prose", 166, 44, proseAnchor(166, 2, 40)}, {"162x44 prose", 162, 44, proseAnchor(162, 2, 40)}}
	for _, lay := range append(catLayouts[:len(catLayouts):len(catLayouts)], narrow...) {
		lo, hi := catOpenAt(lay.cols, lay.an)
		all := catShowings(lay, []uint32{0, 0xC0FFEE}, slots)
		if len(all) == 0 && lay.cols != 72 && lay.cols > 166 {
			t.Errorf("%s: no visit had room", lay.name)
		}
		walked := 0
		for _, sh := range all {
			if !sh.sp.still {
				walked++
			}
			c := newDotCanvas(lay.cols*2, lay.rows*4)
			m := newFireMask(c, sh.v.pile())
			v := sh.v
			overBed := func(x, y int) bool {
				dx := (float64(x) + 0.5 - v.fx) / v.Wb
				if math.Abs(dx) >= 1 {
					return false
				}
				se, py := math.Sqrt(1-dx*dx), float64(y)+0.5
				return py >= v.gy-v.P*0.63*se && py <= v.gy+v.P*0.3*se
			}
			b := sh.beats()
			var ts []float64
			for s := 0.01; s < sh.cv.arrive; s += 0.1 {
				ts = append(ts, s)
			}
			for s := sh.cv.arrive + sh.cv.nap + b.riseFrom - 0.5; s < sh.end()-0.01; s += 0.1 {
				ts = append(ts, s)
			}
			for _, s := range ts {
				mo := sh.moment(s)
				if !mo.on {
					continue
				}
				g := sh.sp.grid(mo, mo.pose)
				for j := 0; j < g.h; j++ {
					for i := 0; i < g.w; i++ {
						if !g.in(j*g.w + i) {
							continue
						}
						x, y := g.x0+i, g.y0+j
						switch {
						case float64(x) < lo || float64(x) >= hi:
							t.Fatalf("%s seed %#x slot %d at %.1f s: a dot at x %d outside the open column [%.0f, %.0f)", lay.name, sh.seed, sh.cv.slot, s, x, lo, hi)
						case float64(y) < sh.v.top || float64(y) >= math.Min(sh.v.bottom, float64(c.h)):
							t.Fatalf("%s seed %#x slot %d at %.1f s: a dot at y %d outside the band", lay.name, sh.seed, sh.cv.slot, s, y)
						case overBed(x, y):
							t.Fatalf("%s seed %#x slot %d at %.1f s: a dot at (%d, %d) over the coal bed", lay.name, sh.seed, sh.cv.slot, s, x, y)
						case m.logCell(x, y):
							t.Fatalf("%s seed %#x slot %d at %.1f s: a dot at (%d, %d) in a log's cell", lay.name, sh.seed, sh.cv.slot, s, x, y)
						}
					}
				}
			}
		}
		t.Logf("%s: %d visits, %d walking", lay.name, len(all), walked)
		if lay.cols >= 184 && walked < len(all)*9/10 {
			t.Errorf("%s: only %d of %d visits have room to walk", lay.name, walked, len(all))
		}
	}
}

// drawEmbersNoCat draws the scene as drawEmbersField does, without the cat.
func drawEmbersNoCat(c *dotCanvas, an spaceAnchor, st ambientState) {
	v := emberLayout(c, an, st)
	if v.bottom-v.top < 12 {
		return
	}
	T := fireClock(st)
	te := st.typedEnergyEased()
	gu := emberGustOf(st)
	logs := v.pile()
	mask := newFireMask(c, logs)
	v.drawGlow(c, mask, st, T, te, gu)
	v.drawStones(c, mask, st)
	v.drawCoals(c, mask, st, T, gu)
	v.drawFlames(c, mask, st, T, te, gu)
	v.drawLogs(c, mask, logs, st, T)
	v.drawEmbers(c, mask, st, te)
	if st.event > 0 {
		v.drawGustEmbers(c, mask, an, st, gu)
	}
}

// catFireMat is whether a material is the fire's: a coal, a flame or a log.
func catFireMat(m pixelMat) bool {
	switch m {
	case matFireCore, matFireYellow, matFireOrange, matFireRed, matFireLog, matFireLogLit,
		matFireCoal, matFireCoalHot, matFireCoalDim, matFireCoalChar, matFireSeam, matFireSeamDim:
		return true
	}
	return false
}

// catFireClash is what, if anything, clashes with the cat s seconds into a showing, the fire
// at rest, roaring, or in a gust (the k-th, blowing whichever way that one blows): a log's dot,
// a coal or a flame in one of its cells, or anything else drawn in a cell it draws in. It also
// says which way the gust blew.
func catFireClash(sh catShowing, mode string, k int, s float64) (string, float64) {
	lay := sh.lay
	mo := catMotion(sh.seed, sh.start+s)
	if mode == "roaring" {
		mo.Vel, mo.Typed, mo.TypedEase, mo.Pos, mo.TypedPos = MaxVel, MaxVel, MaxVel, 900, 900
	}
	dir := 0.0
	if mode == "gust" {
		mo.Pos = float64(k * 37)
		mo.Send(SceneEmbers, true)
		mo.Event = pixelEventTicks - 4
		dir = emberGustOf(mo.state(SceneEmbers)).dir
	}
	st := mo.state(SceneEmbers)
	_, sp, cvv := catSpotFor(lay.cols, lay.rows, lay.an, st)
	if !sp.ok || cvv.stage == catGone {
		return "no cat", dir
	}
	m := cvv.moment(sp)
	if !m.on {
		return "no cat", dir
	}
	g := sp.grid(m, m.pose)
	cells := map[int]bool{}
	for j := 0; j < g.h; j++ {
		for i := 0; i < g.w; i++ {
			if g.in(j*g.w + i) {
				x, y := g.x0+i, g.y0+j
				cells[(y/4)*lay.cols+x/2] = true
			}
		}
	}
	lm := newFireMask(newDotCanvas(lay.cols*2, lay.rows*4), emberLayout(newDotCanvas(lay.cols*2, lay.rows*4), lay.an, st).pile())
	for i := range lm.log {
		if x, y := i%lm.w, i/lm.w; lm.log[i] != 0 && cells[(y/4)*lay.cols+x/2] {
			return fmt.Sprintf("its cell at (%d, %d) holds log %d", x, y, lm.log[i]), dir
		}
	}
	bare := newDotCanvas(lay.cols*2, lay.rows*4)
	drawEmbersNoCat(bare, lay.an, st)
	full := newDotCanvas(lay.cols*2, lay.rows*4)
	drawEmbersField(full, lay.an, st)
	drawn := map[int]bool{}
	for y := 0; y < full.h; y++ {
		for x := 0; x < full.w; x++ {
			if full.at(x, y) != inkNone && catMat(full.matAt(x, y)) {
				drawn[(y/4)*lay.cols+x/2] = true
			}
		}
	}
	for y := 0; y < bare.h; y++ {
		for x := 0; x < bare.w; x++ {
			if !cells[(y/4)*lay.cols+x/2] {
				continue
			}
			if bare.at(x, y) != inkNone && catFireMat(bare.matAt(x, y)) {
				return fmt.Sprintf("its cell at (%d, %d) holds the fire's %d", x, y, bare.matAt(x, y)), dir
			}
			if drawn[(y/4)*lay.cols+x/2] && full.at(x, y) != inkNone && !catMat(full.matAt(x, y)) {
				return fmt.Sprintf("material %d drawn in its cell at (%d, %d)", full.matAt(x, y), x, y), dir
			}
		}
	}
	return "", dir
}

// The cat never overlaps the fire: at every beat of a visit, walking in or out, at rest,
// roaring and through gusts both ways, none of its cells would hold a coal, a flame or a log
// without it; and with it, nothing but the cat draws in a cell it draws in.
func TestEmbersCatClearOfTheFire(t *testing.T) {
	n := 5
	if testing.Short() {
		n = 2
	}
	narrow := []catLayout{{"166x44 prose", 166, 44, proseAnchor(166, 2, 40)}, {"162x44 prose", 162, 44, proseAnchor(162, 2, 40)}}
	for _, lay := range append(catLayouts[:5:5], narrow...) {
		for _, sh := range catVariety(catShowings(lay, []uint32{0, 1, 0xC0FFEE}, 30), n) {
			for _, mode := range []string{"rest", "roaring", "gust"} {
				dirs := map[float64]bool{}
				for k, s := range sh.moments() {
					clash, dir := catFireClash(sh, mode, k, s)
					dirs[dir] = true
					if clash != "" && clash != "no cat" {
						t.Fatalf("%s seed %#x %s at %.1f s: %s", lay.name, sh.seed, mode, s, clash)
					}
				}
				if mode == "gust" && len(dirs) < 2 {
					t.Errorf("%s seed %#x: gusts only blew one way", lay.name, sh.seed)
				}
			}
		}
	}
}

// Walking from or to just behind the fire, the cat passes closest to the flames: all along those
// walks, every 0.15 s, roaring and in gusts, it stays clear of them.
func TestEmbersCatBehindClearOfFlames(t *testing.T) {
	n := 3
	if testing.Short() {
		n = 1
	}
	for _, lay := range catLayouts[:5] {
		var behind []catShowing
		for _, sh := range catShowings(lay, []uint32{0, 1, 0xC0FFEE}, 40) {
			if !sh.sp.still && (sh.sp.inBehind || sh.sp.outBehind) {
				behind = append(behind, sh)
			}
		}
		checked := 0
		for _, sh := range catVariety(behind, n) {
			from, in, out := sh.walks()
			var spans [][2]float64
			if sh.sp.inBehind {
				spans = append(spans, [2]float64{from, in})
			}
			if sh.sp.outBehind {
				spans = append(spans, [2]float64{out, sh.end()})
			}
			for _, w := range spans {
				k := 0
				for s := w[0] + 0.05; s < w[1]; s += 0.15 {
					for _, mode := range []string{"roaring", "gust"} {
						clash, _ := catFireClash(sh, mode, k, s)
						if clash != "" && clash != "no cat" {
							t.Fatalf("%s seed %#x slot %d %s at %.2f s: %s", lay.name, sh.seed, sh.cv.slot, mode, s, clash)
						}
						checked++
					}
					k++
				}
			}
		}
		t.Logf("%s: %d moments behind the fire checked", lay.name, checked)
		if checked == 0 {
			t.Errorf("%s: no walk from behind the fire", lay.name)
		}
	}
}

// Typing and Enter never move the cat: at the same moment of real time, the cat's dots are
// the same however fast someone's typing, and through a gust.
func TestEmbersCatIgnoresTyping(t *testing.T) {
	for _, lay := range catLayouts[:2] {
		catDots := func(mo *Motion) string {
			cells, _ := mo.Frame(SceneEmbers, lay.cols, lay.rows, lay.an, nil)
			var b strings.Builder
			for i, c := range cells {
				if catMat(c.Mat) {
					fmt.Fprintf(&b, "%d:%d:%d:%d ", i, c.Bits, c.Ink, c.Mat)
				}
			}
			return b.String()
		}
		for _, sh := range catVariety(catShowings(lay, []uint32{0, 0xC0FFEE}, 20), 4) {
			for _, s := range sh.moments() {
				calm := catMotion(sh.seed, sh.start+s)
				busy := catMotion(sh.seed, sh.start+s)
				busy.Vel, busy.Typed, busy.TypedEase, busy.Pos, busy.TypedPos = MaxVel, MaxVel, 0.7, 12345, 9876
				busy.Send(SceneEmbers, true)
				busy.Event = pixelEventTicks - 5
				a, b := catDots(&calm), catDots(&busy)
				if mo := sh.moment(s); a == "" && mo.on && mo.light > 0.05 && mo.presence > 0.5 {
					t.Fatalf("%s seed %#x at %.1f s: no cat", lay.name, sh.seed, s)
				}
				if a != b {
					t.Errorf("%s seed %#x at %.1f s: typing and Enter changed the cat", lay.name, sh.seed, s)
				}
			}
		}
	}
}

// The cat's note is up while it visits, and gives way to the gust's and the roaring fire's.
func TestEmbersCatNote(t *testing.T) {
	if n := len([]rune(embersCatNote)); n > 170 || strings.Contains(embersCatNote, "!") {
		t.Errorf("the cat's note is too long (%d) or loud", n)
	}
	for _, seed := range varietySeeds {
		start, cv := catNextVisit(seed, 0)
		for _, s := range []float64{-5, 1, cv.arrive + 60, cv.arrive + cv.nap + cv.leave - 1, cv.arrive + cv.nap + cv.leave + 5} {
			mo := catMotion(seed, start+s)
			visiting := s > 0 && s < cv.arrive+cv.nap+cv.leave
			if got := mo.Trivia(SceneEmbers) == embersCatNote; got != visiting {
				t.Errorf("seed %#x at %.0f s: cat note %v, visiting %v", seed, s, got, visiting)
			}
			if visiting {
				mo.Vel, mo.Typed = MaxVel, MaxVel
				if got := mo.Trivia(SceneEmbers); got != embersRoaringNote {
					t.Errorf("seed %#x: roaring, got %q", seed, got)
				}
				mo.Send(SceneEmbers, true)
				if got := mo.Trivia(SceneEmbers); got != embersLogNote {
					t.Errorf("seed %#x: in a gust, got %q", seed, got)
				}
			}
		}
	}
}

// The schedule: about one visit every 8 minutes on average, never two at once.
func TestEmbersCatSchedule(t *testing.T) {
	visits, there := 0, 0.0
	for i := 0; i < 40; i++ {
		seed := uint32(i)*0x9E3779B1 + 7
		for sec := 0.0; sec < 10*catSlotSecs; sec += 1 {
			cv := embersCatVisit(ambientState{seed: seed, drift: sec / catSecPerDrift})
			if cv.stage == catArriving && cv.t < 1 {
				visits++
			}
			if cv.stage != catGone {
				there++
			}
		}
	}
	every := 40 * 10 * catSlotSecs / float64(visits) / 60
	t.Logf("a visit every %.1f min on average; the cat is there %.0f%% of the time", every, 100*there/(40*10*catSlotSecs))
	if every < 6 || every > 10 {
		t.Errorf("a visit every %.1f min", every)
	}
}

// catPlanted is where foot i is on the ground (dots), and whether it's down.
func catPlanted(sp catSpot, m catMoment, i int) (hp2, bool) {
	sy, cy := mbSinCos(m.yaw)
	f := m.feet[i]
	u, z := float64(f.u*sp.s), float64(f.z*sp.s)
	return hp2{m.g.x + float64(u*cy) - float64(z*sy), m.g.z + float64(u*sy) + float64(z*cy)}, f.w < 0.01
}

// The cat is a rigid body: through whole visits, a 60th of a second at a time, its bones keep
// their lengths and its legs reach their feet; a foot on the ground stays where it is until it
// lifts (walking, turning where it stands, sitting down, lying down, getting up); and nothing
// about it jumps: where it is, which way it faces, and each of its joints' angles change
// smoothly.
func TestEmbersCatIsRigid(t *testing.T) {
	n := 4
	if testing.Short() {
		n = 2
	}
	// (bone lengths in the leg's own plane, as the husky's: the legs swing a little out or in
	// to their feet across, which the 2D bend doesn't take up)
	near := func(a, b hv3) float64 { return math.Hypot(a.u-b.u, a.w-b.w) }
	for _, lay := range []catLayout{catLayouts[0], catLayouts[2], catLayouts[4]} {
		for _, sh := range catVariety(catShowings(lay, []uint32{0, 1, 0xC0FFEE}, 20), n) {
			b := sh.beats()
			lv := sh.cv.arrive + sh.cv.nap
			for _, span := range [][2]float64{{b.inFrom - 0.5, sh.cv.arrive}, {lv + b.riseFrom - 1, sh.end()}} {
				var prev catMoment
				var anchor [4][2]float64
				had := false
				for s := span[0]; s < span[1]; s += 1.0 / 60 {
					m := sh.moment(s)
					if !m.on {
						had = false
						continue
					}
					p := m.pose
					for i, l := range catLegs(p, m.feet) {
						if i < 2 {
							if math.Abs(near(l.root, l.knee)-catArm) > 1e-6 || math.Abs(near(l.knee, l.foot)-catArm) > 1e-6 {
								t.Fatalf("%s seed %#x slot %d at %.2f s: front leg %d's bones stretched", lay.name, sh.seed, sh.cv.slot, s, i)
							}
						} else if math.Abs(near(l.root, l.knee)-catThigh) > 1e-6 || math.Abs(near(l.knee, l.hock)-catShin) > 1e-6 || math.Abs(near(l.hock, l.foot)-catMeta) > 1e-6 {
							t.Fatalf("%s seed %#x slot %d at %.2f s: hind leg %d's bones stretched", lay.name, sh.seed, sh.cv.slot, s, i)
						}
						if d := math.Hypot(near(l.foot, l.paw), l.foot.z-l.paw.z); d > 0.6 {
							t.Fatalf("%s seed %#x slot %d at %.2f s: leg %d falls %.2f short of its foot", lay.name, sh.seed, sh.cv.slot, s, i, d)
						}
					}
					if !had {
						for i, f := range m.feet {
							x, y, _, _ := sh.sp.project(m, hv3{f.u + 0.35, f.w + catPaw, f.z})
							anchor[i] = [2]float64{x, y}
						}
					}
					if had {
						dt := 1.0 / 60
						if d := math.Hypot(m.g.x-prev.g.x, m.g.z-prev.g.z); d > float64(1.4*sh.sp.speed)*dt+1e-9 {
							t.Fatalf("%s seed %#x slot %d at %.2f s: it jumps %.2f dots", lay.name, sh.seed, sh.cv.slot, s, d)
						}
						if d := math.Abs(math.Remainder(m.yaw-prev.yaw, 2*math.Pi)); d > 0.06 {
							t.Fatalf("%s seed %#x slot %d at %.2f s: it turns %.3f rad in a 60th of a second", lay.name, sh.seed, sh.cv.slot, s, d)
						}
						a, c := prev.pose, p
						for k, d := range []float64{a.sx - c.sx, a.sw - c.sw, a.pitch - c.pitch, a.lumbar - c.lumbar, a.bend - c.bend, a.neck - c.neck, a.head - c.head,
							a.headYaw - c.headYaw, a.ear - c.ear, a.tail0 - c.tail0, a.tailK - c.tailK, a.hook - c.hook, a.tailLie - c.tailLie,
							a.tailCurl - c.tailCurl, a.tailSide - c.tailSide, a.tailYaw - c.tailYaw, a.meta - c.meta} {
							if math.Abs(d) > 0.12 {
								t.Fatalf("%s seed %#x slot %d at %.2f s: its pose snaps (field %d by %.3f)", lay.name, sh.seed, sh.cv.slot, s, k, d)
							}
						}
						for i := range m.feet {
							q0, down0 := catPlanted(sh.sp, prev, i)
							q1, down1 := catPlanted(sh.sp, m, i)
							if down0 && down1 && math.Hypot(q1.x-q0.x, q1.z-q0.z) > 0.05 {
								t.Fatalf("%s seed %#x slot %d at %.2f s: foot %d slides %.3f dots on the ground", lay.name, sh.seed, sh.cv.slot, s, i, math.Hypot(q1.x-q0.x, q1.z-q0.z))
							}
							// …and where it's drawn stays on the same spot of the canvas all the while
							// it's down.
							f1 := m.feet[i]
							x1, y1, _, _ := sh.sp.project(m, hv3{f1.u + 0.35, f1.w + catPaw, f1.z})
							if !down0 || !down1 {
								anchor[i] = [2]float64{x1, y1}
							} else if d := math.Hypot(x1-anchor[i][0], y1-anchor[i][1]); d > 0.3 {
								t.Fatalf("%s seed %#x slot %d at %.2f s: foot %d has slid %.2f dots on the canvas since it came down", lay.name, sh.seed, sh.cv.slot, s, i, d)
							}
							if math.Abs(m.feet[i].w-prev.feet[i].w) > 0.5 {
								t.Fatalf("%s seed %#x slot %d at %.2f s: foot %d jumps %.2f up", lay.name, sh.seed, sh.cv.slot, s, i, m.feet[i].w-prev.feet[i].w)
							}
						}
					}
					prev, had = m, true
				}
			}
		}
	}
}

// The cat faces the way it walks: walking in and out, its heading is the way's own direction
// where it is (within a degree or so), so coming in from far back it faces us and the fire, and
// going it turns its back; it never slides along sideways. Walking in, it's coming towards us
// for most of the way, and walking out going away from us.
func TestEmbersCatFacesItsWay(t *testing.T) {
	for _, lay := range catLayouts[:5] {
		for _, sh := range catVariety(catShowings(lay, []uint32{0, 1, 0xC0FFEE}, 30), 6) {
			if sh.sp.still {
				continue
			}
			from, in, out := sh.walks()
			for r, w := range [][2]float64{{from, in}, {out, sh.end()}} {
				toUs, n := 0, 0
				for s := w[0] + 0.01; s < w[1]; s += 0.05 {
					m := sh.moment(s)
					if !m.on {
						continue
					}
					// Which way it's actually going: from where it is a moment before and after.
					a, c := sh.moment(s-0.02), sh.moment(s+0.02)
					if !a.on || !c.on {
						continue
					}
					dx, dz := c.g.x-a.g.x, c.g.z-a.g.z
					if math.Hypot(dx, dz) < float64(0.04*0.1*sh.sp.speed) {
						continue // all but stopped
					}
					if d := math.Abs(math.Remainder(m.yaw-catYaw(hp2{dx, dz}), 2*math.Pi)); d > 0.03 {
						t.Fatalf("%s seed %#x slot %d at %.2f s: heading %.3f, going %.3f", lay.name, sh.seed, sh.cv.slot, s, m.yaw, catYaw(hp2{dx, dz}))
					}
					sn, _ := mbSinCos(m.yaw)
					if (r == 0 && sn > 0.3) || (r == 1 && sn < -0.3) {
						toUs++
					}
					n++
				}
				if n > 0 && toUs < n*3/5 {
					t.Errorf("%s seed %#x slot %d walk %d: towards us (away) only %d of %d moments", lay.name, sh.seed, sh.cv.slot, r, toUs, n)
				}
			}
		}
	}
}

// The visits vary: both sides of the fire, ways in from out wide and from behind it, ways out
// that differ from the way in, and far ends spread across the room.
func TestEmbersCatPathsVary(t *testing.T) {
	for _, lay := range []catLayout{catLayouts[0], catLayouts[2], catLayouts[1]} {
		all := catShowings(lay, []uint32{0, 1, 0xC0FFEE}, 40)
		seen := map[[2]int]bool{}
		differ, starts := 0, map[int]bool{}
		for _, sh := range all {
			k := sh.kind()
			seen[[2]int{0, k[0]}] = true
			seen[[2]int{1, k[1]}] = true
			seen[[2]int{2, k[2]}] = true
			if k[1] != k[2] {
				differ++
			}
			if !sh.sp.still {
				q, _ := sh.sp.in.at(0)
				x, _ := sh.sp.screen(q)
				starts[int(math.Floor(x/6))] = true
			}
		}
		t.Logf("%s: %d visits, kinds %v, %d leave another way, far ends in %d bands", lay.name, len(all), seen, differ, len(starts))
		if len(seen) < 6 || differ < len(all)/5 || len(starts) < 4 {
			t.Errorf("%s: too little variety (kinds %v, %d leave another way, %d far-end bands)", lay.name, seen, differ, len(starts))
		}
	}
}

// catSitShape is the sitting cat's silhouette as we see it (its tail left out): how deep the
// notch between its two ear peaks is (dots down from the lower peak's tip; 0 if there's one
// peak), its width across its chest (the narrowest row below its head), and across its base
// (the widest of its lowest rows).
func catSitShape(sp catSpot, m catMoment) (notch, chest, base int) {
	g := sp.grid(m, m.pose)
	in := func(i, j int) bool { p := g.part[j*g.w+i]; return p != catOff && p != catTail }
	var rows []int
	for j := 0; j < g.h; j++ {
		for i := 0; i < g.w; i++ {
			if in(i, j) {
				rows = append(rows, j)
				break
			}
		}
	}
	if len(rows) < 8 {
		return 0, 0, 0
	}
	top, bot := rows[0], rows[len(rows)-1]
	h := bot - top + 1
	width := func(j int) int {
		lo, hi := -1, -1
		for i := 0; i < g.w; i++ {
			if in(i, j) {
				if lo < 0 {
					lo = i
				}
				hi = i
			}
		}
		if lo < 0 {
			return 0
		}
		return hi - lo + 1
	}
	// The ears: its outline's top (each column's highest dot), two peaks at least 3 dots
	// apart, and how far down it dips between them.
	tops := make([]int, g.w)
	for i := range tops {
		tops[i] = g.h
		for j := 0; j < g.h; j++ {
			if in(i, j) {
				tops[i] = j
				break
			}
		}
	}
	for a := 0; a < g.w; a++ {
		for b := a + 3; b < g.w; b++ {
			if tops[a] >= g.h || tops[b] >= g.h {
				continue
			}
			low := 0
			for i := a + 1; i < b; i++ {
				low = max(low, tops[i])
			}
			notch = max(notch, low-max(tops[a], tops[b]))
		}
	}
	chest = 1 << 30
	for j := top + h*2/5; j <= top+h*3/5; j++ {
		chest = min(chest, width(j))
	}
	for j := bot - h/4; j <= bot-1; j++ {
		base = max(base, width(j))
	}
	return notch, chest, base
}

// Sat by the fire, it's the classic cat outline: two ears standing apart on a round head, a
// narrow chest, its haunches spreading wider at the base.
func TestEmbersCatSitsLikeACat(t *testing.T) {
	n := 0
	for _, lay := range catLayouts {
		for _, sh := range catShowings(lay, []uint32{0, 1, 777, 0xC0FFEE}, 12) {
			b := sh.beats()
			for _, s := range []float64{b.sitAt + 0.05, b.sitAt + 1, b.lieFrom - 0.05} {
				m := sh.moment(s)
				if !m.on {
					continue
				}
				notch, chest, base := catSitShape(sh.sp, m)
				n++
				if testing.Verbose() {
					t.Logf("%s seed %#x slot %d at %.1f: sc %.2f ear notch %d chest %d base %d", lay.name, sh.seed, sh.cv.slot, s, m.sc, notch, chest, base)
				}
				if notch < 2 || base < chest+2 {
					t.Errorf("%s seed %#x slot %d at %.1f s (%.2f dots a unit): the notch between its ears %d dots deep, chest %d dots, base %d", lay.name, sh.seed, sh.cv.slot, s, m.sc, notch, chest, base)
				}
			}
		}
	}
	if n < 100 {
		t.Fatalf("only %d sitting moments", n)
	}
}

// catLight is how many of the cat's dots a frame has and how bright they are together.
func catLight(cells []Cell) (dots int, light float64) {
	w := map[pixelMat]float64{
		matCatDarkDeep: 0.15, matCatGingerDeep: 0.15, matCatDarkShade: 0.3, matCatGingerShade: 0.3, matCatDarkDim: 0.6, matCatGingerDim: 0.6,
		matCatDarkFur: 1, matCatGingerFur: 1, matCatDarkLit: 1.6, matCatGingerLit: 1.6, matCatDarkRim: 2, matCatGingerRim: 2,
	}
	for _, c := range cells {
		if !catMat(c.Mat) {
			continue
		}
		for b := c.Bits; b != 0; b &= b - 1 {
			dots++
			light += w[c.Mat]
		}
	}
	return dots, light
}

// The cat warms into view as it nears the fire and dims as it walks away: the firelight on it
// rises all along its walk in and falls all along its walk out, from little out in the dark to
// full by the fire.
func TestEmbersCatWarmsTowardTheFire(t *testing.T) {
	for _, lay := range catLayouts[:5] {
		for _, sh := range catVariety(catShowings(lay, []uint32{0, 0xC0FFEE}, 30), 4) {
			if sh.sp.still {
				continue
			}
			from, in, out := sh.walks()
			for r, w := range [][2]float64{{from, in}, {out, sh.end()}} {
				prev := -1.0
				var first, last float64
				for s := w[0] + 0.01; s < w[1]; s += 0.25 {
					l := sh.moment(s).light
					if prev >= 0 && ((r == 0 && l < prev-1e-9) || (r == 1 && l > prev+1e-9)) {
						t.Errorf("%s seed %#x slot %d at %.2f s: the light turns back (%.2f → %.2f)", lay.name, sh.seed, sh.cv.slot, s, prev, l)
					}
					if prev < 0 {
						first = l
					}
					prev, last = l, l
				}
				if r == 1 {
					first, last = last, first
				}
				if first > 0.02 || last < 0.95 {
					t.Errorf("%s seed %#x slot %d walk %d: light %.2f far out, %.2f by the fire", lay.name, sh.seed, sh.cv.slot, r, first, last)
				}
			}
		}
	}
}

// catWalkFrames are a showing's frames at 20 fps (typing in bursts) through its arrival (walk,
// turn and sitting down) and its departure (getting up, turn and walk).
func catWalkFrames(sh catShowing, typing bool) [][][]Cell {
	b := sh.beats()
	lv := sh.cv.arrive + sh.cv.nap
	var runs [][][]Cell
	for _, w := range [][2]float64{{b.inFrom - 1, b.sitAt + 1}, {lv + b.turnFrom - 1, sh.end() + 0.5}} {
		mo := catMotion(sh.seed, sh.start+w[0])
		var frames [][]Cell
		for f := 0; float64(f)*0.05 < w[1]-w[0]; f++ {
			if typing && f%180 < 120 && f%3 == 0 {
				mo.Key(false)
			}
			cells, _ := mo.Frame(SceneEmbers, sh.lay.cols, sh.lay.rows, sh.lay.an, nil)
			frames = append(frames, cells)
			mo.Advance(SceneEmbers, true, emberFrameAt)
		}
		runs = append(runs, frames)
	}
	return runs
}

// The cat never flashes a thin line: across or down, no run of 3 of its cells lights for a
// single 20 fps frame; and with it walking, typing still never flashes a line in the picture
// (no run of 4 cells lit for one frame).
func TestEmbersCatNeverFlashesLines(t *testing.T) {
	n := 8
	if testing.Short() {
		n = 2
	}
	for _, lay := range []catLayout{catLayouts[0], catLayouts[4], catLayouts[1]} {
		for k, sh := range catVariety(catShowings(lay, []uint32{0, 777, 1, 5, 0xC0FFEE}, 30), n) {
			for r, frames := range catWalkFrames(sh, true) {
				for f := 1; f+1 < len(frames); f++ {
					a, b, c := frames[f-1], frames[f], frames[f+1]
					flash := func(i int) bool { return b[i].Bits != 0 && a[i].Bits == 0 && c[i].Bits == 0 }
					catFlash := func(i int) bool { return flash(i) && catMat(b[i].Mat) }
					for y := 0; y < lay.rows; y++ {
						run, crun := 0, 0
						for x := 0; x <= lay.cols; x++ {
							i := y*lay.cols + x
							if x < lay.cols && flash(i) {
								run++
							} else {
								if run >= 4 && k < 3 {
									t.Fatalf("%s seed %#x slot %d walk %d: frame %d row %d flashes %d cells for one frame", lay.name, sh.seed, sh.cv.slot, r, f, y, run)
								}
								run = 0
							}
							if x < lay.cols && catFlash(i) {
								crun++
							} else {
								if crun >= 3 {
									t.Fatalf("%s seed %#x slot %d walk %d: frame %d row %d: the cat flashes %d cells across for one frame", lay.name, sh.seed, sh.cv.slot, r, f, y, crun)
								}
								crun = 0
							}
						}
					}
					for x := 0; x < lay.cols; x++ {
						crun := 0
						for y := 0; y <= lay.rows; y++ {
							if y < lay.rows && catFlash(y*lay.cols+x) {
								crun++
								continue
							}
							if crun >= 3 {
								t.Fatalf("%s seed %#x slot %d walk %d: frame %d col %d: the cat flashes %d cells down for one frame", lay.name, sh.seed, sh.cv.slot, r, f, x, crun)
							}
							crun = 0
						}
					}
				}
			}
		}
	}
}

// The cat never pops: it gathers out of the dark a few dots at a time and goes the same way,
// and from one 20 fps frame to the next its dots change by no more than a stride's worth.
func TestEmbersCatNeverPops(t *testing.T) {
	for _, lay := range []catLayout{catLayouts[0], catLayouts[4], catLayouts[1], catLayouts[2]} {
		for _, sh := range catVariety(catShowings(lay, []uint32{0, 777, 1}, 30), 4) {
			for r, frames := range catWalkFrames(sh, false) {
				prev, most := 0, 0
				var counts []int
				for _, cells := range frames {
					n, _ := catLight(cells)
					counts = append(counts, n)
					most = max(most, n)
				}
				for f, n := range counts {
					if f > 0 && (prev == 0) != (n == 0) && max(prev, n) > 10 {
						t.Errorf("%s seed %#x slot %d walk %d frame %d: the cat pops (%d → %d dots)", lay.name, sh.seed, sh.cv.slot, r, f, prev, n)
					}
					if f > 0 && abs(n-prev) > max(14, most/7) {
						t.Errorf("%s seed %#x slot %d walk %d frame %d: %d → %d dots in a frame (at most %d)", lay.name, sh.seed, sh.cv.slot, r, f, prev, n, most)
					}
					prev = n
				}
			}
		}
	}
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// With the cat there (walking in, sitting, napping, getting up, walking off), Enter still only
// adds light and leaves no trace once it has faded.
func TestEmbersCatEnterLeavesNoTrace(t *testing.T) {
	lay := catLayouts[1]
	for _, sh := range catVariety(catShowings(lay, []uint32{0, 1, 0xC0FFEE}, 20), 3) {
		from, in, out := sh.walks()
		b := sh.beats()
		for _, s := range []float64{lerpF(from, in, 0.6), b.sitAt + 0.5, sh.cv.arrive + 40, sh.cv.arrive + sh.cv.nap + b.turnFrom + 0.5, out + 1} {
			mo, calm := catMotion(sh.seed, sh.start+s), catMotion(sh.seed, sh.start+s)
			mo.Send(SceneEmbers, true)
			calm.Vel = mo.Vel
			for f := range 46 {
				cells, _ := mo.Frame(SceneEmbers, lay.cols, lay.rows, lay.an, nil)
				still, _ := calm.Frame(SceneEmbers, lay.cols, lay.rows, lay.an, nil)
				n := 0
				for i, c := range cells {
					if c != still[i] {
						n++
					}
					if still[i].Bits&^c.Bits != 0 {
						t.Fatalf("seed %#x at %.1f s frame %d: Enter blanked dots", sh.seed, s, f)
					}
				}
				if f == 45 && n != 0 {
					t.Fatalf("seed %#x at %.1f s: %d cells still differ after Enter faded", sh.seed, s, n)
				}
				mo.Advance(SceneEmbers, true, emberFrameAt)
				calm.Advance(SceneEmbers, true, emberFrameAt)
			}
		}
	}
}

// The cat is a pure function of the moment: the same state draws it the same, however the
// clock got there (stepped from long before, or set straight to it).
func TestEmbersCatDeterministic(t *testing.T) {
	lay := catLayouts[0]
	for _, sh := range catVariety(catShowings(lay, []uint32{0, 0xC0FFEE}, 20), 3) {
		from, in, _ := sh.walks()
		stepped := catMotion(sh.seed, sh.start+from-3)
		for range 3*20 + int((in-from)*10) {
			stepped.Advance(SceneEmbers, true, emberFrameAt)
		}
		direct := Motion{Seed: sh.seed, Drift: stepped.Drift}
		a, _ := stepped.Frame(SceneEmbers, lay.cols, lay.rows, lay.an, nil)
		b, _ := direct.Frame(SceneEmbers, lay.cols, lay.rows, lay.an, nil)
		c, _ := direct.Frame(SceneEmbers, lay.cols, lay.rows, lay.an, nil)
		seen := 0
		for i := range a {
			if catMat(a[i].Mat) {
				seen++
			}
			if (catMat(a[i].Mat) || catMat(b[i].Mat)) && a[i] != b[i] || b[i] != c[i] {
				t.Fatalf("seed %#x slot %d: cell %d differs (%v, %v, %v)", sh.seed, sh.cv.slot, i, a[i], b[i], c[i])
			}
		}
		if seen == 0 {
			t.Fatalf("seed %#x slot %d: no cat mid-walk", sh.seed, sh.cv.slot)
		}
	}
}

// TestEmbersCatReplay writes a replay of cat visits (the drift clock stepped to just before
// each, then every tick through it, with typing bursts and Enters) to compare the WebAssembly
// build with native byte for byte, and the plan a node script follows to play the same
// through pixel.wasm.
//
//	DXH_EMBERS_CAT_REPLAY=/tmp/cat-replay/native.bin go test ./internal/pixel -run TestEmbersCatReplay
func TestEmbersCatReplay(t *testing.T) {
	path := os.Getenv("DXH_EMBERS_CAT_REPLAY")
	if path == "" {
		t.Skip("set DXH_EMBERS_CAT_REPLAY=<file> to write the replay")
	}
	type run struct {
		cols, rows int
		seed       uint32
		skip, span int
	}
	var runs []run
	for _, r := range []run{{cols: 120, rows: 40, seed: 1}, {cols: 184, rows: 44, seed: 0xC0FFEE}, {cols: 72, rows: 30, seed: 0x5EED5}} {
		start, cv := catNextVisit(r.seed, 0)
		r.skip = int(start/0.12) - 25
		r.span = int((cv.arrive+cv.nap+cv.leave)/0.12) + 50
		runs = append(runs, r)
	}
	var out []byte
	var plan []string
	for _, r := range runs {
		plan = append(plan, fmt.Sprintf(`{"cols":%d,"rows":%d,"seed":%d,"skip":%d,"span":%d}`, r.cols, r.rows, r.seed, r.skip, r.span))
		mo := Motion{Seed: r.seed}
		for range r.skip {
			mo.Step(SceneEmbers, true)
		}
		seen := 0
		for s := 0; s < r.span; s++ {
			if s%300 < 60 && s%3 != 0 {
				mo.Key(false)
				mo.Key(s%7 == 0)
			}
			if s%173 == 40 {
				mo.Send(SceneEmbers, true)
			}
			mo.Step(SceneEmbers, true)
			if s > 160 && s < r.span-160 && s%2 != 0 {
				continue
			}
			cells, _ := mo.Frame(SceneEmbers, r.cols, r.rows, CenteredAnchor(r.cols, r.rows), nil)
			for _, c := range cells {
				if catMat(c.Mat) {
					seen++
				}
				out = append(out, c.Bits, c.Ink, uint8(c.Mat), uint8(c.Mat>>8))
			}
			caption, figure := mo.Status(SceneEmbers, nil)
			out = append(out, caption+"\t"+figure+"\n"...)
		}
		if seen == 0 {
			t.Errorf("%dx%d seed %#x: the replay never shows the cat", r.cols, r.rows, r.seed)
		}
	}
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".plan.json", []byte("["+strings.Join(plan, ",")+"]"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// BenchmarkEmbersFrameCat times one 20 fps frame at 184×44 beside prose with the cat napping.
func BenchmarkEmbersFrameCat(b *testing.B) {
	lay := catLayouts[0]
	start, cv := catNextVisit(0xC0FFEE, 0)
	mo := catMotion(0xC0FFEE, start+cv.arrive+30)
	b.ResetTimer()
	for range b.N {
		mo.Frame(SceneEmbers, lay.cols, lay.rows, lay.an, nil)
	}
}

// BenchmarkEmbersFrameCatWalking times one frame at 184×44 beside prose with the cat walking in.
func BenchmarkEmbersFrameCatWalking(b *testing.B) {
	lay := catLayouts[0]
	sh := catShowings(lay, []uint32{0xC0FFEE}, 4)[0]
	from, in, _ := sh.walks()
	mo := catMotion(sh.seed, sh.start+lerpF(from, in, 0.7))
	b.ResetTimer()
	for range b.N {
		mo.Frame(SceneEmbers, lay.cols, lay.rows, lay.an, nil)
	}
}

// TestEmbersCatPreviews writes the cat's previews to $DXH_CAT_PREVIEW: arrive.png and
// leave.png (one visit's arrival and departure frame by frame at 4×, cropped on the cat),
// visits_1x.png (several visits at 1× beside prose at 184×44, and at 120×40) and cat.gif (a
// few visits in real time, their naps time-lapsed).
func TestEmbersCatPreviews(t *testing.T) {
	dir := os.Getenv("DXH_CAT_PREVIEW")
	if dir == "" {
		t.Skip("set DXH_CAT_PREVIEW=<dir> to write the cat's previews")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	lay := catLayouts[0]
	all := catShowings(lay, []uint32{0}, 12)
	pick := 0
	if s := os.Getenv("DXH_CAT_PICK"); s != "" {
		fmt.Sscan(s, &pick)
	}
	sh := all[pick]
	frame := color.RGBA{0x30, 0x36, 0x3D, 0xFF}
	// A sheet of frames at 4× (a dot 16 px), each cropped to a box round the cat that follows it.
	sheet := func(name string, sh catShowing, times []float64, per int) {
		const W, H = 18, 8 // cells
		var imgs []*image.RGBA
		for _, s := range times {
			mo := catMotion(sh.seed, sh.start+s)
			cells, _ := mo.Frame(SceneEmbers, lay.cols, lay.rows, lay.an, nil)
			m := sh.moment(s)
			cx, cy := int(m.x)/2, int(m.y-float64(8*m.sc))/4
			if !m.on {
				cx, cy = lay.cols*3/4, lay.rows/2
			}
			r := image.Rect((cx-W/2)*8, (cy-H/2)*16, (cx+W/2)*8, (cy+H/2)*16)
			img := emberZoom(cellsPNG(cells, lay.cols, lay.rows), r, 2)
			b := img.Bounds()
			for x := b.Min.X; x < b.Max.X; x++ {
				img.Set(x, b.Min.Y, frame)
			}
			for y := b.Min.Y; y < b.Max.Y; y++ {
				img.Set(b.Min.X, y, frame)
			}
			imgs = append(imgs, img)
		}
		writePNG(t, dir+"/"+name+".png", emberGrid(imgs, per))
	}
	b := sh.beats()
	var ts []float64
	for s := b.inFrom; s < b.lieFrom+catLieFor; s += (b.lieFrom + catLieFor - b.inFrom) / 30 {
		ts = append(ts, s)
	}
	sheet("arrive", sh, ts, 6)
	ts = ts[:0]
	lv := sh.cv.arrive + sh.cv.nap
	for s := lv + b.riseFrom - 0.5; s < sh.end(); s += (sh.end() - lv - b.riseFrom + 0.5) / 30 {
		ts = append(ts, s)
	}
	sheet("leave", sh, ts, 6)
	// stride.png: consecutive 20 fps frames through a stride, far out and near the fire, each
	// strip cropped to one still box (so a foot that slid would show it), at 4×.
	{
		from, in, _ := sh.walks()
		var strips []*image.RGBA
		for _, at := range []float64{0.3, 0.85} {
			t0 := lerpF(from, in, at)
			m := sh.moment(t0 + 0.6)
			cx, cy := int(m.x)/2, int(m.y-float64(8*m.sc))/4
			r := image.Rect((cx-9)*8, (cy-4)*16, (cx+9)*8, (cy+4)*16)
			var row []*image.RGBA
			for f := 0; f < 24; f++ {
				mo := catMotion(sh.seed, sh.start+t0+float64(f)*0.05)
				cells, _ := mo.Frame(SceneEmbers, lay.cols, lay.rows, lay.an, nil)
				img := emberZoom(cellsPNG(cells, lay.cols, lay.rows), r, 2)
				b := img.Bounds()
				for y := b.Min.Y; y < b.Max.Y; y++ {
					img.Set(b.Min.X, y, frame)
				}
				row = append(row, img)
			}
			strips = append(strips, row...)
		}
		writePNG(t, dir+"/stride.png", emberGrid(strips, 8))
	}
	// Several visits at 1×: far, nearer, sitting, napping, walking off.
	var imgs []*image.RGBA
	shot := func(l catLayout, top, bot int, sh catShowing, s float64) {
		mo := catMotion(sh.seed, sh.start+s)
		cells, _ := mo.Frame(SceneEmbers, l.cols, l.rows, l.an, nil)
		img := emberProse(cells, l.cols, l.rows, top, bot)
		x0 := 0
		if l.cols == 184 {
			x0 = 110 * 8 // the open column beside the prose
		}
		imgs = append(imgs, emberZoom(img, image.Rect(x0, 0, l.cols*8, l.rows*16), 1))
	}
	for li, l := range []catLayout{catLayouts[0], catLayouts[3]} {
		top, bot := 2, 40
		if li == 1 {
			top, bot = 2, 36
		}
		for _, sh := range catVariety(catShowings(l, []uint32{0, 1}, 12), 3) {
			from, in, out := sh.walks()
			b := sh.beats()
			for _, s := range []float64{lerpF(from, in, 0.25), lerpF(from, in, 0.7), b.sitAt + 1, sh.cv.arrive + 30, lerpF(out, sh.end(), 0.5)} {
				shot(l, top, bot, sh, s)
			}
		}
	}
	writePNG(t, dir+"/visits_1x.png", emberGrid(imgs[:15], 5))
	writePNG(t, dir+"/visits_1x_120x40.png", emberGrid(imgs[15:], 5))
	// A few visits in real time (10 fps), cropped to the open column, their naps time-lapsed.
	var frames []*image.Paletted
	for _, sh := range catVariety(all, 3) {
		b := sh.beats()
		lv := sh.cv.arrive + sh.cv.nap
		var times []float64
		for s := b.inFrom - 0.5; s < sh.cv.arrive+3; s += 0.1 {
			times = append(times, s)
		}
		for s := sh.cv.arrive + 3; s < lv+b.riseFrom; s += 3 {
			times = append(times, s)
		}
		for s := lv + b.riseFrom; s < sh.end()+0.5; s += 0.1 {
			times = append(times, s)
		}
		for _, s := range times {
			mo := catMotion(sh.seed, sh.start+s)
			cells, _ := mo.Frame(SceneEmbers, lay.cols, lay.rows, lay.an, nil)
			img := emberProse(cells, lay.cols, lay.rows, 2, 40)
			frames = append(frames, emberPaletted(emberZoom(img, image.Rect(lay.cols*8/2, 0, lay.cols*8, lay.rows*16), 1)))
		}
	}
	f, err := os.Create(dir + "/cat.gif")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	g := &gif.GIF{}
	for _, fr := range frames {
		g.Image = append(g.Image, fr)
		g.Delay = append(g.Delay, 10)
	}
	if err := gif.EncodeAll(f, g); err != nil {
		t.Fatal(err)
	}
}
