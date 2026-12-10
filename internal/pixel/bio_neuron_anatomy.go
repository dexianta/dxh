package pixel

import "math"

// The neuron's anatomy, grown once per canvas size and open area and then only lit up: a
// pyramidal cell (a triangular soma, an apical dendrite climbing to a tuft, basal dendrites
// around it, spines on the thin branches), its axon (hillock, initial segment, myelinated
// internodes between nodes of Ranvier, unmyelinated terminal branches ending in boutons),
// the spiny dendrite and soma of the next neuron across the synaptic clefts, an
// oligodendrocyte reaching out to the myelin it made, and faint out-of-focus neurites behind.
//
// Everything is laid out in the open area's own box: the soma high on the left, the axon
// curving down and across to the synapses on the right, the oscilloscope low on the left.

// nPt is a point on a neurite and its radius there (dots).
type nPt struct{ x, y, r float64 }

// nBranch is one stretch of neurite between forks.
type nBranch struct {
	pts      []nPt
	depth    int
	parent   int // branch it forks from (-1: the soma)
	parentAt int // index in the parent's pts where it forks
}

// nSpine is a dendritic spine: a neck from (x, y) along (dx, dy) ending in a head.
type nSpine struct {
	x, y, dx, dy, length float64
}

// nBouton is a synaptic bouton facing a spine of the next neuron across the cleft.
type nBouton struct {
	x, y, r  float64 // the bouton
	nx, ny   float64 // unit vector from the bouton towards the spine
	hx, hy   float64 // the spine head it faces
	hr       float64 // spine head radius
	baseX    float64 // where the spine leaves the next neuron's dendrite
	baseY    float64
	postFrom int // index on the post dendrite's path where the spine sits
}

type neuronGeom struct {
	cw, ch int
	an     spaceAnchor
	seed   uint32 // the showing's seed: the dendrites' branching and spines differ with it

	u                   float64    // scale: 1 at a ~120×140-dot open area
	reach               [4]float64 // bounds the growing neurites keep inside (x0, y0, x1, y1)
	bx0, by0, bw, bh    float64    // the open box
	top, bottom         float64    // the chat area (texture spans it)
	somaX, somaY, somaR float64
	apex                float64 // the soma's apex (apical dendrite) direction

	dend   []nBranch // the neuron's dendritic tree
	spines []nSpine
	tips   [][]nPt // from each dendrite tip back to the soma (where inputs travel)

	axon    []nPt // from the hillock to the end of the preterminal, one dot apart
	aisFrom int   // the axon initial segment, unmyelinated, where spikes start
	aisTo   int
	sites   []int    // where the spike regenerates: the initial segment, then each node
	myelin  [][2]int // internodes [from, to) along the axon
	termTo  int      // end of the preterminal (the branching point)

	terms   [][]nPt // terminal branches, preterminal end → bouton
	boutons []nBouton

	post       []nBranch // the next neuron's dendrites
	postSpines []nSpine
	postX      float64
	postY      float64
	postR      float64

	glia     nPt     // an oligodendrocyte's body
	gliaArms [][]nPt // its processes, each ending on an internode
	// the sheaths it makes on other axons nearby: centre and the axon's direction
	gliaSheaths [][4]float64

	neurites [][]nPt // faint out-of-focus neurites behind everything
	specks   [][2]int

	scopeX, scopeY, scopeW, scopeH int
}

func (g *neuronGeom) matches(c *dotCanvas, an spaceAnchor, seed uint32) bool {
	return g != nil && g.cw == c.w && g.ch == c.h && g.an == an && g.seed == seed
}

// at maps the open box's unit coordinates to dots.
func (g *neuronGeom) at(u, v float64) (float64, float64) {
	return g.bx0 + float64(u*g.bw), g.by0 + float64(v*g.bh)
}

