package fair

import (
	"fmt"
	"os"
	"testing"

	"github.com/6586x57890143/skua/internal/pixel"
)

// Every prank's picture can be made and sent; SKUA_SHOW=dir writes them
// out, and each one's first frame as a still to look at.
func TestPrankScreens(t *testing.T) {
	pixel.Draft.Store(false)
	defer pixel.Draft.Store(true)
	for kind := range pranks {
		from, to := kind%Stalls, (kind+4)%Stalls
		b, err := PrankScreen(kind, from, to)
		if err != nil || len(b) == 0 || len(b) > 3<<20 {
			t.Fatalf("prank %d: %d bytes, %v", kind, len(b), err)
		}
		if testing.Verbose() {
			t.Log(kind, len(b))
		}
		if dir := os.Getenv("SKUA_SHOW"); dir != "" {
			if err := os.WriteFile(fmt.Sprintf("%s/prank%d.webp", dir, kind), b, 0o600); err != nil {
				t.Fatal(err)
			}
			for f, fr := range prankFrames(kind, from, to) {
				if f%6 != 0 {
					continue
				}
				png, err := fr.PNG(4)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(fmt.Sprintf("%s/prank%d-%d.png", dir, kind, f), png, 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}
