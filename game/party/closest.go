package party

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/6586x57890143/skua/game"
)

// facts.txt is "answer|question" lines. Only things that will still be true
// next year: no populations, no records somebody is trying to break.
//
//go:embed facts.txt
var factText string

type question struct {
	prompt, crowd string
	answer        int64
}

var facts = func() []question {
	var out []question
	for line := range strings.Lines(factText) {
		answer, prompt, ok := strings.Cut(strings.TrimSpace(line), "|")
		n, err := strconv.ParseInt(answer, 10, 64)
		if ok && err == nil {
			out = append(out, question{prompt: prompt, answer: n})
		}
	}
	return out
}()

const (
	closestFor = 20 * time.Second
	// closestMax is past any answer, and small enough that a distance can't
	// overflow.
	closestMax = 1_000_000_000_000
)

// closest asks for a number nobody quite knows. First guess counts, nearest
// wins, the earlier of two as near.
type closest struct {
	q      question
	places []Place
	asked  bool
	from   time.Time
	ends   time.Time
	at     map[uint64]time.Time
}

func newClosest(intn func(int) int) *closest {
	c := &closest{at: map[uint64]time.Time{}}
	switch intn(5) {
	case 0, 1:
		c.q = crowd(intn)
	case 2:
		c.q = quantity(intn)
	default:
		c.q = facts[intn(len(facts))]
	}
	return c
}

// crowd is a flock to count at a glance, with two others mixed in.
func crowd(intn func(int) int) question {
	birds := []string{"🐦", "🦆", "🦉", "🦅", "🐧", "🐔"}
	for i := range 3 {
		j := i + intn(len(birds)-i)
		birds[i], birds[j] = birds[j], birds[i]
	}
	const across, down = 12, 9
	var b strings.Builder
	n := int64(0)
	// How common the one that counts is, so the share can't be learned.
	share := 25 + intn(45)
	for i := range across * down {
		bird := birds[1+intn(2)]
		if intn(100) < share {
			bird = birds[0]
			n++
		}
		b.WriteString(bird)
		if i%across == across-1 {
			b.WriteByte('\n')
		} else {
			b.WriteByte(' ')
		}
	}
	return question{prompt: "how many " + birds[0], crowd: strings.TrimSpace(b.String()), answer: n}
}

// quantity is a sum too long to finish in time.
func quantity(intn func(int) int) question {
	r := func(lo, hi int) int64 { return int64(lo + intn(hi-lo+1)) }
	switch intn(5) {
	case 0:
		d, h := r(2, 9), r(2, 23)
		return question{prompt: fmt.Sprintf("how many seconds in %d days and %d hours", d, h), answer: (d*24 + h) * 3600}
	case 1:
		w, d := r(3, 40), r(2, 6)
		return question{prompt: fmt.Sprintf("how many minutes in %d weeks and %d days", w, d), answer: (w*7 + d) * 1440}
	case 2:
		a, b := r(213, 987), r(213, 987)
		return question{prompt: fmt.Sprintf("what is %d × %d", a, b), answer: a * b}
	case 3:
		n := r(120, 900)
		return question{prompt: fmt.Sprintf("what do the numbers from 1 to %d add up to", n), answer: n * (n + 1) / 2}
	default:
		n := r(13, 39)
		return question{prompt: fmt.Sprintf("what is %d × %d × %d", n, n, n), answer: n * n * n}
	}
}

func (c *closest) step(now time.Time) (Frame, bool) {
	if !c.asked {
		c.asked = true
		return Frame{Fresh: true, Prompt: c.q.prompt, Crowd: c.q.crowd, For: closestFor}, true
	}
	if !now.After(c.ends.Add(Grace)) {
		return Frame{}, false
	}
	sortPlaces(c.places, func(p Place) int64 { return c.at[p.User].UnixMilli() })
	sortPlaces(c.places, c.off)
	win := 3
	if len(c.places) > 0 && c.off(c.places[0]) == 0 {
		win = 5
	}
	award(c.places, win, 1)
	return Frame{Over: true, Void: len(c.places) == 0, Prompt: c.q.prompt,
		Answer: strconv.FormatInt(c.q.answer, 10), Places: c.places}, true
}

func (c *closest) off(p Place) int64 {
	if d := p.Score - c.q.answer; d >= 0 {
		return d
	}
	return c.q.answer - p.Score
}

func (c *closest) shown(at time.Time) { c.from, c.ends = at, at.Add(closestFor) }

func (c *closest) play(p Play) Outcome {
	n, ok := game.Number(p.Text)
	if !ok || n > closestMax || n < -closestMax || c.ends.IsZero() || p.At.Before(c.from) ||
		len(c.places) >= maxPlayers {
		return Ignored
	}
	if p.At.After(c.ends) {
		return Late
	}
	if find(c.places, p.User) >= 0 {
		return Already
	}
	c.places = append(c.places, Place{User: p.User, Name: p.Name, Score: n})
	c.at[p.User] = p.At
	return Taken
}
