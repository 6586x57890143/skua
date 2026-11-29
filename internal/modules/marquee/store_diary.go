package marquee

import (
	"context"
	"errors"
	"time"

	"github.com/disgoorg/snowflake/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// feedState is a diary feed due a read.
type feedState struct {
	name, etag, modified string
}

// dueFeed is the linked diary that's waited longest, if it was last read
// before since. A feed gone from letterboxd isn't read again until someone
// links it anew.
func dueFeed(ctx context.Context, db DB, since time.Time) (feedState, bool, error) {
	var f feedState
	err := db.QueryRow(ctx, `select l.name, coalesce(f.etag, ''), coalesce(f.last_modified, '')
		from (select distinct name from marquee_lb) l left join marquee_lb_feed f on f.name = l.name
		where coalesce(f.broken, false) = false and (f.polled_at is null or f.polled_at < $1)
		order by f.polled_at nulls first limit 1`, since).Scan(&f.name, &f.etag, &f.modified)
	if errors.Is(err, pgx.ErrNoRows) {
		return f, false, nil
	}
	return f, err == nil, err
}

// markFeed keeps when a feed was read and what it answered.
func markFeed(ctx context.Context, db DB, name, etag, modified string, at time.Time, broken bool) error {
	_, err := db.Exec(ctx, `insert into marquee_lb_feed (name, etag, last_modified, polled_at, broken) values ($1, $2, $3, $4, $5)
		on conflict (name) do update set etag = $2, last_modified = $3, polled_at = $4, broken = $5`, name, etag, modified, at, broken)
	return err
}

// keepDiary keeps a feed's entries, and is the ones it didn't have: an
// entry edited on letterboxd (a rating changed) is kept as it now is.
func keepDiary(ctx context.Context, db DB, name string, entries []entry) ([]entry, error) {
	var fresh []entry
	for _, e := range entries {
		var r *float32
		if e.rating > 0 {
			v := float32(e.rating)
			r = &v
		}
		// A row comes back only when it's new or changed (a rating edited on
		// letterboxd): an entry read again as it was is nothing to redraw.
		var got bool
		err := db.QueryRow(ctx, `insert into marquee_diary (name, guid, tmdb_id, watched_on, rating, liked, rewatch) values ($1, $2, $3, $4::date, $5, $6, $7)
			on conflict (name, guid) do update set tmdb_id = $3, watched_on = $4::date, rating = $5, liked = $6, rewatch = $7
			where (marquee_diary.tmdb_id, marquee_diary.watched_on, marquee_diary.rating, marquee_diary.liked, marquee_diary.rewatch)
				is distinct from (excluded.tmdb_id, excluded.watched_on, excluded.rating, excluded.liked, excluded.rewatch)
			returning true`, name, e.guid, e.film, day(e.watched), r, e.liked, e.rewatch).Scan(&got)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		fresh = append(fresh, e)
	}
	return fresh, nil
}

// link keeps a member's letterboxd name in a server. It's whoever had the
// name here already, 0 when nobody: one name, one member.
func link(ctx context.Context, db DB, guild, user snowflake.ID, name string, at time.Time) (snowflake.ID, error) {
	var holder int64
	err := db.QueryRow(ctx, `select user_id from marquee_lb where guild_id = $1 and name = $2`, int64(guild), name).Scan(&holder)
	switch {
	case err == nil && snowflake.ID(holder) != user:
		return snowflake.ID(holder), nil
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return 0, err
	}
	_, err = db.Exec(ctx, `insert into marquee_lb (guild_id, user_id, name, linked) values ($1, $2, $3, $4)
		on conflict (guild_id, user_id) do update set name = $3, linked = $4`, int64(guild), int64(user), name, at)
	if pe, ok := errors.AsType[*pgconn.PgError](err); ok && pe.Code == "23505" {
		// Someone took the name between the look and the link.
		if err := db.QueryRow(ctx, `select user_id from marquee_lb where guild_id = $1 and name = $2`, int64(guild), name).Scan(&holder); err != nil {
			return 0, err
		}
		return snowflake.ID(holder), nil
	}
	if err != nil {
		return 0, err
	}
	// Linked anew, a feed letterboxd had lost is read again.
	_, err = db.Exec(ctx, `update marquee_lb_feed set broken = false where name = $1`, name)
	return 0, err
}

// unlink is whether there was a link to take away.
func unlink(ctx context.Context, db DB, guild, user snowflake.ID) (bool, error) {
	tag, err := db.Exec(ctx, `delete from marquee_lb where guild_id = $1 and user_id = $2`, int64(guild), int64(user))
	return tag.RowsAffected() > 0, err
}

// linkedCounts is how many members link letterboxd in each server.
func linkedCounts(ctx context.Context, db DB) (map[snowflake.ID]int, error) {
	rows, err := db.Query(ctx, `select guild_id, count(*) from marquee_lb group by guild_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[snowflake.ID]int{}
	for rows.Next() {
		var g int64
		var n int
		if err := rows.Scan(&g, &n); err != nil {
			return nil, err
		}
		out[snowflake.ID(g)] = n
	}
	return out, rows.Err()
}

// day is a time's date in UTC, as a date the database takes whatever its
// session's zone.
func day(t time.Time) string { return t.UTC().Format("2006-01-02") }

// diaryLine is a linked member's letterboxd entry for a film.
type diaryLine struct {
	user   snowflake.ID
	rating float64
	liked  bool
}

// diaryFor is what a server's linked members logged of a film on
// letterboxd within a day of on, each member's latest.
func diaryFor(ctx context.Context, db DB, guild snowflake.ID, film int64, on time.Time) ([]diaryLine, error) {
	rows, err := db.Query(ctx, `select distinct on (l.user_id) l.user_id, coalesce(d.rating, 0)::float8, d.liked
		from marquee_lb l join marquee_diary d on d.name = l.name
		where l.guild_id = $1 and d.tmdb_id = $2 and d.watched_on between ($3::date - 1) and ($3::date + 1)
		order by l.user_id, d.watched_on desc`, int64(guild), film, day(on))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []diaryLine
	for rows.Next() {
		var d diaryLine
		var u int64
		if err := rows.Scan(&u, &d.rating, &d.liked); err != nil {
			return nil, err
		}
		d.user = snowflake.ID(u)
		out = append(out, d)
	}
	return out, rows.Err()
}

// lbHere is a film's rating among a server's linked members on letterboxd:
// each member's latest rating, averaged, and how many.
func lbHere(ctx context.Context, db DB, guild snowflake.ID, film int64) (avg float64, n int, err error) {
	err = db.QueryRow(ctx, `select coalesce(avg(r), 0)::float8, count(*) from (
			select distinct on (l.user_id) d.rating as r
			from marquee_lb l join marquee_diary d on d.name = l.name
			where l.guild_id = $1 and d.tmdb_id = $2 and d.rating is not null
			order by l.user_id, d.watched_on desc) x`, int64(guild), film).Scan(&avg, &n)
	return avg, n, err
}

// nightsLogged are the shown nights a diary entry belongs to: the same
// film within a day, in a server where the name is linked, with a wrap card
// to redraw.
func nightsLogged(ctx context.Context, db DB, name string, film int64, on time.Time) ([]night, error) {
	rows, err := db.Query(ctx, `select `+prefixed("n.", nightCols)+` from marquee_night n
		where n.state = 'done' and n.wrap_id <> 0 and n.tmdb_id = $2
		and (n.start_at at time zone 'UTC')::date between ($3::date - 1) and ($3::date + 1)
		and exists (select 1 from marquee_lb l where l.guild_id = n.guild_id and l.name = $1)`, name, film, day(on))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []night
	for rows.Next() {
		n, err := scanNight(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
