package pixel

// /pixel primes — placeholder until the scene is drawn.

type primesBio struct{}

const (
	primesToast    = "✦ primes · (placeholder) · Enter does nothing yet"
	primesAnimated = false
)

func (s *primesBio) advance(st ambientState, tick int) {}

func (s *primesBio) send(st ambientState, tick int) {}

func (s *primesBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *primesBio) readout(st ambientState, tick int) string { return "primes" }
