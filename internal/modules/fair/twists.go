package fair

import (
	"math/rand/v2"
	"slices"
)

// The later nights' twists on the case. On the seventh one witness in
// every case is lying; from the eighth a stall may slip a forged clue into
// a rival's; on the ninth the case is split between three stalls, each
// holding a third of its clues until it has taken them all.

const (
	// powersFrom is when the stalls' powers and the envoys open.
	powersFrom = 6
	liarNight  = 7
	forgeFrom  = 8
	splitNight = 9
)

// nobody is an answer no case has, so another asks whether any fits.
var nobody = [4]int{-1, -1, -1, -1}

// falseClue is a clue that isn't so, drawn from r, which a team can still
// find: with it among p's clues nothing fits at all, so a lie shows, and
// whichever clue they take for the lie, no answer but p's fits the rest.
// False when r gives none in a fair number of tries.
func falseClue(p puzzle, s *solver, r *rand.Rand) (clue, bool) {
	for range 24 {
		pick := func() int { return r.IntN(len(s.perms)) }
		h, w, i := pick(), pick(), pick()
		g := &grid{hour: s.perms[h], bird: [4][]int{s.perms[0], s.inverse[w], s.inverse[i], s.inverse[h]}}
		facts := truths(p.size, g, r.IntN(p.size), r)
		for _, c := range facts[:min(len(facts), 12)] {
			if lies(p, c, s) {
				return c, true
			}
		}
	}
	return clue{}, false
}

// lies is whether c among p's clues is a lie a team can find.
func lies(p puzzle, c clue, s *solver) bool {
	all := append(slices.Clone(p.clues), c)
	if s.another(all, nobody) {
		return false
	}
	for i := range p.clues {
		if s.another(slices.Delete(slices.Clone(all), i, i+1), p.answer) {
			return false
		}
	}
	return true
}

// withLiar is a case with a lying witness among its clues, drawn from r:
// lie is which clue it is.
func withLiar(l level, s *solver, r *rand.Rand) (p puzzle, lie int) {
	for {
		p = newPuzzle(l, s, r)
		if c, ok := falseClue(p, s, r); ok {
			lie = r.IntN(len(p.clues) + 1)
			p.clues = slices.Insert(p.clues, lie, c)
			return p, lie
		}
	}
}

// groups is the ninth night's: the stalls drawn in threes.
func groups(secret []byte) [Stalls / 3][3]int {
	order := draw(secret, "split", splitNight, 0).Perm(Stalls)
	var out [Stalls / 3][3]int
	for i, st := range order {
		out[i/3][i%3] = st
	}
	return out
}

// groupOf is stall's group on the split night, and where it stands in it.
func groupOf(secret []byte, stall int) (group, pos int) {
	for g, three := range groups(secret) {
		if i := slices.Index(three[:], stall); i >= 0 {
			return g, i
		}
	}
	return 0, 0
}

// third is the clues the stall at pos holds of a split case: every third.
func third(clues []clue, pos int) []clue {
	var out []clue
	for i, c := range clues {
		if i%3 == pos {
			out = append(out, c)
		}
	}
	return out
}

// split is a case three stalls share, drawn from r: none of them can settle
// it from its own third.
func split(l level, s *solver, r *rand.Rand) puzzle {
	for {
		p := newPuzzle(l, s, r)
		alone := false
		for pos := range 3 {
			if !s.another(third(p.clues, pos), p.answer) {
				alone = true
			}
		}
		if !alone {
			return p
		}
	}
}
