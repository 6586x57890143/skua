package marquee

import (
	"context"
	"errors"
	"time"

	"github.com/disgoorg/snowflake/v2"
	"github.com/jackc/pgx/v5"
)

// want puts a film on a member's watchlist in a server, or takes it off,
// and is whether it's on now.
func want(ctx context.Context, db DB, guild, user snowflake.ID, film int64, at time.Time) (bool, error) {
	tag, err := db.Exec(ctx, `delete from marquee_watch where guild_id = $1 and tmdb_id = $2 and user_id = $3`, int64(guild), film, int64(user))
	if err != nil || tag.RowsAffected() > 0 {
		return false, err
	}
	// A second press racing the first finds it on already: on is on.
	_, err = db.Exec(ctx, `insert into marquee_watch (guild_id, tmdb_id, user_id, at) values ($1, $2, $3, $4) on conflict do nothing`, int64(guild), film, int64(user), at)
	return err == nil, err
}

// unwatch takes a film off a server's watchlist: it's been scheduled.
func unwatch(ctx context.Context, db DB, guild snowflake.ID, film int64) error {
	_, err := db.Exec(ctx, `delete from marquee_watch where guild_id = $1 and tmdb_id = $2`, int64(guild), film)
	return err
}

// wanted is a film on a server's watchlist and how many want it.
type wanted struct {
	film  int64
	wants int
	first snowflake.ID // who put it there
}

// watchlist is a server's most wanted films, most first, then oldest.
func watchlist(ctx context.Context, db DB, guild snowflake.ID, n int) ([]wanted, error) {
	rows, err := db.Query(ctx, `select tmdb_id, count(*), (array_agg(user_id order by at))[1]
		from marquee_watch where guild_id = $1 group by tmdb_id order by count(*) desc, min(at), tmdb_id limit $2`, int64(guild), n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []wanted
	for rows.Next() {
		var w wanted
		var first int64
		if err := rows.Scan(&w.film, &w.wants, &first); err != nil {
			return nil, err
		}
		w.first = snowflake.ID(first)
		out = append(out, w)
	}
	return out, rows.Err()
}

// wants is how many in a server want each of films.
func wants(ctx context.Context, db DB, guild snowflake.ID, films []int64) (map[int64]int, error) {
	rows, err := db.Query(ctx, `select tmdb_id, count(*) from marquee_watch where guild_id = $1 and tmdb_id = any($2) group by tmdb_id`, int64(guild), films)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var f int64
		var n int
		if err := rows.Scan(&f, &n); err != nil {
			return nil, err
		}
		out[f] = n
	}
	return out, rows.Err()
}

// vote is a vote on what comes next.
type vote struct {
	id                   int64
	guild, channel, card snowflake.ID
	opener               snowflake.ID
	closes               time.Time
	state                string // open, closed
	winner               int64
	films                []int64
}

const voteCols = `id, guild_id, channel_id, card_id, opener_id, closes_at, state, winner,
	array(select tmdb_id from marquee_vote_film f where f.vote_id = marquee_vote.id order by pos)`

func scanVote(row pgx.Row) (vote, error) {
	var v vote
	var g, c, card, o int64
	err := row.Scan(&v.id, &g, &c, &card, &o, &v.closes, &v.state, &v.winner, &v.films)
	v.guild, v.channel, v.card, v.opener = snowflake.ID(g), snowflake.ID(c), snowflake.ID(card), snowflake.ID(o)
	return v, err
}

// openVote keeps a new vote between films.
func openVote(ctx context.Context, db DB, v vote) (vote, error) {
	var id int64
	if err := db.QueryRow(ctx, `insert into marquee_vote (guild_id, channel_id, opener_id, closes_at) values ($1, $2, $3, $4) returning id`,
		int64(v.guild), int64(v.channel), int64(v.opener), v.closes).Scan(&id); err != nil {
		return v, err
	}
	for i, f := range v.films {
		if _, err := db.Exec(ctx, `insert into marquee_vote_film (vote_id, tmdb_id, pos) values ($1, $2, $3)`, id, f, i); err != nil {
			return v, err
		}
	}
	return getVote(ctx, db, id)
}

func getVote(ctx context.Context, db DB, id int64) (vote, error) {
	return scanVote(db.QueryRow(ctx, `select `+voteCols+` from marquee_vote where id = $1`, id))
}

func setVoteCard(ctx context.Context, db DB, id int64, card snowflake.ID) error {
	_, err := db.Exec(ctx, `update marquee_vote set card_id = $2 where id = $1`, id, int64(card))
	return err
}

// openVotes is every vote not closed.
func openVotes(ctx context.Context, db DB) ([]vote, error) {
	rows, err := db.Query(ctx, `select `+voteCols+` from marquee_vote where state = 'open'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []vote
	for rows.Next() {
		v, err := scanVote(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// cast keeps a member's vote, while the vote is open and for one of its
// films; false when it isn't.
func cast(ctx context.Context, db DB, id int64, user snowflake.ID, film int64) (bool, error) {
	tag, err := db.Exec(ctx, `insert into marquee_ballot (vote_id, user_id, tmdb_id)
		select $1, $2, $3 where exists (select 1 from marquee_vote v join marquee_vote_film f on f.vote_id = v.id
			where v.id = $1 and v.state = 'open' and f.tmdb_id = $3)
		on conflict (vote_id, user_id) do update set tmdb_id = $3`, id, int64(user), film)
	return tag.RowsAffected() > 0, err
}

// tally is a vote's count per film.
func tally(ctx context.Context, db DB, id int64) (map[int64]int, error) {
	rows, err := db.Query(ctx, `select tmdb_id, count(*) from marquee_ballot where vote_id = $1 group by tmdb_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var f int64
		var n int
		if err := rows.Scan(&f, &n); err != nil {
			return nil, err
		}
		out[f] = n
	}
	return out, rows.Err()
}

// closeVote closes a vote, once, with its winner: of two skuas during a
// deploy, only one gets it.
func closeVote(ctx context.Context, db DB, id int64, winner int64) (vote, error) {
	var got int64
	err := db.QueryRow(ctx, `update marquee_vote set state = 'closed', winner = $2 where id = $1 and state = 'open' returning id`, id, winner).Scan(&got)
	if errors.Is(err, pgx.ErrNoRows) {
		return vote{}, errGone
	}
	if err != nil {
		return vote{}, err
	}
	return getVote(ctx, db, id)
}

// claimSchedule takes a closed vote's winner to schedule, once: of two
// hosts pressing schedule it, one makes the night. unclaimSchedule gives it
// back when the night couldn't be made.
func claimSchedule(ctx context.Context, db DB, id int64) (bool, error) {
	tag, err := db.Exec(ctx, `update marquee_vote set state = 'scheduled' where id = $1 and state = 'closed' and winner <> 0`, id)
	return tag.RowsAffected() > 0, err
}

func unclaimSchedule(ctx context.Context, db DB, id int64) error {
	_, err := db.Exec(ctx, `update marquee_vote set state = 'closed' where id = $1 and state = 'scheduled'`, id)
	return err
}
