package pixel

// The biology, molecular, physics and maths scenes: dna, neuron, mitosis, physarum, turing,
// ants, abyss, atp, phage, chromatin, orbital, antenna, lorenz, mandelbrot, julia, apollonian, penrose, primes, sunflower, fourier,
// zeta, hopf and tesseract. Each lives in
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
	dna        dnaBio
	neuron     neuronBio
	mitosis    mitosisBio
	physarum   physarumBio
	turing     turingBio
	ants       antsBio
	abyss      abyssBio
	atp        atpBio
	phage      phageBio
	chromatin  chromatinBio
	orbital    orbitalBio
	antenna    antennaBio
	lorenz     lorenzBio
	mandelbrot mandelbrotBio
	chirp      chirpBio
	julia      juliaBio
	apollonian apollonianBio
	penrose    penroseBio
	primes     primesBio
	sunflower  sunflowerBio
	fourier    fourierBio
	zeta       zetaBio
	hopf       hopfBio
	tesseract  tesseractBio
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
	case SceneATP:
		return &b.atp
	case ScenePhage:
		return &b.phage
	case SceneChromatin:
		return &b.chromatin
	case SceneOrbital:
		return &b.orbital
	case SceneAntenna:
		return &b.antenna
	case SceneLorenz:
		return &b.lorenz
	case SceneMandelbrot:
		return &b.mandelbrot
	case SceneChirp:
		return &b.chirp
	case SceneJulia:
		return &b.julia
	case SceneApollonian:
		return &b.apollonian
	case ScenePenrose:
		return &b.penrose
	case ScenePrimes:
		return &b.primes
	case SceneSunflower:
		return &b.sunflower
	case SceneFourier:
		return &b.fourier
	case SceneZeta:
		return &b.zeta
	case SceneHopf:
		return &b.hopf
	case SceneTesseract:
		return &b.tesseract
	}
	return nil
}

func isBio(s Scene) bool {
	switch s {
	case SceneDNA, SceneNeuron, SceneMitosis, ScenePhysarum, SceneTuring, SceneAnts, SceneAbyss,
		SceneATP, ScenePhage, SceneChromatin, SceneOrbital,
		SceneAntenna, SceneLorenz, SceneMandelbrot, SceneChirp,
		SceneJulia, SceneApollonian, ScenePenrose, ScenePrimes, SceneSunflower, SceneFourier, SceneZeta, SceneHopf, SceneTesseract:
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
	case SceneATP:
		return atpToast, true
	case ScenePhage:
		return phageToast, true
	case SceneChromatin:
		return chromatinToast, true
	case SceneOrbital:
		return orbitalToast, true
	case SceneAntenna:
		return antennaToast, true
	case SceneLorenz:
		return lorenzToast, true
	case SceneMandelbrot:
		return mandelbrotToast, true
	case SceneChirp:
		return chirpToast, true
	case SceneJulia:
		return juliaToast, true
	case SceneApollonian:
		return apollonianToast, true
	case ScenePenrose:
		return penroseToast, true
	case ScenePrimes:
		return primesToast, true
	case SceneSunflower:
		return sunflowerToast, true
	case SceneFourier:
		return fourierToast, true
	case SceneZeta:
		return zetaToast, true
	case SceneHopf:
		return hopfToast, true
	case SceneTesseract:
		return tesseractToast, true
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
	case SceneATP:
		return atpAnimated
	case ScenePhage:
		return phageAnimated
	case SceneChromatin:
		return chromatinAnimated
	case SceneOrbital:
		return orbitalAnimated
	case SceneAntenna:
		return antennaAnimated
	case SceneLorenz:
		return lorenzAnimated
	case SceneMandelbrot:
		return mandelbrotAnimated
	case SceneChirp:
		return chirpAnimated
	case SceneJulia:
		return juliaAnimated
	case SceneApollonian:
		return apollonianAnimated
	case ScenePenrose:
		return penroseAnimated
	case ScenePrimes:
		return primesAnimated
	case SceneSunflower:
		return sunflowerAnimated
	case SceneFourier:
		return fourierAnimated
	case SceneZeta:
		return zetaAnimated
	case SceneHopf:
		return hopfAnimated
	case SceneTesseract:
		return tesseractAnimated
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
