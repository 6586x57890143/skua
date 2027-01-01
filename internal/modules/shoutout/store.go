package shoutout

import (
	"context"
	"time"

	"github.com/disgoorg/snowflake/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// DB is the slice of pgxpool.Pool shoutout uses.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// shout is one account a server shouts out; message is the card up now, 0
// for none.
type shout struct {
	guild   snowflake.ID
	account string
	channel snowflake.ID
	hours   int
	next    time.Time
	message snowflake.ID
}

const columns = "guild_id, account, channel_id, every_hours, next_at, message_id"

func read(rows pgx.Rows, err error) ([]shout, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (shout, error) {
		var s shout
		var g, c, msg int64
		err := r.Scan(&g, &s.account, &c, &s.hours, &s.next, &msg)
		s.guild, s.channel, s.message = snowflake.ID(g), snowflake.ID(c), snowflake.ID(msg)
		return s, err
	})
}

func loadAll(ctx context.Context, db DB) ([]shout, error) {
	return read(db.Query(ctx, "select "+columns+" from shoutout order by guild_id, account"))
}

func load(ctx context.Context, db DB, guild snowflake.ID) ([]shout, error) {
	return read(db.Query(ctx, "select "+columns+" from shoutout where guild_id = $1 order by account", int64(guild)))
}

// claim is every shout due at now, each moved on to its next turn.
func claim(ctx context.Context, db DB, now time.Time) ([]shout, error) {
	return read(db.Query(ctx, "update shoutout set next_at = $1::timestamptz + make_interval(hours => every_hours) where next_at <= $1 returning "+columns, now))
}

// save keeps s, over what its server had for the account.
func save(ctx context.Context, db DB, s shout) error {
	_, err := db.Exec(ctx, "insert into shoutout ("+columns+`) values ($1, $2, $3, $4, $5, $6)
		on conflict (guild_id, account) do update set channel_id = excluded.channel_id, every_hours = excluded.every_hours, next_at = excluded.next_at, message_id = excluded.message_id`,
		int64(s.guild), s.account, int64(s.channel), s.hours, s.next, int64(s.message))
	return err
}

// putUp keeps which card s has up, and is errGone once s has been removed
// or moved to another channel.
func putUp(ctx context.Context, db DB, s shout) error {
	tag, err := db.Exec(ctx, "update shoutout set message_id = $4 where guild_id = $1 and account = $2 and channel_id = $3", int64(s.guild), s.account, int64(s.channel), int64(s.message))
	if err == nil && tag.RowsAffected() == 0 {
		return errGone
	}
	return err
}

// drop forgets an account, and is what it was.
func drop(ctx context.Context, db DB, guild snowflake.ID, account string) (shout, bool, error) {
	got, err := read(db.Query(ctx, "delete from shoutout where guild_id = $1 and account = $2 returning "+columns, int64(guild), account))
	if err != nil || len(got) == 0 {
		return shout{}, false, err
	}
	return got[0], true, nil
}

func dropGuild(ctx context.Context, db DB, guild snowflake.ID) error {
	_, err := db.Exec(ctx, "delete from shoutout where guild_id = $1", int64(guild))
	return err
}
