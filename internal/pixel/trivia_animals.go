package pixel

// Notes for /pixel sheep (sheep.go), sparrows (sparrows.go) and ducks (ducks.go).

const (
	sheepWhistleNote = "Shepherds steer a dog by whistle: one call sends it clockwise round the sheep, another the other way, and one long blast means lie down."
	sheepEyeNote     = "\"The eye\": a border collie holds sheep where they are with a low crouch and a fixed stare, much as a wolf does before it hunts."

	sparrowsClapNote = "A startled bird often flies because its neighbours do, before it has seen the danger itself. So the whole flock goes almost at once."

	ducksOatsNote = "Oats, peas and sweetcorn are good for ducks. Bread fills them up but has little in it that they need."
)

var sheepNotes = []string{
	"Sheep remember faces. In one study they told 50 other sheep apart from photos, and still knew them two years later.",
	"A sheep's pupils are slots lying on their side. They let it see nearly all the way round without turning its head.",
	"Sheep eat twice: they swallow grass quickly, then lie down, bring it back up and chew it properly.",
	"Two white sheep can have a black lamb if both carry the gene. Black wool can't be dyed, so it used to sell for less.",
	"When a dog comes near, every sheep heads for the middle of the flock, where it's safest. That's what makes them bunch up.",
	"A 2014 study found a sheepdog needs two rules: fetch the sheep that stray, and once they're together, push from behind.",
}

var sparrowsNotes = []string{
	"Birds can sit on a live wire because both feet touch the same one. With no difference in voltage between them, no current flows through the bird.",
	"A puffed-up sparrow is a cold one: fluffed feathers hold warm air. Japan calls it fukura suzume, and it's a sign of good luck.",
	"Brown cap and a black spot on white cheeks: these are tree sparrows. Males and females look the same.",
	"Sparrows flap in bursts and shut their wings in between, so they fly in little bounces.",
	"Sparrows bathe in dust as well as water. It soaks up old oil in their feathers and helps against mites.",
	"Sparrows have lived beside people since farming began, eating spilled grain and nesting under the roofs.",
}

var ducksNotes = []string{
	"Tail up: mallards feed by tipping over to reach plants on the bottom, paddling to stay upside down. They hardly ever dive.",
	"Ducklings follow the first moving thing they see after hatching. Konrad Lorenz had goslings follow him about in the 1930s.",
	"Ducklings in a line ride the wave of the one in front. A 2021 study found it even pushes the first one along, and gets passed on down the line.",
	"A duck's wake is about 39 degrees wide, and so is a ship's: in deep water the angle hardly depends on size or speed.",
	"Only female mallards give the loud quack. The drake's voice is a quiet rasp.",
	"There is no green in a drake's head. Tiny layers in the feathers reflect green light, so it can turn blue or black as he moves.",
	"Ducks at the edge of a sleeping group keep one eye open, and half the brain awake to watch with it.",
}

// triviaSheep: the whistle's note while the dog runs, its stare's while it holds them.
func triviaSheep(mo *Motion) (event string, standing []string) {
	switch q := &mo.fold; {
	case q.whistle > 0 && q.held == 0:
		return sheepWhistleNote, sheepNotes
	case q.whistle > 0 && q.dog.doing == dogLies:
		return sheepEyeNote, sheepNotes
	}
	return "", sheepNotes
}

func triviaSparrows(mo *Motion) (event string, standing []string) {
	if mo.wire.clap > 0 {
		return sparrowsClapNote, sparrowsNotes
	}
	return "", sparrowsNotes
}

// triviaDucks: the oats' note while Enter's handful is about.
func triviaDucks(mo *Motion) (event string, standing []string) {
	q := &mo.ducks
	if lying, flying := q.floating(); q.fed > 0 && lying+flying > 1 {
		return ducksOatsNote, ducksNotes
	}
	return "", ducksNotes
}
