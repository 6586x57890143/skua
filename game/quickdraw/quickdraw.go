// Package quickdraw is a reaction duel for a channel: players ante into a
// lobby, the card goes to steady, and after a delay nobody can predict it
// flips to draw. The first shot after the flip takes the pot; a shot before
// it is a false start that burns the ante and puts the shooter out.
//
// Who was first is decided by the time Discord put in each shot's id
// against the time Discord stamped on the draw edit, never by the order
// shots reach the bot, so a slow connection to the bot costs nothing. To
// let a shot with an earlier id that arrived later still win, a round
// settles a moment after its first valid shot rather than on it.
//
// Money moves only through what a Verdict says: Debit when a player antes,
// Credits when a round settles, is cancelled or is aborted. The engine never
// holds a wallet; the caller escrows the ante at join and pays out credits.
// Antes are zero sum. The engine mints gold in two places only: the bounty on
// a beaten gunslinger, and the purse of a house round (OpenHouse), which goes
// to its winner and to nobody if nobody wins. A round nobody wins carries its
// burned antes into the channel's jackpot for the next winner.
//
// Like the rest of the library it decides and never talks: nothing here
// sends, stores or sleeps, and every time is passed in.
package quickdraw

import (
	"errors"
	"math/rand/v2"
	"slices"
	"sync/atomic"
	"time"

	"github.com/6586x57890143/skua/game"
)

// Rules are a round's timings and limits.
type Rules struct {
	// Lobby is how long joining stays open.
	Lobby time.Duration
	// Ready is the longest joining stays open once Min are in: long enough for one more,
	// short enough that those waiting are still there for the draw.
	Ready time.Duration
	// Min and Max are how many players a round needs and holds.
	Min, Max int
	// DelayMin and DelayMax bound the wait between steady and draw.
	DelayMin, DelayMax time.Duration
	// Settle is how long after the first valid shot arrives the round
	// waits for a shot with an earlier id that arrived later.
	Settle time.Duration
	// Window is how long after the draw a round waits for anyone to fire.
	Window time.Duration
	// BountyPer is the gold a beaten gunslinger's streak pays per win in it.
	BountyPer int64
	// MaxStake bounds an ante.
	MaxStake int64
	// Channels bounds the rounds running at once; a new one past it is
	// refused, never one running evicted.
	Channels int
}

// Standard is the rules a round uses unless a caller says otherwise.
func Standard() Rules {
	return Rules{
		Lobby: 30 * time.Second, Ready: 10 * time.Second, Min: 2, Max: 12,
		DelayMin: 2 * time.Second, DelayMax: 8 * time.Second,
		Settle: 1500 * time.Millisecond, Window: 6 * time.Second,
		BountyPer: 25, MaxStake: 1000, Channels: 500,
	}
}

// Phase is where a round is.
type Phase uint8

const (
	// Lobby is open for joining.
	Lobby Phase = iota + 1
	// Steady is waiting for the draw: any shot now is a false start.
	Steady
	// Drawing is the draw edit in flight: shots are held until its time
	// is known.
	Drawing
	// Live is after the draw: the first shot by id wins.
	Live
)

// Player is one player in a round.
type Player struct {
	User uint64
	// Out is a false start.
	Out bool
	// At and ID are the player's first shot, zero until they fire.
	At time.Time
	ID uint64
}

func (p Player) shot() bool { return p.ID != 0 }

// Round is one round in a channel.
type Round struct {
	Phase Phase
	// Host is who opened the round; zero is a house round, opened with nobody in it.
	Host  uint64
	Stake int64
	// Purse is the gold a house round adds for its winner.
	Purse   int64
	Players []Player
	// LobbyEnds is when joining closes; DrawAt when the draw is due.
	LobbyEnds, DrawAt time.Time
	// fullLobby is LobbyEnds as it was before the minimum joining cut it short.
	fullLobby time.Time
	// Drawn is the time Discord stamped on the draw edit, which shots are judged against.
	Drawn time.Time
	// drawnAt is when Drawn was called and first when the first valid shot arrived, both
	// on the caller's clock, for Window and Settle: a host clock off from Discord's must
	// not stretch a round or settle it before anyone could react.
	drawnAt, first time.Time
}

func (r *Round) player(u uint64) *Player {
	for i := range r.Players {
		if r.Players[i].User == u {
			return &r.Players[i]
		}
	}
	return nil
}

func (r Round) clone() Round {
	r.Players = slices.Clone(r.Players)
	return r
}

