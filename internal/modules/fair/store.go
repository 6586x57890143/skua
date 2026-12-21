package fair

import (
	"context"
	"errors"
	"time"

	"github.com/disgoorg/snowflake/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// DB is the slice of a pool the fair uses.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// team is a stall's role and the channel its team talks in.
type team struct{ role, channel snowflake.ID }

// server is one server's fair as it is set up.
type server struct {
	id                       snowflake.ID
	category, channel, calls snowflake.ID
	ladder                   snowflake.ID // the ladder's message
	opens                    time.Time
	dealt                    bool
	// greeted is who was told of the deal: a bit a stall, then the server.
	greeted int
	// picked are the roles an admin picked, whether or not one matched.
	picked []snowflake.ID
	teams  [Stalls]team
	// secret is what every draw at the fair comes from, made at the deal.
	secret []byte
	// won is the stalls that won, once it's over, and livery their role.
	won    []int
	livery snowflake.ID
}

func loadServers(ctx context.Context, db DB) (map[snowflake.ID]server, error) {
	rows, err := db.Query(ctx, `select guild_id, category_id, channel_id, calls_id, ladder_id, opens_at, dealt, greeted, picked, secret, won, livery_id from fair_guild`)
	if err != nil {
		return nil, err
	}
	out := map[snowflake.ID]server{}
	for rows.Next() {
		var g, cat, ch, calls, ladder, livery int64
		var s server
		var picked []int64
		var won []int16
		if err := rows.Scan(&g, &cat, &ch, &calls, &ladder, &s.opens, &s.dealt, &s.greeted, &picked, &s.secret, &won, &livery); err != nil {
			rows.Close()
			return nil, err
		}
		s.id, s.category, s.channel, s.calls, s.ladder, s.livery = snowflake.ID(g), snowflake.ID(cat), snowflake.ID(ch), snowflake.ID(calls), snowflake.ID(ladder), snowflake.ID(livery)
		for _, w := range won {
			s.won = append(s.won, int(w))
		}
		for _, r := range picked {
			s.picked = append(s.picked, snowflake.ID(r))
		}
		out[s.id] = s
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = db.Query(ctx, `select guild_id, stall, role_id, channel_id from fair_team`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var g, role, ch int64
		var at int16
		if err := rows.Scan(&g, &at, &role, &ch); err != nil {
			return nil, err
		}
		if s, ok := out[snowflake.ID(g)]; ok && at >= 0 && at < Stalls {
			s.teams[at] = team{snowflake.ID(role), snowflake.ID(ch)}
			out[s.id] = s
		}
	}
	return out, rows.Err()
}

// saveServer writes a server's settings, never whether it was dealt or
// greeted, which each have their own claim, nor its ladder.
func saveServer(ctx context.Context, db DB, s server) error {
	picked := make([]int64, 0, len(s.picked))
	for _, r := range s.picked {
		picked = append(picked, int64(r))
	}
	_, err := db.Exec(ctx, `insert into fair_guild (guild_id, category_id, channel_id, calls_id, opens_at, picked) values ($1, $2, $3, $4, $5, $6)
		on conflict (guild_id) do update set category_id = $2, channel_id = $3, calls_id = $4, picked = $6`,
		int64(s.id), int64(s.category), int64(s.channel), int64(s.calls), s.opens, picked)
	return err
}

// saveTeams replaces a server's stalls in one statement.
func saveTeams(ctx context.Context, db DB, s server) error {
	at, roles, channels := make([]int16, Stalls), make([]int64, Stalls), make([]int64, Stalls)
	for i, t := range s.teams {
		at[i], roles[i], channels[i] = int16(i), int64(t.role), int64(t.channel)
	}
	_, err := db.Exec(ctx, `insert into fair_team (guild_id, stall, role_id, channel_id)
		select $1, * from unnest($2::smallint[], $3::bigint[], $4::bigint[])
		on conflict (guild_id, stall) do update set role_id = excluded.role_id, channel_id = excluded.channel_id`,
		int64(s.id), at, roles, channels)
	return err
}

// startDeal marks the server dealt and keeps the secret every draw comes
// from, once: false when it already was.
func startDeal(ctx context.Context, db DB, guild snowflake.ID, secret []byte) (bool, error) {
	tag, err := db.Exec(ctx, `update fair_guild set dealt = true, secret = $2 where guild_id = $1 and not dealt`, int64(guild), secret)
	return tag.RowsAffected() == 1, err
}

// greeted marks the stall or the server whose bit is who as told.
func greeted(ctx context.Context, db DB, guild snowflake.ID, who int) error {
	_, err := db.Exec(ctx, `update fair_guild set greeted = greeted | $2 where guild_id = $1`, int64(guild), who)
	return err
}

func saveLadder(ctx context.Context, db DB, guild, message snowflake.ID) error {
	_, err := db.Exec(ctx, `update fair_guild set ladder_id = $2 where guild_id = $1`, int64(guild), int64(message))
	return err
}

func dropServer(ctx context.Context, db DB, guild snowflake.ID) error {
	for _, t := range []string{"fair_prank", "fair_popup", "fair_word", "fair_predict", "fair_carol", "fair_post", "fair_cracker", "fair_tag", "fair_parcel", "fair_window", "fair_vote", "fair_lock", "fair_code", "fair_crown", "fair_note", "fair_forgery", "fair_naming", "fair_order", "fair_bell", "fair_deed", "fair_filing", "fair_step", "fair_light", "fair_member", "fair_team", "fair_guild"} {
		if _, err := db.Exec(ctx, "delete from "+t+" where guild_id = $1", int64(guild)); err != nil {
			return err
		}
	}
	return nil
}

// placed is someone's place at a stall.
type placed struct {
	user              snowflake.ID
	stall             int
	byHand, worn, out bool
	gone              bool
	at                time.Time
}

func loadPlaced(ctx context.Context, db DB, guild snowflake.ID) (map[snowflake.ID]placed, error) {
	rows, err := db.Query(ctx, `select user_id, stall, by_hand, worn, out, gone, placed_at from fair_member where guild_id = $1`, int64(guild))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[snowflake.ID]placed{}
	for rows.Next() {
		var u int64
		var p placed
		if err := rows.Scan(&u, &p.stall, &p.byHand, &p.worn, &p.out, &p.gone, &p.at); err != nil {
			return nil, err
		}
		p.user = snowflake.ID(u)
		out[p.user] = p
	}
	return out, rows.Err()
}

// place is someone's place, with ok false when they have none or were
// taken out of the fair.
func place(ctx context.Context, db DB, guild, user snowflake.ID) (at int, ok bool, err error) {
	err = db.QueryRow(ctx, `select stall from fair_member where guild_id = $1 and user_id = $2 and not out`, int64(guild), int64(user)).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return at, err == nil, err
}

// savePlaced writes places, new and changed, in one statement.
func savePlaced(ctx context.Context, db DB, guild snowflake.ID, ps []placed) error {
	if len(ps) == 0 {
		return nil
	}
	var users []int64
	var at []int16
	var hand, worn, out, gone []bool
	var when []time.Time
	for _, p := range ps {
		users, at = append(users, int64(p.user)), append(at, int16(p.stall))
		hand, worn, out = append(hand, p.byHand), append(worn, p.worn), append(out, p.out)
		gone, when = append(gone, p.gone), append(when, p.at)
	}
	_, err := db.Exec(ctx, `insert into fair_member (guild_id, user_id, stall, by_hand, worn, out, gone, placed_at)
		select $1, * from unnest($2::bigint[], $3::smallint[], $4::bool[], $5::bool[], $6::bool[], $7::bool[], $8::timestamptz[])
		on conflict (guild_id, user_id) do update set stall = excluded.stall, by_hand = excluded.by_hand,
			worn = excluded.worn, out = excluded.out, gone = excluded.gone, placed_at = excluded.placed_at`,
		int64(guild), users, at, hand, worn, out, gone, when)
	return err
}

// unwear has everyone at a stall given its role again: the one they had was
// deleted, and another stands for it.
func unwear(ctx context.Context, db DB, guild snowflake.ID, stall int) error {
	_, err := db.Exec(ctx, `update fair_member set worn = false where guild_id = $1 and stall = $2 and not out`, int64(guild), stall)
	return err
}

// heads is how many stand at each stall, whoever left the server aside.
func heads(ctx context.Context, db DB, guild snowflake.ID) (out [Stalls]int, err error) {
	return perStall(ctx, db, `select stall, count(*) from fair_member where guild_id = $1 and not out and not gone group by stall`, guild)
}

// totals is every stall's lights.
func totals(ctx context.Context, db DB, guild snowflake.ID) (out [Stalls]int, err error) {
	return perStall(ctx, db, `select stall, sum(lights) from fair_light where guild_id = $1 group by stall`, guild)
}

func perStall(ctx context.Context, db DB, sql string, guild snowflake.ID) (out [Stalls]int, err error) {
	rows, err := db.Query(ctx, sql, int64(guild))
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

// light is lights won or lost by a stall, and what for.
type light struct {
	night, stall int
	user         snowflake.ID
	kind         string
	lights       int
	note, key    string
}

// kindAward is lights an admin gave for a game of the server's own.
const kindAward = "award"

// award writes l when the stall's awards that night still come to most or
// less with it. False means they wouldn't, or that it's already written.
func award(ctx context.Context, db DB, guild snowflake.ID, l light, most int) (bool, error) {
	tag, err := db.Exec(ctx, `insert into fair_light (guild_id, night, stall, user_id, kind, lights, note, key)
		select $1::bigint, $2::smallint, $3::smallint, $4::bigint, $5::text, $6::integer, $7::text, $8::text
		where (select coalesce(sum(lights), 0) from fair_light where guild_id = $1 and night = $2 and stall = $3 and kind = $5) + $6 <= $9::bigint
		on conflict (guild_id, key) do nothing`,
		int64(guild), l.night, l.stall, int64(l.user), l.kind, l.lights, l.note, l.key, most)
	return tag.RowsAffected() == 1, err
}
