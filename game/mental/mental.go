// Package mental makes mental arithmetic problems: ones most people can do in
// their head inside a minute, a small step past plain sums. They are built
// rather than listed, so a channel never runs out or sees a pattern to learn.
//
// Every problem has a whole-number answer and three hints that walk the way a
// person would do it: the method, the first step worked out, and what is left
// to do. No hint contains the answer.
package mental

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
)

// Problem is one question.
type Problem struct {
	Prompt string
	Answer int
	// Hints are vaguest first.
	Hints []string
}

// minAnswer keeps out answers small enough to find by typing every number.
const minAnswer = 12

// rng draws a whole number in [lo, hi].
type rng func(lo, hi int) int

type family func(rng) (prompt string, answer int, hints [3]string)

// families are drawn from by weight: the middle of the range comes up most, and a small
// family (there are only so many squares) comes up less, so it does not repeat,
// with an easy or a hard one now and then.
var families = []struct {
	weight int
	make   family
}{
	{3, sum}, {3, difference}, {4, chain}, {3, timesDigit}, {4, timesNear}, {3, timesNice},
	{3, division}, {5, order}, {3, percent}, {2, fraction}, {2, square}, {1, squares},
	{5, missing}, {4, average}, {3, sequence}, {3, clock},
}

// New makes a problem. intn draws uniformly from [0, n); nil is math/rand/v2.
func New(intn func(int) int) Problem {
	if intn == nil {
		intn = rand.IntN
	}
	r := func(lo, hi int) int { return lo + intn(hi-lo+1) }
	total := 0
	for _, f := range families {
		total += f.weight
	}
	var p Problem
	// Most draws are good. The bound is for a broken intn, which then gets the last draw
	// rather than a hang.
	for range 100 {
		pick := intn(total)
		for _, f := range families {
			if pick -= f.weight; pick < 0 {
				prompt, answer, hints := f.make(r)
				p = Problem{Prompt: prompt, Answer: answer, Hints: hints[:]}
				break
			}
		}
		if p.fair() {
			break
		}
	}
	return p
}

// fair refuses a problem whose answer is tiny or is already printed in it.
func (p Problem) fair() bool {
	if p.Answer < minAnswer {
		return false
	}
	answer := strconv.Itoa(p.Answer)
	for _, line := range append([]string{p.Prompt}, p.Hints...) {
		for _, n := range strings.FieldsFunc(line, func(c rune) bool { return c < '0' || c > '9' }) {
			if n == answer {
				return false
			}
		}
	}
	return true
}

// split is n as its leading digit's worth and the rest: 276 is 200 and 76.
func split(n int) (head, rest int) {
	unit := 1
	for n/unit >= 10 {
		unit *= 10
	}
	return n / unit * unit, n % unit
}

// rough is a number that does not end in zero, which would make the sum it is
// for trivial. It is in [lo, hi], or up to 9 past an hi that does end in zero.
func rough(r rng, lo, hi int) int {
	n := r(lo, hi)
	if n%10 == 0 {
		n += r(1, 9)
	}
	return n
}

func sum(r rng) (string, int, [3]string) {
	a, b := rough(r, 120, 780), rough(r, 110, 680)
	head, rest := split(b)
	return fmt.Sprintf("%d + %d", a, b), a + b, [3]string{
		fmt.Sprintf("split %d into %d and %d", b, head, rest),
		fmt.Sprintf("%d + %d = %d", a, head, a+head),
		fmt.Sprintf("now add %d to %d", rest, a+head),
	}
}

func difference(r rng) (string, int, [3]string) {
	b := rough(r, 110, 480)
	a := b + rough(r, 35, 450)
	head, rest := split(b)
	return fmt.Sprintf("%d - %d", a, b), a - b, [3]string{
		fmt.Sprintf("take %d off first, then %d", head, rest),
		fmt.Sprintf("%d - %d = %d", a, head, a-head),
		fmt.Sprintf("now take %d off %d", rest, a-head),
	}
}

func chain(r rng) (string, int, [3]string) {
	a, b, c := rough(r, 23, 98), rough(r, 23, 98), rough(r, 13, 79)
	return fmt.Sprintf("%d + %d - %d", a, b, c), a + b - c, [3]string{
		"left to right, one step at a time",
		fmt.Sprintf("%d + %d = %d", a, b, a+b),
		fmt.Sprintf("now take %d off %d", c, a+b),
	}
}

func timesDigit(r rng) (string, int, [3]string) {
	a, d := rough(r, 23, 189), r(3, 9)
	head, rest := a/10*10, a%10
	return fmt.Sprintf("%d × %d", a, d), a * d, [3]string{
		fmt.Sprintf("split %d into %d and %d", a, head, rest),
		fmt.Sprintf("%d × %d = %d", head, d, head*d),
		fmt.Sprintf("now add %d × %d to %d", rest, d, head*d),
	}
}

