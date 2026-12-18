package fair

import (
	"image"
	"math"
	"slices"

	"github.com/6586x57890143/skua/internal/pixel"
)

// A prank's picture is the victims' stall on the square at night, close
// up, with the prank done to it in the pranksters' kit. It's cut from the
// ladder's own scene, so the stall is the one the teams know, and sent
// big: a cell is six pixels.
const (
	prankW, prankH = 128, 72
	prankScale     = 6
	// The scene is cut from the ladder's with the stall in slot 4 at its
	// middle: its cells start at (47, 22) and it stands on row 62.
	cutX, cutY = 108, 57
	sx, sy     = 3 + 4*slot - cutX, ground - 40 - cutY
	floor      = sy + 40
)

// bits is one of a kit's pieces: a few cells and their inks. '.' is clear.
type bits struct {
	g    []string
	inks map[byte]uint32
	main uint32 // what a heap of it looks like from afar
}

// pieces is each team's kit, as it's drawn. A kit can have more than one
// piece; the n'th of a heap takes piece n.
var pieces = [Stalls][]bits{
	{{[]string{".rw", "w.r", "..w", "..r"}, map[byte]uint32{'r': 0xD8343C, 'w': 0xF4EEE8}, 0xE88A8E}},
	{{[]string{"bbibb", ".bib.", ".b.b.", "bb.bb"}, map[byte]uint32{'b': 0xA8642E, 'i': 0xF4EEE8}, 0x8E5428}},
	{{[]string{"cd", "dc"}, map[byte]uint32{'c': 0xC9955A, 'd': 0x8A5A30}, 0xA87848},
		{[]string{"c.", ".d"}, map[byte]uint32{'c': 0xC9955A, 'd': 0x8A5A30}, 0xA87848}},
	{{[]string{"h.p", ".p."}, map[byte]uint32{'p': 0x4A2E1C, 'h': 0x6E4A30}, 0x4A2E1C},
		{[]string{"ph", "p."}, map[byte]uint32{'p': 0x4A2E1C, 'h': 0x6E4A30}, 0x4A2E1C}},
	{{[]string{"g"}, map[byte]uint32{'g': 0xF2D06A}, 0xC8B0D8},
		{[]string{"g"}, map[byte]uint32{'g': 0xF29AC8}, 0xC8B0D8},
		{[]string{"g"}, map[byte]uint32{'g': 0x9AE6F2}, 0xC8B0D8}},
	{{[]string{"ss.", "sds"}, map[byte]uint32{'s': 0x9A9890, 'd': 0x6E6A5E}, 0x86847A}},
	{{[]string{"ww.", "rr.", "rr.", "rrr", ".rr"}, map[byte]uint32{'w': 0xF4EEE8, 'r': 0xC23A3A}, 0xA8343A}},
	{{[]string{"n..", ".n.", "..n"}, map[byte]uint32{'n': 0x4E8A3A}, 0x3E6A34},
		{[]string{"..n", ".n.", "n.."}, map[byte]uint32{'n': 0x3E7A3A}, 0x3E6A34}},
	{{[]string{".l.l.", "llrll", ".l.l."}, map[byte]uint32{'l': 0x2E6A34, 'r': 0xD02A36}, 0x2E5A30}},
}

// piece draws the n'th piece of kit k with its top left at x, y.
func piece(c *pixel.Canvas, k, n, x, y int) { bigPiece(c, k, n, x, y, 1) }

// bigPiece is a piece at scale cells a cell, for one that has to be seen
// on the stall.
func bigPiece(c *pixel.Canvas, k, n, x, y, scale int) {
	b := pieces[k][n%len(pieces[k])]
	if scale > 1 { // in a dark outline, like everything of lovebird's
		for dy, row := range b.g {
			for dx := range len(row) {
				if _, ok := b.inks[row[dx]]; ok {
					at := image.Pt(x+dx*scale, y+dy*scale)
					c.Fill(image.Rectangle{at, at.Add(image.Pt(scale, scale))}.Inset(-1), c.Dye(soot))
				}
			}
		}
	}
	for dy, row := range b.g {
		for dx := range len(row) {
			if rgb, ok := b.inks[row[dx]]; ok {
				at := image.Pt(x+dx*scale, y+dy*scale)
				c.Fill(image.Rectangle{at, at.Add(image.Pt(scale, scale))}, c.Dye(rgb))
			}
		}
	}
}

