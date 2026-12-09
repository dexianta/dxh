package pixel

import "math"

// The physarum scene's simulation: a Jones (2010) agent model on a fixed 128×128 grid that is
// a round Petri dish of agar, independent of the canvas it is drawn on. Everything here is
// integer arithmetic (fixed point where it needs fractions), so the WebAssembly build steps
// exactly as native does.

const (
	phN       = 128 // grid cells a side
	phCells   = phN * phN
	phMid     = phN / 2
	phDishR   = 61  // the dish's radius in cells (a 9 cm dish: ~0.74 mm a cell)
	phDirs    = 64  // headings (5.625° apart)
	phOne     = 256 // fixed point: one cell
	phMaxOats = 9

	// The model (Jones 2010): agents sense the trail at three points phSO cells ahead, phSA
	// to either side, turn by phRA, step one cell and deposit; the trail diffuses (3×3 mean)
	// and decays by a tenth each step. About 9% of the agar is occupied, one agent to a
	// cell. With these angles the network keeps minimising: thin, redundant links lose their
	// agents to their neighbours and fade, approaching a Steiner tree between the food.
	phAgents  = 1100
	phSO      = 7
	phSA      = 8    // 8 × 5.625° = 45°
	phRA      = 8    // 45°
	phDeposit = 1280 // trail laid down per move (Jones's 5, ×256)

	// Scouts: one agent in phScoutEvery leaves the tubes now and then to forage over fresh
	// agar, avoiding its own extracellular slime, then comes back.
	phScoutEvery = 12
	phScoutCycle = 160 // …in a cycle of this many steps…
	phScoutOut   = 50  // …spending this many out on the agar (more while typing)
	phScoutDep   = 120 // the faint trail a scout leaves

	phOatEmit     = 1280 // trail an oat's surface adds per cell each step
	phAttrRange   = 38   // the oats' attractant reaches this far (cells)…
	phAttrAmp     = 400  // …this strong at a flake…
	phAttrReached = 128  // …and half as strong (×256) once a tube has reached it
	phNetLevel    = 1000 // smoothed trail that counts as part of the network
)

var (
	phDX, phDY [phDirs]int32 // unit step per heading, ×256
	phCos      [256]int32    // a cosine table, ×256
	phDish     [phCells]bool // cells inside the dish
)

func init() {
	for h := 0; h < phDirs; h++ {
		a := float64(h) * 2 * math.Pi / phDirs
		phDX[h] = int32(math.Round(math.Cos(a) * phOne))
		phDY[h] = int32(math.Round(math.Sin(a) * phOne))
	}
	for i := range phCos {
		phCos[i] = int32(math.Round(math.Cos(float64(i)*2*math.Pi/256) * 256))
	}
	for y := 0; y < phN; y++ {
		for x := 0; x < phN; x++ {
			dx, dy := x-phMid, y-phMid
			phDish[y*phN+x] = dx*dx+dy*dy <= phDishR*phDishR
		}
	}
}

// phHash is a small integer hash: the scene's only source of randomness.
func phHash(a, b uint32) uint32 {
	h := a*0x9E3779B1 ^ b*0x85EBCA77 ^ 0x27D4EB2F
	h ^= h >> 15
	h *= 0x2C1B3C6D
	h ^= h >> 12
	h *= 0x297A2D39
	h ^= h >> 15
	return h
}

// phOat is an oat flake on the agar: an irregular oval that feeds the plasmodium until it is
// used up, then lingers as a pale husk.
type phOat struct {
	used    bool
	x, y    int32 // centre (cells)
	r       int32 // radius (cells)
	food    int32 // nutrient left
	full    int32 // nutrient it started with
	born    int   // step it appeared
	spent   int   // step it ran out (0 while it lasts)
	reached int   // step the network first engulfed it (0 until then)
	dropped bool  // dropped with Enter
	shape   uint32
}

func (o *phOat) live() bool { return o.used && o.spent == 0 }

// covers reports whether cell (x, y) lies on the flake.
func (o *phOat) covers(x, y int32) bool {
	dx, dy := x-o.x, y-o.y
	return dx*dx+dy*dy <= o.r*o.r
}

