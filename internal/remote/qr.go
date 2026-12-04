package remote

import (
	"strings"

	"rsc.io/qr"
)

// RenderHalfBlockQR encodes content into a compact terminal QR code using Unicode half-blocks
// (▀, ▄, █, space) so each terminal row represents 2 QR modules vertically.
// Light background / dark foreground is inverted via quiet-zone white modules so phone cameras
// scan reliably on both dark and light terminal backgrounds.
func RenderHalfBlockQR(content string) ([]string, error) {
	code, err := qr.Encode(content, qr.L)
	if err != nil {
		return nil, err
	}
	size := code.Size
	const quiet = 2
	total := size + quiet*2

	// On dark terminals, foreground is light and background is dark.
	// Using █ for light (white) modules and space for dark (black) modules produces
	// a crisp high-contrast white-border QR code that iOS & Android cameras scan instantly.
	isWhite := func(x, y int) bool {
		mx := x - quiet
		my := y - quiet
		if mx < 0 || my < 0 || mx >= size || my >= size {
			return true
		}
		return !code.Black(mx, my)
	}

	rows := make([]string, 0, (total+1)/2)
	for y := 0; y < total; y += 2 {
		var b strings.Builder
		b.Grow(total * 3)
		for x := 0; x < total; x++ {
			top := isWhite(x, y)
			bot := true
			if y+1 < total {
				bot = isWhite(x, y+1)
			}
			switch {
			case top && bot:
				b.WriteRune('█')
			case top && !bot:
				b.WriteRune('▀')
			case !top && bot:
				b.WriteRune('▄')
			default:
				b.WriteRune(' ')
			}
		}
		rows = append(rows, b.String())
	}
	return rows, nil
}
