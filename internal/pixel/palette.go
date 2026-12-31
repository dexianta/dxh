package pixel

import (
	"fmt"
	"strconv"
)

// pixelMat is what a dot is made of; the palette turns (material, time of day) into colour.
type pixelMat uint16

const (
	matNone pixelMat = iota
	matHero          // the vehicle: harness accent colour
	matFlash
	matWarpFar       // distant stars
	matWarpMid       // stars on approach
	matWarpNear      // stars streaking past
	matEuropaGrid    // blueprint grid
	matEuropaDust    // star dust
	matEuropaLine    // recent trajectory loops
	matEuropaLineOld // older loops, Europa's orbit ring
	matEuropaMoon
	matJupiter
	matJupiterBand
	matDiskHot   // accretion disk, inner edge
	matDiskWarm  // accretion disk, middle
	matDiskCool  // accretion disk, outer reaches
	matJet       // polar jets
	matDiskEmber // accretion disk, faint outer glow
	matWarpStrip // hyperspace tunnel strips
	matNeonGrid
	matNeonGridFar
	matNeonSunTop
	matNeonSunMid
	matNeonSunLow
	matNeonMountain
	matNeonSpeed // neon: speed lines streaking along the floor
	matRain
	matRainMid
	matRainFar
	matSplash
	matLightning
	matCurrentA
	matCurrentB
	matCurrentC
	matAuroraGreen
	matAuroraTeal
	matAuroraViolet
	matAuroraPink
	matFirefly
	matFireflyHalo
	matSnow
	matSnowMid
	matSnowFar
	matSnowPile
	matGalaxyCore
	matGalaxyArm
	matGalaxyDust
	matGalaxyNebula
	matPulsarCore
	matPulsarBeam
	matPulsarGlow
	matPulsarField
	matPulsarTorus    // pulsar wind nebula: equatorial torus and wisps
	matPulsarJet      // pulsar wind nebula: polar jets
	matPulsarFilament // supernova remnant: hydrogen-alpha filaments
	matPulsarOxygen   // supernova remnant: oxygen filaments
	matBinaryGiant
	matBinaryHot
	matBinaryStream
	matBinaryDisk
	matBinaryDiskHot    // accretion disk, inner edge (white-blue)
	matBinaryDiskOrange // accretion disk, outer
	matBinaryDiskRim    // accretion disk, outer rim (red)
	matBinaryGiantCore  // donor star, disk centre
	matBinaryGiantLimb  // donor star, darkened limb
	matGravWave
	matKilonova
	matAstroSun
	matCometIon
	matCometDust
	matCometComa
	matSaturn
	matSaturnBand
	matSaturnNight
	matRingBright
	matEarthOcean
	matEarthLand
	matEarthCloud
	matEarthCity
	matAtmo
	matAirglow
	matISSPanel
	matSaturnZone    // Saturn: bright equatorial / tropical zones
	matSaturnShade   // Saturn: the dimmed globe towards the terminator
	matSaturnPole    // Saturn: the blue-grey north polar hexagon
	matRingC         // Saturn: the translucent grey C ring
	matRingA         // Saturn: the A ring
	matTitan         // Titan's orange haze
	matIcyMoon       // Saturn's grey-white icy moons
	matCometGreen    // comet: C2 green coma
	matCometDustFar  // comet: the dust tail's faint outer reaches
	matEarthGlint    // Earth: sunglint on the ocean
	matAtmoHaze      // Earth: bright low limb haze
	matAtmoDeep      // Earth: deep blue upper atmosphere
	matLimbOrange    // Earth: twilight limb, orange layer
	matLimbRed       // Earth: twilight limb, red layer
	matEarthCityCore // Earth: brightest metro cores
	matEarthCityDim  // Earth: suburbs and small towns
	matNebulaTeal
	matNebulaOrange
	matNebulaMagenta
	matNebulaDust
	matCollideOld   // old stars: yellow-orange bulges
	matCollideDisk  // mixed disk light
	matCollideYoung // young blue star clusters
	matCollideKnot  // pink star-forming knots
	matStarSurface
	matStarLimb
	matLightCurve
	matLightCurveDots // photometric scatter around the light curve
	matStarCore       // transit star, hottest centre of the disk
	matStarSpot       // starspot penumbra
	matStarFacula     // bright faculae near the limb
	matStarCorona     // faint glow off the limb
	matJupiterZone
	matJupiterBelt
	matJupiterDarkBelt
	matJupiterPolar
	matJupiterGRS
	matJupiterFestoon
	matJupiterScar
	matJupiterZoneHi    // the brightest zone clouds, white ovals
	matJupiterZoneWarm  // ochre-tinted zones
	matJupiterBeltLight // pale belts, belt edges
	matJupiterBarge     // the darkest brown: barges, NEB edge
	matJupiterGRSPale   // the Great Red Spot's salmon rim, Oval BA
	matJupiterPolarDark // mottled polar haze
	matJupiterLimb      // limb-darkened zones
	matJupiterLimbBelt  // limb-darkened belts
	matJupiterScarHalo  // an impact scar's ejecta halo
	matJupiterPlume     // an impact plume, cooling
	matIo
	matGanymede
	matCallisto
	matSNGiantCore   // red supergiant: hottest rising cells
	matSNGiant       // red supergiant: the disk
	matSNGiantLimb   // red supergiant: the darkened limb
	matSNGiantLane   // red supergiant: cool lanes between cells
	matSNDust        // dust shed by the star, and between the stars
	matSNRing        // the ring of gas the star threw off long ago
	matSNHotspot     // the ring lit up by the blast wave
	matSNFlash       // shock breakout
	matSNFireball    // the cooling fireball
	matSNIron        // ejecta: iron
	matSNSulfur      // ejecta: silicon and sulfur
	matSNOxygen      // ejecta: oxygen
	matSNHydrogen    // ejecta: the hydrogen envelope
	matSNShock       // the blast wave
	matSNCompact     // the neutron star left behind
	matSNEcho        // a light echo on the dust
	matQCore         // quasar: the unresolved core
	matQDisk         // quasar: the accretion disk's outer, cooler part
	matQTorus        // quasar: the dusty torus
	matQClouds       // quasar: broad-line clouds
	matQCone         // quasar: ionisation cones
	matQHost         // quasar: the host galaxy's old stars
	matQHostCore     // quasar: the host's bright centre
	matQJet          // quasar: synchrotron jets
	matQKnot         // quasar: bright knots in the jets
	matQHotspot      // quasar: hotspots where the jets end
	matQLobe         // quasar: radio lobes (false colour)
	matQLobeEdge     // quasar: the lobes' brighter edges
	matQNeighbour    // quasar: neighbouring galaxies
	matDuskLow       // murmuration: afterglow at the horizon
	matDuskMid       // murmuration: rose above it
	matDuskHigh      // murmuration: violet higher up
	matReed          // murmuration: reed stems
	matReedHead      // murmuration: reed heads
	matStarling      // murmuration: a bird on the flock's thin edges
	matStarlingDense // murmuration: the flock's dense folds
	matStarlingAlarm // murmuration: birds in the alarm wave
	matFalcon        // murmuration: the peregrine
	matQJetSheath    // quasar: the jet's outer flow and fainter counterjet
	matSunGlow       // comet: the sun's breathing glow
	matSunCorona     // comet: the sun's corona streamers, fading out
	matSunProminence // comet: a prominence looping off the sun's limb

	// antenna: materials go here (at most 12)
	matAntEHot    // antenna: the electric field lines near the antenna, and a spark's packet
	matAntE       // antenna: field lines, electric cyan
	matAntEMid    // antenna: field lines further out
	matAntEFar    // antenna: field lines far out
	matAntB       // antenna: the magnetic rings' near halves
	matAntBFar    // antenna: their far halves
	matAntPlus    // antenna: positive charge
	matAntMinus   // antenna: negative charge
	matAntRod     // antenna: the rod and the empty spheres
	matAntCurrent // antenna: the rod lit by its current
	matAntSpark   // antenna: Hertz's spark
	matAntHaze    // antenna: specks in the doughnut of radiated power

	// lorenz: materials go here (at most 12)
	matLorenzColdFar   // lorenz: the left wing (round C−), dim: the far side and older trail
	matLorenzCold      // lorenz: the left wing
	matLorenzColdLit   // lorenz: the left wing, bright: near and recent
	matLorenzWarmFar   // lorenz: the right wing (round C+), dim
	matLorenzWarm      // lorenz: the right wing
	matLorenzWarmLit   // lorenz: the right wing, bright
	matLorenzGhostCold // lorenz: the long exposure behind the trail, left wing
	matLorenzGhostWarm // lorenz: the long exposure, right wing
	matLorenzHead      // lorenz: the particle, white-hot
	matLorenzTwin      // lorenz: the twin Enter releases, and its fresh path
	matLorenzTwinDim   // lorenz: the twin's older path
	matLorenzFixed     // lorenz: the fixed points C± and the origin

	// mandelbrot: materials go here (at most 12)
	matMbIndigo  // mandelbrot: the far, low bands of the escape-time ramp…
	matMbViolet  // mandelbrot: …
	matMbPurple  // mandelbrot: …
	matMbPlum    // mandelbrot: …
	matMbMagenta // mandelbrot: …
	matMbRose    // mandelbrot: …
	matMbAmber   // mandelbrot: …
	matMbGold    // mandelbrot: …
	matMbPale    // mandelbrot: …up to the pale gold at the set's edge, and Enter's flare

	// julia: materials go here (at most 12)
	matJuDeep   // julia: the far plane's stipple
	matJuBand   // julia: the equipotential bands round K_c
	matJuGlow   // julia: the glow hugging K_c
	matJuEdge   // julia: J_c, K_c's crisp outline (ice)
	matJuBright // julia: the outline's highlight, Enter's newest iterate
	matJuBody   // julia: K_c's fill — the basins in step with the critical point's, and dust
	matJuTintA  // julia: the basins in step with f(0) = c's
	matJuTintB  // julia: …with f²(0)'s
	matJuTintC  // julia: …with f³(0)'s
	matJuRing   // julia: the Siegel disk's invariant curves, the basins' internal levels
	matJuMap    // julia: the inset map of the Mandelbrot set
	matJuMapLit // julia: c on the map, and the critical orbit Enter traces

	// apollonian: materials go here (at most 12)
	matApDeep    // apollonian: the smallest rings, deep and far…
	matApBlue    // apollonian: …
	matApAzure   // apollonian: …
	matApTeal    // apollonian: …
	matApAqua    // apollonian: …
	matApMint    // apollonian: …
	matApPale    // apollonian: …paling to the biggest, nearest rings
	matApDust    // apollonian: circles under a dot, and the faint ghost beyond the open column
	matApLit     // apollonian: the rings' highlights
	matApNumeral // apollonian: the faint curvatures written in the big circles
	matApGold    // apollonian: Enter's curvilinear triangle
	matApGlow    // apollonian: Enter's new circle and the points of contact

	// penrose: materials go here (at most 12)
	matPenDart     // penrose: the darts' wash (the kites are left dark)
	matPenEdge     // penrose: the kites' outlines…
	matPenDartEdge // penrose: …and the darts'
	matPenGold     // penrose: the arcs round kites' heads and darts' tips…
	matPenGoldLit  // penrose: …where the shimmer crests (and Enter's light has passed)…
	matPenGoldDim  // penrose: …and fading towards the medallion's rim
	matPenTeal     // penrose: the arcs round kites' tails and darts' notches…
	matPenTealLit  // penrose: …lit…
	matPenTealDim  // penrose: …and fading
	matPenTrace    // penrose: the head of Enter's light, running along the curves
	matPenFaint    // penrose: the tiling, faintly, beyond the medallion

	// primes: materials go here (at most 12)
	matPrPath      // primes: the spiral's path, faint, and the squares' corner diagonal
	matPrComposite // primes: composite numbers (their digits, their beads on the path)
	matPrime       // primes: a prime
	matPrTwin      // primes: a twin prime (p and p + 2 both prime)
	matPrWarm      // primes: a prime on a diagonal rich in primes
	matPrHot       // primes: a prime on one of the richest diagonals
	matPrNew       // primes: a number just landed, and the pen
	matPrGlint     // primes: Enter's glint
	matPrEnter     // primes: the primes on the diagonal Enter traces
	matPrEnterLine // primes: the rest of that diagonal
	matPrGlow      // primes: the faint glow along the richest diagonals
	matPrimeFar    // primes: a prime out towards the rim

	// sunflower: materials go here (at most 12)
	matSunEye      // sunflower: the youngest florets, closed green buds at the centre
	matSunBud      // sunflower: older buds, yellow-green, about to open
	matSunPollen   // sunflower: florets in bloom, the ring of pollen
	matSunStigma   // sunflower: florets a day past, their stigmas curling orange
	matSunSeedDeep // sunflower: ripening seeds, deep brown-black (inner)
	matSunSeed     // sunflower: ripening seeds, brown
	matSunSeedWarm // sunflower: the oldest seeds at the rim, warm brown
	matSunSpiral   // sunflower: the tint along the highlighted parastichies
	matSunPetalLit // sunflower: ray petals where the light falls
	matSunPetal    // sunflower: ray petals, golden
	matSunPetalDim // sunflower: ray petals in shade, and their bases
	matSunGreen    // sunflower: bracts, stem and leaf

	// fourier: materials go here (at most 12)
	matFourierCircA // fourier: the epicycles, faint tints cycling by rank…
	matFourierCircB // fourier: …
	matFourierCircC // fourier: …
	matFourierCircD // fourier: …
	matFourierArm   // fourier: the arms, the vectors chained tip to tail
	matFourierTip   // fourier: the pen at the end of the chain, white-hot
	matFourierHot   // fourier: the freshest trail
	matFourierInk   // fourier: the trail
	matFourierOld   // fourier: the trail a loop old
	matFourierFaint // fourier: the last drawing, fading
	matFourierSkel  // fourier: Enter's skeleton, the few largest circles and what they draw
	matFourierSpeck // fourier: the faint specks behind

	// zeta: materials go here (at most 12)
	matZetaGrid     // zeta: graph-paper crosses, ticks and the strip's baseline
	matZetaAxis     // zeta: the real and imaginary axes, the phasor from 0 to ζ
	matZetaGhostFar // zeta: the long exposure, older loops
	matZetaGhost    // zeta: the long exposure, recent loops; the strip's last sweep
	matZetaViolet   // zeta: the trail, oldest
	matZetaRose     // zeta: the trail
	matZetaAmber    // zeta: the trail, newest
	matZetaHead     // zeta: the head, white-hot
	matZetaZero     // zeta: the origin's target, zero marks, Gram ticks
	matZetaFlash    // zeta: a zero's flash
	matZetaAhead    // zeta: Enter's preview of the way to the next zero
	matZetaScope    // zeta: Hardy's Z(t) on the strip

	// hopf: materials go here (at most 12)
	matHopfRed       // hopf: the outer torus's fibres, round the hue wheel by longitude…
	matHopfGold      // hopf: …
	matHopfGreen     // hopf: …
	matHopfCyan      // hopf: …
	matHopfBlue      // hopf: …
	matHopfMagenta   // hopf: …
	matHopfRedPale   // hopf: the inner torus's (further north), the same hues lightened…
	matHopfGoldPale  // hopf: …
	matHopfGreenPale // hopf: …
	matHopfCyanPale  // hopf: …
	matHopfBluePale  // hopf: …
	matHopfMagPale   // hopf: …

	// tesseract: materials go here (at most 12)
	matTesIndigoLit // tesseract: the far side of 4-space (w < 0) — highlight
	matTesIndigo    // tesseract: far side of 4-space — tube body
	matTesIndigoDim // tesseract: far side of 4-space — at the back in 3D
	matTesCyanLit   // tesseract: w a little below 0 — highlight
	matTesCyan      // tesseract: w a little below 0
	matTesCyanDim   // tesseract: w a little below 0 — at the back
	matTesGoldLit   // tesseract: w a little above 0 — highlight
	matTesGold      // tesseract: w a little above 0
	matTesGoldDim   // tesseract: w a little above 0 — at the back
	matTesCoralLit  // tesseract: the side nearest the 4D eye (w > 0) — highlight
	matTesCoral     // tesseract: nearest the 4D eye
	matTesCoralDim  // tesseract: nearest the 4D eye — at the back

	// chirp: materials go here (at most 14)
	matChirpGrid      // chirp: the faint grid of space
	matChirpStretch   // chirp: grid stretched by a passing wave
	matChirpStretchHi // chirp: grid stretched hard
	matChirpCrest     // chirp: grid squeezed by a passing wave
	matChirpCrestHi   // chirp: grid squeezed hard (and lit by the flash)
	matChirpRing      // chirp: a photon ring
	matChirpHalo      // chirp: a photon ring's faint glow
	matChirpNotch     // chirp: a ring's dark image of its partner
	matChirpFlash     // chirp: the merger's flash
	matChirpTrace     // chirp: the strain trace so far
	matChirpTraceDim  // chirp: the strip's baseline and the template ahead
	matChirpMarker    // chirp: the strip's marker (now)
	matChirpL1        // chirp: Livingston's trace (Enter)
	matChirpH1        // chirp: Hanford's trace (Enter)

	// dna: materials go here (at most 8; reuse matFlash and plain inks where you can)
	matDNAStrand // dna: the sugar-phosphate backbones' lit body
	matDNALit    // dna: the backbones' highlight and the phosphate beads
	matDNAA      // dna: adenine
	matDNAT      // dna: thymine
	matDNAG      // dna: guanine
	matDNAC      // dna: cytosine
	matDNAEnzyme // dna: the repair enzyme, and the fresh patch it leaves
	matDNAUV     // dna: the UV photon and the thymine dimer it welds

	// neuron: materials go here (at most 8; reuse matFlash and plain inks where you can)
	matNeuronMembrane // neuron: cell membrane — soma, dendrites, bare axon
	matNeuronDeep     // neuron: faint distal neurites, glia, out-of-focus texture
	matNeuronMyelin   // neuron: myelin sheath
	matNeuronSpike    // neuron: the action potential, EPSPs, the scope trace
	matNeuronRefract  // neuron: refractory membrane trailing a spike
	matNeuronAmber    // neuron: vesicles and neurotransmitter
	matNeuronPost     // neuron: the next neuron
	matNeuronPostGlow // neuron: its EPSP, receptors lit by transmitter

	// mitosis: materials go here (at most 8; reuse matFlash and plain inks where you can)
	matMitDNADim      // mitosis: faint chromatin, nuclei out of focus (DAPI)
	matMitDNA         // mitosis: chromatin (DAPI blue)
	matMitChromosome  // mitosis: condensed chromosomes, brightest DAPI
	matMitTubuleDim   // mitosis: astral and interphase microtubules
	matMitTubule      // mitosis: spindle fibres, central spindle, midbody
	matMitKinetochore // mitosis: kinetochores (magenta)
	matMitLamin       // mitosis: the nuclear envelope (lamin)
	matMitActin       // mitosis: the contractile ring (actin)

	// physarum: materials go here (at most 8; reuse matFlash and plain inks where you can)
	matPhLemon  // physarum: the growing front, lemon yellow
	matPhYellow // physarum: the plasmodium's yellow, the main tubes' cores
	matPhGold   // physarum: tube walls
	matPhOchre  // physarum: fine veins and old, thinning tubes
	matPhSlime  // physarum: the slime trace it leaves where it has been
	matPhOat    // physarum: an oat flake
	matPhOatDim // physarum: a used-up flake's husk, the flake's shaded edge
	matPhAgar   // physarum: agar specks, the dish's glass rim

	// turing: materials go here (at most 8; reuse matFlash and plain inks where you can)
	matTurGround // turing: the substrate's grain, and the pattern's faint continuation
	matTurOchre  // turing: leopard / worms body
	matTurGold   // turing: warm highlight
	matTurIndigo // turing: labyrinth / mitosis body
	matTurSilver // turing: cool highlight
	matTurCoral  // turing: holes / coral body
	matTurPeach  // turing: rosy highlight

	// ants: materials go here (at most 8; reuse matFlash and plain inks where you can)
	matAntSoil  // ants: sparse grains of dark soil
	matAntHome  // ants: the home trail (laid by ants heading out)
	matAntFood  // ants: the food trail (laid by laden ants)
	matAnt      // ants: a forager
	matAntSugar // ants: sugar, and a grain of it carried
	matAntSeed  // ants: seeds and crumbs, and one carried
	matAntStone // ants: the twig and the pebbles
	matAntNest  // ants: the nest's crater of excavated soil

	// abyss
	matAbyssSnowFar  // abyss: far marine snow, what shows through a bell from behind
	matAbyssVeil     // abyss: tentacles, oral arms, mid-depth snow, bell interiors
	matAbyssBell     // abyss: a translucent bell's rim, near snow
	matAbyssGlow     // abyss: bioluminescence (~480 nm), the bell margins
	matAbyssSpark    // abyss: a fresh flash
	matAbyssEmber    // abyss: a flash fading out
	matAbyssPale     // abyss: the pale medusa's bright edge
	matAbyssWarm     // abyss: its gonads, the one warm thing down here
	matAbyssWarmFar  // abyss: the far pair of them, through the bell
	matAbyssAtolla   // abyss: the red Atolla
	matAbyssAtollaIn // abyss: the Atolla's stomach and rim

	// chromatin: materials go here (at most 12)
	matChrH3       // chromatin: histone H3
	matChrH4       // chromatin: histone H4
	matChrH2A      // chromatin: histone H2A
	matChrH2B      // chromatin: histone H2B
	matChrShade    // chromatin: the histones' shadowed side
	matChrH1       // chromatin: linker histone H1 (and the kinetochores)
	matChrFibre    // chromatin: the chromatin fibre in the loops
	matChrBody     // chromatin: the chromosome (DAPI blue)
	matChrBodyLit  // chromatin: the chromosome's lit side
	matChrBand     // chromatin: the chromosome's dark bands and shadow
	matChrScaffold // chromatin: the protein scaffold (condensin, topoisomerase II)
	matChrGFP      // chromatin: the fluorescent label Enter brings

	// orbital: materials go here (at most 12)
	matOrbPlusHi    // orbital: a + lobe, near side
	matOrbPlus      // orbital: a + lobe, middle depth
	matOrbPlusDeep  // orbital: a + lobe, far side
	matOrbMinusHi   // orbital: a − lobe, near side
	matOrbMinus     // orbital: a − lobe, middle depth
	matOrbMinusDeep // orbital: a − lobe, far side
	matOrbNucleus   // orbital: the proton
	matOrbUV        // orbital: an ultraviolet photon (Lyman lines)
	matOrbViolet    // orbital: a violet photon (Hγ 434 nm, Hδ 410 nm)
	matOrbCyan      // orbital: a blue-green photon (Hβ 486 nm)
	matOrbRed       // orbital: a red photon (Hα 656 nm)
	matOrbIR        // orbital: an infrared photon (Paschen, Brackett lines)

	// blackhole (lensed): materials go here (at most 14)
	matBHEmber   // blackhole: the coolest gas we see — the receding outer disk (deep ember red)
	matBHRed     // blackhole: …
	matBHOrange  // blackhole: …
	matBHAmber   // blackhole: …
	matBHGold    // blackhole: …
	matBHPale    // blackhole: …
	matBHCream   // blackhole: …up to the hottest, Doppler-boosted gas coming towards us (pale cream)
	matBHWhite   // blackhole: the hot spot's blue-white glow
	matBHFlare   // blackhole: the hot spot Enter lights
	matBHStar    // blackhole: a background star
	matBHStarDim // blackhole: a faint background star

	// shore: materials go here
	matShoreStar     // shore: a faint star
	matShoreMoon     // shore: the moon
	matShoreGlitter  // shore: moonlight glinting on the swell
	matShoreSwellFar // shore: far swell lines, near the horizon
	matShoreSwell    // shore: nearer swell lines
	matShoreFoam     // shore: a breaker's lip and whitewater
	matShoreLace     // shore: the wash's thin foam on the sand
	matShoreSand     // shore: dark sand
	matShoreGlowDim  // shore: bioluminescence, faint or fading
	matShoreGlow     // shore: bioluminescence (~475 nm)
	matShoreGlowHot  // shore: bioluminescence at its brightest
	// pond: materials go here
	matPondBank    // pond: the far bank, a faint dotted line
	matPondMoon    // pond: the moon's broken reflection
	matPondStreak  // pond: a falling drop, barely there
	matPondSplash  // pond: a drop's impact, a bright point for an instant
	matPondRingNew // pond: a ring just spreading out
	matPondRing    // pond: a ring
	matPondRingFar // pond: a ring fading as it widens
	matPondGlint   // pond: a ring catching the moon's reflection
	matPondCarp    // pond: the carp's silver flank turning
	matPondFlash   // pond: the carp's ring, at its brightest
	matPondBig     // pond: the carp's ring, spreading
	// embers: materials go here
	matEmberWhite   // embers: the hottest, just off the fire (yellow-white)
	matEmberOrange  // embers: cooling (orange)
	matEmberRed     // embers: cooler still (deep red)
	matEmberDark    // embers: the last dull glow before it goes dark
	matEmberFlare   // embers: Enter's sparks, fresh off the gusting fire
	matEmberGlowFar // embers: the firelight's pool on the ground, at its edge
	matEmberGlow    // embers: the firelight's pool, nearer
	matEmberGlowHot // embers: the firelight's pool, nearest the fire
	matFireCore     // embers: the flame's white-yellow core, low over the logs
	matFireYellow   // embers: the flame's yellow body
	matFireOrange   // embers: the flame thinning to orange
	matFireRed      // embers: the flame's red tips and torn-off wisps
	matFireLog      // embers: a charred log's faint edge
	matFireLogLit   // embers: firelight catching a log's top edge
	matFireCoal     // embers: the coal bed, glowing red
	matFireCoalHot  // embers: the coal bed where it's hottest
	matFireCoalDim  // embers: the coal bed's dull edges
	matFireCoalChar // embers: the coal bed's dark char, speckled between the glowing coals
	matFireSeam     // embers: a glowing crack in a log's char
	matFireSeamDim  // embers: a crack's dull red glow
	matFireStone    // embers: a fire-ring stone's edge, catching the light
	// icefish: materials go here
	matIceStar            // icefish: a faint star
	matIceStarBright      // icefish: one of the few brighter stars
	matIceMoon            // icefish: the crescent moon, its bright limb
	matIceMoonDim         // icefish: the crescent's inner edge
	matIceAurora          // icefish: the aurora's brighter lower edge
	matIceAuroraMid       // icefish: the aurora's rays, partway up
	matIceAuroraDim       // icefish: the aurora's rays fading at their tops
	matIceHorizon         // icefish: the horizon, where the far ice meets the sky
	matIceRidge           // icefish: a far, low pressure ridge on the ice
	matIceDrift           // icefish: a low drift line on the snow
	matIceSnow            // icefish: a near snowflake on the wind
	matIceSnowFar         // icefish: a far snowflake
	matIceSnowWarm        // icefish: a snowflake crossing the lantern's light
	matIceSpindrift       // icefish: spindrift, loose snow a gust lifts off the ice in low ribbons
	matIceIglooShade      // icefish: the igloo's snow blocks in shadow, away from the moon
	matIceIglooDim        // icefish: the igloo's blocks, half lit
	matIceIgloo           // icefish: the igloo's blocks in moonlight
	matIceIglooLit        // icefish: the igloo's blocks, brightly moonlit
	matIceIglooHi         // icefish: the igloo's crown, full in the moon
	matIceIglooRim        // icefish: the igloo's cool rim on its shadow side
	matIceIglooWarm       // icefish: the igloo's moonlit blocks, warmed by the doorway
	matIceIglooWarmDim    // icefish: the entrance tunnel's blocks, warmed by the doorway
	matIceSeep            // icefish: lamplight seeping through a seam between blocks
	matIceDoor            // icefish: the igloo's doorway, lit from inside
	matIceDoorEdge        // icefish: the doorway's warm edge
	matIceDoorDeep        // icefish: the doorway's glow, deeper amber up under the arch
	matIceSpill           // icefish: the doorway's light on the snow, at its edge
	matIceSpillNear       // icefish: the doorway's light on the snow, nearer
	matIceSpillHot        // icefish: the doorway's light on the snow, at the door
	matIceParkaShade      // icefish: the parka's caribou hide in shadow
	matIceParka           // icefish: the parka's hide
	matIceParkaLit        // icefish: the parka's hide, lit by the doorway and lantern
	matIceParkaHi         // icefish: the parka's hide, nearest the warm light
	matIceTrimShade       // icefish: the parka's pale hem trim, in shadow
	matIceTrim            // icefish: the parka's pale hem trim
	matIceTrimLit         // icefish: the hem trim, lit
	matIceRuffShade       // icefish: the hood's fur ruff, in shadow
	matIceRuff            // icefish: the hood's fur ruff
	matIceRuffLit         // icefish: the fur ruff, lit
	matIceRuffMoon        // icefish: the fur ruff's far side, catching the moon
	matIceMitten          // icefish: his mitten
	matIceBoot            // icefish: a boot sole under the hem
	matIceBootLit         // icefish: a boot sole, catching a little light
	matIceRim             // icefish: the warm light catching his edge
	matIceMoonRim         // icefish: the moon catching his far edge
	matIceStick           // icefish: the short jig stick
	matIceLine            // icefish: the fishing line
	matIceHole            // icefish: the hole's icy rim
	matIceHoleDim         // icefish: the hole's rim, further out
	matIceSlush           // icefish: slush round the hole
	matIceLantern         // icefish: the lantern's frame
	matIceFlame           // icefish: the lantern's flame
	matIceFlameEdge       // icefish: the lantern's glass, glowing
	matIcePool            // icefish: the lantern's pool of light on the snow, at its edge
	matIcePoolNear        // icefish: the pool, nearer the lantern
	matIceBreath          // icefish: a puff of breath in the cold
	matIceFish            // icefish: Enter's fish, a silver flank
	matIceGlint           // icefish: the fish's glint at the top of its arc
	matIceSplash          // icefish: slush splashing at the hole
	matIceTaut            // icefish: the line pulled taut, the stick dipping
	matIceHuskyDark       // icefish: the husky's grey-dark back and cap
	matIceHuskyDarkLit    // icefish: the husky's dark coat, warmed by the lamplight
	matIceHuskyDarkShade  // icefish: the husky's dark coat on its far side
	matIceHuskyWhite      // icefish: the husky's white mask, chest, belly and legs
	matIceHuskyWhiteLit   // icefish: its white coat, warmed by the lamplight
	matIceHuskyWhiteShade // icefish: its white coat in shadow (its far legs)
	matIceHuskyRim        // icefish: the lamplight catching the husky's edge
	matIceHuskyMoonRim    // icefish: the moon catching the husky's far edge
	matIceHuskyTail       // icefish: the husky's tail, curled up over its back, lighter than its back
	// embers: the cat (embers_cat.go)
	matCatDarkRim     // embers: a dark cat's bright rim along its edge facing the fire
	matCatDarkLit     // embers: a dark cat's fur on the side facing the fire
	matCatDarkFur     // embers: a dark cat's fur, half lit
	matCatDarkShade   // embers: a dark cat's fur on the far side, in shadow
	matCatGingerRim   // embers: a ginger cat's bright rim along its edge facing the fire
	matCatGingerLit   // embers: a ginger cat's fur on the side facing the fire
	matCatGingerFur   // embers: a ginger cat's fur, half lit
	matCatGingerShade // embers: a ginger cat's fur on the far side, in shadow
	matCatDarkDim     // embers: a dark cat's faint rim, still out in the dark
	matCatGingerDim   // embers: a ginger cat's faint rim, still out in the dark
	matCatDarkDeep    // embers: a dark cat's shape, far out in the dark
	matCatGingerDeep  // embers: a ginger cat's shape, far out in the dark
	// rocket: materials go here
	matRocketWhite      // rocket: the stack's white skin
	matRocketBlack      // rocket: the roll pattern's black panels
	matRocketMetal      // rocket: engine bells, the instrument ring, the escape tower's lattice
	matRocketTower      // rocket: the launch umbilical tower
	matRocketGround     // rocket: the pad and the ground
	matRocketSea        // rocket: the sea's horizon
	matRocketSmoke      // rocket: exhaust clouds billowing from the flame trench
	matRocketCloud      // rocket: a cumulus outline by day
	matRocketCloudDusk  // rocket: a cumulus outline at dusk
	matRocketCloudNight // rocket: a cumulus outline at night
	matRocketSkyBlue    // rocket: low sky: haze and wisps in daylight
	matRocketSkyDusk    // rocket: low sky at dusk
	matRocketIndigo     // rocket: the sky deepening to indigo
	matRocketIndigoDim  // rocket: the last of the sky before black
	matRocketStar       // rocket: a star
	matRocketStarDim    // rocket: a faint star
	matRocketEarth      // rocket: Earth's limb
	matRocketAtmo       // rocket: the thin blue band of atmosphere on the limb
	matRocketAtmoDim    // rocket: the atmosphere's faint outer glow
	matRocketCore       // rocket: a kerosene plume's white-hot core and shock diamonds
	matRocketYellow     // rocket: a kerosene plume's yellow body
	matRocketOrange     // rocket: a kerosene plume's orange edges
	matRocketRed        // rocket: a kerosene plume's cooling tail
	matRocketSoot       // rocket: the dark fuel-rich exhaust just below the F-1s
	matRocketBall       // rocket: the plume ball's glowing edge high up
	matRocketBallDim    // rocket: the plume ball's faint inner contour
	matRocketBlue       // rocket: a hydrogen (J-2) flame: pale blue
	matRocketBlueDim    // rocket: a hydrogen flame's faint envelope
	matRocketBlueHot    // rocket: a hydrogen flame at Enter's flare
	matRocketFade       // rocket: the launch fading to night, cell by cell
	matRocketSunset     // rocket: the atmosphere's band at an orbital sunset
	matRocketSunGlow    // rocket: the sun's glow on the limb
	matRocketSun        // rocket: the sun's disc at the limb
	matRocketCity       // rocket: city lights on the night side
	matRippleDeep       // ripple: shaded wave trough
	matRippleMid        // ripple: mid-slope water curvature
	matRippleCyan       // ripple: lit wave flank
	matRippleCrest      // ripple: bright ripple crest
	matRippleGlint      // ripple: moonlight specular glint on crest
	matRippleDrop       // ripple: falling water droplet & splash beads

	matStreetBase // vending and train: a block of shades registered in street.go, vending.go and train.go
	matCount      = matStreetBase + streetMats
)

