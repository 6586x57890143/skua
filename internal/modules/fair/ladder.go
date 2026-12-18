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
	if pixel.Draft.Load() {
		return pixel.Animate(nil, nil, screenScale) // the placeholder, before anything is drawn
	}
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

// The stalls are drawn the way lovebird's birds are: each part a material
// in three tones, lit from the top left, in a dark outline.
const (
	soot  = 0x14100E // the outline, and the dark inside a cold stall
	night = 0x0C1222 // what the awning's underside fades to
)

// sunny and shady are a colour toward the light and away from it.
func sunny(rgb uint32) uint32 { return mix(rgb, 0xFFF4DC, 0.28) }
func shady(rgb uint32) uint32 { return mix(rgb, night, 0.42) }

// drawStall is a stall with its scalloped awning in the team's two colours,
// snow on it, what it sells hung in its front, and the inside as warm as
// its lights.
func drawStall(c *pixel.Canvas, s int, st stall, lit int) {
	glow := float64(lit) / bulbs
	dot := func(x, y int, rgb uint32) { c.Fill(cell(s, x, y, x+1, y+1), c.Dye(rgb)) }
	fill := func(x0, y0, x1, y1 int, rgb uint32) { c.Fill(cell(s, x0, y0, x1, y1), c.Dye(rgb)) }
	fill(1, 12, 33, 40, soot)
	// The inside, warmest low down where the lamps hang over the counter,
	// banded and dithered so it glows rather than fills.
	cold, warm := uint32(0x1A1614), uint32(0xD8954A)
	for y := 13; y < 31; y++ {
		v := int(16 * 3 * glow * (0.3 + 0.7*float64(y-13)/17))
		for x := 4; x < 30; x++ {
			band := v / 16
			if (v%16-5)*16/6 > bayer[y%4][x%4] { // only where two bands meet
				band++
			}
			dot(x, y, mix(cold, warm, float64(band)/3*0.85))
		}
	}
	// Posts: a lit edge toward the light.
	for _, x := range []int{2, 30} {
		fill(x, 12, x+2, 40, 0x4A3424)
		fill(x, 12, x+1, 40, lit3(0x4A3424))
	}
	// The counter, its top catching the light from inside.
	fill(1, 31, 33, 32, mix(0xB08450, 0xFFD890, glow*0.7))
	fill(1, 32, 33, 33, mix(0x7A5636, 0xC08A4A, glow*0.5))
	fill(3, 34, 31, 39, 0x6B4A2E)
	for x := 3; x < 31; x++ {
		dot(x, 34, 0x80593A)
	}
	for x := 9; x < 31; x += 6 {
		fill(x, 34, x+1, 39, 0x4A3424)
	}
	c.Emblem(st.key, cell(s, 9, 15, 25, 31).Min)
	// The awning: stripes falling from a narrow ridge, lit up top where it
	// faces the sky, a fold of shade down each stripe's right edge, and in
	// shade low down before its scalloped hem.
	for y := range 10 {
		in := 4 - y/2
		for x := in; x < 34-in; x++ {
			ink := st.awning[(x/4)%2]
			switch {
			case y < 2:
				ink = sunny(ink)
			case x%4 == 3 || y > 7:
				ink = shady(ink)
			}
			dot(x, 3+y, ink)
		}
	}
	for x := range 34 {
		if x%4 == 1 || x%4 == 2 {
			dot(x, 13, shady(st.awning[(x/4)%2]))
		}
	}
	outline(c, s)
	drift(c, s, 4, 30)
}

// lit3 is a little lighter, for an edge.
func lit3(rgb uint32) uint32 { return mix(rgb, 0xFFF4DC, 0.18) }

// outline rings the awning's top edge in soot.
func outline(c *pixel.Canvas, s int) {
	for y := range 10 {
		in := 4 - y/2
		c.Fill(cell(s, in-1, 3+y, in, 4+y), c.Dye(soot))
		c.Fill(cell(s, 34-in, 3+y, 35-in, 4+y), c.Dye(soot))
	}
}

