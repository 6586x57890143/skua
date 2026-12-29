package fair

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/pixel"
)

// The bells: twice a night a flight of geese crosses the square, and every
// stall says how many. Each member answers on their own; a stall's answer
// is the middle of theirs, so one wild guess doesn't sink it and a team
// that counts together does best.

const (
	bellLong = 5 * time.Minute
	deedBell = "bell"
	kindBell = "bell"
)

// bellAt is how long after a night opens each of its rounds rings: 21:00
// and 01:00 utc, when europe's evening and the americas' are both up.
var bellAt = [...]time.Duration{4 * time.Hour, 8 * time.Hour}

// bellLights is what the nearest stalls win a round, by place, and
// midnightLights a round on new year's eve.
var (
	bellLights     = [...]int{10, 6, 3}
	midnightLights = [...]int{20, 12, 8}
)

// midnights is how many rounds new year's eve has: one each midnight, from
// berlin's at 23:00 utc to new york's at 05:00.
const midnights = 7

// rounds is night's rounds of the bells: how long after the night opens
// each rings, how long it runs and what the nearest stalls win.
func rounds(night int) (at []time.Duration, long time.Duration, worth []int) {
	if night == finale {
		for h := range midnights {
			at = append(at, time.Duration(6+h)*time.Hour)
		}
		return at, 10 * time.Minute, midnightLights[:]
	}
	for _, n := range bellLights {
		worth = append(worth, boost(n, night))
	}
	return bellAt[:], bellLong, worth
}

// bells is night's round that's ringing at now or rings next and when it
// starts, or -1 once they've all rung.
func (s server) bells(night int, now time.Time) (round int, start time.Time, ringing bool) {
	at, long, _ := rounds(night)
	for k, d := range at {
		if start = s.opensAt(night).Add(d); now.Before(start.Add(long)) {
			return k, start, !now.Before(start)
		}
	}
	return -1, time.Time{}, false
}

// bellButton answers a round, from its own card or a team's.
func bellButton(night, round int) discord.ButtonComponent {
	return withEmoji(discord.NewPrimaryButton("answer", fmt.Sprintf("%s:bell:%d:%d", id, night, round)), "pp_bell")
}

// question is what a round asks.
func question(night int) string {
	if night == finale {
		return "how many fireworks go off?"
	}
	return "how many geese fly over the fair?"
}

// flight is a round's geese, or on new year's eve its fireworks: how
// many, and where each flies or bursts.
type flight struct {
	n         int
	geese     []goose
	fireworks bool
}

type goose struct{ x, y, v int }

// gap is the width the geese wrap round in: each crosses it a whole number
// of times in a loop, so the last frame meets the first.
const gap = screenW + 12

// newFlight draws a round's geese from r.
func newFlight(r *rand.Rand) flight {
	f := flight{n: 9 + r.IntN(16)}
	for range f.n {
		f.geese = append(f.geese, goose{x: r.IntN(gap), y: 22 + r.IntN(46), v: 1 + r.IntN(2)})
	}
	return f
}

func (m *Module) flightOf(s server, night, round int) flight {
	f := newFlight(draw(s.secret, "bell", night, round))
	f.fireworks = night == finale
	return f
}

// shell is a firework's colours: its white heart, the colour itself and
// the ember it cools to.
type shell [3]uint32

