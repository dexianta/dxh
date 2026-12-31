package pixel

// Sheep: o wool, O its curls, u its underside, f face, a ear, e eye, n nose, l legs.
var (
	sheepStand = newSprite(
		"....oooooooo........",
		"..oooooOoooooa......",
		".oOooooooooOoaffff..",
		".ooooooOooooooffeff.",
		"oooOoooooooooofffffn",
		"oooooooooOoooo.ffff.",
		"ooooooooooooo.......",
		".uuuuuuuuuuuu.......",
		"..uuuuuuuuuu........",
		"..ll.l....l.ll......",
		"..l..l....l..l......",
		"..l..l....l..l......",
	)
	sheepStep = newSprite(
		"....oooooooo........",
		"..oooooOoooooa......",
		".oOooooooooOoaffff..",
		".ooooooOooooooffeff.",
		"oooOoooooooooofffffn",
		"oooooooooOoooo.ffff.",
		"ooooooooooooo.......",
		".uuuuuuuuuuuu.......",
		"..uuuuuuuuuu........",
		"...ll......ll.......",
		"..l..l....l..l......",
		".l...l....l...l.....",
	)
	sheepRun = newSprite(
		"....oooooooo........",
		"..oooooOoooooa......",
		".oOooooooooOoaffff..",
		".ooooooOooooooffeff.",
		"oooOoooooooooofffffn",
		"oooooooooOoooo.ffff.",
		"ooooooooooooo.......",
		".uuuuuuuuuuuu.......",
		"..uuuuuuuuuu........",
		".ll..l....l..ll.....",
		"l.....l..l.....l....",
		"....................",
	)
	sheepGraze = newSprite(
		"....oooooooo........",
		"..oooooOooooo.......",
		".oOooooooooOoo......",
		".ooooooOooooooo.....",
		"oooOooooooooooaa....",
		"oooooooooOooooaff...",
		"ooooooooooooooffff..",
		".uuuuuuuuuuuuu.feff.",
		"..uuuuuuuuuu...ffff.",
		"..ll.l....l.ll..ffn.",
		"..l..l....l..l......",
		"..l..l....l..l......",
	)
	sheepNibble = newSprite(
		"....oooooooo........",
		"..oooooOooooo.......",
		".oOooooooooOoo......",
		".ooooooOooooooo.....",
		"oooOooooooooooaa....",
		"oooooooooOooooaff...",
		"ooooooooooooooffff..",
		".uuuuuuuuuuuuu.feff.",
		"..uuuuuuuuuu...ffff.",
		"...ll......ll...ffn.",
		"..l..l....l..l......",
		".l...l....l...l.....",
	)
	// The dog: b black, w white, e eye, n nose, t tail tip, l legs, d far legs.
	dogLie = newSprite(
		"....................",
		"..............b.b...",
		"..............bwb...",
		"..............bwwb..",
		"....bbbbb....wewwnn.",
		"..bbbbbbbbbwwwwww...",
		".bbbbbbbbbbwwww.....",
		"tbbbbbbbbbbwww......",
		"ttbbbbllbbbwwwwwll..",
	)
	dogStand = newSprite(
		"..............b.b...",
		"..............bwb...",
		"..............bewwnn",
		"t...bbbbbbbbbwwwww..",
		"tb.bbbbbbbbbwwww....",
		".bbbbbbbbbbbwww.....",
		"...bbbbbbbbbww......",
		"...bl.dl...l.d......",
		"...l..d....l.d......",
		"...ll.dd...ll.dd....",
	)
	dogTrotA = newSprite(
		"..............b.b...",
		"..............bwb...",
		"t.............bewwnn",
		"tb..bbbbbbbbbwwwww..",
		".bbbbbbbbbbbwwww....",
		".bbbbbbbbbbbwww.....",
		"...bbbbbbbbbww......",
		"...ld......dl.......",
		"..l..d....d..l......",
		".ll...d..dd...ll....",
	)
	dogRunA = newSprite(
		"....................",
		"...............b.b..",
		"tt.............bwb..",
		".bb..bbbbbbbbwwewwn.",
		"..bbbbbbbbbbbwwww...",
		"...bbbbbbbbbwwww....",
		"..lbb.....bbww......",
		".ll..........lll....",
		"l...............ll..",
	)
	dogRunB = newSprite(
		"....................",
		"...............b.b..",
		"...............bwb..",
		"t...bbbbbbbbbwwewwn.",
		"tbbbbbbbbbbbbwwww...",
		"...bbbbbbbbbwwww....",
		"....bbb..bbbww......",
		".....lll.lll........",
		".......l.l..........",
	)
	dogCreep = newSprite(
		"....................",
		"....................",
		"....................",
		"..............b.b...",
		"...bbbbbb.....bwbb..",
		"..bbbbbbbbbbbwwewwn.",
		".bbbbbbbbbbbbwwww...",
		"tbbl.bb.lbbwwww.....",
		"t.ll....ll..ll.ll...",
	)

	// Sparrows: c cap, w cheek, k beak, b bib, e eye, m back, M its stripes, s breast, t tail, l feet.
	sparSide = newSprite(
		"...cccc.....",
		"..cccccc....",
		"..cccccc....",
		".mwwwewkk...",
		"mmwwwwbk....",
		"mMmmmsss....",
		"MmMmmsss....",
		"mMmMmsss....",
		".mmMmss.....",
		"..mmsss.....",
		".tt..l......",
		"tt..........",
	)
	sparFront = newSprite(
		"....cccc....",
		"...cccccc...",
		"..cccccccc..",
		"..wewkkwew..",
		"..wwwkkwww..",
		".swwwbbwwws.",
		"msssssssssm.",
		"mssssssssssm",
		"mssssssssssm",
		".ssssssssss.",
		"..ssssssss..",
		"....l..l....",
	)
	sparSleep = newSprite(
		"............",
		"....cccc....",
		"...cccccc...",
		"..cccccccc..",
		"..wcwkkwcw..",
		".swwwkkwwws.",
		"msswwbbwwssm",
		"mssssssssssm",
		"mssssssssssm",
		".ssssssssss.",
		"..ssssssss..",
		"............",
	)
	sparPreen = newSprite(
		"............",
		"............",
		"....cccc....",
		"...cccccc...",
		"..kkwwecc...",
		".mmkwwwcss..",
		"mMmmwwssss..",
		"MmMmmsssss..",
		".mmMmssss...",
		"..mmssss....",
		".tt..l......",
		"tt..........",
	)
	sparUp = newSprite(
		"....M.......",
		"...MM.......",
		"..MMm..cc...",
		"..mMm.cccc..",
		"..mmmmmcwek.",
		"tttmmmmswb..",
		".tt.sssss...",
		"............",
		"............",
	)
	sparDown = newSprite(
		"............",
		"............",
		".......cc...",
		"......cccc..",
		"tttmmmmcwek.",
		".tttmmmswb..",
		"...mMmsss...",
		"...MMm......",
		"...MM.......",
	)

	sparGlide = newSprite(
		"............",
		"............",
		"............",
		".......cc...",
		"ttmmMMccwek.",
		"..mmmmmswb..",
		"....ssss....",
		"............",
		"............",
	)

	// Ducks: g green head, w white ring, r breast, s side, S its shade, k tail, y bill, e eye;
	// the duck: m brown, M its scallops, h head, c cap.
	drakeSwim = newSprite(
		".............ggg....",
		"............ggggg...",
		"............gggeg...",
		"............ggggyyy.",
		"............gggggyy.",
		"............wwww....",
		".k.........rrrrr....",
		"kk..SSSSSSrrrrrrr...",
		".kSSSSSSSSSrrrrrr...",
		"..sSSSSSSSssrrrr....",
		"..kssssssssssrr.....",
		"...sssssssssss......",
	)
	hennSwim = newSprite(
		"....................",
		".............ccc....",
		"............ccccc...",
		"............hehhc...",
		"............hhhhyyy.",
		"............hhhhhyy.",
		".m..........hhh.....",
		"mm..mMmMmMmmmmm.....",
		".mmMmMmMmMmmmmmm....",
		"..mmMmMmMmMmmmm.....",
		"..mMmMmMmMmmmmm.....",
		"...mmmmmmmmmmm......",
	)
	drakeDab = newSprite(
		"....................",
		"....................",
		"....................",
		"....................",
		"....................",
		"....................",
		".k..........ggg.....",
		"kk..SSSSSSrrgggg....",
		".kSSSSSSSSSrgggeg...",
		"..sSSSSSSSssrggggyy.",
		"..kssssssssssrr..yyy",
		"...sssssssssss......",
	)
	hennDab = newSprite(
		"....................",
		"....................",
		"....................",
		"....................",
		"....................",
		"....................",
		".m..........ccc.....",
		"mm..mMmMmMmmcccc....",
		".mmMmMmMmMmmhheh....",
		"..mmMmMmMmMmhhhhyy..",
		"..mMmMmMmMmmmm..yyy.",
		"...mmmmmmmmmmm......",
	)
	ducklingDab = newSprite(
		"..........",
		"..........",
		"....ccy...",
		"y.yyyyyey.",
		"yyyyyyyyoo",
		".yyyyy....",
	)
	duckTip = newSprite(
		"....................",
		"....................",
		"....................",
		".......kk...........",
		".......kkk..........",
		"......ssskk.........",
		"......ssssk.........",
		".....sssssss........",
		".....ssssssss.......",
		"....SssssssssS......",
		"....SSSssssSSSS.....",
		"....SSSSSSSSSSS.....",
	)
	duckTipKick = newSprite(
		"....................",
		"....................",
		"....................",
		".......kk...........",
		".......kkk..........",
		"......ssskk.yy......",
		"......ssssk..yy.....",
		".....sssssss.y......",
		".....ssssssss.......",
		"....SssssssssS......",
		"....SSSssssSSSS.....",
		"....SSSSSSSSSSS.....",
	)
	duckling = newSprite(
		"....cc....",
		"...cyyy...",
		"...yyeyoo.",
		"y.yyyyy...",
		"yyyyyyy...",
		".yyyyy....",
	)
)