// bayer is the ordered dither between two tones.
var bayer = [4][4]int{{0, 8, 2, 10}, {12, 4, 14, 6}, {3, 11, 1, 9}, {15, 7, 13, 5}}

// drift is the snow lying on a roof from x0 to x1: a lit crest, then
// blue shade where it meets the roof.
func drift(c *pixel.Canvas, s, x0, x1 int) {
	for x := x0; x < x1; x++ {
		top := 2 - (x*7/5)%2
		c.Fill(cell(s, x, top-1, x+1, top), c.Dye(soot))
		c.Fill(cell(s, x, top, x+1, 4), c.Dye(0xE6ECF4))
		if x < (x0+x1)/2 {
			c.Fill(cell(s, x, top, x+1, top+1), c.Dye(0xFFFFFF))
		}
		c.Fill(cell(s, x, 4, x+1, 5), c.Dye(0xA9B8CC))
	}
}

// drawShutter is the tenth stall, boarded up and dark, a thread of gold
// at its seams.
func drawShutter(c *pixel.Canvas, s int) {
	c.Fill(cell(s, 1, 5, 33, 40), c.Dye(soot))
	c.Fill(cell(s, 3, 6, 31, 39), c.Dye(0x343A44))
	c.Fill(cell(s, 3, 6, 4, 39), c.Dye(0x48505C))
	for y := 11; y < 39; y += 6 {
		c.Fill(cell(s, 3, y, 31, y+1), c.Dye(0x23272F))
		for x := 4; x < 31; x += 5 {
			c.Fill(cell(s, x, y, x+1, y+1), c.Dye(0x8A6A2A))
		}
	}
	for i := range 24 { // a board nailed across it
		c.Fill(cell(s, 5+i, 30-i*2/3, 6+i, 33-i*2/3), c.Dye(0x4C4238))
		c.Fill(cell(s, 5+i, 30-i*2/3, 6+i, 31-i*2/3), c.Dye(0x645848))
	}
	drift(c, s, 2, 32)
}

// drawBulbs is the string along a stall's awning at frame f: those lit
// glow a little brighter in a slow wave along it, and never go out, each
// in a dithered halo of its own light.
func drawBulbs(c *pixel.Canvas, s, lit, f int) {
	for b := range bulbs {
		x, y := 1+b*3, 13+b%2
		if b >= lit {
			c.Fill(cell(s, x, y, x+2, y+2), c.Dye(0x3A3A40))
			continue
		}
		wave := 0.5 + 0.5*math.Sin(2*math.Pi*(float64(f)/frames-float64(b)/bulbs))
		if wave > 0.5 { // the halo, on the dark under the awning only
			for _, d := range [4][2]int{{-1, 0}, {2, 0}, {0, 2}, {1, 2}} {
				c.Fill(cell(s, x+d[0], y+d[1], x+d[0]+1, y+d[1]+1), c.Dye(0x8A5A22))
			}
		}
		c.Fill(cell(s, x, y, x+2, y+2), c.Dye(mix(0xF2B33A, 0xFFF3C0, math.Round(wave*3)/3)))
		c.Fill(cell(s, x, y, x+1, y+1), c.Dye(0xFFFBEA))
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

// hanging is a ladder as it was last put up: the night and the bells on
// it, and when.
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
	alt := "the fair in the snow with its nine stalls: " + strings.Join(say, ", ")
	const name = "ladder.webp"
	pics := discord.NewMediaGallery(discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + name}, Description: alt})
	news, _ := s.news(m.now())
	if s.mischiefOn(m.now()) {
		t, err := loadMischief(ctx, m.db, s.id)
		if err != nil {
			return none, nil, err
		}
		news += t.line()
	}
	if top := standings(sum)[0]; top.lights > 0 && !s.over(m.now()) {
		news += fmt.Sprintf("\n**leading** the %s with %d lights", stalls[top.stall].name, top.lights)
	}
	row := discord.NewActionRow(withEmoji(discord.NewPrimaryButton("my team", id+":mine"), "fair_light"), withEmoji(discord.NewSecondaryButton("how it works", id+":rules"), "mod_help"))
	if s.canJoin(m.now()) {
		row = row.AddComponents(withEmoji(discord.NewSecondaryButton("join a team", id+":join"), "fair_present"))
	}
	return brand.Card(brand.ColorNotice, Name, "the midwinter fair", news, pics, row),
		discord.NewFile(name, alt, bytes.NewReader(pic)), nil
}

