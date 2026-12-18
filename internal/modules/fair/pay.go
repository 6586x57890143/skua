package fair

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
)

// The fair's pay: when a night closes, everyone who took part that night
// is paid out of the contest fund, each weighted by the lights their stall
// won that night. pp does the paying, under its charter; the fair says who
// and how much each weighs. Admins play but aren't paid, so what they'd
// have had goes to everyone else.

// Share is a member's weight in a night's pay.
type Share struct {
	User   snowflake.ID
	Weight int64
}

// Paid is what a member was paid, in whole pp.
type Paid struct {
	User snowflake.ID
	PP   int64
}

// Pay pays night of the fair that opened on day fair out of the contest
// fund among shares, with left the nights still to pay, this one among
// them: pp's, wired in main. done is true when there's nothing to pay: it
// was paid already, or pp is off in the server.
type Pay func(ctx context.Context, guild snowflake.ID, fair int64, night, left int, shares []Share) (paid []Paid, done bool, err error)

// receiptLines is how many members one receipt names, well inside what a
// message may say.
const receiptLines = 50

// paysAt is when night is paid: at the next night's opening, so lights
// given in the hour between and a countersign pressed at the bell count.
func (s server) paysAt(night int) time.Time { return s.opensAt(night).Add(24 * time.Hour) }

// edition is which fair s is, told apart by the day it opened.
func (s server) edition() int64 { return s.opens.Unix() / 86400 }

// paying is how many nights from night on are paid, night among them.
func paying(night int) int {
	n := 0
	for k := night; k <= Nights; k++ {
		if hasCase(k) || k == christmas {
			n++
		}
	}
	return n
}

// payNight pays night and posts the receipts.
func (m *Module) payNight(ctx context.Context, s server, night int) error {
	// The snow's lights first: they weigh in the pay, and settling is
	// once however many times it's asked.
	if _, err := m.settleSnow(ctx, s, night); err != nil {
		return err
	}
	shares, at, err := m.shares(ctx, s, night)
	if err != nil {
		return err
	}
	paid, done, err := m.Pay(ctx, s.id, s.edition(), night, paying(night), shares)
	if err != nil || done {
		return err
	}
	byStall := map[int][]Paid{}
	var sum int64
	for _, p := range paid {
		byStall[at[p.User]] = append(byStall[at[p.User]], p)
		sum += p.PP
	}
	// Paid is paid; a receipt that fails is logged, and pp's ledger holds it.
	for i, t := range s.teams {
		ps := byStall[i]
		if len(ps) == 0 || t.channel == 0 {
			continue
		}
		slices.SortFunc(ps, func(a, b Paid) int { return int(b.PP - a.PP) })
		var lines []string
		for _, p := range ps {
			lines = append(lines, fmt.Sprintf("<@%s> %s pp", p.User, core.Grouped(p.PP)))
		}
		for part := range slices.Chunk(lines, receiptLines) {
			if err := m.send(ctx, s.id, t.channel, brand.Card(brand.ColorOK, Name, fmt.Sprintf("night %d's pay", night),
				strings.Join(part, "\n")+"\n-# paid from the contest fund, based on the lights your team won that night")); err != nil {
				m.log.Warn("fair: a receipt", "guild", s.id, "err", err)
			}
		}
	}
	if err := m.send(ctx, s.id, s.channel, brand.Card(brand.ColorOK, Name, fmt.Sprintf("night %d's pay", night),
		fmt.Sprintf("**%s pp** from the contest fund went to %s who took part\n-# each team's payouts are posted in its own channel", core.Grouped(sum), plural(len(paid), "member", "members")))); err != nil {
		m.log.Warn("fair: the pay", "guild", s.id, "err", err)
	}
	return nil
}

// shares is who took part on night and what each weighs, their stall's
// lights that night, and each one's stall. Admins, whoever left and
// whoever was taken out aren't paid.
func (m *Module) shares(ctx context.Context, s server, night int) ([]Share, map[snowflake.ID]int, error) {
	players, err := tookPartAll(ctx, m.db, s.id, night)
	if err != nil || len(players) == 0 {
		return nil, nil, err
	}
	lights, err := nightLights(ctx, m.db, s.id, night)
	if err != nil {
		return nil, nil, err
	}
	places, err := loadPlaced(ctx, m.db, s.id)
	if err != nil {
		return nil, nil, err
	}
	admins, err := m.admins(ctx, s.id)
	if err != nil {
		return nil, nil, err
	}
	var out []Share
	at := map[snowflake.ID]int{}
	for _, pl := range players {
		p, ok := places[pl.user]
		if !ok || p.out || p.gone || admins[pl.user] || lights[pl.stall] <= 0 {
			continue
		}
		// Moved mid-night and played at both: the first stall's is enough.
		if _, twice := at[pl.user]; twice {
			continue
		}
		out = append(out, Share{User: pl.user, Weight: int64(lights[pl.stall])})
		at[pl.user] = pl.stall
	}
	return out, at, nil
}

// nightLights is every stall's lights won on night.
func nightLights(ctx context.Context, db DB, guild snowflake.ID, night int) (out [Stalls]int, err error) {
	rows, err := db.Query(ctx, `select stall, sum(lights) from fair_light where guild_id = $1 and night = $2 group by stall`, int64(guild), night)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var at, n int
		if err := rows.Scan(&at, &n); err != nil {
			return out, err
		}
		if at >= 0 && at < Stalls {
			out[at] = n
		}
	}
	return out, rows.Err()
}

// admins is who in guild is an admin as skua's router has it: its owner,
// skua's operators and anyone with a role that grants administrator.
func (m *Module) admins(ctx context.Context, guild snowflake.ID) (map[snowflake.ID]bool, error) {
	r, _ := m.client()
	if r == nil {
		return nil, errBooting
	}
	g, err := r.GetGuild(guild, false, rest.WithCtx(ctx))
	if err != nil {
		return nil, err
	}
	roles, err := r.GetRoles(guild, rest.WithCtx(ctx))
	if err != nil {
		return nil, err
	}
	top := map[snowflake.ID]bool{}
	for _, role := range roles {
		if role.Permissions.Has(discord.PermissionAdministrator) {
			top[role.ID] = true
		}
	}
	members, err := m.everyone(ctx, guild)
	if err != nil {
		return nil, err
	}
	out := map[snowflake.ID]bool{g.OwnerID: true}
	for _, mem := range members {
		if top[guild] || slices.ContainsFunc(mem.RoleIDs, func(r snowflake.ID) bool { return top[r] }) || m.Operators != nil && m.Operators(mem.User.ID) {
			out[mem.User.ID] = true
		}
	}
	return out, nil
}

// player is someone who took part on a night, and at which stall.
type player struct {
	user  snowflake.ID
	stall int
}

// tookPartAll is everyone who took a clue at a stall on night and did
// something more there.
func tookPartAll(ctx context.Context, db DB, guild snowflake.ID, night int) ([]player, error) {
	rows, err := db.Query(ctx, `select user_id, stall from fair_deed where guild_id = $1 and night = $2 group by user_id, stall
		having bool_or(kind in ('clue', 'present')) and bool_or(kind not in ('clue', 'present')) order by user_id, min(at)`, int64(guild), night)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []player
	for rows.Next() {
		var u int64
		var at int
		if err := rows.Scan(&u, &at); err != nil {
			return nil, err
		}
		out = append(out, player{snowflake.ID(u), at})
	}
	return out, rows.Err()
}
