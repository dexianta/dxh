package pixel

import "strings"

// The scene registry: names, aliases, captions and the throttle physics every scene shares.

// pixelEventTicks is the micro-event's length (ticks) after Enter.
const pixelEventTicks = 18

type Scene string

const (
	SceneWarp       Scene = "warp"       // global starfield behind the chat
	SceneEuropa     Scene = "europa"     // mission-tour trajectory plot behind the chat
	SceneHole       Scene = "blackhole"  // black hole behind the chat
	SceneChirp      Scene = "chirp"      // two black holes spiral in and merge, shaking spacetime with gravitational waves
	SceneQuasar     Scene = "quasar"     // a quasar, zooming out from its disk to its million-light-year jets
	SceneSupernova  Scene = "supernova"  // a red supergiant's death: collapse, blast, remnant
	ScenePulsar     Scene = "pulsar"     // neutron star sweeping its beams
	SceneBinary     Scene = "binary"     // twin stars spiralling to a merger
	SceneComet      Scene = "comet"      // comet on its orbit round the sun
	SceneJupiter    Scene = "jupiter"    // Jupiter, the Great Red Spot and the Galilean moons
	SceneSaturn     Scene = "saturn"     // ringed planet with a probe diving through the rings
	SceneEarth      Scene = "earth"      // Earth from orbit, day into night
	SceneNebula     Scene = "nebula"     // star nursery: pillars of gas, newborn stars
	SceneCollision  Scene = "collision"  // two galaxies merging (N-body)
	SceneTransit    Scene = "transit"    // planets crossing a star, with its light curve
	SceneGalaxy     Scene = "galaxy"     // spiral galaxy
	SceneNeon       Scene = "neon"       // synthwave grid
	SceneAurora     Scene = "aurora"     // northern lights
	SceneRain       Scene = "rain"       // rainstorm
	SceneShore      Scene = "shore"      // a night shore; Enter lights the breakers bioluminescent blue
	ScenePond       Scene = "pond"       // rain on a still pond at night, rings spreading; Enter: a carp rises
	SceneEmbers     Scene = "embers"     // a campfire: curling flames over charred logs and glowing coals, embers rising; Enter: a gust of wind
	SceneIcefish    Scene = "icefish"    // an Inuit fisher from behind, jigging through the sea ice beside his igloo on an Arctic night; Enter: a catch
	SceneRocket     Scene = "rocket"     // a Saturn V climbing to orbit in about 12 minutes, then a coast: a 15-minute loop; Enter: the engines flare
	SceneSnow       Scene = "snow"       // snowfall / blizzard
	SceneCurrents   Scene = "currents"   // flow field
	SceneFireflies  Scene = "fireflies"  // wandering lights
	SceneStarlings  Scene = "starlings"  // a murmuration of starlings over a reed bed at dusk
	SceneDNA        Scene = "dna"        // a big tilted double helix, turning; Enter is UV damage and its repair
	SceneNeuron     Scene = "neuron"     // a neuron fires down a myelinated axon to a synapse
	SceneMitosis    Scene = "mitosis"    // a fruit-fly cell dividing, as a fluorescence micrograph
	ScenePhysarum   Scene = "physarum"   // a slime mould networking oat flakes in a dish
	SceneTuring     Scene = "turing"     // reaction–diffusion: spots morph into mazes, coral, worms
	SceneAnts       Scene = "ants"       // an ant colony finding the short way round with pheromone trails
	SceneAbyss      Scene = "abyss"      // the deep sea: jellyfish, glowing wakes, a burglar alarm
	SceneATP        Scene = "atp"        // ATP synthase: protons spin the rotor, three ATP every turn
	ScenePhage      Scene = "phage"      // bacteriophage T4 lands on E. coli and injects its genome
	SceneChromatin  Scene = "chromatin"  // fly from the DNA helix out to a whole chromosome and back
	SceneOrbital    Scene = "orbital"    // the hydrogen atom's electron clouds, quantum beats and photons
	SceneAntenna    Scene = "antenna"    // a dipole antenna: field loops pinch off and glide away as light
	SceneLorenz     Scene = "lorenz"     // the Lorenz attractor and the butterfly effect
	SceneMandelbrot Scene = "mandelbrot" // an endless dive into Seahorse Valley and back
	SceneJulia      Scene = "julia"      // Julia sets morphing as c walks the Mandelbrot set's edge
	SceneApollonian Scene = "apollonian" // an Apollonian gasket: circles in circles, forever
	ScenePenrose    Scene = "penrose"    // Penrose tiling: never repeating, zooming by the golden ratio
	ScenePrimes     Scene = "primes"     // the Ulam spiral: primes and their mysterious diagonals
	SceneSunflower  Scene = "sunflower"  // a sunflower head: seeds at the golden angle, Fibonacci spirals
	SceneFourier    Scene = "fourier"    // Fourier epicycles: spinning circles drawing a picture
	SceneZeta       Scene = "zeta"       // the Riemann zeta function on its critical line, through its zeros
	SceneHopf       Scene = "hopf"       // the Hopf fibration: linked circles filling 3D space
	SceneTesseract  Scene = "tesseract"  // a tesseract and the other 4D polytopes, rotating in 4D
)

