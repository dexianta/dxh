package pixel

// The birds are drawn on the terminal's own cells (2×3), facing right, so each cell needs only two
// colours: c comb, h head and neck, e eye, k beak, r wattle, b body, w wing, v its edge, t tail,
// g the rooster's tail, l legs.
var (
	legsStand = []string{
		".......l...l........",
		".......l...l........",
		"......lll.lll.......",
	}
	legsStride = []string{
		"......l.....l.......",
		".....l......l.......",
		"....ll......lll.....",
	}
	legsRun = []string{
		".....l.......l......",
		"...ll.........l.....",
		"...l..........ll....",
	}
	legsPass = []string{
		"........ll..........",
		".......l..l.........",
		".......l..lll.......",
	}
	legsKick = []string{
		"......l....l........",
		"....ll.....l........",
		"...l......lll.......",
	}
	henUp = []string{
		"....................",
		"..........c.c.......",
		"..........cccc......",
		".tt.......hhhh......",
		"ttt.......hhhekk....",
		"tttt......hhhhk.....",
		"tttt.....hhhhhr.....",
		".Tttbbb.hhhhhhr.....",
		"..TTbbbbhhhhhh......",
		"..bbwwwwwwHHHHb.....",
		"..bbwwwwwwbbbbb.....",
		"...bvvvvwwbbbb......",
	}
	henOn = []string{
		"....................",
		"............c.c.....",
		"............cccc....",
		".tt.........hhhh....",
		"ttt.........hhhekk..",
		"tttt........hhhhk...",
		"tttt......hhhhhhr...",
		".Tttbbb.hhhhhhhhr...",
		"..TTbbbbhhhhhhh.....",
		"..bbwwwwwwHHHHb.....",
		"..bbwwwwwwbbbbb.....",
		"...bvvvvwwbbbb......",
	}
	henLook = []string{
		"....................",
		"..........c.c.......",
		"..........cccc......",
		"..........hhhh......",
		"..........hhhekk....",
		"..........hhhhk.....",
		".tt.......hhhhr.....",
		"ttt.......hhh.r.....",
		"tttt......hhh.......",
		"tttt.....hhhh.......",
		".Tttbbb.hhhhh.......",
		"..TTbbbbhhhhhh......",
		"..bbwwwwwwHHHHb.....",
		"..bbwwwwwwbbbbb.....",
		"...bvvvvwwbbbb......",
	}
	henLow = []string{
		"....................",
		"....................",
		".tt.................",
		"ttt.................",
		"tttt................",
		"tttt.bbb............",
		".Tttbbbbbb..........",
		"..TTbbbbbbbb..c.c...",
		"..bbbbbbbbbb..cccc..",
		"..bbwwwwwwhhhhhhhh..",
		"..bbwwwwwwhhhhhhhekk",
		"...bvvvvwwbbhhhhhhk.",
	}
	roosterUp = []string{
		"..............c.c.......",
		"..............cccc......",
		"...gggg.......cccc......",
		"..gggggg......hhhh......",
		".gggggggg.....hhhekk....",
		"gggggGGgg.....hhhhk.....",
		"ggg.GGggg...hhhhhhr.....",
		"gg...Gggg..hhhhhhhr.....",
		"gg....gggg.hhhhhhh......",
		"gg....ggbbhhhhhhhh......",
		"g.....ggbbbhhhhhhb......",
		"g.....bbbbbbHHHHbb......",
		"......bbwwwwwwbbbb......",
		".......bwwwwwwbbbb......",
		".......bvvvvwwbbb.......",
	}
	roosterOn = []string{
		"................c.c.....",
		"................cccc....",
		"...gggg.........cccc....",
		"..gggggg........hhhh....",
		".gggggggg.......hhhekk..",
		"gggggGGgg.......hhhhk...",
		"ggg.GGggg.....hhhhhhr...",
		"gg...Gggg...hhhhhhhhr...",
		"gg....gggg.hhhhhhhh.....",
		"gg....ggbbhhhhhhhh......",
		"g.....ggbbbhhhhhhb......",
		"g.....bbbbbbHHHHbb......",
		"......bbwwwwwwbbbb......",
		".......bwwwwwwbbbb......",
		".......bvvvvwwbbb.......",
	}
	roosterFlap = []string{
		"......ww......c.c.......",
		"......wwww....cccc......",
		"...gggwwwww...cccc......",
		"..ggggwwwwww..hhhh......",
		".gggggwwwwww..hhhekk....",
		"ggggggwvwwww..hhhhk.....",
		"ggg.GGwvwwww..hhhhr.....",
		"gg...Gwwvwwwhhhhhhr.....",
		"gg....wwvwwwhhhhhh......",
		"gg....wwwwwwhhhhhh......",
		"g.....bbwwwwhhhhhb......",
		"g.....bbbbbbHHHHbb......",
		"......bbbbbbbbbbbb......",
		".......bbbbbbbbbbb......",
		".......bbbbbbbbbb.......",
	}
	roosterCrow = []string{
		"................cchhkk..",
		"................cchh....",
		"................cchhk...",
		"................hhhhr...",
		"................hhhhr...",
		"..............hhhhhhr...",
		"..............hhhhhh....",
		"..............hhhhh.....",
		"...gg.......hhhhhhh.....",
		"..gggggg....hhhhhhh.....",
		".gggggggg...hhhhhhh.....",
		"gggggGGgg..hhhhhhhh.....",
		"ggg.GGggbbhhhhhhhh......",
		"gg...Gggbbbhhhhhhb......",
		"gg....ggbbbbHHHHbb......",
		"g.....bbwwwwwwbbbb......",
		"....wwwwwwwwwwbbbb......",
		"....vvvvvvwwbbbbb.......",
	}
	roosterLow = []string{
		"........................",
		"........................",
		"...gggg.................",
		"..gggggg................",
		".gggggggg...............",
		"gggggGGgg...............",
		"ggg.GGggg...............",
		"gg...Gggggbbbb....c.c...",
		"gg....ggggbbbbbb..cccc..",
		"gg....ggbbbbhhhhhhhhhh..",
		"g.....ggbbbbhhhhhhhhhekk",
		"g.....bbbbbbHHHHhhhhhhk.",
		"......bbwwwwwwbbbb..r...",
		".......bwwwwwwbbbb..r...",
		".......bvvvvwwbbb.......",
	}
	henPeck = newSprite(
		"....................",
		".tt.................",
		"ttt.................",
		"tttt................",
		"tttt.bb.............",
		".Tttbbbbb...........",
		"..TTbbbbbb..........",
		"..bbbbbbbbhh........",
		"..bbbbbbbbhhh.......",
		"..bbwwwwwwhhhhcc....",
		"..bbwwwwwwhhhhcc....",
		"...bvvvvwwbhhh......",
		".......l...lhhhh....",
		".......l...lhhhh....",
		"......lll.ll..kk....",
	)
	roosterPeck = newSprite(
		"........................",
		"........................",
		"...gggg.................",
		"..gggggg................",
		".gggggggg...............",
		"gggggGGgg...............",
		"ggg.GGggg...............",
		"gg...Gggggbb............",
		"gg....ggggbbbb..........",
		"gg....ggbbbbbbhh........",
		"g.....ggbbbbbbhhhh......",
		"g.....bbbbbbbbhhhh......",
		"......bbwwwwwwhhhhcc....",
		".......bwwwwwwhhhhcc....",
		".......bvvvvwwbbhhhh....",
		"..........l...l.hhhh....",
		"..........l...l.hhhh....",
		".........lll.ll..hkk....",
	)
)

