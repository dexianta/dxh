package pixel

const (
	duelToast    = "✦ duel · a samurai and a wandering monk spar, a move a keystroke · Enter is the clash"
	duelAnimated = false
)

type duelBio struct{}

func (s *duelBio) advance(st ambientState, tick int) {}
func (s *duelBio) send(st ambientState, tick int)    {}
func (s *duelBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	c.use(matDuelGround)
	for y := 1; y < c.h; y += 7 {
		for x := (y * 5) % 11; x < c.w; x += 11 {
			c.set(x, y, inkFar)
		}
	}
	c.use(matDuelMoon)
	c.disc(an.cx, an.cy, 24, inkMid, nil)
}
func (s *duelBio) readout(st ambientState, tick int) string { return "en garde" }
