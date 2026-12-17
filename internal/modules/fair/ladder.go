package fair

import (
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"fmt"
	"image"
	"image/png"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/guard"
	"github.com/6586x57890143/skua/internal/pixel"
)

// standing is one stall on the ladder.
type standing struct{ stall, lights, place int }

// standings is every stall, most lights first, with standard places: level
// stalls share one.
func standings(sum [Stalls]int) []standing {
	out := make([]standing, Stalls)
	for i, n := range sum {
		out[i] = standing{stall: i, lights: n}
	}
	slices.SortStableFunc(out, func(a, b standing) int { return cmp.Compare(b.lights, a.lights) })
	for i := range out {
		out[i].place = i + 1
		if i > 0 && out[i].lights == out[i-1].lights {
			out[i].place = out[i-1].place
		}
	}
	return out
}

func ordinal(n int) string {
	switch n {
	case 1:
		return "1st"
	case 2:
		return "2nd"
	case 3:
		return "3rd"
	}
	return strconv.Itoa(n) + "th"
}

// The ladder's screen: the pot square at night in the snow, the nine
// stalls on its cobbles with the shuttered one among them, and under them
// a window with how they stand.

const (
	screenW, screenH = 384, 216
	screenScale      = 3
	sceneH           = 122
	// slot is a stall's width with the gap after it; ground the row its
	// feet stand on.
	slot, ground = 38, 119
	// shutter is the slot the tenth stall stands in.
	shutter = 5
	frames  = 12
	beat    = 200
	bulbs   = 11
	// snowTop is the row the snow falls from, under the tabs: each frame
	// is sent as the box that moved, so a lower sky is a smaller picture.
	snowTop = 18
)

// squarePNG is the pot square at night, pp's painting.
//
//go:embed square.png
var squarePNG []byte

var square = sync.OnceValue(func() image.Image {
	img, err := png.Decode(bytes.NewReader(squarePNG))
	if err != nil {
		panic("fair: the square won't decode: " + err.Error())
	}
	return img
})

// LadderScreen is the ladder as a moving picture; tab is the night.
func LadderScreen(sum [Stalls]int, tab string) ([]byte, error) {
	fs := ladderFrames(sum, tab)
	return pixel.Animate(fs, slices.Repeat([]int{beat}, len(fs)), screenScale)
}

func ladderFrames(sum [Stalls]int, tab string) []*pixel.Canvas {
	base := pixel.New(screenW, screenH)
	base.Picture(square(), image.Point{}, 1)
	most := slices.Max(sum[:])
	for i := range Stalls {
		drawStall(base, at(i), stalls[i], bright(sum[i], most))
	}
	drawShutter(base, shutter)
	board(base, standings(sum))
	out := make([]*pixel.Canvas, frames)
	for f := range out {
		c := base.Copy()
		for i := range Stalls {
			drawBulbs(c, at(i), bright(sum[i], most), f)
		}
		snow(c, f)
		c.Tab(image.Rect(4, 2, 140, 40), "midwinter fair")
		c.Tab(image.Rect(screenW-12-len(tab)*8, 2, screenW-4, 40), tab)
		out[f] = c
	}
	return out
}

// at is the slot stall i stands in, round the shuttered one.
func at(i int) int {
	if i >= shutter {
		return i + 1
	}
	return i
}

// bright is how many of a stall's bulbs are lit: the leader's all, the
// rest by how near it they are, and at least one for any light at all.
func bright(n, most int) int {
	if n <= 0 || most <= 0 {
		return 0
	}
	return max(1, n*bulbs/most)
}

// cell is the rectangle x0, y0 to x1, y1 of the 34 by 40 cells the stall
// in slot s stands on.
func cell(s, x0, y0, x1, y1 int) image.Rectangle {
	return image.Rect(x0, y0, x1, y1).Add(image.Pt(3+s*slot, ground-40))
}