// sceneOrder is the click-to-cycle order (and the /pixel option order).
var sceneOrder = []Scene{
	SceneWarp,
	SceneEuropa,
	SceneHole,
	SceneChirp,
	SceneQuasar,
	SceneSupernova,
	ScenePulsar,
	SceneBinary,
	SceneComet,
	SceneSaturn,
	SceneJupiter,
	SceneEarth,
	SceneNebula,
	SceneCollision,
	SceneTransit,
	SceneGalaxy,
	SceneNeon,
	SceneAurora,
	SceneRain,
	SceneShore,
	ScenePond,
	SceneEmbers,
	SceneIcefish,
	SceneRocket,
	SceneSnow,
	SceneCurrents,
	SceneFireflies,
	SceneStarlings,
	SceneDNA,
	SceneChromatin,
	SceneNeuron,
	SceneMitosis,
	ScenePhysarum,
	SceneTuring,
	SceneAnts,
	SceneAbyss,
	SceneATP,
	ScenePhage,
	SceneOrbital,
	SceneAntenna,
	SceneLorenz,
	SceneMandelbrot,
	SceneJulia,
	SceneApollonian,
	ScenePenrose,
	ScenePrimes,
	SceneSunflower,
	SceneFourier,
	SceneZeta,
	SceneHopf,
	SceneTesseract,
}

