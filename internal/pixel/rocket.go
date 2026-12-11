package pixel

// /pixel rocket: placeholder until the scene is built (it borrows rain's drawing for now).

func drawRocketField(c *dotCanvas, an spaceAnchor, st ambientState) { drawRainField(c, an, st) }

func rocketReadout(st ambientState) string { return "rocket" }
