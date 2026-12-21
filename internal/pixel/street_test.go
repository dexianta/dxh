package pixel

import (
	"testing"
	"time"
)

// Every material the two scenes registered has a colour, and none are left over.
func TestStreetMaterialsAllUsed(t *testing.T) {
	if streetNext != matCount {
		t.Fatalf("streetMats is %d but the scenes use %d", streetMats, streetNext-matStreetBase)
	}
	for m := matStreetBase; m < matCount; m++ {
		if hex, ok := MatHex(m); !ok || len(hex) != 7 {
			t.Fatalf("material %d has colour %q", m, hex)
		}
	}
}

// The weather holds all day long, wherever you are, and moves on by one at local midnight:
// through leap days, new years and the clocks changing.
func TestStreetWeatherChangesOnlyAtLocalMidnight(t *testing.T) {
	for _, zone := range []string{"Europe/Madrid", "Asia/Tokyo", "America/Los_Angeles", "UTC"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Skip("no time zone data")
		}
		on := func(now time.Time) streetWeather { return ambientState{day: DayNumber(now)}.weather() }
		var prev streetWeather
		for d := range 1100 {
			day := on(time.Date(2026, 12, 21+d, 0, 0, 0, 0, loc))
			for q := range 96 {
				if got := on(time.Date(2026, 12, 21+d, q/4, q%4*15, 59, 0, loc)); got != day {
					t.Fatalf("%s: day %d turned from %v to %v at %d:%02d", zone, d, day, got, q/4, q%4*15)
				}
			}
			if d > 0 && day != (prev+1)%3 {
				t.Fatalf("%s: day %d is %v after %v", zone, d, day, prev)
			}
			prev = day
		}
	}
}