var (
	sheepHide = hide{}.with('o', 0, 0x4b4b55, 0x77757b, 0xa29e9a, 0xc9c2b4, 0xded6c3).
			with('O', .9, 0x4b4b55, 0x77757b, 0xa29e9a, 0xc9c2b4, 0xe4dcc8, 0xf2ebd8).
			with('u', -.7, 0x3d3d48, 0x5d5c65, 0x86837f, 0xaaa499, 0xc9c2b4).
			with('f', .2, 0x453d3f, 0x62575a, 0x85776f, 0xa89586, 0xc4b09d).
			with('a', -.4, 0x453d3f, 0x62575a, 0x85776f, 0xa89586, 0xc4b09d).
			with('n', 0, 0x2f2729, 0x453a3a, 0x5a4a47).
			with('e', 0, 0x151216).
			with('l', .4, 0x3d3638, 0x524849, 0x6b5f5b, 0x85776f, 0x85776f)
	blackSheep = hide{}.with('o', 0, 0x2b272c, 0x3d3639, 0x544a48, 0x6a5c55, 0x7c6d61).
			with('O', .9, 0x2b272c, 0x3d3639, 0x544a48, 0x6e6058, 0x887768, 0x9c8a78).
			with('u', -.7, 0x241f24, 0x302a2e, 0x443b3c, 0x594e4b, 0x6e6058).
			with('f', 0, 0x1f1b1d, 0x2a2527, 0x3a3233, 0x4d4242, 0x5f5350).
			with('a', .6, 0x262124, 0x352e30, 0x463d3d, 0x5a4f4c, 0x6e625c).
			with('n', 0, 0x1a1719, 0x241f21).
			with('e', 0, 0xd8cdb0).
			with('l', .4, 0x2a2527, 0x383132, 0x4a4040, 0x5a4f4c, 0x5a4f4c)
	dogHide = hide{}.with('b', 0, 0x23222a, 0x32313c, 0x45434f, 0x5b5864, 0x73707a).
		with('w', .5, 0x55535c, 0x86838a, 0xb4b0ae, 0xdad5cb, 0xf3eee0).
		with('t', .5, 0x55535c, 0x86838a, 0xb4b0ae, 0xdad5cb, 0xf3eee0).
		with('e', 0, 0x15131a).
		with('n', 0, 0x1a181c).
		with('l', .3, 0x45434f, 0x6f6c74, 0x9a969a, 0xc4bfb8, 0xdad5cb).
		with('d', 0, 0x23222a, 0x32313c, 0x45434f, 0x5b5864, 0x5b5864)
	sparrowHide = hide{}.with('c', 0, 0x3d231d, 0x5c3225, 0x7f4630, 0xa35d3b, 0xc0754a).
			with('w', .4, 0x6e655f, 0x958a7e, 0xbfb29f, 0xe0d4bd, 0xf4ead4).
			with('s', 0, 0x4e4741, 0x776b5e, 0xa1917c, 0xc6b498, 0xe0cfb2).
			with('m', 0, 0x33251f, 0x4e372a, 0x6f4e37, 0x916a49, 0xaf855d).
			with('M', 0, 0x1f1819, 0x2d211f, 0x412e27, 0x5a4032, 0x5a4032).
			with('t', 0, 0x2a201d, 0x3f2e26, 0x5a4232, 0x745740, 0x8a6a4e).
			with('b', 0, 0x17141a, 0x1d191d, 0x272124).
			with('k', 0, 0x2a2628, 0x3d3737, 0x504847).
			with('e', 0, 0x100d11).
			with('l', 0, 0x6b4a38, 0x8d6247)
	drakeHide = hide{}.with('g', 0, 0x14302b, 0x1d4a3d, 0x2a6b53, 0x3d8f6b, 0x62b388).
			with('w', .5, 0x86888c, 0xb9b8b3, 0xe6e2d5).
			with('r', 0, 0x35201f, 0x4e2e28, 0x6d4133, 0x8c573f, 0xa66c4d).
			with('s', 0, 0x4d5058, 0x757780, 0x9d9d9f, 0xc0beb8, 0xdbd7cc).
			with('S', 0, 0x3d3b42, 0x5a565a, 0x7a7472, 0x99918a, 0xb3aaa0).
			with('k', 0, 0x1e1d24, 0x2b2a32, 0x3d3b45, 0x54515b).
			with('y', .4, 0x7a6429, 0xa58a33, 0xcfae45, 0xe8cc65).
			with('e', 0, 0x0c0e10)
	duckHide = hide{}.with('m', 0, 0x33261f, 0x4f3a2c, 0x70533c, 0x937050, 0xb48d68).
			with('M', 0, 0x211917, 0x33261f, 0x4b372a, 0x664c38, 0x7d6047).
			with('h', 0, 0x47372b, 0x6b533e, 0x937556, 0xb89871, 0xd3b48c).
			with('c', 0, 0x241a18, 0x38291f, 0x523c2c, 0x6b4f3a, 0x856449).
			with('y', .2, 0x6b4a24, 0x96682f, 0xbf8a42, 0xd9a759).
			with('s', 0, 0x47372b, 0x6b533e, 0x937556, 0xb89871, 0xd3b48c).
			with('S', 0, 0x33261f, 0x4f3a2c, 0x70533c, 0x937050, 0xb48d68).
			with('k', 0, 0x33261f, 0x4f3a2c, 0x937050, 0xb48d68).
			with('e', 0, 0x100c0c)
	ducklingHide = hide{}.with('y', 0, 0x6d5526, 0x9b7a30, 0xc9a340, 0xe8c65c, 0xf7dd82).
			with('c', 0, 0x3d2f1f, 0x5a4428, 0x7a5d33, 0x947241).
			with('o', 0, 0x8a4f26, 0xb56c33, 0xd98a45).
			with('e', 0, 0x100c0c)
)
