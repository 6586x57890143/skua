package pp

import (
	"context"
	"testing"
	"time"

	"github.com/disgoorg/snowflake/v2"
)

// The match mints, once, what the fair paid, by weight, never past the
// fund's hold or a member's grant room, and never out of the fund.
func TestMatchFair(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	g := snowflake.New(time.Now()) + snowflake.ID(time.Now().UnixNano()%4096) + 11
	t.Cleanup(func() {
		for _, table := range []string{"pp_ledger", "pp_member", "pp_guild"} {
			_, _ = db.Exec(ctx, "delete from "+table+" where guild_id = $1", int64(g))
		}
	})
	m := testModule(db)
	const fair = 20808
	pd := m.st.pot()
	s := openFund(m, g, 50*pd)
	s.mu.Lock()
	s.append(0, DayOf(t0), reasonSeed, 50*pd, nil)
	s.mu.Unlock()
	a, b := old(1), old(2)
	if _, _, err := m.MatchFair(ctx, g, fair, nil); err != nil {
		t.Fatal(err)
	}
	if _, done, _ := m.MatchFair(ctx, g, fair, []FairShare{{a, 1}}); !done {
		t.Fatal("a fair that paid nothing matched twice")
	}
	const next = fair + 365
	night, _, err := m.PayFair(ctx, g, next, 1, 10, []FairShare{{a, 1}, {b, 1}})
	if err != nil || len(night) != 2 {
		t.Fatal(night, err)
	}
	var fairPaid int64
	for _, p := range night {
		fairPaid += p.PP * unit
	}
	fund, mint := s.fund, s.seasonMint
	paid, done, err := m.MatchFair(ctx, g, next, []FairShare{{a, 3}, {b, 1}})
	if err != nil || done || len(paid) != 2 {
		t.Fatal(paid, done, err)
	}
	var sum int64
	for _, p := range paid {
		sum += p.PP * unit
	}
	if sum > fairPaid || sum < fairPaid*9/10 || paid[0].PP <= paid[1].PP && paid[0].User == a {
		t.Fatalf("matched %d of %d: %v", sum, fairPaid, paid)
	}
	if s.fund != fund || s.seasonMint-mint != sum {
		t.Fatal("the match came out of the fund", s.fund, fund)
	}
	if _, done, _ := m.MatchFair(ctx, g, next, []FairShare{{a, 1}}); !done {
		t.Fatal("matched twice")
	}
	s.mu.Lock()
	s.fairMatched = nil
	s.mu.Unlock()
	if _, done, err := m.MatchFair(ctx, g, next, []FairShare{{a, 1}}); !done || err != nil {
		t.Fatal("a restart matched again", err)
	}
	if bad, err := m.st.audit(ctx, db); err != nil || bad != 0 {
		t.Fatalf("the audit: %d wrong, %v", bad, err)
	}
	if icon, what := journalLine(reasonMatch, []int64{next}); icon != "candle" || what != "the midwinter fair's match" {
		t.Fatal(icon, what)
	}
	m.on = func(snowflake.ID) bool { return false }
	if _, done, _ := m.MatchFair(ctx, g, next+365, []FairShare{{a, 1}}); !done {
		t.Fatal("matched where pp is off")
	}
}
