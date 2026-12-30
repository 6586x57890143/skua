package fair

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"net/http"
	"slices"
	"sync"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	xdraw "golang.org/x/image/draw"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/pixel"
)

// The winners' screen: their stall done up in front of the spire, the team
// cheering round it with their own profile pictures for faces, and
// fireworks over the lot.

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

// The champions' stall, in the middle of the screen: its opening from
// stallL to stallR, the counter's top and the ground it stands on.
const (
	stallL, stallR = 144, 240
	hem, counter   = 119, 170
	foot           = 212
	mid            = (stallL + stallR) / 2
)

// plot fills x0, y0 to x1, y1 of c with rgb.
func plot(c *pixel.Canvas, x0, y0, x1, y1 int, rgb uint32) {
	c.Fill(image.Rect(x0, y0, x1, y1), c.Dye(rgb))
}

const (
	gilt, giltLit, giltDark = 0xF2B33A, 0xFFF3C0, 0x9A5A1A
	carpet                  = 0xA82436
)

// champion is stall done up as the fair's winner at frame f: a crown over
// a wide awning, bunting out to both sides, candy striped posts, its emblem
// large in a warm front, a draped counter and presents piled round it.
func champion(c *pixel.Canvas, stall, f int) {
	st := stalls[stall]
	one, two := st.awning[0], st.awning[1]
	// Bunting from the crown out over the crowd, sagging, its flags in
	// turn the team's colours and gold.
	for _, side := range [2]int{-1, 1} {
		for i := range 132 {
			x, y := mid+side*(22+i), 74+i/2-i*(132-i)/330
			plot(c, x, y, x+1, y+1, soot)
			if i%12 == 6 {
				rgb := [3]uint32{one, gilt, two}[i/12%3]
				for d := range 8 {
					w := 4 - d/2
					plot(c, x-w, y+1+d, x+w+1, y+2+d, rgb)
				}
				plot(c, x-4, y+1, x+5, y+2, sunny(rgb))
			}
		}
	}
	// The front, lit from inside: gold rays turning behind the emblem.
	plot(c, stallL-8, hem-4, stallR+8, foot, soot)
	for y := hem; y < counter; y++ {
		for x := stallL; x < stallR; x++ {
			dx, dy := float64(x-mid), float64(y-(hem+counter)/2-2)
			ray := math.Sin(8*math.Atan2(dy, dx) + float64(f)*2*math.Pi/frames)
			v := int(48 - math.Hypot(dx, dy) + ray*7)
			tone := 0
			if (v+48)%16*16/16 > bayer[y%4][x%4] {
				tone++
			}
			tone += (v + 48) / 16
			plot(c, x, y, x+1, y+1, [7]uint32{0x5A2E16, 0x5A2E16, 0x7A4420, 0xA8642A, 0xD8954A, 0xF2C46A, 0xFFE6A0}[min(max(tone, 0), 6)])
		}
	}
	emblem(c, st.key, image.Pt(mid-24, hem+2), 3)
	// Posts, striped like candy.
	for _, x := range [2]int{stallL - 7, stallR} {
		for y := hem; y < foot; y++ {
			for d := range 7 {
				rgb := one
				if (y+d)/4%2 == 0 {
					rgb = two
				}
				if d == 0 {
					rgb = sunny(rgb)
				} else if d > 4 {
					rgb = shady(rgb)
				}
				plot(c, x+d, y, x+d+1, y+1, rgb)
			}
		}
	}
	// The counter: a gilt top, then cloth in folds with a gold fringe, and
	// what they are on a plaque.
	plot(c, stallL-12, counter-1, stallR+12, counter+6, soot)
	plot(c, stallL-11, counter, stallR+11, counter+2, giltLit)
	plot(c, stallL-11, counter+2, stallR+11, counter+5, gilt)
	for x := stallL - 8; x < stallR+8; x++ {
		rgb := [4]uint32{sunny(one), one, one, shady(one)}[(x/3)%4]
		plot(c, x, counter+6, x+1, foot-3, rgb)
		drop := 8 - abs((x-stallL+8)%16-8)
		plot(c, x, counter+6, x+1, counter+9+drop/2, two)
		plot(c, x, counter+9+drop/2, x+1, counter+11+drop/2, gilt)
	}
	const name = "champions"
	w := pixel.Bold.Width(name)
	plot(c, mid-w/2-7, foot-24, mid+w/2+7, foot-3, soot)
	plot(c, mid-w/2-6, foot-23, mid+w/2+6, foot-4, giltDark)
	plot(c, mid-w/2-5, foot-22, mid+w/2+5, foot-5, 0x2A1A14)
	c.Print(pixel.Bold, mid-w/2, foot-21, name, c.Dye(giltLit))
	// The awning, wide and deep, scalloped and edged in gold.
	for y := range 27 {
		in := 14 - y/2
		for x := stallL - 20 + in; x < stallR+20-in; x++ {
			rgb := [2]uint32{one, two}[((x-stallL+24)/8)%2]
			switch {
			case y < 3:
				rgb = sunny(rgb)
			case (x-stallL+24)%8 == 7 || y > 22:
				rgb = shady(rgb)
			}
			plot(c, x, 92+y, x+1, 93+y, rgb)
		}
		plot(c, stallL-21+in, 92+y, stallL-20+in, 93+y, soot)
		plot(c, stallR+20-in, 92+y, stallR+21-in, 93+y, soot)
	}
	for x := stallL - 19; x < stallR+19; x++ {
		k := (x - stallL + 24) % 8
		drop := [8]int{1, 3, 4, 5, 5, 4, 3, 1}[k]
		plot(c, x, hem, x+1, hem+drop, shady([2]uint32{one, two}[((x-stallL+24)/8)%2]))
		plot(c, x, hem+drop, x+1, hem+drop+1, gilt)
	}
	// Snow along the roof, deeper in the middle.
	for x := stallL - 6; x < stallR+6; x++ {
		top := 89 - (x*7/5)%3
		plot(c, x, top-1, x+1, top, soot)
		plot(c, x, top, x+1, 94, 0xE6ECF4)
		plot(c, x, 94, x+1, 95+(x*3/4)%2, 0xA9B8CC)
	}
	// Two strings of bulbs, chasing each other.
	for i := range 23 {
		lamp(c, stallL-17+i*6, hem+6+i%2, (i+f/2)%3 == 0)
	}
	for i := range 17 {
		lamp(c, stallL-1+i*6, 97+i%2, (i-f/2+frames)%3 == 0)
	}
	c.BigIcon("crown_ice", image.Pt(mid-16, 58), 2)
	for k, p := range [...]image.Point{{X: mid - 22, Y: 66}, {X: mid + 20, Y: 60}, {X: mid - 12, Y: 54}, {X: mid + 24, Y: 78}, {X: mid - 26, Y: 80}} {
		if (f/2+k)%3 == 0 { // the crown catching the light
			plot(c, p.X-2, p.Y, p.X+3, p.Y+1, giltLit)
			plot(c, p.X, p.Y-2, p.X+1, p.Y+3, giltLit)
			plot(c, p.X, p.Y, p.X+1, p.Y+1, 0xFFFFFF)
		}
	}
	// The carpet they came in on.
	for y := foot - 3; y < screenH; y++ {
		out := (y - foot + 3) * 2
		plot(c, stallL-6-out, y, stallR+6+out, y+1, gilt)
		plot(c, stallL-3-out, y, stallR+3+out, y+1, carpet)
	}
	// Presents, piled either side of the counter.
	for _, g := range [...]struct {
		x, y, w, h int
		box, bow   uint32
	}{
		{120, 198, 18, 14, one, gilt}, {124, 187, 12, 11, gilt, carpet}, {111, 203, 10, 9, two, one},
		{246, 196, 18, 16, two, one}, {249, 186, 11, 10, carpet, gilt}, {263, 202, 11, 10, one, gilt},
	} {
		parcelled(c, g.x, g.y, g.w, g.h, g.box, g.bow)
	}
}

