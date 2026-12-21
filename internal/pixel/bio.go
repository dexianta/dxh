package pixel

// Stateful simulation scenes (currently abyss). Each implements bioScene and lives in its
// own bio_<name>.go file.

type bioScene interface {
	advance(st ambientState, tick int)
	send(st ambientState, tick int)
	draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int)
	readout(st ambientState, tick int) string
}

type bioScenes struct {
	abyss abyssBio
}

func (b *bioScenes) of(s Scene) bioScene {
	if s == SceneAbyss {
		return &b.abyss
	}
	return nil
}

func isBio(s Scene) bool { return s == SceneAbyss }

func bioToast(s Scene) (string, bool) {
	if s == SceneAbyss {
		return abyssToast, true
	}
	return "", false
}

func bioAnimated(s Scene) bool {
	if s == SceneAbyss {
		return abyssAnimated
	}
	return false
}
