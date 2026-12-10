package pixel

// ---------------------------------------------------------------------------------------
// /pixel physarum: a slime mould builds a network between oat flakes. Seen from above, a 9 cm
// Petri dish of plain agar: the bright yellow plasmodium of Physarum polycephalum has spread
// into a network of tubes joining the oat flakes it feeds on. Main tubes are thick and bright
// along their crowns; thin ones fade to ochre; fine lemon threads fan out where it forages
// over fresh agar; links it has abandoned leave a faint olive trace of slime. Every half
// minute or so a swell of brighter plasmodium rides out along the tubes and back (shuttle
// streaming). Flakes get eaten and new ones appear, so the network keeps reorganising. Typing
// quickens it (the time-lapse runs several times faster); Enter drops a fresh flake on open
// agar and the network reaches out to it. The readout tells you whether it is reaching for a
// flake, linking flakes up, or which way the cytoplasm is streaming.
//
// What it gets right:
//   - The organism and the setting: the plasmodium is yellow; in the lab it is grown on
//     non-nutrient agar and fed rolled oats. Dish and flakes are to scale (flakes ~5 mm).
//   - The core is Jones's multi-agent approximation of Physarum ("The emergence and dynamical
//     evolution of complex transport networks from simple low-level behaviours", 2010;
//     arXiv:1503.06579): each agent is a particle of plasmodium that senses a chemical trail at
//     three points ahead (7 cells out, 45° either side), turns 45° towards the strongest,
//     steps forward if the cell ahead is free (one agent per cell; if not, it deposits
//     nothing and faces a random new way) and deposits trail; the trail diffuses (a 3×3 mean
//     filter) and decays by a tenth each step, and food sources feed into it. From these
//     local rules a network of tubes condenses and then keeps minimising: thin, redundant
//     links lose their agents and fade, and the network approaches a short tree joining the
//     food, keeping a few loops — what the real organism does in Nakagaki's and Tero's
//     experiments (Tero et al. 2010, Science: oat flakes laid out like the cities around
//     Tokyo were joined by a network comparable to the rail system's in cost, efficiency and
//     fault tolerance).
//   - Chemotaxis: the plasmodium grows towards food it has not yet touched, drawn by
//     attractants diffusing from it through the agar.
//   - Externalised memory (Reid et al. 2012, PNAS): the plasmodium leaves extracellular slime
//     where it has been and, when foraging, avoids it; old trails stay visible as that trace.
//   - Shuttle streaming: cytoplasm flows back and forth through the tubes, reversing with a
//     period of about 100 s, pumped by contractions that sweep across the network as a
//     peristaltic wave (Alim et al. 2013, PNAS). The swell rides out from the oldest flake
//     and back, and the readout follows its direction.
//
// Liberties: it is a time-lapse, a couple of hundred times real speed at rest — a network
// that takes hours to form here takes a minute or two, and flakes run out in minutes. The
// streaming cycle (~38 s) is sped up much less, about 2.5×, so it reads as a calm pulse
// rather than a flicker; it is drawn as one band, a simplification of the network-wide wave,
// and it does not move the agents. Two additions to Jones's model are mine: the flakes'
// attractant is a fixed long-range gradient (the trail map alone reaches only a few cells),
// and a share of the agents take turns as scouts that forage over fresh agar, avoiding the
// slime trace, and are drawn as fine threads — a stand-in for the real fan-shaped foraging
// sheet. Tube width follows the trail's strength, not Tero's flux–conductance law (Jones's
// model has no flux); the population is fixed, where a fed plasmodium would grow; and new
// flakes appear on their own.
//
// The simulation (bio_physarum_sim.go) lives on a fixed grid and is all integer arithmetic,
// so the browser build steps exactly as native does; bio_physarum_draw.go maps it onto a
// dish fitted to the open area.

