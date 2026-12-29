package fair

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"
	"github.com/jackc/pgx/v5"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/pixel"
)

// The tenth stall: when the last night closes, the shuttered stall in the
// middle of the square turns out to have a lock of ten numbers, one a
// night. A team that solved a night's mystery, or on christmas opened a
// present, is told that night's number, so a team without all ten has to
// trade with the others, who may lie. A night nobody earned is told to
// every team, or the lock could never open. Nothing about a number follows
// from the others and there are far more of them than tries, so it takes
// all ten nights. A wrong try costs lights and says nothing more; the first
// three stalls in share the prize.

const (
	lockCost     = 5
	kindLock     = "lock"
	kindLockMiss = "lockmiss"
	// lockTries is the most wrong tries a stall has at the lock.
	lockTries = 6
)

// lockLights is what the first three stalls to open it win.
var lockLights = [...]int{50, 30, 20}

// combination is the lock's: each night's number, four digits.
func combination(secret []byte) []int {
	r, out := draw(secret, "lock", 0, 0), make([]int, Nights)
	for i := range out {
		out[i] = 1000 + r.IntN(9000)
	}
	return out
}

// told is the numbers of nights, night to number.
func told(secret []byte, nights []int) map[int]int {
	combo, out := combination(secret), map[int]int{}
	for _, n := range nights {
		out[n] = combo[n-1]
	}
	return out
}

// lockOpen is whether the tenth stall can be tried at now.
func (s server) lockOpen(now time.Time) bool {
	return s.dealt && len(s.secret) > 0 && !now.Before(s.lockOpens()) && now.Before(s.opens.Add(runs))
}

// lockShut is why the lock can't be tried at now, or nil.
func (s server) lockShut(now time.Time) error {
	switch {
	case s.lockOpen(now):
		return nil
	case !s.dealt || now.Before(s.lockOpens()):
		return core.Tell(fmt.Sprintf("the tenth stall opens when the last night ends, <t:%d:R>", s.lockOpens().Unix()))
	}
	return core.Tell("the tenth stall is closed again")
}

// lockMember is who pressed, at their stall, while the lock can be tried.
func (m *Module) lockMember(ctx context.Context, guild, user snowflake.ID) (server, int, error) {
	s := m.server(guild)
	if err := s.lockShut(m.now()); err != nil {
		return s, 0, err
	}
	at, ok, err := place(ctx, m.db, guild, user)
	if err == nil && !ok {
		err = core.Tell("you need to be on a team for that. /fair stall explains how to join one")
	}
	return s, at, err
}

// lockRow is the tenth stall's buttons.
func lockRow() discord.ActionRowComponent {
	return discord.NewActionRow(
		withEmoji(discord.NewPrimaryButton("try the lock", id+":lock"), "fair_lock"),
		withEmoji(discord.NewSecondaryButton("send a note", id+":notes"), "pp_envelope"),
	)
}

// lockCard is what a stall knows of the lock, for its channel.
func (m *Module) lockCard(ctx context.Context, s server, stall int) (discord.ContainerComponent, *discord.File, error) {
	var none discord.ContainerComponent
	earned, free, err := lockNights(ctx, m.db, s.id, stall)
	if err != nil {
		return none, nil, err
	}
	known := told(s.secret, append(slices.Clone(earned), free...))
	var lines []string
	for n := 1; n <= Nights; n++ {
		if v, ok := known[n]; ok {
			line := fmt.Sprintf("**night %d** %d", n, v)
			if slices.Contains(free, n) {
				line += " (no team earned it, so every team gets it)"
			}
			lines = append(lines, line)
		}
	}
	body := fmt.Sprintf("the locked stall in the middle of the fair opens with ten numbers, one from each night, and it takes all ten. your team gets a night's number for solving its mystery, or on christmas night for opening a present. you earned %d of %d", len(earned), Nights)
	if len(lines) > 0 {
		body += "\n" + strings.Join(lines, "\n")
	}
	body += fmt.Sprintf("\na night's number is the same for every team, so trade for the ones you're missing. the other teams might tell you the truth. a wrong try costs your team %d lights and doesn't tell you anything. the first three teams to open it win %d, %d and %d lights\n-# it closes <t:%d:R>",
		lockCost, lockLights[0], lockLights[1], lockLights[2], s.opens.Add(runs).Unix())
	pic, err := LockScreen(known)
	if err != nil {
		return none, nil, err
	}
	const name = "lock.jpg"
	alt := fmt.Sprintf("the tenth stall's lock, with %d of its ten numbers known", len(known))
	gallery := discord.NewMediaGallery(discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + name}, Description: alt})
	return brand.Card(brand.ColorNotice, Name, "the tenth stall", body, gallery, lockRow()), discord.NewFile(name, alt, bytes.NewReader(pic)), nil
}

