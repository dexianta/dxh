package pixel

// /pixel fourier — placeholder until the scene is drawn.

type fourierBio struct{}

const (
	fourierToast    = "✦ fourier · (placeholder) · Enter does nothing yet"
	fourierAnimated = false
)

func (s *fourierBio) advance(st ambientState, tick int) {}

func (s *fourierBio) send(st ambientState, tick int) {}

func (s *fourierBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *fourierBio) readout(st ambientState, tick int) string { return "fourier" }
