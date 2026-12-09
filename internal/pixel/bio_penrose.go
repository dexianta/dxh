package pixel

// /pixel penrose — placeholder until the scene is drawn.

type penroseBio struct{}

const (
	penroseToast    = "✦ penrose · (placeholder) · Enter does nothing yet"
	penroseAnimated = false
)

func (s *penroseBio) advance(st ambientState, tick int) {}

func (s *penroseBio) send(st ambientState, tick int) {}

func (s *penroseBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *penroseBio) readout(st ambientState, tick int) string { return "penrose" }
