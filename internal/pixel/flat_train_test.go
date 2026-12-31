package pixel

import "testing"

// trainWindow is a terminal window for the train to run through: its size, and the anchor beside
// the prose in it.
func trainWindow(cols, rows int) spaceAnchor {
	return NewAnchor(float64(cols+105), float64(rows)*2, float64(cols-107)*.95, 8, float64(rows-6)*4, 8, float64(rows-6)*4)
}

// The cab's end is drawn for whole cells, so it has to stand on them; and however small the train
// is, there's a gap between any two of its windows.
func TestFlatTrainKeepsItsLines(t *testing.T) {
	for _, size := range [][2]int{{289, 89}, {333, 90}, {240, 70}, {200, 60}} {
		mo := Motion{Seed: 7}
		mo.Step(SceneTrain, true)
		an, st := trainWindow(size[0], size[1]), mo.state(SceneTrain)
		c := &dotCanvas{w: size[0] * 2, h: size[1] * 4}
		c.ink, c.mat = make([]uint8, c.w*c.h), make([]pixelMat, c.w*c.h)
		v := onCells(layTrain(newPen(c, an), an, st))
		if x, y, wide := cabCorner(v); x%fineW != 0 || y%fineH != 0 || wide < 12 {
			t.Errorf("%v: the cab's end is off the cells: corner (%d, %d), %d wide", size, x, y, wide)
		}
		cab, second := carriages(st)
		for _, q := range []*carriage{&cab, &second} {
			x0 := iround(v.at(q.s0+q.long, trainHalf, 2).x)
			cols, laid := q.columns(v, x0, iround(v.at(q.s0, trainHalf, 2).x)-x0)
			runs, last := 0, uint8(colPlain)
			for _, col := range cols {
				if col >= colWindow && last < colWindow {
					runs++
				}
				last = col
			}
			if runs != laid || laid < 2 {
				t.Errorf("%v: %d windows stand apart of the %d in the carriage at %.0f m", size, runs, laid, q.s0)
			}
		}
	}
}

// The mountains move in whole steps: from one frame to the next most of the picture above the
// train is the same.
func TestFlatTrainMountainsHoldStill(t *testing.T) {
	an := trainWindow(289, 89)
	for _, seed := range []uint32{7, 15} {
		mo := Motion{Seed: seed}
		for range 500 {
			mo.Step(SceneTrain, true)
		}
		var prev map[[2]int][3]uint8
		still, frames := 0, 60
		for range frames {
			mo.Advance(SceneTrain, true, 50.0/120)
			f := mo.FrameHD(SceneTrain, 289, 89, an, HDOptions{HalfBlock: true, Fine: true, CropTop: 2, CropBottom: 82})
			now := map[[2]int][3]uint8{}
			for i := 0; i < len(f.Image.Pix); i += 4 {
				x, y := f.MinCol*fineW+i/4%(f.BoxCols*fineW), f.MinRow*fineH+i/4/(f.BoxCols*fineW)
				if p := f.Image.Pix[i:]; p[3] != 0 && y < 165 {
					now[[2]int{x, y}] = [3]uint8{p[0], p[1], p[2]}
				}
			}
			moved := 0
			for at, c := range now {
				if prev[at] != c {
					moved++
				}
			}
			if len(now) < 1000 {
				t.Fatalf("seed %d: only %d pixels of mountain", seed, len(now))
			}
			if moved*20 < len(now) {
				still++
			}
			prev = now
		}
		if still < frames*2/3 {
			t.Errorf("seed %d: the mountains hold still in only %d of %d frames", seed, still, frames)
		}
	}
}
