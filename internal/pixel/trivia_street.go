package pixel

const vendingDropNote = "Sold. Each column feeds first in, first out, so the bottle that drops is always the one that has been chilling the longest."

var vendingNotes = []string{
	"The weather on this street changes once a day, at midnight: rain, then snow, then cherry blossom, and round again.",
	"The bottles behind the glass are dummies. The real ones are stacked out of sight behind them and drop down a chute into the tray.",
	"Japan has over two million drinks machines, about one for every 60 people. Many stand on quiet streets like this one, lit all night.",
	"In winter many machines sell hot and cold drinks side by side. A heat pump moves the warmth it takes from the cold columns into the hot ones.",
}

// triviaVending: the sale while Enter's bottle is on its way, the standing notes otherwise.
func triviaVending(mo *Motion, st ambientState) (event string, standing []string) {
	if st.event > 0 {
		return vendingDropNote, vendingNotes
	}
	return "", vendingNotes
}

const trainArcNote = "That blue-white flash is an arc: ice on the wire lifts the pantograph for an instant, and the current jumps the gap."

var trainNotes = []string{
	"The arm on the roof is a pantograph. It presses a carbon strip up against the overhead wire to collect the current for the motors.",
	"The masts whip past while the mountains only creep back towards the horizon. That's motion parallax, one of the ways your eyes judge distance.",
	"The overhead wire isn't hung straight: it zigzags gently from side to side, so it wears the pantograph's strip evenly.",
	"A steel wheel touches its rail over a patch about the size of a small coin. That's why trains roll so easily, and why they take so long to stop.",
}

// triviaTrain: the arc while Enter's burst of speed is on, the standing notes otherwise.
func triviaTrain(mo *Motion, st ambientState) (event string, standing []string) {
	if st.event > 0 {
		return trainArcNote, trainNotes
	}
	return "", trainNotes
}

const steamWhistleNote = "That white jet is the whistle: steam straight from the boiler, blown hard across the sharp edge of a metal bell."

var steamNotes = []string{
	"Much of what pours from the chimney is steam. Each stroke's spent steam blasts up it, and that draught pulls air through the fire: hence the chuffs.",
	"A steam engine gets through several times more water than coal, by weight. The tender carries both, and water usually runs out first.",
	"The slatted wedge at the front is a pilot, or cowcatcher. It shoves things off the track before they can get under the wheels.",
	"Each turn of the big driving wheels takes one push and pull of the pistons, so fast engines had huge ones, some over two metres across.",
}

// triviaSteam: the whistle while Enter's blast is on, the standing notes otherwise.
func triviaSteam(mo *Motion, st ambientState) (event string, standing []string) {
	if st.event > 0 {
		return steamWhistleNote, steamNotes
	}
	return "", steamNotes
}
