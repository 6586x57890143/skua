package fair

import (
	"fmt"
	"os"
	"reflect"
	"strconv"
	"sync"
	"testing"
)

// answers is every answer that fits clues, found the long way: no stages,
// no shortcuts, so it can't be wrong the way solver would be.
func answers(size int, clues []clue) map[[4]int]bool {
	perms, inverse := permutations(size)
	out := map[[4]int]bool{}
	for h := range perms {
		for w := range perms {
			for i := range perms {
				g := &grid{bird: [4][]int{perms[0], inverse[w], inverse[i], inverse[h]}, hour: perms[h]}
			thieves:
				for t := range size {
					for _, c := range clues {
						if !c.holds(g, t) {
							continue thieves
						}
					}
					out[[4]int{t, perms[w][t], perms[i][t], perms[h][t]}] = true
				}
			}
		}
	}
	return out
}

// Every case has one answer and isn't given away by any two of its clues.
// SKUA_CASES sets how many of each level are drawn.
func TestCasesHaveOneAnswer(t *testing.T) {
	n := 60
	if v, err := strconv.Atoi(os.Getenv("SKUA_CASES")); err == nil {
		n = v
	}
	for name, l := range map[string]level{"easy": easy, "full": full} {
		t.Run(name, func(t *testing.T) {
			s := newSolver(l.size)
			var wg sync.WaitGroup
			var mu sync.Mutex
			sizes, says := map[int]int{}, map[int]int{}
			const lanes = 8
			for lane := range lanes {
				wg.Go(func() {
					for i := lane; i < n; i += lanes {
						p := newPuzzle(l, s, draw([]byte("test"), "case", i, lane))
						if s.another(p.clues, p.answer) {
							t.Errorf("case %d has two answers", i)
						}
						if len(p.clues) < l.least || len(p.clues) > l.most {
							t.Errorf("case %d has %d clues", i, len(p.clues))
						}
						for a := range p.clues {
							for b := range a {
								if !s.another([]clue{p.clues[a], p.clues[b]}, p.answer) {
									t.Errorf("case %d: two clues are enough", i)
								}
							}
						}
						mu.Lock()
						sizes[len(p.clues)]++
						for _, c := range p.clues {
							says[c.says]++
						}
						mu.Unlock()
					}
				})
			}
			wg.Wait()
			t.Logf("clues a case %v, kinds %v", sizes, says)
		})
	}
}

// The solver agrees with trying everything.
func TestSolverAgainstEverything(t *testing.T) {
	for l, n := range map[level]int{easy: 40, full: 2} {
		s := newSolver(l.size)
		for i := range n {
			p := newPuzzle(l, s, draw([]byte("check"), "case", i, 0))
			if got := answers(l.size, p.clues); len(got) != 1 || !got[p.answer] {
				t.Fatalf("case %d: %v; want only %v", i, got, p.answer)
			}
			for c := range p.clues {
				less := append(append([]clue{}, p.clues[:c]...), p.clues[c+1:]...)
				if got := answers(l.size, less); (len(got) > 1) != s.another(less, p.answer) {
					t.Fatalf("case %d without clue %d: %v", i, c, got)
				}
				if l == full {
					break // each of these is eight million grids
				}
			}
		}
	}
}

// A case is the same each time it's drawn and no two teams or nights share
// one, and a filing is only told how much of it is right.
func TestDrawnCases(t *testing.T) {
	s := newSolver(easy.size)
	seen := map[string]bool{}
	for night := range 3 {
		for stall := range Stalls {
			p := newPuzzle(easy, s, draw([]byte("x"), "case", night, stall))
			if again := newPuzzle(easy, s, draw([]byte("x"), "case", night, stall)); !reflect.DeepEqual(p, again) {
				t.Fatal("a case changed between draws")
			}
			if k := fmt.Sprint(p); seen[k] {
				t.Fatal("two teams share a case")
			} else {
				seen[k] = true
			}
			filed := p.answer
			if p.right(filed) != 4 {
				t.Fatal("the answer isn't right")
			}
			filed[where] = (filed[where] + 1) % p.size
			if p.right(filed) != 3 {
				t.Fatal("three parts of four")
			}
		}
	}
}

func BenchmarkFullCase(b *testing.B) {
	s := newSolver(full.size)
	for i := range b.N {
		newPuzzle(full, s, draw([]byte("bench"), "case", i, 0))
	}
}
