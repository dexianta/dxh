package pixel

// /pixel pond: placeholder until the scene is built (it borrows rain's drawing for now).

func drawPondField(c *dotCanvas, an spaceAnchor, st ambientState) { drawRainField(c, an, st) }

func pondReadout(st ambientState) string { return "pond" }
