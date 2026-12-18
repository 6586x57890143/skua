package fair

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"math/rand/v2"
	"slices"
)

// A case is a theft at the fair. A few birds were each at a place of their
// own, with a thing of their own, at an hour of their own, and one of them
// is the thief. Each clue is a true fact about two or three of those, and
// only together do they say who it was, where, with what and when.

// The kinds of thing a clue is about. thief is the bird nobody has named.
const (
	who = iota
	where
	what
	when
	thief
)

// thing is one value of one kind: the third bird, the first hour.
type thing struct{ kind, n int }

// What a clue says of its things.
const (
	same   = iota // a goes with b
	apart         // a doesn't go with b
	before        // a's hour is earlier than b's
	beside        // a's hour is right before or right after b's
	either        // a goes with b or with c
)

// clue is one fact; c is only for either.
type clue struct {
	says    int
	a, b, c thing
}

// grid is who was where, with what and when: grid[kind][n] is the bird a
// thing goes with, and hour the hour of each bird.
type grid struct {
	bird [4][]int
	hour []int
}

// holder is the bird t goes with.
func (g *grid) holder(t thing, culprit int) int {
	if t.kind == thief {
		return culprit
	}
	return g.bird[t.kind][t.n]
}

func (c clue) holds(g *grid, culprit int) bool {
	a, b := g.holder(c.a, culprit), g.holder(c.b, culprit)
	switch c.says {
	case same:
		return a == b
	case apart:
		return a != b
	case before:
		return g.hour[a] < g.hour[b]
	case beside:
		d := g.hour[a] - g.hour[b]
		return d == 1 || d == -1
	default:
		return a == b || a == g.holder(c.c, culprit)
	}
}

// puzzle is a case: size birds, places, things and hours, the clues in the
// order they're handed out, and the answer.
type puzzle struct {
	size   int
	clues  []clue
	answer [4]int // who, where, what, when
	// more are true clues the case doesn't use.
	more []clue
}

// right is how many parts of a filing are.
func (p puzzle) right(filed [4]int) int {
	n := 0
	for i := range filed {
		if filed[i] == p.answer[i] {
			n++
		}
	}
	return n
}

// permutations of 0 to n-1, each with its inverse.
func permutations(n int) (perms, inverse [][]int) {
	var walk func(p []int, used int)
	walk = func(p []int, used int) {
		if len(p) == n {
			inv := make([]int, n)
			for i, v := range p {
				inv[v] = i
			}
			perms, inverse = append(perms, slices.Clone(p)), append(inverse, inv)
			return
		}
		for v := range n {
			if used&(1<<v) == 0 {
				walk(append(p, v), used|1<<v)
			}
		}
	}
	walk(make([]int, 0, n), 0)
	return perms, inverse
}

// solver finds whether clues leave more than one answer. It fills the grid
// a kind at a time and tries each clue as soon as all it's about is in.
type solver struct {
	size           int
	perms, inverse [][]int
}

func newSolver(size int) *solver {
	p, inv := permutations(size)
	return &solver{size, p, inv}
}

// stage is the step of solve after which c can be tried: hours, then
// places, then things, then the thief.
func (c clue) stage() int {
	at := 0
	for _, t := range []thing{c.a, c.b, c.c} {
		switch t.kind {
		case where:
			at = max(at, 1)
		case what:
			at = max(at, 2)
		case thief:
			at = max(at, 3)
		}
	}
	return at
}

// another is whether some answer but this one fits clues too.
func (s *solver) another(clues []clue, answer [4]int) bool {
	var by [4][]clue
	for _, c := range clues {
		by[c.stage()] = append(by[c.stage()], c)
	}
	g := &grid{}
	g.bird[who] = s.perms[0] // a bird goes with itself
	fits := func(stage, culprit int) bool {
		for _, c := range by[stage] {
			if !c.holds(g, culprit) {
				return false
			}
		}
		return true
	}
	for h := range s.perms {
		g.hour, g.bird[when] = s.perms[h], s.inverse[h]
		if !fits(0, 0) {
			continue
		}
		for w := range s.perms {
			g.bird[where] = s.inverse[w]
			if !fits(1, 0) {
				continue
			}
			for i := range s.perms {
				g.bird[what] = s.inverse[i]
				if !fits(2, 0) {
					continue
				}
				for t := range s.size {
					if [4]int{t, s.perms[w][t], s.perms[i][t], s.perms[h][t]} != answer && fits(3, t) {
						return true
					}
				}
			}
		}
	}
	return false
}