type physarumSim struct {
	step  int
	seed  uint32
	t     []int32  // the trail map the agents lay down and sense
	tmp   []int32  // diffusion scratch
	attr  []int32  // the oats' attractant, diffusing far through the agar
	disp  []int32  // the trail smoothed over ~8 s: what is drawn
	fan   []int32  // fine threads the scouts at the foraging front have just drawn out
	slime []uint16 // where the plasmodium has been: rises while it is there, fades after
	dist  []int32  // distance along the network from the pacemaker (cells ×16), eased
	occ   []bool   // a cell holds an agent

	ax, ay  []int32 // agents: position (×256) and heading
	ah      []uint8
	eager   int  // 0..256: how keen it is to forage (typing)
	acc     int  // fractional model steps owed (×256)
	warming bool // growing the dish before it is first shown: no need to survey it yet

	oats    [phMaxOats]phOat
	nextOat int // step a new flake may appear
	drops   int // oats dropped with Enter
	pace    int // the oat whose surroundings set the streaming's rhythm

	wave   int   // shuttle-streaming phase (ticks, wraps at phWavePeriod)
	reach  int32 // how far the network reaches from the pacemaker (cells ×16), eased
	linked int   // oats joined into the network, refreshed now and then
	queue  []int32
}

func newPhysarumSim(seed uint32) *physarumSim {
	s := &physarumSim{
		seed:  seed,
		t:     make([]int32, phCells),
		tmp:   make([]int32, phCells),
		attr:  make([]int32, phCells),
		disp:  make([]int32, phCells),
		fan:   make([]int32, phCells),
		slime: make([]uint16, phCells),
		dist:  make([]int32, phCells),
		occ:   make([]bool, phCells),
		ax:    make([]int32, phAgents),
		ay:    make([]int32, phAgents),
		ah:    make([]uint8, phAgents),
		queue: make([]int32, 0, phCells),
	}
	for i := range s.dist {
		s.dist[i] = -1
	}
	return s
}

func (s *physarumSim) h(a int, salt uint32) uint32 { return phHash(uint32(a), salt^s.seed) }

// sense reads trail plus attractant at a point, or -1 off the agar (the dish wall).
func (s *physarumSim) sense(x, y int32) int32 {
	cx, cy := x>>8, y>>8
	if cx < 0 || cy < 0 || cx >= phN || cy >= phN {
		return -1
	}
	i := int(cy)*phN + int(cx)
	if !phDish[i] {
		return -1
	}
	return s.t[i] + s.attr[i]
}

// stepOnce is one step of the model: every agent senses ahead, turns, moves and deposits;
// the oats feed in; the trail diffuses and decays.
// exploring reports whether agent i is out scouting this step: every sixth agent now and then
// leaves the tubes for a while to forage over fresh agar, then comes back.
func (s *physarumSim) exploring(i int) bool {
	if i%phScoutEvery != 0 {
		return false
	}
	return (s.step+i*53)%phScoutCycle < phScoutOut+s.eager*phScoutOut/256
}

// senseOut is what a scout weighs up: food's attractant, a little of the trail, and the
// extracellular slime the plasmodium leaves behind, which it avoids (it forages where it
// hasn't been).
func (s *physarumSim) senseOut(x, y int32) int32 {
	cx, cy := x>>8, y>>8
	if cx < 0 || cy < 0 || cx >= phN || cy >= phN {
		return -1 << 20
	}
	i := int(cy)*phN + int(cx)
	if !phDish[i] {
		return -1 << 20
	}
	return s.attr[i] + s.t[i]/8 - int32(s.slime[i])/3
}