// timesNear is a multiplication one or two off a round number.
func timesNear(r rng) (string, int, [3]string) {
	a := rough(r, 12, 89)
	round := []int{10, 20, 20, 30, 30, 40, 50, 100}[r(0, 7)]
	off := r(1, 2)
	count := []string{"one", "two"}[off-1]
	b, word, last := round+off, "more", "now add %d to %d"
	if r(0, 1) == 0 {
		b, word, last = round-off, "less", "now take %d off %d"
	}
	return fmt.Sprintf("%d × %d", a, b), a * b, [3]string{
		fmt.Sprintf("%d is %s %s than %d", b, count, word, round),
		fmt.Sprintf("%d × %d = %d", a, round, a*round),
		fmt.Sprintf(last, a*off, a*round),
	}
}

// timesNice is a multiplication with a shortcut: 15 and 25.
func timesNice(r rng) (string, int, [3]string) {
	if r(0, 1) == 0 {
		a := rough(r, 12, 68)
		return fmt.Sprintf("%d × 15", a), a * 15, [3]string{
			"15 is 10 and half of 10",
			fmt.Sprintf("%d × 10 = %d", a, a*10),
			fmt.Sprintf("now add half of %d to %d", a*10, a*10),
		}
	}
	a := 4 * r(4, 32)
	return fmt.Sprintf("%d × 25", a), a * 25, [3]string{
		"25 is a quarter of 100",
		fmt.Sprintf("%d × 100 = %d", a, a*100),
		fmt.Sprintf("half of that is %d; halve it again", a*50),
	}
}

func division(r rng) (string, int, [3]string) {
	d, q := r(3, 14), rough(r, 13, 79)
	if d == 10 {
		d = 15
	}
	n, tens := d*q, q/10*10
	return fmt.Sprintf("%d ÷ %d", n, d), q, [3]string{
		fmt.Sprintf("build up to %d in tens of %d", n, d),
		fmt.Sprintf("%d × %d = %d", tens, d, tens*d),
		fmt.Sprintf("that leaves %d to split by %d", n-tens*d, d),
	}
}

func order(r rng) (string, int, [3]string) {
	a, b, c, d := r(6, 79), r(4, 14), r(6, 12), r(3, 39)
	return fmt.Sprintf("%d + %d × %d - %d", a, b, c, d), a + b*c - d, [3]string{
		"times goes before plus and minus",
		fmt.Sprintf("%d × %d = %d", b, c, b*c),
		fmt.Sprintf("%d + %d = %d; now take off %d", a, b*c, a+b*c, d),
	}
}

func percent(r rng) (string, int, [3]string) {
	p := []int{5, 15, 20, 25, 30, 35, 40, 45, 60, 70, 75, 80}[r(0, 11)]
	n := 20 * r(4, 60)
	prompt, answer := fmt.Sprintf("%d%% of %d", p, n), p*n/100
	ten := n / 10
	first, step := "find 10% first", fmt.Sprintf("10%% of %d = %d", n, ten)
	switch {
	case p == 25 || p == 75:
		last := "now halve it again"
		if p == 75 {
			last = fmt.Sprintf("half of that is %d; add the two", n/4)
		}
		return prompt, answer, [3]string{fmt.Sprintf("think in quarters: %d%% is %d of them", p, p/25),
			fmt.Sprintf("half of %d is %d", n, n/2), last}
	case p == 5:
		return prompt, answer, [3]string{first, step, "now halve it"}
	case p%10 == 5:
		return prompt, answer, [3]string{first, step,
			fmt.Sprintf("now %d × %d, plus half of %d", p/10, ten, ten)}
	default:
		return prompt, answer, [3]string{first, step, fmt.Sprintf("now %d × %d", p/10, ten)}
	}
}

func fraction(r rng) (string, int, [3]string) {
	f := [][2]int{{2, 3}, {3, 4}, {2, 5}, {3, 5}, {4, 5}, {5, 6}, {2, 7}, {3, 7}, {4, 7}, {5, 7}, {3, 8},
		{5, 8}, {7, 8}, {2, 9}, {4, 9}, {5, 9}, {7, 9}, {5, 12}, {7, 12}}[r(0, 18)]
	share := r(6, 35)
	n := share * f[1]
	return fmt.Sprintf("%d/%d of %d", f[0], f[1], n), share * f[0], [3]string{
		fmt.Sprintf("split %d into %d equal shares", n, f[1]),
		fmt.Sprintf("%d ÷ %d = %d", n, f[1], share),
		fmt.Sprintf("now %d × %d", f[0], share),
	}
}

