package pixel

// /pixel slits — placeholder until the scene is drawn.

type slitsBio struct{}

const (
	slitsToast    = "✦ slits · (placeholder) · Enter does nothing yet"
	slitsAnimated = false
)

func (s *slitsBio) advance(st ambientState, tick int) {}

func (s *slitsBio) send(st ambientState, tick int) {}

func (s *slitsBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *slitsBio) readout(st ambientState, tick int) string { return "slits" }
