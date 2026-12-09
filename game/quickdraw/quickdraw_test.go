package quickdraw

import (
	"errors"
	"math/rand/v2"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

// fixed draws the same delay every time, so a test knows when the draw is.
func fixed(n int64) func(int64) int64 { return func(int64) int64 { return n } }

// table opens a round with players 1..n anteing stake and runs it to the
// draw, the edit stamped at drawn. It returns the engine and the draw time.
func table(t *testing.T, n int, stake int64) (*Engine, time.Time) {
	t.Helper()
	e := New(Standard(), fixed(0))
	if _, err := e.Open(9, 1, 1, stake, t0); err != nil {
		t.Fatal(err)
	}
	for u := uint64(2); u <= uint64(n); u++ {
		if v := e.Join(1, u, t0); v.Kind != Joined || v.Debit != stake {
			t.Fatalf("join %d = %+v", u, v)
		}
	}
	lobby := t0.Add(e.rules.Lobby)
	if v := e.Tick(1, lobby); v.Kind != Steadied {
		t.Fatalf("lobby close = %v", v.Kind)
	}
	draw := lobby.Add(e.rules.DelayMin)
	if v := e.Tick(1, draw); v.Kind != DrawNow {
		t.Fatalf("draw due = %v", v.Kind)
	}
	drawn := draw.Add(ms(120))
	if v := e.Drawn(1, drawn, drawn.Add(ms(40))); v.Kind != Drew {
		t.Fatalf("drawn = %v", v.Kind)
	}
	return e, drawn
}

func TestTheFirstShotByIDWinsEvenWhenItArrivesSecond(t *testing.T) {
	e, drawn := table(t, 3, 10)
	// Player 2's shot reaches the bot first, but player 3 fired earlier.
	if v := e.Shoot(1, 2, 200, drawn.Add(ms(300)), drawn.Add(ms(310))); v.Kind != Hit {
		t.Fatalf("shot = %v", v.Kind)
	}
	if v := e.Shoot(1, 3, 150, drawn.Add(ms(250)), drawn.Add(ms(600))); v.Kind != Hit {
		t.Fatalf("shot = %v", v.Kind)
	}
	if v := e.Tick(1, drawn.Add(ms(310)+e.rules.Settle-ms(1))); v.Kind != Ignored {
		t.Fatalf("settled before the settle window was out: %v", v.Kind)
	}
	v := e.Tick(1, drawn.Add(ms(310)+e.rules.Settle))
	if v.Kind != Settled || v.Winner != 3 || v.MS != 250 {
		t.Fatalf("settle = %+v, want player 3 at 250 ms", v)
	}
	if v.Pot != 30 || v.Credits[3] != 30 || len(v.Credits) != 1 {
		t.Errorf("credits = %v pot %d, want all 30 to player 3", v.Credits, v.Pot)
	}
	if !v.Best || e.Member(Who{9, 3}).BestMS != 250 {
		t.Error("a first win is a personal best")
	}
}

func TestATieOnTheMillisecondGoesToTheLowerID(t *testing.T) {
	e, drawn := table(t, 2, 0)
	at := drawn.Add(ms(180))
	e.Shoot(1, 1, 501, at, at)
	e.Shoot(1, 2, 500, at, at)
	if v := e.Tick(1, at.Add(e.rules.Settle)); v.Winner != 2 {
		t.Fatalf("winner = %d, want 2 with the lower id", v.Winner)
	}
}

func TestAnyShotWhileSteadyIsAFalseStart(t *testing.T) {
	e := New(Standard(), fixed(0))
	mustOpen(t, e, 9, 1, 1, 5, t0)
	e.Join(1, 2, t0)
	e.Join(1, 3, t0)
	e.Tick(1, t0.Add(e.rules.Lobby))
	v := e.Shoot(1, 2, 10, t0.Add(e.rules.Lobby+ms(1)), t0.Add(e.rules.Lobby+ms(1)))
	if v.Kind != FalseStart || len(v.FalseStarts) != 1 || v.FalseStarts[0] != 2 {
		t.Fatalf("shot while steady = %+v", v)
	}
	if again := e.Shoot(1, 2, 11, t0.Add(e.rules.Lobby+ms(2)), t0.Add(e.rules.Lobby+ms(2))); again.Kind != Ignored {
		t.Errorf("a player out fired again: %v", again.Kind)
	}
}

func TestShotsHeldWhileTheDrawIsInFlightAreJudgedByItsStamp(t *testing.T) {
	e := New(Standard(), fixed(0))
	mustOpen(t, e, 9, 1, 1, 0, t0)
	e.Join(1, 2, t0)
	e.Join(1, 3, t0)
	lobby := t0.Add(e.rules.Lobby)
	e.Tick(1, lobby)
	draw := lobby.Add(e.rules.DelayMin)
	e.Tick(1, draw)
	drawn := draw.Add(ms(200))
	// 2 jumped before the edit landed; 3 saw it.
	if v := e.Shoot(1, 2, 20, drawn.Add(-ms(50)), drawn); v.Kind != Hit {
		t.Fatalf("held shot = %v", v.Kind)
	}
	e.Shoot(1, 3, 30, drawn.Add(ms(90)), drawn.Add(ms(100)))
	v := e.Drawn(1, drawn, drawn.Add(ms(100)))
	if v.Kind != Drew || len(v.FalseStarts) != 1 || v.FalseStarts[0] != 2 {
		t.Fatalf("drawn = %+v, want 2 out", v)
	}
	if s := e.Tick(1, drawn.Add(ms(100)+e.rules.Settle)); s.Winner != 3 || s.MS != 90 {
		t.Fatalf("settle = %+v", s)
	}
}

func TestEveryoneOutSettlesAtOnceAndFeedsTheJackpot(t *testing.T) {
	e, drawn := table(t, 2, 40)
	e.Shoot(1, 1, 1, drawn.Add(-ms(1)), drawn.Add(ms(1)))
	v := e.Shoot(1, 2, 2, drawn.Add(-ms(2)), drawn.Add(ms(2)))
	if v.Kind != Settled || v.Winner != 0 || len(v.Credits) != 0 {
		t.Fatalf("all out = %+v", v)
	}
	if s, r := e.Channel(1); s.Jackpot != 80 || r != nil {
		t.Fatalf("jackpot = %d round %v, want 80 and no round", s.Jackpot, r)
	}

	// The next winner takes it.
	if _, err := e.Open(9, 1, 1, 40, drawn); err != nil {
		t.Fatal(err)
	}
	e.Join(1, 2, drawn)
	lobby := drawn.Add(e.rules.Lobby)
	e.Tick(1, lobby)
	e.Tick(1, lobby.Add(e.rules.DelayMin))
	d2 := lobby.Add(e.rules.DelayMin + ms(100))
	e.Drawn(1, d2, d2)
	e.Shoot(1, 2, 5, d2.Add(ms(200)), d2.Add(ms(200)))
	w := e.Tick(1, d2.Add(ms(200)+e.rules.Settle))
	if w.Jackpot != 80 || w.Credits[2] != 160 {
		t.Fatalf("win = %+v, want the 80 pot plus the 80 jackpot", w)
	}
	if s, _ := e.Channel(1); s.Jackpot != 0 {
		t.Errorf("jackpot left = %d", s.Jackpot)
	}
}

func TestNobodyFiringRefundsTheStillAndBurnsTheEarly(t *testing.T) {
	e, drawn := table(t, 3, 10)
	e.Shoot(1, 1, 1, drawn.Add(-ms(5)), drawn)
	// table called Drawn at drawn+40ms on the caller's clock, which the window runs on.
	if v := e.Tick(1, drawn.Add(ms(40)+e.rules.Window-ms(1))); v.Kind != Ignored {
		t.Fatalf("settled inside the window: %v", v.Kind)
	}
	v := e.Tick(1, drawn.Add(ms(40)+e.rules.Window))
	if v.Kind != Settled || v.Winner != 0 || v.Credits[2] != 10 || v.Credits[3] != 10 || v.Credits[1] != 0 {
		t.Fatalf("window out = %+v", v)
	}
	if s, _ := e.Channel(1); s.Jackpot != 10 {
		t.Errorf("jackpot = %d, want the one burned ante", s.Jackpot)
	}
}

func TestBeatingTheGunslingerPaysTheBountyAndTakesTheStreak(t *testing.T) {
	e := New(Standard(), fixed(0))
	e.Restore(1, State{Guild: 9, Gunslinger: 1, Streak: 4})
	mustOpen(t, e, 9, 1, 1, 0, t0)
	e.Join(1, 2, t0)
	lobby := t0.Add(e.rules.Lobby)
	e.Tick(1, lobby)
	e.Tick(1, lobby.Add(e.rules.DelayMin))
	d := lobby.Add(e.rules.DelayMin + ms(50))
	e.Drawn(1, d, d)
	e.Shoot(1, 2, 7, d.Add(ms(210)), d.Add(ms(210)))
	v := e.Tick(1, d.Add(ms(210)+e.rules.Settle))
	if v.Bounty != 100 || v.Credits[2] != 100 || v.Gunslinger != 2 || v.Streak != 1 {
		t.Fatalf("beat the gunslinger = %+v, want a 100 bounty and the streak", v)
	}
	if e.Member(Who{9, 2}).Bounties != 1 {
		t.Error("the bounty was not recorded")
	}
}

func TestTheGunslingerWinningAgainGrowsTheStreak(t *testing.T) {
	e := New(Standard(), fixed(0))
	e.Restore(1, State{Guild: 9, Gunslinger: 1, Streak: 2})
	mustOpen(t, e, 9, 1, 1, 0, t0)
	e.Join(1, 2, t0)
	lobby := t0.Add(e.rules.Lobby)
	e.Tick(1, lobby)
	e.Tick(1, lobby.Add(e.rules.DelayMin))
	d := lobby.Add(e.rules.DelayMin)
	e.Drawn(1, d, d)
	e.Shoot(1, 1, 7, d.Add(ms(190)), d.Add(ms(190)))
	v := e.Tick(1, d.Add(ms(190)+e.rules.Settle))
	if v.Bounty != 0 || v.Streak != 3 || e.Member(Who{9, 1}).BestStreak != 3 {
		t.Fatalf("defended = %+v", v)
	}
}

func TestAGunslingerWhoJumpsWithNoWinnerLosesTheStreak(t *testing.T) {
	e := New(Standard(), fixed(0))
	e.Restore(1, State{Guild: 9, Gunslinger: 1, Streak: 5})
	mustOpen(t, e, 9, 1, 1, 0, t0)
	e.Join(1, 2, t0)
	e.Tick(1, t0.Add(e.rules.Lobby))
	e.Shoot(1, 1, 1, t0.Add(e.rules.Lobby+ms(1)), t0.Add(e.rules.Lobby+ms(1)))
	e.Shoot(1, 2, 2, t0.Add(e.rules.Lobby+ms(2)), t0.Add(e.rules.Lobby+ms(2)))
	if s, _ := e.Channel(1); s.Gunslinger != 0 || s.Streak != 0 {
		t.Fatalf("standing = %+v", s)
	}
}

func TestALobbyShortOfPlayersIsCancelledAndRefunded(t *testing.T) {
	e := New(Standard(), fixed(0))
	mustOpen(t, e, 9, 1, 1, 25, t0)
	v := e.Tick(1, t0.Add(e.rules.Lobby))
	if v.Kind != Cancelled || v.Credits[1] != 25 || e.Live() != 0 {
		t.Fatalf("cancel = %+v live %d", v, e.Live())
	}
}

func TestAbortRefundsEveryAnteEvenAFalseStart(t *testing.T) {
	e := New(Standard(), fixed(0))
	mustOpen(t, e, 9, 1, 1, 3, t0)
	e.Join(1, 2, t0)
	e.Join(1, 3, t0)
	e.Tick(1, t0.Add(e.rules.Lobby))
	e.Shoot(1, 2, 1, t0.Add(e.rules.Lobby), t0.Add(e.rules.Lobby))
	v := e.Abort(1)
	if v.Kind != Aborted || len(v.Credits) != 3 || v.Credits[2] != 3 {
		t.Fatalf("abort = %+v", v)
	}
}

func TestADrawNeverConfirmedIsAbortedRatherThanHeld(t *testing.T) {
	e := New(Standard(), fixed(0))
	mustOpen(t, e, 9, 1, 1, 3, t0)
	e.Join(1, 2, t0)
	lobby := t0.Add(e.rules.Lobby)
	e.Tick(1, lobby)
	draw := lobby.Add(e.rules.DelayMin)
	e.Tick(1, draw)
	if v := e.Tick(1, draw.Add(e.rules.Window)); v.Kind != Aborted || len(v.Credits) != 2 {
		t.Fatalf("stuck draw = %+v", v)
	}
}

func TestJoinRefusals(t *testing.T) {
	r := Standard()
	r.Max = 2
	e := New(r, fixed(0))
	if v := e.Join(1, 2, t0); v.Kind != Ignored {
		t.Errorf("join with no round = %v", v.Kind)
	}
	mustOpen(t, e, 9, 1, 1, 0, t0)
	if v := e.Join(1, 1, t0); v.Kind != Already {
		t.Errorf("host joining = %v", v.Kind)
	}
	e.Join(1, 2, t0)
	if v := e.Join(1, 3, t0); v.Kind != Full {
		t.Errorf("third into two = %v", v.Kind)
	}
	if v := e.Join(1, 4, t0.Add(r.Lobby)); v.Kind != Closed && v.Kind != Full {
		t.Errorf("late join = %v", v.Kind)
	}
}

func TestOpenRefusals(t *testing.T) {
	r := Standard()
	r.Channels = 1
	e := New(r, fixed(0))
	if _, err := e.Open(9, 1, 1, -1, t0); !errors.Is(err, ErrStake) {
		t.Errorf("negative stake = %v", err)
	}
	if _, err := e.Open(9, 1, 1, r.MaxStake+1, t0); !errors.Is(err, ErrStake) {
		t.Errorf("huge stake = %v", err)
	}
	mustOpen(t, e, 9, 1, 1, 0, t0)
	if _, err := e.Open(9, 1, 2, 0, t0); !errors.Is(err, ErrBusy) {
		t.Errorf("second round in a channel = %v", err)
	}
	if _, err := e.Open(9, 2, 2, 0, t0); !errors.Is(err, ErrFull) {
		t.Errorf("past the channel cap = %v", err)
	}
	e.Abort(1)
	if _, err := e.Open(9, 2, 2, 0, t0); err != nil {
		t.Errorf("a slot freed by an abort was not reused: %v", err)
	}
}

func TestTheDelayStaysInItsBounds(t *testing.T) {
	r := Standard()
	for _, n := range []int64{0, r.DelayMax.Milliseconds() - r.DelayMin.Milliseconds()} {
		e := New(r, fixed(n))
		d := e.delay()
		if d < r.DelayMin || d > r.DelayMax {
			t.Errorf("delay %v outside [%v, %v]", d, r.DelayMin, r.DelayMax)
		}
	}
}

// TestTheLedgerBalances plays many random rounds and checks that every
// ante escrowed plus every bounty minted is either paid out or sitting in
// a jackpot: the engine creates gold only as bounties and loses none.
func TestTheLedgerBalances(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	e := New(Standard(), func(n int64) int64 { return rng.Int64N(n) })
	var in, out, minted int64
	now := t0
	for round := range 400 {
		ch := uint64(round%3 + 1)
		stake := rng.Int64N(50)
		first := uint64(2)
		if round%4 == 0 {
			// A house round: nobody seated, a purse minted for the winner.
			if _, err := e.OpenHouse(9, ch, stake, 30, now); err != nil {
				t.Fatal(err)
			}
			first = 1
		} else {
			v, err := e.Open(9, ch, 1, stake, now)
			if err != nil {
				t.Fatal(err)
			}
			in += v.Debit
		}
		for u := first; u <= uint64(2+rng.IntN(4)); u++ {
			in += e.Join(ch, u, now).Debit
		}
		var vs []Verdict
		now = now.Add(e.rules.Lobby)
		vs = append(vs, e.Tick(ch, now))
		now = now.Add(e.rules.DelayMax)
		vs = append(vs, e.Tick(ch, now))
		drawn := now.Add(ms(100))
		_, r := e.Channel(ch)
		if r != nil {
			for _, p := range r.Players {
				off := ms(rng.IntN(2000) - 500)
				vs = append(vs, e.Shoot(ch, p.User, uint64(rng.Int64N(1<<40)+1), drawn.Add(off), drawn.Add(off)))
			}
		}
		vs = append(vs, e.Drawn(ch, drawn, drawn))
		now = drawn.Add(e.rules.Window + e.rules.Settle + ms(2000))
		vs = append(vs, e.Tick(ch, now))
		for _, v := range vs {
			minted += v.Bounty + v.Purse
			for _, c := range v.Credits {
				out += c
			}
		}
		if _, r := e.Channel(ch); r != nil {
			t.Fatalf("round %d never ended: phase %v", round, r.Phase)
		}
	}
	var held int64
	for _, ch := range e.Channels() {
		s, _ := e.Channel(ch)
		held += s.Jackpot
	}
	if in+minted != out+held {
		t.Fatalf("antes %d + bounties and purses %d != paid %d + jackpots %d", in, minted, out, held)
	}
	if e.Live() != 0 {
		t.Errorf("live = %d after every round ended", e.Live())
	}
}

func mustOpen(t *testing.T, e *Engine, guild, ch, host uint64, stake int64, now time.Time) {
	t.Helper()
	if _, err := e.Open(guild, ch, host, stake, now); err != nil {
		t.Fatal(err)
	}
}

func TestAGunslingerWhoSitsOutKeepsTheTitle(t *testing.T) {
	e := New(Standard(), fixed(0))
	e.Restore(1, State{Guild: 9, Gunslinger: 7, Streak: 9})
	mustOpen(t, e, 9, 1, 1, 0, t0)
	e.Join(1, 2, t0)
	lobby := t0.Add(e.rules.Lobby)
	e.Tick(1, lobby)
	e.Tick(1, lobby.Add(e.rules.DelayMin))
	d := lobby.Add(e.rules.DelayMin)
	e.Drawn(1, d, d)
	e.Shoot(1, 2, 3, d.Add(ms(200)), d.Add(ms(200)))
	v := e.Tick(1, d.Add(ms(200)+e.rules.Settle))
	if v.Winner != 2 || v.Gunslinger != 7 || v.Streak != 9 || v.Bounty != 0 {
		t.Fatalf("a round without the gunslinger = %+v, want 7 still on 9", v)
	}
}

func TestLeaveTakesAnUnpaidSeatOutWithNoCredit(t *testing.T) {
	e := New(Standard(), fixed(0))
	mustOpen(t, e, 9, 1, 1, 50, t0)
	e.Join(1, 2, t0)
	if v := e.Leave(1, 2); v.Kind != Left || len(v.Credits) != 0 || len(v.Round.Players) != 1 {
		t.Fatalf("leave = %+v", v)
	}
	if v := e.Abort(1); v.Credits[2] != 0 || v.Credits[1] != 50 {
		t.Fatalf("abort after the leave = %+v, want only the host refunded", v)
	}
	mustOpen(t, e, 9, 1, 1, 50, t0)
	if v := e.Leave(1, 1); v.Kind != Left || e.Live() != 0 {
		t.Fatalf("the host leaving an empty lobby = %+v live %d", v, e.Live())
	}
	if _, r := e.Channel(1); r != nil {
		t.Error("an empty lobby was left running")
	}
}

func TestAZeroMillisecondWinIsStillABest(t *testing.T) {
	e, drawn := table(t, 2, 0)
	e.Shoot(1, 1, 1, drawn, drawn)
	if v := e.Tick(1, drawn.Add(e.rules.Settle)); v.MS != 1 || !v.Best {
		t.Fatalf("draw-millisecond win = %+v", v)
	}
	if e.Member(Who{9, 1}).BestMS != 1 {
		t.Error("the best was not kept")
	}
}

func TestTheWindowRunsOnTheCallersClock(t *testing.T) {
	e := New(Standard(), fixed(0))
	mustOpen(t, e, 9, 1, 1, 0, t0)
	e.Join(1, 2, t0)
	lobby := t0.Add(e.rules.Lobby)
	e.Tick(1, lobby)
	e.Tick(1, lobby.Add(e.rules.DelayMin))
	// Discord's stamp is 7s behind the host clock: measured against it, the round would
	// settle on the first tick before anyone could react.
	local := lobby.Add(e.rules.DelayMin)
	e.Drawn(1, local.Add(-7*time.Second), local)
	if v := e.Tick(1, local.Add(ms(100))); v.Kind != Ignored {
		t.Fatalf("a skewed stamp settled the round at once: %v", v.Kind)
	}
	if v := e.Tick(1, local.Add(e.rules.Window)); v.Kind != Settled {
		t.Fatalf("the window on the caller's clock did not end it: %v", v.Kind)
	}
}

func TestAPartRulesetTakesTheRestFromStandard(t *testing.T) {
	e := New(Rules{MaxStake: 500}, fixed(0))
	if _, err := e.Open(9, 1, 1, 400, t0); err != nil {
		t.Fatalf("open on a part ruleset = %v", err)
	}
	if v := e.Join(1, 2, t0); v.Kind != Joined {
		t.Fatalf("join on a part ruleset = %v", v.Kind)
	}
}

// TestAHouseRoundOpensEmptyAndPaysItsPurseToTheWinner: nobody is seated until they join,
// the purse is on top of the antes, and a short lobby refunds antes but pays no purse.
func TestAHouseRoundOpensEmptyAndPaysItsPurseToTheWinner(t *testing.T) {
	e := New(Standard(), fixed(0))
	v, err := e.OpenHouse(9, 1, 5, 50, t0)
	if err != nil || len(v.Round.Players) != 0 || v.Debit != 0 || v.Round.Host != 0 {
		t.Fatalf("open = %+v, %v; want an empty lobby with nothing to escrow", v, err)
	}
	e.Join(1, 2, t0)
	e.Join(1, 3, t0)
	lobby := t0.Add(e.rules.Lobby)
	e.Tick(1, lobby)
	draw := lobby.Add(e.rules.DelayMin)
	e.Tick(1, draw)
	drawn := draw.Add(ms(100))
	e.Drawn(1, drawn, drawn)
	e.Shoot(1, 3, 10, drawn.Add(ms(200)), drawn.Add(ms(200)))
	v = e.Tick(1, drawn.Add(ms(200)+e.rules.Settle))
	if v.Kind != Settled || v.Winner != 3 || v.Purse != 50 || v.Credits[3] != 10+50 {
		t.Fatalf("settle = %+v, want 3 paid the pot of 10 and the purse of 50", v)
	}

	if _, err := e.OpenHouse(9, 2, 5, 50, t0); err != nil {
		t.Fatal(err)
	}
	e.Join(2, 4, t0)
	v = e.Tick(2, lobby)
	if v.Kind != Cancelled || v.Credits[4] != 5 || len(v.Credits) != 1 {
		t.Fatalf("short lobby = %+v, want only the ante back", v)
	}
}

// TestAHouseLobbyEmptiedByLeaveStaysOpen: the host leaving ends a lobby, but a house lobby
// had nobody in it to begin with.
func TestAHouseLobbyEmptiedByLeaveStaysOpen(t *testing.T) {
	e := New(Standard(), fixed(0))
	if _, err := e.OpenHouse(9, 1, 0, 50, t0); err != nil {
		t.Fatal(err)
	}
	e.Join(1, 2, t0)
	e.Leave(1, 2)
	if _, r := e.Channel(1); r == nil || r.Phase != Lobby {
		t.Fatal("a house lobby closed when its only player was taken back out")
	}
	if _, err := e.Open(9, 3, 0, 0, t0); !errors.Is(err, ErrHost) {
		t.Errorf("Open with no host = %v, want ErrHost", err)
	}
	for _, purse := range []int64{-1, e.rules.MaxStake*int64(e.rules.Max) + 1} {
		if _, err := e.OpenHouse(9, 4, 0, purse, t0); !errors.Is(err, ErrPurse) {
			t.Errorf("purse %d = %v, want ErrPurse", purse, err)
		}
	}
}

func TestALobbyClosesSoonAfterTheMinimumIsIn(t *testing.T) {
	e := New(Standard(), fixed(0))
	mustOpen(t, e, 9, 1, 1, 0, t0)
	joined := t0.Add(5 * time.Second)
	v := e.Join(1, 2, joined)
	want := joined.Add(e.rules.Ready)
	if !v.Round.LobbyEnds.Equal(want) {
		t.Fatalf("lobby ends %v, want %v", v.Round.LobbyEnds, want)
	}
	if v := e.Join(1, 3, joined.Add(9*time.Second)); v.Kind != Joined || !v.Round.LobbyEnds.Equal(want) {
		t.Errorf("a third join moved the close to %v", v.Round.LobbyEnds)
	}
	// Late in the lobby there is nothing to shorten.
	mustOpen(t, e, 9, 2, 1, 0, t0)
	if v := e.Join(2, 2, t0.Add(25*time.Second)); !v.Round.LobbyEnds.Equal(t0.Add(e.rules.Lobby)) {
		t.Errorf("a late join moved the close to %v", v.Round.LobbyEnds)
	}
}

func TestLeavingGivesTheLobbyItsTimeBack(t *testing.T) {
	e := New(Standard(), fixed(0))
	mustOpen(t, e, 9, 1, 1, 10, t0)
	e.Join(1, 2, t0.Add(time.Second))
	if v := e.Leave(1, 2); !v.Round.LobbyEnds.Equal(t0.Add(e.rules.Lobby)) {
		t.Fatalf("lobby ends %v after the seat came back, want the full %v", v.Round.LobbyEnds, e.rules.Lobby)
	}
	if v := e.Tick(1, t0.Add(12*time.Second)); v.Kind != Ignored {
		t.Errorf("the host's lobby closed early: %v", v.Kind)
	}
}
