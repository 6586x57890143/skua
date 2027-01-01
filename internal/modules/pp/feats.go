package pp

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/guard"
)

// Feats are things someone did once and keeps for good, written up the
// way an old MMO's feats of strength are: a name, what was done, and the
// reward. They show on the status card, and a crown on the screen.
//
// A feat may come with a role, worn free until a day and then a week at a
// time, paid from the purse. The fair's crowns sit high and hoisted
// where an admin put them, above the livery anchor, so they aren't
// liveries: skua still touches one only while it carries no permissions
// and is no integration's, checked from Discord before every write.

// The feats of the 2026 midwinter fair: the prank war's, earned before it,
// and its winners'.
const (
	FeatMischiefKing  = "mischief_king_2026"
	FeatMischiefQueen = "mischief_queen_2026"
	FeatWinterGod     = "winter_god_2026"
	FeatWinterGoddess = "winter_goddess_2026"
)

const (
	// crownWeek is a week of a crown, in hundredths of a pot day: half a
	// shot silk livery with a device, and no roll factor, since the
	// crowns are a few roles that take no room on it.
	crownWeek = 175
	// crownDays is what a week buys, and crownAhead how far ahead of
	// today a crown may be paid.
	crownDays, crownAhead = 7, 28
	// crownShows is how close to running out the button to keep it shows.
	crownShows = 7
)

type feat struct{ name, did, reward string }

var featText = map[string]feat{
	FeatMischiefKing: {"king of mischief",
		"pull a prank for the team that won the prank war, the 2026 midwinter fair's pre-event",
		"the king of mischief role, free until april 2027 and a week at a time after"},
	FeatMischiefQueen: {"queen of mischief",
		"pull a prank for the team that won the prank war, the 2026 midwinter fair's pre-event",
		"the queen of mischief role, free until april 2027 and a week at a time after"},
	FeatWinterGod: {"winter god",
		"play a night for the team that won the 2026 midwinter fair",
		"the winter god role, free until january 2028 and a week at a time after"},
	FeatWinterGoddess: {"winter goddess",
		"play a night for the team that won the 2026 midwinter fair",
		"the winter goddess role, free until january 2028 and a week at a time after"},
}

// rivals is each crown's other: someone holds one of the two at a time.
var rivals = map[string]string{
	FeatMischiefKing: FeatMischiefQueen, FeatMischiefQueen: FeatMischiefKing,
	FeatWinterGod: FeatWinterGoddess, FeatWinterGoddess: FeatWinterGod,
}

func isCrown(key string) bool { return rivals[key] != "" }

// featHeld is a feat someone holds, when it was earned, and its role:
// which, the day it's worn to and whether it's on now.
type featHeld struct {
	key   string
	at    time.Time
	role  snowflake.ID
	until int64
	worn  bool
}

// featBook is every feat held, by server and member.
type featBook struct {
	mu sync.Mutex
	by map[snowflake.ID]map[snowflake.ID][]featHeld
}

func (b *featBook) of(guild, user snowflake.ID) []featHeld {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.by[guild][user])
}

// put keeps e, in the place of the same feat if it's held already.
func (b *featBook) put(guild, user snowflake.ID, e featHeld) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.by == nil {
		b.by = map[snowflake.ID]map[snowflake.ID][]featHeld{}
	}
	if b.by[guild] == nil {
		b.by[guild] = map[snowflake.ID][]featHeld{}
	}
	held := b.by[guild][user]
	if i := slices.IndexFunc(held, func(h featHeld) bool { return h.key == e.key }); i >= 0 {
		held[i] = e
		return
	}
	b.by[guild][user] = append(held, e)
}

// crowns is user's crown feats that come with a role, the oldest first.
func (b *featBook) crowns(guild, user snowflake.ID) []featHeld {
	return slices.DeleteFunc(b.of(guild, user), func(h featHeld) bool { return !isCrown(h.key) || h.role == 0 })
}

// crown is user's crown key that comes with a role, or their oldest for "".
func (b *featBook) crown(guild, user snowflake.ID, key string) (featHeld, bool) {
	for _, h := range b.crowns(guild, user) {
		if key == "" || h.key == key {
			return h, true
		}
	}
	return featHeld{}, false
}