// eggnog is a cream smear w by h at x, y, what the kit is stuck on with.
func eggnog(c *pixel.Canvas, x, y, w, h int) {
	c.Fill(image.Rect(x+1, y, x+w-1, y+h), c.Dye(0xF2E2B0))
	c.Fill(image.Rect(x, y+1, x+w, y+h-1), c.Dye(0xF2E2B0))
	c.Fill(image.Rect(x+1, y+h-1, x+w-1, y+h), c.Dye(0xD8C08A))
}

// heap is the n'th of a scatter's spots: fixed, so every frame agrees.
func heap(n int) (int, int) {
	h := uint32(n)*2654435761 + 0x9E37
	return int(h >> 8 % 1000), int(h >> 18 % 1000)
}

// prankBase is the square cut round the victims' stall, kept as drawn so
// the frames start from it. Without a stall, the plot it stood on.
func prankBase(to int, awning *[2]uint32, standing bool) *pixel.Canvas {
	big := pixel.New(screenW, screenH)
	big.Picture(square(), image.Point{}, 1)
	if standing {
		st := stalls[to]
		if awning != nil {
			st.awning = *awning
		}
		drawStall(big, 4, st, bulbs*2/3)
	}
	c := pixel.New(prankW, prankH)
	c.Picture(big.SubImage(image.Rect(cutX, cutY, cutX+prankW, cutY+prankH)), image.Point{}, 1)
	return c
}

// flakes is a little snow falling over a prank's scene at frame f.
func flakes(c *pixel.Canvas, f int) {
	for i := range 18 {
		gap := prankH / 3
		x := (i*37 + 5) % prankW
		for y := (i*11)%gap + f*gap/frames - gap; y < prankH; y += gap {
			if y >= 0 {
				c.SetColorIndex(x, y, c.Dye(0xDDE4EE))
			}
		}
	}
}

// figure is somebody about the square standing on row y, coat in their
// colours; open is their mouth open, arm a hand raised.
func figure(c *pixel.Canvas, x, y int, coat uint32, open, arm bool) {
	fill := func(x0, y0, x1, y1 int, rgb uint32) { c.Fill(image.Rect(x0, y0, x1, y1), c.Dye(rgb)) }
	fill(x-2, y-10, x+3, y, soot)
	fill(x-1, y-9, x+2, y-7, 0xE0B090)
	fill(x-1, y-10, x+2, y-9, 0x3A2A20)
	fill(x-1, y-6, x+2, y-2, coat)
	fill(x-1, y-2, x, y, 0x2A2A30)
	fill(x+1, y-2, x+2, y, 0x2A2A30)
	if open {
		fill(x, y-7, x+1, y-6, 0x5A2020)
	}
	if arm {
		fill(x+2, y-8, x+3, y-5, coat)
		fill(x+2, y-9, x+3, y-8, 0xE0B090)
	}
}

// PrankScreen is the picture of prank kind pulled by team from on team to.
func PrankScreen(kind, from, to int) ([]byte, error) {
	if pixel.Draft.Load() {
		return pixel.Animate(nil, nil, prankScale)
	}
	fs := prankFrames(kind, from, to)
	return pixel.Animate(fs, slices.Repeat([]int{beat}, len(fs)), prankScale)
}

func prankFrames(kind, from, to int) []*pixel.Canvas {
	main := pieces[from][0].main
	var base *pixel.Canvas
	switch kind {
	case 1: // swapped for a copy made of the kit
		base = prankBase(to, &[2]uint32{main, mix(main, 0xFFFFFF, 0.5)}, true)
	case 5: // hidden
		base = prankBase(to, nil, false)
	default:
		base = prankBase(to, nil, true)
	}
	out := make([]*pixel.Canvas, frames)
	for f := range out {
		c := base.Copy()
		switch kind {
		case 0:
			bury(c, from, f)
		case 1:
			swapped(c, from, f)
		case 2:
			decorated(c, from, f)
		case 3:
			covered(c, from, f)
		case 4:
			snowman(c, from, f)
		case 5:
			hidden(c, from, f)
		case 6:
			carolers(c, from, f)
		case 7:
			parcel(c, from, f)
		}
		flakes(c, f)
		out[f] = c
	}
	return out
}

