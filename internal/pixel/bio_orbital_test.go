package pixel

import (
	"image"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// orbAllStates lists every (n, shape) the scene can show.
func orbAllStates() []orbState {
	var out []orbState
	for n := 1; n <= orbMaxN; n++ {
		for k := orbKind(0); k < orbKinds; k++ {
			if orbKindInfo[k].l < n {
				out = append(out, orbState{n, k})
			}
		}
	}
	return out
}

// orbExp matches math.Exp to rounding.
func TestOrbitalExp(t *testing.T) {
	for x := -60.0; x <= 5; x += 0.0137 {
		if got, want := orbExp(x), math.Exp(x); math.Abs(got-want) > 1e-14*want {
			t.Fatalf("orbExp(%g) = %g, want %g", x, got, want)
		}
	}
}

// Every R_nl is normalised (∫R²r²dr = 1), has its n−l−1 radial nodes, and its mean radius is
// ⟨r⟩ = (3n² − l(l+1))/2 a₀.
func TestOrbitalRadialFunctions(t *testing.T) {
	for n := 1; n <= orbMaxN; n++ {
		for l := 0; l < n; l++ {
			norm := orbRadialNorm(n, l)
			const steps = 40000
			rmax := orbRMax(n) * 1.5
			dr := rmax / steps
			var total, mean float64
			nodes := 0
			prev := orbRadial(n, l, norm, dr/2)
			for i := 0; i < steps; i++ {
				r := (float64(i) + 0.5) * dr
				R := orbRadial(n, l, norm, r)
				total += R * R * r * r * dr
				mean += R * R * r * r * r * dr
				if R*prev < 0 {
					nodes++
				}
				if R != 0 {
					prev = R
				}
			}
			if math.Abs(total-1) > 1e-6 {
				t.Errorf("n=%d l=%d: ∫R²r²dr = %.8f", n, l, total)
			}
			if nodes != n-l-1 {
				t.Errorf("n=%d l=%d: %d radial nodes, want %d", n, l, nodes, n-l-1)
			}
			if want := float64(3*n*n-l*(l+1)) / 2; math.Abs(mean-want) > 1e-4 {
				t.Errorf("n=%d l=%d: ⟨r⟩ = %.5f, want %.5f", n, l, mean, want)
			}
		}
	}
}

// Every real harmonic is normalised (∫Y²dΩ = 1), orthogonal to the others, never exceeds the
// bound its cloud is sampled under, and has l nodal surfaces: |m| planes through the axis
// (2|m| sign changes round a circle of latitude) and l−|m| cones or planes across it (as many
// sign changes down a meridian) — and 2l sign changes round a generic great circle.
func TestOrbitalAngularFunctions(t *testing.T) {
	const nt, np = 200, 400
	for a := orbKind(0); a < orbKinds; a++ {
		info := orbKindInfo[a]
		for b := orbKind(0); b < orbKinds; b++ {
			var dot, peak float64
			for i := 0; i < nt; i++ {
				th := (float64(i) + 0.5) * math.Pi / nt
				w := math.Sin(th) * (math.Pi / nt) * (2 * math.Pi / np)
				for j := 0; j < np; j++ {
					ph := (float64(j) + 0.5) * 2 * math.Pi / np
					x, y, z := math.Sin(th)*math.Cos(ph), math.Sin(th)*math.Sin(ph), math.Cos(th)
					ya := orbAngular(a, x, y, z)
					dot += ya * orbAngular(b, x, y, z) * w
					peak = math.Max(peak, ya*ya)
				}
			}
			want := 0.0
			if a == b {
				want = 1
				if peak > info.ymax2*1.0001 {
					t.Errorf("%v: |Y|² reaches %.5f over its bound %.5f", a, peak, info.ymax2)
				}
			}
			if math.Abs(dot-want) > 1e-3 {
				t.Errorf("∫Y%d·Y%d dΩ = %.5f, want %.0f", a, b, dot, want)
			}
		}
		count := func(f func(s float64) (x, y, z float64), lo, hi float64) int {
			n, prev := 0, 0.0
			for i := 0; i <= 20000; i++ {
				s := lo + (hi-lo)*(float64(i)+0.5)/20001
				x, y, z := f(s)
				v := orbAngular(a, x, y, z)
				if v*prev < 0 {
					n++
				}
				if v != 0 {
					prev = v
				}
			}
			return n
		}
		lat := count(func(ph float64) (float64, float64, float64) {
			th := 1.0
			return math.Sin(th) * math.Cos(ph), math.Sin(th) * math.Sin(ph), math.Cos(th)
		}, 0.3, 2*math.Pi+0.3)
		mer := count(func(th float64) (float64, float64, float64) {
			ph := 0.3
			return math.Sin(th) * math.Cos(ph), math.Sin(th) * math.Sin(ph), math.Cos(th)
		}, 0, math.Pi)
		// A steep great circle tilted off every symmetry plane (u ⟂ v): it crosses every
		// nodal plane and cone twice.
		u := [3]float64{0.9, 0.3, 0.2}
		v := [3]float64{-0.1, 0.24, 0.81}
		uv := u[0]*v[0] + u[1]*v[1] + u[2]*v[2]
		uu := u[0]*u[0] + u[1]*u[1] + u[2]*u[2]
		for i := range v {
			v[i] -= uv / uu * u[i]
		}
		great := count(func(s float64) (float64, float64, float64) {
			var p [3]float64
			for i := range p {
				p[i] = u[i]*math.Cos(s) + v[i]*math.Sin(s)
			}
			r := math.Sqrt(p[0]*p[0] + p[1]*p[1] + p[2]*p[2])
			return p[0] / r, p[1] / r, p[2] / r
		}, 0.1, 2*math.Pi+0.1)
		if lat != 2*info.m || mer != info.l-info.m || great != 2*info.l {
			t.Errorf("%v: %d sign changes round a latitude (want %d), %d down a meridian (want %d), %d round a great circle (want %d)",
				a, lat, 2*info.m, mer, info.l-info.m, great, 2*info.l)
		}
	}
}

// The energies, lines and beats the readout quotes.
func TestOrbitalLines(t *testing.T) {
	for _, c := range []struct {
		a, b int
		nm   float64
		name string
	}{
		{1, 2, 121.57, "122 nm UV"}, {1, 4, 97.25, "97 nm UV"},
		{2, 3, 656.47, "656 nm"}, {2, 4, 486.27, "486 nm"}, {2, 5, 434.17, "434 nm"},
		{3, 4, 1875.6, "1876 nm IR"}, {4, 5, 4052.3, "4052 nm IR"},
	} {
		if got := orbWavelength(c.a, c.b); math.Abs(got-c.nm) > 0.05*c.nm/100 {
			t.Errorf("%d–%d: λ = %.2f nm, want %.2f", c.a, c.b, got, c.nm)
		}
		if got := orbLineName(c.b, c.a); got != c.name {
			t.Errorf("%d–%d: %q, want %q", c.a, c.b, got, c.name)
		}
	}
	if e := orbEnergy(3); math.Abs(e+1.5117) > 1e-3 {
		t.Errorf("E3 = %.4f eV", e)
	}
	if fs := orbBeatFS(1, 2); math.Abs(fs-0.4053) > 1e-3 {
		t.Errorf("Lyman α beat %.4f fs", fs)
	}
}

// The clouds follow |ψ|²: each pool's mean radius is ⟨r⟩, and every point's stored ψ matches.
func TestOrbitalCloudsFollowPsiSquared(t *testing.T) {
	var cl orbClouds
	for _, o := range orbAllStates() {
		p := cl.pool(o)
		var mean float64
		for _, q := range p.pts {
			r := math.Sqrt(float64(q.x*q.x + q.y*q.y + q.z*q.z))
			mean += r
		}
		mean /= float64(len(p.pts))
		want := float64(3*o.n*o.n-o.l()*(o.l()+1)) / 2
		if math.Abs(mean-want) > 0.02*want {
			t.Errorf("%s: cloud's mean radius %.3f, want %.3f", o.name(), mean, want)
		}
		q := p.pts[123]
		if got := orbPsi(o, p.norm, float64(q.x), float64(q.y), float64(q.z)); math.Abs(got-float64(q.psi)) > 1e-5*math.Abs(got)+1e-9 {
			t.Errorf("%s: stored ψ %.6g, computed %.6g", o.name(), q.psi, got)
		}
	}
}

func orbShot(sz dnaShotSize, s *orbitalBio, st ambientState) *image.RGBA {
	c := newDotCanvas(sz.cols*2, sz.rows*4)
	s.draw(c, sz.an, st, 0)
	return dnaCropCells(canvasPNG(c), sz.crop[0], sz.crop[1], 0, sz.rows)
}

// TestOrbitalStrip renders the orbital scene for eyeballing:
//
//	DXH_BIO_STRIP=/tmp/mol-orbital go test ./internal/pixel -run TestOrbitalStrip
//
// every orbital of the tour, a slow tumble, two changes with their quantum beats, and Enter's
// photon, at gallery size, in the TUI's right-hand column, and on a narrow terminal.
func TestOrbitalStrip(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write PNG strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	only := os.Getenv("DXH_BIO_ONLY")
	for _, sz := range dnaShotSizes() {
		if only != "" && !strings.Contains(only, sz.name) {
			continue
		}
		per := 4
		if sz.name == "column" {
			per = 6
		}
		st := ambientState{drift: 40}
		var s orbitalBio
		var tour []*image.RGBA
		for i := range orbTour {
			s.tour = float64(i)*orbStation + 20
			tour = append(tour, orbShot(sz, &s, st))
		}
		writePNG(t, dir+"/orbital_tour_"+sz.name+".png", dnaGrid(tour, per))

		s.tour = 20
		still := orbShot(sz, &s, st)
		writePNG(t, dir+"/orbital_still_"+sz.name+".png", still)
		b := still.Bounds()
		zoom := dnaCropCells(still, b.Dx()/8/2-16, b.Dx()/8/2+16, sz.rows/2-10, sz.rows/2+10)
		writePNG(t, dir+"/orbital_zoom_"+sz.name+".png", dnaUpscale(zoom, 3))

		var tumble []*image.RGBA
		for k := 0; k < 8; k++ {
			tumble = append(tumble, orbShot(sz, &s, ambientState{drift: float64(k) * 6}))
		}
		writePNG(t, dir+"/orbital_tumble_"+sz.name+".png", dnaGrid(tumble, per))

		for _, from := range []int{8, 5, 9} {
			var beat []*image.RGBA
			for k := 0; k < 12; k++ {
				s.tour = float64(from)*orbStation + orbHold + float64(k)*orbMove/11
				beat = append(beat, orbShot(sz, &s, st))
			}
			writePNG(t, dir+"/orbital_beat"+strconv.Itoa(from)+"_"+sz.name+".png", dnaGrid(beat, per))
		}

		var ev []*image.RGBA
		mo := Motion{Pos: 100}
		mo.bio.orbital.tour = 9*orbStation + 30 // 2p z: a visible Balmer line up
		mo.Step(SceneOrbital, true)
		mo.Send(SceneOrbital, true)
		for age := 0; age <= 200; age++ {
			switch age {
			case 0, 3, 6, 9, 12, 16, 20, 24, 28, 34, 40, 46, 60, 130, 136, 142, 148, 152, 156, 160, 164, 168:
				ev = append(ev, orbShot(sz, &mo.bio.orbital, mo.state(SceneOrbital)))
			}
			mo.Step(SceneOrbital, true)
		}
		en := 4
		if sz.name == "column" {
			en = 8
		}
		writePNG(t, dir+"/orbital_enter_"+sz.name+".png", dnaGrid(ev, en))

		// Each kind of line, and stimulated emission: the photon in, and the one(s) out.
		var lines []*image.RGBA
		for _, c := range []struct {
			station  int
			from, to orbState
			stim     bool
		}{
			{0, orbState{3, orbDz2}, orbState{4, orbFz3}, false}, // 1876 nm IR
			{8, orbState{1, orbS}, orbState{2, orbPz}, false},    // 122 nm UV
			{9, orbState{2, orbPz}, orbState{4, orbDz2}, false},  // 486 nm
			{9, orbState{2, orbPz}, orbState{5, orbDz2}, false},  // 434 nm
			{9, orbState{2, orbPz}, orbState{3, orbDz2}, true},   // 656 nm, stimulated
		} {
			var s orbitalBio
			s.tour = float64(c.station)*orbStation + 40
			st := ambientState{pos: 60, drift: 12}
			axis, _ := s.allowed(c.from, c.to)
			s.jump = orbJump{on: true, from: c.from, to: c.to, axis: axis, tour0: s.tour,
				emitAt: orbJFlight + orbJAbsorb + orbJHold, inAng: 0.35}
			for s.jump.on {
				a := s.jump.age
				if c.stim && a == 70 {
					s.jump.stimulate(st, int(wrapModF(3*5.17, 1<<20)))
				}
				out := s.jump.emitAt + orbJEmit/2
				switch {
				case a == 5 || a == 10 || a == 16, a == out+4 || a == out+10 || a == out+16:
					lines = append(lines, orbShot(sz, &s, st))
				}
				s.advance(st, 0)
				st.drift += IdleDrift
			}
		}
		writePNG(t, dir+"/orbital_lines_"+sz.name+".png", dnaGrid(lines, 6))
	}
}

// A superposition is drawn exactly: half 1s and half 2p z, in phase, the points shown sit on
// average ⟨z⟩ = 2ab⟨1s|z|2p z⟩ = ⟨1s|z|2p z⟩ = 128√2/243 a₀ ≈ 0.745 a₀ up the axis — the dipole
// that beats — and as many points show as for a stationary state.
func TestOrbitalSuperpositionIsExact(t *testing.T) {
	var cl orbClouds
	a, b := orbState{1, orbS}, orbState{2, orbPz}
	var sumZ, n float64
	for _, pair := range [][2]orbState{{a, b}, {b, a}} {
		p, cross := cl.pool(pair[0]), cl.crossPsi(pair[0], pair[1])
		salt := uint32(6400 + 17*p.st.slot())
		for i, q := range p.pts {
			if orbShows(hash01(i, salt), 0.5, 0.5, float64(q.psi), float64(cross[i]), 1) {
				sumZ += float64(q.z)
				n++
			}
		}
	}
	want := 128 * math.Sqrt2 / 243
	if got := sumZ / n; math.Abs(got-want) > 0.05 {
		t.Fatalf("⟨z⟩ = %.3f a₀, want %.3f", got, want)
	}
	if exp := orbVolume * orbPoolSize / 2; math.Abs(n-exp) > 0.05*exp {
		t.Fatalf("%v points shown, want ~%v", n, exp)
	}
}

// Every step of the tour, and back to its start, is an electric-dipole transition (Δl = ±1,
// a non-zero ⟨ψ₁|r̂|ψ₂⟩); the same-shell ones don't beat.
func TestOrbitalTourIsDipoleAllowed(t *testing.T) {
	var s orbitalBio
	for i, a := range orbTour {
		b := orbTour[(i+1)%len(orbTour)]
		if _, ok := s.allowed(a, b); !ok {
			t.Errorf("%s → %s is not a dipole transition", a.name(), b.name())
		}
		if (orbBeats(a.n, b.n) == 0) != (a.n == b.n) {
			t.Errorf("%s → %s: beats %.2f", a.name(), b.name(), orbBeats(a.n, b.n))
		}
	}
	// And the rule bites both ways.
	for _, c := range []struct {
		a, b orbState
		ok   bool
	}{
		{orbState{1, orbS}, orbState{2, orbS}, false},
		{orbState{1, orbS}, orbState{3, orbDz2}, false},
		{orbState{2, orbPz}, orbState{3, orbDxy}, false},
		{orbState{2, orbPx}, orbState{3, orbDz2}, true},
		{orbState{3, orbDxy}, orbState{4, orbFxyz}, true},
		{orbState{3, orbDz2}, orbState{4, orbFxyz}, false},
	} {
		if _, ok := s.allowed(c.a, c.b); ok != c.ok {
			t.Errorf("%s → %s allowed = %v, want %v", c.a.name(), c.b.name(), ok, c.ok)
		}
	}
}

// Enter, wherever the tour is: a photon lifts the electron to a higher shell by a dipole
// line, it holds, falls back by the same line, and the tour carries on from where it settled.
// Enter again while it's excited stimulates the emission early, as twins.
func TestOrbitalEnterLiftsByADipoleLine(t *testing.T) {
	ups := map[int]bool{}
	for k := 0; k < 60; k++ {
		mo := Motion{Pos: float64(k) * 97.3, Drift: float64(k) * 3.1, Seed: varietySeeds[k%len(varietySeeds)]}
		mo.bio.orbital.tour, mo.bio.orbital.begun = float64(k)*37.7, true
		mo.Step(SceneOrbital, true)
		mo.Send(SceneOrbital, true)
		s := &mo.bio.orbital
		j := s.jump
		if !j.on {
			t.Fatalf("%d: Enter made no jump", k)
		}
		if j.to.n <= j.from.n {
			t.Fatalf("%d: %s → %s is not up", k, j.from.name(), j.to.name())
		}
		if _, ok := s.allowed(j.from, j.to); !ok {
			t.Fatalf("%d: %s → %s is not a dipole line", k, j.from.name(), j.to.name())
		}
		if m := s.tourAt(s.tour); !m.single() || m.a != j.from {
			t.Fatalf("%d: the tour settled on %s, not the jump's %s", k, m.a.name(), j.from.name())
		}
		ups[j.to.n-j.from.n] = true
		tour := s.tour
		stim := k%3 == 0
		for age := 1; age < 400 && s.jump.on; age++ {
			if stim && age == 70 {
				at := s.jump.age
				mo.Send(SceneOrbital, true)
				if !s.jump.stim || s.jump.emitAt != at+orbJFlight {
					t.Fatalf("%d: Enter while excited didn't stimulate the emission", k)
				}
			}
			mo.Step(SceneOrbital, true)
			if s.jump.on && s.tour != tour {
				t.Fatalf("%d: the tour moved during the jump", k)
			}
			if r := mo.Readout(SceneOrbital, nil); utf8.RuneCountInString(r) > orbReadoutMax {
				t.Fatalf("%d: readout %q too long", k, r)
			}
		}
		if s.jump.on {
			t.Fatalf("%d: the jump never ended", k)
		}
		if m := s.mixAt(mo.state(SceneOrbital)); m.a != j.from {
			t.Fatalf("%d: came back to %s, not %s", k, m.a.name(), j.from.name())
		}
	}
	if !ups[1] || !ups[2] {
		t.Fatalf("photons only ever lift by %v shells", ups)
	}
}

// Enters fired from the same place (no typing between) send photons from different
// directions, each from the left.
func TestOrbitalPhotonsComeFromDifferentDirections(t *testing.T) {
	for _, seed := range varietySeeds {
		mo := Motion{Pos: 300, Seed: seed}
		mo.Step(SceneOrbital, true)
		angs := map[int]bool{}
		for shot := 0; shot < 8; shot++ {
			mo.Pos, mo.Vel = 300, 0
			mo.Send(SceneOrbital, true)
			j := mo.bio.orbital.jump
			if math.Cos(j.inAng) < -1e-9 {
				t.Fatalf("seed %#x shot %d: the photon comes from the right (%.2f rad)", seed, shot, j.inAng)
			}
			angs[int(math.Round(j.inAng*20))] = true
			for mo.bio.orbital.jump.on {
				mo.Step(SceneOrbital, true)
			}
		}
		if len(angs) < 4 {
			t.Fatalf("seed %#x: %d directions in 8 photons", seed, len(angs))
		}
	}
}

// Every readout fits: through the tour, and every possible jump at every age.
func TestOrbitalReadoutsFit(t *testing.T) {
	var s orbitalBio
	check := func(r string) {
		if r == "" || utf8.RuneCountInString(r) > orbReadoutMax {
			t.Fatalf("readout %q (%d runes)", r, utf8.RuneCountInString(r))
		}
	}
	for x := 0.0; x < orbTourLen; x += 3 {
		s.tour = x
		check(s.readout(ambientState{}, 0))
	}
	for _, from := range orbAllStates() {
		for _, to := range orbAllStates() {
			if _, ok := s.allowed(from, to); !ok || to.n <= from.n {
				continue
			}
			for _, stim := range []bool{false, true} {
				j := orbJump{on: true, from: from, to: to, emitAt: 130, stim: stim, stimAt: 116}
				for j.age = 0; j.age < j.end(); j.age++ {
					check(j.readout())
				}
			}
		}
	}
	s.tour = 0
	if got := s.readout(ambientState{}, 0); got != "3d z² · n=3 l=2 m=0" {
		t.Fatalf("opening readout %q", got)
	}
}

// draw is a pure function of the scene's state.
func TestOrbitalDrawIsPure(t *testing.T) {
	var mo Motion
	mo.bio.orbital.tour = 8*orbStation + orbHold + 20 // mid-beat
	for i := 0; i < 5; i++ {
		mo.Key(false)
		mo.Step(SceneOrbital, true)
	}
	for _, send := range []bool{false, true} {
		if send {
			mo.Send(SceneOrbital, true)
			for i := 0; i < 20; i++ {
				mo.Step(SceneOrbital, true)
			}
		}
		a, _ := mo.Frame(SceneOrbital, 120, 40, CenteredAnchor(120, 40), nil)
		b, _ := mo.Frame(SceneOrbital, 120, 40, CenteredAnchor(120, 40), nil)
		for i := range a {
			if a[i] != b[i] {
				t.Fatalf("frame changed without a tick at cell %d", i)
			}
		}
	}
}

// Calm and smooth: holding still or beating, at rest or typing flat out, few cells change
// from one tick to the next.
func TestOrbitalMovesCalmlyAndSmoothly(t *testing.T) {
	for _, sz := range dnaShotSizes() {
		for _, tc := range []struct {
			name    string
			tour    float64
			vel     float64
			maxFlip float64
		}{
			{"hold", 20, 0, 0.12},
			{"hold", 20, MaxVel, 0.2},
			{"Lyman beat", 8*orbStation + orbHold + 18, 0, 0.2},
			{"Lyman beat", 8*orbStation + orbHold + 18, MaxVel, 0.25},
			{"4p z → 1s", 7*orbStation + orbHold + 20, 0, 0.28},
			{"4p z → 1s", 7*orbStation + orbHold + 20, MaxVel, 0.3},
		} {
			mo := Motion{Pos: 50}
			if tc.vel > 0 {
				mo.Seed = replaySeed // classic at rest, varied typing
			}
			mo.bio.orbital.tour, mo.bio.orbital.begun = tc.tour, true
			mo.Vel = tc.vel
			prev, _ := mo.Frame(SceneOrbital, sz.cols, sz.rows, sz.an, nil)
			var flips, lit float64
			for k := 0; k < 16; k++ {
				mo.Vel = tc.vel
				mo.Step(SceneOrbital, true)
				cells, _ := mo.Frame(SceneOrbital, sz.cols, sz.rows, sz.an, nil)
				for j := range cells {
					if cells[j].Bits != 0 || prev[j].Bits != 0 {
						lit++
						if cells[j].Ink != prev[j].Ink || cells[j].Mat != prev[j].Mat {
							flips++
						}
					}
				}
				prev = cells
			}
			share := flips / lit
			t.Logf("%s %s vel %.1f: %.0f%% of lit cells change a tick", sz.name, tc.name, tc.vel, share*100)
			if share > tc.maxFlip {
				t.Errorf("%s %s vel %.1f: %.0f%% of lit cells change every tick", sz.name, tc.name, tc.vel, share*100)
			}
		}
	}
}

// Enter anywhere in a hold — even while the zoom is still settling from the last change or
// leading into the next — eases the zoom smoothly in and out of the jump, with no jolt as it
// starts or ends; and a jump to a far bigger orbital (1s → 5p) grows calmly.
func TestOrbitalJumpsZoomSmoothly(t *testing.T) {
	for _, station := range []int{6, 7, 8, 9} {
		for _, f := range []float64{0, 10, 60, 100, 117} {
			mo := Motion{Pos: 77}
			mo.bio.orbital.tour = float64(station)*orbStation + f
			s := &mo.bio.orbital
			mo.Send(SceneOrbital, true)
			prev := s.fit(s.mixAt(mo.state(SceneOrbital)))
			for k := 0; k < 260; k++ {
				mo.Step(SceneOrbital, true)
				fit := s.fit(s.mixAt(mo.state(SceneOrbital)))
				if d := math.Abs(math.Log(fit / prev)); d > 0.06 {
					t.Fatalf("station %d f %.0f: the zoom jumps %.0f%% at tick %d (jump on %v, age %d)",
						station, f, d*100, k, s.jump.on, s.jump.age)
				}
				prev = fit
			}
		}
	}
}

// The biggest jump there is, 1s → 5p z, flies in, swells and falls back without strobing.
func TestOrbitalBigJumpIsCalm(t *testing.T) {
	for _, sz := range dnaShotSizes() {
		var s orbitalBio
		s.tour = 8*orbStation + 40 // 1s
		st := ambientState{pos: 40, drift: 10}
		s.jump = orbJump{on: true, from: orbState{1, orbS}, to: orbState{5, orbPz}, axis: 2,
			tour0: s.tour, emitAt: orbJFlight + orbJAbsorb + orbJHold}
		frame := func() []Cell {
			c := newDotCanvas(sz.cols*2, sz.rows*4)
			s.draw(c, sz.an, st, 0)
			cells := make([]Cell, 0, sz.cols*sz.rows)
			for r := 0; r < sz.rows; r++ {
				for col := 0; col < sz.cols; col++ {
					b, ink, m := c.cell(col, r)
					cells = append(cells, Cell{Bits: uint8(b), Ink: ink, Mat: m})
				}
			}
			return cells
		}
		prev := frame()
		var flips, lit, worst float64
		for s.jump.on {
			s.advance(st, 0)
			st.drift += IdleDrift
			cur := frame()
			var f, l float64
			for j := range cur {
				if cur[j].Bits != 0 || prev[j].Bits != 0 {
					l++
					if cur[j].Ink != prev[j].Ink || cur[j].Mat != prev[j].Mat {
						f++
					}
				}
			}
			flips, lit, worst = flips+f, lit+l, math.Max(worst, f/l)
			if f/l > 0.3 && os.Getenv("DXH_ORB_DEBUG") != "" {
				t.Logf("%s age %d: %.0f%%", sz.name, s.jump.age, f/l*100)
			}
			prev = cur
		}
		t.Logf("%s: %.0f%% of lit cells change a tick on average, %.0f%% at worst", sz.name, flips/lit*100, worst*100)
		if flips/lit > 0.15 || worst > 0.5 {
			t.Errorf("%s: %.0f%% of lit cells change a tick, %.0f%% at worst", sz.name, flips/lit*100, worst*100)
		}
	}
}

// An Enter that comes while the jump is busy waits its turn: it never conjures a phantom
// photon once the jump is over — it starts a real one.
func TestOrbitalLateEnterWaitsItsTurn(t *testing.T) {
	mo := Motion{Pos: 31}
	s := &mo.bio.orbital
	mo.Send(SceneOrbital, true)
	for s.jump.age < s.jump.end()-5 {
		mo.Step(SceneOrbital, true)
	}
	mo.Pos += 9
	mo.Send(SceneOrbital, true)
	if !s.pending {
		t.Fatal("a late Enter was dropped")
	}
	started := false
	for k := 0; k < 30; k++ {
		mo.Step(SceneOrbital, true)
		if s.jump.on && s.jump.age < 10 {
			started = true
		}
		if r := mo.Readout(SceneOrbital, nil); !s.jump.on && strings.HasPrefix(r, "photon") {
			t.Fatalf("tick %d: a phantom photon (%q) with no jump", k, r)
		}
	}
	if !started || s.pending {
		t.Fatal("the waiting Enter never fired")
	}
	// And Enter during the absorption stimulates the emission once it is excited.
	mo2 := Motion{Pos: 50}
	s2 := &mo2.bio.orbital
	mo2.Send(SceneOrbital, true)
	for i := 0; i < 20; i++ {
		mo2.Step(SceneOrbital, true)
	}
	mo2.Send(SceneOrbital, true)
	for i := 0; i < 40; i++ {
		mo2.Step(SceneOrbital, true)
	}
	if !s2.jump.stim {
		t.Fatal("an Enter during the absorption didn't stimulate the emission")
	}
}

// The tour moves on: at rest each orbital holds ~14 s; typing gets through it faster.
func TestOrbitalTypingMovesTheTourOn(t *testing.T) {
	rest, typing := Motion{}, Motion{}
	for i := 0; i < 300; i++ {
		rest.Step(SceneOrbital, true)
		typing.Key(false)
		typing.Key(false)
		typing.Step(SceneOrbital, true)
	}
	if r, ty := rest.bio.orbital.tour, typing.bio.orbital.tour; ty < 1.8*r {
		t.Fatalf("typing moved the tour %.0f, resting %.0f", ty, r)
	}
}

// TestOrbitalLongReplay writes a long orbital replay — typing in bursts, Enter now and then,
// through the whole tour — to compare the wasm build with native byte for byte:
//
//	DXH_ORB_REPLAY=/tmp/orb-native.bin go test ./internal/pixel -run TestOrbitalLongReplay
func TestOrbitalLongReplay(t *testing.T) {
	path := os.Getenv("DXH_ORB_REPLAY")
	if path == "" {
		t.Skip("set DXH_ORB_REPLAY=<file>")
	}
	var b []byte
	for _, sz := range [][2]int{{184, 44}, {72, 30}, {120, 40}} {
		var mo Motion
		for s := 0; s < 3000; s++ {
			if s%400 < 360 {
				mo.Key(false)
				mo.Key(s%9 == 0)
			}
			if s%233 == 100 || s%233 == 190 { // the second, while excited, stimulates
				mo.Send(SceneOrbital, true)
			}
			mo.Step(SceneOrbital, true)
			if s%3 != 0 {
				continue
			}
			cells, _ := mo.Frame(SceneOrbital, sz[0], sz[1], CenteredAnchor(sz[0], sz[1]), nil)
			for _, c := range cells {
				b = append(b, c.Bits, c.Ink, uint8(c.Mat), uint8(c.Mat>>8))
			}
			caption, fig := mo.Status(SceneOrbital, nil)
			b = append(b, []byte(caption+"\t"+fig+"\n")...)
		}
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// The first frame (sampling its first cloud) and every frame after are quick.
func TestOrbitalIsQuick(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	an := CenteredAnchor(184, 44)
	var mo Motion
	t0 := time.Now()
	mo.Frame(SceneOrbital, 184, 44, an, nil)
	first := time.Since(t0)
	mo.bio.orbital.tour = 8*orbStation + orbHold + 20 // a change: two clouds and the beat
	mo.Frame(SceneOrbital, 184, 44, an, nil)
	const n = 20
	t0 = time.Now()
	for i := 0; i < n; i++ {
		mo.Step(SceneOrbital, true)
		mo.Frame(SceneOrbital, 184, 44, an, nil)
	}
	each := time.Since(t0) / n
	t.Logf("first frame %v, then %v a frame", first, each)
	if first > 150*time.Millisecond || each > 20*time.Millisecond {
		t.Fatalf("first frame %v, then %v a frame", first, each)
	}
}

func BenchmarkOrbitalFrame(b *testing.B) {
	for _, c := range []struct {
		name string
		tour float64
	}{{"hold", 20}, {"beat", 8*orbStation + orbHold + 20}} {
		b.Run(c.name, func(b *testing.B) {
			mo := Motion{Pos: 300, Drift: 30}
			mo.bio.orbital.tour = c.tour
			an := CenteredAnchor(184, 44)
			mo.Frame(SceneOrbital, 184, 44, an, nil)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				mo.Frame(SceneOrbital, 184, 44, an, nil)
			}
		})
	}
}
