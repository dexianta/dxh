package pixel

// /pixel orbital — placeholder until the scene is drawn.

type orbitalBio struct{}

const (
	orbitalToast    = "✦ orbital · (placeholder) · Enter does nothing yet"
	orbitalAnimated = false
)

func (s *orbitalBio) advance(st ambientState, tick int) {}

func (s *orbitalBio) send(st ambientState, tick int) {}

func (s *orbitalBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *orbitalBio) readout(st ambientState, tick int) string { return "orbital" }
