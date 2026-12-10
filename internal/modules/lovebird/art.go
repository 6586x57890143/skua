package lovebird

import (
	"image"
	"image/color"
	"math"

	"github.com/6586x57890143/skua/internal/pixel"
)

// Lovebird's pictures are drawn here from shapes, a cell at a time, on the
// grid the rest of skua's screens use and scaled up by whole pixels. This
// file is what's in them; stage.go is what happens.
const (
	wide, high = 384, 216
	blow       = 2 // how many pixels a cell is sent as
)

// The inks, dusk over a blossom tree.
const (
	plum    = 0x2B1D30
	paper   = 0xF6EAD9
	crease  = 0xDCC4AE
	faint   = 0xA98A80
	rose    = 0xB5677A // brand.ColorLove
	blush   = 0xE79AA0
	petal   = 0xF7C9C4
	cherry  = 0xC23F55
	leaf    = 0x6F8F5A
	moss    = 0x4A6A45
	bark    = 0x6B4238
	barkLit = 0x94604A
	barkLow = 0x452A2C
	straw   = 0xC79A5B
	hay     = 0xE6C583
	thatch  = 0x8A6238
)

// easel is a canvas with a palette of its own, filled as it's painted.
type easel struct {
	*pixel.Canvas
	inks map[uint32]uint8
}

func newEasel(w, h int) *easel {
	return &easel{&pixel.Canvas{Paletted: image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{})}, map[uint32]uint8{}}
}

func (e *easel) ink(rgb uint32) uint8 {
	i, ok := e.inks[rgb]
	if !ok {
		i = e.Dye(rgb)
		e.inks[rgb] = i
	}
	return i
}

func (e *easel) dot(x, y int, rgb uint32) {
	if image.Pt(x, y).In(e.Rect) {
		e.Pix[y*e.Stride+x] = e.ink(rgb)
	}
}

func (e *easel) box(r image.Rectangle, rgb uint32) { e.Fill(r, e.ink(rgb)) }

// copy is the easel to paint the next frame on.
func (e *easel) copy() *easel {
	inks := make(map[uint32]uint8, len(e.inks))
	for k, v := range e.inks {
		inks[k] = v
	}
	return &easel{e.Copy(), inks}
}

// A ramp is one material lit, as it is and in shade.
type ramp [3]uint32

// shape is whether a point is in something, and how it faces the light
// there: 1 toward it, -1 away. The light is up and to the left.
type shape func(x, y float64) (in bool, light float64)

func oval(cx, cy, rx, ry, turn float64) shape {
	sin, cos := math.Sincos(turn)
	return func(x, y float64) (bool, float64) {
		x, y = x-cx, y-cy
		u, v := (x*cos+y*sin)/rx, (y*cos-x*sin)/ry
		return u*u+v*v <= 1, -(0.55*x/rx + 0.83*y/ry)
	}
}

// limb is a line from a to b, ra thick at one end and rb at the other.
func limb(ax, ay, bx, by, ra, rb float64) shape {
	return func(x, y float64) (bool, float64) {
		dx, dy := bx-ax, by-ay
		t := min(max(((x-ax)*dx+(y-ay)*dy)/(dx*dx+dy*dy), 0), 1)
		ox, oy, r := x-ax-t*dx, y-ay-t*dy, ra+t*(rb-ra)
		return ox*ox+oy*oy <= r*r, -(0.4*ox + 0.9*oy) / r
	}
}

func both(a, b shape) shape {
	return func(x, y float64) (bool, float64) {
		in, l := a(x, y)
		if !in {
			return false, 0
		}
		in, _ = b(x, y)
		return in, l
	}
}

// part is a shape and what it's made of.
type part struct {
	shape
	ramp
}

