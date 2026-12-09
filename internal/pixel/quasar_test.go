package pixel

import (
	"math"
	"strings"
	"testing"
)

// Typing zooms out steadily from the disk to the whole system, lingers, then dives back in;
// the readout names what's in view and how wide the view is.
func TestQuasarZoomsOutAndBack(t *testing.T) {
	prev := -1.0
	for u := 0.0; u < qOut; u += 0.01 {
		z := quasarZoom(u)
		if z < prev {
			t.Fatalf("u=%.2f: zoom must keep widening (%.3f after %.3f)", u, z, prev)
		}
		prev = z
	}
	if z := quasarZoom((qOut + qHold) / 2); z != qDecades {
		t.Fatalf("expected to linger at the widest view, z=%.2f", z)
	}
	if z := quasarZoom(0.999); z > 0.05 {
		t.Fatalf("expected to be back at the disk by the end, z=%.2f", z)
	}
	at := func(u float64) string { return quasarReadout(ambientState{pos: (u - qStart) * qCycleDots}) }
	order := []string{"the disk and its dusty torus", "the core", "gas lit up by the quasar", "the host galaxy", "jets and radio lobes"}
	seen := 0
	for u := qStart; u < qOut; u += 0.005 {
		got := at(u)
		if !strings.HasSuffix(got, " across") {
			t.Fatalf("u=%.3f: readout should give the field width: %q", u, got)
		}
		for seen < len(order)-1 && strings.HasPrefix(got, order[seen+1]) {
			seen++
		}
	}
	if seen != len(order)-1 {
		t.Fatalf("zooming out should pass through every scale in order, got to %q", order[seen])
	}
	if got := at(qStart); got != "the disk and its dusty torus · 4 ly across" {
		t.Fatalf("opening view: %q", got)
	}
	if got := at((qOut + qHold) / 2); !strings.Contains(got, "million ly") {
		t.Fatalf("widest view: %q", got)
	}
	for ly, want := range map[float64]string{4: "4 ly", 152: "150 ly", 1000: "1,000 ly", 66400: "66,000 ly", 1.83e6: "1.8 million ly"} {
		if got := qFieldText(ly); got != want {
			t.Fatalf("qFieldText(%v) = %q, want %q", ly, got, want)
		}
	}
}

// The jet coming towards us is far brighter than the one going away (Doppler beaming), and
// Enter launches a knot down the near jet.
func TestQuasarJetsBeamedAndFlareLaunchesAKnot(t *testing.T) {
	an := CenteredAnchor(180, 56)
	pos := (0.3 - qStart) * qCycleDots // core and cones, jets crossing the screen
	c := newDotCanvas(360, 224)
	drawQuasarField(c, an, ambientState{pos: pos})
	cx, _, _ := astroCentre(c, an)
	near, far := 0, 0
	for y := 0; y < c.h; y++ {
		for x := 0; x < c.w; x++ {
			i := y*c.w + x
			if c.ink[i] < inkMid || (c.mat[i] != matQJet && c.mat[i] != matQKnot) {
				continue
			}
			if float64(x) > cx+10 {
				near++
			} else if float64(x) < cx-10 {
				far++
			}
		}
	}
	if near < 40 || far*2 > near {
		t.Fatalf("the approaching jet should outshine the receding one: near %d, far %d", near, far)
	}
	mo := Motion{Pos: pos}
	mo.Send(SceneQuasar, true)
	if got := mo.Readout(SceneQuasar, nil); got != "flare · a knot at an apparent 6c" {
		t.Fatalf("Enter: %q", got)
	}
	knotAt := func(steps int) float64 {
		m := mo
		for i := 0; i < steps; i++ {
			m.Step(SceneQuasar, true)
		}
		// Only the dots the flare adds: the same frame without the event is the baseline.
		st := m.state(SceneQuasar)
		with, without := newDotCanvas(360, 224), newDotCanvas(360, 224)
		drawQuasarField(with, an, st)
		st.event = 0
		drawQuasarField(without, an, st)
		best := 0.0
		for y := 0; y < with.h; y++ {
			for x := 0; x < with.w; x++ {
				i := y*with.w + x
				if with.mat[i] == matQKnot && with.ink[i] == inkLight && without.ink[i] != inkLight {
					best = math.Max(best, float64(x)-cx)
				}
			}
		}
		return best
	}
	if early, late := knotAt(2), knotAt(12); late <= early+10 {
		t.Fatalf("the flare's knot should race out down the jet: %.0f → %.0f dots", early, late)
	}
}

func TestQuasarFlareStaysVisibleBesideChat(t *testing.T) {
	c := newDotCanvas(368, 176)
	an := proseAnchor(184, 2, 41)
	cx, cy, size := astroCentre(c, an)
	v := qView{cx: cx, cy: cy, k: size * 1.5 / qNearField, ca: math.Cos(qAxis), sa: math.Sin(qAxis)}
	drawQFlareKnot(c, v, 0.90)
	for i, mat := range c.mat {
		if mat == matQKnot && c.ink[i] == inkLight && float64(i%c.w) > cx+10 {
			return
		}
	}
	t.Fatal("expected the flare to stay in view after travelling down the jet")
}

// Every quasar material has a colour.
func TestQuasarMaterialsHaveColours(t *testing.T) {
	for m := matQCore; m <= matQNeighbour; m++ {
		if h, ok := MatHex(m); !ok || h == "" {
			t.Fatalf("material %d has no colour", m)
		}
	}
	if h, ok := MatHex(matQJetSheath); !ok || h == "" {
		t.Fatal("jet sheath has no colour")
	}
}