// State is one channel's standing between rounds: plain data, so a caller
// can store it whole and give it back with Restore. The round itself is
// not part of it; a round does not outlive the process.
type State struct {
	Guild      uint64 `json:"guild"`
	Jackpot    int64  `json:"jackpot,omitempty"`
	Gunslinger uint64 `json:"gunslinger,omitempty"`
	Streak     int    `json:"streak,omitempty"`
	round      *Round
}

// Member is one player's record in one server.
type Member struct {
	Rounds      int64 `json:"rounds"`
	Wins        int64 `json:"wins"`
	FalseStarts int64 `json:"false_starts,omitempty"`
	// BestMS is the fastest winning shot, in milliseconds after the draw;
	// zero is none yet.
	BestMS     int64 `json:"best_ms,omitempty"`
	BestStreak int   `json:"best_streak,omitempty"`
	Bounties   int64 `json:"bounties,omitempty"`
}

// Who is a member in a server.
type Who struct{ Guild, User uint64 }

// Kind is what a call did.
type Kind uint8

const (
	// Ignored changed nothing: not a player, already fired, or no round.
	Ignored Kind = iota
	Opened
	Joined
	// Already is a player joining twice.
	Already
	// Full is a lobby at Max.
	Full
	// Closed is a join after the lobby closed.
	Closed
	// Cancelled is a lobby that closed short of Min; every ante comes back.
	Cancelled
	// Left is a player taken back out of a lobby with no credit, because their ante was
	// never collected.
	Left
	// Steadied is the lobby closing into steady: show it.
	Steadied
	// DrawNow is the draw due: edit the card, then call Drawn or Abort.
	DrawNow
	// Drew is the draw's time known; FalseStarts holds shots held while
	// it was in flight that came before it.
	Drew
	// FalseStart is a shot before the draw.
	FalseStart
	// Hit is a valid shot, waiting for the round to settle.
	Hit
	// Settled is a round over: Winner, Credits and the rest say how.
	Settled
	// Aborted is a round the caller gave up on; every ante comes back.
	Aborted
)

// Verdict is what a call did and everything a caller shows for it.
type Verdict struct {
	Kind  Kind
	Round Round
	// Debit is the ante to escrow from the joining player.
	Debit int64
	// Credits is the gold to pay out, by user.
	Credits map[uint64]int64
	// FalseStarts is who went out in this call.
	FalseStarts []uint64

	// The rest is set on Settled.
	Winner uint64
	// MS is the winning shot's time after the draw.
	MS int64
	// Best is the winner's personal best.
	Best bool
	// Pot is the antes the winner took; Jackpot the carried gold with it; Purse a house
	// round's prize, set only when somebody won it (what was offered is Round.Purse).
	Pot, Jackpot, Purse int64
	// Bounty is the gold minted for beating the gunslinger.
	Bounty int64
	// Gunslinger and Streak are the channel's after the round.
	Gunslinger uint64
	Streak     int
}

// The refusals Open gives.
var (
	ErrBusy  = errors.New("quickdraw: a round is already running here")
	ErrStake = errors.New("quickdraw: that stake is out of range")
	ErrFull  = errors.New("quickdraw: too many rounds running")
	// ErrHost is Open with no host: a round nobody opened is OpenHouse's.
	ErrHost = errors.New("quickdraw: a round needs a host; a house round is OpenHouse")
	// ErrPurse is a purse below zero or above MaxStake times Max, the most a full table
	// could ante, which keeps every payout far from overflowing.
	ErrPurse = errors.New("quickdraw: that purse is out of range")
)

// Engine is every channel's quickdraw. It is safe for concurrent use: each
// channel and each member has its own lock, taken channel first.
type Engine struct {
	rules   Rules
	intn    func(int64) int64
	chans   game.Table[uint64, State]
	members game.Table[Who, Member]
	live    atomic.Int64
}

// New is an engine on rules, any zero field taken from Standard. intn draws the delay,
// uniform in [0, n); nil is math/rand/v2.
func New(r Rules, intn func(int64) int64) *Engine {
	if intn == nil {
		intn = rand.Int64N
	}
	return &Engine{rules: r.withDefaults(), intn: intn}
}

