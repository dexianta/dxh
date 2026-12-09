package pixel

// /pixel zeta — placeholder until the scene is drawn.

type zetaBio struct{}

const (
	zetaToast    = "✦ zeta · (placeholder) · Enter does nothing yet"
	zetaAnimated = false
)

func (s *zetaBio) advance(st ambientState, tick int) {}

func (s *zetaBio) send(st ambientState, tick int) {}

func (s *zetaBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *zetaBio) readout(st ambientState, tick int) string { return "zeta" }
