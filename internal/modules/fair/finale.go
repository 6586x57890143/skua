package fair

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"image"
	"slices"
	"strconv"
	"strings"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	"github.com/jackc/pgx/v5"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/guard"
	"github.com/6586x57890143/skua/internal/pixel"
)

// New year's morning: the last midnight rung, the fair ends. Its channel
// gets the film of the ten nights and the final ladder, the secret every
// draw came from and who won. pp matches what the fair paid, once, by
// final place and nights played; the winners get a livery, and the prize
// codes an admin loaded are drawn among them.

// Match is pp's match of what the fair paid, once: wired in main. done is
// true when there's nothing to pay.
type Match func(ctx context.Context, guild snowflake.ID, fair int64, shares []Share) (paid []Paid, done bool, err error)

const (
	// codesFrom is how many nights a winner played to be drawn for a code.
	codesFrom = 5
	// liveryName and liveryColour are the winners' role.
	liveryName   = "midwinter fair winners"
	liveryColour = 0xF0C35A
)

// winners is the stalls in first place.
func winners(sum [Stalls]int) []int {
	var out []int
	for _, st := range standings(sum) {
		if st.place == 1 {
			out = append(out, st.stall)
		}
	}
	return out
}

// stallNames is stalls by name, "the a and the b".
func stallNames(at []int) string {
	var out []string
	for _, i := range at {
		out = append(out, "the **"+stalls[i].name+"**")
	}
	return strings.Join(out, " and ")
}

// morning posts the end: the film, the ladder as it ended, the secret and
// the winners, in the fair channel and the calls.
func (m *Module) morning(ctx context.Context, s server) error {
	sum, err := totals(ctx, m.db, s.id)
	if err != nil {
		return err
	}
	byNight, err := nightly(ctx, m.db, s.id)
	if err != nil {
		return err
	}
	won := winners(sum)
	film, err := FilmScreen(byNight, sum, won)
	if err != nil {
		return err
	}
	var lines []string
	for _, st := range standings(sum) {
		lines = append(lines, fmt.Sprintf("%s **%s** %d", ordinal(st.place), stalls[st.stall].name, st.lights))
	}
	body := fmt.Sprintf("the last midnight round is done and the midwinter fair is over. %s won\n%s\nevery mystery and every random draw came from one secret. here it is, and its sha-256 hash matches the one posted on the first night\n```\n%s\n```",
		stallNames(won), strings.Join(lines, "\n"), hex.EncodeToString(s.secret))
	const name = "fair.webp"
	alt := "the ten nights of the fair, the stalls lighting up night by night, and the winners' ribbon"
	gallery := discord.NewMediaGallery(discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + name}, Description: alt})
	if err := m.sendFile(ctx, s.id, s.channel, brand.Card(brand.ColorOK, Name, "new year's morning", body, gallery), discord.NewFile(name, alt, bytes.NewReader(film))); err != nil {
		return err
	}
	// Who won is kept once it's been said: the match, the livery and the
	// codes wait on it.
	if err := saveWon(ctx, m.db, s.id, won); err != nil {
		return err
	}
	m.change(s.id, false, func(s *server) { s.won = won })
	if s.calls != 0 && s.calls != s.channel {
		if err := m.send(ctx, s.id, s.calls, brand.Card(brand.ColorOK, Name, "the midwinter fair", fmt.Sprintf("%s won the midwinter fair. the recap film is in <#%s>", stallNames(won), s.channel))); err != nil {
			m.log.Warn("fair: telling the server", "guild", s.id, "err", err)
		}
	}
	return nil
}

// match has pp match what the fair paid, by final place and then by
// nights played, and tells the fair channel.
func (m *Module) match(ctx context.Context, s server) error {
	sum, err := totals(ctx, m.db, s.id)
	if err != nil {
		return err
	}
	shares, err := m.finalShares(ctx, s, sum)
	if err != nil {
		return err
	}
	paid, done, err := m.Match(ctx, s.id, s.edition(), shares)
	if err != nil || done {
		return err
	}
	var total int64
	for _, p := range paid {
		total += p.PP
	}
	return m.send(ctx, s.id, s.channel, brand.Card(brand.ColorOK, Name, "the match",
		fmt.Sprintf("pp matched what the fair paid out: **%s pp** to %s, with more for higher-placed teams and for playing more nights\n-# paid once, and it counts toward the season's limit", core.Grouped(total), plural(len(paid), "member", "members"))))
}

