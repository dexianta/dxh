package pixel

// /pixel abyss — placeholder until the scene is drawn.

type abyssBio struct{}

const (
	abyssToast    = "✦ abyss · (placeholder) · Enter does nothing yet"
	abyssAnimated = false
)

func (s *abyssBio) advance(st ambientState, tick int) {}

func (s *abyssBio) send(st ambientState, tick int) {}

func (s *abyssBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *abyssBio) readout(st ambientState, tick int) string { return "abyss" }
