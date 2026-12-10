package pixel

import (
	"math"
	"testing"
)

// The pulsar, binary, collision and transit scenes' own materials all have a colour (a missing
// palette entry would silently paint them in the harness accent).
func TestDeepAstroMaterialsHaveColours(t *testing.T) {
	for _, m := range []pixelMat{
		matPulsarTorus, matPulsarJet, matPulsarFilament, matPulsarOxygen,
		matBinaryDiskHot, matBinaryDiskOrange, matBinaryDiskRim, matBinaryGiantCore, matBinaryGiantLimb,
		matCollideOld, matCollideDisk, matCollideYoung, matCollideKnot,
		matLightCurveDots, matStarCore, matStarSpot, matStarFacula, matStarCorona,
	} {
		for p := periodDay; p <= periodNight; p++ {
			if pixelPaletteDark[m][p] == "" {
				t.Fatalf("material %d has no colour for period %d", m, p)
			}
		}
	}
}

// The star's spots dim it as they turn into view — a gentle wave in the baseline, never
// brighter than an unspotted star — and a planet crossing a spot blocks less light than it
// would crossing bare photosphere: a bump inside the dip.
func TestTransitSpotsWaveTheBaselineAndBumpTheDips(t *testing.T) {
	for _, seed := range varietySeeds { // every showing's system
		sys := transitSystemFor(seed)
		maxDip := 0.0
		for _, p := range sys.planets {
			maxDip = math.Max(maxDip, p.radius*p.radius/transitDisk)
		}
		lo, hi := 2.0, 0.0
		for i := 0; i < 200; i++ {
			b := sys.baseline(float64(i) / 200 * transitRotation)
			lo, hi = math.Min(lo, b), math.Max(hi, b)
		}
		if hi > 1 || hi-lo < 0.1*maxDip {
			t.Fatalf("baseline should wave by a visible share of a dip and stay ≤ 1: %.4f..%.4f (dip %.4f)", lo, hi, maxDip)
		}
		bumps := 0
		for tt := 0.0; tt < 3*transitRotation; tt += 3 {
			flux, n := sys.flux(tt)
			if n != 1 {
				continue
			}
			bare := 0.0 // the same dip on an unspotted star
			for _, p := range sys.planets {
				x, y, z := p.at(tt)
				if d := math.Hypot(x, y); z > 0 && d < 1+p.radius {
					bare = circleOverlap(d, 1, p.radius) * transitLimb(math.Min(d, 1-0.4*p.radius)) / (math.Pi * transitDisk)
				}
			}
			depth := sys.baseline(tt) - flux
			if depth < 0 || depth > bare+1e-12 {
				t.Fatalf("t=%.0f: dip %.5f should be positive and no deeper than on a bare star (%.5f)", tt, depth, bare)
			}
			if depth < bare*0.85 {
				bumps++
			}
		}
		if bumps == 0 {
			t.Fatalf("seed %#x: no transit ever crossed a starspot", seed)
		}
	}
}

// Limb darkening: a planet blocks more light crossing the bright centre of the star than
// near its dimmer edge, so the dip has a rounded bottom rather than a flat one.
func TestTransitDipIsLimbDarkened(t *testing.T) {
	if transitLimb(0) != 1 || transitLimb(0.9) >= transitLimb(0.5) || transitLimb(1) < 0.2 {
		t.Fatalf("limb darkening: I(0)=%.2f I(0.5)=%.2f I(0.9)=%.2f I(1)=%.2f", transitLimb(0), transitLimb(0.5), transitLimb(0.9), transitLimb(1))
	}
	if got := circleOverlap(0, 1, 0.1); math.Abs(got-math.Pi*0.01) > 1e-12 {
		t.Fatalf("a planet wholly on the disk covers its own area, got %.5f", got)
	}
	if got := circleOverlap(1.1, 1, 0.1); got != 0 {
		t.Fatalf("a planet just off the limb covers nothing, got %.5f", got)
	}
	if half := circleOverlap(1, 1, 0.1) / (math.Pi * 0.01); half < 0.4 || half > 0.6 {
		t.Fatalf("a planet centred on the limb covers about half itself, got %.2f", half)
	}
}

// The collision's particles carry every stellar population, and the star-forming knots come
// in clumps of neighbours rather than lone dots.
func TestCollisionPopulations(t *testing.T) {
	run := collisionRun()
	var counts [5]int
	clumped := 0
	for i, tag := range run.tag {
		counts[tag]++
		if tag == collideTagKnot && i > 0 && run.tag[i-1] == collideTagKnot {
			clumped++
		}
	}
	for tag, n := range counts {
		if n == 0 {
			t.Fatalf("no particles tagged %d", tag)
		}
	}
	if clumped < counts[collideTagKnot]/3 {
		t.Fatalf("knots should come in clumps: %d of %d follow another knot", clumped, counts[collideTagKnot])
	}
}