// paint sets parts down in order round at, facing left when flip is, in a
// plum outline round the whole of them.
func (e *easel) paint(at image.Point, reach int, flip bool, parts ...part) {
	side := 2*reach + 1
	got := make([]uint32, side*side)
	for y := -reach; y <= reach; y++ {
		for x := -reach; x <= reach; x++ {
			for _, p := range parts {
				in, l := p.shape(float64(x), float64(y))
				if !in {
					continue
				}
				c := p.ramp[1]
				if l > 0.42 {
					c = p.ramp[0]
				} else if l < -0.38 {
					c = p.ramp[2]
				}
				got[(y+reach)*side+x+reach] = c | 1<<24
			}
		}
	}
	for y := range side {
		for x := range side {
			c := got[y*side+x]
			if c == 0 {
				for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
					if nx, ny := x+d[0], y+d[1]; nx >= 0 && ny >= 0 && nx < side && ny < side && got[ny*side+nx] != 0 {
						c = plum | 1<<24
					}
				}
			}
			if c == 0 {
				continue
			}
			dx := x - reach
			if flip {
				dx = -dx
			}
			e.dot(at.X+dx, at.Y+y-reach, c&0xFFFFFF)
		}
	}
}

// coat is a bird's colours.
type coat struct{ body, face, wing, tail ramp }

// The two lovebirds: a peach-faced one and a blue one.
var (
	peach = coat{
		body: ramp{0xA9CB74, 0x78A556, 0x4F7A45}, face: ramp{0xFBB48C, 0xEC8467, 0xC25B52},
		wing: ramp{0x6E9C50, 0x507E46, 0x385E3C}, tail: ramp{0x7FB3C4, 0x4F86A4, 0x365F80},
	}
	blue = coat{
		body: ramp{0xA8D2E0, 0x72A6C4, 0x4C7BA2}, face: ramp{0xFFF6E8, 0xF3E0CC, 0xD2B3A8},
		wing: ramp{0x6A97BC, 0x4C769E, 0x37587F}, tail: ramp{0x9C8CC8, 0x7566A4, 0x54487E},
	}
)

var (
	horn = ramp{0xFBE7C0, 0xE6C08C, 0xB98A62}
	foot = ramp{0xC9A29A, 0xA67C78, 0x7C5759}
)

// pose is how a bird holds itself.
type pose struct {
	lean, nod float64 // where its head goes, forward and down
	puff      float64 // a breath
	flap      float64 // its wing, 0 folded to 1 up
	shut      bool    // its eyes
	flip      bool    // facing left
}

// bird stands a lovebird with its feet at at.
func (e *easel) bird(at image.Point, c coat, p pose) {
	hx, hy := 4+p.lean, -35+p.nod-p.puff
	head := oval(hx, hy, 11.5, 11, 0)
	wing := oval(-6, -17-p.puff/2, 7.5+p.puff/2, 13, 0.34)
	if p.flap > 0 {
		wing = limb(-3, -22, -14-8*p.flap, -22-20*p.flap, 8, 4)
	}
	parts := []part{
		{limb(-9, -8, -20, 7, 5, 3), c.tail},
		{limb(-3, -3, -3, 0, 1.6, 1.6), foot}, {limb(4, -3, 4, 0, 1.6, 1.6), foot},
		{oval(-1, -17, 13+p.puff/2, 15.5+p.puff/2, 0.2), c.body},
		{limb(1, -24, hx-1, hy+2, 11.5, 10), c.body},
		{head, c.body},
		{both(oval(hx+6, hy+4, 10, 11, 0.2), limb(hx, hy, 5, -24, 11.5, 10)), c.face},
		{wing, c.wing},
		{oval(hx+11, hy+1.5, 4, 3.6, 0.3), horn}, {limb(hx+12.5, hy+3, hx+12, hy+6.5, 2.4, 0.9), horn},
	}
	e.paint(at, 52, p.flip, parts...)
	put := func(x, y float64, rgb uint32) {
		dx := int(math.Round(x))
		if p.flip {
			dx = -dx
		}
		e.dot(at.X+dx, at.Y+int(math.Round(y)), rgb)
	}
	// Feathers: the wing's tips, so it isn't a smooth egg.
	if p.flap == 0 {
		for i := range 3 {
			for k := range 5 {
				put(-11+float64(i*4)-float64(k)/3, -14+float64(i*2)+float64(k)-p.puff/2, c.wing[2])
			}
		}
	}
	// The eye, in the pale ring lovebirds have.
	ex, ey := hx+4, hy-2
	if p.shut {
		for x := -2.0; x <= 2; x++ {
			put(ex+x, ey+1-math.Abs(x)/2+0.5, plum)
		}
		return
	}
	for y := -3.0; y <= 3; y++ {
		for x := -3.0; x <= 3; x++ {
			if x*x+y*y <= 9.5 {
				put(ex+x, ey+y, 0xFFF8EC)
			}
			if x*x+y*y <= 5.5 {
				put(ex+x, ey+y, plum)
			}
		}
	}
	put(ex-1, ey-1, 0xFFFFFF)
}