var shells = []shell{
	{0xFFF6D0, 0xF2B33A, 0x9A5A1A},
	{0xFFE0DC, 0xD9536A, 0x7A2434},
	{0xE8F6FF, 0x7FB8E0, 0x345F80},
	{0xEAFFE0, 0x86C870, 0x2F6A3A},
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

// gooseGrid is a goose in flight, its wings up and down.
var gooseGrid = [2][]string{{
	"ww.......ww",
	".ww.....ww.",
	"..wwHkHww..",
	"....wwHw...",
	".....kk....",
}, {
	"...........",
	"www.....www",
	"..wwHkHww..",
	"....wwHw...",
	".....kk....",
}}

// BellScreen is a round's geese crossing the square at night.
func (f flight) BellScreen(tab string) ([]byte, error) {
	if pixel.Draft.Load() {
		return pixel.Animate(nil, nil, screenScale) // the placeholder, before anything is drawn
	}
	fs := f.frames(tab)
	return pixel.Animate(fs, slices.Repeat([]int{beat}, len(fs)), screenScale)
}

func (f flight) frames(tab string) []*pixel.Canvas {
	base := pixel.New(screenW, screenH)
	if f.fireworks { // new year's: the square lit for it, spire and all
		base.Picture(finaleArt(), image.Point{}, 1)
	} else {
		base.Picture(square(), image.Point{}, 1)
		for i := range Stalls {
			drawStall(base, at(i), stalls[i], 0)
		}
		drawShutter(base, shutter)
	}
	base.Window(image.Rect(0, sceneH, screenW, screenH))
	asks := question(0)
	if f.fireworks {
		asks = question(finale)
	}
	base.Print(pixel.Bold, 12, sceneH+14, asks, pixel.Ink)
	base.Print(pixel.Regular, 12, sceneH+34, "everyone guesses, and your team's", pixel.Ink)
	base.Print(pixel.Regular, 12, sceneH+34+pixel.LineHeight, "answer is the middle guess.", pixel.Ink)
	name := "the bells"
	if f.fireworks {
		name = "midnight"
	}
	fs := make([]*pixel.Canvas, frames)
	for fr := range fs {
		c := base.Copy()
		for k, g := range f.geese {
			if f.fireworks {
				// Each bursts once a loop, at a frame of its own, and
				// fades over four.
				if age := (fr - g.x%frames + frames) % frames; age < 4 {
					burst(c, image.Pt(16+g.x%(screenW-32), g.y), age, shells[k%len(shells)])
				}
				continue
			}
			x := (g.x+fr*g.v*gap/frames)%gap - 11
			c.Grid(gooseGrid[(fr+g.x)%2], image.Pt(x, g.y))
		}
		c.Tab(image.Rect(4, 2, 140, 40), name)
		c.Tab(image.Rect(screenW-12-len(tab)*8, 2, screenW-4, 40), tab)
		fs[fr] = c
	}
	return fs
}

func bellKey(night, round int) string { return fmt.Sprintf("bell:%d:%d", night, round) }

// ring posts a round in the fair channel.
func (m *Module) ring(ctx context.Context, s server, night, round int) error {
	f := m.flightOf(s, night, round)
	tab, alt, title := fmt.Sprintf("night %d", night), "a flock of geese flying over the fair at night", "the bells"
	if night == finale {
		tab, alt, title = "new year's eve", "fireworks bursting over the spire", fmt.Sprintf("midnight, %d of %d", round+1, midnights)
	}
	why := ""
	if night != finale {
		why = "the bells rang and scared up a flock of geese. "
	}
	pic, err := f.BellScreen(tab)
	if err != nil {
		return err
	}
	at, long, lights := rounds(night)
	end := s.opensAt(night).Add(at[round] + long)
	name := "bells.webp"
	gallery := discord.NewMediaGallery(discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + name}, Description: alt})
	worth := make([]string, len(lights))
	for i, n := range lights {
		worth[i] = strconv.Itoa(n)
	}
	card := brand.Card(brand.ColorNotice, Name, title, fmt.Sprintf("%s%s everyone guesses, and a team's answer is the middle guess of its members. the three closest teams win %s lights\n-# it ends <t:%d:R>", why, question(night), strings.Join(worth[:len(worth)-1], ", ")+" and "+worth[len(worth)-1], end.Unix()),
		gallery, discord.NewActionRow(bellButton(night, round)))
	msg, err := m.sendID(ctx, s.id, s.channel, card, discord.NewFile(name, alt, bytes.NewReader(pic)))
	if err != nil {
		return err
	}
	// It rang: a card that can't be kept is better than two.
	if err := savePost(ctx, m.db, s.id, bellKey(night, round), s.channel, msg); err != nil {
		m.log.Warn("fair: keeping the bells' card", "guild", s.id, "err", err)
	}
	return nil
}

