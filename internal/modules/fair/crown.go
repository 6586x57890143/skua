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

// The prank war's crowns: once the fair opens, an admin crowns the team
// that pulled the most pranks. Each of its members who pulled one gets a
// hoisted role, queen of mischief for whoever holds the server's queen
// role and king of mischief for everyone else, and a feat in /pp that
// stays. The roles are deleted three months after the fair ends.

const (
	kingName, queenName = "king of mischief", "queen of mischief"
	crownFor            = 3 // months after the fair ends
)

// The crowns' colours: mischief's purple, or the queen's pink, into gold.
var (
	gold      = 0xF2C14E
	kingFrom  = 0x7B2FBE
	queenFrom = 0xEA74C2
)

// Feat records a crown in /pp; nil without pp.
type Feat func(ctx context.Context, guild, user snowflake.ID, queen bool) error

// crownEnds is when s's crowns are taken back.
func (s server) crownEnds() time.Time { return s.opens.Add(runs).AddDate(0, crownFor, 0) }

// askCrown is the crown the prank war button: a form for the queen role.
// A form has to open within Discord's three seconds, so nothing is read.
func (m *Module) askCrown(e *events.ComponentInteractionCreate) error {
	return e.Modal(discord.ModalCreate{
		CustomID: id + ":crown",
		Title:    "crown the prank war",
		Components: []discord.LayoutComponent{
			discord.NewLabel("the queen role", discord.NewRoleSelectMenu("queen", "pick the role").WithRequired(true)).
				WithDescription("winners with it are crowned queen of mischief, the rest king"),
		},
	})
}

// crowned is the crown form: the crowns given, and who got them.
func (m *Module) crowned(ctx context.Context, e *events.ModalSubmitInteractionCreate) error {
	if m.Admin == nil || !m.Admin(e) {
		return core.Tell("only this server's admins can crown the prank war")
	}
	s := m.server(*e.GuildID())
	if !s.dealt || m.now().Before(s.opens) {
		return core.Tell("the prank war is still on. crown its winners once the fair opens")
	}
	picked, _ := e.Data.RoleSelectMenu("queen")
	if len(picked.Values) != 1 {
		return core.Tell("pick the queen role first")
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	tops, kings, queens, err := m.crown(ctx, s, picked.Values[0])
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
	body := fmt.Sprintf("%s won the prank war. the crowns stay until <t:%d:D>", stallNames(tops), s.crownEnds().Unix())
	if len(kings) > 0 {
		body += fmt.Sprintf("\n**%s:** %s", title(len(kings), kingName, "kings of mischief"), who(kings))
	}
	if len(queens) > 0 {
		body += fmt.Sprintf("\n**%s:** %s", title(len(queens), queenName, "queens of mischief"), who(queens))
	}
	return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorOK, Name, "the prank war's crowns", body))
}

