package pixel

// /pixel dna — placeholder until the scene is drawn.

type dnaBio struct{}

const (
	dnaToast    = "✦ dna · (placeholder) · Enter does nothing yet"
	dnaAnimated = false
)

func (s *dnaBio) advance(st ambientState, tick int) {}

func (s *dnaBio) send(st ambientState, tick int) {}

func (s *dnaBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *dnaBio) readout(st ambientState, tick int) string { return "dna" }
