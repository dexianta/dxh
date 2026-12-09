package pixel

// /pixel tesseract — placeholder until the scene is drawn.

type tesseractBio struct{}

const (
	tesseractToast    = "✦ tesseract · (placeholder) · Enter does nothing yet"
	tesseractAnimated = false
)

func (s *tesseractBio) advance(st ambientState, tick int) {}

func (s *tesseractBio) send(st ambientState, tick int) {}

func (s *tesseractBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *tesseractBio) readout(st ambientState, tick int) string { return "tesseract" }
