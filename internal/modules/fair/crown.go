package fair

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"slices"
	"strings"
	"time"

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

// The crowns: once the fair opens, an admin crowns the team that pulled
// the most pranks, and once it's over the team that won it. Each of its
// members who pulled a prank, or played a night, gets a hoisted role, the
// queen's for whoever holds the server's queen role and the king's or the
// god's for everyone else, and a feat in /pp that stays. The roles stay
// too: /pp keeps each crown on free for months after the fair ends, then a
// week at a time paid from the purse.

// Crown is one of the crowns.
type Crown int

const (
	MischiefKing Crown = iota
	MischiefQueen
	WinterGod
	WinterGoddess
)

// crowns is a set of two crowns, the king's or god's and then the queen's.
type crowns struct {
	verb  string // its button and form
	title string // what's crowned
	won   string // what they won
	is    [2]Crown
	name  [2]string
	many  [2]string
	from  [2]int // each role's colour, into into
	into  int
	col   [2]string // where each role is kept
	art   string    // its icon in pixel.Icons
	// months is how long after the fair ends they're worn free.
	months  int
	winners func(context.Context, DB, server) ([]int, []snowflake.ID, error)
}

var (
	// The prank war's: mischief's purple, or the queen's pink, into gold.
	prankCrowns = crowns{
		verb: "crown", title: "the prank war", won: "won the prank war",
		is:   [2]Crown{MischiefKing, MischiefQueen},
		name: [2]string{"king of mischief", "queen of mischief"},
		many: [2]string{"kings of mischief", "queens of mischief"},
		from: [2]int{0x7B2FBE, 0xEA74C2}, into: 0xF2C14E,
		col: [2]string{"king_id", "queen_id"},
		art: "crown", months: 3, winners: prankWinners,
	}
	// The fair's: deep ice, or the queen's lilac, into frost, and the crown
	// itself cut from ice.
	winterCrowns = crowns{
		verb: "crownfair", title: "the fair", won: "won the midwinter fair",
		is:   [2]Crown{WinterGod, WinterGoddess},
		name: [2]string{"winter god", "winter goddess"},
		many: [2]string{"winter gods", "winter goddesses"},
		from: [2]int{0x2F6FDE, 0xB08CF0}, into: 0xC6F1FF,
		col: [2]string{"god_id", "goddess_id"},
		art: "crown_ice", months: 12, winners: fairWinners,
	}
)

// Feat records a crown in /pp, with its role worn free until until; nil
// without pp.
type Feat func(ctx context.Context, guild, user snowflake.ID, crown Crown, role snowflake.ID, until time.Time) error

// crownEnds is when s's crowns of k stop being free.
func (s server) crownEnds(k crowns) time.Time { return s.opens.Add(runs).AddDate(0, k.months, 0) }

// askCrown is a crown button: a form for the queen role. A form has to
// open within Discord's three seconds, so nothing is read.
func (m *Module) askCrown(e *events.ComponentInteractionCreate, k crowns) error {
	return e.Modal(discord.ModalCreate{
		CustomID: id + ":" + k.verb,
		Title:    "crown " + k.title,
		Components: []discord.LayoutComponent{
			discord.NewLabel("the queen role", discord.NewRoleSelectMenu("queen", "pick the role").WithRequired(true)).
				WithDescription("winners with it are crowned " + k.name[1] + ", the rest " + k.name[0]),
		},
	})
}

// crowned is a crown form: the crowns given, and who got them.
func (m *Module) crowned(ctx context.Context, e *events.ModalSubmitInteractionCreate, k crowns) error {
	if m.Admin == nil || !m.Admin(e) {
		return core.Tell("only this server's admins can crown " + k.title)
	}
	s := m.server(*e.GuildID())
	if !s.dealt || m.now().Before(s.opens) {
		return core.Tell("the prank war is still on. crown its winners once the fair opens")
	}
	if k.verb == winterCrowns.verb && len(s.won) == 0 {
		return core.Tell(fmt.Sprintf("the fair isn't over yet. crown its winners once they're announced, <t:%d:R>", s.ends().Unix()))
	}
	picked, _ := e.Data.RoleSelectMenu("queen")
	if len(picked.Values) != 1 {
		return core.Tell("pick the queen role first")
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	// A crown is three calls a winner, past the interaction's own deadline.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*slow)
	defer cancel()
	tops, kings, queens, err := m.crown(ctx, s, k, picked.Values[0])
	if err != nil {
		return err
	}
	who := func(ids []snowflake.ID) string {
		var out []string
		for _, u := range ids {
			out = append(out, fmt.Sprintf("<@%d>", u))
		}
		return strings.Join(out, " ")
	}
	title := func(n int, one, many string) string {
		if n == 1 {
			return one
		}
		return many
	}
	body := fmt.Sprintf("%s %s. the crowns are free until <t:%d:D>, then a week at a time in /pp", stallNames(tops), k.won, s.crownEnds(k).Unix())
	if len(kings) > 0 {
		body += fmt.Sprintf("\n**%s:** %s", title(len(kings), k.name[0], k.many[0]), who(kings))
	}
	if len(queens) > 0 {
		body += fmt.Sprintf("\n**%s:** %s", title(len(queens), k.name[1], k.many[1]), who(queens))
	}
	return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorOK, Name, k.title+"'s crowns", body))
}

