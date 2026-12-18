package pp

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/disgoorg/snowflake/v2"
	"github.com/jackc/pgx/v5"
)

// A night's pool goes by weight, each capped, in whole pp; nobody with no
// weight or no room is paid, and a pool that can't be split goes unpaid.
func TestFairSplit(t *testing.T) {
	room := func(u snowflake.ID) int64 {
		if u == 3 {
			return 250
		}
		return 1 << 40
	}
	got := fairSplit(100000, []FairShare{{1, 3}, {2, 1}, {3, 4}, {4, 0}, {5, -2}}, room)
	want := []FairPaid{{1, 37500}, {2, 12500}, {3, 200}}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%v, want %v", got, want)
		}
	}
	if len(fairSplit(0, []FairShare{{1, 1}}, room)) != 0 || len(fairSplit(500, nil, room)) != 0 {
		t.Fatal("paid out of nothing")
	}
}

// A night pays once, out of the fund and the treasury both, at most a pot
// day each and inside a member's season room; a restart that forgot it
// finds it in the ledger, and the ledger still adds up.
func TestPayFair(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	g := snowflake.New(time.Now()) + snowflake.ID(time.Now().UnixNano()%4096)
	t.Cleanup(func() {
		_, _ = db.Exec(ctx, `delete from pp_ledger where guild_id = $1`, int64(g))
		_, _ = db.Exec(ctx, `delete from pp_member where guild_id = $1`, int64(g))
		_, _ = db.Exec(ctx, `delete from pp_guild where guild_id = $1`, int64(g))
	})
	m := testModule(db)
	const fair = 20808
	pd := m.st.pot()
	s := openFund(m, g, 50*pd)
	s.mu.Lock()
	s.append(0, DayOf(t0), reasonSeed, 50*pd, nil)
	full := m.st.member(s, g, old(3), DayOf(t0))
	season, _ := m.st.bal().Season(DayOf(t0))
	full.grantSeason, full.granted = season, Rules.GrantSeason*pd-pd/2
	s.mu.Unlock()

	a, b, c, none := old(1), old(2), old(3), old(4)
	paid, done, err := m.PayFair(ctx, g, fair, 1, 10, []FairShare{{a, 40}, {b, 10}, {c, 40}, {none, 0}})
	if err != nil || done {
		t.Fatal(err, done)
	}
	// The pool is 5 pot days: a would get 2 by weight, and stops at one;
	// b gets a half; c has half a pot day of room left.
	whole := func(n int64) int64 { return n / unit * unit }
	want := map[snowflake.ID]int64{a: whole(pd), b: whole(5 * pd * 10 / 90), c: whole(pd / 2)}
	var sum int64
	for _, p := range paid {
		if p.PP*unit != want[p.User] {
			t.Errorf("%s paid %d, want %d", p.User, p.PP*unit, want[p.User])
		}
		sum += p.PP * unit
	}
	if len(paid) != 3 || s.fund != 50*pd-sum || s.treasury != 50*pd-sum {
		t.Fatalf("paid %v, fund %d, treasury %d", paid, s.fund, s.treasury)
	}
	if s.members[a].purse != want[a] || s.members[a].granted != want[a] {
		t.Fatalf("a's purse %d", s.members[a].purse)
	}

	// Once is once, and a skua that forgot asks the ledger.
	if again, done, err := m.PayFair(ctx, g, fair, 1, 10, []FairShare{{a, 1}}); err != nil || !done || again != nil {
		t.Fatal("paid twice", err)
	}
	s.mu.Lock()
	s.fairNights = nil
	s.mu.Unlock()
	if _, done, err := m.PayFair(ctx, g, fair, 1, 10, []FairShare{{a, 1}}); err != nil || !done {
		t.Fatal("a restart paid again", err)
	}
	if s.fund != 50*pd-sum {
		t.Fatal("the fund moved")
	}
	// A night nobody earned in is done too, paying nothing.
	if paid, done, err := m.PayFair(ctx, g, fair, 2, 9, nil); err != nil || done || len(paid) != 0 {
		t.Fatal(paid, done, err)
	}
	if _, done, _ := m.PayFair(ctx, g, fair, 2, 9, []FairShare{{a, 1}}); !done {
		t.Fatal("an empty night paid later")
	}
	// Next year's fair is another fair: its night 1 pays.
	if paid, done, err := m.PayFair(ctx, g, fair+365, 1, 10, []FairShare{{b, 1}}); err != nil || done || len(paid) != 1 {
		t.Fatal("next year's fair didn't pay", paid, done, err)
	}
	if bad, err := m.st.audit(ctx, db); err != nil || bad != 0 {
		t.Fatalf("the audit: %d wrong, %v", bad, err)
	}
	if icon, what := journalLine(reasonFair, []int64{fair, 3}); icon != "candle" || what != "the midwinter fair, night 3" {
		t.Fatal(icon, what)
	}
	// Where pp is off, the fair pays nothing and isn't asked again.
	m.on = func(snowflake.ID) bool { return false }
	if paid, done, err := m.PayFair(ctx, g, fair, 5, 6, []FairShare{{a, 1}}); err != nil || !done || paid != nil {
		t.Fatal("paid where pp is off", paid, done, err)
	}
}

// flaky is a database whose writes fail while down.
type flaky struct {
	DB
	down bool
}

func (f *flaky) Begin(ctx context.Context) (pgx.Tx, error) {
	if f.down {
		return nil, errors.New("the database is away")
	}
	return f.DB.Begin(ctx)
}

// A save that fails is said, so the fair posts no receipt for it; asked
// again, the night is paid, and the next save writes it.
func TestPayFairSaveFails(t *testing.T) {
	db := &flaky{DB: testDB(t), down: true}
	ctx := context.Background()
	g := snowflake.New(time.Now()) + snowflake.ID(time.Now().UnixNano()%4096) + 7
	t.Cleanup(func() {
		for _, table := range []string{"pp_ledger", "pp_member", "pp_guild"} {
			_, _ = db.Exec(ctx, "delete from "+table+" where guild_id = $1", int64(g))
		}
	})
	m := testModule(db)
	pd := m.st.pot()
	openFund(m, g, 10*pd)
	if paid, _, err := m.PayFair(ctx, g, 1, 1, 9, []FairShare{{old(1), 1}}); err == nil || paid != nil {
		t.Fatal("a failed save went unsaid", paid)
	}
	db.down = false
	if _, done, err := m.PayFair(ctx, g, 1, 1, 9, []FairShare{{old(1), 1}}); !done || err != nil {
		t.Fatal("paid twice after a failed save", done, err)
	}
}