// heart is one size cells across with its middle at at.
func (e *easel) heart(at image.Point, size float64, r ramp, outlined bool) {
	in := func(x, y float64) bool {
		x, y = x/size*2.45, -y/size*2.45+0.18
		q := x*x + y*y - 1
		return q*q*q-x*x*y*y*y <= 0
	}
	n := int(size/2) + 3
	for y := -n; y <= n; y++ {
		for x := -n; x <= n; x++ {
			fx, fy := float64(x), float64(y)
			switch {
			case in(fx, fy):
				c := r[1]
				if l := -(fx + fy) / size; l > 0.22 {
					c = r[0]
				} else if l < -0.16 {
					c = r[2]
				}
				e.dot(at.X+x, at.Y+y, c)
			case outlined && (in(fx-1, fy) || in(fx+1, fy) || in(fx, fy-1) || in(fx, fy+1)):
				e.dot(at.X+x, at.Y+y, plum)
			}
		}
	}
}

var red = ramp{0xF08A8C, 0xD9536A, 0xA8344F}

// shells are what an egg's ground and speckles come in.
var shells = [][2]ramp{
	{{0xFDF3DF, 0xEEDCBE, 0xCBB08F}, {0xB98A62, 0xA3744F, 0x85593F}},
	{{0xCFE6E2, 0xA9CDCB, 0x7BA4A8}, {0x6B8F92, 0x56797F, 0x3F5E68}},
	{{0xF8D3C8, 0xE9B0A4, 0xC48583}, {0xB5677A, 0x9C5167, 0x7C3B52}},
	{{0xDCE3BC, 0xBFCB94, 0x93A26E}, {0x6F8F5A, 0x5A7849, 0x45603A}},
	{{0xDCD0EC, 0xBFAED8, 0x9282B2}, {0x7566A4, 0x61538C, 0x4A3E6E}},
}

// egg is an egg r cells wide either side of at, marked by seed, so each
// profile's is its own. turn rocks it.
func (e *easel) egg(at image.Point, r float64, seed uint32, turn float64) {
	kind := shells[seed%uint32(len(shells))]
	sin, cos := math.Sincos(turn)
	shell := func(x, y float64) (bool, float64) {
		u, v := (x*cos+y*sin)/r, (y*cos-x*sin)/(r*1.3)
		u *= 1 - 0.16*v // a point at the top
		u /= 0.94
		return u*u+v*v <= 1, -(0.5*u + 0.75*v)
	}
	parts := []part{{shell, kind[0]}}
	for i := range uint32(9) {
		h := mix(seed, i)
		a, d := float64(h%628)/100, 0.25+float64(h>>10%60)/100
		s := r * (0.07 + float64(h>>20%12)/100)
		px, py := math.Cos(a)*d*r, math.Sin(a)*d*r*1.25
		parts = append(parts, part{both(oval(px*cos-py*sin, py*cos+px*sin, s+0.5, s+0.4, 0), shell), kind[1]})
	}
	e.paint(at, int(r*1.4)+3, false, parts...)
}

// mix is a fixed scramble of a and b, for things that only look random.
func mix(a, b uint32) uint32 {
	h := (a ^ b*0x9E3779B1) * 0x85EBCA6B
	h ^= h >> 13
	h *= 0xC2B2AE35
	return h ^ h>>16
}

// bayer is the ordered dither between two bands of sky.
var bayer = [4][4]int{{0, 8, 2, 10}, {12, 4, 14, 6}, {3, 11, 1, 9}, {15, 7, 13, 5}}

