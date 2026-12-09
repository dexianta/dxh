package pixel

// /pixel phage — placeholder until the scene is drawn.

type phageBio struct{}

const (
	phageToast    = "✦ phage · (placeholder) · Enter does nothing yet"
	phageAnimated = false
)

func (s *phageBio) advance(st ambientState, tick int) {}

func (s *phageBio) send(st ambientState, tick int) {}

func (s *phageBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *phageBio) readout(st ambientState, tick int) string { return "phage" }