const (
	physarumToast    = "✦ physarum · typing quickens its growth · Enter drops an oat flake for it to find"
	physarumAnimated = true // the streaming pulse and the trail move every tick

	phWarmup     = 240 // steps a fresh dish has already grown when it is first shown
	phWavePeriod = 320 // ticks per shuttle-streaming cycle (~38 s)
	phOatsWanted = 5   // flakes the dish keeps (more while dropped ones last)
	phHuskSteps  = 700 // steps a used-up flake lingers as a husk
	phIdleRate   = 100 // model steps a tick at rest (×256)…
	phTypingRate = 640 // …and typing flat out
)

type physarumBio struct {
	sim  *physarumSim
	seed uint32 // the showing the dish was set up for
}

// ensure sets the dish up the first time it is needed — by draw, readout, advance or Enter,
// whichever comes first — already grown into a network. It is the same dish every time for a
// showing, so a frame drawn before the first tick and the one after it match; each showing
// (seed) lays its oat flakes out in its own places and grows its own network between them
// (seed 0 is the classic dish).
func (s *physarumBio) ensure(st ambientState) *physarumSim {
	if s.sim == nil || s.seed != st.seed {
		s.sim, s.seed = newPhysarumDish(st.mix(0x5EED)), st.seed
	}
	return s.sim
}

func newPhysarumDish(seed uint32) *physarumSim {
	sim := newPhysarumSim(seed)
	for k := 0; k < phOatsWanted+1; k++ {
		sim.placeOat(k, false, 0)
		o := &sim.oats[k]
		// Partly eaten already, by different amounts, so they don't all run out together.
		o.food = o.full * int32(min(100, 18+k*15+int(sim.h(k, 31)%10))) / 100
	}
	sim.seedNetwork()
	sim.spreadAttractant()
	sim.nextOat = phWarmup + 100
	sim.warming = true
	for k := 0; k < phWarmup; k++ {
		sim.stepOnce()
		sim.tend()
		sim.settle()
	}
	sim.warming = false
	sim.survey()
	return sim
}