// drawStall is a stall with its awning in the team's two colours, snow on
// it, what it sells hung in its front, and the inside as warm as its
// lights.
func drawStall(c *pixel.Canvas, s int, st stall, lit int) {
	glow := float64(lit) / bulbs
	fill := func(x0, y0, x1, y1 int, rgb uint32) { c.Fill(cell(s, x0, y0, x1, y1), c.Dye(rgb)) }
	fill(1, 13, 33, 40, 0x14100E)
	fill(4, 14, 30, 31, mix(0x1A1614, 0xC98A3A, glow*0.85))
	// Posts, the counter and its planks.
	fill(2, 13, 4, 40, 0x4A3424)
	fill(30, 13, 32, 40, 0x4A3424)
	fill(1, 31, 33, 33, mix(0x8A6440, 0xE0B070, glow*0.6))
	fill(3, 34, 31, 39, 0x6B4A2E)
	for x := 9; x < 31; x += 6 {
		fill(x, 34, x+1, 39, 0x4A3424)
	}
	c.Emblem(st.key, cell(s, 9, 15, 25, 31).Min)
	// The awning: stripes falling from a narrow ridge, scalloped.
	for y := range 9 {
		in := 4 - y/2
		dark := 0.22
		if y > 6 {
			dark = 0.4
		}
		for x := in; x < 34-in; x++ {
			fill(x, 3+y, x+1, 4+y, mix(st.awning[(x/4)%2], 0x0C1222, dark))
		}
	}
	for x := range 34 {
		if x%4 != 3 {
			fill(x, 12, x+1, 13, mix(st.awning[(x/4)%2], 0x0C1222, 0.5))
		}
	}
	drift(c, s, 4, 30)
}

// drift is the snow lying on a roof from x0 to x1.
func drift(c *pixel.Canvas, s, x0, x1 int) {
	for x := x0; x < x1; x++ {
		c.Fill(cell(s, x, 2-(x*7/5)%2, x+1, 4), c.Dye(0xE6ECF4))
		c.Fill(cell(s, x, 4, x+1, 5), c.Dye(0xA9B8CC))
	}
}

// drawShutter is the tenth stall, boarded up and dark.
func drawShutter(c *pixel.Canvas, s int) {
	c.Fill(cell(s, 1, 5, 33, 40), c.Dye(0x14100E))
	c.Fill(cell(s, 3, 6, 31, 39), c.Dye(0x343A44))
	for y := 11; y < 39; y += 6 {
		c.Fill(cell(s, 3, y, 31, y+1), c.Dye(0x23272F))
	}
	for i := range 24 { // a board nailed across it
		c.Fill(cell(s, 5+i, 30-i*2/3, 6+i, 33-i*2/3), c.Dye(0x4C4238))
	}
	drift(c, s, 2, 32)
}

// drawBulbs is the string along a stall's awning at frame f: those lit
// glow a little brighter in a slow wave along it, and never go out.
func drawBulbs(c *pixel.Canvas, s, lit, f int) {
	for b := range bulbs {
		rgb := uint32(0x3A3A40)
		if b < lit {
			wave := 0.5 + 0.5*math.Sin(2*math.Pi*(float64(f)/frames-float64(b)/bulbs))
			rgb = mix(0xF2B33A, 0xFFF3C0, math.Round(wave*3)/3)
		}
		x, y := 1+b*3, 13+b%2
		c.Fill(cell(s, x, y, x+2, y+2), c.Dye(rgb))
	}
}

// snow falls over the square at frame f. A column's flakes are as far
// apart as they fall in one loop, so the last frame meets the first.
func snow(c *pixel.Canvas, f int) {
	for i := range 60 {
		fall, rgb := 1, uint32(0x8C9CB4)
		if i%3 == 0 { // nearer: faster and brighter
			fall, rgb = 2, 0xEEF3F9
		}
		gap := fall * frames
		x := (i*83+11)%screenW + int(math.Round(1.5*math.Sin(2*math.Pi*float64(f)/frames+float64(i))))
		for y := (i*29)%gap + f*fall - gap; y < sceneH; y += gap {
			if y >= snowTop && x >= 0 && x < screenW {
				c.SetColorIndex(x, y, c.Dye(rgb))
			}
		}
	}
}

// board is the window with the stalls in order, three columns of three.
func board(c *pixel.Canvas, st []standing) {
	c.Window(image.Rect(0, sceneH, screenW, screenH))
	for i, s := range st {
		x, y := 8+(i/3)*125, sceneH+6+(i%3)*28
		ink := uint8(pixel.Dim)
		if s.place == 1 && s.lights > 0 {
			ink = pixel.Gold
		}
		c.Print(pixel.Bold, x, y+6, strconv.Itoa(s.place), ink)
		c.Emblem(stalls[s.stall].key, image.Pt(x+13, y+4))
		c.FitIn(pixel.Light, x+33, y, stalls[s.stall].name, pixel.Ink, 88)
		c.Print(pixel.Bold, x+33, y+12, strconv.Itoa(s.lights), pixel.Gold)
	}
}