// withDefaults fills every zero field from Standard, so Rules{MaxStake: 500} is a working
// engine rather than one where every Open is ErrFull and every Join is Full.
func (r Rules) withDefaults() Rules {
	d := Standard()
	pick := func(v *time.Duration, def time.Duration) {
		if *v <= 0 {
			*v = def
		}
	}
	pick(&r.Lobby, d.Lobby)
	pick(&r.Ready, d.Ready)
	pick(&r.DelayMin, d.DelayMin)
	pick(&r.DelayMax, d.DelayMax)
	pick(&r.Settle, d.Settle)
	pick(&r.Window, d.Window)
	if r.Min <= 0 {
		r.Min = d.Min
	}
	if r.Max <= 0 {
		r.Max = d.Max
	}
	if r.BountyPer <= 0 {
		r.BountyPer = d.BountyPer
	}
	if r.MaxStake <= 0 {
		r.MaxStake = d.MaxStake
	}
	if r.Channels <= 0 {
		r.Channels = d.Channels
	}
	return r
}

// Rules is the engine's rules.
func (e *Engine) Rules() Rules { return e.rules }

// Restore gives back a channel's stored standing, keeping any round.
func (e *Engine) Restore(ch uint64, s State) {
	e.chans.Upsert(ch, func(cur *State, _ bool) {
		s.round = cur.round
		*cur = s
	})
}

// RestoreMember gives back a member's stored record.
func (e *Engine) RestoreMember(w Who, m Member) {
	e.members.Upsert(w, func(cur *Member, _ bool) { *cur = m })
}

// Channel is a copy of a channel's standing and its round, if one runs.
func (e *Engine) Channel(ch uint64) (State, *Round) {
	var (
		s State
		r *Round
	)
	e.chans.Do(ch, func(cur *State) {
		s = *cur
		s.round = nil
		if cur.round != nil {
			c := cur.round.clone()
			r = &c
		}
	})
	return s, r
}

// Channels is every channel with a standing or a round.
func (e *Engine) Channels() []uint64 { return e.chans.Keys() }

// Member is a member's record.
func (e *Engine) Member(w Who) Member { m, _ := e.members.Get(w); return m }

// Members is every member's record in guild.
func (e *Engine) Members(guild uint64) map[uint64]Member {
	out := map[uint64]Member{}
	for _, w := range e.members.Keys() {
		if w.Guild == guild {
			if m, ok := e.members.Get(w); ok {
				out[w.User] = m
			}
		}
	}
	return out
}

// Live is how many rounds are running.
func (e *Engine) Live() int { return int(e.live.Load()) }

// Open starts a lobby in ch with host in it, anteing stake.
func (e *Engine) Open(guild, ch, host uint64, stake int64, now time.Time) (Verdict, error) {
	if host == 0 {
		return Verdict{}, ErrHost
	}
	return e.open(guild, ch, host, stake, 0, now)
}

// OpenHouse starts a lobby in ch that nobody is in yet: a round the caller started on its
// own, with purse added to whatever the winner takes. The purse is minted, so the caller
// decides how often a house round may open.
func (e *Engine) OpenHouse(guild, ch uint64, stake, purse int64, now time.Time) (Verdict, error) {
	if purse < 0 || purse > e.rules.MaxStake*int64(e.rules.Max) {
		return Verdict{}, ErrPurse
	}
	return e.open(guild, ch, 0, stake, purse, now)
}

func (e *Engine) open(guild, ch, host uint64, stake, purse int64, now time.Time) (Verdict, error) {
	if stake < 0 || stake > e.rules.MaxStake {
		return Verdict{}, ErrStake
	}
	var (
		v   Verdict
		err error
	)
	e.chans.Upsert(ch, func(s *State, _ bool) {
		if s.round != nil {
			err = ErrBusy
			return
		}
		if e.live.Add(1) > int64(e.rules.Channels) {
			e.live.Add(-1)
			err = ErrFull
			return
		}
		s.Guild = guild
		s.round = &Round{
			Phase: Lobby, Host: host, Stake: stake, Purse: purse,
			LobbyEnds: now.Add(e.rules.Lobby),
		}
		if host != 0 {
			s.round.Players = []Player{{User: host}}
		}
		v = Verdict{Kind: Opened, Round: s.round.clone()}
		if host != 0 {
			v.Debit = stake // a house round has nobody to escrow from until they join
		}
	})
	return v, err
}

// Join puts user in ch's lobby.
func (e *Engine) Join(ch, user uint64, now time.Time) Verdict {
	v := Verdict{Kind: Ignored}
	e.chans.Do(ch, func(s *State) {
		r := s.round
		if r == nil {
			return
		}
		switch {
		case r.player(user) != nil:
			v.Kind = Already
		case r.Phase != Lobby || !now.Before(r.LobbyEnds):
			v.Kind = Closed
		case len(r.Players) >= e.rules.Max:
			v.Kind = Full
		default:
			r.Players = append(r.Players, Player{User: user})
			// Once, on the join that fills the minimum: later joins do not push it back.
			if soon := now.Add(e.rules.Ready); len(r.Players) == e.rules.Min && soon.Before(r.LobbyEnds) {
				r.fullLobby, r.LobbyEnds = r.LobbyEnds, soon
			}
			v = Verdict{Kind: Joined, Debit: r.Stake}
		}
		v.Round = r.clone()
	})
	return v
}