// stepOnce is one step of the model: every agent senses ahead, turns, moves and deposits;
// the oats feed in; the trail diffuses and decays.
func (s *physarumSim) stepOnce() {
	s.step++
	n := uint32(s.step)
	off := int(s.h(s.step, 77) % uint32(phAgents))
	for k := 0; k < phAgents; k++ {
		i := (k*1013 + off) % phAgents // a fresh order every step
		x, y, h := s.ax[i], s.ay[i], int(s.ah[i])
		r := phHash(uint32(i)^s.seed, n)
		out := s.exploring(i)
		hl, hr := (h+phDirs-phSA)%phDirs, (h+phSA)%phDirs
		var f, fl, fr int32
		if out {
			f = s.senseOut(x+phDX[h]*phSO, y+phDY[h]*phSO)
			fl = s.senseOut(x+phDX[hl]*phSO, y+phDY[hl]*phSO)
			fr = s.senseOut(x+phDX[hr]*phSO, y+phDY[hr]*phSO)
		} else {
			f = s.sense(x+phDX[h]*phSO, y+phDY[h]*phSO)
			fl = s.sense(x+phDX[hl]*phSO, y+phDY[hl]*phSO)
			fr = s.sense(x+phDX[hr]*phSO, y+phDY[hr]*phSO)
		}
		switch {
		case f > fl && f > fr:
		case f < fl && f < fr:
			if r&1 == 0 {
				h = (h + phRA) % phDirs
			} else {
				h = (h + phDirs - phRA) % phDirs
			}
		case fl < fr:
			h = (h + phRA) % phDirs
		case fr < fl:
			h = (h + phDirs - phRA) % phDirs
		}
		if out && r&0x700 == 0 { // scouts wander a little
			h = (h + phDirs + int(r>>16)%5 - 2) % phDirs
		}
		nx, ny := x+phDX[h], y+phDY[h]
		cx, cy := nx>>8, ny>>8
		moved := false
		ni := 0
		if cx >= 0 && cy >= 0 && cx < phN && cy < phN {
			ni = int(cy)*phN + int(cx)
			oi := int(y>>8)*phN + int(x>>8)
			if phDish[ni] && (ni == oi || !s.occ[ni]) {
				s.occ[oi] = false
				s.occ[ni] = true
				moved = true
			}
		}
		switch {
		case moved && out:
			s.ax[i], s.ay[i] = nx, ny
			s.fan[ni] = min(s.fan[ni]+1024, 4096)
			s.t[ni] += phScoutDep
		case moved:
			s.ax[i], s.ay[i] = nx, ny
			s.t[ni] += phDeposit
		default:
			h = int(r>>8) % phDirs // blocked: face a random new way
		}
		s.ah[i] = uint8(h)
	}
	s.feed()
	s.diffuse()
	for i := range s.disp {
		s.fan[i] -= (s.fan[i] + 15) >> 4
		sl := s.slime[i]
		switch {
		case s.t[i] > phNetLevel/2:
			s.slime[i] = min(sl+24, 4095)
		case sl > 0:
			s.slime[i] = sl - 1
		}
	}
	if s.step%8 == 0 && !s.warming {
		s.survey()
	}
	if s.step%16 == 0 {
		s.spreadAttractant()
	}
}

// settle eases the drawn trail towards the live one: once a tick, so the picture glides
// between model steps.
func (s *physarumSim) settle() {
	for i := range s.disp {
		s.disp[i] += (s.t[i] - s.disp[i]) >> 6
	}
}

// feed: each live oat seeps nutrient into the trail and loads the agents on it; the agents on
// it eat it up.
func (s *physarumSim) feed() {
	for k := range s.oats {
		o := &s.oats[k]
		if !o.live() {
			continue
		}
		eaters := int32(0)
		for y := o.y - o.r; y <= o.y+o.r; y++ {
			for x := o.x - o.r; x <= o.x+o.r; x++ {
				if o.covers(x, y) {
					i := int(y)*phN + int(x)
					s.t[i] += phOatEmit
					if s.occ[i] {
						eaters++
					}
				}
			}
		}
		o.food -= min(eaters, phOatBite)
		if o.food <= 0 {
			o.food, o.spent = 0, s.step
		}
	}
}

// diffuse is Jones's 3×3 mean filter with a 10% decay: each cell becomes a tenth of its 3×3
// neighbourhood's sum. Off the agar stays empty.
func (s *physarumSim) diffuse() {
	t, tmp := s.t, s.tmp
	for y := 0; y < phN; y++ {
		row := y * phN
		for x := 0; x < phN; x++ {
			l, r := t[row+max(x-1, 0)], t[row+min(x+1, phN-1)]
			tmp[row+x] = l + t[row+x] + r
		}
	}
	for y := 0; y < phN; y++ {
		up, dn := max(y-1, 0)*phN, min(y+1, phN-1)*phN
		row := y * phN
		for x := 0; x < phN; x++ {
			i := row + x
			if !phDish[i] {
				t[i] = 0
				continue
			}
			t[i] = (tmp[up+x] + tmp[i] + tmp[dn+x]) / 10
		}
	}
}

