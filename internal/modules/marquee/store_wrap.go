package marquee

import (
	"context"
	"strings"
	"time"

	"github.com/disgoorg/snowflake/v2"
)

// keepSeen writes how long each member sat in a night's voice channel. A
// count only grows: of two skuas during a deploy, the one that saw more
// wins. Whether it counted is settled by settle, never here.
func keepSeen(ctx context.Context, db DB, nid int64, seconds map[snowflake.ID]int) error {
	for user, sec := range seconds {
		if _, err := db.Exec(ctx, `insert into marquee_seen (night_id, user_id, seconds) values ($1, $2, $3)
			on conflict (night_id, user_id) do update set seconds = greatest(marquee_seen.seconds, excluded.seconds)`, nid, int64(user), sec); err != nil {
			return err
		}
	}
	return nil
}

// settle marks who came to a night from every count kept of it: need
// seconds or more.
func settle(ctx context.Context, db DB, nid int64, need int) error {
	_, err := db.Exec(ctx, `update marquee_seen set attended = seconds >= $2 where night_id = $1`, nid, need)
	return err
}

// seenOf is what was counted of a night so far, to go on from after a restart.
func seenOf(ctx context.Context, db DB, nid int64) (map[snowflake.ID]int, error) {
	rows, err := db.Query(ctx, `select user_id, seconds from marquee_seen where night_id = $1`, nid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[snowflake.ID]int{}
	for rows.Next() {
		var u int64
		var sec int
		if err := rows.Scan(&u, &sec); err != nil {
			return nil, err
		}
		out[snowflake.ID(u)] = sec
	}
	return out, rows.Err()
}

// came is who attended a night, longest sat first.
func came(ctx context.Context, db DB, nid int64) ([]snowflake.ID, error) {
	return ids(ctx, db, `select user_id from marquee_seen where night_id = $1 and attended order by seconds desc, user_id`, nid)
}

// ids is a query's one column of ids.
func ids(ctx context.Context, db DB, sql string, args ...any) ([]snowflake.ID, error) {
	rows, err := db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []snowflake.ID
	for rows.Next() {
		var u int64
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out = append(out, snowflake.ID(u))
	}
	return out, rows.Err()
}

// setWrap keeps a night's wrap card and who became an enjoyer or let it
// lapse that night, which the card keeps saying when it's redrawn.
func setWrap(ctx context.Context, db DB, nid int64, wrap snowflake.ID, gained, lost []snowflake.ID) error {
	_, err := db.Exec(ctx, `update marquee_night set wrap_id = $2, gained = $3, lost = $4 where id = $1`, nid, int64(wrap), int64s(gained), int64s(lost))
	return err
}

// changes are who became an enjoyer and who let it lapse the night nid ended.
func changes(ctx context.Context, db DB, nid int64) (gained, lost []snowflake.ID, err error) {
	var g, l []int64
	err = db.QueryRow(ctx, `select gained, lost from marquee_night where id = $1`, nid).Scan(&g, &l)
	return snowflakes(g), snowflakes(l), err
}

func int64s(xs []snowflake.ID) []int64 {
	out := make([]int64, len(xs))
	for i, x := range xs {
		out[i] = int64(x)
	}
	return out
}

func snowflakes(xs []int64) []snowflake.ID {
	out := make([]snowflake.ID, len(xs))
	for i, x := range xs {
		out[i] = snowflake.ID(x)
	}
	return out
}

// rate keeps a member's rating of a film, and logs the watch when it was a
// night's.
func rate(ctx context.Context, db DB, guild, user snowflake.ID, film int64, half int, nid int64, at time.Time) error {
	if _, err := db.Exec(ctx, `insert into marquee_rating (guild_id, user_id, tmdb_id, half_stars, at) values ($1, $2, $3, $4, $5)
		on conflict (guild_id, user_id, tmdb_id) do update set half_stars = $4, at = $5`, int64(guild), int64(user), film, half, at); err != nil {
		return err
	}
	if nid == 0 {
		return nil
	}
	_, err := db.Exec(ctx, `insert into marquee_log (guild_id, user_id, tmdb_id, watched_on, night_id, at)
		select guild_id, $2, tmdb_id, start_at::date, id, $3 from marquee_night where id = $1
		on conflict (night_id, user_id) where night_id is not null do nothing`, nid, int64(user), at)
	return err
}

// logWatch keeps a film a member watched on their own.
func logWatch(ctx context.Context, db DB, guild, user snowflake.ID, film int64, at time.Time) error {
	_, err := db.Exec(ctx, `insert into marquee_log (guild_id, user_id, tmdb_id, watched_on, at) values ($1, $2, $3, ($4::timestamptz)::date, $4)`,
		int64(guild), int64(user), film, at)
	return err
}

// standing is a film's ratings in a server: the average in stars, how many
// rated it, and how many nights showed it.
func standing(ctx context.Context, db DB, guild snowflake.ID, film int64) (avg float64, n, shown int, err error) {
	err = db.QueryRow(ctx, `select coalesce(avg(half_stars), 0)::float8, count(*),
		(select count(*) from marquee_night where guild_id = $1 and tmdb_id = $2 and state = 'done')
		from marquee_rating where guild_id = $1 and tmdb_id = $2`, int64(guild), film).Scan(&avg, &n, &shown)
	return avg / 2, n, shown, err
}

// streak is who attended at least need of the server's last of nights
// that counted attendance.
func streak(ctx context.Context, db DB, guild snowflake.ID, need, of int) (map[snowflake.ID]bool, error) {
	got, err := ids(ctx, db, `with last as (
			select id from marquee_night where guild_id = $1 and state = 'done' and voice_id <> 0 order by start_at desc limit $2)
		select user_id from marquee_seen where attended and night_id in (select id from last)
		group by user_id having count(*) >= $3`, int64(guild), of, need)
	return set(got), err
}

// enjoyers is who skua gave the enjoyer role in a server, and which role.
func enjoyers(ctx context.Context, db DB, guild snowflake.ID) (map[snowflake.ID]snowflake.ID, error) {
	rows, err := db.Query(ctx, `select user_id, role_id from marquee_enjoyer where guild_id = $1`, int64(guild))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[snowflake.ID]snowflake.ID{}
	for rows.Next() {
		var u, r int64
		if err := rows.Scan(&u, &r); err != nil {
			return nil, err
		}
		out[snowflake.ID(u)] = snowflake.ID(r)
	}
	return out, rows.Err()
}

func set(xs []snowflake.ID) map[snowflake.ID]bool {
	out := make(map[snowflake.ID]bool, len(xs))
	for _, x := range xs {
		out[x] = true
	}
	return out
}

func setEnjoyer(ctx context.Context, db DB, guild, user, role snowflake.ID, on bool, at time.Time) error {
	if on {
		_, err := db.Exec(ctx, `insert into marquee_enjoyer (guild_id, user_id, role_id, since) values ($1, $2, $3, $4) on conflict do nothing`, int64(guild), int64(user), int64(role), at)
		return err
	}
	_, err := db.Exec(ctx, `delete from marquee_enjoyer where guild_id = $1 and user_id = $2`, int64(guild), int64(user))
	return err
}

// shownNight is a past night with what came of it.
type shownNight struct {
	night
	came  int
	avg   float64 // the server's rating, in stars
	rated int
}

// history is a server's past nights, newest first, of one host or all (0).
func history(ctx context.Context, db DB, guild, host snowflake.ID, limit int) ([]shownNight, error) {
	rows, err := db.Query(ctx, `select `+prefixed("n.", nightCols)+`,
			(select count(*) from marquee_seen s where s.night_id = n.id and s.attended),
			coalesce((select avg(half_stars) from marquee_rating r where r.guild_id = n.guild_id and r.tmdb_id = n.tmdb_id), 0)::float8,
			(select count(*) from marquee_rating r where r.guild_id = n.guild_id and r.tmdb_id = n.tmdb_id)
		from marquee_night n where n.guild_id = $1 and n.state = 'done' and ($2::bigint = 0 or n.host_id = $2)
		order by n.start_at desc limit $3`, int64(guild), int64(host), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []shownNight
	for rows.Next() {
		var s shownNight
		var g, h, v, c, card, ev, th, wr int64
		if err := rows.Scan(&s.id, &g, &h, &s.film, &s.start, &s.end, &v, &c, &card, &ev, &th, &wr, &s.state, &s.reminded, &s.came, &s.avg, &s.rated); err != nil {
			return nil, err
		}
		s.guild, s.host, s.voice, s.channel = snowflake.ID(g), snowflake.ID(h), snowflake.ID(v), snowflake.ID(c)
		s.card, s.event, s.thread, s.wrap = snowflake.ID(card), snowflake.ID(ev), snowflake.ID(th), snowflake.ID(wr)
		s.avg /= 2
		out = append(out, s)
	}
	return out, rows.Err()
}

// totals is a server's shown nights and hours, of one host or all (0).
func totals(ctx context.Context, db DB, guild, host snowflake.ID) (nights int, hours float64, err error) {
	err = db.QueryRow(ctx, `select count(*), coalesce(sum(extract(epoch from (ended_at - started_at))), 0)::float8 / 3600
		from marquee_night where guild_id = $1 and state = 'done' and ($2::bigint = 0 or host_id = $2)`, int64(guild), int64(host)).Scan(&nights, &hours)
	return nights, hours, err
}

// prefixed is a column list with each column qualified.
func prefixed(p, cols string) string {
	parts := strings.Split(cols, ", ")
	for i := range parts {
		parts[i] = p + parts[i]
	}
	return strings.Join(parts, ", ")
}