// finalShares is everyone's weight in the match: their stall's place from
// the bottom times the nights they played. Admins and whoever left are
// out of it.
func (m *Module) finalShares(ctx context.Context, s server, sum [Stalls]int) ([]Share, error) {
	placed, err := loadPlaced(ctx, m.db, s.id)
	if err != nil {
		return nil, err
	}
	played, err := nightsPlayed(ctx, m.db, s.id)
	if err != nil {
		return nil, err
	}
	top, err := m.admins(ctx, s.id)
	if err != nil {
		return nil, err
	}
	var rank [Stalls]int
	for _, st := range standings(sum) {
		rank[st.stall] = st.place
	}
	var out []Share
	for u, p := range placed {
		if p.out || p.gone || top[u] || played[u] == 0 {
			continue
		}
		out = append(out, Share{User: u, Weight: int64((Stalls + 1 - rank[p.stall]) * played[u])})
	}
	slices.SortFunc(out, func(a, b Share) int { return int(b.Weight - a.Weight) })
	return out, nil
}

// livery gives the winners their role, made once and kept.
func (m *Module) livery(ctx context.Context, s server) error {
	r, _ := m.client()
	if r == nil {
		return errBooting
	}
	if len(s.won) == 0 {
		return nil
	}
	role := s.livery
	if role == 0 {
		if err := m.guard.Allow(s.id, guard.RoleWrite); err != nil {
			return err
		}
		none, colour := discord.Permissions(0), liveryColour
		made, err := r.CreateRole(s.id, discord.RoleCreate{Name: liveryName, Color: colour, Permissions: &none}, rest.WithCtx(ctx), rest.WithReason("fair: the midwinter fair's winners"))
		m.guard.Done(s.id, err)
		if err != nil {
			return err
		}
		role = made.ID
		if err := saveLivery(ctx, m.db, s.id, role); err != nil {
			return err
		}
		m.change(s.id, false, func(s *server) { s.livery = role })
	}
	placed, err := loadPlaced(ctx, m.db, s.id)
	if err != nil {
		return err
	}
	for u, p := range placed {
		if p.out || p.gone || !slices.Contains(s.won, p.stall) {
			continue
		}
		if err := m.guard.Allow(s.id, guard.FairRole); err != nil {
			return err
		}
		err := r.AddMemberRole(s.id, u, role, rest.WithCtx(ctx), rest.WithReason("fair: a winner"))
		m.guard.Done(s.id, err)
		if err != nil && !status(err, 404) {
			return err
		}
	}
	return nil
}

// drawCodes deals the prize codes an admin loaded among the winners who
// played enough nights, at random from the fair's secret, and says so
// without naming anyone.
func (m *Module) drawCodes(ctx context.Context, s server) error {
	free, err := freeCodes(ctx, m.db, s.id)
	if err != nil || len(free) == 0 || len(s.won) == 0 {
		return err
	}
	placed, err := loadPlaced(ctx, m.db, s.id)
	if err != nil {
		return err
	}
	played, err := nightsPlayed(ctx, m.db, s.id)
	if err != nil {
		return err
	}
	top, err := m.admins(ctx, s.id)
	if err != nil {
		return err
	}
	held, err := codeHolders(ctx, m.db, s.id, morning)
	if err != nil {
		return err
	}
	won, err := codeWins(ctx, m.db, s.id)
	if err != nil {
		return err
	}
	// Whoever holds one of the morning's was drawn on a try that failed
	// partway. Whoever won on a night is in, with fewer tickets.
	var who []snowflake.ID
	for u, p := range placed {
		if !p.out && !p.gone && !top[u] && !held[u] && slices.Contains(s.won, p.stall) && played[u] >= codesFrom {
			who = append(who, u)
		}
	}
	slices.Sort(who)
	winners := pickWinners(draw(s.secret, "codes", 0, 0), who, won, len(free))
	for i, u := range winners {
		if err := giveCode(ctx, m.db, free[i], u, morning); err != nil {
			return err
		}
	}
	n := len(winners) + len(held)
	if n == 0 {
		return nil
	}
	row := discord.NewActionRow(withEmoji(discord.NewPrimaryButton("is one mine?", id+":prize"), "pp_key"))
	return m.send(ctx, s.id, s.channel, brand.Card(brand.ColorOK, Name, "the prizes",
		fmt.Sprintf("%s drawn among %s who played %d nights or more. press the button to see if you won one. only you will see the answer", plural(n, "prize code was", "prize codes were"), stallNames(s.won), codesFrom), row))
}

// prize is the is one mine button.
func (m *Module) prize(ctx context.Context, e *events.ComponentInteractionCreate) error {
	codes, err := codesOf(ctx, m.db, *e.GuildID(), e.User().ID)
	if err != nil {
		return err
	}
	if len(codes) == 0 {
		return e.CreateMessage(private(brand.Card(brand.ColorIdle, Name, "the prizes", "you didn't win one this time")))
	}
	return e.CreateMessage(private(brand.Card(brand.ColorOK, Name, "your prize", "you won a prize code. keep it to yourself\n```\n"+strings.Join(codes, "\n")+"\n```")))
}