// lamp is a bulb on the champions' stall, lit or glowing.
func lamp(c *pixel.Canvas, x, y int, lit bool) {
	if !lit {
		plot(c, x, y, x+3, y+3, gilt)
		plot(c, x, y, x+1, y+1, giltLit)
		return
	}
	plot(c, x-1, y, x+4, y+3, gilt)
	plot(c, x, y-1, x+3, y+4, gilt)
	plot(c, x, y, x+3, y+3, 0xFFFBEA)
}

// parcelled is a wrapped present with a bow on it.
func parcelled(c *pixel.Canvas, x, y, w, h int, box, bow uint32) {
	plot(c, x-1, y-1, x+w+1, y+h, soot)
	plot(c, x, y, x+w, y+h, box)
	plot(c, x, y, x+w, y+2, sunny(box))
	plot(c, x+w-2, y+2, x+w, y+h, shady(box))
	plot(c, x+w/2-1, y, x+w/2+1, y+h, bow)
	plot(c, x, y+h/2, x+w, y+h/2+1, bow)
	plot(c, x+w/2-4, y-3, x+w/2-1, y, bow)
	plot(c, x+w/2+1, y-3, x+w/2+4, y, bow)
}

// emblem is a team's emblem at scale, its top left at p.
func emblem(c *pixel.Canvas, key string, p image.Point, scale int) {
	const cells, clear = 16, 0xFF00FF
	small := pixel.New(cells, cells)
	bg := small.Dye(clear)
	small.Fill(small.Rect, bg)
	small.Emblem(key, image.Point{})
	for y := range cells {
		for x := range cells {
			if small.ColorIndexAt(x, y) != bg {
				at := p.Add(image.Pt(x, y).Mul(scale))
				r, g, b, _ := small.At(x, y).RGBA()
				plot(c, at.X, at.Y, at.X+scale, at.Y+scale, r>>8<<16|g>>8<<8|b>>8)
			}
		}
	}
}

