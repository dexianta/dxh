package pixel

// /pixel lorenz — placeholder until the scene is drawn.

type lorenzBio struct{}

const (
	lorenzToast    = "✦ lorenz · (placeholder) · Enter does nothing yet"
	lorenzAnimated = false
)

func (s *lorenzBio) advance(st ambientState, tick int) {}

func (s *lorenzBio) send(st ambientState, tick int) {}

func (s *lorenzBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *lorenzBio) readout(st ambientState, tick int) string { return "lorenz" }
