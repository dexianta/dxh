package pixel

import (
	"math"
	"testing"
)

// TestJupiterComet: Enter's comet comes in, hits, and leaves a bruise.
func TestJupiterComet(t *testing.T) {
	mo := &Motion{Seed: 3}
	an := NewAnchor(230, 92, 124, 0, 184, 0, 184)
	mo.Frame(SceneJupiter, 180, 46, an, nil)
	mo.Send(SceneJupiter, true)
	saw := map[string]bool{}
	for range 40 {
		mo.Advance(SceneJupiter, true, 1)
		saw[mo.Readout(SceneJupiter, nil)] = true
	}
	if !saw["comet incoming"] || !saw["impact!"] {
		t.Fatalf("the caption said %v", saw)
	}
	s := &mo.jupiter
	mo.Frame(SceneJupiter, 180, 46, an, nil)
	st := mo.state(SceneJupiter)
	dark := 0.0
	for i := range s.px {
		d, _ := s.scars[0].bruise(&s.px[i], jupTurned(s.time(st)), float64(mo.Tick))
		dark = max(dark, d)
	}
	if dark < .5 {
		t.Fatalf("it left no mark (%.2f)", dark)
	}
}

// TestJupiterIsWhole: the planet is clear of the text and of the cards, or beside the text when
// that covers the middle, and never runs off the chat.
func TestJupiterIsWhole(t *testing.T) {
	for _, c := range []struct {
		name string
		an   spaceAnchor
	}{
		{"wide", NewAnchor(410, 140, 180, 8, 272, 8, 272).WithCards(96)},
		{"middling", NewAnchor(290, 100, 70, 8, 192, 8, 192).WithCards(80)},
		{"behind the text", NewAnchor(100, 50, 80, 8, 92, 8, 92).BehindText()},
	} {
		for _, fine := range []bool{false, true} {
			mo := &Motion{Seed: 3}
			cols, rows := int(c.an.cx+c.an.r)/2+4, int(c.an.chatBottom)/4+4
			if fine {
				mo.FrameHD(SceneJupiter, cols, rows, c.an, HDOptions{HalfBlock: true, Fine: true})
			} else {
				mo.Frame(SceneJupiter, cols, rows, c.an, nil)
			}
			s := &mo.jupiter
			down := 1.0 // dots to one of its rows
			if fine {
				down = 4.0 / fineH
			}
			rx := s.r * s.wide
			if l, r := s.cx-rx, s.cx+rx; l < c.an.cx-c.an.r-2 || r > c.an.cx+c.an.r+2 {
				t.Errorf("%s, fine %v: it's %.0f to %.0f across, of %.0f to %.0f", c.name, fine, l, r, c.an.cx-c.an.r, c.an.cx+c.an.r)
			} else if c.an.behind && r < c.an.cx+c.an.r-6 {
				t.Errorf("%s, fine %v: it isn't at the right (%.0f)", c.name, fine, r)
			}
			if a, b := (s.cy-s.r)*down, (s.cy+s.r)*down; a < c.an.top-2 || b > c.an.bottom+2 {
				t.Errorf("%s, fine %v: it's %.0f to %.0f down, of %.0f to %.0f", c.name, fine, a, b, c.an.top, c.an.bottom)
			}
			// Even on ultrawide displays, Jupiter stays slightly smaller than the 46-col Topics box.
			if diamCols := rx; diamCols > 38 {
				t.Errorf("%s, fine %v: diameter %.1f cols exceeds Topics-box cap", c.name, fine, diamCols)
			}
		}
	}
}

// TestJupiterMoons: Io crosses the planet now and then, and the three keep their step of 1:2:4.
func TestJupiterMoons(t *testing.T) {
	s := &jupiterScene{}
	st := ambientState{seed: 3}
	s.advance(st)
	in := 0
	for k := range 2000 {
		st.drift = float64(k) / 4
		if s.ioCrossing(st) {
			in++
		}
	}
	if in < 40 || in > 1000 {
		t.Fatalf("Io was in front %d times of 2000", in)
	}
	turned := func(i int) (sum float64) {
		var was jupMoon
		for k := range 4001 {
			m := s.moonsAt(st, float64(k)/8, 9)[i]
			if k > 0 {
				d := math.Atan2(m.x, m.z) - math.Atan2(was.x, was.z)
				sum += math.Remainder(d, 2*math.Pi)
			}
			was = m
		}
		return math.Abs(sum)
	}
	io, europa, ganymede := turned(0), turned(1), turned(2)
	if r := io / europa; math.Abs(r-2) > .05 {
		t.Errorf("Io goes round %.2f times to Europa's one", r)
	}
	if r := europa / ganymede; math.Abs(r-2) > .1 {
		t.Errorf("Europa goes round %.2f times to Ganymede's one", r)
	}
}