const (
	// faceSide is how wide a face in the crowd is, and faceInks how many
	// colours it's told in: they all share one palette with the scene.
	faceSide, faceInks = 23, 8
	// headY is how far over its feet the middle of a head is.
	headY = 26
)

// crowdAt is where the crowd stands, by their feet, nearest the stall
// first: the front row, then those behind looking over it.
var crowdAt = [...]image.Point{
	{X: 98, Y: 214}, {X: 286, Y: 214}, {X: 70, Y: 214}, {X: 314, Y: 214}, {X: 42, Y: 214}, {X: 342, Y: 214}, {X: 14, Y: 214}, {X: 370, Y: 214},
	{X: 84, Y: 190}, {X: 300, Y: 190}, {X: 56, Y: 190}, {X: 328, Y: 190}, {X: 28, Y: 190}, {X: 356, Y: 190},
}

// faceOf is a profile picture as a face for the crowd: a few flat colours,
// cut round. A nil picture is a plain, happy face.
func faceOf(img image.Image) image.Image {
	out := image.NewNRGBA(image.Rect(0, 0, faceSide, faceSide))
	if img == nil {
		xdraw.Draw(out, out.Rect, image.NewUniform(color.NRGBA{0xE0, 0xB0, 0x90, 0xFF}), image.Point{}, xdraw.Src)
		dark := image.NewUniform(color.NRGBA{0x3A, 0x2A, 0x20, 0xFF})
		for _, r := range []image.Rectangle{image.Rect(0, 0, faceSide, 6), image.Rect(7, 9, 9, 12), image.Rect(14, 9, 16, 12), image.Rect(8, 16, 15, 18), image.Rect(7, 15, 8, 16), image.Rect(15, 15, 16, 16)} {
			xdraw.Draw(out, r, dark, image.Point{}, xdraw.Src)
		}
	} else {
		b := img.Bounds()
		side := min(b.Dx(), b.Dy())
		from := image.Rect(0, 0, side, side).Add(b.Min).Add(image.Pt((b.Dx()-side)/2, (b.Dy()-side)/2))
		// What's clear in a picture shows Discord's own dark behind it.
		xdraw.Draw(out, out.Rect, image.NewUniform(color.NRGBA{0x31, 0x33, 0x38, 0xFF}), image.Point{}, xdraw.Src)
		xdraw.CatmullRom.Scale(out, out.Rect, img, from, xdraw.Over, nil)
		px := make([]color.NRGBA, 0, faceSide*faceSide)
		for y := range faceSide {
			for x := range faceSide {
				px = append(px, out.NRGBAAt(x, y))
			}
		}
		pal := color.Palette{}
		for _, ink := range pixel.Quantise(px, faceInks) {
			pal = append(pal, ink)
		}
		for i, ink := range px {
			out.Set(i%faceSide, i/faceSide, pal.Convert(ink))
		}
	}
	const half = faceSide / 2
	for y := range faceSide {
		for x := range faceSide {
			if (x-half)*(x-half)+(y-half)*(y-half) > half*half+half/2 {
				out.SetNRGBA(x, y, color.NRGBA{})
			}
		}
	}
	return out
}

