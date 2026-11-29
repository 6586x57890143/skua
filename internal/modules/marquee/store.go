package marquee

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/disgoorg/snowflake/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// DB is the slice of a pool marquee uses.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// settings is a server's marquee: where nights go and the roles.
type settings struct {
	channel, movieRole, enjoyerRole snowflake.ID
	need, of                        int
	// remind is how many minutes before a night skua reminds whoever is
	// interested in its event, 0 for never.
	remind int
}

func defaults() settings { return settings{need: 3, of: 5, remind: 60} }

// night is one movie night.
type night struct {
	id          int64
	guild, host snowflake.ID
	film        int64
	start, end  time.Time
	voice       snowflake.ID // 0: no voice channel, so an event out of discord
	channel     snowflake.ID // the movie channel its card is in
	card, event snowflake.ID
	thread      snowflake.ID
	wrap        snowflake.ID // the card posted when it ended
	reminded    bool         // whoever was interested has been reminded
	state       string       // scheduled, live, done, cancelled, missed
}

const (
	scheduled = "scheduled"
	live      = "live"
	done      = "done"
	cancelled = "cancelled"
	// missed is a night skua was away through: never started, so never
	// shown, and no film over is pinged for.
	missed = "missed"
)

func loadSettings(ctx context.Context, db DB) (map[snowflake.ID]settings, error) {
	rows, err := db.Query(ctx, `select guild_id, channel_id, movie_role, enjoyer_role, need, of_last, remind_minutes from marquee_guild`)
	if err != nil {
		return nil, err
	}
	out := map[snowflake.ID]settings{}
	for rows.Next() {
		var g, c, mr, er int64
		var need, of, remind int16
		if err := rows.Scan(&g, &c, &mr, &er, &need, &of, &remind); err != nil {
			rows.Close()
			return nil, err
		}
		out[snowflake.ID(g)] = settings{channel: snowflake.ID(c), movieRole: snowflake.ID(mr), enjoyerRole: snowflake.ID(er), need: int(need), of: int(of), remind: int(remind)}
	}
	return out, rows.Err()
}

func saveSettings(ctx context.Context, db DB, guild snowflake.ID, s settings) error {
	_, err := db.Exec(ctx, `insert into marquee_guild (guild_id, channel_id, movie_role, enjoyer_role, need, of_last, remind_minutes) values ($1, $2, $3, $4, $5, $6, $7)
		on conflict (guild_id) do update set channel_id = $2, movie_role = $3, enjoyer_role = $4, need = $5, of_last = $6, remind_minutes = $7`,
		int64(guild), int64(s.channel), int64(s.movieRole), int64(s.enjoyerRole), s.need, s.of, s.remind)
	return err
}

// hosts is every server's hosts and the role each one's nights ping.
func loadHosts(ctx context.Context, db DB) (map[snowflake.ID]map[snowflake.ID]snowflake.ID, error) {
	rows, err := db.Query(ctx, `select guild_id, user_id, role_id from marquee_host`)
	if err != nil {
		return nil, err
	}
	out := map[snowflake.ID]map[snowflake.ID]snowflake.ID{}
	for rows.Next() {
		var g, u, r int64
		if err := rows.Scan(&g, &u, &r); err != nil {
			rows.Close()
			return nil, err
		}
		if out[snowflake.ID(g)] == nil {
			out[snowflake.ID(g)] = map[snowflake.ID]snowflake.ID{}
		}
		out[snowflake.ID(g)][snowflake.ID(u)] = snowflake.ID(r)
	}
	return out, rows.Err()
}

func saveHost(ctx context.Context, db DB, guild, user, role snowflake.ID) error {
	_, err := db.Exec(ctx, `insert into marquee_host (guild_id, user_id, role_id) values ($1, $2, $3)
		on conflict (guild_id, user_id) do update set role_id = $3`, int64(guild), int64(user), int64(role))
	return err
}

func dropHost(ctx context.Context, db DB, guild, user snowflake.ID) error {
	_, err := db.Exec(ctx, `delete from marquee_host where guild_id = $1 and user_id = $2`, int64(guild), int64(user))
	return err
}

const nightCols = `id, guild_id, host_id, tmdb_id, start_at, end_at, voice_id, channel_id, card_id, event_id, thread_id, wrap_id, state, reminded_at is not null`

func scanNight(row pgx.Row) (night, error) {
	var n night
	var g, h, v, c, card, ev, th, wr int64
	err := row.Scan(&n.id, &g, &h, &n.film, &n.start, &n.end, &v, &c, &card, &ev, &th, &wr, &n.state, &n.reminded)
	n.guild, n.host, n.voice, n.channel = snowflake.ID(g), snowflake.ID(h), snowflake.ID(v), snowflake.ID(c)
	n.card, n.event, n.thread, n.wrap = snowflake.ID(card), snowflake.ID(ev), snowflake.ID(th), snowflake.ID(wr)
	return n, err
}

