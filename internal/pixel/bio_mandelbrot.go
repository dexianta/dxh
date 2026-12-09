package pixel

// /pixel mandelbrot — placeholder until the scene is drawn.

type mandelbrotBio struct{}

const (
	mandelbrotToast    = "✦ mandelbrot · (placeholder) · Enter does nothing yet"
	mandelbrotAnimated = false
)

func (s *mandelbrotBio) advance(st ambientState, tick int) {}

func (s *mandelbrotBio) send(st ambientState, tick int) {}

func (s *mandelbrotBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBioPlaceholder(c, an, st)
}

func (s *mandelbrotBio) readout(st ambientState, tick int) string { return "mandelbrot" }