// LockScreen is the lock with the numbers known by night, the rest a
// question.
func LockScreen(known map[int]int) ([]byte, error) {
	if pixel.Draft.Load() {
		return pixel.Animate(nil, nil, screenScale) // the placeholder, before anything is drawn
	}
	c := pixel.New(screenW, screenH)
	// The painting's lock hangs in the middle, so the numbers sit over the
	// awning above it, five nights to a row.
	c.Picture(lockArt(), image.Point{}, 1)
	c.Window(image.Rect(4, 4, screenW-4, 86))
	c.Print(pixel.Bold, 14, 8, "the tenth stall's lock", pixel.Ink)
	for i := range Nights {
		x, y := 14+i%5*72, 27+i/5*28
		c.Outline(image.Rect(x, y, x+68, y+24), pixel.Line)
		c.Print(pixel.Regular, x+5, y+5, strconv.Itoa(i+1), pixel.Ink)
		number := "????"
		if v, ok := known[i+1]; ok {
			number = strconv.Itoa(v)
		}
		c.Print(pixel.Bold, x+27, y+5, number, pixel.Ink)
	}
	return c.Screen(screenScale)
}

// parseLock is ten numbers of four digits, in order, however they're
// spaced.
func parseLock(text string) ([]int, bool) {
	parts := strings.FieldsFunc(text, func(r rune) bool { return r < '0' || r > '9' })
	if len(parts) != Nights {
		return nil, false
	}
	var out []int
	for _, v := range parts {
		n, err := strconv.Atoi(v)
		if err != nil || len(v) != 4 {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

// openLockForm is the try the lock button. A form has to open within
// Discord's three seconds, so whose team it is waits until it's sent.
func (m *Module) openLockForm(e *events.ComponentInteractionCreate) error {
	if err := m.server(*e.GuildID()).lockShut(m.now()); err != nil {
		return err
	}
	return e.Modal(discord.ModalCreate{
		CustomID: id + ":lock",
		Title:    "the tenth stall's lock",
		Components: []discord.LayoutComponent{discord.NewLabel("the ten numbers, night 1 to night 10", discord.TextInputComponent{
			CustomID: "numbers", Style: discord.TextInputStyleParagraph, Required: true, MaxLength: 200, Placeholder: "ten four-digit numbers with spaces between them",
		}).WithDescription(fmt.Sprintf("a wrong try costs your team %d lights and doesn't tell you anything", lockCost))},
	})
}

// tryLock is the lock's form.
func (m *Module) tryLock(ctx context.Context, e *events.ModalSubmitInteractionCreate) error {
	guild, user := *e.GuildID(), e.User().ID
	s, at, err := m.lockMember(ctx, guild, user)
	if err != nil {
		return err
	}
	tried, ok := parseLock(e.Data.Text("numbers"))
	if !ok {
		return core.Tell("the lock takes ten four-digit numbers in order, night 1 to night 10, with nothing else. that didn't cost a try")
	}
	right := slices.Equal(tried, combination(s.secret))
	// The prize is keyed, so a press after one whose prize failed to land
	// pays it, and a stall that has opened the lock is told so.
	prize := func(in int) error {
		if in > len(lockLights) {
			return nil
		}
		_, err := award(ctx, m.db, guild, light{night: finale, stall: at, user: user, kind: kindLock, lights: lockLights[in-1], note: "the tenth stall", key: fmt.Sprintf("lock:%d", at)}, math.MaxInt32)
		return err
	}
	m.signing.Lock()
	in, err := lockPlace(ctx, m.db, guild, at)
	missed := 0
	switch {
	case err != nil:
	case in > 0:
		if err = prize(in); err == nil {
			err = core.Tell("your team already opened it")
		}
	case right:
		in, err = openLock(ctx, m.db, guild, at, user)
	default:
		// A wrong try is paid for in the lock, and a stall has only so
		// many, so nobody can run their own stall's lights down.
		if missed, err = lockMisses(ctx, m.db, guild, at); err == nil && missed >= lockTries {
			err = core.Tell(fmt.Sprintf("your team has used all %d tries and can't try again", lockTries))
		} else if err == nil {
			_, err = award(ctx, m.db, guild, light{night: finale, stall: at, user: user, kind: kindLockMiss, lights: -lockCost, note: "a wrong try at the lock", key: fmt.Sprintf("lockmiss:%d:%d", at, missed+1)}, math.MaxInt32)
		}
	}
	m.signing.Unlock()
	if err != nil {
		return err
	}
	if !right {
		m.redraw(guild)
		if ch := s.teams[at].channel; ch != 0 {
			if err := m.send(ctx, guild, ch, brand.Card(brand.ColorWarn, Name, "the lock", fmt.Sprintf("<@%s> tried the lock and it didn't open. %d lights", user, -lockCost))); err != nil {
				m.log.Warn("fair: posting a try", "guild", guild, "err", err)
			}
		}
		return e.CreateMessage(private(brand.Card(brand.ColorWarn, Name, "the lock", fmt.Sprintf("it didn't open. that cost your team %d lights, and you have %s left\n-# you tried %s", lockCost, plural(lockTries-missed-1, "try", "tries"), strings.Trim(fmt.Sprint(tried), "[]")))))
	}
	body := fmt.Sprintf("the **%s** opened the tenth stall, %s to do it", stalls[at].name, ordinal(in))
	if in <= len(lockLights) {
		if err := prize(in); err != nil {
			return err
		}
		m.redraw(guild)
		body += ": " + lit(lockLights[in-1])
	}
	if err := m.send(ctx, guild, s.channel, brand.Card(brand.ColorOK, Name, "the tenth stall", body)); err != nil {
		m.log.Warn("fair: posting the lock", "guild", guild, "err", err)
	}
	return e.CreateMessage(private(brand.Card(brand.ColorOK, Name, "the lock", "✓ it opens. "+body)))
}

// Storage.

// lockNights is the nights whose numbers stall earned, and those no stall
// did, which every stall is told.
func lockNights(ctx context.Context, db DB, guild snowflake.ID, stall int) (earned, free []int, err error) {
	rows, err := db.Query(ctx, `select night, bool_or(stall = $2) from (
			select night, stall from fair_filing where guild_id = $1 and signer <> 0 and right_n = 4
			union all select night, stall from fair_deed where guild_id = $1 and night = $3 and kind = $4
		) told group by night`, int64(guild), stall, christmas, deedPresent)
	if err != nil {
		return nil, nil, err
	}
	var night int
	var mine bool
	theirs := map[int]bool{}
	if _, err := pgx.ForEachRow(rows, []any{&night, &mine}, func() error {
		theirs[night] = true
		if mine {
			earned = append(earned, night)
		}
		return nil
	}); err != nil {
		return nil, nil, err
	}
	for n := 1; n <= Nights; n++ {
		if !theirs[n] {
			free = append(free, n)
		}
	}
	return earned, free, nil
}

// lockMisses is how many wrong tries stall has had.
func lockMisses(ctx context.Context, db DB, guild snowflake.ID, stall int) (int, error) {
	var n int
	err := db.QueryRow(ctx, `select count(*) from fair_light where guild_id = $1 and night = $2 and stall = $3 and kind = $4`, int64(guild), finale, stall, kindLockMiss).Scan(&n)
	return n, err
}

// lockPlace is the place stall opened the lock in, 0 for not yet.
func lockPlace(ctx context.Context, db DB, guild snowflake.ID, stall int) (int, error) {
	var in int
	err := db.QueryRow(ctx, `select coalesce(max(place), 0) from fair_lock where guild_id = $1 and stall = $2`, int64(guild), stall).Scan(&in)
	return in, err
}

// openLock writes stall in, after everyone before it.
func openLock(ctx context.Context, db DB, guild snowflake.ID, stall int, user snowflake.ID) (int, error) {
	var in int
	err := db.QueryRow(ctx, `insert into fair_lock (guild_id, stall, user_id, place)
		select $1::bigint, $2::smallint, $3::bigint, count(*) + 1 from fair_lock where guild_id = $1 returning place`, int64(guild), stall, int64(user)).Scan(&in)
	return in, err
}
