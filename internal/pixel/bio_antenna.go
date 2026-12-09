package pixel

// /pixel antenna — placeholder until the scene is drawn.

type antennaBio struct{}

const (
	antennaToast    = "✦ antenna · (placeholder) · Enter does nothing yet"
	antennaAnimated = false
)

func (s *antennaBio) advance(st ambientState, tick int) {}

func (s *antennaBio) send(st ambientState, tick int) {}

func (s *antennaBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *antennaBio) readout(st ambientState, tick int) string { return "antenna" }
