package party

import (
	_ "embed"
	"strings"
	"time"
)

// words.txt is ENABLE, the public domain word list compiled by Alan Beale
// and M. Cooper, cut to 3 to 20 letters, plus the scramble's own words. One
// lowercase word a line, sorted by byte: isWord searches the text itself, so
// 170,000 words cost no memory beyond the binary.
//
//go:embed words.txt
var words string

// fragments.txt is the three letters in a row that at least 22 of the
// scramble's everyday words share, minus the ones that read badly alone.
// Every one has hundreds of answers.
//
//go:embed fragments.txt
var fragmentText string

var fragments = strings.Fields(fragmentText)

// isWord reports whether w, in lowercase, is in the list.
func isWord(w string) bool {
	if w == "" {
		return false
	}
	lo, hi := 0, len(words) // line starts; the answer, if any, is in [lo, hi)
	for lo < hi {
		mid := (lo + hi) / 2
		start := strings.LastIndexByte(words[lo:mid], '\n') + 1 + lo
		end := start + strings.IndexByte(words[start:], '\n')
		switch got := words[start:end]; {
		case got == w:
			return true
		case got < w:
			lo = end + 1
		default:
			hi = start
		}
	}
	return false
}

const (
	fuseLongest  = 15 * time.Second
	fuseShortest = 5 * time.Second
	fuseStep     = 750 * time.Millisecond // off the fuse for each word
	// fuseWords ends a round nobody will let die.
	fuseWords = 60
)

// fuse is a chain: each word must hold the fragment, and the last one in
// before the fuse runs out wins. Nobody goes twice in a row.
type fuse struct {
	intn   func(int) int
	frag   string
	used   map[string]bool // at most fuseWords
	places []Place
	holder uint64
	last   string
	ask    bool // the next fragment is due
	open   bool // its fragment is up and unanswered
	from   time.Time
	ends   time.Time
}

func newFuse(intn func(int) int) *fuse {
	return &fuse{intn: intn, used: map[string]bool{}, ask: true}
}

func (f *fuse) limit() time.Duration {
	return max(fuseLongest-time.Duration(len(f.used))*fuseStep, fuseShortest)
}

func (f *fuse) step(now time.Time) (Frame, bool) {
	if f.ask && len(f.used) < fuseWords {
		f.ask = false
		prev := f.frag
		for f.frag == prev {
			f.frag = fragments[f.intn(len(fragments))]
		}
		return Frame{Fresh: true, Prompt: f.frag, Stage: len(f.used) + 1, For: f.limit(), Last: f.last}, true
	}
	if !f.ask && !now.After(f.ends.Add(Grace)) {
		return Frame{}, false
	}
	// The winner is whoever holds it, then the rest by words.
	sortPlaces(f.places, func(p Place) int64 {
		if p.User == f.holder {
			return -fuseWords - 1
		}
		return -p.Score
	})
	award(f.places, min(5, 2+len(f.used)/6))
	return Frame{Over: true, Void: len(f.used) == 0, Stage: len(f.used), Places: f.places}, true
}

func (f *fuse) shown(at time.Time) {
	f.open, f.from, f.ends = true, at, at.Add(f.limit())
}

func (f *fuse) play(p Play) Outcome {
	w := strings.ToLower(strings.TrimSpace(p.Text))
	// ponytail: between two players the first to arrive wins the link, not
	// the first to type; hold each link for Grace if that is ever felt.
	if !f.open || p.At.Before(f.from) || p.At.After(f.ends) ||
		len(w) <= len(f.frag) || !strings.Contains(w, f.frag) || !isWord(w) {
		return Ignored
	}
	if p.User == f.holder || f.used[w] {
		return Already
	}
	f.used[w] = true
	credit(&f.places, p, 1)
	f.holder, f.last = p.User, p.Name
	f.open, f.ask = false, true
	return Taken
}
