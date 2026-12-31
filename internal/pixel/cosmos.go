package pixel

// Space scenes drawn behind the whole chat (like warp), anchored in the open area to the
// right of the prose. Everything turns with distance travelled (pixelPos), so typing drives
// the motion and the sky freezes the moment you stop.

// spaceAnchor is where a centred space object sits, in dots: centre and horizontal radius,
// plus the open area's top (the "ceiling", below the floating cards) and bottom (the floor).
type spaceAnchor struct {
	cx, cy, r           float64
	top, bottom         float64 // open area below the floating cards (dots)
	chatTop, chatBottom float64 // the whole chat area (dots), for full-screen scenes
	cards               float64 // how much of its right the floating cards may cover (dots)
	behind              bool    // the chat's text covers its middle: there's no room beside it
}

// drawBackdropStars scatters a sparse, still field of distant stars.
func drawBackdropStars(c *dotCanvas, salt uint32, density float64) {
	n := int(float64(c.w*c.h) * density)
	for i := 0; i < n; i++ {
		x := int(hash01(i, salt) * float64(c.w))
		y := int(hash01(i, salt+1) * float64(c.h))
		ink, mat := inkFar, matWarpFar
		if hash01(i, salt+2) < 0.18 {
			ink, mat = inkMid, matWarpMid
		}
		c.use(mat)
		c.set(x, y, ink)
	}
}
