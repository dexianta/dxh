package pixel

// /pixel hopf — placeholder until the scene is drawn.

type hopfBio struct{}

const (
	hopfToast    = "✦ hopf · (placeholder) · Enter does nothing yet"
	hopfAnimated = false
)

func (s *hopfBio) advance(st ambientState, tick int) {}

func (s *hopfBio) send(st ambientState, tick int) {}

func (s *hopfBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *hopfBio) readout(st ambientState, tick int) string { return "hopf" }
