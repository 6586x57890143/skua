package party

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

const (
	flashFirst  = 5 // letters in the first code
	flashLast   = 9
	flashShow   = 2500 * time.Millisecond
	flashAnswer = 12 * time.Second

	// flashLetters has no vowels, no Y, N or G, and a code repeats none, so a
	// code can't spell anything.
	flashLetters = "BCDFHJKLMPQRSTVWXZ"
)

// code is a message as a code, or empty if it isn't shaped like one.
func code(text string) string {
	s := strings.ToUpper(strings.TrimSpace(text))
	if len(s) < flashFirst || len(s) > flashLast || strings.Trim(s, flashLetters) != "" {
		return ""
	}
	for i := range s {
		if strings.IndexByte(s[i+1:], s[i]) >= 0 {
			return "" // "hmmmm" is something people say
		}
	}
	return s
}

type flashPhase int

const (
	flashAsk     flashPhase = iota // a new code is due
	flashShowing                   // it is up
	flashHiding                    // the edit that hides it is on its way
	flashOpen                      // hidden, and the clock is running
)

// flash shows a code, hides it, and pays the first to type it back. Each code
// is a letter longer, and the first one nobody gets ends the round.
type flash struct {
	intn   func(int) int
	phase  flashPhase
	code   string
	places []Place  // only those who got one
	tried  []uint64 // the first two to try anything, right or wrong
	last   string
	hideAt time.Time
	from   time.Time // when the code was really gone
	ends   time.Time
	best   Play // the earliest right answer so far
	bestBy time.Time
}

func newFlash(intn func(int) int) *flash { return &flash{intn: intn} }

func (f *flash) stage() int { return len(f.code) - flashFirst + 1 }

func (f *flash) step(now time.Time) (Frame, bool) {
	switch f.phase {
	case flashAsk:
		return f.next(), true
	case flashShowing:
		if now.Before(f.hideAt) {
			return Frame{}, false
		}
		f.phase = flashHiding
		return Frame{Stage: f.stage(), For: flashAnswer}, true
	case flashOpen:
		if f.best.User != 0 {
			// Held a moment, so a quicker answer still on its way can win.
			if now.Before(f.bestBy) {
				return Frame{}, false
			}
			credit(&f.places, f.best, 1)
			f.last, f.best = f.best.Name, Play{}
			if len(f.code) < flashLast {
				return f.next(), true
			}
			return f.over(""), true
		}
		if now.After(f.ends.Add(Grace)) {
			return f.over(f.code), true
		}
	}
	return Frame{}, false
}

func (f *flash) next() Frame {
	n := max(len(f.code)+1, flashFirst)
	letters := []byte(flashLetters)
	for i := range n {
		j := i + f.intn(len(letters)-i)
		letters[i], letters[j] = letters[j], letters[i]
	}
	f.code, f.phase = string(letters[:n]), flashShowing
	return Frame{Fresh: true, Prompt: f.code, Stage: f.stage(), For: flashShow, Last: f.last}
}

func (f *flash) over(missed string) Frame {
	sortPlaces(f.places, func(p Place) int64 { return -p.Score })
	if len(f.tried) > 1 {
		for i := range f.places {
			f.places[i].Points = int(f.places[i].Score)
		}
	}
	return Frame{Over: true, Void: len(f.tried) == 0, Answer: missed, Stage: f.stage(), Places: f.places}
}

func (f *flash) shown(at time.Time) {
	switch f.phase {
	case flashShowing:
		f.hideAt = at.Add(flashShow)
	case flashHiding:
		f.phase, f.from, f.ends = flashOpen, at, at.Add(flashAnswer)
	}
}

func (f *flash) play(p Play) Outcome {
	got := code(p.Text)
	// Not while it is up, nor while the edit that hides it is on its way.
	if got == "" || f.phase != flashOpen || p.At.Before(f.from) {
		return Ignored
	}
	if p.At.After(f.ends) {
		return Late
	}
	// A wrong try is still a player: the round was contested.
	if len(f.tried) < 2 && !slices.Contains(f.tried, p.User) {
		f.tried = append(f.tried, p.User)
	}
	if got != f.code {
		return Taken
	}
	if f.best.User == 0 {
		f.bestBy = p.At.Add(Grace)
	}
	if f.best.User == 0 || p.At.Before(f.best.At) {
		f.best = p
	}
	return Taken
}

// sortPlaces orders places by key, lowest first, keeping arrival order
// between equals.
func sortPlaces(places []Place, key func(Place) int64) {
	slices.SortStableFunc(places, func(a, b Place) int { return cmp.Compare(key(a), key(b)) })
}