func insertNight(ctx context.Context, db DB, n night) (night, error) {
	return scanNight(db.QueryRow(ctx, `insert into marquee_night (guild_id, host_id, tmdb_id, start_at, end_at, voice_id, channel_id)
		values ($1, $2, $3, $4, $5, $6, $7) returning `+nightCols,
		int64(n.guild), int64(n.host), n.film, n.start, n.end, int64(n.voice), int64(n.channel)))
}

func getNight(ctx context.Context, db DB, id int64) (night, error) {
	return scanNight(db.QueryRow(ctx, `select `+nightCols+` from marquee_night where id = $1`, id))
}

// openNights is every night not over: scheduled or live.
func openNights(ctx context.Context, db DB) ([]night, error) {
	rows, err := db.Query(ctx, `select `+nightCols+` from marquee_night where state in ('scheduled', 'live') order by start_at`)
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

// setPosted keeps where a night's card and event are.
func setPosted(ctx context.Context, db DB, id int64, card, event snowflake.ID) error {
	_, err := db.Exec(ctx, `update marquee_night set card_id = $2, event_id = $3 where id = $1`, id, int64(card), int64(event))
	return err
}

func setThread(ctx context.Context, db DB, id int64, thread snowflake.ID) error {
	_, err := db.Exec(ctx, `update marquee_night set thread_id = $2 where id = $1`, id, int64(thread))
	return err
}

// errGone is a night that already moved on: someone else took the step.
var errGone = errors.New("marquee: the night already moved on")

// claim moves a night from one state to the next, once: of two skuas
// during a deploy, only one gets it, so nobody is pinged twice.
func claim(ctx context.Context, db DB, id int64, from, to string, at time.Time) (night, error) {
	col := "started_at"
	if to != live {
		col = "ended_at"
	}
	n, err := scanNight(db.QueryRow(ctx, `update marquee_night set state = $3, `+col+` = $4 where id = $1 and state = $2 returning `+nightCols, id, from, to, at))
	if errors.Is(err, pgx.ErrNoRows) {
		return night{}, errGone
	}
	return n, err
}

// claimStart moves a night from scheduled to live, once, running from start
// to end: its own times, or now on when it was started early.
func claimStart(ctx context.Context, db DB, id int64, at, start, end time.Time) (night, error) {
	n, err := scanNight(db.QueryRow(ctx, `update marquee_night set state = 'live', started_at = $2, start_at = $3, end_at = $4
		where id = $1 and state = 'scheduled' returning `+nightCols, id, at, start, end))
	if errors.Is(err, pgx.ErrNoRows) {
		return night{}, errGone
	}
	return n, err
}

// retime moves a night that hasn't started.
func retime(ctx context.Context, db DB, id int64, start, end time.Time) (night, error) {
	// A night moved is reminded of again, at its new time.
	n, err := scanNight(db.QueryRow(ctx, `update marquee_night set start_at = $2, end_at = $3,
		reminded_at = case when start_at = $2 then reminded_at end
		where id = $1 and state = 'scheduled' returning `+nightCols, id, start, end))
	if errors.Is(err, pgx.ErrNoRows) {
		return night{}, errGone
	}
	return n, err
}

// upcoming is a server's next nights, soonest first.
func upcoming(ctx context.Context, db DB, guild snowflake.ID, n int) ([]night, error) {
	rows, err := db.Query(ctx, `select `+nightCols+` from marquee_night where guild_id = $1 and state in ('scheduled', 'live') order by start_at limit $2`, int64(guild), n)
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

// cachedFilm is a film as kept, and when TMDB last gave it.
func cachedFilm(ctx context.Context, db DB, id int64) (Film, time.Time, error) {
	var b []byte
	var at time.Time
	if err := db.QueryRow(ctx, `select meta, fetched_at from marquee_film where tmdb_id = $1`, id).Scan(&b, &at); err != nil {
		return Film{}, time.Time{}, err
	}
	var f Film
	return f, at, json.Unmarshal(b, &f)
}

func keepFilm(ctx context.Context, db DB, f Film, at time.Time) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `insert into marquee_film (tmdb_id, meta, fetched_at) values ($1, $2, $3)
		on conflict (tmdb_id) do update set meta = $2, fetched_at = $3`, f.ID, b, at)
	return err
}

// zoneOf is the zone a member keeps in /remind, "" for none. marquee only
// reads it: /remind moves a member's repeats when their zone changes, so
// it stays the one place that sets it.
func zoneOf(ctx context.Context, db DB, user snowflake.ID) string {
	var tz string
	_ = db.QueryRow(ctx, `select tz from remind_user where user_id = $1`, int64(user)).Scan(&tz)
	return tz
}

func dropGuild(ctx context.Context, db DB, guild snowflake.ID) error {
	for _, q := range []string{
		`update marquee_night set state = 'cancelled' where guild_id = $1 and state in ('scheduled', 'live')`,
		`delete from marquee_host where guild_id = $1`,
		`delete from marquee_guild where guild_id = $1`,
	} {
		if _, err := db.Exec(ctx, q, int64(guild)); err != nil {
			return err
		}
	}
	return nil
}
