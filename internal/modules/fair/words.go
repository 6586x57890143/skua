package fair

import "math/rand/v2"

// The words a case is told in: who might have done it, where they could
// have been, what they might have carried and when. Each night's case
// draws its own from these, so no two read alike.

// word is one thing a case can name, with the art it's drawn with: a
// bird's portrait or an icon.
type word struct{ name, art string }

var (
	birds = []word{
		{"the albatross", "albatross"}, {"the shrike", "shrike"}, {"the goshawk", "goshawk"}, {"the raven", "raven"},
		{"the magpie", "magpie"}, {"the nightingale", "nightingale"}, {"the heron", "heron"}, {"the crane", "crane"},
	}
	places = []word{
		{"the gate", "gate"}, {"the hearth", "hearth"}, {"the bonfire", "campfire"}, {"the cauldron", "pot"},
		{"the scales", "scales"}, {"the bandstand", "drum"}, {"the mirror stall", "mirror"}, {"the banner pole", "banner"},
	}
	goods = []word{
		{"the lantern", "lantern"}, {"the bell", "bell"}, {"the key", "key"}, {"the lute", "lute"},
		{"the purse", "pouch"}, {"the beads", "beads"}, {"the quill", "quill"}, {"the compass", "compass"},
	}
	// hours are in order, and a case takes the first of them.
	hours = []string{"6 pm", "8 pm", "10 pm", "midnight", "2 am"}
)

// cast is one case's words: cast[kind][n] names thing{kind, n}.
type cast [4][]word

// newCast draws size of each from r; hours keep their order.
func newCast(size int, r *rand.Rand) cast {
	pick := func(from []word) []word {
		out := make([]word, len(from))
		copy(out, from)
		r.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
		return out[:size]
	}
	var c cast
	c[who], c[where], c[what] = pick(birds), pick(places), pick(goods)
	for _, h := range hours[:size] {
		c[when] = append(c[when], word{name: h, art: "candle"})
	}
	return c
}

// subject is t at the head of a sentence.
func (c cast) subject(t thing) string {
	switch t.kind {
	case who:
		return c[who][t.n].name
	case where:
		return "whoever was at " + c[where][t.n].name
	case what:
		return "whoever had " + c[what][t.n].name
	case when:
		return "whoever came at " + c[when][t.n].name
	}
	return "the thief"
}

// says is what someone does that t names, or doesn't.
func (c cast) says(t thing, not bool) string {
	n := c.object(t)
	switch {
	case t.kind == what && not:
		return "didn't have " + n
	case t.kind == what:
		return "had " + n
	case t.kind == when && not:
		return "didn't come " + n
	case t.kind == when:
		return "came " + n
	case not:
		return "wasn't " + n
	}
	return "was " + n
}

// object is t after its verb.
func (c cast) object(t thing) string {
	switch t.kind {
	case where, when:
		return "at " + c[t.kind][t.n].name
	}
	return c[t.kind][t.n].name
}

// tell is a clue in words, a bird always first when there is one.
func (c cast) tell(k clue) string {
	a, b := k.a, k.b
	if (k.says == same || k.says == apart) && b.kind == who && a.kind != thief {
		a, b = b, a
	}
	switch k.says {
	case same:
		return c.subject(a) + " " + c.says(b, false)
	case apart:
		return c.subject(a) + " " + c.says(b, true)
	case before:
		return c.subject(a) + " came before " + c.subject(b)
	case beside:
		return c.subject(a) + " came just before or just after " + c.subject(b)
	}
	return c.subject(a) + " " + c.says(b, false) + " or " + c.object(k.c)
}

// answer is a case's four parts in words.
func (c cast) answer(a [4]int) string {
	return c[who][a[who]].name + ", at " + c[where][a[where]].name + ", with " + c[what][a[what]].name + ", at " + c[when][a[when]].name
}