// standOn puts a body on its legs.
func standOn(body, legs []string, right int) *flatSprite {
	rows := append([]string{}, body...)
	for _, l := range legs {
		rows = append(rows, "....."[:right]+l+"....."[:max(0, len(body[0])-right-len(l))])
	}
	s := newSprite(rows...)
	return &s
}

type birdPoses struct{ up, stride, run, pass, look, low, peck, kick, crow, flap *flatSprite }

var henPoses = birdPoses{
	up: standOn(henUp, legsStand, 0), stride: standOn(henOn, legsStride, 0), run: standOn(henOn, legsRun, 0), pass: standOn(henOn, legsPass, 0),
	look: standOn(henLook, legsStand, 0), low: standOn(henLow, legsStand, 0), peck: &henPeck, kick: standOn(henLow, legsKick, 0),
}

var roosterPoses = birdPoses{
	up: standOn(roosterUp, legsStand, 3), stride: standOn(roosterOn, legsStride, 3), run: standOn(roosterOn, legsRun, 3), pass: standOn(roosterOn, legsPass, 3),
	look: standOn(roosterUp, legsStand, 3), low: standOn(roosterLow, legsStand, 3), peck: &roosterPeck, kick: standOn(roosterLow, legsKick, 3),
	crow: standOn(roosterCrow, legsStand, 3), flap: standOn(roosterFlap, legsStand, 3),
}