// spreadAttractant lays out the oats' chemoattractant: strongest at a flake, fading smoothly
// over phAttrRange cells. Flakes the network hasn't reached yet call loudest.
func (s *physarumSim) spreadAttractant() {
	for i := range s.attr {
		s.attr[i] = 0
	}
	const r2 = phAttrRange * phAttrRange
	for k := range s.oats {
		o := &s.oats[k]
		if !o.live() {
			continue
		}
		amp := int64(phAttrAmp)
		if o.reached != 0 {
			amp = amp * int64(phAttrReached) / 256
		}
		for y := max(o.y-phAttrRange, 0); y <= min(o.y+phAttrRange, phN-1); y++ {
			for x := max(o.x-phAttrRange, 0); x <= min(o.x+phAttrRange, phN-1); x++ {
				dx, dy := int64(x-o.x), int64(y-o.y)
				d2 := dx*dx + dy*dy
				if d2 >= r2 {
					continue
				}
				f := r2 - d2 // (1 − d²/L²)² × L⁴
				s.attr[int(y)*phN+int(x)] += int32(amp * f / r2 * f / r2)
			}
		}
	}
}

// survey walks the network out from the pacemaker oat: the distance along it (which sets
// where the streaming pulse is) and which oats it links.
func (s *physarumSim) survey() {
	// The pacemaker: the oldest live oat the network has reached (the oldest of all while
	// none has been).
	if p := &s.oats[s.pace]; !p.live() || p.reached == 0 {
		best := -1
		for k := range s.oats {
			o := &s.oats[k]
			if !o.live() {
				continue
			}
			if b := &s.oats[max(best, 0)]; best < 0 || (o.reached != 0) != (b.reached != 0) && o.reached != 0 ||
				(o.reached != 0) == (b.reached != 0) && o.born < b.born {
				best = k
			}
		}
		if best >= 0 {
			s.pace = best
		}
	}
	// Breadth-first along the network from the pacemaker.
	p := &s.oats[s.pace]
	if !p.used {
		return
	}
	const unseen = int32(1 << 30)
	raw := s.tmp // the trail's scratch is free between steps
	for i := range raw {
		raw[i] = unseen
	}
	q := s.queue[:0]
	start := int32(int(p.y)*phN + int(p.x))
	raw[start] = 0
	q = append(q, start)
	for head := 0; head < len(q); head++ {
		i := q[head]
		x, y := int(i)%phN, int(i)/phN
		for _, d := range [8][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}, {1, 1}, {1, -1}, {-1, 1}, {-1, -1}} {
			nx, ny := x+d[0], y+d[1]
			if nx < 0 || ny < 0 || nx >= phN || ny >= phN {
				continue
			}
			j := int32(ny*phN + nx)
			if raw[j] != unseen || s.disp[j] < phNetLevel*6/10 {
				continue
			}
			raw[j] = raw[i] + 16
			q = append(q, j)
		}
	}
	s.queue = q
	linked := 0
	for k := range s.oats {
		o := &s.oats[k]
		if o.live() && raw[int(o.y)*phN+int(o.x)] != unseen {
			linked++
			if o.reached == 0 { // a tube has reached it
				o.reached = s.step
			}
		}
	}
	s.linked = linked
	far := int32(0)
	for i := range raw {
		if raw[i] != unseen {
			far = max(far, raw[i])
		}
	}
	if s.reach == 0 {
		s.reach = far
	}
	s.reach += (far - s.reach) / 4
	// Ease the drawn distance towards the new one, so a link appearing or breaking doesn't
	// make the pulse jump.
	for i := range raw {
		switch {
		case raw[i] == unseen:
			s.dist[i] = -1
		case s.dist[i] < 0:
			s.dist[i] = raw[i]
		default:
			s.dist[i] += max(-32, min(32, raw[i]-s.dist[i]))
		}
	}
}

// --- oats -------------------------------------------------------------------------------

const (
	phOatReach   = 50    // flakes lie within this many cells of the dish's centre
	phOatApart   = 22    // and at least this far from each other
	phOatFood    = 16000 // nutrient in a flake (agent-steps of feeding)…
	phOatFoodVar = 8000
	phOatBite    = 16 // …eaten at most this fast
)

// oatSpotOK reports whether a flake fits at (x, y): on the agar, clear of the others.
func (s *physarumSim) oatSpotOK(x, y int32, skip int) bool {
	dx, dy := x-phMid, y-phMid
	if dx*dx+dy*dy > phOatReach*phOatReach {
		return false
	}
	for k := range s.oats {
		o := &s.oats[k]
		if k == skip || !o.used {
			continue
		}
		ex, ey := x-o.x, y-o.y
		if ex*ex+ey*ey < phOatApart*phOatApart {
			return false
		}
	}
	return true
}