// Feat gives user the feat key in guild, once, with role worn free until
// the day until falls in (no role for 0). Given again, it keeps the later
// day. A crown takes the role off its rival's feat: someone holds one of
// the two at a time.
func (m *Module) Feat(ctx context.Context, guild, user snowflake.ID, key string, role snowflake.ID, until time.Time) error {
	if _, ok := featText[key]; !ok {
		return fmt.Errorf("pp: no feat %q", key)
	}
	day := int64(0)
	if role != 0 {
		day = DayOf(until)
	}
	var e featHeld
	rows, err := m.db.Query(ctx, `insert into pp_feat (guild_id, user_id, feat, role_id, until_day, worn) values ($1, $2, $3, $4, $5, $6)
		on conflict (guild_id, user_id, feat) do update set role_id = excluded.role_id, until_day = greatest(pp_feat.until_day, excluded.until_day), worn = excluded.worn
		returning at, until_day, worn`, int64(guild), int64(user), key, int64(role), day, role != 0)
	if err != nil {
		return err
	}
	for rows.Next() {
		err = rows.Scan(&e.at, &e.until, &e.worn)
	}
	rows.Close()
	if err == nil {
		err = rows.Err()
	}
	if err != nil {
		return err
	}
	e.key, e.role = key, role
	if other := rivals[key]; other != "" {
		if _, err := m.db.Exec(ctx, `update pp_feat set role_id = 0, worn = false where guild_id = $1 and user_id = $2 and feat = $3`, int64(guild), int64(user), other); err != nil {
			return err
		}
		for _, h := range m.feats.of(guild, user) {
			if h.key == other {
				h.role, h.worn = 0, false
				m.feats.put(guild, user, h)
			}
		}
	}
	m.feats.put(guild, user, e)
	return nil
}

// loadFeats reads every feat held into b.
func loadFeats(ctx context.Context, db DB, b *featBook) error {
	rows, err := db.Query(ctx, `select guild_id, user_id, feat, at, role_id, until_day, worn from pp_feat order by at`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var g, u, role int64
		var e featHeld
		if err := rows.Scan(&g, &u, &e.key, &e.at, &role, &e.until, &e.worn); err != nil {
			return err
		}
		e.role = snowflake.ID(role)
		b.put(snowflake.ID(g), snowflake.ID(u), e)
	}
	return rows.Err()
}

// crownIcon is crown key's icon: ice for the winter ones.
func crownIcon(key string) string {
	if key == FeatWinterGod || key == FeatWinterGoddess {
		return "crown_ice"
	}
	return "crown"
}

// crowned is the icon of held's latest crown, for the screen, "" for none.
func crowned(held []featHeld) string {
	icon := ""
	for _, e := range held {
		if isCrown(e.key) {
			icon = crownIcon(e.key)
		}
	}
	return icon
}

// featLines is held written up for the status card.
func featLines(held []featHeld) string {
	var b strings.Builder
	for _, e := range held {
		f, ok := featText[e.key]
		if !ok {
			continue
		}
		fmt.Fprintf(&b, "\n**feat of strength: %s**\n%s\n-# reward: %s. earned <t:%d:D>", f.name, f.did, f.reward, e.at.Unix())
		if e.role != 0 {
			if e.worn {
				fmt.Fprintf(&b, ", worn until <t:%d:D>", dayStart(e.until).Unix())
			} else {
				b.WriteString(", put away for now")
			}
		}
	}
	return b.String()
}

// crownPrice is a week of a crown.
func (st *state) crownPrice() int64 { return st.pot() * crownWeek / 100 }

// crownButtons is a button to keep or wear again each of user's crowns
// that's within a week of running out; nil when none is.
func (m *Module) crownButtons(guild, user snowflake.ID, today int64) discord.ContainerSubComponent {
	var row []discord.ActionRowSubComponent
	price := grouped(m.st.crownPrice() / unit)
	for _, h := range m.feats.crowns(guild, user) {
		if h.worn && h.until-today > crownShows {
			continue
		}
		label := "stay %s a week: %s pp"
		if !h.worn {
			label = "be %s again: %s pp"
		}
		row = append(row, withIcon(discord.NewSecondaryButton(fmt.Sprintf(label, featText[h.key].name, price), "pp:crown:"+h.key), crownIcon(h.key)))
	}
	if len(row) == 0 {
		return nil
	}
	return discord.NewActionRow(row...)
}

var (
	errNoCrown    = core.Tell("you don't hold a crown to wear")
	errCrownShort = core.Tell("you don't have enough pp for a week of your crown")
	errCrownAhead = core.Tell(fmt.Sprintf("your crown is paid for the next %d days already", crownAhead))
	errCrownMoved = core.Tell("your crown's role was changed by hand or deleted, so skua won't hand it out. ask an admin")
)

// crownSafe is whether skua may hand out role: it exists, isn't
// @everyone or an integration's, and carries no permissions.
func crownSafe(roles []discord.Role, guild, role snowflake.ID) bool {
	i := slices.IndexFunc(roles, func(r discord.Role) bool { return r.ID == role })
	return i >= 0 && role != guild && !roles[i].Managed && roles[i].Permissions == 0
}