func buildNeuronGeom(c *dotCanvas, an spaceAnchor, seed uint32) *neuronGeom {
	g := &neuronGeom{cw: c.w, ch: c.h, an: an, seed: seed}
	w, h := float64(c.w), float64(c.h)
	g.top, g.bottom = math.Max(0, an.chatTop), math.Min(h, an.chatBottom)
	x0, x1 := math.Max(0, an.cx-an.r), math.Min(w, an.cx+an.r)
	y0, y1 := math.Max(0, an.top), math.Min(h, an.bottom)
	if x1-x0 < 40 {
		x0, x1 = 0, w
	}
	if y1-y0 < 40 {
		y0, y1 = g.top, g.bottom
	}
	const pad = 3
	g.bx0, g.by0, g.bw, g.bh = x0+pad, y0+pad, math.Max(20, x1-x0-2*pad), math.Max(20, y1-y0-2*pad)
	g.u = clampF(math.Min(g.bw/120, g.bh/140), 0.7, 1.6)
	u := g.u

	g.buildBackground(c)
	g.buildScope()

	// The soma: a rounded pyramid, apex up, the axon leaving from its base.
	g.somaX, g.somaY = g.at(0.30, 0.29)
	g.somaR = 7.2 * u
	g.apex = -math.Pi/2 - 0.12
	g.buildDendrites()
	g.buildAxon()
	g.buildPost(c)
	g.buildTerminals()
	g.buildGlia()
	return g
}

// somaEdge is the soma's radius towards angle a: a soft triangle, apex towards the apical
// dendrite, the two basal corners below.
func (g *neuronGeom) somaEdge(a float64) float64 {
	d := a - g.apex
	ap := math.Max(0, math.Cos(d))
	return g.somaR * (1 + 0.16*math.Cos(3*d) + 0.32*ap*ap*ap*ap)
}

// --- dendrites -------------------------------------------------------------------------

// grow lays down one branch and, recursively, its children. heading is the direction the
// branch keeps returning to as it meanders.
func (g *neuronGeom) grow(tree *[]nBranch, spines *[]nSpine, x, y, ang, length, r0, r1 float64,
	depth, maxDepth int, salt uint32, parent, parentAt int, spiny bool) {
	n := max(2, int(length))
	heading := ang
	curl := (hash01(int(salt), 3101) - 0.5) * 0.03
	pts := make([]nPt, 0, n+1)
	for i := 0; i <= n; i++ {
		f := float64(i) / float64(n)
		pts = append(pts, nPt{x, y, r0 + float64((r1-r0)*math.Sqrt(f))})
		wig := (noise1(float64(i)*0.09, salt) - 0.5) * 0.16
		ang += curl + wig + float64((heading-ang)*0.04)
		ang = g.steer(x, y, ang)
		x += math.Cos(ang)
		y += math.Sin(ang)
	}
	idx := len(*tree)
	*tree = append(*tree, nBranch{pts: pts, depth: depth, parent: parent, parentAt: parentAt})
	if spiny {
		side := 1.0
		gap := int(3 + 2*hash01(int(salt), 3102))
		for i := 2; i < len(pts)-1; i += gap {
			p, q := pts[i-1], pts[i+1]
			tx, ty := q.x-p.x, q.y-p.y
			tl := math.Max(0.01, math.Hypot(tx, ty))
			if depth == 0 && pts[i].r > 1.5 { // spines crowd the thinner branches
				continue
			}
			l := 1.6 + 1.2*hash01(int(salt)*31+i, 3103)
			if hash01(int(salt)*31+i, 3104) < 0.25 {
				continue
			}
			*spines = append(*spines, nSpine{x: pts[i].x, y: pts[i].y, dx: -ty / tl * side, dy: tx / tl * side, length: l + pts[i].r})
			side = -side
		}
	}
	if depth >= maxDepth || length < 5 {
		return
	}
	end := pts[len(pts)-1]
	spread := 0.38 + 0.3*hash01(int(salt), 3105)
	lean := (hash01(int(salt), 3106) - 0.5) * 0.3
	for k := 0; k < 2; k++ {
		sgn := float64(2*k - 1)
		cl := length * (0.62 + 0.3*hash01(int(salt)+k, 3107))
		g.grow(tree, spines, end.x, end.y, ang+lean+sgn*spread, cl, end.r*0.9, 0.5,
			depth+1, maxDepth, salt*7+uint32(k)+11, idx, len(pts)-1, spiny)
	}
}

