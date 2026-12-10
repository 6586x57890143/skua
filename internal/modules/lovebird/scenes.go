package lovebird

import (
	"fmt"
	"image"
	"math"

	"github.com/6586x57890143/skua/internal/pixel"
)

// The scenes are lovebird's rooms. Each is a still painting with a few
// things alive in it that come round together, loop frames of beat
// milliseconds. Nobody's data is in one, so each is drawn once and kept.
const (
	loop = 24
	beat = 125
)

// A perch is what's on the bough when there's no card to show.
const (
	together = "together" // something hatched
	apart    = "apart"    // two who haven't said hello
	alone    = "alone"
	asleep   = "asleep" // closed, or nobody left today
)

// wave goes from -1 to 1 and back times a loop.
func wave(f, times int, phase float64) float64 {
	return math.Sin((float64(f*times)/loop + phase) * 2 * math.Pi)
}

// blinks is whether a bird's eyes are shut: twice a loop, not evenly.
func blinks(f, from int) bool { f = (f + from) % loop; return f == 4 || f == 17 }

// petals come down on the wind. Each follows the one before it a loop
// later, so a slow fall still comes round.
func petals(e *easel, f int) {
	const each = 4
	for k := range uint32(7) {
		h := mix(5, k)
		for n := range each {
			t := (float64(f+n*loop) + float64(h%loop)) / (each * loop)
			t -= math.Floor(t)
			x := float64(h>>8%wide) + 90*t + 9*math.Sin(t*14+float64(k))
			y := -8 + t*(high+16)
			at := image.Pt(int(x)%wide, int(y))
			if math.Sin(t*30+float64(k)) > 0 {
				e.box(image.Rect(at.X, at.Y, at.X+3, at.Y+2), petal)
			} else {
				e.box(image.Rect(at.X, at.Y, at.X+2, at.Y+3), blush)
			}
		}
	}
}

// lovely is hearts going up from at.
func lovely(e *easel, at image.Point, f int) {
	for n := range 3 {
		t := float64((f+n*loop/3)%loop) / loop
		size := 13 * math.Sin(math.Pi*min(t*1.3+0.12, 1))
		if size > 3 {
			e.heart(at.Add(image.Pt(int(7*math.Sin(t*6+float64(n)*2)), -int(t*62))), size, red, true)
		}
	}
}

func day0() *easel {
	e := newEasel(wide, high)
	e.sky(dusk, image.Pt(192, 112), 46, 0xFBE3B6, 0xF6D3A4)
	e.hills(0x8A5268, 0x5E3A54)
	return e
}

// perchBase is the painting behind kind, and perchAt it at frame f.
func perchBase(kind string) *easel {
	if kind != asleep {
		e := day0()
		e.bough(150)
		return e
	}
	e := newEasel(wide, high)
	e.sky(night, image.Pt(292, 52), 22, 0xF3EAD0, 0x6A658C)
	e.box(image.Rect(284, 44, 289, 48), 0xDDD2B8)
	e.box(image.Rect(296, 56, 303, 61), 0xDDD2B8)
	for k := range uint32(34) { // stars, which stay put
		h := mix(3, k)
		x, y := int(h%wide), int(h>>10%120)
		if (x-292)*(x-292)+(y-52)*(y-52) > 40*40 {
			e.dot(x, y, []uint32{0xC9C3DE, 0x8D88B4}[h>>20%2])
		}
	}
	e.hills(0x24264A, 0x191A36)
	e.bough(150)
	return e
}

func perchAt(base *easel, kind string, f int) *easel {
	e := base.copy()
	puff := 0.5 + 0.5*wave(f, 2, 0)
	lean := func(from int) float64 { // a look over, and back
		t := float64((f+loop-from)%loop) / 9
		if t > 1 {
			return 0
		}
		return 4 * math.Sin(t*math.Pi)
	}
	switch kind {
	case together:
		sway := 1.5 * wave(f, 1, 0)
		e.bird(image.Pt(173, 152), peach, pose{puff: puff, lean: 2 + sway, shut: blinks(f, 0)})
		e.bird(image.Pt(213, 152), blue, pose{puff: 1 - puff, lean: 2 - sway, shut: blinks(f, 9), flip: true})
		lovely(e, image.Pt(193, 100), f)
	case apart:
		e.bird(image.Pt(126, 152), peach, pose{puff: puff, lean: lean(2), shut: blinks(f, 0)})
		e.bird(image.Pt(262, 152), blue, pose{puff: 1 - puff, lean: lean(13), shut: blinks(f, 9), flip: true})
	case alone:
		e.bird(image.Pt(192, 152), peach, pose{puff: puff, lean: lean(3), nod: lean(14), shut: blinks(f, 0)})
	case asleep:
		breath := 1 + wave(f, 1, 0)
		e.bird(image.Pt(186, 152), blue, pose{puff: breath, nod: 5, shut: true})
		for n := range 3 {
			t := float64((f+n*loop/3)%loop) / loop
			size := 1.0
			if t > 0.5 {
				size = 2
			}
			e.words(pixel.Light, 208+int(t*34), 96-int(t*44), "z", int(size), 0xB9B3D6, 0x2E3054)
		}
		return e
	}
	petals(e, f)
	return e
}

