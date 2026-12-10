package pixel

// /pixel chirp — placeholder until the scene is drawn.

type chirpBio struct{}

const (
	chirpToast    = "✦ chirp · (placeholder) · Enter does nothing yet"
	chirpAnimated = false
)

func (s *chirpBio) advance(st ambientState, tick int) {}

func (s *chirpBio) send(st ambientState, tick int) {}

func (s *chirpBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *chirpBio) readout(st ambientState, tick int) string { return "chirp" }