// Alias maps a /pixel argument (or a persisted value) to a scene.
func Alias(raw string) (Scene, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "warp", "space", "stars", "starfield", "hyperspace":
		return SceneWarp, true
	case "europa", "clipper", "tour", "trajectory", "orbit", "orbits", "planets", "solar", "system", "orrery":
		return SceneEuropa, true
	case "blackhole", "black-hole", "hole", "singularity", "horizon":
		return SceneHole, true
	case "chirp", "gw", "gravitational", "gravitational-wave", "gravitational-waves", "gravwave", "gravwaves", "ligo", "gw150914", "ringdown", "bbh", "black-hole-merger", "bh-merger":
		return SceneChirp, true
	case "quasar", "qso", "agn", "blazar", "3c273", "radio-galaxy", "radiogalaxy", "cygnus-a":
		return SceneQuasar, true
	case "supernova", "sn", "betelgeuse", "supergiant", "cas-a", "casa", "1987a", "sn1987a", "remnant":
		return SceneSupernova, true
	case "pulsar", "neutron", "neutronstar", "lighthouse", "magnetar":
		return ScenePulsar, true
	case "binary", "twin", "twins", "binarystar", "binary-star", "merger", "kilonova", "inspiral":
		return SceneBinary, true
	case "comet", "halley", "tail":
		return SceneComet, true
	case "jupiter", "jovian", "galilean", "io", "ganymede", "callisto", "redspot", "red-spot", "grs", "sl9":
		return SceneJupiter, true
	case "saturn", "rings", "ringed", "cassini":
		return SceneSaturn, true
	case "earth", "iss", "planet", "home", "blue":
		return SceneEarth, true
	case "nebula", "pillars", "nursery", "creation":
		return SceneNebula, true
	case "collision", "merger-galaxies", "antennae", "collide", "mice", "tidal":
		return SceneCollision, true
	case "transit", "exoplanet", "exoplanets", "kepler", "lightcurve", "planet-hunter":
		return SceneTransit, true
	case "galaxy", "spiral", "milkyway":
		return SceneGalaxy, true
	case "neon", "synthwave", "outrun", "grid", "retro":
		return SceneNeon, true
	case "aurora", "borealis", "northern", "lights":
		return SceneAurora, true
	case "rain", "storm", "rainstorm", "thunder":
		return SceneRain, true
	case "shore", "waves", "surf", "beach", "tide", "seashore", "coast":
		return SceneShore, true
	case "pond", "ripples", "koi", "carp", "puddle":
		return ScenePond, true
	case "embers", "ember", "campfire", "fire", "sparks", "bonfire", "hearth":
		return SceneEmbers, true
	case "icefish", "ice-fish", "ice-fishing", "icefishing", "ice", "fishing", "fish", "angler", "lake", "frozen", "frozen-lake":
		return SceneIcefish, true
	case "rocket", "launch", "liftoff", "saturnv", "saturn-v", "saturn5":
		return SceneRocket, true
	case "snow", "blizzard", "winter", "snowfall":
		return SceneSnow, true
	case "currents", "current", "flow", "wind", "flowfield":
		return SceneCurrents, true
	case "fireflies", "firefly", "glow":
		return SceneFireflies, true
	case "starlings", "starling", "murmuration", "birds", "flock", "murmur": // "murmuration" was its first name
		return SceneStarlings, true
	case "dna", "helix", "double-helix", "doublehelix", "genome", "gene", "genes", "nucleotide", "nucleotides":
		return SceneDNA, true
	case "neuron", "neurons", "brain", "synapse", "axon", "spike", "nerve", "neural", "action-potential", "myelin", "dendrite":
		return SceneNeuron, true
	case "mitosis", "cell", "cells", "division", "cell-division", "celldivision", "chromosome", "chromosomes", "spindle", "cytokinesis":
		return SceneMitosis, true
	case "physarum", "slime", "slimemold", "slime-mold", "slimemould", "slime-mould", "mold", "mould", "plasmodium":
		return ScenePhysarum, true
	case "turing", "reaction-diffusion", "reactiondiffusion", "morphogenesis", "morphogen", "gray-scott", "grayscott", "spots", "stripes", "leopard", "zebra", "labyrinth":
		return SceneTuring, true
	case "ants", "ant", "colony", "anthill", "pheromone", "pheromones", "formica", "foraging", "stigmergy":
		return SceneAnts, true
	case "abyss", "deep", "deepsea", "deep-sea", "jellyfish", "jelly", "jellies", "ocean", "sea", "plankton", "bioluminescence", "atolla", "midnight":
		return SceneAbyss, true
	case "atp", "atp-synthase", "atpsynthase", "synthase", "rotor", "rotary", "proton", "mitochondria", "mitochondrion", "atpase", "f1fo", "fof1", "complex-v":
		return SceneATP, true
	case "phage", "bacteriophage", "t4", "virus", "lander", "myovirus", "t-even":
		return ScenePhage, true
	case "chromatin", "nucleosome", "nucleosomes", "histone", "histones", "packing", "fibre", "fiber":
		return SceneChromatin, true
	case "orbital", "orbitals", "atom", "hydrogen", "electron", "quantum", "wavefunction", "schrodinger", "schrödinger":
		return SceneOrbital, true
	case "antenna", "dipole", "radiation", "radio", "hertz", "em", "electromagnetic", "maxwell", "transmitter", "rf", "broadcast":
		return SceneAntenna, true
	case "lorenz", "attractor", "butterfly", "chaos", "strange-attractor", "butterfly-effect", "lorenz63":
		return SceneLorenz, true
	case "mandelbrot", "mandel", "fractal", "fractals", "seahorse", "minibrot":
		return SceneMandelbrot, true
	case "julia", "julia-set", "juliaset", "rabbit", "douady", "basilica", "san-marco", "siegel":
		return SceneJulia, true
	case "apollonian", "gasket", "apollo", "circle-packing", "descartes", "circles":
		return SceneApollonian, true
	case "penrose", "tiling", "tiles", "kites", "darts", "kite", "dart", "aperiodic", "quasicrystal":
		return ScenePenrose, true
	case "primes", "prime", "ulam", "prime-spiral", "ulam-spiral", "sacks":
		return ScenePrimes, true
	case "sunflower", "phyllotaxis", "golden-angle", "golden", "fibonacci", "vogel":
		return SceneSunflower, true
	case "fourier", "epicycles", "epicycle", "series", "dft":
		return SceneFourier, true
	case "zeta", "riemann", "riemann-zeta", "critical-line", "zeros", "rh":
		return SceneZeta, true
	case "hopf", "fibration", "hopf-fibration", "villarceau", "s3", "linked":
		return SceneHopf, true
	case "tesseract", "4d", "hypercube", "polytope", "polytopes", "4-cube", "24-cell", "600-cell", "120-cell":
		return SceneTesseract, true
	}
	return "", false
}

