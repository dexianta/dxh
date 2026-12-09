package pixel

// The fourier scene's drawings, designed for it on a grid of ~100 units, y down. Outlines run
// clockwise; a stroke (the clef) is traced out and back along the same line.

func fourierDesigns() []fourierDesign {
	return []fourierDesign{
		fourierHummingbird(),
		fourierClef(),
		fourierMaple(),
		fourierSeahorse(),
		fourierPi(),
	}
}

func fourierP(x, y float64) fourierPt { return fourierPt{x: x, y: y} }
func fourierC(x, y float64) fourierPt { return fourierPt{x: x, y: y, corner: true} }

// fourierMirror completes a left–right symmetric outline from its right half, listed from the
// top of the axis down to the bottom of it (both ends on the axis x = ax).
func fourierMirror(ax float64, right []fourierPt) []fourierPt {
	out := append([]fourierPt(nil), right...)
	for i := len(right) - 2; i > 0; i-- {
		p := right[i]
		p.x = 2*ax - p.x
		out = append(out, p)
	}
	return out
}

// A hummingbird hovering, facing left: long bill, round head, wing raised up and back with its
// primaries splayed, a plump breast and a forked tail.
func fourierHummingbird() fourierDesign {
	return fourierDesign{name: "hummingbird", idle: 40, pts: []fourierPt{
		fourierC(2, 33),  // bill tip
		fourierP(16, 31), // bill, upper edge
		fourierC(27, 30),
		fourierP(30, 24), // forehead
		fourierP(36, 19),
		fourierP(44, 18), // crown
		fourierP(50, 21),
		fourierP(53, 27), // nape
		fourierC(56, 31), // wing root, leading edge
		fourierP(60, 22),
		fourierP(67, 13),
		fourierP(77, 6),
		fourierC(95, 0),  // wing tip
		fourierC(85, 10), // the primaries' notches along the trailing edge
		fourierC(90, 12),
		fourierC(79, 19),
		fourierC(83, 22),
		fourierC(73, 27),
		fourierP(69, 31),
		fourierC(66, 35), // wing root, trailing edge
		fourierP(69, 44), // back
		fourierP(73, 53),
		fourierC(78, 60),
		fourierC(97, 73), // outer tail feather
		fourierC(85, 72),
		fourierC(89, 89), // the fork's other tip
		fourierC(74, 72),
		fourierP(64, 69), // belly
		fourierP(52, 64),
		fourierP(43, 56),
		fourierP(38, 47), // breast
		fourierP(34, 40), // throat
		fourierC(28, 35), // chin
		fourierP(15, 34), // bill, lower edge
	}}
}

// A treble clef, one stroke: from the curl at the foot, up the stem to the loop at the top,
// down across the stem into the body, round it, and in to end on the G line.
func fourierClef() fourierDesign {
	return fourierDesign{name: "treble clef", idle: 64, stroke: true, pts: []fourierPt{
		fourierP(21, 90), // the foot's curl
		fourierP(17, 93),
		fourierP(20, 97),
		fourierP(26, 97),
		fourierP(31, 92),
		fourierP(32, 84), // the stem
		fourierP(32, 70),
		fourierP(31, 55),
		fourierP(30, 40),
		fourierP(29, 28),
		fourierP(29, 18),
		fourierP(30, 9), // the loop at the top
		fourierP(34, 3),
		fourierP(38, 5),
		fourierP(38, 12),
		fourierP(34, 20),
		fourierP(29, 27), // across the stem
		fourierP(22, 34),
		fourierP(16, 44),
		fourierP(13, 56), // the body: down the left
		fourierP(15, 68),
		fourierP(21, 77),
		fourierP(30, 80), // round the bottom
		fourierP(39, 76),
		fourierP(43, 67), // up the right
		fourierP(41, 58),
		fourierP(34, 53), // over the top
		fourierP(26, 55),
		fourierP(23, 62),
		fourierP(26, 67),
		fourierP(30, 66), // in to the G line
	}}
}

// A maple leaf: five serrated lobes on a short stem.
func fourierMaple() fourierDesign {
	return fourierDesign{name: "maple leaf", idle: 90, pts: fourierMirror(50, []fourierPt{
		fourierC(50, 1), // the top point
		fourierC(56, 16),
		fourierC(64, 14),
		fourierC(62, 28),
		fourierC(70, 26),
		fourierP(68, 44), // the sinus between the top lobe and a side lobe
		fourierC(80, 34),
		fourierC(78, 46),
		fourierC(88, 44),
		fourierC(84, 54),
		fourierC(94, 58), // a side lobe's point
		fourierC(77, 68),
		fourierC(80, 76),
		fourierC(62, 74),
		fourierC(64, 82), // a lower lobe
		fourierC(51.2, 79),
		fourierC(51, 99), // the stem
		fourierC(50, 99),
	})}
}

// A seahorse facing right: snout, crown, a curved back with its fin, belly, curled tail.
func fourierSeahorse() fourierDesign {
	return fourierDesign{name: "seahorse", idle: 40, pts: []fourierPt{
		fourierC(68, 22), // snout tip, top
		fourierP(56, 21),
		fourierP(47, 18), // forehead
		fourierC(44, 11), // the crown
		fourierC(41, 5),
		fourierC(38, 10),
		fourierC(34, 8),
		fourierP(30, 14), // back of the head
		fourierP(28, 22),
		fourierP(26, 31), // back
		fourierP(21, 40),
		fourierC(19, 46), // the dorsal fin
		fourierC(11, 50),
		fourierC(13, 57),
		fourierC(20, 58),
		fourierP(22, 66),
		fourierP(26, 78),
		fourierP(32, 90), // the tail, outer edge
		fourierP(40, 98),
		fourierP(50, 100),
		fourierP(57, 94),
		fourierP(57, 86),
		fourierP(51, 81), // the curl
		fourierP(45, 84),
		fourierP(45, 90),
		fourierC(50, 92), // the tail's tip
		fourierP(48, 87),
		fourierP(43, 84), // the tail, inner edge
		fourierP(40, 78),
		fourierP(46, 72), // belly
		fourierP(53, 62),
		fourierP(54, 48),
		fourierP(50, 38), // chest
		fourierP(46, 31), // throat
		fourierP(52, 27),
		fourierC(68, 27), // snout tip, bottom
	}}
}

// π, a bold calligraphic one.
func fourierPi() fourierDesign {
	return fourierDesign{name: "pi", idle: 56, pts: []fourierPt{
		fourierC(6, 20),
		fourierP(10, 11),
		fourierP(20, 8),
		fourierC(94, 8),
		fourierC(94, 18),
		fourierC(71, 18), // the right leg
		fourierP(71, 70),
		fourierP(74, 80),
		fourierC(82, 82),
		fourierC(80, 89),
		fourierP(68, 88),
		fourierP(62, 78),
		fourierC(62, 18),
		fourierC(35, 18), // the left leg
		fourierP(33, 50),
		fourierP(26, 74),
		fourierC(18, 88),
		fourierP(12, 86),
		fourierP(18, 70),
		fourierP(24, 46),
		fourierC(26, 18),
		fourierC(14, 18),
	}}
}