// crown gives the winning teams' players their crowns of k, making the roles
// the first time. It's safe to run again: nobody gets a crown twice, and
// anyone whose crown changed loses the other.
func (m *Module) crown(ctx context.Context, s server, k crowns, queen snowflake.ID) (tops []int, kings, queens []snowflake.ID, err error) {
	r, self := m.client()
	if r == nil {
		return nil, nil, nil, errBooting
	}
	tops, who, err := k.winners(ctx, m.db, s)
	if err != nil || len(who) == 0 {
		return tops, nil, nil, err
	}
	placed, err := loadPlaced(ctx, m.db, s.id)
	if err != nil {
		return nil, nil, nil, err
	}
	king, qn, err := m.crownRoles(ctx, r, s.id, self, k)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, u := range who {
		p, ok := placed[u]
		if !ok || p.out || p.gone || !slices.Contains(tops, p.stall) {
			continue
		}
		mem, err := r.GetMember(s.id, u, rest.WithCtx(ctx))
		if status(err, 404) {
			continue
		}
		if err != nil {
			return nil, nil, nil, err
		}
		is := slices.Contains(mem.RoleIDs, queen)
		give, drop, as := king, qn, k.is[0]
		if is {
			give, drop, as = qn, king, k.is[1]
		}
		if slices.Contains(mem.RoleIDs, drop) {
			if err := m.roleWrite(s.id, func() error {
				return r.RemoveMemberRole(s.id, u, drop, rest.WithCtx(ctx), rest.WithReason("fair: the other crown"))
			}); err != nil {
				return nil, nil, nil, err
			}
		}
		if !slices.Contains(mem.RoleIDs, give) {
			if err := m.roleWrite(s.id, func() error {
				return r.AddMemberRole(s.id, u, give, rest.WithCtx(ctx), rest.WithReason("fair: "+k.won))
			}); err != nil && !status(err, 404) {
				return nil, nil, nil, err
			}
		}
		if m.Feat != nil {
			if err := m.Feat(ctx, s.id, u, as, give, s.crownEnds(k)); err != nil {
				return nil, nil, nil, err
			}
		}
		if is {
			queens = append(queens, u)
		} else {
			kings = append(kings, u)
		}
	}
	return tops, kings, queens, nil
}

// roleWrite is one member's role changed, on the fair's role budget.
func (m *Module) roleWrite(guild snowflake.ID, do func() error) error {
	if err := m.guard.Allow(guild, guard.FairRole); err != nil {
		return err
	}
	err := do()
	m.guard.Done(guild, err)
	return err
}

