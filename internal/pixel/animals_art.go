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
		"........cccc....",
		".......cccccc...",
		"......cccccccc..",
		"......ccwwewwwkk",
		"......wwwwwwwwk.",
		"....mmmmwwwwww..",
		"..mmmmmmwwwwss..",
		"..mmMMMMssssss..",
		"..mmmmMMsssssss.",
		".tmmmmmmsssssss.",
		"tttt..ssssssss..",
		"tt.......l..l...",
	)
	sparFront = newSprite(
		"....cccc....",
		"...cccccc...",
		"..cccccccc..",
		"..wewwwwew..",
		"..wwwkkwww..",
		".swwwkkwwws.",
		"mssssssssssm",
		"mssssssssssm",
		"mssssssssssm",
		".ssssssssss.",
		"..ssssssss..",
		"....l..l....",
	)
	sparSleep = newSprite(
		"............",
		"............",
		"............",
		"....cccc....",
		"..cccccccc..",
		"..cccccccc..",
		"..wwwwwwww..",
		".wwwwkkwwww.",
		"mwddwkkwddwm",
		"msssssssssss",
		"mssssssssssm",
		".ssssssssss.",
	)
	sparPreen = newSprite(
		"................",
		"................",
		"................",
		"........cccc....",
		".......cccccc...",
		"......cccccccc..",
		"......wewwwwcc..",
		"....kkwwwwwwcs..",
		"..mmkkwwwwwwsss.",
		"..mmMMMMsssssss.",
		".tmmmmMMsssssss.",
		"tttt..mmssssss..",
	)
	sparUp = newSprite(
		"...mm...........",
		"...mmmm.........",
		"...mmmmmm.......",
		"....mmmmmmcccc..",
		"....MMmmcccccc..",
		"tt..MMMmccwwwwkk",
		"tttttmmmwwwwewk.",
		"..tttmmmwwwwww..",
		".....mmmwwwwww..",
		"......ssssssss..",
		".......ssssss...",
		"................",
	)
	sparDown = newSprite(
		"................",
		"................",
		"................",
		"..........cccc..",
		"........cccccc..",
		"tt..mmmmccwwwwkk",
		"tttttmmmwwwwewk.",
		"..ttmmmmwwwwww..",
		"....mmmmwwwwww..",
		"...mmmmmssssss..",
		"...MMmmmssss....",
		"...MMMm.........",
	)

	sparGlide = newSprite(
		"................",
		"................",
		"................",
		"..........cccc..",
		"........cccccc..",
		"tt...mmmccwwwwkk",
		"ttttmmMMwwwwewk.",
		"..ttmMMMwwwwww..",
		".....mmmwwwwww..",
		"......ssssssss..",
		".......ssssss...",
		"................",
	)

	// Ducks: g green head, w white ring, r breast, s side, S its shade, k tail, y bill, e eye;
	// the duck: m brown, M its scallops, h head, c cap.
	drakeSwim = newSprite(
		"............gggg....",
		"...........gggggg...",
		"...........ggggeg...",
		"...........gggggyyyy",
		"...........gggggyyy.",
		"............gggg....",
		"w...........wwww....",
		"ww....SSSSSSrrrrrr..",
		".kkSSSSSSSSSrrrrrr..",
		"..kkssssssssrrrrrr..",
		"..ssssssssssssrrrr..",
		"...sssssssssssrrr...",
	)
	hennSwim = newSprite(
		"....................",
		"............cccc....",
		"...........cccccc...",
		"...........hhhhehyy.",
		"...........hhhhhhyyy",
		"............hhhh....",
		"m...........hhhh....",
		"mm....MMMMMMmmmmmm..",
		".mmMMMMMMMMMmmmmmm..",
		"..mmMMMMMMmmmmmmmm..",
		"..mmmmmmmmmmmmmmmm..",
		"...mmmmmmmmmmmmmm...",
	)
	drakeDab = newSprite(
		"....................",
		"....................",
		"....................",
		"....................",
		"....................",
		"....................",
		"w...................",
		"ww....SSSSSSrrgggg..",
		".kkSSSSSSSSSrrggggg.",
		"..kkssssssssrrggeggg",
		"..ssssssssssssggggyy",
		"...sssssssssss..yyyy",
	)
	hennDab = newSprite(
		"....................",
		"....................",
		"....................",
		"....................",
		"....................",
		"....................",
		"m...................",
		"mm....MMMMMMmmcccc..",
		".mmMMMMMMMMMmmccccc.",
		"..mmMMMMMMmmmmhhehhh",
		"..mmmmmmmmmmmmhhhhyy",
		"...mmmmmmmmmmm..yyyy",
	)
	ducklingDab = newSprite(
		"..........",
		"..........",
		"..........",
		"c.yyyyyy..",
		"ccyyyyey..",
		".yyyyyyyoo",
	)
	duckTip = newSprite(
		"....................",
		"....................",
		"..tt................",
		"..ttt...............",
		"...ttkkk............",
		"...tkkkkSSS.........",
		"....kkkkSSSSSS......",
		"....ssssSSSSSSSS....",
		"....ssssSSSSSSSSSS..",
		"oo..ssssssssSSSSSS..",
		"ooo.ssssssssssssrrr.",
		".....sssssssssssrrr.",
	)
	duckTipKick = newSprite(
		"....................",
		"....................",
		"..tt................",
		"..ttt...............",
		"...ttkkk............",
		"...tkkkkSSS.........",
		"....kkkkSSSSSS......",
		"oo..ssssSSSSSSSS....",
		"ooo.ssssSSSSSSSSSS..",
		"....ssssssssSSSSSS..",
		"....ssssssssssssrrr.",
		".....sssssssssssrrr.",
	)
	duckling = newSprite(
		"....yyyy..",
		"....yyyy..",
		"....yyeyoo",
		"c.yyyyyy..",
		"ccyyyyyy..",
		".yyyyyy...",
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
			with('k', 0, 0x3d3737, 0x504847, 0x6b5f58).
			with('d', 0, 0x4a3026, 0x6b4636).
			with('e', 0, 0x100d11).
			with('l', 0, 0x8a5f45, 0xa8775a)
	drakeHide = hide{}.with('g', 0, 0x14302b, 0x1d4a3d, 0x2a6b53, 0x3d8f6b, 0x62b388).
			with('w', .5, 0x86888c, 0xb9b8b3, 0xe6e2d5).
			with('t', .5, 0x86888c, 0xb9b8b3, 0xe6e2d5).
			with('r', 0, 0x35201f, 0x4e2e28, 0x6d4133, 0x8c573f, 0xa66c4d).
			with('s', 0, 0x5d6068, 0x82848a, 0xa5a5a5, 0xc6c4bd, 0xdfdbd0).
			with('S', 0, 0x45413f, 0x605a55, 0x7f776f, 0x9d9388, 0xb5aa9c).
			with('k', 0, 0x15151a, 0x1e1d24, 0x2b2a32, 0x3d3b45).
			with('y', .4, 0x7a6429, 0xa58a33, 0xcfae45, 0xe8cc65).
			with('o', .4, 0x8a4f26, 0xb56c33, 0xd98a45).
			with('e', 0, 0x0c0e10)
	duckHide = hide{}.with('m', 0, 0x4f3a2c, 0x6f533d, 0x947151, 0xb8926a, 0xd0ab80).
			with('M', 0, 0x33261f, 0x4b372a, 0x664c38, 0x806148, 0x967255).
			with('h', .2, 0x5f4938, 0x866a50, 0xab8a66, 0xcba981, 0xdec09a).
			with('c', 0, 0x33261f, 0x4b372a, 0x664c38, 0x806148, 0x967255).
			with('y', .3, 0x7d5527, 0xa5722f, 0xcc9344, 0xe0ae5e).
			with('t', .4, 0x947151, 0xb8926a, 0xdec09a).
			with('k', 0, 0x4f3a2c, 0x6f533d, 0x947151, 0xb8926a).
			with('s', 0, 0x4f3a2c, 0x6f533d, 0x947151, 0xb8926a, 0xd0ab80).
			with('S', 0, 0x33261f, 0x4b372a, 0x664c38, 0x806148, 0x967255).
			with('r', 0, 0x4f3a2c, 0x6f533d, 0x947151, 0xb8926a, 0xd0ab80).
			with('o', .4, 0x8a4f26, 0xb56c33, 0xd98a45).
			with('e', 0, 0x100c0c)
	ducklingHide = hide{}.with('y', 0, 0x7d6229, 0xa98534, 0xcfa944, 0xe8c65c, 0xf7dd82).
			with('c', 0, 0x5a4428, 0x7a5d33, 0x947241, 0xb08c4e).
			with('o', .2, 0x8a4f26, 0xb56c33, 0xd98a45).
			with('e', 0, 0x100c0c)
)
