package pixel

// /pixel sunflower — placeholder until the scene is drawn.

type sunflowerBio struct{}

const (
	sunflowerToast    = "✦ sunflower · (placeholder) · Enter does nothing yet"
	sunflowerAnimated = false
)

func (s *sunflowerBio) advance(st ambientState, tick int) {}

func (s *sunflowerBio) send(st ambientState, tick int) {}

func (s *sunflowerBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *sunflowerBio) readout(st ambientState, tick int) string { return "sunflower" }
