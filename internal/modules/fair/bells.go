package fair

import (
	"bytes"
	"context"
	"fmt"
	"image"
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

// bellLights is what the nearest stalls win a round, by place.
var bellLights = [...]int{10, 6, 3}

// flight is a round's geese: how many, and where each flies.
type flight struct {
	n     int
	geese []goose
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
	return newFlight(draw(s.secret, "bell", night, round))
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
	fs := f.frames(tab)
	return pixel.Animate(fs, slices.Repeat([]int{beat}, len(fs)), screenScale)
}

func (f flight) frames(tab string) []*pixel.Canvas {
	base := pixel.New(screenW, screenH)
	base.Picture(square(), image.Point{}, 1)
	for i := range Stalls {
		drawStall(base, at(i), stalls[i], 0)
	}
	drawShutter(base, shutter)
	base.Window(image.Rect(0, sceneH, screenW, screenH))
	base.Print(pixel.Bold, 12, sceneH+14, "how many geese cross the square?", pixel.Ink)
	base.Print(pixel.Regular, 12, sceneH+34, "every one of you answers. your stall's", pixel.Dim)
	base.Print(pixel.Regular, 12, sceneH+34+pixel.LineHeight, "answer is the middle of yours.", pixel.Dim)
	fs := make([]*pixel.Canvas, frames)
	for fr := range fs {
		c := base.Copy()
		for _, g := range f.geese {
			x := (g.x+fr*g.v*gap/frames)%gap - 11
			c.Grid(gooseGrid[(fr+g.x)%2], image.Pt(x, g.y))
		}
		c.Tab(image.Rect(4, 2, 140, 40), "the bells")
		c.Tab(image.Rect(screenW-12-len(tab)*8, 2, screenW-4, 40), tab)
		fs[fr] = c
	}
	return fs
}

// ring posts a round in the fair channel.
func (m *Module) ring(ctx context.Context, s server, night, round int) error {
	f := m.flightOf(s, night, round)
	tab := fmt.Sprintf("night %d", night)
	pic, err := f.BellScreen(tab)
	if err != nil {
		return err
	}
	end := s.opensAt(night).Add(bellAt[round] + bellLong)
	name := "bells.webp"
	alt := "a flight of geese crossing the pot square at night"
	gallery := discord.NewMediaGallery(discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + name}, Description: alt})
	worth := make([]string, len(bellLights))
	for i, n := range bellLights {
		worth[i] = strconv.Itoa(boost(n, night))
	}
	card := brand.Card(brand.ColorNotice, Name, "the bells", fmt.Sprintf("how many geese cross the square? everyone at a stall answers, and the stall's answer is the middle of theirs. the three nearest win %s lights\n-# it closes <t:%d:R>", strings.Join(worth, ", "), end.Unix()),
		gallery, discord.NewActionRow(discord.NewPrimaryButton("answer", fmt.Sprintf("%s:bell:%d:%d", id, night, round))))
	return m.sendFile(ctx, s.id, s.channel, card, discord.NewFile(name, alt, bytes.NewReader(pic)))
}

// bellRound is the round a bell button or answer is for, while it's open.
func (m *Module) bellRound(s server, args []string) (night, round int, err error) {
	if len(args) != 2 {
		return 0, 0, errOld
	}
	night, err1 := strconv.Atoi(args[0])
	round, err2 := strconv.Atoi(args[1])
	if err1 != nil || err2 != nil || night < 1 || night > Nights || round < 0 || round >= len(bellAt) {
		return 0, 0, errOld
	}
	start := s.opensAt(night).Add(bellAt[round])
	if now := m.now(); now.Before(start) || !now.Before(start.Add(bellLong)) {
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
		return core.Tell("you need a stall to answer. /fair stall says how to get one")
	}
	return e.Modal(discord.ModalCreate{
		CustomID: fmt.Sprintf("%s:bell:%d:%d", id, night, round),
		Title:    "the bells",
		Components: []discord.LayoutComponent{discord.NewLabel("how many geese cross the square?", discord.TextInputComponent{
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
		return core.Tell("give the count as a number")
	}
	user := e.User().ID
	at, ok, err := place(ctx, m.db, s.id, user)
	if err != nil {
		return err
	}
	if !ok {
		return core.Tell("you need a stall to answer. /fair stall says how to get one")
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
	return e.CreateMessage(discord.MessageCreate{Content: fmt.Sprintf("✓ the %s have your %d. answer again to change it before it closes", stalls[at].name, n),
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
	places, said := bellPlaces(f.n, answers)
	var lines []string
	for _, i := range byPlace(places) {
		line := fmt.Sprintf("%s **%s** said %d", ordinal(places[i]), stalls[i].name, said[i])
		if p := places[i]; p <= len(bellLights) {
			n := boost(bellLights[p-1], night)
			if _, err := award(ctx, m.db, s.id, light{night: night, stall: i, kind: kindBell, lights: n, key: fmt.Sprintf("bell:%d:%d:%d", night, round, i)}, 1<<30); err != nil {
				return err
			}
			line += ", " + lit(n)
		}
		lines = append(lines, line)
	}
	m.redraw(s.id)
	body := fmt.Sprintf("**%d geese** crossed the square", f.n)
	if len(lines) == 0 {
		body += "\n-# no stall answered"
	} else {
		body += "\n" + strings.Join(lines, "\n")
	}
	return m.send(ctx, s.id, s.channel, brand.Card(brand.ColorNotice, Name, "the bells", body))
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