// prankWinners is the stalls that pulled the most pranks, and everyone
// who pulled one for them, in order.
func prankWinners(ctx context.Context, db DB, s server) ([]int, []snowflake.ID, error) {
	rows, err := db.Query(ctx, `select from_stall, count(*) from fair_prank where guild_id = $1 group by from_stall`, int64(s.id))
	if err != nil {
		return nil, nil, err
	}
	var tops []int
	most := int64(0)
	for rows.Next() {
		var stall, n int64
		if err := rows.Scan(&stall, &n); err != nil {
			rows.Close()
			return nil, nil, err
		}
		switch {
		case n > most:
			tops, most = []int{int(stall)}, n
		case n == most:
			tops = append(tops, int(stall))
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(tops) == 0 {
		return nil, nil, err
	}
	slices.Sort(tops)
	stalls := make([]int16, len(tops))
	for i, t := range tops {
		stalls[i] = int16(t)
	}
	rows, err = db.Query(ctx, `select distinct user_id from fair_prank where guild_id = $1 and from_stall = any($2) order by user_id`, int64(s.id), stalls)
	if err != nil {
		return nil, nil, err
	}
	who, err := users(rows)
	return tops, who, err
}

// fairWinners is the stalls that won the fair, and everyone who played a
// night for them, in order.
func fairWinners(ctx context.Context, db DB, s server) ([]int, []snowflake.ID, error) {
	rows, err := db.Query(ctx, `select distinct user_id from (select user_id from fair_deed where guild_id = $1 and stall = any($2)
		group by user_id, night, stall having `+playedSQL+`) t order by user_id`, int64(s.id), s.won)
	if err != nil {
		return nil, nil, err
	}
	who, err := users(rows)
	return s.won, who, err
}

func users(rows pgx.Rows) ([]snowflake.ID, error) {
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (snowflake.ID, error) {
		var u int64
		err := r.Scan(&u)
		return snowflake.ID(u), err
	})
}

// crownRoles is k's two crowns, made, hoisted and moved just under skua's
// own highest role the first time, and kept. One deleted since is made again.
func (m *Module) crownRoles(ctx context.Context, r rest.Rest, guild, self snowflake.ID, k crowns) (king, queen snowflake.ID, err error) {
	var kid, qid int64
	err = m.db.QueryRow(ctx, `select `+k.col[0]+`, `+k.col[1]+` from fair_crown where guild_id = $1`, int64(guild)).Scan(&kid, &qid)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, err
	}
	king, queen = snowflake.ID(kid), snowflake.ID(qid)
	if king != 0 || queen != 0 {
		roles, err := r.GetRoles(guild, rest.WithCtx(ctx))
		if err != nil {
			return 0, 0, err
		}
		for _, id := range []*snowflake.ID{&king, &queen} {
			if !slices.ContainsFunc(roles, func(r discord.Role) bool { return r.ID == *id }) {
				*id = 0
			}
		}
	}
	if king != 0 && queen != 0 {
		return king, queen, nil
	}
	icon, err := k.icon()
	if err != nil {
		return 0, 0, err
	}
	// Each is kept as soon as it's made, so a try after one that failed
	// halfway makes only the other.
	keep := func() error {
		_, err := m.db.Exec(ctx, fmt.Sprintf(`insert into fair_crown (guild_id, %[1]s, %[2]s) values ($1, $2, $3)
			on conflict (guild_id) do update set %[1]s = excluded.%[1]s, %[2]s = excluded.%[2]s`, k.col[0], k.col[1]), int64(guild), int64(king), int64(queen))
		return err
	}
	makeRole := func(name string, from int) (snowflake.ID, error) {
		var made *discord.Role
		none := discord.Permissions(0)
		err := m.write(guild, func() (err error) {
			made, err = r.CreateRole(guild, discord.RoleCreate{
				Name: name, Permissions: &none, Hoist: true, Color: from,
				Colors: discord.RoleColors{PrimaryColor: from, SecondaryColor: &k.into},
				Icon:   discord.NewIconRaw(discord.IconTypePNG, icon),
			}, rest.WithCtx(ctx), rest.WithReason("fair: "+k.won))
			return err
		})
		if err != nil {
			return 0, err
		}
		return made.ID, nil
	}
	if king == 0 {
		if king, err = makeRole(k.name[0], k.from[0]); err != nil {
			return 0, 0, err
		}
		if err := keep(); err != nil {
			return 0, 0, err
		}
	}
	if queen == 0 {
		if queen, err = makeRole(k.name[1], k.from[1]); err != nil {
			return 0, 0, err
		}
		if err := keep(); err != nil {
			return 0, 0, err
		}
	}
	// Moving them is only for show: a failure leaves them low and is said
	// in the log, not to the admin.
	if err := m.raise(ctx, r, guild, self, queen, king); err != nil {
		m.log.Warn("fair: raising the crowns", "guild", guild, "err", err)
	}
	return king, queen, nil
}

// raise moves roles, first highest, just under skua's own highest role.
func (m *Module) raise(ctx context.Context, r rest.Rest, guild, self snowflake.ID, roles ...snowflake.ID) error {
	me, err := r.GetMember(guild, self, rest.WithCtx(ctx))
	if err != nil {
		return err
	}
	all, err := r.GetRoles(guild, rest.WithCtx(ctx))
	if err != nil {
		return err
	}
	top := 0
	for _, role := range all {
		if slices.Contains(me.RoleIDs, role.ID) {
			top = max(top, role.Position)
		}
	}
	var to []discord.RolePositionUpdate
	for i, role := range roles {
		to = append(to, discord.RolePositionUpdate{ID: role, Position: new(max(top-1-i, 1))})
	}
	return m.write(guild, func() error {
		_, err := r.UpdateRolePositions(guild, to, rest.WithCtx(ctx), rest.WithReason("fair: the crowns, where they show"))
		return err
	})
}

// write is one role made, moved or deleted, on the role budget.
func (m *Module) write(guild snowflake.ID, do func() error) error {
	if err := m.guard.Allow(guild, guard.RoleWrite); err != nil {
		return err
	}
	err := do()
	m.guard.Done(guild, err)
	return err
}

// icon is k's crown for the roles, eight pixels a cell on
// nothing.
func (k crowns) icon() ([]byte, error) {
	const scale = 8
	g := pixel.Icons[k.art]
	img := image.NewNRGBA(image.Rect(0, 0, len(g[0])*scale, len(g)*scale))
	for y, row := range g {
		for x := range len(row) {
			ink, ok := pixel.IconInks[row[x]]
			if !ok {
				continue
			}
			for dy := range scale {
				for dx := range scale {
					img.SetNRGBA(x*scale+dx, y*scale+dy, ink)
				}
			}
		}
	}
	var buf bytes.Buffer
	err := png.Encode(&buf, img)
	return buf.Bytes(), err
}