// mix is a moved by toward b, 0 to 1.
func mix(a, b uint32, by float64) uint32 {
	ch := func(s uint) uint32 {
		x, y := float64(a>>s&0xFF), float64(b>>s&0xFF)
		return uint32(math.Round(x+(y-x)*by)) << s
	}
	return ch(16) | ch(8) | ch(0)
}

// hanging is a ladder as it was last put up: the night on it and when.
type hanging struct {
	tab string
	at  time.Time
}

// ladderEvery is how soon a ladder is drawn again: each is a few megabytes,
// and lights come in bursts.
const ladderEvery = 5 * time.Minute

// ladderCard is the ladder as a message, its picture attached.
func (m *Module) ladderCard(ctx context.Context, s server, tab string) (discord.ContainerComponent, *discord.File, error) {
	var none discord.ContainerComponent
	sum, err := totals(ctx, m.db, s.id)
	if err != nil {
		return none, nil, err
	}
	pic, err := LadderScreen(sum, tab)
	if err != nil {
		return none, nil, err
	}
	var say []string
	for _, st := range standings(sum) {
		say = append(say, fmt.Sprintf("%s %s %d", ordinal(st.place), stalls[st.stall].name, st.lights))
	}
	alt := "the pot square in the snow with its nine stalls: " + strings.Join(say, ", ")
	const name = "ladder.webp"
	pics := discord.NewMediaGallery(discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + name}, Description: alt})
	return brand.Card(brand.ColorNotice, Name, "the ladder", "-# every stall by its lights", pics, mineRow(discord.NewSecondaryButton)),
		discord.NewFile(name, alt, bytes.NewReader(pic)), nil
}

// ladder is /fair ladder.
func (m *Module) ladder(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
	s := m.server(*e.GuildID())
	if !s.dealt {
		return errShut
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), slow)
	defer cancel()
	card, pic, err := m.ladderCard(ctx, s, s.when(m.now()))
	if err != nil {
		return err
	}
	return m.answer(ctx, e.ApplicationID(), e.Token(), card, pic)
}

// hang puts the ladder up, or draws it again in place when the night turned
// or the lights changed. One that was deleted goes up afresh.
func (m *Module) hang(ctx context.Context, guild snowflake.ID) error {
	s, now := m.server(guild), m.now()
	tab := s.when(now)
	m.mu.Lock()
	was, up := m.hung[guild]
	if m.rest == nil || s.channel == 0 || up && (now.Sub(was.at) < ladderEvery || !m.stale[guild] && was.tab == tab) {
		m.mu.Unlock()
		return nil
	}
	r := m.rest
	// Both before the lights are read and whatever comes of it: a light
	// after this marks it stale again, and one that fails waits its turn.
	m.stale[guild], m.hung[guild] = false, hanging{tab, now}
	m.mu.Unlock()
	err := m.post(ctx, r, s, tab)
	if err != nil {
		m.redraw(guild)
	}
	return err
}

// post edits the ladder s has up, or sends it when there is none.
func (m *Module) post(ctx context.Context, r rest.Rest, s server, tab string) error {
	if err := m.guard.Allow(s.id, guard.MessageSend); err != nil {
		return err
	}
	if s.ladder != 0 {
		card, pic, err := m.ladderCard(ctx, s, tab)
		if err != nil {
			return err
		}
		_, err = r.UpdateMessage(s.channel, s.ladder, edited(card, pic), rest.WithCtx(ctx))
		m.guard.Done(s.id, err)
		if !status(err, http.StatusNotFound) {
			return err
		}
	}
	card, pic, err := m.ladderCard(ctx, s, tab)
	if err != nil {
		return err
	}
	msg, err := r.CreateMessage(s.channel, public(card, pic), rest.WithCtx(ctx))
	m.guard.Done(s.id, err)
	if err != nil {
		return err
	}
	m.change(s.id, false, func(s *server) { s.ladder = msg.ID })
	return saveLadder(ctx, m.db, s.id, msg.ID)
}
