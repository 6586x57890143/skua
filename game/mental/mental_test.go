package mental

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math/rand/v2"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	ofRE      = regexp.MustCompile(`^(\d+)(%|/(\d+)) of (\d+)$`)
	missingRE = regexp.MustCompile(`^(\d+) × \? ([+-]) (\d+) = (\d+)$`)
	clockRE   = regexp.MustCompile(`^minutes from (\d+):(\d\d) to (\d+):(\d\d)$`)
	squareRE  = regexp.MustCompile(`(\d+)²`)
	numRE     = regexp.MustCompile(`\d+`)
)

func atoi(t *testing.T, s string) int {
	t.Helper()
	n, err := strconv.Atoi(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// solve works a prompt out from its text alone, sharing nothing with the code that made it.
func solve(t *testing.T, prompt string) int {
	t.Helper()
	exact := func(a, b int) int {
		if b == 0 || a%b != 0 {
			t.Fatalf("%q has no whole answer", prompt)
		}
		return a / b
	}
	if m := ofRE.FindStringSubmatch(prompt); m != nil {
		div := 100
		if m[3] != "" {
			div = atoi(t, m[3])
		}
		return exact(atoi(t, m[1])*atoi(t, m[4]), div)
	}
	if m := missingRE.FindStringSubmatch(prompt); m != nil {
		b := atoi(t, m[3])
		if m[2] == "-" {
			b = -b
		}
		return exact(atoi(t, m[4])-b, atoi(t, m[1]))
	}
	if m := clockRE.FindStringSubmatch(prompt); m != nil {
		return atoi(t, m[3])*60 + atoi(t, m[4]) - atoi(t, m[1])*60 - atoi(t, m[2])
	}
	var nums []int
	for _, s := range numRE.FindAllString(prompt, -1) {
		nums = append(nums, atoi(t, s))
	}
	if strings.HasPrefix(prompt, "average of ") {
		total := 0
		for _, n := range nums {
			total += n
		}
		return exact(total, len(nums))
	}
	if strings.HasSuffix(prompt, ", ?") {
		a, b, c, d, e := nums[0], nums[1], nums[2], nums[3], nums[4]
		if step := (c - b) - (b - a); (d-c)-(c-b) == step && (e-d)-(d-c) == step {
			return e + (e - d) + step
		}
		k := b - 2*a
		if c != 2*b+k || d != 2*c+k || e != 2*d+k {
			t.Fatalf("%q follows no rule", prompt)
		}
		return 2*e + k
	}
	src := strings.NewReplacer("×", "*", "÷", "/").Replace(squareRE.ReplaceAllString(prompt, "($1*$1)"))
	x, err := parser.ParseExpr(src)
	if err != nil {
		t.Fatalf("%q: %v", prompt, err)
	}
	var eval func(ast.Expr) int
	eval = func(x ast.Expr) int {
		switch x := x.(type) {
		case *ast.ParenExpr:
			return eval(x.X)
		case *ast.BasicLit:
			return atoi(t, x.Value)
		case *ast.BinaryExpr:
			a, b := eval(x.X), eval(x.Y)
			switch x.Op {
			case token.ADD:
				return a + b
			case token.SUB:
				return a - b
			case token.MUL:
				return a * b
			case token.QUO:
				return exact(a, b)
			}
		}
		t.Fatalf("%q: cannot evaluate %T", prompt, x)
		return 0
	}
	return eval(x)
}

var equation = regexp.MustCompile(`(\d+) ([+×÷-]) (\d+) = (\d+)`)

func TestEveryProblemIsRightAndFair(t *testing.T) {
	src := rand.New(rand.NewPCG(1, 2))
	seen := map[string]bool{}
	for range 200_000 {
		p := New(src.IntN)
		if got := solve(t, p.Prompt); got != p.Answer {
			t.Fatalf("%q answers %d, but it is %d", p.Prompt, p.Answer, got)
		}
		if p.Answer < minAnswer || p.Answer > 15_000 {
			t.Fatalf("%q = %d is out of range", p.Prompt, p.Answer)
		}
		if len(p.Hints) != 3 {
			t.Fatalf("%q has %d hints", p.Prompt, len(p.Hints))
		}
		for _, h := range p.Hints {
			if h == "" || len(h) > 80 || strings.Contains(h, "%!") {
				t.Fatalf("%q has a bad hint %q", p.Prompt, h)
			}
			for _, n := range numRE.FindAllString(h, -1) {
				if n == strconv.Itoa(p.Answer) {
					t.Fatalf("%q gives its answer %d away in %q", p.Prompt, p.Answer, h)
				}
			}
			// A worked step in a hint has to be true as well.
			if m := equation.FindStringSubmatch(h); m != nil {
				if got := solve(t, m[1]+" "+m[2]+" "+m[3]); strconv.Itoa(got) != m[4] {
					t.Fatalf("%q has a wrong step %q", p.Prompt, h)
				}
			}
		}
		seen[p.Prompt] = true
	}
	if len(seen) < 100_000 {
		t.Errorf("200000 draws gave %d different problems, want at least 100000", len(seen))
	}
	t.Logf("%d different problems in 200000 draws", len(seen))
}

// TestSamples prints one of each family to read: go test ./mental -run Samples -v
func TestSamples(t *testing.T) {
	src := rand.New(rand.NewPCG(7, 7))
	r := func(lo, hi int) int { return lo + src.IntN(hi-lo+1) }
	for _, f := range families {
		for range 3 {
			prompt, answer, hints := f.make(r)
			t.Log(fmt.Sprintf("%s  [%d]  ", prompt, answer) + strings.Join(hints[:], " | "))
		}
	}
}

func TestABrokenSourceStillReturns(t *testing.T) {
	if p := New(func(int) int { return 0 }); p.Prompt == "" {
		t.Error("no problem at all")
	}
	if p := New(nil); p.Prompt == "" {
		t.Error("the default source made nothing")
	}
}

func BenchmarkNew(b *testing.B) {
	for b.Loop() {
		New(nil)
	}
}