var (
	dusk  = []uint32{0x4A2E4C, 0x6B3D5A, 0x8F5066, 0xB5697A, 0xD08A82, 0xE6AC8C, 0xF3CDA0}
	night = []uint32{0x15162B, 0x1B1D38, 0x232646, 0x2E3054, 0x3C3B62, 0x4D4870}
)

// sky fills the easel with bands, top first, dithered into each other, and
// hangs a sun or a moon at at.
func (e *easel) sky(bands []uint32, at image.Point, r int, disc, halo uint32) {
	w, h := e.Rect.Dx(), e.Rect.Dy()
	for y := range h {
		for x := range w {
			v := y * (len(bands) - 1) * 16 / h
			i := v / 16
			if t := (v%16 - 5) * 16 / 6; t > bayer[y%4][x%4] { // only where they meet
				i++
			}
			e.dot(x, y, bands[i])
		}
	}
	for y := -r * 3 / 2; y <= r*3/2; y++ {
		for x := -r * 3 / 2; x <= r*3/2; x++ {
			switch d := x*x + y*y; {
			case d <= r*r:
				e.dot(at.X+x, at.Y+y, disc)
			case d <= r*r*9/4 && (x+y)&1 == 0 && d <= r*r*9/4-(bayer[y&3][x&3]*r*r/14):
				e.dot(at.X+x, at.Y+y, halo)
			}
		}
	}
}

// hills rolls two ridges across the foot of the easel.
func (e *easel) hills(far, near uint32) {
	for x := range e.Rect.Dx() {
		fx := float64(x)
		a := 172 + 9*math.Sin(fx/47) + 5*math.Sin(fx/19+1)
		b := 190 + 8*math.Sin(fx/61+2) + 4*math.Sin(fx/23)
		for y := int(a); y < e.Rect.Dy(); y++ {
			c := far
			if y >= int(b) {
				c = near
			}
			e.dot(x, y, c)
		}
	}
}

// blossom is a flower of five petals.
func (e *easel) blossom(at image.Point, pale bool) {
	out, in := uint32(blush), uint32(petal)
	if pale {
		out, in = petal, 0xFDE9E2
	}
	for i := range 5 {
		sin, cos := math.Sincos(float64(i)*2*math.Pi/5 - math.Pi/2)
		cx, cy := at.X+int(math.Round(cos*3)), at.Y+int(math.Round(sin*3))
		e.box(image.Rect(cx-1, cy-1, cx+2, cy+2), out)
		e.dot(cx, cy, in)
	}
	e.box(image.Rect(at.X, at.Y, at.X+1, at.Y+1), cherry)
}

// bough is the branch everybody sits on, from the left edge to the right,
// its top at about y, in leaf and in flower.
func (e *easel) bough(y int) {
	run := func(ax, ay, bx, by, ra, rb float64) {
		in := limb(ax, ay, bx, by, ra, rb)
		for yy := int(min(ay, by) - ra - 2); yy <= int(max(ay, by)+ra+2); yy++ {
			for xx := int(min(ax, bx) - ra - 2); xx <= int(max(ax, bx)+ra+2); xx++ {
				ok, l := in(float64(xx), float64(yy))
				if !ok {
					continue
				}
				c := uint32(bark)
				if l > 0.45 {
					c = barkLit
				} else if l < -0.45 {
					c = barkLow
				}
				if mix(uint32(xx/5), uint32(yy))%9 == 0 {
					c = barkLow
				}
				e.dot(xx, yy, c)
			}
		}
	}
	fy := float64(y)
	run(330, fy+5, 372, fy-34, 4, 2)
	run(40, fy+6, 8, fy-28, 4, 2)
	run(250, fy+6, 288, fy+28, 3, 1.5)
	run(-6, fy+11, 120, fy+5, 8, 6)
	run(120, fy+5, 260, fy+5, 6, 6)
	run(260, fy+5, 392, fy+1, 6, 5)
	for _, l := range [][3]int{{14, -20, 1}, {28, 1, 0}, {52, 17, 1}, {96, 15, 0}, {284, 26, 1}, {270, 18, 0}, {318, 13, 1}, {352, -14, 0}, {368, -22, 1}, {346, 12, 0}} {
		turn := 0.5
		if l[2] == 1 {
			turn = -0.6
		}
		e.paint(image.Pt(l[0], y+l[1]), 10, false, part{oval(0, 0, 7, 3.2, turn), ramp{0x93B070, leaf, moss}})
	}
	for i, b := range [][2]int{{8, -30}, {20, -14}, {40, 4}, {62, 12}, {288, 30}, {306, 9}, {338, -4}, {356, -22}, {373, -36}, {368, 2}, {28, 15}} {
		e.blossom(image.Pt(b[0], y+b[1]), i%2 == 0)
	}
}

