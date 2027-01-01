package pixel

import "strings"

// The scene registry: names, aliases, captions and the throttle physics every scene shares.

// pixelEventTicks is the micro-event's length (ticks) after Enter.
const pixelEventTicks = 18

// warpIdleDrift is the slow idle drift added per tick while a scene is shown.
const warpIdleDrift = 0.04

type Scene string

const (
	SceneHole      Scene = "blackhole" // ray-traced black hole with orbiting companion star
	SceneEmbers    Scene = "embers"    // a campfire: curling flames over charred logs and glowing coals, embers rising; Enter: a gust of wind
	SceneIcefish   Scene = "icefish"   // an Inuit fisher from behind, jigging through the sea ice beside his igloo on an Arctic night; Enter: a catch
	ScenePond      Scene = "pond"      // rain on a still pond at night, rings spreading; Enter: a carp rises
	SceneShore     Scene = "shore"     // a night shore; Enter lights the breakers bioluminescent blue
	SceneAurora    Scene = "aurora"    // northern lights
	SceneRain      Scene = "rain"      // rainstorm
	SceneFireflies Scene = "fireflies" // wandering lights
	SceneSnow      Scene = "snow"      // snowfall
	SceneVending   Scene = "vending"   // a lit vending machine on a night street, its weather changing by the day; Enter: a bottle drops
	SceneTrain     Scene = "train"     // a local train running through the snow past far-off mountains at night; Enter: a burst of speed
	SceneSteam     Scene = "steam"     // an old coal-fired steam locomotive on the same line; Enter: the whistle
	SceneAbyss     Scene = "abyss"     // the deep sea: jellyfish, glowing wakes, a burglar alarm
	SceneJupiter   Scene = "jupiter"   // the whole planet turning, three of its moons going round it; Enter: a comet strikes
	SceneChickens  Scene = "chickens"  // hens and a rooster pottering about a fenced yard at night; Enter: a handful of corn
	SceneSheep     Scene = "sheep"     // a few sheep grazing on a hillside at night, and the dog that minds them; Enter: a whistle, and it gathers them
	SceneSparrows  Scene = "sparrows"  // a row of sparrows on a long wire at night; Enter: a clap, and they burst off and come back
	SceneDucks     Scene = "ducks"     // ducks and ducklings paddling about on dark water; Enter: a handful of oats
	SceneClaw      Scene = "claw"      // a claw machine full of soft toys on a dark street, a cat watching it; Enter: a play
	SceneDiner     Scene = "diner"     // a corner diner late at night, after Hopper; Enter: the man in white pours a coffee
)

// DefaultScene is the scene shown when no saved scene is set (or a retired one was saved).
const DefaultScene = SceneHole

// sceneOrder is the click-to-cycle order (and the /pixel option order).
var sceneOrder = []Scene{
	SceneEmbers,
	SceneHole,
	SceneIcefish,
	ScenePond,
	SceneShore,
	SceneAurora,
	SceneRain,
	SceneFireflies,
	SceneSnow,
	SceneVending,
	SceneTrain,
	SceneSteam,
	SceneAbyss,
	SceneJupiter,
	SceneChickens,
	SceneSheep,
	SceneSparrows,
	SceneDucks,
	SceneClaw,
	SceneDiner,
}

// Alias maps a /pixel argument (or a persisted value) to a scene.
func Alias(raw string) (Scene, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "blackhole", "black-hole", "hole", "singularity", "horizon":
		return SceneHole, true
	case "embers", "ember", "campfire", "fire", "sparks", "bonfire", "hearth":
		return SceneEmbers, true
	case "icefish", "ice-fish", "ice-fishing", "icefishing", "ice", "fishing", "fish", "angler", "lake", "frozen", "frozen-lake":
		return SceneIcefish, true
	case "pond", "ripples", "koi", "carp", "puddle":
		return ScenePond, true
	case "shore", "waves", "surf", "beach", "tide", "seashore", "coast":
		return SceneShore, true
	case "aurora", "borealis", "northern", "lights":
		return SceneAurora, true
	case "rain", "storm", "rainstorm", "thunder":
		return SceneRain, true
	case "fireflies", "firefly", "glow":
		return SceneFireflies, true
	case "snow", "blizzard", "winter", "snowfall":
		return SceneSnow, true
	case "vending", "vending-machine", "vendingmachine", "machine", "jihanki":
		return SceneVending, true
	case "train", "snowtrain", "snow-train", "railway", "densha":
		return SceneTrain, true
	case "steam", "steam-train", "steamtrain", "locomotive", "loco", "steam-engine", "coal":
		return SceneSteam, true
	case "chickens", "chicken", "hens", "hen", "rooster", "cock", "coop", "yard", "farm":
		return SceneChickens, true
	case "sheep", "lamb", "lambs", "flock", "collie", "sheepdog", "shepherd":
		return SceneSheep, true
	case "sparrows", "sparrow", "birds", "wire", "suzume":
		return SceneSparrows, true
	case "ducks", "duck", "ducklings", "duckling", "mallard", "mallards":
		return SceneDucks, true
	case "claw", "claw-machine", "clawmachine", "crane", "crane-game", "ufo-catcher", "arcade", "toys":
		return SceneClaw, true
	case "diner", "hopper", "hoppers", "nighthawks", "coffee", "cafe":
		return SceneDiner, true
	case "jupiter", "jove", "great-red-spot", "red-spot":
		return SceneJupiter, true
	case "abyss", "deep", "deepsea", "deep-sea", "jellyfish", "jelly", "jellies", "ocean", "sea", "plankton", "bioluminescence", "atolla", "midnight":
		return SceneAbyss, true
	}
	return "", false
}