// Parse resolves a scene name or alias, falling back to warp.
func Parse(raw string) Scene {
	if s, ok := Alias(raw); ok {
		return s
	}
	return SceneWarp
}

// Next is the scene after cur in cycle order.
func Next(cur Scene) Scene {
	for i, s := range sceneOrder {
		if s == cur {
			return sceneOrder[(i+1)%len(sceneOrder)]
		}
	}
	return SceneWarp
}

// Label is the scene's name (warp for the zero Scene).
func Label(s Scene) string {
	if s == "" {
		return string(SceneWarp)
	}
	return string(s)
}

// Title is the quiet gallery-label caption in the corner HUD.
func Title(s Scene) string {
	switch s {
	case SceneHole:
		return "event horizon"
	case SceneWarp, SceneEuropa, SceneQuasar, SceneSupernova, ScenePulsar, SceneBinary, SceneComet,
		SceneSaturn, SceneJupiter, SceneEarth, SceneNebula, SceneCollision, SceneTransit, SceneGalaxy, SceneNeon, SceneAurora,
		SceneRain, SceneShore, ScenePond, SceneEmbers, SceneIcefish, SceneRocket, SceneSnow, SceneCurrents, SceneFireflies, SceneStarlings,
		SceneDNA, SceneNeuron, SceneMitosis, ScenePhysarum, SceneTuring, SceneAnts, SceneAbyss,
		SceneATP, ScenePhage, SceneChromatin, SceneOrbital, SceneAntenna, SceneLorenz, SceneMandelbrot, SceneChirp,
		SceneJulia, SceneApollonian, ScenePenrose, ScenePrimes, SceneSunflower, SceneFourier, SceneZeta, SceneHopf, SceneTesseract:
		return string(s)
	default:
		return string(SceneWarp)
	}
}

