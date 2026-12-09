package pixel

// /pixel neuron — placeholder until the scene is drawn.

type neuronBio struct{}

const (
	neuronToast    = "✦ neuron · (placeholder) · Enter does nothing yet"
	neuronAnimated = false
)

func (s *neuronBio) advance(st ambientState, tick int) {}

func (s *neuronBio) send(st ambientState, tick int) {}

func (s *neuronBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *neuronBio) readout(st ambientState, tick int) string { return "neuron" }
