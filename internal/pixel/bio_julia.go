package pixel

// /pixel julia — placeholder until the scene is drawn.

type juliaBio struct{}

const (
	juliaToast    = "✦ julia · (placeholder) · Enter does nothing yet"
	juliaAnimated = false
)

func (s *juliaBio) advance(st ambientState, tick int) {}

func (s *juliaBio) send(st ambientState, tick int) {}

func (s *juliaBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *juliaBio) readout(st ambientState, tick int) string { return "julia" }
