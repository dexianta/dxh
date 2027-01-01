package pixel

// Notes for /pixel claw (claw.go) and /pixel diner (diner.go).

const (
	clawSlipNote = "That's no accident. On many machines the owner sets how often the claw grips at full strength; the rest of the time it's too weak to hold on."
	clawWinNote  = "The Guinness record for claw machines belongs to Yuka Nakajima of Japan, who has freed more than 3,500 toys from them."

	dinerPourNote = "The white wisp over a hot cup isn't steam, which can't be seen. It's tiny drops of water, formed as the steam meets cooler air."
	dinerCarNote  = "A car's lights cross a wall slowly where it's nearest and fast at the ends, though the car turns at a steady rate."
)

var clawNotes = []string{
	"Japan calls them UFO catchers, after a machine Sega brought out in 1985. Its claw looked like a flying saucer.",
	"The Erie Digger of the 1920s was a toy steam shovel behind glass. You turned a crank to dig for sweets and trinkets.",
	"In Japan a prize may be worth about 1,000 yen at most, so that playing for it doesn't count as gambling.",
	"Japanese arcades often help: if you've tried a few times and ask nicely, someone may move the toy closer to the chute.",
	"A cat can turn each ear on its own, half way round. That's how it listens to you with its back turned.",
}

var dinerNotes = []string{
	"After Nighthawks, which Edward Hopper finished in New York in January 1942. He left out the door to the street.",
	"Hopper said it was suggested by a restaurant on Greenwich Avenue where two streets meet. It was never a picture of a real place.",
	"\"Unconsciously, probably, I was painting the loneliness of a large city,\" Hopper said of it, years later.",
	"Hopper's wife Jo posed for the woman. He posed for the two customers himself, in a mirror.",
	"The Art Institute of Chicago bought Nighthawks within months, for 3,000 dollars. It has been there ever since.",
	"Fluorescent lights were only just coming into everyday use in the early 1940s. That cold, even glow on the street was something new.",
}

// triviaClaw: how a play went, as soon as it shows.
func triviaClaw(mo *Motion) (event string, standing []string) {
	g := &mo.claw
	n := g.now()
	if n.stage < clawLifts {
		return "", clawNotes
	}
	switch toy, _ := g.prizeIn(); {
	case g.play.end == clawSlips && !n.holds:
		return clawSlipNote, clawNotes
	case g.play.end == clawWins && toy > 0:
		return clawWinNote, clawNotes
	}
	return "", clawNotes
}

// triviaDiner: the coffee's note once it's poured, the headlights' as they go by.
func triviaDiner(mo *Motion) (event string, standing []string) {
	q := &mo.diner
	switch {
	case q.on && q.hot[q.cup] > dinerSteam-3:
		return dinerPourNote, dinerNotes
	case q.car > 1:
		return dinerCarNote, dinerNotes
	}
	return "", dinerNotes
}