func square(r rng) (string, int, [3]string) {
	if r(0, 2) == 0 {
		t := r(2, 11)
		n := t*10 + 5
		return fmt.Sprintf("%d²", n), n * n, [3]string{
			fmt.Sprintf("it ends in 25; the front is %d times the next number up", t),
			fmt.Sprintf("%d × %d = %d", t, t+1, t*(t+1)),
			fmt.Sprintf("now write 25 after %d", t*(t+1)),
		}
	}
	round := 10 * r(2, 6)
	d := r(1, 4)
	n := round + d
	if r(0, 1) == 0 {
		n = round - d
	}
	other := 2*n - round
	return fmt.Sprintf("%d²", n), n * n, [3]string{
		fmt.Sprintf("it is %d × %d, plus %d × %d", round, other, d, d),
		fmt.Sprintf("%d × %d = %d", round, other, round*other),
		fmt.Sprintf("now add %d to %d", d*d, round*other),
	}
}

func squares(r rng) (string, int, [3]string) {
	b, gap := r(11, 48), r(2, 6)
	a := b + gap
	return fmt.Sprintf("%d² - %d²", a, b), a*a - b*b, [3]string{
		"no squaring needed: it is their sum times their difference",
		fmt.Sprintf("%d + %d = %d", a, b, a+b),
		fmt.Sprintf("now %d × %d", a+b, gap),
	}
}

func missing(r rng) (string, int, [3]string) {
	a, x, b := r(3, 12), r(12, 45), r(7, 89)
	if a == 10 {
		a = 13
	}
	if r(0, 1) == 0 {
		return fmt.Sprintf("%d × ? + %d = %d", a, b, a*x+b), x, [3]string{
			"undo it from the right",
			fmt.Sprintf("%d - %d = %d", a*x+b, b, a*x),
			fmt.Sprintf("now %d ÷ %d", a*x, a),
		}
	}
	b = min(b, a*x-1)
	return fmt.Sprintf("%d × ? - %d = %d", a, b, a*x-b), x, [3]string{
		"undo it from the right",
		fmt.Sprintf("%d + %d = %d", a*x-b, b, a*x),
		fmt.Sprintf("now %d ÷ %d", a*x, a),
	}
}

func average(r rng) (string, int, [3]string) {
	mean := r(18, 88)
	a, b, c := mean+r(-9, 9), mean+r(-9, 9), mean+r(-9, 9)
	d := 4*mean - a - b - c
	if d < 1 {
		d, a = a, mean // unfair on purpose: fair sees the mean in the prompt and redraws
	}
	return fmt.Sprintf("average of %d, %d, %d, %d", a, b, c, d), mean, [3]string{
		"add them up, then split four ways",
		fmt.Sprintf("the first two make %d, the last two %d", a+b, c+d),
		fmt.Sprintf("now halve %d twice", a+b+c+d),
	}
}

// sequence asks for the next number where the rule is either a gap that
// grows evenly or doubling with a constant.
func sequence(r rng) (string, int, [3]string) {
	terms := make([]int, 6)
	var hints [3]string
	if r(0, 2) > 0 {
		gap, step := r(2, 12), r(1, 7)
		terms[0] = r(1, 40)
		for i := 1; i < len(terms); i++ {
			terms[i] = terms[i-1] + gap + (i-1)*step
		}
		hints = [3]string{
			"look at the gaps between them",
			fmt.Sprintf("the gaps go %d, %d, %d: up by %d each time", gap, gap+step, gap+2*step, step),
			fmt.Sprintf("the next gap is %d", gap+4*step),
		}
	} else {
		c := r(-3, 5)
		if c == 0 {
			c = 1
		}
		terms[0] = r(4, 14)
		for i := 1; i < len(terms); i++ {
			terms[i] = 2*terms[i-1] + c
		}
		word := fmt.Sprintf("plus %d", c)
		if c < 0 {
			word = fmt.Sprintf("minus %d", -c)
		}
		hints = [3]string{
			"each one is a bit off double the last",
			fmt.Sprintf("%d doubled is %d, and the next is %d", terms[0], 2*terms[0], terms[1]),
			fmt.Sprintf("double %d, then %s", terms[4], word),
		}
	}
	return fmt.Sprintf("%d, %d, %d, %d, %d, ?", terms[0], terms[1], terms[2], terms[3], terms[4]), terms[5], hints
}

func clock(r rng) (string, int, [3]string) {
	h1, m1 := r(6, 17), rough(r, 11, 49)
	h2, m2 := h1+r(2, 5), rough(r, 3, 49)
	to, full := 60-m1, (h2-h1-1)*60
	return fmt.Sprintf("minutes from %d:%02d to %d:%02d", h1, m1, h2, m2), to + full + m2, [3]string{
		"go to the next full hour first",
		fmt.Sprintf("that is %d; from %d:00 to %d:00 is %d more", to, h1+1, h2, full),
		fmt.Sprintf("you are at %d; now add the last %d", to+full, m2),
	}
}