// bury heaps the kit over the stall's front, and more of it comes down.
func bury(c *pixel.Canvas, k, f int) {
	mid, top := sx+17, sy+26
	for y := top; y < prankH; y++ {
		w := int(30 * math.Sqrt(float64(y-top+1)/float64(floor-top+1)))
		c.Fill(image.Rect(mid-w, y, mid+w, y+1), c.Dye(shady(pieces[k][0].main)))
	}
	for n := range 70 {
		hx, hy := heap(n)
		y := top + hy%(prankH-top)
		w := int(30 * math.Sqrt(float64(y-top+1)/float64(floor-top+1)))
		piece(c, k, n, mid-w+hx%max(1, 2*w-3), y)
	}
	for n := range 4 { // still falling: a loop's worth of drop each
		x := mid - 18 + n*11
		y := (f*4+n*13)%(top+4) - 4
		piece(c, k, n, x, y)
	}
}

// swapped is the stall in the kit's colours, the kit where its goods hang,
// and somebody pointing at it.
func swapped(c *pixel.Canvas, k, f int) {
	for n := range 12 {
		piece(c, k, n, sx+5+(n%4)*6, sy+16+(n/4)*5)
	}
	figure(c, sx+44, floor+4, 0x3A5A8A, f%6 < 3, true)
	figure(c, sx-10, floor+5, 0x7A4A6A, false, f%4 < 2)
}

// decorated hangs the kit along the awning's hem, swinging, and leaves a
// card on the counter.
func decorated(c *pixel.Canvas, k, f int) {
	c.Fill(image.Rect(sx+1, sy+14, sx+34, sy+15), c.Dye(0xE8E0C8)) // the string
	for n := range 4 {
		sway := int(math.Round(math.Sin(2 * math.Pi * (float64(f)/frames + float64(n)/4))))
		x := sx + 3 + n*8
		c.Fill(image.Rect(x+2, sy+15, x+3, sy+17), c.Dye(0xE8E0C8))
		bigPiece(c, k, n, x+sway, sy+17, 2)
	}
	c.Fill(image.Rect(sx+24, sy+28, sx+29, sy+31), c.Dye(soot))
	c.Fill(image.Rect(sx+25, sy+28, sx+28, sy+30), c.Dye(0xF4EEE8))
	c.SetColorIndex(sx+26, sy+29, c.Dye(0xC23F55))
}

// covered sticks the kit all over the stall, and it steams.
func covered(c *pixel.Canvas, k, f int) {
	for n := range 11 {
		hx, hy := heap(n + 100)
		x, y := sx+hx%26, sy+2+hy%32
		eggnog(c, x-1, y-1, 12, 10)
		bigPiece(c, k, n, x, y, 2)
	}
	for n := range 5 {
		x := sx + 3 + n*7
		for s := range 3 {
			y := sy + 10 - ((f+s*4+n*2)%frames)*2/3
			wob := int(math.Round(math.Sin(float64(y)/2 + float64(n))))
			if y > 0 {
				c.SetColorIndex(x+wob, y, c.Dye(0xE8EEF4))
			}
		}
	}
}

// snowman is a stern one built of the kit beside the stall, whose eyes
// follow you round.
func snowman(c *pixel.Canvas, k, f int) {
	x := sx + 46
	disc := func(cx, cy, r int) {
		for y := -r - 1; y <= r+1; y++ {
			for dx := -r - 1; dx <= r+1; dx++ {
				d := dx*dx + y*y
				switch {
				case d <= r*r:
					c.SetColorIndex(cx+dx, cy+y, c.Dye(mix(pieces[k][0].main, 0xF4EEE8, 0.15)))
				case d <= (r+1)*(r+1):
					c.SetColorIndex(cx+dx, cy+y, c.Dye(soot))
				}
			}
		}
	}
	disc(x, floor-6, 7)
	disc(x, floor-17, 5)
	for n := range 9 {
		hx, hy := heap(n + 200)
		piece(c, k, n, x-5+hx%8, floor-12+hy%9)
	}
	look := []int{-1, 0, 1, 0}[f/3%4]
	for _, ex := range []int{x - 2, x + 2} {
		c.Fill(image.Rect(ex-1, floor-20, ex+1, floor-18), c.Dye(0xF4EEE8))
		c.SetColorIndex(ex+min(look, 0), floor-19, c.Dye(soot))
	}
	c.Fill(image.Rect(x-2, floor-15, x+3, floor-14), c.Dye(soot)) // the stern mouth
	c.Fill(image.Rect(x-3, floor-21, x+3, floor-22), c.Dye(soot))
	for i := range 6 { // twig arms
		c.SetColorIndex(x-8-i, floor-11-i/2, c.Dye(0x5A3A24))
		c.SetColorIndex(x+8+i, floor-11-i/2, c.Dye(0x5A3A24))
	}
}