// fan is one of the crowd with their feet at p: their face over a coat and
// scarf in the team's colours and a little crown of ice on it, their arms
// up when they jump.
func fan(c *pixel.Canvas, p image.Point, face image.Image, coat, scarf uint32, up bool) {
	const half = faceSide / 2
	if up {
		p.Y -= 3
		for _, side := range [2]int{-1, 1} {
			for d := range 12 {
				x := p.X + side*(7+d/2)
				plot(c, x-2, p.Y-13-d, x+3, p.Y-12-d, soot)
				plot(c, x-1, p.Y-13-d, x+2, p.Y-12-d, coat)
			}
			x := p.X + side*13
			plot(c, x-2, p.Y-28, x+3, p.Y-24, soot)
			plot(c, x-1, p.Y-27, x+2, p.Y-24, scarf)
		}
	}
	plot(c, p.X-8, p.Y-17, p.X+9, p.Y-2, soot)
	plot(c, p.X-7, p.Y-16, p.X+8, p.Y-3, coat)
	plot(c, p.X+4, p.Y-16, p.X+8, p.Y-3, shady(coat))
	plot(c, p.X-6, p.Y-4, p.X-1, p.Y, 0x2A2A30)
	plot(c, p.X+2, p.Y-4, p.X+7, p.Y, 0x2A2A30)
	at := image.Pt(p.X, p.Y-headY)
	for y := -half - 1; y <= half+1; y++ {
		for x := -half - 1; x <= half+1; x++ {
			if x*x+y*y <= (half+1)*(half+1)+half/2 {
				plot(c, at.X+x, at.Y+y, at.X+x+1, at.Y+y+1, soot)
			}
		}
	}
	c.Picture(face, at.Sub(image.Pt(half, half)), 1)
	plot(c, p.X-7, p.Y-15, p.X+8, p.Y-12, scarf)
	plot(c, p.X+3, p.Y-12, p.X+6, p.Y-7, scarf)
	c.Picture(frostCrown(), image.Pt(p.X-7, at.Y-half-8), 1)
}

// frostGrid is a crown of ice small enough for a head: three spires, a
// frosted band and icicles over the brow, in the icons' inks.
var frostGrid = []string{
	"..k....k....k..",
	".kwk..kwk..kwk.",
	".kWk..kWk..kWk.",
	"kwWVkkwWVkkwWVk",
	"kWVVWkWVVWkVVUk",
	"kWVVVWwVVVVVVUk",
	"kwHwwHwwHwHwHwk",
	"kWkWkkWkWkkWkWk",
	".k.k..k.k..k.k.",
}

// frostCrown is frostGrid as a picture, clear round it.
var frostCrown = sync.OnceValue(func() image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, len(frostGrid[0]), len(frostGrid)))
	for y, row := range frostGrid {
		for x := range len(row) {
			if ink, ok := pixel.IconInks[row[x]]; ok {
				img.SetNRGBA(x, y, ink)
			}
		}
	}
	return img
})

// confetti falls over everything at frame f, its last frame meeting its
// first.
func confetti(c *pixel.Canvas, f int, inks ...uint32) {
	const fall = 48
	for i := range 90 {
		x, rgb := (i*83+17)%screenW, inks[i%len(inks)]
		y := 44 + (i*37%fall+f*fall/frames)%fall + i%4*(screenH-44)/4
		if (f/2+i)%2 == 0 { // turning as it falls
			plot(c, x, y, x+2, y+1, rgb)
		} else {
			plot(c, x, y, x+1, y+2, rgb)
		}
	}
}

