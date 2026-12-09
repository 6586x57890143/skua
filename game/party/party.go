// Package party is the quick games a whole channel piles into: Fuse, Dive,
// Flash and Closest. Each is under two minutes or ends itself, nobody signs
// up, and whoever plays is in.
//
// A round is a state machine that asks for one Frame at a time. The caller
// shows it and says when it was shown, and only then does that frame's clock
// start, so a slow send costs the players nothing and two updates can never
// cross.
package party

import (
	"errors"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/6586x57890143/skua/game"
)

// The games, as New takes them.
const (
	Fuse    = "fuse"
	Dive    = "dive"
	Flash   = "flash"
	Closest = "closest"
)

// Grace is how long after a deadline a play made before it may still arrive.
// Plays are judged on when they were made, not when they got here.
const Grace = 750 * time.Millisecond

// maxPlayers bounds what one round remembers.
const maxPlayers = 200

var (
	ErrBusy    = errors.New("party: a round is already running here")
	ErrFull    = errors.New("party: too many rounds are running")
	ErrUnknown = errors.New("party: no such game")
)

// Play is one message or button press.
type Play struct {
	User uint64
	Name string
	Text string    // empty for a press
	At   time.Time // when it was made, by the platform's clock
}

// Outcome is what a play did.
type Outcome int

const (
	Ignored Outcome = iota // not a play, or not now
	Taken                  // it counts
	Already                // they have had their go
	Late                   // the round was over
)

// Place is one player's standing.
type Place struct {
	User uint64
	Name string
	// Score is words for Fuse, codes for Flash, the guess for Closest, and
	// for Dive the milliseconds left before the ground.
	Score  int64
	Points int
	// Out is a Dive player who pulled up too late.
	Out bool
}

// Frame is what the channel should see now.
type Frame struct {
	Game string
	// Fresh wants a new message in place of the last one; otherwise the last
	// one is edited.
	Fresh bool
	// Over is the last frame. Void with it means nobody played, so there is
	// no result worth showing.
	Over, Void bool

	// Prompt is Fuse's fragment, Flash's code (empty once hidden), or
	// Closest's question. Crowd is what that question counts, if anything.
	Prompt, Crowd string
	// Stage counts from 1: Fuse's word, Flash's code.
	Stage int
	// For is how long the players have from when this is shown.
	For time.Duration
	// Speed is Dive's, in km/h.
	Speed int
	// Last is who won the stage before this one.
	Last string
	// Answer is set when Over: Closest's number, or the code nobody got.
	Answer string
	// Places are the standings when Over, best first: the first has won unless
	// it is Out, and with none nobody did. Before that only Dive has any, the
	// players who have pulled up, in the order they did and with no scores,
	// which would give the ground away.
	Places []Place
}

// round is one game. The Host calls it under its lock, and never calls step
// while a frame is waiting to be shown.
type round interface {
	step(now time.Time) (Frame, bool)
	shown(at time.Time)
	play(p Play) Outcome
}

// Host runs at most one round per channel.
type Host struct {
	mu     sync.Mutex
	rounds map[uint64]*live
	max    int
	intn   func(int) int
}

type live struct {
	round
	game    string
	waiting bool
	over    bool
	// skew is the platform's clock less the caller's. Rounds only ever see
	// the platform's, which is the one plays are stamped with.
	skew time.Duration
}

// NewHost makes a host for up to max rounds at once. A nil intn is the
// ordinary random source.
func NewHost(max int, intn func(int) int) *Host {
	if intn == nil {
		intn = rand.IntN
	}
	return &Host{rounds: map[uint64]*live{}, max: max, intn: intn}
}

// Open starts a game in a channel. Step gives its first frame.
func (h *Host) Open(ch uint64, name string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.rounds[ch] != nil {
		return ErrBusy
	}
	if len(h.rounds) >= h.max {
		return ErrFull
	}
	var r round
	switch name {
	case Fuse:
		r = newFuse(h.intn)
	case Dive:
		r = newDive(h.intn)
	case Flash:
		r = newFlash(h.intn)
	case Closest:
		r = newClosest(h.intn)
	default:
		return ErrUnknown
	}
	h.rounds[ch] = &live{round: r, game: name}
	return nil
}

// Step is the channel's next frame, if it is time for one by the caller's
// clock. Whoever got the frame shows it, then calls Shown, or Close if it
// could not be shown or was Over. Nobody else may Close the round meanwhile:
// the call that follows would land on the next one.
func (h *Host) Step(ch uint64, now time.Time) (Frame, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	l := h.rounds[ch]
	if l == nil || l.waiting {
		return Frame{}, false
	}
	f, ok := l.step(now.Add(l.skew))
	if !ok {
		return Frame{}, false
	}
	f.Game = l.game
	f.Places = slices.Clone(f.Places)
	l.waiting, l.over = true, f.Over
	return f, true
}

// Shown says the last frame went up: at by the platform's clock, now by the
// caller's. A zero at is for an edit that came back with no stamp.
func (h *Host) Shown(ch uint64, at, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	l := h.rounds[ch]
	if l == nil || !l.waiting || l.over {
		return
	}
	if at.IsZero() {
		at = now.Add(l.skew)
	} else {
		l.skew = at.Sub(now)
	}
	l.waiting = false
	l.shown(at)
}

// Play is a message or a press in a channel.
func (h *Host) Play(ch uint64, p Play) Outcome {
	h.mu.Lock()
	defer h.mu.Unlock()
	l := h.rounds[ch]
	if l == nil || l.over {
		return Late
	}
	return l.play(p)
}

// Live is the game running in a channel, or empty.
func (h *Host) Live(ch uint64) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if l := h.rounds[ch]; l != nil {
		return l.game
	}
	return ""
}

// Channels is every channel with a round.
func (h *Host) Channels() []uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]uint64, 0, len(h.rounds))
	for ch := range h.rounds {
		out = append(out, ch)
	}
	return out
}

// Close forgets a channel's round.
func (h *Host) Close(ch uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.rounds, ch)
}

// Attempt reports whether a message could only be a go at a game, rather
// than something somebody said. Fuse's plays are words, so they never are.
func Attempt(name, text string) bool {
	switch name {
	case Flash:
		return code(text) != ""
	case Closest:
		_, ok := game.Number(text)
		return ok
	}
	return false
}

// find is a player's index in places, or -1.
func find(places []Place, user uint64) int {
	return slices.IndexFunc(places, func(p Place) bool { return p.User == user })
}

// credit adds to a player's score, seating them first if need be.
func credit(places *[]Place, p Play, score int64) {
	if i := find(*places, p.User); i >= 0 {
		(*places)[i].Score += score
	} else if len(*places) < maxPlayers {
		*places = append(*places, Place{User: p.User, Name: p.Name, Score: score})
	}
}

// award gives the places, best first, their points. A round needs two
// players to pay: alone, the board would be a matter of patience.
func award(places []Place, points ...int) {
	if len(places) < 2 {
		return
	}
	for i := range places[:min(len(places), len(points))] {
		if !places[i].Out {
			places[i].Points = points[i]
		}
	}
}
