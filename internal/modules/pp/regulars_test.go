package pp

import (
	"context"
	"testing"
	"time"

	"github.com/disgoorg/snowflake/v2"
)

// Only labour on three different days of the last fourteen makes a
// regular: two days don't, nor a prize, nor days long gone.
func TestRegulars(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	g := snowflake.New(time.Now())
	today := DayOf(t0)
	// These rows have no hash, and the ledger's audits read every server.
	t.Cleanup(func() {
		if _, err := db.Exec(ctx, `delete from pp_ledger where guild_id = $1`, int64(g)); err != nil {
			t.Error(err)
		}
	})
	for i, r := range []struct {
		user, day int64
		reason    string
	}{
		{1, today - 1, reasonLabour}, {1, today - 2, reasonLabour}, {1, today - 14, reasonLabour}, {1, today - 2, reasonLabour},
		{2, today - 1, reasonLabour}, {2, today - 1, reasonLabour}, {2, today - 2, reasonLabour},
		{3, today - 1, reasonLabour}, {3, today - 2, reasonLabour}, {3, today - 3, reasonQuest},
		{4, today - 13, reasonLabour}, {4, today - 14, reasonLabour}, {4, today - 15, reasonLabour},
	} {
		if _, err := db.Exec(ctx, `insert into pp_ledger (guild_id, seq, user_id, day, reason, delta, hash) values ($1, $2, $3, $4, $5, 100, '')`,
			int64(g), i+1, r.user, r.day, r.reason); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Regulars(ctx, db, g, t0)
	if err != nil || len(got) != 1 || got[1] != 3 {
		t.Fatalf("%v, %v; want only 1, on 3 days", got, err)
	}
}