// crown gives the winning teams' pranksters their crowns, making the roles
// the first time. It's safe to run again: nobody gets a crown twice, and
// anyone whose crown changed loses the other.
func (m *Module) crown(ctx context.Context, s server, queen snowflake.ID) (tops []int, kings, queens []snowflake.ID, err error) {
	r, self := m.client()
	if r == nil {
		return nil, nil, nil, errBooting
	}
	tops, who, err := prankWinners(ctx, m.db, s.id)
	if err != nil || len(who) == 0 {
		return tops, nil, nil, err
	}
	placed, err := loadPlaced(ctx, m.db, s.id)
	if err != nil {
		return nil, nil, nil, err
	}
	king, qn, err := m.crownRoles(ctx, r, s.id, self)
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
		give, drop := king, qn
		if is {
			give, drop = qn, king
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
				return r.AddMemberRole(s.id, u, give, rest.WithCtx(ctx), rest.WithReason("fair: won the prank war"))
			}); err != nil && !status(err, 404) {
				return nil, nil, nil, err
			}
		}
		if m.Feat != nil {
			if err := m.Feat(ctx, s.id, u, is); err != nil {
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
func prankWinners(ctx context.Context, db DB, guild snowflake.ID) ([]int, []snowflake.ID, error) {
	rows, err := db.Query(ctx, `select from_stall, count(*) from fair_prank where guild_id = $1 group by from_stall`, int64(guild))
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
	rows, err = db.Query(ctx, `select distinct user_id from fair_prank where guild_id = $1 and from_stall = any($2) order by user_id`, int64(guild), stalls)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var who []snowflake.ID
	for rows.Next() {
		var u int64
		if err := rows.Scan(&u); err != nil {
			return nil, nil, err
		}
		who = append(who, snowflake.ID(u))
	}
	return tops, who, rows.Err()
}

// crownRoles is the two crowns, made, hoisted and moved just under skua's
// own highest role the first time, and kept.
func (m *Module) crownRoles(ctx context.Context, r rest.Rest, guild, self snowflake.ID) (king, queen snowflake.ID, err error) {
	var k, q int64
	err = m.db.QueryRow(ctx, `select king_id, queen_id from fair_crown where guild_id = $1`, int64(guild)).Scan(&k, &q)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, err
	}
	king, queen = snowflake.ID(k), snowflake.ID(q)
	if king != 0 && queen != 0 {
		return king, queen, nil
	}
	icon, err := crownIcon()
	if err != nil {
		return 0, 0, err
	}
	// Each is kept as soon as it's made, so a try after one that failed
	// halfway makes only the other.
	keep := func() error {
		_, err := m.db.Exec(ctx, `insert into fair_crown (guild_id, king_id, queen_id) values ($1, $2, $3)
			on conflict (guild_id) do update set king_id = excluded.king_id, queen_id = excluded.queen_id`, int64(guild), int64(king), int64(queen))
		return err
	}
	makeRole := func(name string, from int) (snowflake.ID, error) {
		var made *discord.Role
		none := discord.Permissions(0)
		err := m.write(guild, func() (err error) {
			made, err = r.CreateRole(guild, discord.RoleCreate{
				Name: name, Permissions: &none, Hoist: true, Color: from,
				Colors: discord.RoleColors{PrimaryColor: from, SecondaryColor: &gold},
				Icon:   discord.NewIconRaw(discord.IconTypePNG, icon),
			}, rest.WithCtx(ctx), rest.WithReason("fair: the prank war's winners"))
			return err
		})
		if err != nil {
			return 0, err
		}
		return made.ID, nil
	}
	if king == 0 {
		if king, err = makeRole(kingName, kingFrom); err != nil {
			return 0, 0, err
		}
		if err := keep(); err != nil {
			return 0, 0, err
		}
	}
	if queen, err = makeRole(queenName, queenFrom); err != nil {
		return 0, 0, err
	}
	if err := keep(); err != nil {
		return 0, 0, err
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
		_, err := r.UpdateRolePositions(guild, to, rest.WithCtx(ctx), rest.WithReason("fair: the prank war's crowns, where they show"))
		return err
	})
}

// uncrown deletes the crowns when they run out.
func (m *Module) uncrown(ctx context.Context, s server) error {
	r, _ := m.client()
	if r == nil {
		return errBooting
	}
	var k, q int64
	err := m.db.QueryRow(ctx, `select king_id, queen_id from fair_crown where guild_id = $1`, int64(s.id)).Scan(&k, &q)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, role := range []int64{k, q} {
		if role == 0 {
			continue
		}
		if err := m.write(s.id, func() error {
			return r.DeleteRole(s.id, snowflake.ID(role), rest.WithCtx(ctx), rest.WithReason("fair: the prank war's crowns ran out"))
		}); err != nil && !status(err, 404) {
			return err
		}
	}
	_, err = m.db.Exec(ctx, `delete from fair_crown where guild_id = $1`, int64(s.id))
	return err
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

// crownIcon is the crown's icon for the roles, eight pixels a cell on
// nothing.
func crownIcon() ([]byte, error) {
	const scale = 8
	g := pixel.Icons["crown"]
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
