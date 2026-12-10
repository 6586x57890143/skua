package lovebird

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"strconv"
	"strings"

	"golang.org/x/image/draw"

	"github.com/6586x57890143/skua/internal/pixel"
)

// What happens on a picture. Anything that plays once opens on the picture
// it ends on, for a blink: that's what somebody whose Discord doesn't play
// moving pictures is left looking at, and it must never be a card they've
// already judged over the name of the next.
const (
	blink = 20      // ms; browsers stretch anything under this
	hold  = 600_000 // the last frame, where a client loops what it was told not to
)

// reel is a moving picture being made.
type reel struct {
	shots []*pixel.Canvas
	beats []int
}

func (r *reel) add(e *easel, beat int) {
	r.shots, r.beats = append(r.shots, e.Canvas), append(r.beats, beat)
}

// cut is r played loops times, 0 for ever, or only its first frame when
// still.
func (r *reel) cut(still bool, loops int) (drawing, error) {
	if film := pixel.Film(r.shots, r.beats, blow); !still && len(film) > 1 {
		raw, err := pixel.Reel(film, loops)
		return drawing{raw, "webp"}, err
	}
	raw, err := r.shots[0].PNG(blow)
	return drawing{raw, "png"}, err
}

// drawing is a finished picture and the kind of file it is.
type drawing struct {
	raw []byte
	ext string
}

// sitter is what a card shows of somebody.
type sitter struct {
	name string
	here string
	seed uint32 // their egg, from their random id
	// photos are the pixel art that stands in for each.
	photos []image.Image
	// guess and cuckoo are the eggs the viewer called and may know is
	// planted, -1 for neither.
	guess, cuckoo int
}

func seedOf(id profileID) uint32 {
	if len(id) < 4 {
		return 0
	}
	return binary.BigEndian.Uint32(id)
}

// sit is o as c's owner may see them. pixels is o's pixel art.
func sit(o *profile, c *card, pixels [][]byte) (sitter, error) {
	s := sitter{here: label(fors, o.For), seed: seedOf(o.id), guess: -1, cuckoo: -1}
	// The face has only ascii; a name that's mostly anything else is left
	// to the words under the picture rather than mangled.
	s.name = strconv.Itoa(o.Age)
	if n := pixel.Plain(o.Name); 2*len(n) >= len([]rune(o.Name)) {
		s.name = n + ", " + s.name
	}
	if c != nil && c.Clutch == o.Clutch {
		s.guess = c.Guess
		if c.Right {
			s.cuckoo = o.Cuckoo
		}
	}
	for _, raw := range pixels {
		img, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			return s, errors.New("lovebird: a hidden photo wouldn't open")
		}
		// Back to one pixel a cell.
		b := img.Bounds()
		n := max(min(b.Dx(), b.Dy())/cells, 1)
		small := image.NewRGBA(image.Rect(0, 0, b.Dx()/n, b.Dy()/n))
		for y := range small.Rect.Dy() {
			for x := range small.Rect.Dx() {
				small.Set(x, y, img.At(b.Min.X+x*n+n/2, b.Min.Y+y*n+n/2))
			}
		}
		s.photos = append(s.photos, small)
	}
	return s, nil
}

// A card, where it lies on the table, and where on it things go.
const cardWide, cardHigh = 320, 188

var (
	table0   = image.Pt((wide-cardWide)/2, 20)
	middle   = table0.Add(image.Pt(cardWide/2, cardHigh/2))
	portrait = image.Rect(8, 7, 140, 181)
)

// slotOf is where photo i goes on a card.
func slotOf(i int) image.Rectangle {
	if i == 0 {
		return portrait
	}
	x := 154 + (i-1)*52
	return image.Rect(x, 127, x+44, 181)
}

// crop is the middle of b in to's proportions, kept toward the top of a
// tall one, where a face is.
func crop(b, to image.Rectangle) image.Rectangle {
	if w := b.Dy() * to.Dx() / to.Dy(); w <= b.Dx() {
		x := b.Min.X + (b.Dx()-w)/2
		return image.Rect(x, b.Min.Y, x+max(w, 1), b.Max.Y)
	}
	h := max(b.Dx()*to.Dy()/to.Dx(), 1)
	y := b.Min.Y + (b.Dy()-h)/3
	return image.Rect(b.Min.X, y, b.Max.X, y+h)
}

