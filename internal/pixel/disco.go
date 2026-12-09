package pixel

import "math"

// /pixel disco: the whole chat becomes a dance room. A faceted mirror ball hangs over the
// open space, its reflections sweep across every blank wall, coloured beams swing down,
// an LED floor flips on each beat and three dancers keep time. Your typing is the beat:
// type faster and the ball spins faster, the floor changes quicker and the dancers speed
// up; stop and the room freezes like a photograph. Enter drops the bass.

const (
	discoBeatDots = 8.0  // dots of travel per beat (≈125 bpm at a normal typing pace)
	discoSpinDots = 55.0 // dots of travel per radian of ball spin
)

var discoColors = []pixelMat{matDiscoPink, matDiscoCyan, matDiscoYellow, matDiscoGreen, matDiscoPurple, matDiscoOrange}

func discoBeat(pos float64) int { return int(math.Floor(pos / discoBeatDots)) }

// Dancer poses, 7×12 dots: arms up, the point, arms out, the point (mirrored at draw time).
var discoPoses = [][]string{
	{
		"#.....#",
		".#.#.#.",
		"..###..",
		"..###..",
		"...#...",
		"..###..",
		"..###..",
		"...#...",
		"..#.#..",
		"..#.#..",
		".#...#.",
		".#...#.",
	},
	{
		"......#",
		"...#.#.",
		"..####.",
		"..###..",
		"...#...",
		".####..",
		"#.###..",
		"...#...",
		"..#.#..",
		".#..#..",
		"#...#..",
		"....##.",
	},
	{
		".......",
		"...#...",
		"..###..",
		"..###..",
		"...#...",
		".#####.",
		"#.###.#",
		"...#...",
		"..#.#..",
		".#...#.",
		".#...#.",
		"##...##",
	},
}

func mirrorSprite(rows []string) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		b := []byte(r)
		for l, rr := 0, len(b)-1; l < rr; l, rr = l+1, rr-1 {
			b[l], b[rr] = b[rr], b[l]
		}
		out[i] = string(b)
	}
	return out
}

