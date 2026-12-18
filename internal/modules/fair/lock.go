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
// middle of the square turns out to have a lock of nine emblems, in an
// order nobody has whole. Each case a stall solved told it one place on
// the lock, so a stall that solved them all opens it alone and one that
// didn't has to trade with the others, who may lie. A wrong try costs
// lights and says nothing more; the first three stalls in share the prize.

const (
	lockCost     = 5
	kindLock     = "lock"
	kindLockMiss = "lockmiss"
	// lockTries is the most wrong tries a stall has at the lock.
	lockTries = 6
)

// lockLights is what the first three stalls to open it win.
var lockLights = [...]int{50, 30, 20}

// caseNights are the nights with a case, in order: one place on the lock
// each.
func caseNights() []int {
	var out []int
	for n := 1; n <= Nights; n++ {
		if hasCase(n) {
			out = append(out, n)
		}
	}
	return out
}

// combination is the lock's: the emblem at each place.
func combination(secret []byte) []int { return draw(secret, "lock", 0, 0).Perm(Stalls) }

// told is what stall knows of the lock by the nights it solved: place to
// emblem.
func told(secret []byte, stall int, solved []int) map[int]int {
	combo, order := combination(secret), draw(secret, "lockfor", 0, stall).Perm(Stalls)
	out := map[int]int{}
	for j, n := range caseNights() {
		if slices.Contains(solved, n) {
			out[order[j]] = combo[order[j]]
		}
	}
	return out
}

// lockOpen is whether the tenth stall can be tried at now.
func (s server) lockOpen(now time.Time) bool {
	return s.dealt && len(s.secret) > 0 && !now.Before(s.lockOpens()) && now.Before(s.opens.Add(runs))
}

// lockMember is who pressed, at their stall, while the lock can be tried.
func (m *Module) lockMember(ctx context.Context, guild, user snowflake.ID) (server, int, error) {
	s := m.server(guild)
	if !s.lockOpen(m.now()) {
		if !s.dealt || m.now().Before(s.lockOpens()) {
			return s, 0, core.Tell(fmt.Sprintf("the tenth stall opens when the last night ends, <t:%d:R>", s.lockOpens().Unix()))
		}
		return s, 0, core.Tell("the tenth stall is closed again")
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
	solved, err := solvedNights(ctx, m.db, s.id, stall)
	if err != nil {
		return none, nil, err
	}
	known := told(s.secret, stall, solved)
	var lines []string
	for p := range Stalls {
		e, ok := known[p]
		if !ok {
			continue
		}
		lines = append(lines, fmt.Sprintf("**%s** the %s", ordinal(p+1), stalls[e].name))
	}
	body := fmt.Sprintf("the locked stall in the middle of the fair opens with the nine team emblems in the right order, and no team knows the whole order. every mystery your team solved told you one spot in it, and you solved %d of %d", len(solved), len(caseNights()))
	if len(lines) > 0 {
		body += "\n" + strings.Join(lines, "\n")
	}
	body += fmt.Sprintf("\nthe other teams know other spots, and they might tell you the truth. a wrong try costs your team %d lights and doesn't tell you anything. the first three teams to open it win %d, %d and %d lights\n-# it closes <t:%d:R>",
		lockCost, lockLights[0], lockLights[1], lockLights[2], s.opens.Add(runs).Unix())
	pic, err := LockScreen(known)
	if err != nil {
		return none, nil, err
	}
	const name = "lock.jpg"
	alt := fmt.Sprintf("the tenth stall's lock, with %d of its nine spots known", len(known))
	gallery := discord.NewMediaGallery(discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + name}, Description: alt})
	return brand.Card(brand.ColorNotice, Name, "the tenth stall", body, gallery, lockRow()), discord.NewFile(name, alt, bytes.NewReader(pic)), nil
}

// LockScreen is the lock with the places known: each its emblem, the rest
// a question.
func LockScreen(known map[int]int) ([]byte, error) {
	if pixel.Draft.Load() {
		return pixel.Animate(nil, nil, screenScale) // the placeholder, before anything is drawn
	}
	c := pixel.New(screenW, screenH)
	// The painting's lock hangs in the middle, so the places sit over the
	// awning above it.
	c.Picture(lockArt(), image.Point{}, 1)
	c.Window(image.Rect(4, 4, screenW-4, 86))
	c.Print(pixel.Bold, 14, 10, "the tenth stall's lock", pixel.Ink)
	for p := range Stalls {
		x := 14 + p*40
		c.Outline(image.Rect(x-2, 28, x+34, 64), pixel.Line)
		if e, ok := known[p]; ok {
			c.BigGrid(pixel.Fair[stalls[e].key], image.Pt(x, 30), 2)
		} else {
			c.BigGrid(unknown, image.Pt(x, 30), 2)
		}
		c.Print(pixel.Regular, x+10, 68, ordinal(p+1), pixel.Dim)
	}
	return c.Screen(screenScale)
}

