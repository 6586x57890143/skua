package fair

import (
	"context"
	"fmt"
	"math"
	"strconv"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
)

// Forgeries: from the eighth night a stall may spend lights to slip a
// false clue into a rival's case, one a night, and a stall takes one at
// most. skua writes it, so it's always one a team can find: with it in,
// nothing fits. The stall that names it gains lights and learns who sent
// it; a stall gets one guess a night.

const (
	forgeCost = 5
	nameGain  = 10
	kindForge = "forge"
	kindNamed = "named"
	deedForge = "forge"
	deedName  = "name"
)

func hasForgeries(night int) bool { return night >= forgeFrom && hasCase(night) }

// forgeNight is tonight, when it has forgeries, for whoever pressed.
func (m *Module) forgeNight(ctx context.Context, guild, user snowflake.ID) (server, int, int, error) {
	s, night, at, err := m.member(ctx, guild, user)
	if err == nil && !hasForgeries(night) {
		err = core.Tell(fmt.Sprintf("forgeries open on the eighth night, <t:%d:R>", s.opensAt(forgeFrom).Unix()))
	}
	return s, night, at, err
}

// openForge is the forge a clue button.
func (m *Module) openForge(ctx context.Context, e *events.ComponentInteractionCreate) error {
	_, night, at, err := m.forgeNight(ctx, *e.GuildID(), e.User().ID)
	if err != nil {
		return err
	}
	var opts []discord.StringSelectMenuOption
	for i, st := range stalls {
		if i != at {
			opts = append(opts, discord.NewStringSelectMenuOption("the "+st.name, strconv.Itoa(i)))
		}
	}
	body := fmt.Sprintf("slip a forged clue into a rival's case. it costs your stall %d lights, and if they name it they gain %d and learn it was you. your stall forges one a night, and a stall takes one at most, so be quick",
		forgeCost, boost(nameGain, night))
	row := discord.NewActionRow(discord.NewStringSelectMenu(fmt.Sprintf("%s:forgeat:%d", id, night), "whose case (it can't be taken back)", opts...))
	return e.CreateMessage(private(brand.Card(brand.ColorNotice, Name, "forge a clue", body, row)))
}

// forge is the choice of whose case.
func (m *Module) forge(ctx context.Context, e *events.ComponentInteractionCreate, args []string) error {
	vals := e.StringSelectMenuInteractionData().Values
	if len(args) != 1 || len(vals) != 1 {
		return errOld
	}
	night, err1 := strconv.Atoi(args[0])
	target, err2 := strconv.Atoi(vals[0])
	if err1 != nil || err2 != nil || target < 0 || target >= Stalls {
		return errOld
	}
	guild, user := *e.GuildID(), e.User().ID
	s, now, at, err := m.forgeNight(ctx, guild, user)
	switch {
	case err != nil:
		return err
	case now != night:
		return core.Tell("that night's case is closed")
	case target == at:
		return core.Tell("that's your own stall")
	}
	name := stalls[target].name
	c := m.caseFor(s, night, target)
	if _, ok := forgery(s.secret, c, night, target); !ok || c.decoy < 0 {
		return core.Tell("the " + name + "'s case won't take a forgery tonight. try another stall")
	}
	if err := e.DeferUpdateMessage(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), slow)
	defer cancel()
	m.signing.Lock()
	count, err := holders(ctx, m.db, guild, night, target)
	ok := false
	if err == nil && count[c.decoy] == 0 {
		ok, err = addForgery(ctx, m.db, guild, night, target, at, user)
		if ok {
			m.mu.Lock()
			m.forged[caseKey{guild, night, target}] = forged{from: at}
			m.mu.Unlock()
		}
	}
	m.signing.Unlock()
	// Paid for whenever it's pressed: the key makes it once, and a
	// forgery whose cost failed to land is paid for on the next press.
	cost := func() error {
		_, err := award(ctx, m.db, guild, light{night: night, stall: at, user: user, kind: kindForge, lights: -forgeCost, note: "a forgery", key: fmt.Sprintf("forge:%d:%d", night, at)}, math.MaxInt32)
		return err
	}
	switch {
	case err != nil:
		return err
	case count[c.decoy] > 0:
		return core.Tell("the " + name + " have seen too much of their deck tonight to slip one in")
	case !ok:
		if sent, err := forgedBy(ctx, m.db, guild, night, at); err != nil || sent {
			if err == nil {
				err = cost()
			}
			if err != nil {
				return err
			}
			return core.Tell("your stall has forged one tonight")
		}
		return core.Tell("the " + name + " already took one tonight")
	}
	if err := cost(); err != nil {
		return err
	}
	if err := addDeed(ctx, m.db, guild, night, at, user, deedForge, 0); err != nil {
		return err
	}
	m.hand(ctx, guild, night, at, user)
	m.redraw(guild)
	if ch := s.teams[at].channel; ch != 0 {
		body := fmt.Sprintf("<@%s> slipped a forged clue into the **%s**'s case, for %d lights. if they name it they gain %d and learn it was you", user, name, forgeCost, boost(nameGain, night))
		if err := m.send(ctx, guild, ch, brand.Card(brand.ColorNotice, Name, "a forgery", body)); err != nil {
			m.log.Warn("fair: posting a forgery", "guild", guild, "err", err)
		}
	}
	return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorOK, Name, "forged", "✓ it's in the "+name+"'s deck"))
}

