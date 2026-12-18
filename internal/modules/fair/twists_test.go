package fair

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"testing"
)

// cases is how many of each twist to draw, SKUA_CASES for more.
func cases(n int) int {
	if v, err := strconv.Atoi(os.Getenv("SKUA_CASES")); err == nil {
		return v
	}
	if raced {
		return 1
	}
	return n
}

// A lying witness can be found: with it in nothing fits, and taking any
// other clue for the lie leaves no answer but the right one.
func TestLiars(t *testing.T) {
	s := newSolver(full.size)
	for n := range cases(6) {
		p, lie := withLiar(full, s, draw([]byte("liars"), "case", liarNight, n))
		if s.another(p.clues, nobody) {
			t.Fatal("a lie that fits", n)
		}
		truth := puzzle{size: p.size, answer: p.answer, clues: slices.Delete(slices.Clone(p.clues), lie, lie+1)}
		if got := answers(p.size, truth.clues); len(got) != 1 || !got[p.answer] {
			t.Fatal("the true clues don't settle it", n, len(got))
		}
		for i := range p.clues {
			if got := answers(p.size, slices.Delete(slices.Clone(p.clues), i, i+1)); len(got) > 1 || len(got) == 1 && !got[p.answer] {
				t.Fatalf("case %d: taking clue %d for the lie gives %v", n, i, got)
			}
		}
	}
}

// A forgery is drawn against any case, split ones too.
func TestForgeries(t *testing.T) {
	s := newSolver(full.size)
	found := 0
	for n := range cases(20) {
		p := newPuzzle(full, s, draw([]byte("forge"), "case", forgeFrom, n))
		if c, ok := falseClue(p, s, draw([]byte("forge"), "forge", forgeFrom, n)); ok {
			found++
			if !lies(p, c, s) {
				t.Fatal("a forgery nobody can find")
			}
		}
	}
	if found < cases(20)*9/10 {
		t.Fatalf("only %d of %d cases took a forgery", found, cases(20))
	}
}

// The split night deals every stall into one three, and no stall settles
// its three's case alone.
func TestSplit(t *testing.T) {
	seen := map[int]bool{}
	for _, three := range groups([]byte("split")) {
		for _, st := range three {
			seen[st] = true
		}
	}
	if len(seen) != Stalls {
		t.Fatal("the threes miss a stall", seen)
	}
	s := newSolver(full.size)
	for n := range cases(10) {
		p := split(full, s, draw([]byte("split"), "split", splitNight, n))
		for pos := range 3 {
			if len(answers(p.size, third(p.clues, pos))) == 1 {
				t.Fatal(fmt.Sprint("a third settles case ", n))
			}
		}
	}
}