// level is how hard a case is: how many birds, how few and how many clues
// it may take and how many of them may say outright that two things go
// together.
type level struct{ size, least, most, plain int }

var (
	// easy is the first night's, to learn it on.
	easy = level{size: 4, least: 6, most: 10, plain: 2}
	full = level{size: 5, least: 9, most: 13, plain: 1}
)

// spare is how many clues a case has beyond those it needs, so one that
// nobody shares doesn't sink a team.
const spare = 2

// newPuzzle draws a case from r. Every clue but the spare ones was needed
// when they were picked, and no two clues are enough on their own.
func newPuzzle(l level, s *solver, r *rand.Rand) puzzle {
	for {
		if p, ok := try(l, s, r); ok {
			return p
		}
	}
}

func try(l level, s *solver, r *rand.Rand) (puzzle, bool) {
	pick := func() int { return r.IntN(len(s.perms)) }
	h, w, i, t := pick(), pick(), pick(), r.IntN(l.size)
	g := &grid{hour: s.perms[h]}
	g.bird = [4][]int{s.perms[0], s.inverse[w], s.inverse[i], s.inverse[h]}
	p := puzzle{size: l.size, answer: [4]int{t, s.perms[w][t], s.perms[i][t], s.perms[h][t]}}

	facts := truths(l.size, g, t, r)
	// A case is a draw of these that settles it, then cut down to what
	// it needs. The plain ones go first, so few are left.
	plain := 0
	var kept, rest []clue
	for _, c := range facts {
		switch {
		case c.says != same:
		case plain < l.plain:
			plain++
		default:
			continue
		}
		if len(kept) < 6*l.size {
			kept = append(kept, c)
		} else {
			rest = append(rest, c)
		}
	}
	if s.another(kept, p.answer) {
		return p, false
	}
	slices.SortStableFunc(kept, func(a, b clue) int { return rank(a) - rank(b) })
	for n := 0; n < len(kept); {
		less := slices.Delete(slices.Clone(kept), n, n+1)
		if s.another(less, p.answer) {
			n++
		} else {
			kept = less
		}
	}
	if len(kept)+spare < l.least || len(kept)+spare > l.most || len(rest) < spare {
		return p, false
	}
	p.clues = append(kept, rest[:spare]...)
	p.more = rest[spare:min(len(rest), spare+8)]
	for a := range p.clues {
		for b := range a {
			if !s.another([]clue{p.clues[a], p.clues[b]}, p.answer) {
				return p, false
			}
		}
	}
	r.Shuffle(len(p.clues), func(i, j int) { p.clues[i], p.clues[j] = p.clues[j], p.clues[i] })
	return p, true
}

// rank is how soon a clue is tried without: weak ones first, so a case
// comes down to fewer, better clues.
func rank(c clue) int {
	switch c.says {
	case apart:
		return 0
	case either, before:
		return 1
	}
	return 2
}

// truths is every fact about g a clue may say, shuffled. Nothing ever says
// outright what goes with the thief.
func truths(size int, g *grid, culprit int, r *rand.Rand) []clue {
	var all []thing
	for kind := who; kind <= when; kind++ {
		for n := range size {
			all = append(all, thing{kind, n})
		}
	}
	all = append(all, thing{thief, 0})
	var out []clue
	add := func(c clue) {
		if c.holds(g, culprit) {
			out = append(out, c)
		}
	}
	for i, a := range all {
		for _, b := range all[:i] {
			if a.kind == b.kind {
				if a.kind != when && a.kind != thief {
					add(clue{says: before, a: a, b: b})
					add(clue{says: before, a: b, b: a})
					add(clue{says: beside, a: a, b: b})
				}
				continue
			}
			add(clue{says: apart, a: a, b: b})
			if a.kind != thief {
				add(clue{says: same, a: a, b: b})
			}
			if a.kind != when && b.kind != when {
				add(clue{says: before, a: a, b: b})
				add(clue{says: before, a: b, b: a})
				add(clue{says: beside, a: a, b: b})
			}
			for n := range b.n {
				add(clue{says: either, a: a, b: b, c: thing{b.kind, n}})
			}
		}
	}
	r.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}

// draw is the randomness for one thing at one fair, from its secret: the
// same every time it's asked for, so a restart finds the case it left, and
// anyone can check it once the secret is out.
func draw(secret []byte, forWhat string, night, stall int) *rand.Rand {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(forWhat))
	mac.Write(binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, uint32(night)), uint32(stall)))
	return rand.New(rand.NewChaCha8([32]byte(mac.Sum(nil))))
}
