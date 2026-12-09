package pixel

// /pixel chromatin — placeholder until the scene is drawn.

type chromatinBio struct{}

const (
	chromatinToast    = "✦ chromatin · (placeholder) · Enter does nothing yet"
	chromatinAnimated = false
)

func (s *chromatinBio) advance(st ambientState, tick int) {}

func (s *chromatinBio) send(st ambientState, tick int) {}

func (s *chromatinBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *chromatinBio) readout(st ambientState, tick int) string { return "chromatin" }