func perch(kind string, still bool) (drawing, error) {
	var r reel
	base := perchBase(kind)
	for f := range loop {
		r.add(perchAt(base, kind, f), beat)
		if still {
			break
		}
	}
	return r.cut(still, 0)
}

// dusted is the bough once l's card has gone and there's nobody under it.
func (l leaving) dusted(still bool) (drawing, error) {
	var r reel
	base := perchBase(asleep)
	first := perchAt(base, asleep, 0)
	r.add(first, blink)
	if still {
		return r.cut(true, 1)
	}
	l.fly(&r, func(float64) *easel { return first.copy() })
	sleep := make([]*easel, loop)
	for f := range sleep {
		sleep[f] = perchAt(base, asleep, f)
	}
	for range 5 {
		for _, e := range sleep {
			r.add(e, beat)
		}
	}
	r.add(first, hold)
	return r.cut(false, 1)
}

// build is how far somebody's nest has come, all its picture shows.
type build struct {
	named   bool
	answers int
	laid    bool
	photos  int
	waiting bool // for a moderator to check them
	open    bool
}

func (b build) key() string { return fmt.Sprintf("nest %+v", b) }

// draw is the nest as it stands: wider with each answer, a bird in it once
// it's somebody's, eggs, photos on a line, and a lantern lit while it's open.
func (b build) draw(still bool) (drawing, error) {
	base := day0()
	line := func(x int) int { return 22 + int(13*math.Sin(float64(x)/wide*math.Pi)) }
	for x := range wide {
		base.dot(x, line(x), 0xE6C8B4)
	}
	base.bough(158)
	at, rx := image.Pt(192, 136), 42+b.answers*8
	prints := make([]*easel, b.photos)
	for i := range prints {
		p := leafOf(38, 46)
		r := image.Rect(4, 4, 34, 36)
		if b.waiting {
			p.box(r, 0xB9A6A2)
			p.words(pixel.Bold, 14, 11, "?", 1, paper, faint)
		} else {
			p.box(r, []uint32{0xA9CDCB, 0xE9B0A4, 0xBFCB94, 0xBFAED8}[i])
			p.heart(image.Pt(19, 20), 15, red, true)
		}
		p.box(image.Rect(17, 0, 21, 6), straw)
		prints[i] = p
	}
	var r reel
	for f := range loop {
		e := base.copy()
		for i, p := range prints {
			x := []int{62, 316, 112, 266}[i]
			e.stick(p, image.Pt(x, line(x)+22), 0.07*wave(f, 1, float64(i)/4), 1)
		}
		e.bowl(at, rx, false)
		if b.named {
			e.bird(image.Pt(at.X-6, at.Y+17), peach, pose{puff: 0.5 + 0.5*wave(f, 2, 0), lean: 1.5 + 1.5*wave(f, 1, 0.2), shut: blinks(f, 0)})
		}
		if b.laid {
			for i := range eggs {
				turn := 0.0
				if i == 2 {
					turn = 0.12 * wave(f, 3, 0) // one of them is up to something
				}
				e.egg(image.Pt(at.X-24+i*24, at.Y+3+i%2*2), 9, uint32(i+1)*7+1, turn)
			}
		}
		e.bowl(at, rx, true)
		e.box(image.Rect(358, line(358), 359, 92), 0xC99F92)
		lantern(e, image.Pt(358, 106), b.open, f)
		petals(e, f)
		r.add(e, beat)
		if still {
			break
		}
	}
	return r.cut(still, 0)
}

func lantern(e *easel, at image.Point, lit bool, f int) {
	glass := ramp{0x8A8390, 0x6A6472, 0x4C4656}
	if lit {
		glass = ramp{0xFFF6CE, 0xFFE08A, 0xF2B24E}
		r := 21 + int(1.5*wave(f, 2, 0))
		for y := -r; y <= r; y++ {
			for x := -r; x <= r; x++ {
				if x*x+y*y <= r*r && (x+y)&1 == 0 {
					e.dot(at.X+x, at.Y+y, 0xF7CF8C)
				}
			}
		}
	}
	iron := ramp{0x6B5560, 0x4A3844, plum}
	e.paint(at, 18, false,
		part{limb(0, -16, 0, -10, 0.8, 0.8), iron},
		part{oval(0, 0, 7, 9, 0), glass},
		part{limb(-5, -9, 5, -9, 1.6, 1.6), iron}, part{limb(-5, 9, 5, 9, 1.6, 1.6), iron},
	)
}