// steer turns a growing neurite back into the open box when it nears the edge.
func (g *neuronGeom) steer(x, y, ang float64) float64 {
	m := 10 * g.u
	b := g.reach
	cx, cy := (b[0]+b[2])/2, (b[1]+b[3])/2
	near := math.Max(math.Max(b[0]+m-x, x-(b[2]-m)), math.Max(b[1]+m-y, y-(b[3]-m)))
	if near <= 0 {
		return ang
	}
	want := math.Atan2(cy-y, cx-x)
	d := math.Remainder(want-ang, 2*math.Pi)
	return ang + d*0.012*math.Min(near, 12)
}

func (g *neuronGeom) buildDendrites() {
	u := g.u
	sx, sy := g.somaX, g.somaY
	// The tree keeps clear of the next neuron's column on the right.
	g.reach = [4]float64{g.bx0, g.by0 - 8*u, g.bx0 + g.bw*0.76, g.by0 + g.bh*0.7}
	// The apical dendrite: a thick trunk up to a branching tuft, with oblique branches.
	scale := math.Min(g.bw, g.bh)
	depth, obliques := 2, []float64{0.35, 0.62}
	if scale < 110 { // a small open area: a simpler tree, so the soma still reads
		depth, obliques = 1, []float64{0.5}
	}
	room := sy - g.by0
	apL := math.Max(10, room*0.62)
	a := g.apex
	ex := g.somaEdge(a)
	// Each showing grows the same tree plan with its own branching, wiggles and spines.
	mix := func(salt uint32) uint32 { return varyMix(g.seed, salt) }
	g.grow(&g.dend, &g.spines, sx+math.Cos(a)*ex, sy+math.Sin(a)*ex, a, apL, 1.6*u, 0.9*u, 0, depth, mix(4001), -1, 0, true)
	trunk := g.dend[0].pts
	for k, f := range obliques {
		p := trunk[int(f*float64(len(trunk)-1))]
		side := float64(2*k - 1)
		g.grow(&g.dend, &g.spines, p.x, p.y, a+side*1.0, apL*0.42, 0.75, 0.5, 2, 3, mix(4011+uint32(k)), 0, int(f*float64(len(trunk)-1)), true)
	}
	// Basal dendrites radiate from the soma's lower half and sides.
	basal := []struct{ ang, length float64 }{
		{math.Pi * 0.97, 0.16}, {math.Pi * 0.74, 0.13}, {math.Pi * 1.2, 0.12},
		{math.Pi * 0.18, 0.15}, {-math.Pi * 0.12, 0.11},
	}
	for k, b := range basal {
		a := b.ang + (hash01(k, mix(4021))-0.5)*0.25
		e := g.somaEdge(a)
		l := scale * b.length * (0.85 + 0.3*hash01(k, mix(4022)))
		g.grow(&g.dend, &g.spines, sx+math.Cos(a)*e, sy+math.Sin(a)*e, a, l, 1.2*u, 0.7*u, 0, depth, mix(4031+uint32(k)*13), -1, 0, true)
	}
	// Tip paths: from each leaf back down its ancestors to the soma.
	isParent := make([]bool, len(g.dend))
	for _, b := range g.dend {
		if b.parent >= 0 {
			isParent[b.parent] = true
		}
	}
	for i, b := range g.dend {
		if isParent[i] {
			continue
		}
		var path []nPt
		cur, upto := i, len(b.pts)-1
		for cur >= 0 {
			pts := g.dend[cur].pts
			for j := upto; j >= 0; j-- {
				path = append(path, pts[j])
			}
			upto = g.dend[cur].parentAt
			cur = g.dend[cur].parent
		}
		path = append(path, nPt{sx, sy, g.somaR})
		g.tips = append(g.tips, path)
	}
}