// bellRound is the round a bell button or answer is for, while it's open.
func (m *Module) bellRound(s server, args []string) (night, round int, err error) {
	if len(args) != 2 {
		return 0, 0, errOld
	}
	night, err1 := strconv.Atoi(args[0])
	round, err2 := strconv.Atoi(args[1])
	if err1 != nil || err2 != nil || night < 1 || night > finale {
		return 0, 0, errOld
	}
	at, long, _ := rounds(night)
	if round < 0 || round >= len(at) {
		return 0, 0, errOld
	}
	start := s.opensAt(night).Add(at[round])
	if now := m.now(); now.Before(start) || !now.Before(start.Add(long)) {
		return 0, 0, core.Tell("that round of the bells is over")
	}
	return night, round, nil
}

// askBell is the answer button: a form for the count.
func (m *Module) askBell(ctx context.Context, e *events.ComponentInteractionCreate, args []string) error {
	s := m.server(*e.GuildID())
	night, round, err := m.bellRound(s, args)
	if err != nil {
		return err
	}
	if _, ok, err := place(ctx, m.db, s.id, e.User().ID); err != nil || !ok {
		if err != nil {
			return err
		}
		return core.Tell("you need to be on a team to answer. /fair stall explains how to join one")
	}
	return e.Modal(discord.ModalCreate{
		CustomID: fmt.Sprintf("%s:bell:%d:%d", id, night, round),
		Title:    "the bells",
		Components: []discord.LayoutComponent{discord.NewLabel(question(night), discord.TextInputComponent{
			CustomID: "count", Style: discord.TextInputStyleShort, Required: true, MaxLength: 3, Placeholder: "a number",
		})},
	})
}

// modal is every form the fair opens.
func (m *Module) modal(ctx context.Context, e *events.ModalSubmitInteractionCreate) error {
	if e.GuildID() == nil {
		return errServer
	}
	parts := strings.Split(e.Data.CustomID, ":")
	if len(parts) == 4 && parts[1] == "note" {
		return m.sendNote(ctx, e, parts[2:])
	}
	if len(parts) == 2 && parts[1] == "crown" {
		return m.crowned(ctx, e)
	}
	if len(parts) == 2 && parts[1] == "codes" {
		return m.loadCodes(ctx, e)
	}
	if len(parts) == 3 && parts[1] == "prank" {
		return m.prank(ctx, e, parts[2:])
	}
	if len(parts) == 2 && parts[1] == "lock" {
		return m.tryLock(ctx, e)
	}
	if len(parts) == 2 && parts[1] == "word" {
		return m.guessWord(ctx, e)
	}
	if len(parts) == 2 && parts[1] == "dress" {
		return m.dressed(ctx, e)
	}
	if len(parts) != 4 || parts[1] != "bell" {
		return errOld
	}
	s := m.server(*e.GuildID())
	night, round, err := m.bellRound(s, parts[2:])
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(strings.TrimSpace(e.Data.Text("count")))
	if err != nil || n < 0 || n > 999 {
		return core.Tell("answer with a number")
	}
	user := e.User().ID
	at, ok, err := place(ctx, m.db, s.id, user)
	if err != nil {
		return err
	}
	if !ok {
		return core.Tell("you need to be on a team to answer. /fair stall explains how to join one")
	}
	if _, err := m.db.Exec(ctx, `insert into fair_bell (guild_id, night, round, user_id, stall, answer) values ($1, $2, $3, $4, $5, $6)
		on conflict (guild_id, night, round, user_id) do update set stall = excluded.stall, answer = excluded.answer, at = now()`,
		int64(s.id), night, round, int64(user), at, n); err != nil {
		return err
	}
	if err := addDeed(ctx, m.db, s.id, night, at, user, deedBell, round); err != nil {
		return err
	}
	m.hand(ctx, s.id, night, at, user)
	return e.CreateMessage(discord.MessageCreate{Content: fmt.Sprintf("✓ you guessed %d for the %s. answer again to change it before the round ends", n, stalls[at].name),
		Flags: discord.MessageFlagEphemeral, AllowedMentions: core.NoPings()})
}