// hang fills r with img.
func (e *easel) hang(img image.Image, r image.Rectangle) {
	from := crop(img.Bounds(), r)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(from.Min.X+(x-r.Min.X)*from.Dx()/r.Dx(), from.Min.Y+(y-r.Min.Y)*from.Dy()/r.Dy())).(color.NRGBA)
			e.dot(x, y, uint32(c.R)<<16|uint32(c.G)<<8|uint32(c.B))
		}
	}
}

// leafOf is a blank sheet w by h with its corners off, on clear.
func leafOf(w, h int) *easel {
	e := newEasel(w, h)
	e.box(e.Rect, 0xFF00FF)
	for y := range h {
		in := 0
		if d := min(y, h-1-y); d < 4 {
			in = []int{4, 2, 1, 1}[d]
		}
		e.box(image.Rect(in, y, w-in, y+1), plum)
		if y > 0 && y < h-1 {
			e.box(image.Rect(max(in, 1)+1-min(in, 1), y, w-max(in, 1)-1+min(in, 1), y+1), paper)
		}
	}
	for y := 3; y < h-3; y++ { // an outline all the way round
		e.dot(0, y, plum)
		e.dot(w-1, y, plum)
	}
	e.box(image.Rect(4, h-3, w-4, h-1), crease)
	return e
}

// sheet is s's card.
func (s sitter) sheet() *easel {
	e := leafOf(cardWide, cardHigh)
	e.box(portrait.Inset(-1), plum)
	if len(s.photos) > 0 {
		e.hang(s.photos[0], portrait)
	} else {
		s.stand(e, portrait)
	}
	x, room := 154, cardWide-154-10
	big := 2
	if pixel.Bold.Width(s.name)*2 > room {
		big = 1
	}
	y := 11
	e.words(pixel.Bold, x-2, y, pixel.Bold.Cut(s.name, room/big), big, plum, crease)
	y += 15*big + 3
	e.words(pixel.Light, x-1, y, "here for", 1, faint, paper)
	e.words(pixel.Regular, x-1, y+13, pixel.Regular.Cut(s.here, room), 1, cherry, petal)
	// The eggs, on a little straw.
	for i := range eggs {
		s.egg(e, s.eggAt(i), i, 0)
	}
	for i := 1; i < len(s.photos); i++ {
		e.box(slotOf(i).Inset(-1), plum)
		e.hang(s.photos[i], slotOf(i))
	}
	return e
}

// eggAt is where egg i stands on s's card.
func (s sitter) eggAt(i int) image.Point {
	if len(s.photos) < 2 {
		return image.Pt(154+22+i*52, 140)
	}
	return image.Pt(154+22+i*52, 100)
}

// egg sets one of the three down as far as s's viewer knows it.
func (s sitter) egg(e *easel, at image.Point, i int, turn float64) {
	for k := -17; k <= 17; k++ {
		h := mix(uint32(i), uint32(k+40))
		e.dot(at.X+k, at.Y+13+int(h%3), straw)
		e.dot(at.X+k, at.Y+14+int(h>>4%2), thatch)
	}
	if i == s.cuckoo {
		hatched(e, at)
		return
	}
	e.egg(at, 10, s.seed+uint32(i)*7, turn)
	if i == s.guess { // true after all
		tick(e, at.Add(image.Pt(10, 8)))
	}
}

func tick(e *easel, at image.Point) {
	e.paint(at, 8, false, part{oval(0, 0, 6, 6, 0), ramp{0x93B070, leaf, moss}})
	for _, p := range [][2]int{{-3, 0}, {-2, 1}, {-1, 2}, {0, 1}, {1, 0}, {2, -1}, {3, -2}} {
		e.box(image.Rect(at.X+p[0], at.Y+p[1]-1, at.X+p[0]+1, at.Y+p[1]+1), 0xFFFFFF)
	}
}

// hatched is the cuckoo's egg open and the cuckoo looking out of it, grey
// and barred and not at all sorry.
func hatched(e *easel, at image.Point) {
	grey := ramp{0xC3C9D2, 0x929AA8, 0x687082}
	e.paint(at, 24, false,
		part{oval(0, -5, 8, 8.5, 0), grey},
		part{limb(7, -5, 12, -3, 2.6, 0.8), horn},
	)
	e.box(image.Rect(at.X+2, at.Y-9, at.X+6, at.Y-5), 0xF2C14E)
	e.box(image.Rect(at.X+3, at.Y-8, at.X+5, at.Y-6), plum)
	half := oval(0, 0, 10.5, 12.5, 0)
	e.paint(at, 16, false, part{func(x, y float64) (bool, float64) {
		in, l := half(x, y)
		return in && y > 2+2*math.Abs(math.Mod(x+20, 5)-2.5)-2.5, l
	}, shells[0][0]})
	for _, d := range [][2]int{{-4, 6}, {1, 9}, {5, 6}} {
		e.box(image.Rect(at.X+d[0], at.Y+d[1], at.X+d[0]+2, at.Y+d[1]+1), 0xB98A62)
	}
}