// --- axon ------------------------------------------------------------------------------

// spline resamples a Catmull-Rom curve through ctrl to points one dot apart.
func spline(ctrl [][2]float64) [][2]float64 {
	var dense [][2]float64
	for i := 0; i+1 < len(ctrl); i++ {
		p0, p1, p2, p3 := ctrl[max(0, i-1)], ctrl[i], ctrl[i+1], ctrl[min(len(ctrl)-1, i+2)]
		for s := 0; s < 24; s++ {
			t := float64(s) / 24
			t2, t3 := t*t, t*t*t
			var q [2]float64
			for k := 0; k < 2; k++ {
				q[k] = 0.5 * (float64(2*p1[k]) + float64((p2[k]-p0[k])*t) +
					float64((2*p0[k]-5*p1[k]+4*p2[k]-p3[k])*t2) + float64((3*p1[k]-p0[k]-3*p2[k]+p3[k])*t3))
			}
			dense = append(dense, q)
		}
	}
	dense = append(dense, ctrl[len(ctrl)-1])
	out := [][2]float64{dense[0]}
	acc := 0.0
	for i := 1; i < len(dense); i++ {
		a, b := dense[i-1], dense[i]
		d := math.Hypot(b[0]-a[0], b[1]-a[1])
		for acc+d >= 1 && d > 0 {
			t := (1 - acc) / d
			a = [2]float64{a[0] + float64((b[0]-a[0])*t), a[1] + float64((b[1]-a[1])*t)}
			out = append(out, a)
			d = math.Hypot(b[0]-a[0], b[1]-a[1])
			acc = 0
		}
		acc += d
	}
	return out
}

func (g *neuronGeom) buildAxon() {
	u := g.u
	base := math.Pi/2 + 0.12 // the axon leaves the soma's base, heading down
	e := g.somaEdge(base) * 0.85
	hx, hy := g.somaX+math.Cos(base)*e, g.somaY+math.Sin(base)*e
	px, py := g.at(0.33, 0.48)
	qx, qy := g.at(0.45, 0.625)
	rx, ry := g.at(0.62, 0.675)
	bx, by := g.at(0.76, 0.625)
	path := spline([][2]float64{{hx, hy}, {px, py}, {qx, qy}, {rx, ry}, {bx, by}})
	n := len(path)
	hill := int(4 * u)
	g.aisFrom, g.aisTo = hill, hill+int(8*u)
	g.termTo = n - 1
	pre := int(7 * u) // unmyelinated preterminal before the branches
	myFrom, myTo := g.aisTo, n-1-pre
	g.axon = make([]nPt, n)
	for i, p := range path {
		r := 0.6
		if i < hill { // the hillock tapers from the soma into the axon
			f := float64(i) / float64(hill)
			r = 0.6 + (2.4*u-0.6)*(1-f)*(1-f)
		}
		g.axon[i] = nPt{p[0], p[1], r}
	}
	// Internodes separated by nodes of Ranvier.
	span := myTo - myFrom
	k := nInternodes // fixed, so a spike's timeline doesn't depend on the canvas
	gap := max(3, roundInt(2.4*u))
	g.sites = []int{(g.aisFrom + g.aisTo) / 2}
	for j := 0; j < k; j++ {
		a := myFrom + j*span/k
		b := myFrom + (j+1)*span/k
		from, to := a+gap/2, b-gap/2
		if j == 0 {
			from = a + 1
		}
		if j == k-1 {
			to = b
		}
		g.myelin = append(g.myelin, [2]int{from, to})
		if j > 0 {
			g.sites = append(g.sites, a)
		}
	}
	g.sites = append(g.sites, myTo+2) // the last heminode, where the preterminal begins
}

// --- the next neuron and the synapses --------------------------------------------------

