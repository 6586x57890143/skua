package fair

import (
	"image"
	"math"
	"slices"
	"sync"

	"github.com/6586x57890143/skua/internal/pixel"
)

// noteGrid is a quaver, sung up over the square in a carol's picture.
var noteGrid = []string{
	"...kk.",
	"...kCk",
	"...kCk",
	"...kk.",
	"...k..",
	".kkk..",
	"kCCk..",
	"kCBk..",
	".kk...",
}

// CarolScreen is a carol: the square at night, notes rising from the
// stalls, and the question under it. The notes climb and come round.
func CarolScreen(q, tab string) ([]byte, error) {
	if pixel.Draft.Load() {
		return pixel.Animate(nil, nil, screenScale) // the placeholder, before anything is drawn
	}
	base := pixel.New(screenW, screenH)
	base.Picture(square(), image.Point{}, 1)
	for i := range Stalls {
		drawStall(base, at(i), stalls[i], bulbs/2)
	}
	drawShutter(base, shutter)
	base.Window(image.Rect(0, sceneH, screenW, screenH))
	y := sceneH + 12
	for _, l := range pixel.Bold.Wrap(q, screenW-24) {
		base.Print(pixel.Bold, 12, y, l, pixel.Ink)
		y += pixel.LineHeight + 2
	}
	fs := make([]*pixel.Canvas, frames)
	for f := range fs {
		c := base.Copy()
		for i := range 7 {
			// Each climbs from a stall's awning and fades out over the
			// roofs, a loop's height a loop, so the last frame meets the
			// first.
			rise := float64((f+i*5)%frames) / frames
			x := 20 + i*52 + int(math.Round(4*math.Sin(2*math.Pi*rise+float64(i))))
			yy := ground - 56 - int(rise*70)
			if yy > snowTop+4 {
				c.BigGrid(noteGrid, image.Pt(x, yy), 2)
			}
		}
		// No snow falling: only the notes move, so each frame is a small
		// change on the last and the picture stays light to send.
		c.Tab(image.Rect(4, 2, 108, 40), "a carol")
		c.Tab(image.Rect(screenW-12-len(tab)*8, 2, screenW-4, 40), tab)
		fs[f] = c
	}
	return pixel.Animate(fs, slices.Repeat([]int{beat}, len(fs)), screenScale)
}

// LineupScreen is what a parcel might hold: every item, with its name.
func LineupScreen() ([]byte, error) {
	if pixel.Draft.Load() {
		return pixel.Animate(nil, nil, screenScale) // the placeholder, before anything is drawn
	}
	c := pixel.New(screenW, screenH)
	c.Window(c.Rect)
	c.Tab(image.Rect(4, 2, 116, 40), "the parcel")
	art := presentArt()
	for i, it := range items {
		col, row := i%6, i/6
		x, y := 12+col*62, 44+row*86
		if row == 1 { // five under six, centred
			x += 31
		}
		c.Picture(art[it.art], image.Pt(x+5, y), 1)
		c.Print(pixel.Light, x+25-pixel.Light.Width(it.name)/2, y+44, it.name, pixel.Ink)
	}
	return c.Screen(screenScale)
}

// lineup is the lineup's picture, drawn once: it's the same for every
// stall every night.
var lineup struct {
	sync.Mutex
	pic []byte
}

func lineupPicture() ([]byte, error) {
	if pixel.Draft.Load() {
		return LineupScreen()
	}
	lineup.Lock()
	defer lineup.Unlock()
	if lineup.pic == nil {
		pic, err := LineupScreen()
		if err != nil {
			return nil, err
		}
		lineup.pic = pic
	}
	return lineup.pic, nil
}
