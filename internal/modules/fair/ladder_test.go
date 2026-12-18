package fair

import (
	"bytes"
	"image"
	"image/png"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"time"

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
	tabs := map[string]string{"empty": "starts dec 21", "mid": "night 4 of 10", "late": "new year's eve"}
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

// A clue's picture is a screen; SKUA_SHOW=dir writes one of each kind out,
// with pp's portraits for the birds.
func TestClueScreen(t *testing.T) {
	pixel.Draft.Store(false)
	defer pixel.Draft.Store(true)
	faces := func(bird string) image.Image {
		b, err := os.ReadFile("../pp/portraits/" + bird + ".png")
		if err != nil {
			return nil
		}
		img, _ := png.Decode(bytes.NewReader(b))
		return img
	}
	c := newCast(5, rand.New(rand.NewPCG(5, 6)))
	for name, k := range map[string]clue{
		"same":   {says: same, a: thing{what, 1}, b: thing{who, 2}},
		"before": {says: before, a: thing{where, 0}, b: thing{thief, 0}},
		"either": {says: either, a: thing{when, 3}, b: thing{who, 0}, c: thing{who, 4}},
	} {
		b, err := c.ClueScreen(k, 3, 11, 2, faces)
		if err != nil || len(b) == 0 {
			t.Fatal(name, err)
		}
		if dir := os.Getenv("SKUA_SHOW"); dir != "" {
			p, err := c.clueCanvas(k, 3, 11, 2, faces).PNG(screenScale)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(dir+"/clue_"+name+".png", p, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// The fair's card says what's on at every turn of the fair, and when the
// bells ring next, so it's drawn again when a ring comes and goes.
func TestNews(t *testing.T) {
	s := server{opens: opening}
	for _, c := range []struct {
		at   time.Time
		want string
		ring bool
	}{
		{opening.Add(-time.Hour), "**starts** <t:", false},
		{opening.Add(time.Hour), "**night 1 of 10** the longest night", true},
		{opening.Add(bellAt[0] + time.Minute), "happening now", true},
		{opening.Add(bellAt[1] + time.Hour), "**ends** <t:", false},
		{s.closesAt(1).Add(time.Minute), "**night 2 starts** <t:", false},
		{s.opensAt(truce).Add(time.Hour), "truce", true},
		{s.opensAt(finale).Add(time.Hour), "**new year's eve. the tenth stall", true},
		{s.ends().Add(time.Hour), "the fair is over", false},
	} {
		got, ring := s.news(c.at)
		if !strings.Contains(got, c.want) || ring.IsZero() == c.ring {
			t.Errorf("at %v: %q, ring %v", c.at, got, ring)
		}
	}
	if got, _ := s.news(opening.Add(-time.Hour)); !strings.Contains(got, "picked before it starts") {
		t.Error("before the deal:", got)
	}
	s.dealt = true
	if got, _ := s.news(opening.Add(-time.Hour)); !strings.Contains(got, "press my team") {
		t.Error("after the deal:", got)
	}
	for n := 1; n <= finale; n++ {
		if nightSays[n] == "" {
			t.Error("night", n, "says nothing")
		}
	}
}
