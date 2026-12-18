package fair

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
)

// Pop-ups: twice a night something turns up in the fair channel without
// warning and needs a crowd for ten minutes, from several teams. It isn't
// a race: everyone who comes in time counts, and if the crowd is big
// enough every team that sent someone wins.

const (
	kindPopup    = "popup"
	deedPopup    = "popup"
	popupsANight = 2
	popupLong    = 10 * time.Minute
	popupLights  = 4
	popupTeams   = 4
	popupFewest  = 6
	popupMost    = 20
)

// popupWindows is when in a night each pop-up can turn up, from the open:
// one in the european evening, one in the european day.
var popupWindows = [popupsANight][2]time.Duration{{time.Hour, 6 * time.Hour}, {16 * time.Hour, 22 * time.Hour}}

// popup is what turns up: its title, what it asks and what it says when
// enough came.
type popup struct{ title, ask, done string }

var popups = []popup{
	{"the choir needs voices", "the carolers outside the town hall are short of singers. step in and sing a verse with them", "the square is full of singing"},
	{"a reindeer got loose", "one of the sleigh reindeer slipped its harness and is wandering the stalls. help walk it back", "the reindeer is back in its harness"},
	{"the sleigh is stuck", "the delivery sleigh is stuck in a snowdrift by the gate. it needs people to push", "the sleigh is out and on its way"},
	{"lighting the big tree", "the big tree in the square is about to be lit, but only if there's a crowd to count down", "the tree is lit"},
	{"snow on the roofs", "heavy snow is piling up on the stall roofs. grab a broom and help sweep it off", "every roof is clear"},
	{"the bakery ran out", "the bakery has a line around the corner and nobody to carry trays. lend a hand", "the line is gone and everyone got a bun"},
}

func popupKey(night, k int) string { return fmt.Sprintf("popup:%d:%d", night, k) }

// popupAt is when night's k-th pop-up turns up.
func (s server) popupAt(night, k int) time.Time {
	w := popupWindows[k]
	span := int64((w[1] - w[0] - popupLong) / time.Minute)
	return s.opensAt(night).Add(w[0] + time.Duration(draw(s.secret, "popup", night, k).Int64N(span))*time.Minute)
}

// popupOf is what night's k-th pop-up is.
func (s server) popupOf(night, k int) popup {
	order := draw(s.secret, "popups", 0, 0).Perm(len(popups))
	return popups[order[((night-1)*popupsANight+k)%len(popups)]]
}

// popupNeed is how many a pop-up needs, from how many played the night
// before: enough that it takes a crowd, never more than a busy night has.
func popupNeed(played int) int {
	if played == 0 {
		return 8
	}
	return min(popupMost, max(popupFewest, int(math.Round(float64(played)*0.15))))
}

// came is who came to a pop-up, by team.
type came map[int][]snowflake.ID

func (c came) people() (n int) {
	for _, us := range c {
		n += len(us)
	}
	return n
}

func (c came) full(need int) bool { return c.people() >= need && len(c) >= popupTeams }

// popupCard is a pop-up as it stands.
func popupCard(s server, night, k, need int, c came, now time.Time) discord.ContainerComponent {
	p, end := s.popupOf(night, k), s.popupAt(night, k).Add(popupLong)
	count := fmt.Sprintf("**%d of %d** people, from **%d of %d** teams", c.people(), need, len(c), popupTeams)
	switch {
	case c.full(need):
		return brand.Card(brand.ColorOK, Name, p.title, fmt.Sprintf("%s. %s\n✓ every team that sent someone wins %s", count, p.done, lit(boost(popupLights, night))))
	case !now.Before(end):
		short := max(need-c.people(), 0)
		why := plural(short, "more person", "more people")
		if short == 0 {
			why = plural(popupTeams-len(c), "more team", "more teams")
		}
		return brand.Card(brand.ColorIdle, Name, p.title, fmt.Sprintf("%s. it needed %s, so nobody wins this one", count, why))
	}
	body := fmt.Sprintf("%s. it takes %d people from at least %d teams, and if enough come every team that sent someone wins %s\n%s\n-# it ends <t:%d:R>",
		p.ask, need, popupTeams, lit(boost(popupLights, night)), count, end.Unix())
	return brand.Card(brand.ColorNotice, Name, p.title, body,
		discord.NewActionRow(withEmoji(discord.NewPrimaryButton("join in", fmt.Sprintf("%s:popup:%d:%d", id, night, k)), "fair_light")))
}

func loadCame(ctx context.Context, db DB, guild snowflake.ID, night, k int) (came, error) {
	rows, err := db.Query(ctx, `select stall, user_id from fair_popup where guild_id = $1 and night = $2 and k = $3 order by at`, int64(guild), night, k)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	c := came{}
	for rows.Next() {
		var st int
		var u int64
		if err := rows.Scan(&st, &u); err != nil {
			return nil, err
		}
		c[st] = append(c[st], snowflake.ID(u))
	}
	return c, rows.Err()
}