func drawDiscoField(c *dotCanvas, an spaceAnchor, pos, vel float64, event int) {
	w, h := float64(c.w), float64(c.h)
	beat := discoBeat(pos)
	spin := pos / discoSpinDots
	eventAge := 0
	if event > 0 {
		eventAge = pixelEventTicks - event
	}
	strobe := event > 0 && eventAge < 8 && eventAge%2 == 0

	// Ball position: hanging over the open area, a few rows below the top of that space.
	bx := an.cx
	rb := math.Max(6, math.Min(12, an.r*0.12))
	by := an.top + rb + 6
	floorTop := an.bottom - 12

	// 1. Soft cones of coloured light swinging down from the ball, widening and fading.
	for i := 0; i < 4; i++ {
		theta := math.Pi/2 + math.Sin(spin*0.8+float64(i)*1.7)*1.05
		mat := discoColors[(i+beat/2)%len(discoColors)]
		length := math.Hypot(w, h) * 0.7
		dx, dy := math.Cos(theta), math.Sin(theta)
		px, py := -dy, dx
		c.use(mat)
		for d := rb + 2; d < length; d += 0.7 {
			cx, cy := bx+dx*d, by+dy*d
			if cy >= floorTop || cx < -20 || cx > w+20 {
				break
			}
			hw := 0.6 + d*0.07
			base := 0.32 * (1 - d/length)
			for o := -hw; o <= hw; o += 0.7 {
				x, y := roundInt(cx+px*o), roundInt(cy+py*o)
				if y >= roundInt(floorTop) {
					continue
				}
				edge := 1 - (o/hw)*(o/hw)
				if dither(x, y, base*edge) {
					c.set(x, y, inkFar)
				}
			}
		}
	}

	// 2. Mirror-ball reflections sweeping across the walls (nearer ones move faster).
	n := int(math.Min(420, math.Max(80, w*h/240)))
	for i := 0; i < n; i++ {
		depth := 0.35 + 0.65*hash01(i, 801)
		x := wrapModF(hash01(i, 802)*w+spin*w*0.09*depth, w)
		y := hash01(i, 803) * floorTop
		mat := discoColors[int(hash01(i, 804)*float64(len(discoColors)))]
		ink := inkMid
		if depth > 0.8 {
			ink = inkNear
		}
		if strobe || (hash01(i+beat*7919, 805) < 0.06 && vel > 0) {
			mat, ink = matFlash, inkLight
		}
		c.use(mat)
		c.set(roundInt(x), roundInt(y), ink)
		if depth > 0.85 { // the nearest specks are little stars
			c.set(roundInt(x)-1, roundInt(y), ink)
			c.set(roundInt(x)+1, roundInt(y), ink)
			c.set(roundInt(x), roundInt(y)-1, ink)
			c.set(roundInt(x), roundInt(y)+1, ink)
		}
	}

	// 3. The LED dance floor, flipping on every beat.
	for y := floorTop; y < an.bottom && y < h; y++ {
		rowIdx := int((y - floorTop) / 4)
		for x := 0.0; x < w; x++ {
			tileX := int(x) / 8
			lit := hash01(tileX*31+rowIdx*977+beat*7919, 811) < 0.42 || (event > 0 && eventAge < 10)
			mat := discoColors[int(hash01(tileX*13+rowIdx*101+beat*31, 812)*float64(len(discoColors)))]
			if strobe {
				mat = matFlash
			}
			ix, iy := int(x), int(y)
			seam := ix%8 == 7 || int(y-floorTop)%4 == 3
			switch {
			case seam:
				continue
			case lit:
				c.use(mat)
				if dither(ix, iy, 0.62) {
					c.set(ix, iy, inkMid)
				}
			default:
				c.use(matDiscoFloor)
				if dither(ix, iy, 0.18) {
					c.set(ix, iy, inkFar)
				}
			}
		}
	}

	// 4. Dancers keeping time on the floor (the centre one wears the harness colour).
	for i, off := range []float64{-20, 0, 20} {
		pose := discoPoses[(beat+i)%len(discoPoses)]
		if (beat/2+i)%2 == 1 {
			pose = mirrorSprite(pose)
		}
		dx := roundInt(bx + off - 3)
		dy := roundInt(floorTop) - 12
		if (beat+i)%2 == 1 {
			dy++ // bounce on the off-beat
		}
		if i == 1 {
			c.use(matHero)
		} else {
			c.use(discoColors[(i*2+beat/4)%len(discoColors)])
		}
		c.sprite(dx, dy, pose)
	}

	// 5. The ball itself: a string, a cap, and a faceted silver sphere whose seams turn with
	// the spin while individual mirrors catch the light.
	c.use(matBallSilver)
	c.line(roundInt(bx), roundInt(an.top), roundInt(bx), roundInt(by-rb-1), inkNear)
	c.fillRect(roundInt(bx)-1, roundInt(by-rb-1), roundInt(bx)+1, roundInt(by-rb), inkNear)
	const facet = 0.42
	for y := int(by - rb); y <= int(by+rb); y++ {
		for x := int(bx - rb); x <= int(bx+rb); x++ {
			dx, dy := float64(x)-bx, float64(y)-by
			if dx*dx+dy*dy > rb*rb {
				continue
			}
			lat := math.Asin(clampF(-dy/rb, -1, 1))
			cl := math.Cos(lat)
			if cl < 0.05 {
				continue
			}
			lon := math.Asin(clampF(dx/(rb*cl), -1, 1)) + spin
			fl, ft := wrapModF(lon/facet, 1), wrapModF(lat/facet, 1)
			if fl < 0.22 || ft < 0.25 {
				continue // dark seams between the mirrors
			}
			fi, fj := int(math.Floor(lon/facet)), int(math.Floor(lat/facet))
			gl := hash01(fi*131+fj*17, 821)
			switch {
			case strobe || gl < 0.12:
				c.use(matFlash)
				c.set(x, y, inkLight)
			case gl < 0.22:
				c.use(discoColors[wrapMod(fi+fj+beat, len(discoColors))])
				c.set(x, y, inkLight)
			default:
				c.use(matBallSilver)
				c.set(x, y, inkNear)
			}
		}
	}

	// Enter: confetti tumbling from the ball.
	if event > 0 {
		for i := 0; i < 60; i++ {
			sx := bx + (hash01(i, 831)-0.5)*an.r*1.6
			sy := by + float64(eventAge)*2.2*(0.6+hash01(i, 832)) - hash01(i, 833)*10
			if sy < by || sy >= floorTop {
				continue
			}
			sx += math.Sin(sy*0.3+float64(i)) * 2
			c.use(discoColors[i%len(discoColors)])
			c.set(roundInt(sx), roundInt(sy), inkNear)
		}
	}
}