// The lock's form: nine choices and a button, carried in the custom IDs.

type lockPicks [Stalls]int

func (p lockPicks) String() string {
	parts := make([]string, Stalls)
	for i, n := range p {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ".")
}

func parseLock(s string) (lockPicks, bool) {
	var p lockPicks
	parts := strings.Split(s, ".")
	if len(parts) != Stalls {
		return p, false
	}
	for i, v := range parts {
		n, err := strconv.Atoi(v)
		if err != nil || n < -1 || n >= Stalls {
			return p, false
		}
		p[i] = n
	}
	return p, true
}

func (p lockPicks) whole() bool { return !slices.Contains(p[:], -1) }

func lockForm(p lockPicks) discord.ContainerComponent {
	var rows []discord.ContainerSubComponent
	for at := range Stalls {
		opts := make([]discord.StringSelectMenuOption, Stalls)
		for e, st := range stalls {
			opts[e] = discord.NewStringSelectMenuOption("the "+st.name, strconv.Itoa(e)).WithDefault(p[at] == e)
		}
		rows = append(rows, discord.NewActionRow(discord.NewStringSelectMenu(fmt.Sprintf("%s:lockpick:%d:%s", id, at, p), ordinal(at+1)+" spot", opts...)))
	}
	rows = append(rows, discord.NewActionRow(withEmoji(discord.NewPrimaryButton("try it", fmt.Sprintf("%s:lockgo:%s", id, p)), "pp_key").WithDisabled(!p.whole())))
	return brand.Card(brand.ColorNotice, Name, "the lock", fmt.Sprintf("pick the emblem for each spot, then try it. a wrong try costs your team %d lights and doesn't tell you anything", lockCost), rows...)
}

// openLockForm is the try the lock button.
func (m *Module) openLockForm(ctx context.Context, e *events.ComponentInteractionCreate) error {
	if _, _, err := m.lockMember(ctx, *e.GuildID(), e.User().ID); err != nil {
		return err
	}
	var p lockPicks
	for i := range p {
		p[i] = -1
	}
	return e.CreateMessage(private(lockForm(p)))
}

// lockPick is one of the lock's choices.
func (m *Module) lockPick(ctx context.Context, e *events.ComponentInteractionCreate, args []string) error {
	vals := e.StringSelectMenuInteractionData().Values
	if len(args) != 2 || len(vals) != 1 {
		return errOld
	}
	at, err1 := strconv.Atoi(args[0])
	n, err2 := strconv.Atoi(vals[0])
	p, ok := parseLock(args[1])
	if err1 != nil || err2 != nil || !ok || at < 0 || at >= Stalls || n < 0 || n >= Stalls {
		return errOld
	}
	if _, _, err := m.lockMember(ctx, *e.GuildID(), e.User().ID); err != nil {
		return err
	}
	p[at] = n
	return e.UpdateMessage(discord.NewMessageUpdateV2(lockForm(p)))
}

// tryLock is the try it button.
func (m *Module) tryLock(ctx context.Context, e *events.ComponentInteractionCreate, args []string) error {
	if len(args) != 1 {
		return errOld
	}
	p, ok := parseLock(args[0])
	if !ok || !p.whole() {
		return errOld
	}
	guild, user := *e.GuildID(), e.User().ID
	s, at, err := m.lockMember(ctx, guild, user)
	if err != nil {
		return err
	}
	right := slices.Equal(p[:], combination(s.secret))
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
		return e.UpdateMessage(discord.NewMessageUpdateV2(brand.Card(brand.ColorWarn, Name, "the lock", fmt.Sprintf("it didn't open. that cost your team %d lights, and you have %d tries left", lockCost, lockTries-missed-1))))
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
	return e.UpdateMessage(discord.NewMessageUpdateV2(brand.Card(brand.ColorOK, Name, "the lock", "✓ it opens. "+body)))
}

// Storage.

// solvedNights is the nights stall solved its case.
func solvedNights(ctx context.Context, db DB, guild snowflake.ID, stall int) ([]int, error) {
	rows, err := db.Query(ctx, `select distinct night from fair_filing where guild_id = $1 and stall = $2 and signer <> 0 and right_n = 4 order by night`, int64(guild), stall)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int])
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