// askCodes is the prize codes button on /help.
func (m *Module) askCodes(e *events.ComponentInteractionCreate) error {
	return e.Modal(discord.ModalCreate{
		CustomID: id + ":codes",
		Title:    "the fair's prize codes",
		Components: []discord.LayoutComponent{
			discord.NewLabel("the codes, one per line", discord.TextInputComponent{
				CustomID: "codes", Style: discord.TextInputStyleParagraph, Required: true, MaxLength: 4000,
			}),
			discord.NewLabel("which night they're for, 1 to 10", discord.TextInputComponent{
				CustomID: "night", Style: discord.TextInputStyleShort, MaxLength: 2,
				Placeholder: "leave empty for new year's morning",
			}).WithDescription("a night's codes go to its top team when it's paid. any left over go to the winners on new year's morning"),
		},
	})
}

// loadCodes is the prize codes form.
func (m *Module) loadCodes(ctx context.Context, e *events.ModalSubmitInteractionCreate) error {
	if m.Admin == nil || !m.Admin(e) {
		return core.Tell("only this server's admins can add prize codes")
	}
	night := 0
	if t := strings.TrimSpace(e.Data.Text("night")); t != "" {
		n, err := strconv.Atoi(t)
		if err != nil || n < 1 || n > Nights {
			return core.Tell("the night is a number from 1 to 10, or empty for new year's morning")
		}
		if s := m.server(*e.GuildID()); m.stepDone(s.id, fmt.Sprintf("prizes:%d", n)) || s.dealt && !m.now().Before(s.paysAt(n).Add(resultsFor)) {
			return core.Tell(fmt.Sprintf("night %d's prizes were already drawn. pick a later night, or leave it empty for new year's morning", n))
		}
		night = n
	}
	n := 0
	for line := range strings.Lines(e.Data.Text("codes")) {
		code := strings.TrimSpace(line)
		if code == "" || len(code) > 200 {
			continue
		}
		added, err := addCode(ctx, m.db, *e.GuildID(), code, night)
		if err != nil {
			return err
		}
		if added {
			n++
		}
	}
	all, err := countCodes(ctx, m.db, *e.GuildID(), night)
	if err != nil {
		return err
	}
	when := "new year's morning, drawn among the winners"
	if night > 0 {
		when = fmt.Sprintf("night %d, drawn among its top team when it's paid", night)
	}
	return e.CreateMessage(discord.MessageCreate{Content: fmt.Sprintf("✓ %s added, %d in total for %s", plural(n, "code", "codes"), all, when),
		Flags: discord.MessageFlagEphemeral, AllowedMentions: core.NoPings()})
}

// FilmScreen is the fair as a film: the square lit for new year's, then
// the square at every other night's
// close, lit as the stalls stood then, and then the end, with the winners'
// ribbons.
func FilmScreen(byNight [][Stalls]int, sum [Stalls]int, won []int) ([]byte, error) {
	if pixel.Draft.Load() {
		return pixel.Animate(nil, nil, screenScale) // the placeholder, before anything is drawn
	}
	// It opens on the square lit for new year's.
	open := pixel.New(screenW, screenH)
	open.Picture(finaleArt(), image.Point{}, 1)
	open.Tab(image.Rect(4, 2, 140, 40), "midwinter fair")
	fs, beats := []*pixel.Canvas{open}, []int{2500}
	most := max(slices.Max(sum[:]), 1)
	for n, stood := range byNight {
		if n%2 == 0 {
			continue // every other night: each frame is near 400 KB
		}
		c := pixel.New(screenW, screenH)
		c.Picture(square(), image.Point{}, 1)
		for i := range Stalls {
			drawStall(c, at(i), stalls[i], bright(stood[i], most))
		}
		drawShutter(c, shutter)
		board(c, standings(stood))
		c.Tab(image.Rect(4, 2, 140, 40), "midwinter fair")
		tab := fmt.Sprintf("night %d", n+1)
		c.Tab(image.Rect(screenW-12-len(tab)*8, 2, screenW-4, 40), tab)
		fs, beats = append(fs, c), append(beats, 1000)
	}
	// The end is one frame held: the whole loop of the ladder would put the
	// film past what a message carries.
	end := ladderFrames(sum, "new year")[0]
	for _, w := range won {
		ribbon(end, at(w), stalls[w])
	}
	return pixel.Animate(append(fs, end), append(beats, 4000), screenScale)
}