// middle is the middle of ns, the lower of the two for an even count.
func middle(ns []int) int {
	s := slices.Clone(ns)
	slices.Sort(s)
	return s[(len(s)-1)/2]
}

// bellPlaces is each stall's place in a round, by how near its middle
// answer came to n: 0 for a stall that didn't answer, and stalls as near
// as each other share a place.
func bellPlaces(n int, answers map[int][]int) (places, said [Stalls]int) {
	type near struct{ stall, off int }
	var all []near
	for i, as := range answers {
		if len(as) > 0 && i >= 0 && i < Stalls {
			said[i] = middle(as)
			all = append(all, near{i, abs(said[i] - n)})
		}
	}
	slices.SortFunc(all, func(a, b near) int { return a.off - b.off })
	for k, a := range all {
		places[a.stall] = k + 1
		if k > 0 && a.off == all[k-1].off {
			places[a.stall] = places[all[k-1].stall]
		}
	}
	return places, said
}

// bellEnd settles a round: lights to the nearest stalls, and the count.
func (m *Module) bellEnd(ctx context.Context, s server, night, round int) error {
	rows, err := m.db.Query(ctx, `select stall, answer from fair_bell where guild_id = $1 and night = $2 and round = $3`, int64(s.id), night, round)
	if err != nil {
		return err
	}
	answers := map[int][]int{}
	for rows.Next() {
		var at, n int
		if err := rows.Scan(&at, &n); err != nil {
			rows.Close()
			return err
		}
		answers[at] = append(answers[at], n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	f := m.flightOf(s, night, round)
	_, _, worth := rounds(night)
	places, said := bellPlaces(f.n, answers)
	var lines []string
	for _, i := range byPlace(places) {
		line := fmt.Sprintf("%s **%s** guessed %d", ordinal(places[i]), stalls[i].name, said[i])
		if p := places[i]; p <= len(worth) {
			n := worth[p-1]
			if _, err := award(ctx, m.db, s.id, light{night: night, stall: i, kind: kindBell, lights: n, key: fmt.Sprintf("bell:%d:%d:%d", night, round, i)}, 1<<30); err != nil {
				return err
			}
			m.touch(s.id, night, i)
			line += ", " + lit(n)
		}
		lines = append(lines, line)
	}
	m.redraw(s.id)
	body, title := fmt.Sprintf("there were **%d geese**", f.n), "the bells"
	if night == finale {
		body, title = fmt.Sprintf("there were **%d fireworks**", f.n), fmt.Sprintf("midnight, %d of %d", round+1, midnights)
	}
	if len(lines) == 0 {
		body += "\n-# no team answered"
	} else {
		body += "\n" + strings.Join(lines, "\n")
	}
	// Over the round's own card, so a round is one message. Without one,
	// on its own.
	card := brand.Card(brand.ColorIdle, Name, title, body)
	ch, msg, err := loadPost(ctx, m.db, s.id, bellKey(night, round))
	if err != nil {
		return err
	}
	if msg == 0 {
		return m.send(ctx, s.id, s.channel, card)
	}
	return m.editMessage(ctx, s.id, ch, msg, card)
}

// byPlace is the stalls that answered, nearest first.
func byPlace(places [Stalls]int) []int {
	var out []int
	for i, p := range places {
		if p > 0 {
			out = append(out, i)
		}
	}
	slices.SortStableFunc(out, func(a, b int) int { return places[a] - places[b] })
	return out
}