type pixelPeriod int

const (
	periodDay pixelPeriod = iota
	periodDusk
	periodNight
)

// pixelPaletteDark is the colour script for dark terminals: day / dusk / night. Scenery
// stays soft and slightly desaturated so the hero (harness colour) and the lights pop;
// dusk leans lavender and coral, night leans slate blue.
var pixelPaletteDark = [matCount][3]string{
	matFlash:            {"#FFFFFF", "#FFF4E0", "#FFFFFF"},
	matWarpFar:          {"#4A5A7A", "#4A5A7A", "#4A5A7A"},
	matWarpMid:          {"#9DB4E0", "#9DB4E0", "#9DB4E0"},
	matWarpNear:         {"#E8F0FF", "#E8F0FF", "#E8F0FF"},
	matDiskHot:          {"#FFF3D6", "#FFF3D6", "#FFF3D6"},
	matDiskWarm:         {"#FFB25C", "#FFB25C", "#FFB25C"},
	matDiskCool:         {"#D9506E", "#D9506E", "#D9506E"},
	matJet:              {"#A8DCFF", "#A8DCFF", "#A8DCFF"},
	matDiskEmber:        {"#7A2E4A", "#7A2E4A", "#7A2E4A"},
	matWarpStrip:        {"#7FE3FF", "#7FE3FF", "#7FE3FF"},
	matEuropaGrid:       {"#26303C", "#26303C", "#26303C"},
	matEuropaDust:       {"#3A4658", "#3A4658", "#3A4658"},
	matEuropaLine:       {"#D6DEEA", "#D6DEEA", "#D6DEEA"},
	matEuropaLineOld:    {"#6E7A8E", "#6E7A8E", "#6E7A8E"},
	matEuropaMoon:       {"#EFE6D2", "#EFE6D2", "#EFE6D2"},
	matJupiter:          {"#E2C9A0", "#E2C9A0", "#E2C9A0"},
	matJupiterBand:      {"#B88E62", "#B88E62", "#B88E62"},
	matNeonGrid:         {"#FF4FD8", "#FF4FD8", "#FF4FD8"},
	matNeonGridFar:      {"#7A3FB8", "#7A3FB8", "#7A3FB8"},
	matNeonSunTop:       {"#FFE14D", "#FFE14D", "#FFE14D"},
	matNeonSunMid:       {"#FF8C42", "#FF8C42", "#FF8C42"},
	matNeonSunLow:       {"#FF3E8A", "#FF3E8A", "#FF3E8A"},
	matNeonMountain:     {"#3FC8FF", "#3FC8FF", "#3FC8FF"},
	matNeonSpeed:        {"#3FE3FF", "#3FE3FF", "#3FE3FF"},
	matRain:             {"#8FB2E0", "#8FB2E0", "#8FB2E0"},
	matRainMid:          {"#6E8CB8", "#6E8CB8", "#6E8CB8"},
	matRainFar:          {"#526C94", "#526C94", "#526C94"},
	matSplash:           {"#C8DCF5", "#C8DCF5", "#C8DCF5"},
	matLightning:        {"#F2EEFF", "#F2EEFF", "#F2EEFF"},
	matCurrentA:         {"#3FE0C8", "#3FE0C8", "#3FE0C8"},
	matCurrentB:         {"#5FA8FF", "#5FA8FF", "#5FA8FF"},
	matCurrentC:         {"#A77BFF", "#A77BFF", "#A77BFF"},
	matAuroraGreen:      {"#5CFF9A", "#5CFF9A", "#5CFF9A"},
	matAuroraTeal:       {"#3FD8D0", "#3FD8D0", "#3FD8D0"},
	matAuroraViolet:     {"#9D6BFF", "#9D6BFF", "#9D6BFF"},
	matAuroraPink:       {"#FF6FB5", "#FF6FB5", "#FF6FB5"},
	matFirefly:          {"#EAFF6A", "#EAFF6A", "#EAFF6A"},
	matFireflyHalo:      {"#7F9A3A", "#7F9A3A", "#7F9A3A"},
	matSnow:             {"#F0F5FF", "#F0F5FF", "#F0F5FF"},
	matSnowMid:          {"#ACBAD3", "#ACBAD3", "#ACBAD3"},
	matSnowFar:          {"#76849F", "#76849F", "#76849F"},
	matSnowPile:         {"#D8E4F5", "#D8E4F5", "#D8E4F5"},
	matGalaxyCore:       {"#FFE9B0", "#FFE9B0", "#FFE9B0"},
	matGalaxyArm:        {"#A9C4FF", "#A9C4FF", "#A9C4FF"},
	matGalaxyDust:       {"#4A5A8A", "#4A5A8A", "#4A5A8A"},
	matGalaxyNebula:     {"#FF7AB8", "#FF7AB8", "#FF7AB8"},
	matPulsarCore:       {"#F4F8FF", "#F4F8FF", "#F4F8FF"},
	matPulsarBeam:       {"#8FD8FF", "#8FD8FF", "#8FD8FF"},
	matPulsarGlow:       {"#B9C6FF", "#B9C6FF", "#B9C6FF"},
	matPulsarField:      {"#6E62B8", "#6E62B8", "#6E62B8"},
	matPulsarTorus:      {"#A8C6FF", "#A8C6FF", "#A8C6FF"},
	matPulsarJet:        {"#7C9CFF", "#7C9CFF", "#7C9CFF"},
	matPulsarFilament:   {"#D8604E", "#D8604E", "#D8604E"},
	matPulsarOxygen:     {"#6FBF9C", "#6FBF9C", "#6FBF9C"},
	matBinaryGiant:      {"#FF9B54", "#FF9B54", "#FF9B54"},
	matBinaryHot:        {"#D6E8FF", "#D6E8FF", "#D6E8FF"},
	matBinaryStream:     {"#FFC07A", "#FFC07A", "#FFC07A"},
	matBinaryDisk:       {"#FFE6B8", "#FFE6B8", "#FFE6B8"},
	matBinaryDiskHot:    {"#D4E6FF", "#D4E6FF", "#D4E6FF"},
	matBinaryDiskOrange: {"#FFA04E", "#FFA04E", "#FFA04E"},
	matBinaryDiskRim:    {"#C8483A", "#C8483A", "#C8483A"},
	matBinaryGiantCore:  {"#FFD0A0", "#FFD0A0", "#FFD0A0"},
	matBinaryGiantLimb:  {"#B44E34", "#B44E34", "#B44E34"},
	matGravWave:         {"#4E62B0", "#4E62B0", "#4E62B0"},
	matKilonova:         {"#FF7DB0", "#FF7DB0", "#FF7DB0"},
	matAstroSun:         {"#FFE7A3", "#FFE7A3", "#FFE7A3"},
	matCometIon:         {"#7FC8FF", "#7FC8FF", "#7FC8FF"},
	matCometDust:        {"#FFD58A", "#FFD58A", "#FFD58A"},
	matCometComa:        {"#EAF6FF", "#EAF6FF", "#EAF6FF"},
	matSaturn:           {"#E3C58F", "#E3C58F", "#E3C58F"},
	matSaturnBand:       {"#B8935A", "#B8935A", "#B8935A"},
	matSaturnNight:      {"#5C4A33", "#5C4A33", "#5C4A33"},
	matRingBright:       {"#EADBB8", "#EADBB8", "#EADBB8"},
	matEarthOcean:       {"#2A5FA8", "#2A5FA8", "#2A5FA8"},
	matEarthLand:        {"#7E9B58", "#7E9B58", "#7E9B58"},
	matEarthCloud:       {"#E8EEF5", "#E8EEF5", "#E8EEF5"},
	matEarthCity:        {"#FFB347", "#FFB347", "#FFB347"},
	matAtmo:             {"#6FB8FF", "#6FB8FF", "#6FB8FF"},
	matAirglow:          {"#5FD38A", "#5FD38A", "#5FD38A"},
	matISSPanel:         {"#C9A75C", "#C9A75C", "#C9A75C"},
	matSaturnZone:       {"#F2DDAE", "#F2DDAE", "#F2DDAE"},
	matSaturnShade:      {"#9A7A4E", "#9A7A4E", "#9A7A4E"},
	matSaturnPole:       {"#8FA4B0", "#8FA4B0", "#8FA4B0"},
	matRingC:            {"#878071", "#878071", "#878071"},
	matRingA:            {"#CDBE9C", "#CDBE9C", "#CDBE9C"},
	matTitan:            {"#E8963C", "#E8963C", "#E8963C"},
	matIcyMoon:          {"#C9CED6", "#C9CED6", "#C9CED6"},
	matCometGreen:       {"#5FE89A", "#5FE89A", "#5FE89A"},
	matCometDustFar:     {"#B98E55", "#B98E55", "#B98E55"},
	matEarthGlint:       {"#FFF4D6", "#FFF4D6", "#FFF4D6"},
	matAtmoHaze:         {"#C4E8FF", "#C4E8FF", "#C4E8FF"},
	matAtmoDeep:         {"#2E5CC8", "#2E5CC8", "#2E5CC8"},
	matLimbOrange:       {"#FF9440", "#FF9440", "#FF9440"},
	matLimbRed:          {"#D9453A", "#D9453A", "#D9453A"},
	matEarthCityCore:    {"#FFE6A6", "#FFE6A6", "#FFE6A6"},
	matEarthCityDim:     {"#B8692E", "#B8692E", "#B8692E"},
	matNebulaTeal:       {"#3FB5A8", "#3FB5A8", "#3FB5A8"},
	matNebulaOrange:     {"#F0A060", "#F0A060", "#F0A060"},
	matNebulaMagenta:    {"#D45AA0", "#D45AA0", "#D45AA0"},
	matNebulaDust:       {"#6A4A5A", "#6A4A5A", "#6A4A5A"},
	matCollideOld:       {"#F0AE6A", "#F0AE6A", "#F0AE6A"},
	matCollideDisk:      {"#CFC6D8", "#CFC6D8", "#CFC6D8"},
	matCollideYoung:     {"#7FA6FF", "#7FA6FF", "#7FA6FF"},
	matCollideKnot:      {"#FF6AA6", "#FF6AA6", "#FF6AA6"},
	matStarSurface:      {"#FFC46B", "#FFC46B", "#FFC46B"},
	matStarLimb:         {"#E0773A", "#E0773A", "#E0773A"},
	matLightCurve:       {"#9FE3B0", "#9FE3B0", "#9FE3B0"},
	matLightCurveDots:   {"#4C7A60", "#4C7A60", "#4C7A60"},
	matStarCore:         {"#FFE4AE", "#FFE4AE", "#FFE4AE"},
	matStarSpot:         {"#7A3A22", "#7A3A22", "#7A3A22"},
	matStarFacula:       {"#FFF4D6", "#FFF4D6", "#FFF4D6"},
	matStarCorona:       {"#6E4E3E", "#6E4E3E", "#6E4E3E"},
	matJupiterZone:      {"#E9D9BB", "#E9D9BB", "#E9D9BB"},
	matJupiterBelt:      {"#C4834F", "#C4834F", "#C4834F"},
	matJupiterDarkBelt:  {"#9E5B37", "#9E5B37", "#9E5B37"},
	matJupiterPolar:     {"#8F8E9A", "#8F8E9A", "#8F8E9A"},
	matJupiterGRS:       {"#E8673F", "#E8673F", "#E8673F"},
	matJupiterFestoon:   {"#55678A", "#55678A", "#55678A"},
	matJupiterScar:      {"#221816", "#221816", "#221816"},
	matJupiterZoneHi:    {"#F7F0E3", "#F7F0E3", "#F7F0E3"},
	matJupiterZoneWarm:  {"#DCC096", "#DCC096", "#DCC096"},
	matJupiterBeltLight: {"#D4A776", "#D4A776", "#D4A776"},
	matJupiterBarge:     {"#6E3824", "#6E3824", "#6E3824"},
	matJupiterGRSPale:   {"#EDA27A", "#EDA27A", "#EDA27A"},
	matJupiterPolarDark: {"#62616F", "#62616F", "#62616F"},
	matJupiterLimb:      {"#A2937A", "#A2937A", "#A2937A"},
	matJupiterLimbBelt:  {"#7A573C", "#7A573C", "#7A573C"},
	matJupiterScarHalo:  {"#4B372D", "#4B372D", "#4B372D"},
	matJupiterPlume:     {"#F2A65A", "#F2A65A", "#F2A65A"},
	matIo:               {"#E8C55A", "#E8C55A", "#E8C55A"},
	matGanymede:         {"#A39582", "#A39582", "#A39582"},
	matCallisto:         {"#6E655C", "#6E655C", "#6E655C"},
	matSNGiantCore:      {"#FFC47E", "#FFC47E", "#FFC47E"},
	matSNGiant:          {"#F28444", "#F28444", "#F28444"},
	matSNGiantLimb:      {"#C44B29", "#C44B29", "#C44B29"},
	matSNGiantLane:      {"#7C2B1D", "#7C2B1D", "#7C2B1D"},
	matSNDust:           {"#5C4A3E", "#5C4A3E", "#5C4A3E"},
	matSNRing:           {"#6F6A8E", "#6F6A8E", "#6F6A8E"},
	matSNHotspot:        {"#FFF1CC", "#FFF1CC", "#FFF1CC"},
	matSNFlash:          {"#F4F8FF", "#F4F8FF", "#F4F8FF"},
	matSNFireball:       {"#FFE29E", "#FFE29E", "#FFE29E"},
	matSNIron:           {"#B48BFF", "#B48BFF", "#B48BFF"},
	matSNSulfur:         {"#FF9446", "#FF9446", "#FF9446"},
	matSNOxygen:         {"#5ED6C4", "#5ED6C4", "#5ED6C4"},
	matSNHydrogen:       {"#FF5C7A", "#FF5C7A", "#FF5C7A"},
	matSNShock:          {"#8FBFFF", "#8FBFFF", "#8FBFFF"},
	matSNCompact:        {"#D2E6FF", "#D2E6FF", "#D2E6FF"},
	matSNEcho:           {"#FFE8B4", "#FFE8B4", "#FFE8B4"},
	matQCore:            {"#F2F7FF", "#F2F7FF", "#F2F7FF"},
	matQDisk:            {"#FFD9A0", "#FFD9A0", "#FFD9A0"},
	matQTorus:           {"#7E5442", "#7E5442", "#7E5442"},
	matQClouds:          {"#A6D2FF", "#A6D2FF", "#A6D2FF"},
	matQCone:            {"#5ED6B0", "#5ED6B0", "#5ED6B0"},
	matQHost:            {"#B8A98E", "#B8A98E", "#B8A98E"},
	matQHostCore:        {"#E6D9BE", "#E6D9BE", "#E6D9BE"},
	matQJet:             {"#8DD4FF", "#8DD4FF", "#8DD4FF"},
	matQKnot:            {"#E4F0FF", "#E4F0FF", "#E4F0FF"},
	matQHotspot:         {"#FFD37A", "#FFD37A", "#FFD37A"},
	matQLobe:            {"#E2683C", "#E2683C", "#E2683C"},
	matQLobeEdge:        {"#D24C8C", "#D24C8C", "#D24C8C"},
	matQNeighbour:       {"#A59B8C", "#A59B8C", "#A59B8C"},
	matDuskLow:          {"#E08A5A", "#E08A5A", "#E08A5A"},
	matDuskMid:          {"#B8607A", "#B8607A", "#B8607A"},
	matDuskHigh:         {"#5E4E86", "#5E4E86", "#5E4E86"},
	matReed:             {"#3F4A36", "#3F4A36", "#3F4A36"},
	matReedHead:         {"#6E5E48", "#6E5E48", "#6E5E48"},
	matStarling:         {"#8C97A8", "#8C97A8", "#8C97A8"},
	matStarlingDense:    {"#C9D2DF", "#C9D2DF", "#C9D2DF"},
	matStarlingAlarm:    {"#F2F5FA", "#F2F5FA", "#F2F5FA"},
	matFalcon:           {"#F0B35A", "#F0B35A", "#F0B35A"},
	matQJetSheath:       {"#5773A4", "#5773A4", "#5773A4"},
	matSunGlow:          {"#FFC46A", "#FFC46A", "#FFC46A"},
	matSunCorona:        {"#B8925C", "#B8925C", "#B8925C"},
	matSunProminence:    {"#FF6F5E", "#FF6F5E", "#FF6F5E"},

	// antenna
	matAntEHot:    {"#C4F3FF", "#C4F3FF", "#C4F3FF"},
	matAntE:       {"#4FD3F2", "#4FD3F2", "#4FD3F2"},
	matAntEMid:    {"#2D8DB8", "#2D8DB8", "#2D8DB8"},
	matAntEFar:    {"#22597A", "#22597A", "#22597A"},
	matAntB:       {"#9C84F0", "#9C84F0", "#9C84F0"},
	matAntBFar:    {"#5A4A96", "#5A4A96", "#5A4A96"},
	matAntPlus:    {"#FF6A55", "#FF6A55", "#FF6A55"},
	matAntMinus:   {"#5C86FF", "#5C86FF", "#5C86FF"},
	matAntRod:     {"#B9C0CC", "#B9C0CC", "#B9C0CC"},
	matAntCurrent: {"#FFE0A0", "#FFE0A0", "#FFE0A0"},
	matAntSpark:   {"#F6F0FF", "#F6F0FF", "#F6F0FF"},
	matAntHaze:    {"#26385A", "#26385A", "#26385A"},

	// lorenz
	matLorenzColdFar:   {"#2D5280", "#2D5280", "#2D5280"},
	matLorenzCold:      {"#4D8FD6", "#4D8FD6", "#4D8FD6"},
	matLorenzColdLit:   {"#AEDCFF", "#AEDCFF", "#AEDCFF"},
	matLorenzWarmFar:   {"#874A2C", "#874A2C", "#874A2C"},
	matLorenzWarm:      {"#E38B4C", "#E38B4C", "#E38B4C"},
	matLorenzWarmLit:   {"#FFD9A3", "#FFD9A3", "#FFD9A3"},
	matLorenzGhostCold: {"#22344D", "#22344D", "#22344D"},
	matLorenzGhostWarm: {"#43302A", "#43302A", "#43302A"},
	matLorenzHead:      {"#FFFAF0", "#FFFAF0", "#FFFAF0"},
	matLorenzTwin:      {"#7DF5A6", "#7DF5A6", "#7DF5A6"},
	matLorenzTwinDim:   {"#3A8A5E", "#3A8A5E", "#3A8A5E"},
	matLorenzFixed:     {"#8E94B8", "#8E94B8", "#8E94B8"},

	// mandelbrot
	matMbIndigo:  {"#2B2D6B", "#2B2D6B", "#2B2D6B"},
	matMbViolet:  {"#46379A", "#46379A", "#46379A"},
	matMbPurple:  {"#6A3DAA", "#6A3DAA", "#6A3DAA"},
	matMbPlum:    {"#93409F", "#93409F", "#93409F"},
	matMbMagenta: {"#C04888", "#C04888", "#C04888"},
	matMbRose:    {"#E2696E", "#E2696E", "#E2696E"},
	matMbAmber:   {"#F29A58", "#F29A58", "#F29A58"},
	matMbGold:    {"#F7CD80", "#F7CD80", "#F7CD80"},
	matMbPale:    {"#FFF0CC", "#FFF0CC", "#FFF0CC"},

	// julia
	matJuDeep:   {"#1F2B4D", "#1F2B4D", "#1F2B4D"},
	matJuBand:   {"#2E4677", "#2E4677", "#2E4677"},
	matJuGlow:   {"#4C78B4", "#4C78B4", "#4C78B4"},
	matJuEdge:   {"#A9DDF6", "#A9DDF6", "#A9DDF6"},
	matJuBright: {"#F2FAFF", "#F2FAFF", "#F2FAFF"},
	matJuBody:   {"#6F68B8", "#6F68B8", "#6F68B8"},
	matJuTintA:  {"#C9668A", "#C9668A", "#C9668A"},
	matJuTintB:  {"#4FAE92", "#4FAE92", "#4FAE92"},
	matJuTintC:  {"#D2A055", "#D2A055", "#D2A055"},
	matJuRing:   {"#B8A8F0", "#B8A8F0", "#B8A8F0"},
	matJuMap:    {"#56658F", "#56658F", "#56658F"},
	matJuMapLit: {"#FFD47E", "#FFD47E", "#FFD47E"},

	// apollonian
	matApDeep:    {"#3D4494", "#3D4494", "#3D4494"},
	matApBlue:    {"#4064BE", "#4064BE", "#4064BE"},
	matApAzure:   {"#3D86D0", "#3D86D0", "#3D86D0"},
	matApTeal:    {"#3AA6C4", "#3AA6C4", "#3AA6C4"},
	matApAqua:    {"#55C6C0", "#55C6C0", "#55C6C0"},
	matApMint:    {"#86DCCB", "#86DCCB", "#86DCCB"},
	matApPale:    {"#B4EBDD", "#B4EBDD", "#B4EBDD"},
	matApDust:    {"#34416E", "#34416E", "#34416E"},
	matApLit:     {"#F0FCFF", "#F0FCFF", "#F0FCFF"},
	matApNumeral: {"#5C70A6", "#5C70A6", "#5C70A6"},
	matApGold:    {"#E8B45A", "#E8B45A", "#E8B45A"},
	matApGlow:    {"#FFE4A3", "#FFE4A3", "#FFE4A3"},

	// penrose
	matPenDart:     {"#9A4F86", "#9A4F86", "#9A4F86"},
	matPenEdge:     {"#5E6FA6", "#5E6FA6", "#5E6FA6"},
	matPenDartEdge: {"#B0619A", "#B0619A", "#B0619A"},
	matPenGold:     {"#F0BC5E", "#F0BC5E", "#F0BC5E"},
	matPenGoldLit:  {"#FFD683", "#FFD683", "#FFD683"},
	matPenGoldDim:  {"#8C6C3C", "#8C6C3C", "#8C6C3C"},
	matPenTeal:     {"#3FA3A2", "#3FA3A2", "#3FA3A2"},
	matPenTealLit:  {"#8FE6DC", "#8FE6DC", "#8FE6DC"},
	matPenTealDim:  {"#2C6E70", "#2C6E70", "#2C6E70"},
	matPenTrace:    {"#FFF7E4", "#FFF7E4", "#FFF7E4"},
	matPenFaint:    {"#283352", "#283352", "#283352"},

	// primes
	matPrPath:      {"#2A3352", "#2A3352", "#2A3352"},
	matPrComposite: {"#4A5578", "#4A5578", "#4A5578"},
	matPrime:       {"#A9BFEA", "#A9BFEA", "#A9BFEA"},
	matPrTwin:      {"#6FD3C0", "#6FD3C0", "#6FD3C0"},
	matPrWarm:      {"#E9B07C", "#E9B07C", "#E9B07C"},
	matPrHot:       {"#FFD25E", "#FFD25E", "#FFD25E"},
	matPrNew:       {"#F4F8FF", "#F4F8FF", "#F4F8FF"},
	matPrGlint:     {"#FFF3E6", "#FFF3E6", "#FFF3E6"},
	matPrEnter:     {"#FF6FA6", "#FF6FA6", "#FF6FA6"},
	matPrEnterLine: {"#7C3A60", "#7C3A60", "#7C3A60"},
	matPrGlow:      {"#5A4A2A", "#5A4A2A", "#5A4A2A"},
	matPrimeFar:    {"#61779F", "#61779F", "#61779F"},

	// sunflower
	matSunEye:      {"#4F7A32", "#4F7A32", "#4F7A32"},
	matSunBud:      {"#A4AE45", "#A4AE45", "#A4AE45"},
	matSunPollen:   {"#FFD84A", "#FFD84A", "#FFD84A"},
	matSunStigma:   {"#EE9A30", "#EE9A30", "#EE9A30"},
	matSunSeedDeep: {"#5A3522", "#5A3522", "#5A3522"},
	matSunSeed:     {"#80502C", "#80502C", "#80502C"},
	matSunSeedWarm: {"#AC7240", "#AC7240", "#AC7240"},
	matSunSpiral:   {"#EDC47C", "#EDC47C", "#EDC47C"},
	matSunPetalLit: {"#FFE98C", "#FFE98C", "#FFE98C"},
	matSunPetal:    {"#FBC630", "#FBC630", "#FBC630"},
	matSunPetalDim: {"#DE8E1E", "#DE8E1E", "#DE8E1E"},
	matSunGreen:    {"#5E9238", "#5E9238", "#5E9238"},

	// fourier
	matFourierCircA: {"#45558C", "#45558C", "#45558C"},
	matFourierCircB: {"#2F6C78", "#2F6C78", "#2F6C78"},
	matFourierCircC: {"#6A4A80", "#6A4A80", "#6A4A80"},
	matFourierCircD: {"#7A4C5E", "#7A4C5E", "#7A4C5E"},
	matFourierArm:   {"#C5D2EA", "#C5D2EA", "#C5D2EA"},
	matFourierTip:   {"#FFFDF2", "#FFFDF2", "#FFFDF2"},
	matFourierHot:   {"#FFEBB5", "#FFEBB5", "#FFEBB5"},
	matFourierInk:   {"#F2B84B", "#F2B84B", "#F2B84B"},
	matFourierOld:   {"#B07E34", "#B07E34", "#B07E34"},
	matFourierFaint: {"#5C4526", "#5C4526", "#5C4526"},
	matFourierSkel:  {"#7FE3F0", "#7FE3F0", "#7FE3F0"},
	matFourierSpeck: {"#283142", "#283142", "#283142"},

	// zeta
	matZetaGrid:     {"#232C3B", "#232C3B", "#232C3B"},
	matZetaAxis:     {"#3B4860", "#3B4860", "#3B4860"},
	matZetaGhostFar: {"#322E62", "#322E62", "#322E62"},
	matZetaGhost:    {"#5046A0", "#5046A0", "#5046A0"},
	matZetaViolet:   {"#8661D0", "#8661D0", "#8661D0"},
	matZetaRose:     {"#D96DAE", "#D96DAE", "#D96DAE"},
	matZetaAmber:    {"#FFB37C", "#FFB37C", "#FFB37C"},
	matZetaHead:     {"#FFF5E6", "#FFF5E6", "#FFF5E6"},
	matZetaZero:     {"#F2C760", "#F2C760", "#F2C760"},
	matZetaFlash:    {"#FFF2C4", "#FFF2C4", "#FFF2C4"},
	matZetaAhead:    {"#7EDCF2", "#7EDCF2", "#7EDCF2"},
	matZetaScope:    {"#5FD3B0", "#5FD3B0", "#5FD3B0"},

	// hopf
	matHopfRed:       {"#F0525E", "#F0525E", "#F0525E"},
	matHopfGold:      {"#F2B23A", "#F2B23A", "#F2B23A"},
	matHopfGreen:     {"#55CC6E", "#55CC6E", "#55CC6E"},
	matHopfCyan:      {"#36C2DE", "#36C2DE", "#36C2DE"},
	matHopfBlue:      {"#5A78F0", "#5A78F0", "#5A78F0"},
	matHopfMagenta:   {"#C45ADF", "#C45ADF", "#C45ADF"},
	matHopfRedPale:   {"#F5959B", "#F5959B", "#F5959B"},
	matHopfGoldPale:  {"#F7D284", "#F7D284", "#F7D284"},
	matHopfGreenPale: {"#9BE3AB", "#9BE3AB", "#9BE3AB"},
	matHopfCyanPale:  {"#8EDCEE", "#8EDCEE", "#8EDCEE"},
	matHopfBluePale:  {"#A5B3F7", "#A5B3F7", "#A5B3F7"},
	matHopfMagPale:   {"#DEA2F0", "#DEA2F0", "#DEA2F0"},

	// tesseract
	matTesIndigoLit: {"#C4C9FF", "#C4C9FF", "#C4C9FF"},
	matTesIndigo:    {"#7B83F4", "#7B83F4", "#7B83F4"},
	matTesIndigoDim: {"#3A3F86", "#3A3F86", "#3A3F86"},
	matTesCyanLit:   {"#C8F6FF", "#C8F6FF", "#C8F6FF"},
	matTesCyan:      {"#4CC9E4", "#4CC9E4", "#4CC9E4"},
	matTesCyanDim:   {"#1F5A6C", "#1F5A6C", "#1F5A6C"},
	matTesGoldLit:   {"#FFF1C8", "#FFF1C8", "#FFF1C8"},
	matTesGold:      {"#F0BC52", "#F0BC52", "#F0BC52"},
	matTesGoldDim:   {"#735524", "#735524", "#735524"},
	matTesCoralLit:  {"#FFD3D6", "#FFD3D6", "#FFD3D6"},
	matTesCoral:     {"#FF6F7E", "#FF6F7E", "#FF6F7E"},
	matTesCoralDim:  {"#7A2F3B", "#7A2F3B", "#7A2F3B"},

	// chirp
	matChirpGrid:      {"#1F273B", "#1F273B", "#1F273B"},
	matChirpStretch:   {"#4E3870", "#4E3870", "#4E3870"},
	matChirpStretchHi: {"#A473C8", "#A473C8", "#A473C8"},
	matChirpCrest:     {"#4C78CC", "#4C78CC", "#4C78CC"},
	matChirpCrestHi:   {"#A6C8FA", "#A6C8FA", "#A6C8FA"},
	matChirpRing:      {"#FFE1A6", "#FFE1A6", "#FFE1A6"},
	matChirpHalo:      {"#7D6644", "#7D6644", "#7D6644"},
	matChirpNotch:     {"#6B2A1C", "#6B2A1C", "#6B2A1C"},
	matChirpFlash:     {"#F6F8FF", "#F6F8FF", "#F6F8FF"},
	matChirpTrace:     {"#CFE0F7", "#CFE0F7", "#CFE0F7"},
	matChirpTraceDim:  {"#34425C", "#34425C", "#34425C"},
	matChirpMarker:    {"#FFD27A", "#FFD27A", "#FFD27A"},
	matChirpL1:        {"#4DA3F0", "#4DA3F0", "#4DA3F0"},
	matChirpH1:        {"#F26457", "#F26457", "#F26457"},

	// dna
	matDNAStrand: {"#7F93B8", "#7F93B8", "#7F93B8"},
	matDNALit:    {"#E4ECF8", "#E4ECF8", "#E4ECF8"},
	matDNAA:      {"#E3806B", "#E3806B", "#E3806B"},
	matDNAT:      {"#E8BC6A", "#E8BC6A", "#E8BC6A"},
	matDNAG:      {"#6EC08F", "#6EC08F", "#6EC08F"},
	matDNAC:      {"#6D9EDB", "#6D9EDB", "#6D9EDB"},
	matDNAEnzyme: {"#FFD9A6", "#FFD9A6", "#FFD9A6"},
	matDNAUV:     {"#AC8CFF", "#AC8CFF", "#AC8CFF"},

	// neuron
	matNeuronMembrane: {"#7F95B8", "#7F95B8", "#7F95B8"},
	matNeuronDeep:     {"#3D4A60", "#3D4A60", "#3D4A60"},
	matNeuronMyelin:   {"#AFBACD", "#AFBACD", "#AFBACD"},
	matNeuronSpike:    {"#5FE0FF", "#5FE0FF", "#5FE0FF"},
	matNeuronRefract:  {"#7766C4", "#7766C4", "#7766C4"},
	matNeuronAmber:    {"#F2B35E", "#F2B35E", "#F2B35E"},
	matNeuronPost:     {"#9B5B8E", "#9B5B8E", "#9B5B8E"},
	matNeuronPostGlow: {"#FF82C6", "#FF82C6", "#FF82C6"},

	// mitosis
	matMitDNADim:      {"#2C4A80", "#2C4A80", "#2C4A80"},
	matMitDNA:         {"#4F8FE8", "#4F8FE8", "#4F8FE8"},
	matMitChromosome:  {"#9FDBFF", "#9FDBFF", "#9FDBFF"},
	matMitTubuleDim:   {"#2F6A4C", "#2F6A4C", "#2F6A4C"},
	matMitTubule:      {"#72DE9C", "#72DE9C", "#72DE9C"},
	matMitKinetochore: {"#FF52AA", "#FF52AA", "#FF52AA"},
	matMitLamin:       {"#9C8CF0", "#9C8CF0", "#9C8CF0"},
	matMitActin:       {"#E0605A", "#E0605A", "#E0605A"},

	// physarum
	matPhLemon:  {"#FAF07A", "#FAF07A", "#FAF07A"},
	matPhYellow: {"#F5CB2E", "#F5CB2E", "#F5CB2E"},
	matPhGold:   {"#D99B1E", "#D99B1E", "#D99B1E"},
	matPhOchre:  {"#9E6A1A", "#9E6A1A", "#9E6A1A"},
	matPhSlime:  {"#4F4C26", "#4F4C26", "#4F4C26"},
	matPhOat:    {"#EAD5A6", "#EAD5A6", "#EAD5A6"},
	matPhOatDim: {"#8C7C5C", "#8C7C5C", "#8C7C5C"},
	matPhAgar:   {"#33403C", "#33403C", "#33403C"},

	// turing
	matTurGround: {"#5A4C3C", "#5A4C3C", "#5A4C3C"},
	matTurOchre:  {"#D9853A", "#D9853A", "#D9853A"},
	matTurGold:   {"#FFE7A6", "#FFE7A6", "#FFE7A6"},
	matTurIndigo: {"#7590E6", "#7590E6", "#7590E6"},
	matTurSilver: {"#D4EEF6", "#D4EEF6", "#D4EEF6"},
	matTurCoral:  {"#F07C62", "#F07C62", "#F07C62"},
	matTurPeach:  {"#FFD4B0", "#FFD4B0", "#FFD4B0"},

	// ants
	matAntSoil:  {"#4A3D32", "#4A3D32", "#4A3D32"},
	matAntHome:  {"#336D69", "#336D69", "#336D69"},
	matAntFood:  {"#B98741", "#B98741", "#B98741"},
	matAnt:      {"#D2573A", "#D2573A", "#D2573A"},
	matAntSugar: {"#F6F0E0", "#F6F0E0", "#F6F0E0"},
	matAntSeed:  {"#D2AE74", "#D2AE74", "#D2AE74"},
	matAntStone: {"#7A6F63", "#7A6F63", "#7A6F63"},
	matAntNest:  {"#94704C", "#94704C", "#94704C"},

	// abyss
	matAbyssSnowFar:  {"#2B3545", "#2B3545", "#2B3545"},
	matAbyssVeil:     {"#4D627C", "#4D627C", "#4D627C"},
	matAbyssBell:     {"#A9BCD2", "#A9BCD2", "#A9BCD2"},
	matAbyssGlow:     {"#3D9BE0", "#3D9BE0", "#3D9BE0"},
	matAbyssSpark:    {"#9BE6FF", "#9BE6FF", "#9BE6FF"},
	matAbyssEmber:    {"#1F5C78", "#1F5C78", "#1F5C78"},
	matAbyssPale:     {"#DCE9F7", "#DCE9F7", "#DCE9F7"},
	matAbyssWarm:     {"#E8A583", "#E8A583", "#E8A583"},
	matAbyssWarmFar:  {"#A8776A", "#A8776A", "#A8776A"},
	matAbyssAtolla:   {"#6E2A3C", "#6E2A3C", "#6E2A3C"},
	matAbyssAtollaIn: {"#A23A4E", "#A23A4E", "#A23A4E"},

	// chromatin
	matChrH3:       {"#E4788A", "#E4788A", "#E4788A"},
	matChrH4:       {"#F2A06A", "#F2A06A", "#F2A06A"},
	matChrH2A:      {"#E9CF7A", "#E9CF7A", "#E9CF7A"},
	matChrH2B:      {"#C08AD6", "#C08AD6", "#C08AD6"},
	matChrShade:    {"#6E4656", "#6E4656", "#6E4656"},
	matChrH1:       {"#5FD0C0", "#5FD0C0", "#5FD0C0"},
	matChrFibre:    {"#A895D6", "#A895D6", "#A895D6"},
	matChrBody:     {"#7E8FE8", "#7E8FE8", "#7E8FE8"},
	matChrBodyLit:  {"#CFD8FF", "#CFD8FF", "#CFD8FF"},
	matChrBand:     {"#3E4A9A", "#3E4A9A", "#3E4A9A"},
	matChrScaffold: {"#F6D48A", "#F6D48A", "#F6D48A"},
	matChrGFP:      {"#6CFF9A", "#6CFF9A", "#6CFF9A"},

	// orbital
	matOrbPlusHi:    {"#FFCB7A", "#FFCB7A", "#FFCB7A"},
	matOrbPlus:      {"#E0913F", "#E0913F", "#E0913F"},
	matOrbPlusDeep:  {"#8A5429", "#8A5429", "#8A5429"},
	matOrbMinusHi:   {"#9CCBFF", "#9CCBFF", "#9CCBFF"},
	matOrbMinus:     {"#4C87DE", "#4C87DE", "#4C87DE"},
	matOrbMinusDeep: {"#2D4A7A", "#2D4A7A", "#2D4A7A"},
	matOrbNucleus:   {"#FFF6EA", "#FFF6EA", "#FFF6EA"},
	matOrbUV:        {"#D6C8FF", "#D6C8FF", "#D6C8FF"},
	matOrbViolet:    {"#9A6BFF", "#9A6BFF", "#9A6BFF"},
	matOrbCyan:      {"#3FE6EE", "#3FE6EE", "#3FE6EE"},
	matOrbRed:       {"#FF4B3A", "#FF4B3A", "#FF4B3A"},
	matOrbIR:        {"#D0567E", "#D0567E", "#D0567E"},

	// blackhole (lensed)
	matBHEmber:   {"#7A2A16", "#7A2A16", "#7A2A16"},
	matBHRed:     {"#B03A1A", "#B03A1A", "#B03A1A"},
	matBHOrange:  {"#E0601F", "#E0601F", "#E0601F"},
	matBHAmber:   {"#F28C2E", "#F28C2E", "#F28C2E"},
	matBHGold:    {"#F7AE4C", "#F7AE4C", "#F7AE4C"},
	matBHPale:    {"#FBC874", "#FBC874", "#FBC874"},
	matBHCream:   {"#FFE1A6", "#FFE1A6", "#FFE1A6"},
	matBHWhite:   {"#E6ECFF", "#E6ECFF", "#E6ECFF"},
	matBHFlare:   {"#FFFFFF", "#FFFFFF", "#FFFFFF"},
	matBHStar:    {"#9AA6BE", "#9AA6BE", "#9AA6BE"},
	matBHStarDim: {"#4B5468", "#4B5468", "#4B5468"},

	// shore
	matShoreStar:     {"#3E4760", "#3E4760", "#3E4760"},
	matShoreMoon:     {"#B9C0CC", "#B9C0CC", "#B9C0CC"},
	matShoreGlitter:  {"#8A93A6", "#8A93A6", "#8A93A6"},
	matShoreSwellFar: {"#26354A", "#26354A", "#26354A"},
	matShoreSwell:    {"#3D5373", "#3D5373", "#3D5373"},
	matShoreFoam:     {"#8797AC", "#8797AC", "#8797AC"},
	matShoreLace:     {"#5E6C80", "#5E6C80", "#5E6C80"},
	matShoreSand:     {"#3A342C", "#3A342C", "#3A342C"},
	matShoreGlowDim:  {"#1D6A9C", "#1D6A9C", "#1D6A9C"},
	matShoreGlow:     {"#2FA8F0", "#2FA8F0", "#2FA8F0"},
	matShoreGlowHot:  {"#9AE8FF", "#9AE8FF", "#9AE8FF"},
	// pond
	matPondBank:    {"#2C3646", "#2C3646", "#2C3646"},
	matPondMoon:    {"#4F5A6E", "#4F5A6E", "#4F5A6E"},
	matPondStreak:  {"#344257", "#344257", "#344257"},
	matPondSplash:  {"#C8D6EA", "#C8D6EA", "#C8D6EA"},
	matPondRingNew: {"#7489A8", "#7489A8", "#7489A8"},
	matPondRing:    {"#55688A", "#55688A", "#55688A"},
	matPondRingFar: {"#34435C", "#34435C", "#34435C"},
	matPondGlint:   {"#8C97AD", "#8C97AD", "#8C97AD"},
	matPondCarp:    {"#F4F7FC", "#F4F7FC", "#F4F7FC"},
	matPondFlash:   {"#DCE8F8", "#DCE8F8", "#DCE8F8"},
	matPondBig:     {"#9FB6D6", "#9FB6D6", "#9FB6D6"},
	// embers
	matEmberWhite:   {"#FFE9B0", "#FFE9B0", "#FFE9B0"},
	matEmberOrange:  {"#F08A2C", "#F08A2C", "#F08A2C"},
	matEmberRed:     {"#B03A1C", "#B03A1C", "#B03A1C"},
	matEmberDark:    {"#5C2214", "#5C2214", "#5C2214"},
	matEmberFlare:   {"#FFF4D6", "#FFF4D6", "#FFF4D6"},
	matEmberGlowFar: {"#3A1D12", "#3A1D12", "#3A1D12"},
	matEmberGlow:    {"#6E3418", "#6E3418", "#6E3418"},
	matEmberGlowHot: {"#B5581F", "#B5581F", "#B5581F"},
	matFireCore:     {"#FFF2C6", "#FFF2C6", "#FFF2C6"},
	matFireYellow:   {"#FFC845", "#FFC845", "#FFC845"},
	matFireOrange:   {"#F5852A", "#F5852A", "#F5852A"},
	matFireRed:      {"#C23E1C", "#C23E1C", "#C23E1C"},
	matFireLog:      {"#5A2616", "#5A2616", "#5A2616"},
	matFireLogLit:   {"#8C3A16", "#8C3A16", "#8C3A16"},
	matFireCoal:     {"#A8321A", "#A8321A", "#A8321A"},
	matFireCoalHot:  {"#EE7426", "#EE7426", "#EE7426"},
	matFireCoalDim:  {"#5E1E12", "#5E1E12", "#5E1E12"},
	matFireCoalChar: {"#41160E", "#41160E", "#41160E"},
	matFireSeam:     {"#F27A24", "#F27A24", "#F27A24"},
	matFireSeamDim:  {"#9A2E14", "#9A2E14", "#9A2E14"},
	matFireStone:    {"#3D2A22", "#3D2A22", "#3D2A22"},
	// icefish
	matIceStar:            {"#3E4760", "#3E4760", "#3E4760"},
	matIceStarBright:      {"#8A96B2", "#8A96B2", "#8A96B2"},
	matIceMoon:            {"#EEF3FB", "#EEF3FB", "#EEF3FB"},
	matIceMoonDim:         {"#9DB0D0", "#9DB0D0", "#9DB0D0"},
	matIceAurora:          {"#4FD3A0", "#4FD3A0", "#4FD3A0"},
	matIceAuroraMid:       {"#36957C", "#36957C", "#36957C"},
	matIceAuroraDim:       {"#23545A", "#23545A", "#23545A"},
	matIceHorizon:         {"#2A3550", "#2A3550", "#2A3550"},
	matIceRidge:           {"#26314A", "#26314A", "#26314A"},
	matIceDrift:           {"#2B3954", "#2B3954", "#2B3954"},
	matIceSnow:            {"#C4D2E4", "#C4D2E4", "#C4D2E4"},
	matIceSnowFar:         {"#5D6C84", "#5D6C84", "#5D6C84"},
	matIceSnowWarm:        {"#E0B27A", "#E0B27A", "#E0B27A"},
	matIceSpindrift:       {"#7F90AA", "#7F90AA", "#7F90AA"},
	matIceIglooShade:      {"#3A4866", "#3A4866", "#3A4866"},
	matIceIglooDim:        {"#5E6E8E", "#5E6E8E", "#5E6E8E"},
	matIceIgloo:           {"#8D9DBC", "#8D9DBC", "#8D9DBC"},
	matIceIglooLit:        {"#B3C2DC", "#B3C2DC", "#B3C2DC"},
	matIceIglooHi:         {"#D2DDF0", "#D2DDF0", "#D2DDF0"},
	matIceIglooRim:        {"#6F84AC", "#6F84AC", "#6F84AC"},
	matIceIglooWarm:       {"#D2B48E", "#D2B48E", "#D2B48E"},
	matIceIglooWarmDim:    {"#8E765E", "#8E765E", "#8E765E"},
	matIceSeep:            {"#D98A44", "#D98A44", "#D98A44"},
	matIceDoor:            {"#FFE2A8", "#FFE2A8", "#FFE2A8"},
	matIceDoorEdge:        {"#EE9A48", "#EE9A48", "#EE9A48"},
	matIceDoorDeep:        {"#C8702E", "#C8702E", "#C8702E"},
	matIceSpill:           {"#5A3A26", "#5A3A26", "#5A3A26"},
	matIceSpillNear:       {"#94623A", "#94623A", "#94623A"},
	matIceSpillHot:        {"#D79250", "#D79250", "#D79250"},
	matIceParkaShade:      {"#4A3526", "#4A3526", "#4A3526"},
	matIceParka:           {"#664933", "#664933", "#664933"},
	matIceParkaLit:        {"#8A6442", "#8A6442", "#8A6442"},
	matIceParkaHi:         {"#B07B4C", "#B07B4C", "#B07B4C"},
	matIceTrimShade:       {"#7E6C58", "#7E6C58", "#7E6C58"},
	matIceTrim:            {"#B4A182", "#B4A182", "#B4A182"},
	matIceTrimLit:         {"#DCC8A4", "#DCC8A4", "#DCC8A4"},
	matIceRuffShade:       {"#9C907E", "#9C907E", "#9C907E"},
	matIceRuff:            {"#D2C3A6", "#D2C3A6", "#D2C3A6"},
	matIceRuffLit:         {"#F4E6C8", "#F4E6C8", "#F4E6C8"},
	matIceRuffMoon:        {"#B4C4DE", "#B4C4DE", "#B4C4DE"},
	matIceMitten:          {"#5E412C", "#5E412C", "#5E412C"},
	matIceBoot:            {"#3A2E24", "#3A2E24", "#3A2E24"},
	matIceBootLit:         {"#5A4838", "#5A4838", "#5A4838"},
	matIceRim:             {"#FFC07A", "#FFC07A", "#FFC07A"},
	matIceMoonRim:         {"#90A4C8", "#90A4C8", "#90A4C8"},
	matIceStick:           {"#A88458", "#A88458", "#A88458"},
	matIceLine:            {"#4F5D78", "#4F5D78", "#4F5D78"},
	matIceHole:            {"#9DB4D6", "#9DB4D6", "#9DB4D6"},
	matIceHoleDim:         {"#4C6286", "#4C6286", "#4C6286"},
	matIceSlush:           {"#3D5070", "#3D5070", "#3D5070"},
	matIceLantern:         {"#7A6650", "#7A6650", "#7A6650"},
	matIceFlame:           {"#FFE3A0", "#FFE3A0", "#FFE3A0"},
	matIceFlameEdge:       {"#F0A24A", "#F0A24A", "#F0A24A"},
	matIcePool:            {"#503420", "#503420", "#503420"},
	matIcePoolNear:        {"#8A5C32", "#8A5C32", "#8A5C32"},
	matIceBreath:          {"#7E8AA2", "#7E8AA2", "#7E8AA2"},
	matIceFish:            {"#E6EEF8", "#E6EEF8", "#E6EEF8"},
	matIceGlint:           {"#FFFFFF", "#FFFFFF", "#FFFFFF"},
	matIceSplash:          {"#B9CCE4", "#B9CCE4", "#B9CCE4"},
	matIceTaut:            {"#C8D4E6", "#C8D4E6", "#C8D4E6"},
	matIceHuskyDark:       {"#596070", "#596070", "#596070"},
	matIceHuskyDarkLit:    {"#857565", "#857565", "#857565"},
	matIceHuskyDarkShade:  {"#424857", "#424857", "#424857"},
	matIceHuskyWhite:      {"#CBD2DE", "#CBD2DE", "#CBD2DE"},
	matIceHuskyWhiteLit:   {"#EDD9BA", "#EDD9BA", "#EDD9BA"},
	matIceHuskyWhiteShade: {"#8C94A4", "#8C94A4", "#8C94A4"},
	matIceHuskyRim:        {"#FFC583", "#FFC583", "#FFC583"},
	matIceHuskyMoonRim:    {"#A2B6DA", "#A2B6DA", "#A2B6DA"},
	matIceHuskyTail:       {"#A9B1C0", "#A9B1C0", "#A9B1C0"},
	// embers: the cat (embers_cat.go)
	matCatDarkRim:     {"#D99558", "#D99558", "#D99558"},
	matCatDarkLit:     {"#8A7A6C", "#8A7A6C", "#8A7A6C"},
	matCatDarkFur:     {"#5E534A", "#5E534A", "#5E534A"},
	matCatDarkShade:   {"#3A332E", "#3A332E", "#3A332E"},
	matCatGingerRim:   {"#F2AE5C", "#F2AE5C", "#F2AE5C"},
	matCatGingerLit:   {"#D9822F", "#D9822F", "#D9822F"},
	matCatGingerFur:   {"#A0582A", "#A0582A", "#A0582A"},
	matCatGingerShade: {"#5C341C", "#5C341C", "#5C341C"},
	matCatDarkDim:     {"#5C4230", "#5C4230", "#5C4230"},
	matCatGingerDim:   {"#6E4426", "#6E4426", "#6E4426"},
	matCatDarkDeep:    {"#2B2622", "#2B2622", "#2B2622"},
	matCatGingerDeep:  {"#3B2417", "#3B2417", "#3B2417"},
	// rocket
	matRocketWhite:      {"#E8EBF0", "#E8EBF0", "#E8EBF0"},
	matRocketBlack:      {"#4A4F58", "#4A4F58", "#4A4F58"},
	matRocketMetal:      {"#7A828E", "#7A828E", "#7A828E"},
	matRocketTower:      {"#7E4634", "#7E4634", "#7E4634"},
	matRocketGround:     {"#3E3B33", "#3E3B33", "#3E3B33"},
	matRocketSea:        {"#29476A", "#29476A", "#29476A"},
	matRocketSmoke:      {"#8C8F94", "#8C8F94", "#8C8F94"},
	matRocketCloud:      {"#A9B6C6", "#A9B6C6", "#A9B6C6"},
	matRocketCloudDusk:  {"#C9907A", "#C9907A", "#C9907A"},
	matRocketCloudNight: {"#4A5262", "#4A5262", "#4A5262"},
	matRocketSkyBlue:    {"#6E9FD6", "#6E9FD6", "#6E9FD6"},
	matRocketSkyDusk:    {"#C47A86", "#C47A86", "#C47A86"},
	matRocketIndigo:     {"#4B47A0", "#4B47A0", "#4B47A0"},
	matRocketIndigoDim:  {"#2E2B66", "#2E2B66", "#2E2B66"},
	matRocketStar:       {"#9AA6BE", "#9AA6BE", "#9AA6BE"},
	matRocketStarDim:    {"#4B5468", "#4B5468", "#4B5468"},
	matRocketEarth:      {"#2F4F73", "#2F4F73", "#2F4F73"},
	matRocketAtmo:       {"#6FB6F2", "#6FB6F2", "#6FB6F2"},
	matRocketAtmoDim:    {"#2E5E8C", "#2E5E8C", "#2E5E8C"},
	matRocketCore:       {"#FFF5D6", "#FFF5D6", "#FFF5D6"},
	matRocketYellow:     {"#FFD45E", "#FFD45E", "#FFD45E"},
	matRocketOrange:     {"#F39A2E", "#F39A2E", "#F39A2E"},
	matRocketRed:        {"#B9531F", "#B9531F", "#B9531F"},
	matRocketSoot:       {"#5A3826", "#5A3826", "#5A3826"},
	matRocketBall:       {"#C8702E", "#C8702E", "#C8702E"},
	matRocketBallDim:    {"#6E3A1E", "#6E3A1E", "#6E3A1E"},
	matRocketBlue:       {"#9CC4F0", "#9CC4F0", "#9CC4F0"},
	matRocketBlueDim:    {"#3F5F86", "#3F5F86", "#3F5F86"},
	matRocketBlueHot:    {"#DDEEFF", "#DDEEFF", "#DDEEFF"},
	matRocketFade:       {"#2A2F38", "#2A2F38", "#2A2F38"},
	matRocketSunset:     {"#E8783A", "#E8783A", "#E8783A"},
	matRocketSunGlow:    {"#FFC870", "#FFC870", "#FFC870"},
	matRocketSun:        {"#FFF4D8", "#FFF4D8", "#FFF4D8"},
	matRocketCity:       {"#C9A25A", "#C9A25A", "#C9A25A"},
	matRippleDeep:       {"#1B314A", "#1B314A", "#1B314A"},
	matRippleMid:        {"#2D5275", "#2D5275", "#2D5275"},
	matRippleCyan:       {"#4B7FA3", "#4B7FA3", "#4B7FA3"},
	matRippleCrest:      {"#7EB4D4", "#7EB4D4", "#7EB4D4"},
	matRippleGlint:      {"#CFE8F7", "#CFE8F7", "#CFE8F7"},
	matRippleDrop:       {"#A9D5EC", "#A9D5EC", "#A9D5EC"},
}

// shadeHex scales a #RRGGBB colour's channels by f (f < 1 darkens).
func shadeHex(hex string, f float64) string {
	if len(hex) != 7 || hex[0] != '#' {
		return hex
	}
	v, err := strconv.ParseUint(hex[1:], 16, 32)
	if err != nil {
		return hex
	}
	ch := func(shift uint) int {
		c := float64((v>>shift)&0xFF) * f
		if c > 255 {
			c = 255
		}
		return int(c + 0.5)
	}
	return fmt.Sprintf("#%02X%02X%02X", ch(16), ch(8), ch(0))
}