func (g *neuronGeom) buildPost(c *dotCanvas) {
	u := g.u
	g.postR = 7 * u
	qx, qy := g.at(1.0, 0.90)
	qx = math.Min(qx+g.postR*0.3, float64(c.w)+g.postR*0.2)
	g.postX, g.postY = qx, qy
	ax, ay := g.at(0.905, 0.76)
	bx, by := g.at(0.885, 0.62)
	cx, cy := g.at(0.875, 0.46)
	dx, dy := g.at(0.85, 0.30)
	path := spline([][2]float64{{qx, qy}, {ax, ay}, {bx, by}, {cx, cy}, {dx, dy}})
	pts := make([]nPt, len(path))
	for i, p := range path {
		f := float64(i) / float64(len(path)-1)
		pts[i] = nPt{p[0], p[1], 2.2*u - 1.2*u*f}
	}
	g.post = append(g.post, nBranch{pts: pts, parent: -1})
	end := pts[len(pts)-1]
	g.reach = [4]float64{g.bx0 + g.bw*0.8, g.by0, g.bx0 + g.bw + 6*u, g.by0 + g.bh}
	for k, a := range []float64{-math.Pi/2 - 0.2, -math.Pi/2 + 0.65} {
		g.grow(&g.post, &g.postSpines, end.x, end.y, a, math.Min(g.bh*0.16, 26*u), end.r, 0.5, 1, 2, 4101+uint32(k)*7, 0, len(pts)-1, true)
	}
	// A short basal dendrite or two off the visible part of its soma.
	for k, a := range []float64{math.Pi * 1.05, math.Pi * 0.8} {
		ex, ey := qx+math.Cos(a)*g.postR, qy+math.Sin(a)*g.postR
		g.grow(&g.post, &g.postSpines, ex, ey, a, 14*u, 1.2*u, 0.5, 1, 1, 4121+uint32(k)*5, -1, 0, false)
	}
}

func (g *neuronGeom) buildTerminals() {
	u := g.u
	end := g.axon[g.termTo]
	// Spines on the next neuron's dendrite, a little apart, face the boutons.
	trunk := g.post[0].pts
	nearest := 0
	best := math.Inf(1)
	for i, p := range trunk {
		if d := math.Hypot(p.x-end.x, p.y-end.y); d < best {
			best, nearest = d, i
		}
	}
	n := 3
	if u >= 1.1 {
		n = 4
	}
	step := int(9 * u)
	for k := 0; k < n; k++ {
		i := nearest + (k-(n-1)/2)*step - step/2*((n+1)%2)
		i = max(1, min(len(trunk)-2, i))
		p, q := trunk[i-1], trunk[i+1]
		tx, ty := q.x-p.x, q.y-p.y
		tl := math.Max(0.01, math.Hypot(tx, ty))
		nx, ny := -ty/tl, tx/tl
		if float64(nx*(end.x-trunk[i].x))+float64(ny*(end.y-trunk[i].y)) < 0 {
			nx, ny = -nx, -ny
		}
		bp := trunk[i]
		neck := 2.2 * u
		hr := 1.4 * u
		hx, hy := bp.x+nx*(bp.r+neck+hr), bp.y+ny*(bp.r+neck+hr)
		br := 2.7 * u
		cleft := 2.2
		ox, oy := hx+nx*(hr+cleft+br), hy+ny*(hr+cleft+br)
		g.boutons = append(g.boutons, nBouton{x: ox, y: oy, r: br, nx: -nx, ny: -ny, hx: hx, hy: hy, hr: hr,
			baseX: bp.x + nx*bp.r, baseY: bp.y + ny*bp.r, postFrom: i})
		// The terminal branch: a gentle curve from the preterminal's end to the bouton.
		mx, my := (end.x+ox)/2+(oy-end.y)*0.18, (end.y+oy)/2-(ox-end.x)*0.18
		var term []nPt
		for _, p := range spline([][2]float64{{end.x, end.y}, {mx, my}, {ox, oy}}) {
			term = append(term, nPt{p[0], p[1], 0.5})
		}
		g.terms = append(g.terms, term)
	}
}