// wearCrown pays a week of user's crown key and puts it on.
func (m *Module) wearCrown(ctx context.Context, guild, user snowflake.ID, key string) error {
	today := DayOf(m.now())
	s := m.st.server(guild)
	s.leasing.Lock()
	defer s.leasing.Unlock()
	h, ok := m.feats.crown(guild, user, key)
	if !ok {
		return errNoCrown
	}
	check := func(mem *member) error {
		switch {
		case mem.purse < m.st.crownPrice():
			return errCrownShort
		case h.worn && h.until+crownDays > today+crownAhead:
			return errCrownAhead
		}
		return nil
	}
	s.mu.Lock()
	err := check(m.st.member(s, guild, user, today))
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if m.rest == nil || m.self == 0 {
		return errNotStarted
	}
	roles, err := m.rest.GetRoles(guild, rest.WithCtx(ctx))
	if err != nil {
		return err
	}
	if !crownSafe(roles, guild, h.role) {
		return errCrownMoved
	}
	// Put on even when it's worn: it may have come off by hand, or with a
	// leave and a return.
	if err := m.write(guild, guard.MemberRole, func() error {
		return m.rest.AddMemberRole(guild, user, h.role, rest.WithCtx(ctx), rest.WithReason("pp: a crown worn a week"))
	}); err != nil {
		return err
	}
	s.mu.Lock()
	mem := m.st.member(s, guild, user, today)
	if err := check(mem); err != nil {
		s.mu.Unlock()
		if !h.worn {
			m.crownOff(ctx, guild, user, h.role, "a crown that wasn't paid for")
		}
		return err
	}
	price := m.st.crownPrice()
	from := today
	if h.worn {
		from = max(today, h.until)
	}
	h.until, h.worn = from+crownDays, true
	mem.purse -= price
	mem.dirty = true
	m.st.burn(s, user, today, reasonCrown, price, []int64{h.until})
	s.mu.Unlock()
	m.Save()
	m.feats.put(guild, user, h)
	_, err = m.db.Exec(ctx, `update pp_feat set until_day = $4, worn = true where guild_id = $1 and user_id = $2 and feat = $3`, int64(guild), int64(user), h.key, h.until)
	return err
}

// crownOff takes a crown's role off user, saying so if it can't.
func (m *Module) crownOff(ctx context.Context, guild, user, role snowflake.ID, why string) {
	err := m.write(guild, guard.MemberRole, func() error {
		err := m.rest.RemoveMemberRole(guild, user, role, rest.WithCtx(ctx), rest.WithReason("pp: "+why))
		if gone(err) {
			return nil
		}
		return err
	})
	if err != nil {
		m.log.Warn("pp: taking a crown off", "guild", guild, "err", err)
	}
}

// putAway takes off every crown that ran out, on the day turning. One
// whose role was changed by hand is left on and forgotten; one that
// fails is tried again the next day.
func (m *Module) putAway(ctx context.Context, today int64) {
	if m.rest == nil {
		return
	}
	m.feats.mu.Lock()
	type due struct {
		guild, user snowflake.ID
		h           featHeld
	}
	var dues []due
	for g, users := range m.feats.by {
		for u, held := range users {
			for _, h := range held {
				if h.role != 0 && h.worn && today >= h.until {
					dues = append(dues, due{g, u, h})
				}
			}
		}
	}
	m.feats.mu.Unlock()
	roles := map[snowflake.ID][]discord.Role{}
	for _, d := range dues {
		rs, ok := roles[d.guild]
		if !ok {
			var err error
			if rs, err = m.rest.GetRoles(d.guild, rest.WithCtx(ctx)); err != nil {
				m.log.Warn("pp: putting crowns away", "guild", d.guild, "err", err)
				continue
			}
			roles[d.guild] = rs
		}
		if crownSafe(rs, d.guild, d.h.role) {
			err := m.write(d.guild, guard.MemberRole, func() error {
				err := m.rest.RemoveMemberRole(d.guild, d.user, d.h.role, rest.WithCtx(ctx), rest.WithReason("pp: a crown's week ran out"))
				if gone(err) {
					return nil
				}
				return err
			})
			if err != nil {
				m.log.Warn("pp: putting a crown away", "guild", d.guild, "err", err)
				continue
			}
		}
		if _, err := m.db.Exec(ctx, `update pp_feat set worn = false where guild_id = $1 and user_id = $2 and feat = $3`, int64(d.guild), int64(d.user), d.h.key); err != nil {
			m.log.Warn("pp: putting a crown away", "guild", d.guild, "err", err)
			continue
		}
		d.h.worn = false
		m.feats.put(d.guild, d.user, d.h)
	}
}