// stand is who's there with no photo: their own egg in a nest.
func (s sitter) stand(e *easel, r image.Rectangle) {
	t := newEasel(r.Dx(), r.Dy())
	t.ink(0xFF00FF)
	t.sky(dusk, image.Pt(r.Dx()/2, r.Dy()*5/11), r.Dx()/3, 0xFBE3B6, 0xF6D3A4)
	at := image.Pt(r.Dx()/2, r.Dy()*3/4)
	rx := r.Dx() * 2 / 5
	t.bowl(at, rx, false)
	t.egg(at.Sub(image.Pt(0, rx/2)), float64(rx)*0.56, s.seed, 0.05)
	t.bowl(at, rx, true)
	e.stick(t, r.Min.Add(image.Pt(r.Dx()/2, r.Dy()/2)), 0, 1)
}

// felt is the table the deck lies on: today's count along the top, and the
// edges of left more cards under the one on show.
func felt(left int) *easel {
	e := newEasel(wide, high)
	e.box(e.Rect, 0x57334F)
	for y := range 8 {
		for x := range 12 {
			e.heart(image.Pt(x*36+y%2*18, 12+y*28), 9, ramp{0x613A57, 0x613A57, 0x613A57}, false)
		}
	}
	for i := range perDay {
		at := image.Pt(wide/2-(perDay-1)*8+i*16, 10)
		switch now := perDay - left - 1; {
		case i < now:
			e.heart(at, 7, ramp{faint, faint, faint}, false)
		case i == now:
			e.heart(at, 11, red, true)
		default:
			e.heart(at, 9, ramp{0x7E4D68, 0x7E4D68, 0x7E4D68}, false)
		}
	}
	for i := min(left, 2); i > 0; i-- {
		r := image.Rect(table0.X+i*5, table0.Y+cardHigh-8, table0.X+cardWide-i*5, table0.Y+cardHigh+i*3)
		e.box(r, plum)
		e.box(image.Rect(r.Min.X+1, r.Min.Y, r.Max.X-1, r.Max.Y-1), []uint32{0, crease, 0xBDA291}[i])
	}
	return e
}

// stamp is what a verdict leaves on a card.
func stamp(verdict string) *easel {
	word, c := "liked", uint32(0x4F8A52)
	if verdict == passed {
		word, c = "passed", 0xB23B3B
	}
	w := pixel.Bold.Width(word)*3 + 22
	e := newEasel(w, 50)
	e.box(e.Rect, 0xFF00FF)
	for i := range 4 {
		e.Outline(e.Rect.Inset(i), e.ink(c))
	}
	for y := 4; y < 46; y++ {
		e.box(image.Rect(4, y, w-4, y+1), paper)
	}
	e.words(pixel.Bold, 8, 3, word, 3, c, c)
	return e
}

// leaving is a card that was just judged.
type leaving struct {
	sitter
	verdict string
}

// fly throws l's card off over table, a liked one right and a passed one
// left, after its stamp comes down. lift is how far the one under has come
// up, 0 to 1, for whoever draws it.
func (l leaving) fly(r *reel, under func(lift float64) *easel) {
	way := 1.0
	if l.verdict == passed {
		way = -1
	}
	sheet, mark := l.sheet(), stamp(l.verdict)
	at := image.Pt(cardWide/2+int(-way*62), 52)
	for _, s := range []float64{1.7, 1.25, 0.95, 1} {
		top, e := sheet.copy(), under(0)
		top.stick(mark, at, -way*0.21, s)
		e.stick(top, middle, 0, 1)
		beat := 45
		if s == 1 {
			beat = 190 // long enough to read
			sheet = top
		}
		r.add(e, beat)
	}
	const steps = 9
	for i := 1; i <= steps; i++ {
		t := float64(i) / steps
		gone := t * t * (1.25 - 0.25*t)
		e := under(1 - (1-t)*(1-t))
		e.stick(sheet, middle.Add(image.Pt(int(way*gone*390), int(-26*math.Sin(t*2)+gone*34))), way*gone*0.5, 1)
		if l.verdict == liked { // a few hearts go after it
			for k := range 7 {
				h := mix(9, uint32(k))
				if a := t - float64(k)*0.07; a > 0 {
					e.heart(image.Pt(90+k*34+int(a*70), 170-int(a*130)-int(h%40)), 7+float64(h>>8%8), red, true)
				}
			}
		}
		r.add(e, 40)
	}
}

