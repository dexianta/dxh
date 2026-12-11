package pixel

// /pixel embers: placeholder until the scene is built (it borrows rain's drawing for now).

func drawEmbersField(c *dotCanvas, an spaceAnchor, st ambientState) { drawRainField(c, an, st) }

func embersReadout(st ambientState) string { return "embers" }
