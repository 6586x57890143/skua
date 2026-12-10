package lovebird

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/6586x57890143/skua/internal/core"
)

// send uploads photos and leaves them unchecked.
func (h *house) send() func() {
	at := h.camera()
	return func() {
		h.t.Helper()
		h.submit(wren, "photos", map[string]any{"photos": upload{at + "/me.jpg", at + "/me.jpg"}, "mine": true})
	}
}

// TestNobodySeesAnUncheckedPhoto: not clear, not as pixel art, not by
// calling the cuckoo's egg and not by matching.
func TestNobodySeesAnUncheckedPhoto(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man", "woman")
	h.settle(wren, "wren", "woman", "man")
	send := h.send()
	send()
	if raw, _ := json.Marshal(h.rest.sent[staffCh]); len(h.rest.sent[staffCh]) != 1 || strings.Contains(string(raw), "wren") || strings.Contains(string(raw), wren.String()) {
		t.Fatalf("what staff were sent: %s", raw)
	}
	send() // again, before anyone looked
	if n := len(h.rest.sent[staffCh]); n != 1 {
		t.Errorf("%d cards for one nest", n)
	}
	for _, clear := range []bool{true, false} {
		if got, err := h.m.book.photos(t.Context(), h.profile(wren), clear); err != nil || len(got) != 0 {
			t.Fatalf("clear %v: %d unchecked photos for anyone, %v", clear, len(got), err)
		}
	}
	h.press(wren, custom("nest")).has(t, "nobody sees them until a moderator")
	c := h.press(robin, custom("deck"))
	c.hasnt(t, "clears up the photos")
	right := h.press(robin, c.id(t, "guess"))
	right.has(t, "✓ that's the cuckoo's")
	right.hasnt(t, "here they are properly")
	like := func(a, b *profile) reply {
		return h.submit(a.User, "like:"+b.id.String(), map[string]any{"part": radio("all")})
	}
	if err := h.m.book.deal(t.Context(), h.profile(wren), h.profile(robin).id, h.clock); err != nil {
		t.Fatal(err)
	}
	like(h.profile(robin), h.profile(wren))
	like(h.profile(wren), h.profile(robin))
	match := h.press(robin, custom("match")+":"+h.profile(wren).id.String())
	match.has(t, "it's a match")
	for _, r := range []reply{right, match} {
		if slices.Contains(r.files, "photo0.jpg") {
			t.Errorf("an unchecked photo went out: %v", r.files)
		}
	}
}

func TestCheckingPhotos(t *testing.T) {
	h := newHouse(t)
	h.settle(wren, "wren", "woman")
	send := h.send()
	them := h.profile(wren).id.String()
	h.press(admin, custom("queue")).has(t, "nothing is waiting")
	h.press(admin, custom("check", them)).has(t, "already dealt with")
	send()
	h.press(robin, custom("check", them)).has(t, "only this server's admins")
	h.press(admin, custom("check", "garbage")).has(t, "older skua")

	h.press(admin, custom("queue")).id(t, "check:"+them)
	look := h.pressSelect(admin, custom("check"), them)
	look.has(t, "wren", "says they're 27")
	look.hasnt(t, wren.String())
	if !slices.Equal(look.files, []string{"photo0.jpg", "photo1.jpg"}) || strings.Count(look.raw, `"spoiler":true`) < 2 {
		t.Errorf("what a moderator sees: %v %s", look.files, look.raw)
	}
	// She swaps them while the moderator looks: their word was about the
	// others.
	send()
	menu := custom("refuse", them, strings.Split(look.id(t, "fine"), ":")[3])
	h.press(admin, look.id(t, "fine")).has(t, "while you were looking")
	h.pressSelect(admin, menu, "gross").has(t, "while you were looking")
	h.press(admin, custom("fine", them, "zz")).has(t, "older skua")
	if got, _ := h.m.book.photos(t.Context(), h.profile(wren), true); len(got) != 0 {
		t.Fatal("photos nobody looked at went up")
	}

	turn := func(why string) reply {
		l := h.press(admin, custom("check", them))
		return h.pressSelect(admin, custom("refuse", them, strings.Split(l.id(t, "fine"), ":")[3]), why)
	}
	turn("made-up").has(t, "older skua")
	turn("gross").has(t, "they'll see why")
	h.run(wren).has(t, "violent, gross or hateful")
	h.press(wren, custom("nest")).has(t, "violent, gross or hateful")
	if n, _, _ := h.m.book.photoCount(t.Context(), h.profile(wren).id); n != 0 {
		t.Error("refused photos were kept")
	}
	send()
	h.run(wren).hasnt(t, "violent, gross")
	// Approved, then changed: it starts over.
	h.press(admin, h.press(admin, custom("check", them)).id(t, "fine")).has(t, "they're up")
	if got, _ := h.m.book.photos(t.Context(), h.profile(wren), true); len(got) != 2 {
		t.Fatalf("%d photos up", len(got))
	}
	send()
	if got, _ := h.m.book.photos(t.Context(), h.profile(wren), true); len(got) != 0 {
		t.Error("new photos went up on the old ones' word")
	}
	turn("person")
	send()
	turn("else")
	at := h.camera()
	h.submit(wren, "photos", map[string]any{"photos": upload{at + "/me.jpg"}, "mine": true}).has(t, "turned your photos down too often")
	// Starting over isn't a way to send more.
	h.press(wren, private("erased")).has(t, "all gone")
	h.clock = h.clock.Add(restAfter)
	h.run(wren).has(t, "closed to you")
}