// face is a card on the table, settled.
func face(s *easel, left int) *easel {
	e := felt(left)
	e.stick(s, middle, 0, 1)
	return e
}

// How a card arrives.
const (
	fromDeck  = iota // up off the deck
	fromBeak         // dropped by skua
	fromShake        // it was there already, and the guess was wrong
	fromGuess        // it was there already, and the guess was right
	fromHere         // nothing happened
)

// deal is s on top of the deck, after whoever was there has gone.
func deal(s sitter, out *leaving, how, left int, still bool) (drawing, error) {
	var r reel
	top := s.sheet()
	last := face(top, left)
	r.add(last, blink)
	on := func(at image.Point, turn, scale float64) *easel {
		e := felt(left)
		e.stick(top, middle.Add(at), turn, scale)
		return e
	}
	switch {
	case still || how == fromHere && out == nil:
		return r.cut(true, 1)
	case out != nil:
		out.fly(&r, func(lift float64) *easel { return on(image.Pt(0, int(6*(1-lift))), 0, 0.93+0.07*lift) })
	case how == fromShake:
		for _, dx := range []int{-9, 8, -7, 5, -3, 1} {
			r.add(on(image.Pt(dx, 0), float64(dx)/400, 1), 50)
		}
	case how == fromBeak:
		const steps = 14
		for i := range steps {
			t := float64(i) / (steps - 1)
			e := felt(left)
			if drop := (t - 0.42) / 0.4; drop > 0 {
				drop = min(drop, 1)
				e.stick(top, middle.Add(image.Pt(0, int(-200*(1-drop*drop)))), 0.22*(1-drop), 1)
			}
			thief(e, image.Pt(int(-70+t*540), 40+int(26*math.Sin(t*math.Pi))), i%4)
			r.add(e, 55)
		}
		for _, dy := range []int{-7, -9, -5, 0} {
			r.add(on(image.Pt(0, dy), 0, 1), 40)
		}
	default:
		for _, p := range [][2]float64{{210, 0.16}, {140, 0.11}, {82, 0.07}, {38, 0.03}, {8, 0.01}, {-7, -0.012}, {-9, -0.01}, {-4, 0}} {
			r.add(on(image.Pt(0, int(p[0])), p[1], 1), 40)
		}
	}
	r.add(last, hold)
	return r.cut(false, 1)
}

// thief is skua crossing with her wings at beat.
func thief(e *easel, at image.Point, beat int) {
	up := []float64{-26, -10, 14, -8}[beat]
	dark := ramp{0x8A6A50, 0x5F4638, 0x3E2D28}
	far := ramp{0x5F4638, 0x4A362E, 0x33251F}
	e.paint(at, 60, false,
		part{limb(2, -2, -20, up*0.9-4, 6, 3), far},
		part{limb(-16, 3, -34, 5, 6, 3), dark},
		part{oval(0, 0, 21, 10, 0.05), dark},
		part{oval(21, -5, 9, 8, 0), dark},
		part{limb(28, -5, 37, -2, 3, 1.4), ramp{0x6A6A70, 0x46464E, 0x2E2E36}},
		part{limb(4, -2, -6, up, 8, 6), dark},
		part{limb(-6, up, -22, up*1.5, 6, 2), dark},
		part{oval(-8, up, 5, 3, 0.4), ramp{0xFFF6E8, 0xEFE3D2, 0xCFBFAE}},
	)
	e.box(image.Rect(at.X+22, at.Y-8, at.X+25, at.Y-5), 0xFFF8EC)
	e.box(image.Rect(at.X+23, at.Y-8, at.X+25, at.Y-6), plum)
}

