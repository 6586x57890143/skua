package pp

import (
	"context"
	"time"

	"github.com/disgoorg/snowflake/v2"
)

// Someone is a regular who earned labour on regularDays of the last
// regularSpan closed days: chat and voice both count, and the pool already
// keeps a farmer from looking busier than they are.
const regularDays, regularSpan = 3, 14

// Regulars is guild's regulars at now and how many of those days each was
// about, read from the ledger: the midwinter fair deals its teams from it.
func Regulars(ctx context.Context, db DB, guild snowflake.ID, now time.Time) (map[snowflake.ID]int, error) {
	rows, err := db.Query(ctx, `select user_id, count(distinct day) from pp_ledger
		where guild_id = $1 and reason = $2 and delta > 0 and day >= $3 and user_id <> 0
		group by user_id having count(distinct day) >= $4`,
		int64(guild), reasonLabour, DayOf(now)-regularSpan, regularDays)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[snowflake.ID]int{}
	for rows.Next() {
		var user int64
		var days int
		if err := rows.Scan(&user, &days); err != nil {
			return nil, err
		}
		out[snowflake.ID(user)] = days
	}
	return out, rows.Err()
}