// seedNetwork lays the agents out along a network it has, as it were, already grown: a
// spanning tree of the flakes plus two shortcuts making loops, each link a gentle curve, and
// sets down a faint history of slime where it explored before. The warm-up then turns these
// rough paths into tubes. (Grown from a random scatter, the first frame would still be the
// early mesh, which takes the model minutes to prune.)
func (sim *physarumSim) seedNetwork() {
	var oats []*phOat
	for k := range sim.oats {
		if sim.oats[k].used {
			oats = append(oats, &sim.oats[k])
		}
	}
	d2 := func(a, b *phOat) int32 {
		dx, dy := a.x-b.x, a.y-b.y
		return dx*dx + dy*dy
	}
	// Prim's spanning tree, then the two shortest links not in it.
	type link struct{ a, b int }
	var links []link
	in := make([]bool, len(oats))
	in[0] = true
	for n := 1; n < len(oats); n++ {
		best := link{-1, -1}
		for i := range oats {
			for j := range oats {
				if in[i] && !in[j] && (best.a < 0 || d2(oats[i], oats[j]) < d2(oats[best.a], oats[best.b])) {
					best = link{i, j}
				}
			}
		}
		in[best.b] = true
		links = append(links, best)
	}
	for e := 0; e < 2; e++ { // shortcuts: the shortest links not yet made
		extra := link{-1, -1}
		for i := range oats {
			for j := i + 1; j < len(oats); j++ {
				used := false
				for _, l := range links {
					if (l.a == i && l.b == j) || (l.a == j && l.b == i) {
						used = true
					}
				}
				if !used && (extra.a < 0 || d2(oats[i], oats[j]) < d2(oats[extra.a], oats[extra.b])) {
					extra = link{i, j}
				}
			}
		}
		if extra.a >= 0 {
			links = append(links, extra)
		}
	}
	var length int32
	for _, l := range links {
		length += isqrt(d2(oats[l.a], oats[l.b]))
	}
	// Agents spread along the links in proportion to their length, a few cells across.
	i := 0
	for li, l := range links {
		a, b := oats[l.a], oats[l.b]
		n := phAgents * int(isqrt(d2(a, b))) / int(max(1, length))
		if li == len(links)-1 {
			n = phAgents - i
		}
		bend := int32(sim.h(li, 61)%21) - 10 // the curve's sideways bow (cells)
		for k := 0; k < n && i < phAgents; k++ {
			for try := uint32(0); try < 40; try++ {
				u := int32(sim.h(i, 62+try*5) % 256)      // along the link, ×256
				w := int32(sim.h(i, 63+try*5)%1281) - 640 // across it, ×256
				bow := bend * 4 * u * (256 - u) / 65536   // a parabola: 0 at the ends
				ex, ey := b.x-a.x, b.y-a.y
				l := max(1, isqrt(ex*ex+ey*ey))
				x := a.x*phOne + ex*u + (-ey*(bow*phOne+w))/l + 128
				y := a.y*phOne + ey*u + (ex*(bow*phOne+w))/l + 128
				c := int(y>>8)*phN + int(x>>8)
				if x < 0 || y < 0 || x >= phN*phOne || y >= phN*phOne || !phDish[c] || sim.occ[c] {
					continue
				}
				h := int(sim.h(i, 64) % phDirs)
				sim.ax[i], sim.ay[i], sim.ah[i] = x, y, uint8(h)
				sim.occ[c] = true
				break
			}
			i++
		}
	}
	for ; i < phAgents; i++ { // any left over (crowded links): anywhere on the agar
		for try := uint32(0); ; try++ {
			x := int32(sim.h(i, 41+try*7) % (phN * phOne))
			y := int32(sim.h(i, 42+try*7) % (phN * phOne))
			c := int(y>>8)*phN + int(x>>8)
			if phDish[c] && !sim.occ[c] {
				sim.ax[i], sim.ay[i], sim.ah[i] = x, y, uint8(sim.h(i, 43)%phDirs)
				sim.occ[c] = true
				break
			}
		}
	}
	// Slime from earlier wanderings: patchy, over the middle of the dish.
	for y := 0; y < phN; y++ {
		for x := 0; x < phN; x++ {
			i := y*phN + x
			dx, dy := x-phMid, y-phMid
			if !phDish[i] || dx*dx+dy*dy > 52*52 {
				continue
			}
			v := int(phHash(uint32(x/6)*977+uint32(y/6), sim.seed^0x51)%1000) +
				int(phHash(uint32((x+3)/6)*977+uint32((y+3)/6), sim.seed^0x52)%1000)
			if v > 1100 {
				sim.slime[i] = uint16(min(4095, (v-1100)*5))
			}
		}
	}
}

// phDrive is the throttle in 64ths: coarse steps, so the model's integer arithmetic never
// depends on the last bit of a float.
func phDrive(st ambientState) int { return int(st.energy()*64 + 0.5) }

// phRate is how many model steps a tick runs (×256): a slow time-lapse at rest, several times
// quicker while you type.
func phRate(st ambientState) int { return phIdleRate + phDrive(st)*(phTypingRate-phIdleRate)/64 }

func (s *physarumBio) advance(st ambientState, tick int) {
	sim := s.ensure(st)
	sim.eager = phDrive(st) * 4
	sim.acc += phRate(st)
	for ; sim.acc >= 256; sim.acc -= 256 {
		sim.stepOnce()
		sim.tend()
	}
	sim.settle()
	sim.wave = (sim.wave + 1) % phWavePeriod
}

func (s *physarumBio) send(st ambientState, tick int) {
	sim := s.ensure(st)
	sim.drops++
	// Where it lands: Enter's own spot, different again in another showing.
	sim.dropOat(st.mix(uint32(int(wrapModF(st.eventPos, 1<<20)))))
}

func (s *physarumBio) readout(st ambientState, tick int) string {
	return phReadout(s.ensure(st))
}

func (s *physarumBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawPhysarum(c, an, s.ensure(st), st)
}