// Leave takes user back out of ch's lobby with no credit. It is for a seat whose ante the
// caller could not collect: Join and Open seat a player before the caller escrows, and an
// unpaid seat left in would be paid out by a refund or counted in a pot. The host leaving
// an empty lobby ends the round; a house lobby stays open, as it was before anyone joined.
func (e *Engine) Leave(ch, user uint64) Verdict {
	v := Verdict{Kind: Ignored}
	e.chans.Do(ch, func(s *State) {
		r := s.round
		if r == nil || r.Phase != Lobby {
			return
		}
		i := slices.IndexFunc(r.Players, func(p Player) bool { return p.User == user })
		if i < 0 {
			return
		}
		r.Players = slices.Delete(r.Players, i, i+1)
		if len(r.Players) < e.rules.Min && !r.fullLobby.IsZero() {
			// The seat that cut the lobby short was never paid for, so neither was the cut.
			r.LobbyEnds, r.fullLobby = r.fullLobby, time.Time{}
		}
		v = Verdict{Kind: Left, Round: r.clone()}
		if len(r.Players) == 0 && r.Host != 0 {
			e.end(s)
		}
	})
	return v
}

// Tick moves ch's round on by the clock: closes the lobby, calls the draw,
// settles. The caller runs it from its sweep.
func (e *Engine) Tick(ch uint64, now time.Time) Verdict {
	v := Verdict{Kind: Ignored}
	e.chans.Do(ch, func(s *State) {
		r := s.round
		if r == nil {
			return
		}
		switch r.Phase {
		case Lobby:
			if now.Before(r.LobbyEnds) {
				return
			}
			if len(r.Players) < e.rules.Min {
				v = e.refund(s, Cancelled)
				return
			}
			r.Phase = Steady
			r.DrawAt = now.Add(e.delay())
			v = Verdict{Kind: Steadied, Round: r.clone()}
		case Steady:
			if now.Before(r.DrawAt) {
				return
			}
			r.Phase = Drawing
			v = Verdict{Kind: DrawNow, Round: r.clone()}
		case Drawing:
			// The caller owes Drawn or Abort; one that never comes must
			// not hold the antes forever.
			if now.Sub(r.DrawAt) >= e.rules.Window {
				v = e.refund(s, Aborted)
			}
		case Live:
			if !r.first.IsZero() && now.Sub(r.first) >= e.rules.Settle ||
				r.first.IsZero() && now.Sub(r.drawnAt) >= e.rules.Window {
				v = e.settle(s)
			}
		}
	})
	return v
}

// delay is the wait between steady and draw, in whole milliseconds.
func (e *Engine) delay() time.Duration {
	span := (e.rules.DelayMax - e.rules.DelayMin).Milliseconds()
	if span <= 0 {
		return e.rules.DelayMin
	}
	return e.rules.DelayMin + time.Duration(e.intn(span+1))*time.Millisecond
}

// Drawn is the draw edit landed at editedAt, the time Discord stamped on it.
// Shots held while it was in flight are judged against it.
func (e *Engine) Drawn(ch uint64, editedAt, now time.Time) Verdict {
	v := Verdict{Kind: Ignored}
	e.chans.Do(ch, func(s *State) {
		r := s.round
		if r == nil || r.Phase != Drawing {
			return
		}
		r.Phase = Live
		r.Drawn, r.drawnAt = editedAt, now
		v.Kind = Drew
		for i := range r.Players {
			p := &r.Players[i]
			if !p.shot() {
				continue
			}
			if p.At.Before(editedAt) {
				p.Out = true
				v.FalseStarts = append(v.FalseStarts, p.User)
			} else if r.first.IsZero() {
				r.first = now
			}
		}
		if e.allOut(r) {
			v = e.settled(s, v.FalseStarts)
			return
		}
		v.Round = r.clone()
	})
	return v
}

