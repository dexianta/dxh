package pixel

// The vending machine's cat, in the pixels of the mixed drawing, facing right. c, h and d are its
// coat, lit and in shade; w and v its white; e an eye, k a shut one, p the inside of an ear, n the
// nose.
var (
	// Settled, it's drawn on the terminal's cells (2×3), and no cell of its face needs a third
	// colour: smaller than that, a face is a smudge.
	vcatHead = newSprite(
		"c........c",
		"cc......cc",
		"ccccddcccc",
		"ccecwwcecc",
		"ccecnncecc",
		".cccwwccc.")
	vcatHeadSide = newSprite( // looking to its left (our right)
		"c........c",
		"cc......cc",
		"ccccddcccc",
		"cccewwccec",
		"cccennccec",
		".cccwwcccc")
	vcatHeadDown = newSprite(
		"c........c",
		"cc......cc",
		"ccccddcccc",
		"ccccwwcccc",
		"ccecwwcecc",
		".cecnncec.")
	vcatHeadShut = newSprite(
		"c........c",
		"cc......cc",
		"ccccddcccc",
		"ccccwwcccc",
		"cckknnkkcc",
		".cccwwccc.")
	vcatSit = newSprite( // from the front, without its head
		"..ccvvcc..",
		"..ccwwcc..",
		"..chwwcc..",
		".cchwwccc.",
		"ccccwwcccc",
		"cdwwccwwdc")
	vcatWash = newSprite( // one paw up at its face
		"..ccvvcww.",
		"..ccwwcww.",
		"..chwwcc..",
		".cchwwccc.",
		"ccccwwcccc",
		"cdwwcccccc")
	vcatLump = newSprite( // lying curled up, without its head
		"..................",
		"..hhhhhh..........",
		".hhhhhhh..........",
		"ccdccdcccccccccccc",
		"ccdccdcccccccccccc",
		"ddddddddwwccccccww")
	vcatLumpUp = newSprite( // breathing in
		"...hhhh...........",
		"..hhhhhh..........",
		".hhhhhhh..........",
		"ccdccdcccccccccccc",
		"ccdccdcccccccccccc",
		"ddddddddwwccccccww")
	vcatWalk = [...]flatSprite{
		newSprite(
			"w............c..c",
			"cc...........chhc",
			".c..........ccchec",
			".cc........cccccwn",
			"..chhhhhhhhhcccww.",
			"..ccdccdccdcccw...",
			"..ccccccccccccc...",
			"..cccvwwwwvccc....",
			".cc.dd.....dd.cc..",
			".w...d.....d...w.."),
		newSprite(
			"w............c..c",
			"cc...........chhc",
			".c..........ccchec",
			".cc........cccccwn",
			"..chhhhhhhhhcccww.",
			"..ccdccdccdcccw...",
			"..ccccccccccccc...",
			"..cccvwwwwvccc....",
			"...ccd.....ccd....",
			"...w.d.....w.d...."),
		newSprite(
			"w............c..c",
			"cc...........chhc",
			".c..........ccchec",
			".cc........cccccwn",
			"..chhhhhhhhhcccww.",
			"..ccdccdccdcccw...",
			"..ccccccccccccc...",
			"..cccvwwwwvccc....",
			"..dd.cc...dd.cc...",
			"..d...w...d...w..."),
		newSprite(
			"w............c..c",
			"cc...........chhc",
			".c..........ccchec",
			".cc........cccccwn",
			"..chhhhhhhhhcccww.",
			"..ccdccdccdcccw...",
			"..ccccccccccccc...",
			"..cccvwwwwvccc....",
			"...dcc.....dcc....",
			"...d.w.....d.w...."),
	}
	vcatPerch = newSprite( // sitting, from the side, looking up
		"......c..c.",
		"......chhc.",
		".....ccchec",
		".....cccccn",
		"....hcccww.",
		"...hcccww..",
		"..hcdccw...",
		"..cdcccw...",
		"c.cccccw...",
		"cccccwww...")
	vcatLow = newSprite( // about to spring, or just landed
		"..............c..c",
		"..............chhc",
		"c...chhhhh...ccchec",
		"cc.chhdccdhhhccccwn",
		".ccccdccdcccccccww.",
		"..cccccccccccccc...",
		"..wwccdd...wwccdd..")
	vcatLeap = newSprite( // going up
		"..........c..c.",
		"..........chhc.",
		".........ccchec",
		"........hccccwn",
		".......hcccww.w",
		"......hcdccwcww",
		".....hcdccwcc..",
		"....hcdcccw....",
		"...hcccccw.....",
		"..ccccccw......",
		".cc.cccd.......",
		"cc..cc.........",
		"c..ww..........")
	vcatFall = newSprite( // coming down, front paws first
		"w...............c..c",
		"cc..............chhc",
		".ccchhhhhhhh...ccchec",
		"..ccdccdccdhhhhccccwn",
		"..cccccccccccccccww..",
		".cccvwwwwwwvcccccc...",
		"ww............ccccw..",
		"................ww...")
	vcatClimb = newSprite( // going up the tree, from behind (the other way round at every other reach)
		"..c....c....",
		"..cc..cc....",
		"..cccccc.ww.",
		"..ccddcc.cc.",
		"...cccc.cc..",
		"ww.hhcccc...",
		".ccchccc....",
		"...hhddc....",
		"...hhccc....",
		"...hhddc....",
		"..hhcccccc..",
		"..hccddcccw.",
		".cccccccc...",
		"wcc..cc.....",
		"w....cc.....",
		"....cc......",
		"....cc......",
		"....cw......")
	vcatBow = newSprite( // a stretch: front down, back up
		"w...................",
		"cc..hhhh............",
		".cccccdchh....c..c..",
		"..ccdccdcchh..chhc..",
		"..cccccccdccccccchec",
		"..ccc.cccccdcccccccwn",
		"..cc....cccccccccww.",
		"..wwd.......cccccwww")
	// vcatTail is its tail as it sits, hanging down beside it, three ways.
	vcatTail = [...]flatSprite{
		newSprite("cc", ".cc", "..c", "..c", ".cw"),
		newSprite("cc", ".cc", "..cc", "...c", "...w"),
		newSprite("cc", ".cc", "..ccc", "....cw"),
	}
)
