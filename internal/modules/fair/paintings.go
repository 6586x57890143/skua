package fair

import (
	"bytes"
	"embed"
	"fmt"
	"image"
	"image/png"
	"strings"
	"sync"

	"github.com/6586x57890143/skua/internal/pixel"
)

// The owner's paintings, fitted to the grid the way pp's are: box averaged
// to 384 by 216 and quantised to forty inks, the presents keyed off their
// magenta and rebuilt on 40 cells by majority. They're finished art:
// replace a file whole rather than editing its pixels.
var (
	//go:embed finale.png
	finalePNG []byte
	//go:embed lock.png
	lockPNG []byte
	//go:embed window.png
	windowPNG []byte
	//go:embed presents
	presentPNGs embed.FS
)

// painting decodes b once, when it's first wanted.
func painting(b []byte, name string) func() image.Image {
	return sync.OnceValue(func() image.Image {
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			panic("fair: the " + name + " won't decode: " + err.Error())
		}
		return img
	})
}

var (
	finaleArt = painting(finalePNG, "finale")
	lockArt   = painting(lockPNG, "lock")
	windowArt = painting(windowPNG, "window")
	// presentArt is each present's picture, in presents' order.
	presentArt = sync.OnceValue(func() []image.Image {
		out := make([]image.Image, len(presents))
		for i := range out {
			b, err := presentPNGs.ReadFile(fmt.Sprintf("presents/%d.png", i))
			if err != nil {
				panic("fair: present " + fmt.Sprint(i) + " is missing")
			}
			out[i] = painting(b, "present")()
		}
		return out
	})
)

// glass is the frosted pane in the window painting that a stall writes on.
var glass = image.Rect(90, 58, 310, 164)

// WindowScreen is a stall's window with what it says written in the frost.
func WindowScreen(body string) ([]byte, error) {
	if pixel.Draft.Load() {
		return pixel.Animate(nil, nil, screenScale) // the placeholder, before anything is drawn
	}
	c := pixel.New(screenW, screenH)
	c.Picture(windowArt(), image.Point{}, 1)
	lines := pixel.Light.Wrap(body, glass.Dx())
	most := glass.Dy() / pixel.LineHeight
	if len(lines) > most { // wide letters: the card under it says the rest
		lines = lines[:most]
		last := strings.Fields(lines[most-1])
		for len(last) > 1 && pixel.Light.Width(strings.Join(last, " ")+"...") > glass.Dx() {
			last = last[:len(last)-1]
		}
		lines[most-1] = strings.Join(last, " ") + "..."
	}
	y := glass.Min.Y + (glass.Dy()-len(lines)*pixel.LineHeight)/2
	for _, l := range lines {
		c.Print(pixel.Light, glass.Min.X+(glass.Dx()-pixel.Light.Width(l))/2, y, l, pixel.Ink)
		y += pixel.LineHeight
	}
	return c.Screen(screenScale)
}

// PresentScreen is a present, unwrapped, with what it is.
func PresentScreen(n int) ([]byte, error) {
	if pixel.Draft.Load() {
		return pixel.Animate(nil, nil, screenScale) // the placeholder, before anything is drawn
	}
	c := pixel.New(screenW, screenH)
	c.Window(c.Rect)
	c.Tab(image.Rect(4, 2, 124, 40), "your present")
	art := presentArt()[n]
	c.Picture(art, image.Pt(24, 54), 3)
	y := 96 - len(pixel.Wrap(presents[n], 190))*pixel.LineHeight/2
	for _, l := range pixel.Wrap(presents[n], 190) {
		c.Print(pixel.Regular, 170, y, l, pixel.Ink)
		y += pixel.LineHeight
	}
	return c.Screen(screenScale)
}