// popupNeedOf is how many night's pop-ups need, kept with the first so the
// two agree whatever happens to the night before's numbers.
func (m *Module) popupNeedOf(ctx context.Context, s server, night int) (int, error) {
	played := 0
	if night > 1 {
		ps, err := tookPartAll(ctx, m.db, s.id, night-1)
		if err != nil {
			return 0, err
		}
		played = len(ps)
	}
	return popupNeed(played), nil
}

// ringPopup puts a pop-up up in the fair channel.
func (m *Module) ringPopup(ctx context.Context, s server, night, k int) error {
	need, err := m.popupNeedOf(ctx, s, night)
	if err != nil {
		return err
	}
	msg, err := m.sendID(ctx, s.id, s.channel, popupCard(s, night, k, need, came{}, m.now()))
	if err != nil {
		return err
	}
	return savePost(ctx, m.db, s.id, popupKey(night, k), s.channel, msg)
}

// joinPopup is the join in button: once each, while it's open and not
// yet full. The one who fills it pays every team that came.
func (m *Module) joinPopup(ctx context.Context, e *events.ComponentInteractionCreate, args []string) error {
	if len(args) != 2 {
		return errOld
	}
	night, err1 := strconv.Atoi(args[0])
	k, err2 := strconv.Atoi(args[1])
	if err1 != nil || err2 != nil || k < 0 || k >= popupsANight {
		return errOld
	}
	guild, user := *e.GuildID(), e.User().ID
	s, tonight, at, err := m.smallNight(ctx, guild, user)
	if err != nil {
		return err
	}
	start := s.popupAt(night, k)
	if night != tonight || m.now().Before(start) || !m.now().Before(start.Add(popupLong)) {
		return core.Tell("that one's over")
	}
	need, err := m.popupNeedOf(ctx, s, night)
	if err != nil {
		return err
	}
	m.signing.Lock()
	c, err := loadCame(ctx, m.db, guild, night, k)
	if err == nil && c.full(need) {
		m.signing.Unlock()
		return core.Tell("enough people already came. it's done")
	}
	if err == nil {
		_, err = m.db.Exec(ctx, `insert into fair_popup (guild_id, night, k, user_id, stall) values ($1, $2, $3, $4, $5) on conflict do nothing`,
			int64(guild), night, k, int64(user), at)
	}
	if err == nil {
		c, err = loadCame(ctx, m.db, guild, night, k)
	}
	if err == nil && c.full(need) {
		err = m.payPopup(ctx, s, night, k, c)
	}
	m.signing.Unlock()
	if err != nil {
		return err
	}
	card := popupCard(s, night, k, need, c, m.now())
	err = e.UpdateMessage(edited(card))
	ctx = context.WithoutCancel(ctx)
	if derr := addDeed(ctx, m.db, guild, night, at, user, deedPopup, k); derr != nil {
		m.log.Warn("fair: a pop-up's deed", "guild", guild, "err", derr)
	} else {
		m.hand(ctx, guild, night, at, user)
	}
	return err
}

// payPopup pays every team that came to a full pop-up.
func (m *Module) payPopup(ctx context.Context, s server, night, k int, c came) error {
	m.awards.Lock()
	defer m.awards.Unlock()
	for st := range c {
		n := boost(popupLights, night)
		if _, err := award(ctx, m.db, s.id, light{night: night, stall: st, kind: kindPopup, lights: n, note: s.popupOf(night, k).title,
			key: fmt.Sprintf("%s:%d", popupKey(night, k), st)}, n*popupsANight); err != nil {
			return err
		}
	}
	m.redraw(s.id)
	return nil
}

// popupEnd shows how a pop-up that ran out of time went.
func (m *Module) popupEnd(ctx context.Context, s server, night, k int) error {
	need, err := m.popupNeedOf(ctx, s, night)
	if err != nil {
		return err
	}
	c, err := loadCame(ctx, m.db, s.id, night, k)
	if err != nil {
		return err
	}
	// Paid again in case the join that filled it failed partway: each
	// team's lights are written once.
	if c.full(need) {
		if err := m.payPopup(ctx, s, night, k, c); err != nil {
			return err
		}
	}
	ch, msg, err := loadPost(ctx, m.db, s.id, popupKey(night, k))
	if err != nil {
		return nil // never went up
	}
	// A card skua can't edit doesn't hold up the night's pay.
	if err := m.editMessage(ctx, s.id, ch, msg, popupCard(s, night, k, need, c, m.now())); err != nil {
		m.log.Warn("fair: ending a pop-up's card", "guild", s.id, "err", err)
	}
	return nil
}