// reveal is a right guess: the cuckoo's egg rocks and opens, then s's
// photos come clear in their places. clear is the photos themselves, and
// the only way a true colour picture gets on a card. Still, it's how the
// card looks from then on.
func reveal(s sitter, clear [][]byte, left int, still bool) (drawing, error) {
	before := s
	before.cuckoo, before.guess = -1, -1
	open := face(s.sheet(), left)
	photos := make([]*image.RGBA, len(clear))
	for i, raw := range clear {
		img, err := jpeg.Decode(bytes.NewReader(raw))
		if err != nil {
			return drawing{}, errors.New("lovebird: a photo wouldn't open")
		}
		r := slotOf(i).Add(table0)
		out := image.NewRGBA(image.Rectangle{r.Min.Mul(blow), r.Max.Mul(blow)})
		draw.ApproxBiLinear.Scale(out, out.Rect, img, crop(img.Bounds(), out.Rect), draw.Src, nil)
		photos[i] = out
	}
	if still {
		whole := image.NewRGBA(image.Rect(0, 0, wide*blow, high*blow))
		draw.Draw(whole, whole.Rect, open.Crisp(open.Rect, blow), image.Point{}, draw.Src)
		for _, p := range photos {
			draw.Draw(whole, p.Rect, p, p.Rect.Min, draw.Src)
		}
		if len(photos) == 0 {
			raw, err := open.PNG(blow)
			return drawing{raw, "png"}, err
		}
		var buf bytes.Buffer
		err := jpeg.Encode(&buf, whole, &jpeg.Options{Quality: 90})
		return drawing{buf.Bytes(), "jpg"}, err
	}
	var r reel
	shut := before.sheet()
	egg := s.eggAt(s.cuckoo)
	nudge := func(turn float64, crack int) *easel {
		top := shut.copy()
		top.box(image.Rect(egg.X-17, egg.Y-17, egg.X+18, egg.Y+17), paper)
		before.egg(top, egg, s.cuckoo, turn)
		for k := range crack {
			top.dot(egg.X-crack/2+k, egg.Y-1+[]int{0, -2, 0, 2}[k%4], plum)
			top.dot(egg.X-crack/2+k, egg.Y+[]int{0, -2, 0, 2}[k%4], plum)
		}
		return face(top, left)
	}
	for i, t := range []float64{0, -0.2, 0.2, -0.25, 0.25, -0.15, 0} {
		r.add(nudge(t, i*3), []int{260, 70, 70, 70, 70, 90, 160}[i])
	}
	for i := 1; i <= 4; i++ { // a burst of shell
		e := open.copy()
		for k := range 10 {
			sin, cos := math.Sincos(float64(k) * math.Pi / 5)
			d := float64(8 + i*6)
			at := table0.Add(egg).Add(image.Pt(int(cos*d), int(sin*d)))
			e.box(image.Rect(at.X, at.Y, at.X+4-i/2, at.Y+4-i/2), []uint32{hay, paper}[k%2])
		}
		r.add(e, 60)
	}
	r.add(open, 240)
	film := pixel.Film(r.shots, r.beats, blow)
	for _, n := range []int{11, 6, 3, 2} { // pixels a cell, in fewer and fewer
		for _, p := range photos {
			film = append(film, pixel.Frame{Image: coarse(p, n*blow/2), Beat: 130 / len(photos)})
		}
	}
	for _, p := range photos {
		film = append(film, pixel.Frame{Image: p, Beat: 40})
	}
	film[len(film)-1].Beat = hold
	raw, err := pixel.Reel(film, 1)
	return drawing{raw, "webp"}, err
}

// coarse is img in squares n pixels wide.
func coarse(img *image.RGBA, n int) *image.RGBA {
	w, h := (img.Rect.Dx()+n-1)/n, (img.Rect.Dy()+n-1)/n
	small := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.ApproxBiLinear.Scale(small, small.Rect, img, img.Rect, draw.Src, nil)
	out := image.NewRGBA(img.Rect)
	draw.NearestNeighbor.Scale(out, image.Rectangle{img.Rect.Min, img.Rect.Min.Add(image.Pt(w*n, h*n))}, small, small.Rect, draw.Src, nil)
	return out
}

// snapshot is one of two people on the match picture: their first photo on
// the grid, or their egg.
func snapshot(p *profile, photos [][]byte) (*easel, error) {
	e := leafOf(92, 112)
	r := image.Rect(6, 6, 86, 92)
	e.box(r.Inset(-1), plum)
	if len(photos) == 0 {
		sitter{seed: seedOf(p.id)}.stand(e, r)
	} else {
		img, err := jpeg.Decode(bytes.NewReader(photos[0]))
		if err != nil {
			return nil, errors.New("lovebird: a photo wouldn't open")
		}
		mid := image.NewRGBA(image.Rect(0, 0, r.Dx()*2, r.Dy()*2))
		draw.ApproxBiLinear.Scale(mid, mid.Rect, img, crop(img.Bounds(), r), draw.Src, nil)
		e.hang(pixel.Rebuild(mid, mid.Rect, r.Dx(), r.Dy(), 40), r)
	}
	name := pixel.Light.Cut(strings.TrimSpace(pixel.Plain(p.Name)), 80)
	e.words(pixel.Light, 45-pixel.Light.Width(name)/2, 92, name, 1, plum, paper)
	return e, nil
}