// hidden leaves the plot where the stall stood, a trail of the kit round
// the square, and one of the victims following it.
func hidden(c *pixel.Canvas, k, f int) {
	for x := sx + 1; x < sx+34; x += 2 {
		c.SetColorIndex(x, floor-1, c.Dye(0x6A7484))
	}
	for y := floor - 28; y < floor; y += 2 {
		c.SetColorIndex(sx+1, y, c.Dye(0x6A7484))
		c.SetColorIndex(sx+33, y, c.Dye(0x6A7484))
	}
	const spots = 16
	at := func(t float64) (int, int) {
		a := 2 * math.Pi * t
		return 60 + int(52*math.Cos(a)), floor - 4 + int(6*math.Sin(a))
	}
	for n := range spots {
		x, y := at(float64(n) / spots)
		bigPiece(c, k, n, x, y, 2)
	}
	x, y := at(float64(f)/frames + 0.5/spots)
	figure(c, x, y, 0x8A6A3A, false, false)
}

// carolers sing about the kit in front of the stall, out of time, the
// middle one holding some of it up.
func carolers(c *pixel.Canvas, k, f int) {
	bigPiece(c, k, 0, sx+15, floor-14, 2)
	for n, coat := range []uint32{0x2E5A3A, 0x8A2A30, 0x2A3A6A} {
		x := sx + 7 + n*10
		figure(c, x, floor+6, coat, (f+n)%3 != 0, false)
		for s := range 2 { // a note each, in the kit's colour
			t := (f + n*4 + s*6) % frames
			nx, ny := x+2+t/3, floor-4-t*2
			c.Fill(image.Rect(nx, ny, nx+2, ny+2), c.Dye(0xF4EEE8))
			c.Fill(image.Rect(nx+1, ny-3, nx+2, ny), c.Dye(0xF4EEE8))
		}
	}
}

// parcel is a huge box in front of the stall, its lid jumping, the kit
// getting out.
func parcel(c *pixel.Canvas, k, f int) {
	box := image.Rect(sx+6, floor-12, sx+29, floor+8)
	lift := 0
	if f%6 < 2 {
		lift = 2
	}
	c.Fill(box.Inset(-1), c.Dye(soot))
	c.Fill(box, c.Dye(0xB0854A))
	c.Fill(image.Rect(box.Min.X, box.Min.Y, box.Min.X+2, box.Max.Y), c.Dye(0xC89A5C))
	c.Fill(image.Rect(box.Min.X+11, box.Min.Y, box.Min.X+13, box.Max.Y), c.Dye(0xC23F55))
	lid := image.Rect(box.Min.X-2, box.Min.Y-3-lift, box.Max.X+2, box.Min.Y-lift)
	c.Fill(lid.Inset(-1), c.Dye(soot))
	c.Fill(lid, c.Dye(0x9A7040))
	c.Fill(image.Rect(lid.Min.X+12, lid.Min.Y, lid.Min.X+14, lid.Max.Y), c.Dye(0xC23F55))
	c.Fill(image.Rect(box.Max.X-6, box.Min.Y+4, box.Max.X-1, box.Min.Y+8), c.Dye(0xF4EEE8)) // the note
	for n := range 3 {
		t := float64((f+n*4)%frames) / frames
		x := box.Min.X + 6 + n*6 + int(8*t)*(n-1)
		y := box.Min.Y - 4 - int(14*math.Sin(math.Pi*t))
		bigPiece(c, k, n, x, y, 2)
	}
}
