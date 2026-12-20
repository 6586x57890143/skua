package fair

import (
	"fmt"
	"image"

	"github.com/6586x57890143/skua/internal/pixel"
)

// A clue as a picture: what it's about side by side, a bird as its
// portrait and anything else as its icon, the word that ties them between
// and the clue in full under them.

// Portraits is a bird's portrait by its name, pp's, wired in main; nil, or
// nil for a bird, draws its name alone.
type Portraits func(bird string) image.Image

// ties is what's drawn between a clue's things.
var ties = [...]string{same: "with", apart: "not with", before: "before", beside: "next to", either: "with"}

// ClueScreen is clue k, number n of a deck of deck, for night.
func (c cast) ClueScreen(k clue, n, deck, night int, faces Portraits) ([]byte, error) {
	if pixel.Draft.Load() {
		return pixel.Animate(nil, nil, screenScale) // the placeholder, before anything is drawn
	}
	return c.clueCanvas(k, n, deck, night, faces).Screen(screenScale)
}

func (c cast) clueCanvas(k clue, n, deck, night int, faces Portraits) *pixel.Canvas {
	cv := pixel.New(screenW, screenH)
	r := image.Rect(4, 4, screenW-4, screenH-4)
	cv.Window(r)
	cv.Tab(r, fmt.Sprintf("clue %d of %d", n, deck))
	tab := fmt.Sprintf("night %d", night)
	cv.Tab(image.Rect(screenW-16-pixel.Bold.Width(tab), 4, screenW-4, 40), tab)
	things := []thing{k.a, k.b}
	words := []string{ties[k.says]}
	if k.says == either {
		things, words = append(things, k.c), append(words, "or")
	}
	const tile, top = 72, 34
	gap := (r.Dx() - len(things)*tile) / len(things)
	for i, t := range things {
		x := r.Min.X + gap/2 + i*(tile+gap)
		c.drawThing(cv, t, image.Rect(x, top, x+tile, top+112), faces)
		if i < len(words) {
			w := words[i]
			mid := x + tile + gap/2
			cv.Print(pixel.Bold, mid-pixel.Bold.Width(w)/2, top+44, w, pixel.Gold)
		}
	}
	y := 158
	for _, line := range pixel.Wrap(c.tell(k), r.Dx()-24) {
		cv.Text(r.Min.X+12, y, line, pixel.Ink, 0)
		y += pixel.LineHeight
	}
	return cv
}

// drawThing is t in box: its art, and under it its name.
func (c cast) drawThing(cv *pixel.Canvas, t thing, box image.Rectangle, faces Portraits) {
	name, art := "the thief", ""
	if t.kind != thief {
		name, art = c[t.kind][t.n].name, c[t.kind][t.n].art
	}
	label := func(y int, s string, ink uint8) {
		cv.Fit(box.Min.X+(box.Dx()-min(pixel.Regular.Width(s), box.Dx()+16))/2, y, s, ink, box.Dx()+16)
	}
	switch {
	case t.kind == who && faces != nil && faces(art) != nil:
		img := faces(art)
		cv.Portrait(img, image.Pt(box.Min.X+(box.Dx()-img.Bounds().Dx()*2)/2, box.Min.Y), 2)
		label(box.Min.Y+104, name, pixel.Ink)
	case t.kind == thief:
		cv.BigGrid(unknown, image.Pt(box.Min.X+(box.Dx()-64)/2, box.Min.Y+4), 4)
		label(box.Min.Y+76, name, pixel.Red)
	case t.kind == when:
		cv.BigIcon(art, image.Pt(box.Min.X+(box.Dx()-48)/2, box.Min.Y+12), 3)
		label(box.Min.Y+70, "at "+name, pixel.Ink)
	case t.kind == who:
		label(box.Min.Y+44, name, pixel.Ink)
	default:
		cv.BigIcon(art, image.Pt(box.Min.X+(box.Dx()-64)/2, box.Min.Y+4), 4)
		label(box.Min.Y+76, name, pixel.Ink)
	}
}

// unknown is the thief, whom nobody has named.
var unknown = []string{
	"................",
	".....kkkkkk.....",
	"....kMMNNNMk....",
	"...kMNkkkkNMk...",
	"...kMk....kMk...",
	"....k.....kMk...",
	"..........kMk...",
	".........kMk....",
	"........kMk.....",
	".......kMk......",
	".......kMk......",
	"........k.......",
	".......kkk......",
	".......kMk......",
	".......kkk......",
	"................",
}
