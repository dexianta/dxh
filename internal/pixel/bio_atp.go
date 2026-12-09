package pixel

// /pixel atp — placeholder until the scene is drawn.

type atpBio struct{}

const (
	atpToast    = "✦ atp · (placeholder) · Enter does nothing yet"
	atpAnimated = false
)

func (s *atpBio) advance(st ambientState, tick int) {}

func (s *atpBio) send(st ambientState, tick int) {}

func (s *atpBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *atpBio) readout(st ambientState, tick int) string { return "atp" }