const (
	pixelImpulseKey  = 0.42 // dots/tick added per typed character
	pixelImpulseEdit = 0.15 // backspace / deletions nudge it a little
	MaxVel           = 3.2  // the throttle's top speed (dots per tick)
	pixelFriction    = 0.86 // per 120ms tick → ~3s glide from cruising speed
	pixelDrag        = 0.01
	pixelStopVel     = 0.04
	pixelEaseTicks   = 4.0 // Motion.TypedEase's lag, in ticks (about half a second)
	pixelSendBoost   = 2.4
)

// Toast is the one-line introduction shown when a scene is picked.
func Toast(s Scene) string {
	switch {
	case s == SceneWarp:
		return "✦ warp · the faster you type, the faster you fly · Enter to jump"
	case s == SceneEuropa:
		return "✦ europa · typing is mission time — each loop joins the tour · Enter is a flyby"
	case s == SceneHole:
		return holeToast
	case s == SceneQuasar:
		return "✦ quasar · typing zooms out — from its disk to jets a million light-years long · Enter is a flare"
	case s == SceneSupernova:
		return "✦ supernova · typing is time — a giant star's last days · Enter sets it off"
	case s == ScenePulsar:
		return "✦ pulsar · typing spins it up · Enter is a glitch"
	case s == SceneBinary:
		return "✦ binary · typing is time — they spiral in and merge · Enter is a nova"
	case s == SceneComet:
		return "✦ comet · typing moves it along its orbit · Enter is an outburst"
	case s == SceneJupiter:
		return "✦ jupiter · typing is time — watch the moons cross · Enter drops a comet"
	case s == SceneSaturn:
		return "✦ saturn · typing flies the probe through the rings · Enter is its camera flash"
	case s == SceneEarth:
		return "✦ earth · typing flies the orbit, day into night · Enter is lightning below"
	case s == SceneNebula:
		return "✦ nebula · new stars switch on as you type · Enter is a supernova"
	case s == SceneCollision:
		return "✦ collision · typing is time — watch the tidal tails form · Enter is a starburst"
	case s == SceneTransit:
		return "✦ transit · typing is time — watch the light curve dip · Enter is a flare"
	case s == SceneGalaxy:
		return "✦ galaxy · typing spins it up · Enter lights a supernova"
	case s == SceneNeon:
		return "✦ neon · type to race the grid · Enter flares the sun"
	case s == SceneAurora:
		return "✦ aurora · typing brightens the lights · Enter is a solar flare"
	case s == SceneRain:
		return "✦ rain · type harder for a downpour · Enter brings lightning"
	case s == SceneShore:
		return "✦ shore · typing raises the surf · Enter lights the breakers blue"
	case s == ScenePond:
		return "✦ pond · typing brings the rain · Enter: a carp rises"
	case s == SceneEmbers:
		return "✦ embers · a bonfire · typing feeds it · Enter: a gust of wind"
	case s == SceneIcefish:
		return "✦ icefish · jigging beside an igloo on an Arctic night · typing blows the snow · Enter: a catch"
	case s == SceneRocket:
		return "✦ rocket · a Saturn V climbs to orbit · typing speeds the clock · Enter flares the engines"
	case s == SceneSnow:
		return "✦ snow · type fast for a blizzard · Enter sends a gust"
	case s == SceneCurrents:
		return "✦ currents · typing stirs the flow · Enter drops a vortex"
	case s == SceneFireflies:
		return "✦ fireflies · typing stirs them up · Enter makes them pulse together"
	case s == SceneStarlings:
		return "✦ starlings · typing makes the flock restless · Enter sends a falcon"
	}
	if t, ok := bioToast(s); ok {
		return t
	}
	return "✦ " + Title(s) + " · click the HUD to switch · /pixel off to hide"
}

// Scenes lists every scene in cycle order (the /pixel option order).
func Scenes() []Scene { return append([]Scene(nil), sceneOrder...) }

// Usage is the scene list for a usage line: "warp|europa|…".
func Usage() string {
	names := make([]string, len(sceneOrder))
	for i, s := range sceneOrder {
		names[i] = string(s)
	}
	return strings.Join(names, "|")
}