// Shoot is user firing in ch: a click on the card or any message, with id
// and at from that interaction's or message's snowflake, arriving now.
func (e *Engine) Shoot(ch, user, id uint64, at, now time.Time) Verdict {
	v := Verdict{Kind: Ignored}
	e.chans.Do(ch, func(s *State) {
		r := s.round
		if r == nil || r.Phase == Lobby {
			return
		}
		p := r.player(user)
		if p == nil || p.Out || p.shot() {
			return
		}
		switch {
		case r.Phase == Drawing:
			// Judged when Drawn says when the draw was.
			p.At, p.ID = at, id
			v.Kind = Hit
		case r.Phase == Steady || at.Before(r.Drawn):
			p.Out, p.At, p.ID = true, at, id
			v.Kind = FalseStart
			v.FalseStarts = []uint64{user}
		default:
			p.At, p.ID = at, id
			if r.first.IsZero() {
				r.first = now
			}
			v.Kind = Hit
		}
		if e.allOut(r) {
			v = e.settled(s, v.FalseStarts)
			return
		}
		v.Round = r.clone()
	})
	return v
}

// Abort gives up on ch's round, say because the draw edit failed. Every
// ante comes back, a false start's too: the round did not happen.
func (e *Engine) Abort(ch uint64) Verdict {
	v := Verdict{Kind: Ignored}
	e.chans.Do(ch, func(s *State) {
		if s.round != nil {
			v = e.refund(s, Aborted)
		}
	})
	return v
}

func (e *Engine) allOut(r *Round) bool {
	return !slices.ContainsFunc(r.Players, func(p Player) bool { return !p.Out })
}

// refund ends s's round paying every ante back.
func (e *Engine) refund(s *State, k Kind) Verdict {
	r := s.round
	v := Verdict{Kind: k, Round: r.clone(), Credits: map[uint64]int64{}}
	if r.Stake > 0 {
		for _, p := range r.Players {
			v.Credits[p.User] = r.Stake
		}
	}
	e.end(s)
	return v
}

func (e *Engine) end(s *State) {
	s.round = nil
	e.live.Add(-1)
}

func (e *Engine) settled(s *State, out []uint64) Verdict {
	v := e.settle(s)
	v.FalseStarts = out
	return v
}

// settle ends s's round: the first valid shot by id takes every ante and
// the jackpot; with no winner, those who didn't false start get their
// ante back and the burned antes join the jackpot.
func (e *Engine) settle(s *State) Verdict {
	r := s.round
	v := Verdict{Kind: Settled, Round: r.clone(), Credits: map[uint64]int64{}}
	var win *Player
	for i := range r.Players {
		p := &r.Players[i]
		if p.Out || !p.shot() {
			continue
		}
		if win == nil || p.At.Before(win.At) || p.At.Equal(win.At) && p.ID < win.ID {
			win = p
		}
	}
	burned := int64(0)
	slinger := s.Gunslinger
	played := r.player(slinger) != nil
	for _, p := range r.Players {
		if p.Out {
			burned += r.Stake
		}
		e.members.Upsert(Who{s.Guild, p.User}, func(m *Member, _ bool) {
			m.Rounds++
			if p.Out {
				m.FalseStarts++
			}
		})
	}
	if win == nil {
		for _, p := range r.Players {
			if !p.Out && r.Stake > 0 {
				v.Credits[p.User] = r.Stake
			}
		}
		s.Jackpot += burned
		if played && r.player(slinger).Out {
			s.Gunslinger, s.Streak = 0, 0
		}
	} else {
		v.Winner = win.User
		// At least 1: a shot in the draw's own millisecond is a real time, and 0 is what
		// BestMS uses for none yet.
		v.MS = max(win.At.Sub(r.Drawn).Milliseconds(), 1)
		v.Pot = r.Stake * int64(len(r.Players))
		v.Jackpot = s.Jackpot
		s.Jackpot = 0
		if played && slinger != win.User {
			v.Bounty = e.rules.BountyPer * int64(s.Streak)
		}
		// The title changes hands only face to face: a gunslinger who sat the round out
		// was not beaten and keeps the streak.
		switch {
		case slinger == win.User:
			s.Streak++
		case played || slinger == 0:
			s.Gunslinger, s.Streak = win.User, 1
		}
		v.Purse = r.Purse
		if pay := v.Pot + v.Jackpot + v.Bounty + v.Purse; pay > 0 {
			v.Credits[win.User] = pay
		}
		e.members.Upsert(Who{s.Guild, win.User}, func(m *Member, _ bool) {
			m.Wins++
			if m.BestMS == 0 || v.MS < m.BestMS {
				m.BestMS = v.MS
				v.Best = true
			}
			m.BestStreak = max(m.BestStreak, s.Streak)
			if v.Bounty > 0 {
				m.Bounties++
			}
		})
	}
	v.Gunslinger, v.Streak = s.Gunslinger, s.Streak
	e.end(s)
	return v
}