func (g *neuronGeom) buildGlia() {
	u := g.u
	if len(g.myelin) < 3 {
		return
	}
	mid := g.myelin[len(g.myelin)/2]
	p := g.axon[(mid[0]+mid[1])/2]
	q := g.axon[min(len(g.axon)-1, (mid[0]+mid[1])/2+3)]
	tx, ty := q.x-p.x, q.y-p.y
	tl := math.Max(0.01, math.Hypot(tx, ty))
	nx, ny := ty/tl, -tx/tl // to the upper right of the axon
	if ny > 0 {
		nx, ny = -nx, -ny
	}
	off := 24 * u
	g.glia = nPt{p.x + nx*off, p.y + ny*off, 2.3 * u}
	arm := func(ex, ey, bend float64) {
		mx, my := (g.glia.x+ex)/2-(ey-g.glia.y)*bend, (g.glia.y+ey)/2+(ex-g.glia.x)*bend
		var pts []nPt
		for _, s := range spline([][2]float64{{g.glia.x, g.glia.y}, {mx, my}, {ex, ey}}) {
			pts = append(pts, nPt{s[0], s[1], 0.5})
		}
		g.gliaArms = append(g.gliaArms, pts)
	}
	// One process wraps an internode of this axon, ending on the sheath's outer edge…
	arm(p.x+nx*2.6*u, p.y+ny*2.6*u, 0.12)
	// …the others myelinate other axons passing by, seen faint and out of focus.
	for k, turn := range []float64{-1.1, 0.25, 1.3} {
		ca, sa := math.Cos(turn), math.Sin(turn)
		dx, dy := nx*ca-ny*sa, nx*sa+ny*ca
		l := (11 + 4*hash01(k, 4301)) * u
		ex, ey := g.glia.x+dx*l, g.glia.y+dy*l
		arm(ex, ey, 0.1*float64(1-k))
		g.gliaSheaths = append(g.gliaSheaths, [4]float64{ex + dx*1.6*u, ey + dy*1.6*u, -dy, dx})
	}
}

// --- background and the oscilloscope ---------------------------------------------------

func (g *neuronGeom) buildBackground(c *dotCanvas) {
	w := float64(c.w)
	top, bottom := g.top, g.bottom
	hgt := math.Max(1, bottom-top)
	n := int(w * hgt / 340)
	for i := 0; i < n; i++ {
		g.specks = append(g.specks, [2]int{int(hash01(i, 4201) * w), int(top + hash01(i, 4202)*hgt)})
	}
	// Out-of-focus neurites: long, slow curves crossing the whole canvas.
	k := 2 + int(w*hgt/12000)
	for i := 0; i < min(k, 7); i++ {
		x := hash01(i, 4211) * w
		y := top + hash01(i, 4212)*hgt
		ang := hash01(i, 4213) * 2 * math.Pi
		heading := ang
		var pts []nPt
		for s := 0; s < int(math.Min(w, hgt*2)*0.8); s++ {
			ang = heading + (noise1(float64(s)*0.035, 4214+uint32(i))-0.5)*1.1 // meandering, not arcing
			x += math.Cos(ang)
			y += math.Sin(ang)
			if x < -10 || x > w+10 || y < top-10 || y > bottom+10 {
				break
			}
			pts = append(pts, nPt{x, y, 0.5})
		}
		g.neurites = append(g.neurites, pts)
	}
}

func (g *neuronGeom) buildScope() {
	sw := clampF(g.bw*0.42, 36, 90)
	sh := clampF(g.bh*0.24, 24, 40)
	g.scopeW, g.scopeH = int(sw), int(sh)
	g.scopeX = int(g.bx0 + g.bw*0.03)
	g.scopeY = int(g.by0 + g.bh*0.97 - sh)
}
