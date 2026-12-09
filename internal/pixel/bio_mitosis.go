package pixel

// /pixel mitosis — placeholder until the scene is drawn.

type mitosisBio struct{}

const (
	mitosisToast    = "✦ mitosis · (placeholder) · Enter does nothing yet"
	mitosisAnimated = false
)

func (s *mitosisBio) advance(st ambientState, tick int) {}

func (s *mitosisBio) send(st ambientState, tick int) {}

func (s *mitosisBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *mitosisBio) readout(st ambientState, tick int) string { return "mitosis" }
