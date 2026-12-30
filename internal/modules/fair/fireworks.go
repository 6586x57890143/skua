package fair

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"math"
	"slices"

	"github.com/disgoorg/disgo/discord"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/pixel"
)

// The winners' screen: their stall in front of the spire, every bulb lit,
// the team cheering round it and fireworks over the lot.

// shell is a firework's colours: its white heart, the colour itself and
// the ember it cools to.
type shell [3]uint32

var shells = []shell{
	{0xFFF6D0, 0xF2B33A, 0x9A5A1A},
	{0xFFE0DC, 0xD9536A, 0x7A2434},
	{0xE8F6FF, 0x7FB8E0, 0x345F80},
	{0xEAFFE0, 0x86C870, 0x2F6A3A},
}

// shots is where each firework bursts, and on which frame of the loop.
var shots = [...]struct{ x, y, at int }{
	{70, 50, 0}, {300, 44, 1}, {150, 66, 3}, {346, 70, 4}, {106, 34, 5}, {262, 62, 6}, {36, 72, 8}, {318, 36, 9}, {168, 40, 10}, {276, 84, 11},
	{330, 92, 0}, {40, 38, 2}, {268, 32, 3}, {130, 88, 6}, {356, 46, 7}, {92, 76, 9},
}

// burst is a firework age frames after it went up, round p: the rocket's
// flash, then sixteen sparks flying out as streaks, white at their heads,
// that droop and cool to embers as they go.
func burst(c *pixel.Canvas, p image.Point, age int, sh shell) {
	dot := func(x, y int, rgb uint32) { c.Fill(image.Rect(x, y, x+1, y+1), c.Dye(rgb)) }
	if age == 0 {
		for y := 1; y < 6; y++ { // the trail it climbed
			dot(p.X, p.Y+y, sh[2])
		}
		c.Fill(image.Rect(p.X-1, p.Y-1, p.X+2, p.Y+2), c.Dye(sh[1]))
		dot(p.X, p.Y, sh[0])
		return
	}
	r := float64(1 + age*5)
	drop := float64(age * age / 2)
	for k := range 16 {
		sin, cos := math.Sincos(float64(k)*math.Pi/8 + 0.2)
		head := func(at float64) (int, int) {
			return p.X + int(math.Round(at*cos)), p.Y + int(math.Round(at*sin+drop*at/r))
		}
		switch age {
		case 1, 2:
			for t := r - 3; t < r; t++ {
				x, y := head(t)
				dot(x, y, sh[1])
			}
			x, y := head(r)
			dot(x, y, sh[0])
		default:
			if k%2 == age%2 {
				x, y := head(r)
				dot(x, y, sh[2])
			}
		}
	}
	if age == 1 {
		c.Fill(image.Rect(p.X-1, p.Y-1, p.X+2, p.Y+2), c.Dye(sh[0]))
	}
}

// party is the winners' stall at frame f with six of the team cheering
// round it, clear where there's nothing, to go in front of a painting.
func party(stall, f int) image.Image {
	const clear = 0xFF00FF
	r := image.Rect(0, ground-46, 116, ground+1)
	c := pixel.New(r.Max.X, r.Max.Y)
	key := c.Dye(clear)
	c.Fill(c.Rect, key)
	drawStall(c, 1, stalls[stall], bulbs)
	drawBulbs(c, 1, bulbs, f)
	for k, x := range [...]int{8, 20, 32, 84, 96, 108} {
		up := (f/2 + k) % 2 // they jump by turns, arms up as they do
		figure(c, x, ground-up*2, stalls[stall].awning[k%2], true, up == 1)
	}
	out := image.NewNRGBA(r)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if c.ColorIndexAt(x, y) != key {
				out.Set(x, y, c.At(x, y))
			}
		}
	}
	return out
}

// WinnerScreen is stall having won the fair.
func WinnerScreen(stall int) ([]byte, error) {
	if pixel.Draft.Load() {
		return pixel.Animate(nil, nil, screenScale) // the placeholder, before anything is drawn
	}
	base := pixel.New(screenW, screenH)
	base.Picture(finaleArt(), image.Point{}, 1)
	// Every ink any frame needs joins the palette now, under the painting
	// drawn again: one that came to it full would shift from frame to frame.
	for _, sh := range shells {
		for _, rgb := range sh {
			base.Dye(rgb)
		}
	}
	for f := range frames {
		base.Picture(party(stall, f), image.Point{}, 1)
	}
	base.Picture(finaleArt(), image.Point{}, 1)
	fs := make([]*pixel.Canvas, frames)
	for f := range fs {
		c := base.Copy()
		for k, s := range shots {
			if age := (f - s.at + frames) % frames; age < 4 {
				burst(c, image.Pt(s.x, s.y), age, shells[k%len(shells)])
			}
		}
		front := party(stall, f-f%2) // every other frame only the sky moves, for a smaller file
		c.Picture(front, image.Pt((screenW-front.Bounds().Dx()*2)/2, screenH-front.Bounds().Dy()*2), 2)
		tab := "the " + stalls[stall].name + " win"
		c.Tab(image.Rect(4, 2, 140, 40), "midwinter fair")
		c.Tab(image.Rect(screenW-12-len(tab)*8, 2, screenW-4, 40), tab)
		fs[f] = c
	}
	return pixel.Animate(fs, slices.Repeat([]int{beat}, len(fs)), screenScale)
}

// winnerPics is the winners' screens of won, a file each and a gallery of
// them all.
func winnerPics(won []int) (discord.MediaGalleryComponent, []*discord.File, error) {
	var items []discord.MediaGalleryItem
	var files []*discord.File
	for _, i := range won {
		pic, err := WinnerScreen(i)
		if err != nil {
			return discord.MediaGalleryComponent{}, nil, err
		}
		name := fmt.Sprintf("winners%d.webp", i)
		alt := "fireworks over the spire, and the " + stalls[i].name + " cheering round their stall"
		items = append(items, discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + name}, Description: alt})
		files = append(files, discord.NewFile(name, alt, bytes.NewReader(pic)))
	}
	return discord.NewMediaGallery(items...), files, nil
}

// cheer tells a team that won, in its own channel, with its screen.
func (m *Module) cheer(ctx context.Context, s server, stall int) error {
	sum, err := totals(ctx, m.db, s.id)
	if err != nil {
		return err
	}
	gallery, files, err := winnerPics([]int{stall})
	if err != nil {
		return err
	}
	return m.sendFile(ctx, s.id, s.teams[stall].channel, brand.Card(brand.ColorOK, Name, "you won",
		fmt.Sprintf("the **%s** won the midwinter fair with %s. the fireworks are for you", stalls[stall].name, lit(sum[stall])), gallery), files...)
}