// match is the two of them coming together: the cards land against each
// other, a heart goes up between them and beats a while.
func match(mine, theirs *easel, still bool) (drawing, error) {
	ground := newEasel(wide, high)
	mid := image.Pt(wide/2, 118)
	for y := range high { // rays
		for x := range wide {
			a := math.Atan2(float64(y-mid.Y), float64(x-mid.X))
			c := uint32(0xA85A70)
			if int(math.Floor(a*9/math.Pi+18))%2 == 0 {
				c = 0xB96C7E
			}
			ground.dot(x, y, c)
		}
	}
	title := newEasel(pixel.Bold.Width("it's a match")+6, 20)
	title.ink(0xFF00FF)
	title.PrintOn(pixel.Bold, 2, 2, "it's a match", title.ink(0xFFF6E8), title.ink(plum))
	type scene struct {
		apart, turn float64 // the cards
		heart       float64
		title       float64
		burst       float64 // 0 to 1
		hop         float64
		shut        bool
	}
	shoot := func(s scene) *easel {
		e := ground.copy()
		for side, sheet := range []*easel{mine, theirs} {
			way := float64(side*2 - 1)
			e.stick(sheet, image.Pt(mid.X+int(way*(50+s.apart)), mid.Y+8), way*(0.1+s.turn), 1)
		}
		e.bird(image.Pt(52, 206-int(s.hop)), peach, pose{flap: s.hop / 14, shut: s.shut})
		e.bird(image.Pt(wide-52, 206-int(s.hop)), blue, pose{flap: s.hop / 14, shut: s.shut, flip: true})
		if s.burst > 0 && s.burst < 1 {
			for k := range 26 {
				h := mix(31, uint32(k))
				sin, cos := math.Sincos(float64(k) * 2 * math.Pi / 26)
				d := (90 + float64(h%110)) * (1 - (1-s.burst)*(1-s.burst))
				at := image.Pt(mid.X+int(cos*d*1.2), mid.Y+int(sin*d+46*s.burst*s.burst))
				if k%3 == 0 {
					e.box(image.Rect(at.X, at.Y, at.X+4, at.Y+3), []uint32{hay, petal, 0xA9CDCB}[h>>9%3])
				} else {
					e.heart(at, (7+float64(h>>12%9))*(1.1-s.burst*0.6), []ramp{red, {petal, blush, rose}}[k%2], true)
				}
			}
		}
		if s.heart > 0 {
			e.heart(mid.Add(image.Pt(0, 6)), s.heart, red, true)
		}
		if s.title > 0 {
			e.stick(title, image.Pt(mid.X, 26), 0, s.title)
		}
		return e
	}
	rest := scene{heart: 42, title: 2.5}
	var r reel
	last := shoot(rest)
	r.add(last, blink)
	if still {
		return r.cut(true, 1)
	}
	r.add(shoot(scene{apart: 250}), 120)
	for _, p := range [][2]float64{{190, 0.3}, {130, 0.22}, {76, 0.14}, {32, 0.06}, {-9, -0.05}, {-12, -0.06}, {-5, -0.02}} {
		r.add(shoot(scene{apart: p[0], turn: p[1]}), 45)
	}
	for i, h := range []float64{14, 36, 54, 50, 38, 40, 44, 42, 42, 42, 42, 42} {
		t := float64(i) / 11
		r.add(shoot(scene{heart: h, title: []float64{0, 0.8, 2, 3, 2.8, 2.4, 2.5, 2.5, 2.5, 2.5, 2.5, 2.5}[i], burst: 0.02 + t*0.98, hop: 14 * math.Abs(math.Sin(t*math.Pi*2))}), 50)
	}
	r.add(last, 500)
	pulse := []*easel{shoot(scene{heart: 47, title: 2.5}), shoot(scene{heart: 44, title: 2.5}), shoot(scene{heart: 46, title: 2.5, shut: true})}
	for range 10 {
		r.add(pulse[0], 90)
		r.add(pulse[1], 90)
		r.add(pulse[2], 90)
		r.add(last, 630)
	}
	r.add(pulse[1], 90)
	r.add(last, hold)
	return r.cut(false, 1)
}
