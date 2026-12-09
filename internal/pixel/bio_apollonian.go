package pixel

// /pixel apollonian — placeholder until the scene is drawn.

type apollonianBio struct{}

const (
	apollonianToast    = "✦ apollonian · (placeholder) · Enter does nothing yet"
	apollonianAnimated = false
)

func (s *apollonianBio) advance(st ambientState, tick int) {}

func (s *apollonianBio) send(st ambientState, tick int) {}

func (s *apollonianBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *apollonianBio) readout(st ambientState, tick int) string { return "apollonian" }
