package party

import (
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

const ch = 7

// rig plays one channel with a clock the test moves.
type rig struct {
	t   *testing.T
	h   *Host
	now time.Time // the platform's
	// ahead is how far the caller's clock runs ahead of it.
	ahead time.Duration
}

func open(t *testing.T, name string) *rig {
	t.Helper()
	r := &rig{t: t, h: NewHost(3, rand.New(rand.NewPCG(1, 2)).IntN), now: t0}
	if err := r.h.Open(ch, name); err != nil {
		t.Fatal(err)
	}
	return r
}

// next moves the clock until a frame is due, and shows it if it isn't the last.
func (r *rig) next() Frame {
	r.t.Helper()
	for range 2000 {
		if f, ok := r.h.Step(ch, r.now.Add(r.ahead)); ok {
			if _, again := r.h.Step(ch, r.now.Add(time.Hour)); again {
				r.t.Fatal("a second frame before the first was shown")
			}
			if !f.Over {
				r.h.Shown(ch, r.now, r.now.Add(r.ahead))
			}
			return f
		}
		r.now = r.now.Add(50 * time.Millisecond)
	}
	r.t.Fatal("no frame")
	return Frame{}
}

func (r *rig) say(user uint64, text string, after time.Duration) Outcome {
	return r.h.Play(ch, Play{User: user, Name: string(rune('a' + user)), Text: text, At: r.now.Add(after)})
}

// answer is an unused word holding a fragment.
func answer(t *testing.T, frag string, skip ...string) string {
	t.Helper()
	for w := range strings.Lines(words) {
		w = strings.TrimSpace(w)
		if len(w) > 3 && strings.Contains(w, frag) && !slices.Contains(skip, w) {
			return w
		}
	}
	t.Fatalf("nothing holds %q", frag)
	return ""
}

func TestHost(t *testing.T) {
	h := NewHost(2, nil)
	if err := h.Open(1, "chess"); !errors.Is(err, ErrUnknown) {
		t.Errorf("chess: %v", err)
	}
	for c, want := range map[uint64]string{1: Fuse, 2: Dive} {
		if err := h.Open(c, want); err != nil || h.Live(c) != want {
			t.Errorf("%s: %v, live %q", want, err, h.Live(c))
		}
	}
	if err := h.Open(1, Dive); !errors.Is(err, ErrBusy) {
		t.Errorf("over a live round: %v", err)
	}
	if err := h.Open(3, Dive); !errors.Is(err, ErrFull) {
		t.Errorf("past the cap: %v", err)
	}
	if len(h.Channels()) != 2 {
		t.Errorf("channels %v", h.Channels())
	}
	h.Close(1)
	if h.Live(1) != "" || h.Play(1, Play{User: 1, At: t0}) != Late {
		t.Error("a closed round still plays")
	}
	if _, ok := h.Step(1, t0); ok {
		t.Error("a closed round has a frame")
	}
	h.Shown(1, t0, t0)
}

// A round nobody touches ends, says so, and pays nobody.
func TestNobodyPlays(t *testing.T) {
	for _, name := range []string{Fuse, Dive, Flash, Closest} {
		r := open(t, name)
		f := r.next()
		if !f.Fresh || f.Game != name {
			t.Errorf("%s opens with %+v", name, f)
		}
		for !f.Over {
			f = r.next()
		}
		if !f.Void || len(f.Places) != 0 {
			t.Errorf("%s ended %+v", name, f)
		}
		if took := r.now.Sub(t0); took > 35*time.Second {
			t.Errorf("%s held an empty channel for %v", name, took)
		}
		if r.say(1, "740", 0) != Late {
			t.Errorf("%s took a play after the end", name)
		}
	}
}

func TestFuse(t *testing.T) {
	r := open(t, Fuse)
	f := r.next()
	first := answer(t, f.Prompt)
	for _, bad := range []string{f.Prompt, "zz" + f.Prompt + "zz", first + " " + first, "", "hello there"} {
		if got := r.say(1, bad, time.Second); got != Ignored {
			t.Errorf("%q with %q: %v", bad, f.Prompt, got)
		}
	}
	if r.say(1, first, -time.Second) != Ignored || r.say(1, first, fuseLongest+time.Millisecond) != Ignored {
		t.Error("a word from outside the fuse counted")
	}
	if got := r.say(1, " "+strings.ToUpper(first), time.Second); got != Taken {
		t.Fatalf("%q with %q: %v", first, f.Prompt, got)
	}
	if r.say(2, first, time.Second) != Ignored {
		t.Error("a fragment was answered twice")
	}

	f2 := r.next()
	if f2.Prompt == f.Prompt || f2.Stage != 2 || f2.For >= f.For || f2.Last != "b" || !f2.Fresh {
		t.Errorf("second frame %+v", f2)
	}
	second := answer(t, f2.Prompt, first)
	if r.say(1, second, time.Second) != Already {
		t.Error("somebody went twice in a row")
	}
	if r.say(2, second, time.Second) != Taken {
		t.Fatal("the second player's word was refused")
	}
	r.next()
	end := r.next()
	if !end.Over || end.Void || end.Places[0].User != 2 || end.Places[0].Points != 2 || end.Places[1].Points != 0 {
		t.Errorf("end %+v", end)
	}
}

// One player alone gets a result and no points; a chain that will not die is
// ended, on a fuse that never goes under its floor.
func TestFuseEnds(t *testing.T) {
	r := open(t, Fuse)
	f := r.next()
	r.say(1, answer(t, f.Prompt), 0)
	r.next()
	if end := r.next(); !end.Over || end.Void || end.Places[0].Points != 0 {
		t.Errorf("alone: %+v", end)
	}

	r = open(t, Fuse)
	var used []string
	for f = r.next(); !f.Over; f = r.next() {
		if f.For < fuseShortest {
			t.Fatalf("fuse of %v", f.For)
		}
		w := answer(t, f.Prompt, used...)
		used = append(used, w)
		if got := r.say(uint64(1+len(used)%2), w, 0); got != Taken {
			t.Fatalf("%q: %v", w, got)
		}
	}
	if len(used) != fuseWords || f.Places[0].Points != 5 {
		t.Errorf("%d words, %+v", len(used), f.Places)
	}
}

func TestTheWordList(t *testing.T) {
	all := strings.Split(strings.TrimSuffix(words, "\n"), "\n")
	if len(all) < 170_000 || !slices.IsSorted(all) {
		t.Fatalf("%d words, sorted %v", len(all), slices.IsSorted(all))
	}
	for i, w := range all {
		if w == "" || strings.Trim(w, "abcdefghijklmnopqrstuvwxyz") != "" {
			t.Fatalf("line %d is %q", i+1, w)
		}
		if !isWord(w) {
			t.Fatalf("%q is in the list and not found", w)
		}
	}
	for _, w := range []string{"", "a", "aaaa", "zzzzzz", "aardvar", "aardvarkk", "fal con", "\n", "falcon\nfalconer"} {
		if isWord(w) {
			t.Errorf("%q is not a word", w)
		}
	}
	if len(fragments) < 300 {
		t.Errorf("%d fragments", len(fragments))
	}
	for _, f := range fragments {
		if n := strings.Count(words, f); len(f) != 3 || n < 300 {
			t.Errorf("%q has %d answers", f, n)
		}
	}
}

func TestDive(t *testing.T) {
	r := open(t, Dive)
	if r.say(1, "", 0) != Ignored {
		t.Error("a press before the card was up counted")
	}
	f := r.next()
	start := r.now
	fall := r.h.rounds[ch].round.(*dive).fall
	press := func(user uint64, left time.Duration) Outcome {
		return r.h.Play(ch, Play{User: user, At: start.Add(fall - left)})
	}
	if press(9, fall+time.Second) != Ignored {
		t.Error("a press from before the dive counted")
	}
	if press(1, 2*time.Second) != Taken || press(2, 300*time.Millisecond) != Taken || press(4, -600*time.Millisecond) != Taken || press(3, -200*time.Millisecond) != Taken {
		t.Fatal("a press was refused")
	}
	if press(1, 0) != Already {
		t.Error("somebody pulled up twice")
	}
	if r.say(5, "pull up", 0) != Ignored {
		t.Error("chat pulled up")
	}
	last := f.Speed
	for f = r.next(); !f.Over; f = r.next() {
		if f.Fresh || f.Speed < last {
			t.Errorf("after %d km/h: %+v", last, f)
		}
		last = f.Speed
		if len(f.Places) != 4 || f.Places[0].User != 1 || slices.ContainsFunc(f.Places, func(p Place) bool { return p.Score != 0 || p.Out }) {
			t.Errorf("mid-dive places %+v give something away", f.Places)
		}
	}
	if took := r.now.Sub(start); took < fall || took > fall+Grace+time.Second {
		t.Errorf("a fall of %v ended after %v", fall, took)
	}
	p := f.Places
	if len(p) != 4 || p[2].User != 3 || p[0].User != 2 || p[0].Score != 300 || p[0].Points != 4 || p[1].User != 1 || p[1].Points != 2 ||
		!p[2].Out || p[2].Points != 0 {
		t.Errorf("places %+v", p)
	}
	for range 1000 {
		if d := newDive(rand.IntN).fall; d < diveShortest || d > diveLongest {
			t.Fatalf("a fall of %v", d)
		}
	}
}

func TestFlash(t *testing.T) {
	r := open(t, Flash)
	var f Frame
	for n := flashFirst; n <= flashLast; n++ {
		shown := r.next()
		if len(shown.Prompt) != n || !shown.Fresh || shown.Stage != n-flashFirst+1 {
			t.Fatalf("code %d: %+v", n, shown)
		}
		if r.say(1, shown.Prompt, 0) != Ignored {
			t.Error("a code was copied while it was up")
		}
		hidden := r.next()
		if hidden.Prompt != "" || hidden.Fresh {
			t.Fatalf("not hidden: %+v", hidden)
		}
		if r.say(3, "BCDFH", time.Second) != Taken || r.say(3, "hello", time.Second) != Ignored {
			t.Error("a wrong code is a try and a word is not")
		}
		// The later answer arrives first; the earlier one still wins.
		r.say(1, strings.ToLower(shown.Prompt), 2*time.Second)
		r.say(2, shown.Prompt, 1900*time.Millisecond)
	}
	if f = r.next(); !f.Over || f.Answer != "" {
		t.Fatalf("end %+v", f)
	}
	if p := f.Places; len(p) != 1 || p[0].User != 2 || p[0].Points != 5 {
		t.Errorf("places %+v", p)
	}
}

func TestFlashEndsOnACodeNobodyGets(t *testing.T) {
	r := open(t, Flash)
	code := r.next().Prompt
	r.next()
	if r.say(1, code, flashAnswer+time.Second) != Late {
		t.Error("an answer after the clock counted")
	}
	r.say(1, code, time.Second)
	missed := r.next().Prompt
	r.next()
	r.say(2, "hmmmm", time.Second) // talk, not a second player
	if f := r.next(); !f.Over || f.Void || f.Answer != missed || f.Places[0].Points != 0 {
		t.Errorf("end %+v, want %s missed and nothing paid to one player", f, missed)
	}
}

// Wrong tries alone make a result with no winner.
func TestFlashNobodyRight(t *testing.T) {
	r := open(t, Flash)
	r.next()
	r.next()
	r.say(1, "BCDFH", time.Second)
	r.say(2, "ZXWVT", time.Second)
	if f := r.next(); !f.Over || f.Void || len(f.Places) != 0 || f.Answer == "" {
		t.Errorf("end %+v", f)
	}
}

// A code is fair game only once it is really gone, however late the edit.
func TestFlashCountsFromWhenItHid(t *testing.T) {
	r := open(t, Flash)
	code := r.next().Prompt
	for {
		if _, ok := r.h.Step(ch, r.now); ok {
			break
		}
		r.now = r.now.Add(50 * time.Millisecond)
	}
	if r.say(1, code, time.Second) != Ignored {
		t.Error("copied while the edit was on its way")
	}
	r.now = r.now.Add(2 * time.Second)
	r.h.Shown(ch, time.Time{}, r.now)
	if r.say(1, code, -time.Second) != Ignored || r.say(1, code, time.Second) != Taken {
		t.Error("answers should count from the edit landing")
	}
}

// A caller whose clock is off plays the same game.
func TestTheCallersClockDoesNotMatter(t *testing.T) {
	for _, ahead := range []time.Duration{-5 * time.Second, 5 * time.Second} {
		r := open(t, Closest)
		r.ahead = ahead
		r.next()
		start := r.now
		r.next()
		if took := r.now.Sub(start); took < closestFor || took > closestFor+Grace+time.Second {
			t.Errorf("%v ahead: a %v round took %v", ahead, closestFor, took)
		}
	}
}

func TestClosest(t *testing.T) {
	r := open(t, Closest)
	r.h.rounds[ch].round.(*closest).q = question{prompt: "q", answer: 100}
	r.next()
	guesses := []struct {
		user uint64
		text string
		want Outcome
	}{
		{1, "90", Taken}, {1, "100", Already}, {2, "110", Taken}, {3, "1,000", Taken},
		{4, "about 100", Ignored}, {4, "9223372036854775807", Ignored}, {5, "-5", Taken},
	}
	for i, g := range guesses {
		// Later guesses arrive later, except that 2 made theirs before 1.
		at := time.Duration(i+1) * time.Second
		if g.user == 2 {
			at = 500 * time.Millisecond
		}
		if got := r.say(g.user, g.text, at); got != g.want {
			t.Errorf("%d says %q: %v, want %v", g.user, g.text, got, g.want)
		}
	}
	if r.say(6, "100", closestFor+time.Millisecond) != Late {
		t.Error("a late guess counted")
	}
	f := r.next()
	var order []uint64
	for _, p := range f.Places {
		order = append(order, p.User)
	}
	if !f.Over || f.Answer != "100" || !slices.Equal(order, []uint64{2, 1, 5, 3}) || f.Places[0].Points != 3 {
		t.Errorf("end %+v", f)
	}

	r = open(t, Closest)
	r.h.rounds[ch].round.(*closest).q = question{prompt: "q", answer: 100}
	r.next()
	r.say(1, "99", 0)
	r.say(2, "100", time.Second)
	if f = r.next(); f.Places[0].User != 2 || f.Places[0].Points != 5 {
		t.Errorf("exact: %+v", f.Places)
	}
}

func TestQuestions(t *testing.T) {
	if len(facts) != strings.Count(factText, "\n") || len(facts) < 100 {
		t.Errorf("%d facts from %d lines", len(facts), strings.Count(factText, "\n"))
	}
	seen := map[string]bool{}
	for _, q := range facts {
		if seen[q.prompt] || q.prompt == "" || q.answer <= 0 {
			t.Errorf("bad or repeated: %+v", q)
		}
		seen[q.prompt] = true
	}
	for range 2000 {
		q := crowd(rand.IntN)
		bird := strings.TrimPrefix(q.prompt, "how many ")
		if n := strings.Count(q.crowd, bird); int64(n) != q.answer || n < 5 {
			t.Fatalf("%d %s, answer %d", n, bird, q.answer)
		}
		if n := len([]rune(q.crowd)); n > 400 {
			t.Fatalf("a crowd of %d characters", n)
		}
		if q = quantity(rand.IntN); q.answer < 1000 || q.answer > closestMax {
			t.Fatalf("%+v", q)
		}
	}
}

func TestAttempt(t *testing.T) {
	for _, c := range []struct {
		game, text string
		want       bool
	}{
		{Flash, "bcdfh", true}, {Flash, "hello", false}, {Flash, "bcd", false}, {Flash, "hmmmm", false}, {Flash, "BCDFHJKLMP", false},
		{Closest, "1,234", true}, {Closest, "in 1969", false}, {Fuse, "string", false}, {Dive, "740", false},
	} {
		if got := Attempt(c.game, c.text); got != c.want {
			t.Errorf("%s %q: %v", c.game, c.text, got)
		}
	}
}

func BenchmarkIsWord(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		isWord("peregrination")
	}
}
