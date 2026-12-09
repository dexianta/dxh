package pixel

// /pixel ants — placeholder until the scene is drawn.

type antsBio struct{}

const (
	antsToast    = "✦ ants · (placeholder) · Enter does nothing yet"
	antsAnimated = false
)

func (s *antsBio) advance(st ambientState, tick int) {}

func (s *antsBio) send(st ambientState, tick int) {}

func (s *antsBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *antsBio) readout(st ambientState, tick int) string { return "ants" }