// ribbon is a winner's rosette over its stall, in its colours.
func ribbon(c *pixel.Canvas, s int, st stall) {
	x, y := 3+s*slot+10, 40
	gold, a, b := c.Dye(liveryColour), c.Dye(st.awning[0]), c.Dye(st.awning[1])
	c.Fill(image.Rect(x+3, y+12, x+7, y+24), a)
	c.Fill(image.Rect(x+9, y+12, x+13, y+24), b)
	c.Fill(image.Rect(x, y, x+16, y+14), pixel.Shadow)
	c.Fill(image.Rect(x+1, y+1, x+15, y+13), gold)
	c.Fill(image.Rect(x+4, y+4, x+12, y+10), a)
}

// Storage.

// nightly is each night's lights, as the stalls stood at its close.
func nightly(ctx context.Context, db DB, guild snowflake.ID) ([][Stalls]int, error) {
	rows, err := db.Query(ctx, `select night, stall, sum(lights)::bigint from fair_light where guild_id = $1 and night between 1 and $2 group by night, stall`, int64(guild), Nights)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	each := make([][Stalls]int, Nights)
	for rows.Next() {
		var night, stall int
		var n int64
		if err := rows.Scan(&night, &stall, &n); err != nil {
			return nil, err
		}
		if stall >= 0 && stall < Stalls {
			each[night-1][stall] = int(n)
		}
	}
	for n := 1; n < Nights; n++ {
		for i := range Stalls {
			each[n][i] += each[n-1][i]
		}
	}
	return each, rows.Err()
}

// nightsPlayed is how many nights each member took part in: a clue and
// something more at their stall.
func nightsPlayed(ctx context.Context, db DB, guild snowflake.ID) (map[snowflake.ID]int, error) {
	rows, err := db.Query(ctx, `select user_id, count(distinct night) from (
		select user_id, night from fair_deed where guild_id = $1 group by user_id, night, stall
		having bool_or(kind in ('clue', 'present')) and bool_or(kind not in ('clue', 'present'))) t group by user_id`, int64(guild))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[snowflake.ID]int{}
	for rows.Next() {
		var u int64
		var n int
		if err := rows.Scan(&u, &n); err != nil {
			return nil, err
		}
		out[snowflake.ID(u)] = n
	}
	return out, rows.Err()
}

func saveWon(ctx context.Context, db DB, guild snowflake.ID, won []int) error {
	_, err := db.Exec(ctx, `update fair_guild set won = $2 where guild_id = $1`, int64(guild), won)
	return err
}

func saveLivery(ctx context.Context, db DB, guild, role snowflake.ID) error {
	_, err := db.Exec(ctx, `update fair_guild set livery_id = $2 where guild_id = $1`, int64(guild), int64(role))
	return err
}

func addCode(ctx context.Context, db DB, guild snowflake.ID, code string, night int) (bool, error) {
	tag, err := db.Exec(ctx, `insert into fair_code (guild_id, code, night) values ($1, $2, $3) on conflict do nothing`, int64(guild), code, night)
	return tag.RowsAffected() == 1, err
}

func countCodes(ctx context.Context, db DB, guild snowflake.ID, night int) (int, error) {
	var n int
	err := db.QueryRow(ctx, `select count(*) from fair_code where guild_id = $1 and night = $2`, int64(guild), night).Scan(&n)
	return n, err
}

// freeCodes is the codes not yet drawn, in the order they were loaded.
func freeCodes(ctx context.Context, db DB, guild snowflake.ID) ([]int64, error) {
	rows, err := db.Query(ctx, `select id from fair_code where guild_id = $1 and user_id = 0 order by id`, int64(guild))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// morning is drawn_on for a code drawn on new year's morning.
const morning = Nights + 1

func giveCode(ctx context.Context, db DB, code int64, user snowflake.ID, on int) error {
	_, err := db.Exec(ctx, `update fair_code set user_id = $2, drawn_on = $3 where id = $1 and user_id = 0`, code, int64(user), on)
	return err
}

// codeHolders is who has been given a code drawn on.
func codeHolders(ctx context.Context, db DB, guild snowflake.ID, on int) (map[snowflake.ID]bool, error) {
	rows, err := db.Query(ctx, `select distinct user_id from fair_code where guild_id = $1 and user_id <> 0 and drawn_on = $2`, int64(guild), on)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	out := map[snowflake.ID]bool{}
	for _, u := range ids {
		out[snowflake.ID(u)] = true
	}
	return out, err
}

// loadWon is who won, as saved.
func loadWon(ctx context.Context, db DB, guild snowflake.ID) ([]int, error) {
	var won []int16
	err := db.QueryRow(ctx, `select won from fair_guild where guild_id = $1`, int64(guild)).Scan(&won)
	out := make([]int, len(won))
	for i, w := range won {
		out[i] = int(w)
	}
	return out, err
}

func codesOf(ctx context.Context, db DB, guild, user snowflake.ID) ([]string, error) {
	rows, err := db.Query(ctx, `select code from fair_code where guild_id = $1 and user_id = $2 order by id`, int64(guild), int64(user))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