// netGap is how far (x, y) is from the nearest bit of network, up to limit cells.
func (s *physarumSim) netGap(x, y, limit int32) int32 {
	best := limit
	for yy := max(y-limit, 0); yy <= min(y+limit, phN-1); yy++ {
		for xx := max(x-limit, 0); xx <= min(x+limit, phN-1); xx++ {
			if s.disp[int(yy)*phN+int(xx)] < phNetLevel {
				continue
			}
			dx, dy := xx-x, yy-y
			if d := isqrt(dx*dx + dy*dy); d < best {
				best = d
			}
		}
	}
	return best
}

func isqrt(v int32) int32 {
	if v <= 0 {
		return 0
	}
	r := int32(math.Sqrt(float64(v)))
	for r*r > v {
		r--
	}
	for (r+1)*(r+1) <= v {
		r++
	}
	return r
}

// placeOat puts a new flake in slot k. Natural ones land on open agar a little way from the
// network, so it has to reach out for them; dropped ones land where Enter's seed says.
func (s *physarumSim) placeOat(k int, dropped bool, seed uint32) {
	salt := uint32(s.step)*131 + uint32(k)*7 + 501
	if dropped {
		salt = seed*977 + uint32(s.drops)*7919 + 9001
	}
	var bx, by int32
	bestScore := int32(-1)
	for try := 0; try < 24; try++ {
		a := s.h(try, salt)
		x := int32(a%uint32(2*phOatReach+1)) + phMid - phOatReach
		y := int32((a>>12)%uint32(2*phOatReach+1)) + phMid - phOatReach
		if !s.oatSpotOK(x, y, k) {
			continue
		}
		score := int32(1)
		if s.step == 0 { // setting out the first flakes: one near the middle, the rest spread
			dx, dy := x-phMid, y-phMid
			score = 2500 - dx*dx - dy*dy
			if k > 0 {
				score = 900
				for j := range s.oats {
					if o := &s.oats[j]; o.used && j != k {
						ex, ey := x-o.x, y-o.y
						score = min(score, ex*ex+ey*ey)
					}
				}
			}
		} else {
			// Best a short reach from the network: in view of it, but off it, so you can
			// watch it reach out.
			want := int32(20)
			if dropped {
				want = 20
			}
			score = 40 - absInt32(s.netGap(x, y, 34)-want)
		}
		if score > bestScore {
			bestScore, bx, by = score, x, y
		}
	}
	if bestScore < 0 { // nowhere clear: the dish is crowded, so anywhere on the agar
		a := s.h(k, salt+1)
		bx = int32(a%uint32(phOatReach)) + phMid - phOatReach/2
		by = int32((a>>12)%uint32(phOatReach)) + phMid - phOatReach/2
	}
	full := int32(phOatFood + int(s.h(k, salt+2)%phOatFoodVar))
	s.oats[k] = phOat{used: true, x: bx, y: by, r: 3, food: full, full: full,
		born: s.step, dropped: dropped, shape: s.h(k, salt+4)}
	s.spreadAttractant()
}

func absInt32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// dropOat is Enter: a fresh flake on the agar. With the dish full, the most eaten flake
// makes way.
func (s *physarumSim) dropOat(seed uint32) {
	slot := -1
	for k := range s.oats {
		if !s.oats[k].used {
			slot = k
			break
		}
	}
	if slot < 0 { // a husk, then the most eaten live flake (never the pacemaker)
		for k := range s.oats {
			o := &s.oats[k]
			if k == s.pace {
				continue
			}
			if slot < 0 || (!o.live() && s.oats[slot].live()) ||
				(o.live() == s.oats[slot].live() && o.food < s.oats[slot].food) {
				slot = k
			}
		}
	}
	s.oats[slot].used = false
	s.placeOat(slot, true, seed)
}

// tend clears away old husks and sets out a new flake when the dish runs low.
func (s *physarumSim) tend() {
	live := 0
	for k := range s.oats {
		o := &s.oats[k]
		if o.used && o.spent != 0 && s.step-o.spent > phHuskSteps {
			o.used = false
		}
		if o.live() {
			live++
		}
	}
	if live >= phOatsWanted || s.step < s.nextOat {
		return
	}
	for k := range s.oats {
		if !s.oats[k].used {
			s.placeOat(k, false, 0)
			s.nextOat = s.step + 40 + int(s.h(s.step, 51)%120)
			return
		}
	}
}
