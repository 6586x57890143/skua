package purge

import (
	"context"
	"time"

	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
)

// Active is how many messages each of users sent in guild since since, as
// the index holds them once it has caught up: what check answers cygnet
// with. A catch-up already running there is joined, and runs on whoever
// stops waiting, so a slow first one is asked again later rather than read
// half done.
//
// ponytail: one index read a member, all their blocks; a query that sums
// in Postgres if a server's members outgrow an hourly sweep.
func (m *Module) Active(ctx context.Context, r rest.Rest, guild snowflake.ID, since time.Time, users []snowflake.ID) (map[snowflake.ID]int, error) {
	c := m.catchUp(r, guild)
	select {
	case <-c.done:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if c.err != nil {
		return nil, c.err
	}
	after := snowflake.New(since)
	out := make(map[snowflake.ID]int, len(users))
	for _, u := range users {
		blocks, err := m.idx.load(ctx, guild, u)
		if err != nil {
			return nil, err
		}
		n := 0
		for _, bs := range blocks {
			for _, b := range bs {
				for _, id := range b.ids {
					if id > after {
						n++
					}
				}
			}
		}
		out[u] = n
	}
	return out, nil
}