// WinnerScreen is stall having won the fair, with the faces of those who
// won it round it, those who played most first; nil for a plain one.
func WinnerScreen(stall int, faces []image.Image) ([]byte, error) {
	if pixel.Draft.Load() {
		return pixel.Animate(nil, nil, screenScale) // the placeholder, before anything is drawn
	}
	if len(faces) == 0 {
		faces = make([]image.Image, 6)
	}
	faces = slices.Clone(faces[:min(len(faces), len(crowdAt))])
	for i, img := range faces {
		faces[i] = faceOf(img)
	}
	st := stalls[stall]
	scene := func(c *pixel.Canvas, f int) {
		for k := len(faces) - 1; k >= 0; k-- { // from the back
			fan(c, crowdAt[k], faces[k], st.awning[k/2%2], st.awning[1-k/2%2], (f/2+k)%2 == 0)
		}
		champion(c, stall, f)
		confetti(c, f, st.awning[0], gilt, st.awning[1], 0xFFFFFF)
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
		scene(base, f)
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
		scene(c, f-f%2) // every other frame only the sky moves, for a smaller file
		tab := "the " + st.name + " win"
		c.Tab(image.Rect(4, 2, 140, 40), "midwinter fair")
		c.Tab(image.Rect(screenW-12-len(tab)*8, 2, screenW-4, 40), tab)
		fs[f] = c
	}
	return pixel.Animate(fs, slices.Repeat([]int{beat}, len(fs)), screenScale)
}

// fetchAvatar is the picture at url, Discord's own CDN.
func fetchAvatar(ctx context.Context, url string) (image.Image, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fair: an avatar: %s", res.Status)
	}
	return png.Decode(io.LimitReader(res.Body, 1<<20))
}

// faces is the profile pictures of who played for stall, whoever played
// most nights first, as many as the crowd holds. One that won't load is
// nil, a plain face: the screen goes up without it.
func (m *Module) faces(ctx context.Context, s server, stall int) ([]image.Image, error) {
	r, _ := m.client()
	if r == nil {
		return nil, errBooting
	}
	placed, err := loadPlaced(ctx, m.db, s.id)
	if err != nil {
		return nil, err
	}
	played, err := nightsPlayed(ctx, m.db, s.id)
	if err != nil {
		return nil, err
	}
	var who []snowflake.ID
	for u, p := range placed {
		if p.stall == stall && !p.out && !p.gone && played[u] > 0 {
			who = append(who, u)
		}
	}
	slices.SortFunc(who, func(a, b snowflake.ID) int {
		return cmp.Or(played[b]-played[a], cmp.Compare(a, b))
	})
	ctx, cancel := context.WithTimeout(ctx, slow/2)
	defer cancel()
	var out []image.Image
	for _, u := range who {
		if len(out) == len(crowdAt) {
			break
		}
		mem, err := r.GetMember(s.id, u, rest.WithCtx(ctx))
		if status(err, 404) {
			continue
		}
		var img image.Image
		if err == nil {
			img, err = m.avatar(ctx, mem.EffectiveAvatarURL(discord.WithFormat(discord.FileFormatPNG), discord.WithSize(64)))
		}
		if err != nil {
			m.log.Warn("fair: a winner's picture", "guild", s.id, "err", err)
			img = nil
		}
		out = append(out, img)
	}
	return out, nil
}

// winnerPics is the winners' screens of won, a file each and a gallery of
// them all.
func (m *Module) winnerPics(ctx context.Context, s server, won []int) (discord.MediaGalleryComponent, []*discord.File, error) {
	var items []discord.MediaGalleryItem
	var files []*discord.File
	for _, i := range won {
		faces, err := m.faces(ctx, s, i)
		if err != nil {
			return discord.MediaGalleryComponent{}, nil, err
		}
		pic, err := WinnerScreen(i, faces)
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
	gallery, files, err := m.winnerPics(ctx, s, []int{stall})
	if err != nil {
		return err
	}
	return m.sendFile(ctx, s.id, s.teams[stall].channel, brand.Card(brand.ColorOK, Name, "you won",
		fmt.Sprintf("the **%s** won the midwinter fair with %s. the fireworks are for you", stalls[stall].name, lit(sum[stall])), gallery), files...)
}
