package pixel

// The biology scenes: dna, neuron, mitosis, physarum, turing, ants and abyss. Each lives in
// its own bio_<name>.go as a <name>Bio type holding whatever it remembers between frames
// (stateless scenes keep it empty), plus two constants:
//
//	<name>Toast    the one-line introduction shown when the scene is picked
//	<name>Animated true when the frame changes every tick even at rest
//
// Motion owns one of each and routes the scene's calls here.

// bioScene is what each biology scene implements.
type bioScene interface {
	// advance moves the scene one 120 ms tick on, only while it is shown. Simulations step
	// here, never in draw, so their pace doesn't depend on how often frames are drawn.
	advance(st ambientState, tick int)
	// send is Enter while the scene is shown.
	send(st ambientState, tick int)
	// draw paints the current frame. It may set up a simulation lazily (the first frame may
	// come before any advance) but must not move time on.
	draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int)
	// readout is the HUD's live figure.
	readout(st ambientState, tick int) string
}

type bioScenes struct {
	dna      dnaBio
	neuron   neuronBio
	mitosis  mitosisBio
	physarum physarumBio
	turing   turingBio
	ants     antsBio
	abyss    abyssBio
}

func (b *bioScenes) of(s Scene) bioScene {
	switch s {
	case SceneDNA:
		return &b.dna
	case SceneNeuron:
		return &b.neuron
	case SceneMitosis:
		return &b.mitosis
	case ScenePhysarum:
		return &b.physarum
	case SceneTuring:
		return &b.turing
	case SceneAnts:
		return &b.ants
	case SceneAbyss:
		return &b.abyss
	}
	return nil
}

func isBio(s Scene) bool {
	switch s {
	case SceneDNA, SceneNeuron, SceneMitosis, ScenePhysarum, SceneTuring, SceneAnts, SceneAbyss:
		return true
	}
	return false
}

func bioToast(s Scene) (string, bool) {
	switch s {
	case SceneDNA:
		return dnaToast, true
	case SceneNeuron:
		return neuronToast, true
	case SceneMitosis:
		return mitosisToast, true
	case ScenePhysarum:
		return physarumToast, true
	case SceneTuring:
		return turingToast, true
	case SceneAnts:
		return antsToast, true
	case SceneAbyss:
		return abyssToast, true
	}
	return "", false
}

func bioAnimated(s Scene) bool {
	switch s {
	case SceneDNA:
		return dnaAnimated
	case SceneNeuron:
		return neuronAnimated
	case SceneMitosis:
		return mitosisAnimated
	case ScenePhysarum:
		return physarumAnimated
	case SceneTuring:
		return turingAnimated
	case SceneAnts:
		return antsAnimated
	case SceneAbyss:
		return abyssAnimated
	}
	return false
}

// drawBioPlaceholder stands in for a scene that isn't drawn yet: a sparse dot field and a soft
// disc at the anchor.
func drawBioPlaceholder(c *dotCanvas, an spaceAnchor, st ambientState) {
	c.use(matFlash)
	for y := 1; y < c.h; y += 7 {
		for x := (y * 5) % 11; x < c.w; x += 11 {
			c.set(x, y, inkFar)
		}
	}
	r := 24
	shift := int(wrapModF(st.pos+st.drift, 8))
	for y := -r; y <= r; y++ {
		for x := -r; x <= r; x++ {
			if x*x+y*y <= r*r && (x+y)%2 == 0 {
				c.set(int(an.cx)+x+shift, int(an.cy)+y, inkMid)
			}
		}
	}
}
