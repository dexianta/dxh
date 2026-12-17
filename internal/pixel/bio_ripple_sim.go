package pixel

import "math"

// 2D damped surface-wave simulation for /pixel ripple.
//
// Solves the linearised shallow/capillary-gravity surface wave PDE on a 160×104 grid:
//   ∂²h/∂t² = c² ∇²h − γ ∂h/∂t
// using a 9-point isotropic Laplacian (weights 4 on axial neighbours, 1 on diagonals,
// −20 at centre) so circular drops propagate as true circles rather than grid diamonds.
// A soft sponge rim absorbs most edge energy while leaving a whisper of wall reflection.

const (
	ripW        = 160
	ripH        = 104
	ripSubSteps = 3      // PDE sub-steps per 120 ms tick
	ripC2       = 0.205  // wave speed squared (CFL-stable for 9-point stencil with /6 scaling)
	ripDampCore = 0.976  // per-substep damping: crisp 2–3 ring travel, dissolves cleanly to stillness
	ripDampEdge = 0.905  // extra damping in the outer sponge rim
	ripSponge   = 8      // sponge rim width in grid cells
)

type ripField struct {
	prev []float32
	curr []float32
	next []float32
	damp []float32 // precomputed per-cell damping factor (sponge rim + core)
}

func newRipField() *ripField {
	n := ripW * ripH
	f := &ripField{
		prev: make([]float32, n),
		curr: make([]float32, n),
		next: make([]float32, n),
		damp: make([]float32, n),
	}
	for y := 0; y < ripH; y++ {
		dy := min(y, ripH-1-y)
		for x := 0; x < ripW; x++ {
			dx := min(x, ripW-1-x)
			edge := min(dx, dy)
			d := float32(ripDampCore)
			if edge < ripSponge {
				t := float32(ripSponge-edge) / float32(ripSponge)
				d = float32(ripDampCore) - t*t*float32(ripDampCore-ripDampEdge)
			}
			f.damp[y*ripW+x] = d
		}
	}
	return f
}

// step advances the 2D wave equation by one CFL-stable sub-step.
func (f *ripField) step() {
	prev, curr, next, damp := f.prev, f.curr, f.next, f.damp
	// 9-point isotropic Laplacian: (4*(N+S+E+W) + (NE+NW+SE+SW) - 20*C) / 6.
	const kLap = float32(ripC2 / 6.0)
	for y := 1; y < ripH-1; y++ {
		row := y * ripW
		up := row - ripW
		dn := row + ripW
		for x := 1; x < ripW-1; x++ {
			i := row + x
			c := curr[i]
			axial := curr[i-1] + curr[i+1] + curr[up+x] + curr[dn+x]
			diag := curr[up+x-1] + curr[up+x+1] + curr[dn+x-1] + curr[dn+x+1]
			lap := 4*axial + diag - 20*c
			v := (2*c - prev[i] + kLap*lap) * damp[i]
			if v > 4.5 {
				v = 4.5
			} else if v < -4.5 {
				v = -4.5
			}
			next[i] = v
		}
	}
	// Soft Neumann-like boundary (damped copy of interior neighbour) so waves don't hard-clip.
	for x := 0; x < ripW; x++ {
		next[x] = next[ripW+x] * 0.55
		next[(ripH-1)*ripW+x] = next[(ripH-2)*ripW+x] * 0.55
	}
	for y := 0; y < ripH; y++ {
		row := y * ripW
		next[row] = next[row+1] * 0.55
		next[row+ripW-1] = next[row+ripW-2] * 0.55
	}
	f.prev, f.curr, f.next = f.curr, f.next, f.prev
}

// injectDrop stamps a smooth water-impact crater and rim into the wave field at (gx, gy).
// Bigger drops (Enter) carve a deeper, wider crater with a subtle raised collar, producing a
// crisp multi-ring gravity-capillary wave train.
func (f *ripField) injectDrop(gx, gy, radius, amp float64) {
	if radius < 1.0 {
		radius = 1.0
	}
	span := int(math.Ceil(radius * 2.6))
	x0 := max(1, int(math.Floor(gx))-span)
	x1 := min(ripW-2, int(math.Ceil(gx))+span)
	y0 := max(1, int(math.Floor(gy))-span)
	y1 := min(ripH-2, int(math.Ceil(gy))+span)
	invR2 := 1.0 / (radius * radius)
	for y := y0; y <= y1; y++ {
		dy := float64(y) - gy
		row := y * ripW
		for x := x0; x <= x1; x++ {
			dx := float64(x) - gx
			r2 := (dx*dx + dy*dy) * invR2
			if r2 > 6.5 {
				continue
			}
			// Negative Mexican-hat profile: central depression + gentle displaced rim.
			e := math.Exp(-r2)
			delta := float32(-amp * (1.0 - 0.38*r2) * e)
			idx := row + x
			f.curr[idx] += delta
			// Slight downward velocity bias (curr deeper than prev) launches a strong outward crest.
			f.prev[idx] += delta * 0.35
		}
	}
}

// peakAmplitude returns the maximum |h| currently on the water surface (used for HUD readout).
func (f *ripField) peakAmplitude() float64 {
	var best float32
	for _, v := range f.curr {
		if v < 0 {
			v = -v
		}
		if v > best {
			best = v
		}
	}
	return float64(best)
}

// sampleBilinear samples surface height and central-difference slopes (dh/dx, dh/dy) at grid
// coordinates (gx, gy).
func (f *ripField) sampleBilinear(gx, gy float64) (h, dhdx, dhdy float64) {
	if gx < 1 {
		gx = 1
	} else if gx > ripW-2.001 {
		gx = ripW - 2.001
	}
	if gy < 1 {
		gy = 1
	} else if gy > ripH-2.001 {
		gy = ripH - 2.001
	}
	x0 := int(gx)
	y0 := int(gy)
	wx := gx - float64(x0)
	wy := gy - float64(y0)

	curr := f.curr
	at := func(x, y int) float64 { return float64(curr[y*ripW+x]) }
	h00 := at(x0, y0)
	h10 := at(x0+1, y0)
	h01 := at(x0, y0+1)
	h11 := at(x0+1, y0+1)

	top := h00 + (h10-h00)*wx
	bot := h01 + (h11-h01)*wx
	h = top + (bot-top)*wy

	// Bilinear gradient in grid coordinates.
	dhdx = (h10-h00)*(1-wy) + (h11-h01)*wy
	dhdy = (h01-h00)*(1-wx) + (h11-h10)*wx
	return h, dhdx, dhdy
}