// openNaming is the name a forgery button.
func (m *Module) openNaming(ctx context.Context, e *events.ComponentInteractionCreate) error {
	s, night, at, err := m.forgeNight(ctx, *e.GuildID(), e.User().ID)
	if err != nil {
		return err
	}
	c := m.caseFor(s, night, at)
	opts := make([]discord.StringSelectMenuOption, len(c.clues))
	for n := range opts {
		opts[n] = discord.NewStringSelectMenuOption(fmt.Sprintf("clue %d", n+1), strconv.Itoa(n+1))
	}
	body := fmt.Sprintf("if a rival slipped a forged clue into your deck tonight, name it: right, and your stall gains %d lights and learns who sent it. one guess a stall a night, and a forged clue is always one that doesn't fit with the rest", boost(nameGain, night))
	row := discord.NewActionRow(discord.NewStringSelectMenu(fmt.Sprintf("%s:named:%d", id, night), "which clue (it can't be taken back)", opts...))
	return e.CreateMessage(private(brand.Card(brand.ColorNotice, Name, "name a forgery", body, row)))
}

// nameForgery is the choice of which clue.
func (m *Module) nameForgery(ctx context.Context, e *events.ComponentInteractionCreate, args []string) error {
	vals := e.StringSelectMenuInteractionData().Values
	if len(args) != 1 || len(vals) != 1 {
		return errOld
	}
	night, err1 := strconv.Atoi(args[0])
	label, err2 := strconv.Atoi(vals[0])
	if err1 != nil || err2 != nil {
		return errOld
	}
	guild, user := *e.GuildID(), e.User().ID
	s, now, at, err := m.forgeNight(ctx, guild, user)
	if err != nil {
		return err
	}
	if now != night {
		return core.Tell("that night's case is closed")
	}
	if err := e.DeferUpdateMessage(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), slow)
	defer cancel()
	// Read in the lock a forgery lands under, so a guess is judged
	// against the deck as it is.
	m.signing.Lock()
	c := m.caseFor(s, night, at)
	n := -1
	for i := range c.clues {
		if c.label(i) == label {
			n = i
		}
	}
	ok := false
	if n >= 0 {
		ok, err = addNaming(ctx, m.db, guild, night, at, user, n)
	}
	m.signing.Unlock()
	switch {
	case n < 0:
		return errOld
	case err != nil:
		return err
	}
	gain := boost(nameGain, night)
	// Given whenever a right one is pressed, so a gain that failed to
	// land comes on the next.
	pay := func() error {
		_, err := award(ctx, m.db, guild, light{night: night, stall: at, user: user, kind: kindNamed, lights: gain, note: "named a forgery", key: fmt.Sprintf("named:%d:%d", night, at)}, math.MaxInt32)
		return err
	}
	if !ok {
		if was, err := namingOf(ctx, m.db, guild, night, at); err == nil && was == c.forged && c.forged >= 0 {
			if err := pay(); err != nil {
				return err
			}
		}
		return core.Tell("your stall has already named one tonight")
	}
	if err := addDeed(ctx, m.db, guild, night, at, user, deedName, 0); err != nil {
		return err
	}
	m.hand(ctx, guild, night, at, user)
	body := fmt.Sprintf("<@%s> named clue %d as forged. it wasn't", user, label)
	title := "not forged"
	if n == c.forged {
		if err := pay(); err != nil {
			return err
		}
		m.redraw(guild)
		title = "forged"
		body = fmt.Sprintf("<@%s> named clue %d as forged, and it was: the **%s** slipped it in. %s", user, label, stalls[c.from].name, lit(gain))
	}
	if ch := s.teams[at].channel; ch != 0 {
		if err := m.send(ctx, guild, ch, brand.Card(brand.ColorNotice, Name, title, body)); err != nil {
			m.log.Warn("fair: posting a naming", "guild", guild, "err", err)
		}
	}
	return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorOK, Name, title, body))
}

// Storage.

func addForgery(ctx context.Context, db DB, guild snowflake.ID, night, target, stall int, user snowflake.ID) (bool, error) {
	tag, err := db.Exec(ctx, `insert into fair_forgery (guild_id, night, target, stall, user_id) values ($1, $2, $3, $4, $5) on conflict do nothing`,
		int64(guild), night, target, stall, int64(user))
	return tag.RowsAffected() == 1, err
}

func addNaming(ctx context.Context, db DB, guild snowflake.ID, night, stall int, user snowflake.ID, n int) (bool, error) {
	tag, err := db.Exec(ctx, `insert into fair_naming (guild_id, night, stall, user_id, n) values ($1, $2, $3, $4, $5) on conflict do nothing`,
		int64(guild), night, stall, int64(user), n)
	return tag.RowsAffected() == 1, err
}

// forgedBy is whether stall sent a forgery on night.
func forgedBy(ctx context.Context, db DB, guild snowflake.ID, night, stall int) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, `select exists(select 1 from fair_forgery where guild_id = $1 and night = $2 and stall = $3)`, int64(guild), night, stall).Scan(&ok)
	return ok, err
}

// namingOf is the clue stall named on night, -1 for none.
func namingOf(ctx context.Context, db DB, guild snowflake.ID, night, stall int) (int, error) {
	n := -1
	err := db.QueryRow(ctx, `select coalesce(max(n), -1) from fair_naming where guild_id = $1 and night = $2 and stall = $3`, int64(guild), night, stall).Scan(&n)
	return n, err
}

// loadForgeries is every forgery skua knows of, for the cases to be drawn
// with after a restart.
func loadForgeries(ctx context.Context, db DB) (map[caseKey]forged, error) {
	rows, err := db.Query(ctx, `select guild_id, night, target, stall from fair_forgery`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[caseKey]forged{}
	for rows.Next() {
		var g int64
		var night, target, from int
		if err := rows.Scan(&g, &night, &target, &from); err != nil {
			return nil, err
		}
		out[caseKey{snowflake.ID(g), night, target}] = forged{from: from}
	}
	return out, rows.Err()
}