// TestTheLongestWaitingPhotos come first, however often their owner visits.
func TestTheLongestWaitingPhotos(t *testing.T) {
	h := newHouse(t)
	h.settle(wren, "wren", "woman")
	h.settle(robin, "robin", "man")
	h.send()()
	h.clock = h.clock.AddDate(0, 0, 2)
	h.submit(robin, "photos", map[string]any{"photos": upload{h.camera() + "/me.jpg"}, "mine": true})
	h.clock = h.clock.AddDate(0, 0, 1)
	h.run(wren)
	got, err := h.m.book.unchecked(t.Context(), guildID)
	if err != nil || len(got) != 2 || got[0].String() != h.profile(wren).id.String() {
		t.Errorf("%v, %v", got, err)
	}
}

// TestRefusedBeforeAgreeingAgain leaves an open nest open.
func TestRefusedBeforeAgreeingAgain(t *testing.T) {
	h := newHouse(t)
	h.settle(wren, "wren", "woman")
	h.send()()
	noticeVersion++
	t.Cleanup(func() { noticeVersion = versionOf(false) })
	p := h.profile(wren)
	_, batch, err := h.m.book.unseen(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.m.book.refuse(t.Context(), p, batch, "person"); err != nil || h.profile(wren).state != open {
		t.Errorf("%s, %v", h.profile(wren).state, err)
	}
}

func TestIllegalPhotos(t *testing.T) {
	h := newHouse(t)
	h.settle(wren, "wren", "woman")
	h.send()()
	them := h.profile(wren).id.String()
	look := h.press(admin, custom("check", them))
	h.submit(wren, "photos", map[string]any{"photos": upload{}}) // taken down meanwhile
	h.press(admin, look.id(t, "illegal")).has(t, "✓ erased", "discord and the police")
	h.press(admin, look.id(t, "fine")).has(t, "that profile is gone")
	h.run(wren).has(t, "closed to you")
}

// TestYourOwnPhotos: an admin's are another admin's to check.
func TestYourOwnPhotos(t *testing.T) {
	h := newHouse(t)
	h.settle(wren, "wren", "woman")
	h.send()()
	h.r = core.NewRouter(core.Admins{wren}, nil, h.m.log)
	h.m.Admin = h.r.Admin
	if err := h.r.Add(h.m); err != nil {
		t.Fatal(err)
	}
	h.press(wren, custom("check", h.profile(wren).id.String())).has(t, "another admin")
}

func TestKeepingStill(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	h.settle(wren, "wren", "woman")
	if r := h.run(robin); !slices.Equal(r.files, []string{"lovebird.webp"}) {
		t.Errorf("home has %v", r.files)
	}
	h.press(robin, custom("still")).has(t, "the pictures keep still")
	them := h.profile(wren).id.String()
	for _, r := range []reply{h.run(robin), h.press(robin, custom("nest")), h.press(robin, custom("preview")), h.press(robin, custom("deck")), h.press(robin, custom("pass", them)), h.press(robin, custom("steal"))} {
		if !slices.Equal(r.files, []string{"lovebird.png"}) {
			t.Errorf("a still screen has %v", r.files)
		}
	}
}

// TestWithoutAPicture: a picture that can't be drawn costs only itself.
func TestWithoutAPicture(t *testing.T) {
	h := newHouse(t)
	for _, draw := range []func(bool) (drawing, error){
		func(bool) (drawing, error) { panic("someone's face") },
		func(bool) (drawing, error) { return drawing{}, errOld },
	} {
		s := page("", "words")
		s.pic = &picture{draw: draw}
		h.m.paint(t.Context(), &s)
		if len(s.files) != 0 || len(s.parts) != 1 {
			t.Errorf("it left %d files, %d parts", len(s.files), len(s.parts))
		}
	}
	if strings.Contains(h.logs.String(), "face") {
		t.Error("what it was drawing was logged")
	}
	h.m.prints = map[string]drawing{} // not the ones other tests drew
	h.m.easels <- struct{}{}
	h.m.easels <- struct{}{}
	h.settle(robin, "robin", "man")
	if r := h.run(robin); len(r.files) != 0 || !strings.Contains(r.text, "hello again") {
		t.Errorf("with no easel free: %v %s", r.files, r.text)
	}
}