// bowl is a nest with its rim's middle at at, rx wide either side. It's
// drawn in two halves so something can sit in it.
func (e *easel) bowl(at image.Point, rx int, front bool) {
	ry := rx / 3
	for y := -ry; y <= rx*2/3; y++ {
		for x := -rx - 3; x <= rx+3; x++ {
			fx, fy := float64(x)/float64(rx), float64(y)
			rim := math.Sqrt(max(0, 1-fx*fx)) * float64(ry)
			h := mix(uint32(x+y*2+900)/3, uint32(y+x/3+900))
			c := []uint32{straw, straw, thatch, hay}[h%4]
			switch {
			case !front:
				if math.Abs(fx) <= 1 && math.Abs(fy) <= rim {
					if fy > -rim+3 {
						c = 0x5C3D2B
					}
					e.dot(at.X+x, at.Y+y, c)
				}
			case math.Abs(fx) <= 1.04:
				low := math.Sqrt(max(0, 1.08-fx*fx)) * float64(rx) * 0.62
				if fy >= rim-2 && fy <= low {
					if fy > low-3 {
						c = thatch
					}
					e.dot(at.X+x, at.Y+y, c)
				}
			}
		}
	}
	if !front {
		return
	}
	for i := range 9 { // loose ends
		h := mix(77, uint32(i))
		x := at.X - rx + int(h%uint32(2*rx-8))
		y := at.Y + rx/5 + int(h>>9%uint32(rx/4+1))
		for k := range 7 {
			e.dot(x+k, y-k*int(h>>16%3)/3, hay)
		}
	}
}

// words sets s on the easel scale cells a dot, and returns its width.
func (e *easel) words(f *pixel.Face, x, y int, s string, scale int, rgb, shadow uint32) int {
	w := f.Width(s)
	t := newEasel(w+4, f.Height+4)
	t.ink(0xFF00FF)
	t.PrintOn(f, 1, 1, s, t.ink(rgb), t.ink(shadow))
	e.stick(t, image.Pt(x+(w+4)*scale/2, y+(f.Height+4)*scale/2), 0, float64(scale))
	return w * scale
}

// stick sets another easel on this one with its middle at at, turned and
// scaled, still on this one's grid. The other's first ink is clear.
func (e *easel) stick(o *easel, at image.Point, turn, scale float64) {
	to := make([]uint8, len(o.Palette))
	for i, c := range o.Palette[1:] {
		r, g, b, _ := c.RGBA()
		to[i+1] = e.ink(r>>8<<16 | g>>8<<8 | b>>8)
	}
	sin, cos := math.Sincos(turn)
	w, h := float64(o.Rect.Dx()), float64(o.Rect.Dy())
	reachX := int((math.Abs(w*cos)+math.Abs(h*sin))*scale/2) + 1
	reachY := int((math.Abs(w*sin)+math.Abs(h*cos))*scale/2) + 1
	box := image.Rect(at.X-reachX, at.Y-reachY, at.X+reachX+1, at.Y+reachY+1).Intersect(e.Rect)
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			dx, dy := (float64(x-at.X)+0.5)/scale, (float64(y-at.Y)+0.5)/scale
			sx, sy := math.Floor(dx*cos+dy*sin+w/2), math.Floor(dy*cos-dx*sin+h/2)
			if sx < 0 || sy < 0 || sx >= w || sy >= h {
				continue
			}
			if i := o.Pix[int(sy)*o.Stride+int(sx)]; i != 0 {
				e.Pix[y*e.Stride+x] = to[i]
			}
		}
	}
}