// Parse resolves a scene name or alias, falling back to DefaultScene.
func Parse(raw string) Scene {
	if s, ok := Alias(raw); ok {
		return s
	}
	return DefaultScene
}

// Next is the scene after cur in cycle order.
func Next(cur Scene) Scene {
	for i, s := range sceneOrder {
		if s == cur {
			return sceneOrder[(i+1)%len(sceneOrder)]
		}
	}
	return DefaultScene
}

// Label is the scene's name (DefaultScene for the zero Scene).
func Label(s Scene) string {
	if s == "" {
		return string(DefaultScene)
	}
	return string(s)
}

// Title is the quiet gallery-label caption in the corner HUD.
func Title(s Scene) string {
	switch s {
	case SceneHole:
		return "event horizon"
	case SceneEmbers, SceneIcefish, ScenePond, SceneShore, SceneAurora, SceneRain, SceneFireflies, SceneSnow, SceneVending, SceneTrain, SceneSteam, SceneAbyss, SceneJupiter, SceneChickens, SceneSheep, SceneSparrows, SceneDucks, SceneClaw, SceneDiner:
		return string(s)
	default:
		return Title(DefaultScene)
	}
}

// Drifts reports scenes that keep a slow idle motion when you stop typing.
func Drifts(s Scene) bool {
	switch s {
	case SceneHole, SceneEmbers, SceneIcefish, ScenePond, SceneShore, SceneAurora, SceneRain, SceneFireflies, SceneSnow, SceneVending, SceneTrain, SceneSteam, SceneAbyss, SceneJupiter, SceneChickens, SceneSheep, SceneSparrows, SceneDucks, SceneClaw, SceneDiner:
		return true
	}
	return false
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
	switch s {
	case SceneHole:
		return holeToast
	case SceneEmbers:
		return "✦ embers · a bonfire · typing feeds it · Enter: a gust of wind"
	case SceneIcefish:
		return "✦ icefish · jigging beside an igloo on an Arctic night · typing blows the snow · Enter: a catch"
	case ScenePond:
		return "✦ pond · typing brings the rain · Enter: a carp rises"
	case SceneShore:
		return "✦ shore · typing raises the surf · Enter lights the breakers blue"
	case SceneAurora:
		return "✦ aurora · typing brightens the lights · Enter is a solar flare"
	case SceneRain:
		return "✦ rain · type harder for a downpour · Enter brings lightning"
	case SceneFireflies:
		return "✦ fireflies · typing stirs them up · Enter makes them pulse together"
	case SceneSnow:
		return "✦ snow · type fast for a blizzard · Enter sends a gust"
	case SceneVending:
		return vendingToast
	case SceneTrain:
		return trainToast
	case SceneSteam:
		return steamToast
	case SceneJupiter:
		return "✦ jupiter · typing turns it faster · Enter drops a comet"
	case SceneChickens:
		return "✦ chickens · typing drops them the odd grain · Enter: a handful of corn"
	case SceneSheep:
		return "✦ sheep · typing sends the dog round them · Enter: a whistle, and it gathers them"
	case SceneSparrows:
		return "✦ sparrows · typing stirs the wire · Enter: a clap, and off they fly"
	case SceneDucks:
		return "✦ ducks · typing drops them the odd oat · Enter: a handful, and they race for it"
	case SceneClaw:
		return "✦ claw · new toys each day · typing brings the petals down · Enter: a play, and the cat is watching"
	case SceneDiner:
		return "✦ diner · late, after Hopper · typing brings a car by · Enter: a coffee"
	}
	if t, ok := bioToast(s); ok {
		return t
	}
	return "✦ " + Title(s) + " · click the HUD to switch · /pixel off to hide"
}

// Scenes lists every scene in cycle order (the /pixel option order).
func Scenes() []Scene { return append([]Scene(nil), sceneOrder...) }

// Usage is the scene list for a usage line: "blackhole|embers|…".
func Usage() string {
	names := make([]string, len(sceneOrder))
	for i, s := range sceneOrder {
		names[i] = string(s)
	}
	return strings.Join(names, "|")
}
