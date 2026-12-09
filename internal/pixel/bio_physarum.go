package pixel

// /pixel physarum — placeholder until the scene is drawn.

type physarumBio struct{}

const (
	physarumToast    = "✦ physarum · (placeholder) · Enter does nothing yet"
	physarumAnimated = false
)

func (s *physarumBio) advance(st ambientState, tick int) {}

func (s *physarumBio) send(st ambientState, tick int) {}

func (s *physarumBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *physarumBio) readout(st ambientState, tick int) string { return "physarum" }