// nightSays is what each night holds, as the fair's card tells it.
var nightSays = [finale + 1]string{
	1:          "the longest night. an easy mystery to learn how it works",
	2:          "the full mystery: who, where, with what and when",
	snowFrom:   "the snowball fight starts: throw snowballs, build walls or send gifts",
	truce:      "the christmas eve truce. gifts count double and anyone who throws gets named",
	christmas:  "christmas night. open your present and write your team's window",
	6:          "teams get their special powers and can send each other notes",
	liarNight:  "one witness in every mystery is lying",
	forgeFrom:  "teams can plant a fake clue in a rival's mystery",
	splitNight: "the split mystery. teams work in threes, each with a third of the clues",
	Nights:     "everything at once",
	finale:     "new year's eve. the tenth stall and seven midnight rounds",
}

// news is the fair's card's lines at now: what's on, when it closes, and
// when the bells ring next; and that ring's start, or zero, so the card is
// drawn again when it changes.
func (s server) news(now time.Time) (string, time.Time) {
	n := s.night(now)
	switch {
	case s.over(now):
		if len(s.won) > 0 {
			return "the fair is over. " + stallNames(s.won) + " won", time.Time{}
		}
		return "the fair is over", time.Time{}
	case n == 0:
		// Up before the fair is: what's coming, and when.
		body := fmt.Sprintf("nine teams play over ten nights and new year's eve. every night each team gets a mystery to solve together plus a few smaller games. the team that thinks best wins, not the one that talks the most\n**starts** <t:%d:F>, <t:%d:R>\n**teams** everyone who's been active on three of the last fourteen days, in chat or voice", s.opens.Unix(), s.opens.Unix())
		if s.dealt {
			return body + "\n-# press my team to see which team you're on", time.Time{}
		}
		return body + "\n-# teams are picked before it starts", time.Time{}
	case n <= Nights && !now.Before(s.closesAt(n)):
		return fmt.Sprintf("night %d is over and scored\n**night %d starts** <t:%d:R>", n, n+1, s.opensAt(n+1).Unix()), time.Time{}
	}
	head := fmt.Sprintf("**night %d of %d** %s\n**ends** <t:%d:R>", n, Nights, nightSays[n], s.closesAt(n).Unix())
	if n == finale {
		head = fmt.Sprintf("**%s**\n**ends** <t:%d:R>", nightSays[n], s.ends().Unix())
	}
	head += s.carolLine(now)
	at, long, _ := rounds(n)
	for _, d := range at {
		start := s.opensAt(n).Add(d)
		switch {
		case now.Before(start):
			return head + fmt.Sprintf("\n**bells** at <t:%d:t>, <t:%d:R>", start.Unix(), start.Unix()), start
		case now.Before(start.Add(long)):
			return head + fmt.Sprintf("\n**bells** happening now, until <t:%d:t>", start.Add(long).Unix()), start
		}
	}
	return head, time.Time{}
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
	// The card says when the bells ring next, so a ring's turn is a change.
	_, ring := s.news(now)
	carol, _ := s.nextCarol(now)
	face := fmt.Sprint(tab, s.dealt, ring.Unix(), now.Before(ring), carol.Unix(), now.Before(carol))
	m.mu.Lock()
	was, up := m.hung[guild]
	if m.rest == nil || s.channel == 0 || up && (now.Sub(was.at) < ladderEvery || !m.stale[guild] && was.tab == face) {
		m.mu.Unlock()
		return nil
	}
	r := m.rest
	// Both before the lights are read and whatever comes of it: a light
	// after this marks it stale again, and one that fails waits its turn.
	m.stale[guild], m.hung[guild] = false, hanging{face, now}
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
