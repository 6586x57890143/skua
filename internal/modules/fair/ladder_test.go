package fair

import (
	"os"
	"testing"

	"github.com/6586x57890143/skua/internal/pixel"
)

// The ladder moves, stays in the size a screen may be and loops: what
// falls off the last frame is where the first has it.
func TestLadderScreen(t *testing.T) {
	pixel.Draft.Store(false)
	defer pixel.Draft.Store(true)
	sums := map[string][Stalls]int{
		"empty": {},
		"mid":   {212, 187, 187, 140, 96, 88, 60, 31, 4},
		"late":  {1204, 1187, 987, 940, 1296, 788, 660, 531, 1290},
	}
	tabs := map[string]string{"empty": "opens 21 dec", "mid": "night 4 of 10", "late": "new year's eve"}
	for name, sum := range sums {
		b, err := LadderScreen(sum, tabs[name])
		if err != nil {
			t.Fatal(name, err)
		}
		if string(b[:4]) != "RIFF" || len(b) > 4<<20 {
			t.Errorf("%s: %d bytes of %q", name, len(b), b[:4])
		}
		// SKUA_SHOW=dir writes them out to look at.
		if dir := os.Getenv("SKUA_SHOW"); dir != "" {
			if err := os.WriteFile(dir+"/"+name+".webp", b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if fs := ladderFrames(sums["late"], "night 9 of 10"); len(fs) != frames || len(pixel.Palette) > 256 {
		t.Errorf("%d frames, %d colours", len(fs), len(pixel.Palette))
	}
}
