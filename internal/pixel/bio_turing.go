package pixel

// /pixel turing — placeholder until the scene is drawn.

type turingBio struct{}

const (
	turingToast    = "✦ turing · (placeholder) · Enter does nothing yet"
	turingAnimated = false
)

func (s *turingBio) advance(st ambientState, tick int) {}

func (s *turingBio) send(st ambientState, tick int) {}

func (s *turingBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *turingBio) readout(st ambientState, tick int) string { return "turing" }
