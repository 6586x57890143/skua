package lovebird

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"

	"golang.org/x/image/webp"
)

// play is every frame of an animated WebP as a browser would show it, and
// how many times it goes round.
func play(t *testing.T, raw []byte) (frames []*image.RGBA, loops int) {
	t.Helper()
	u24 := func(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 }
	var now *image.RGBA
	for at := 12; at+8 <= len(raw); {
		n := int(binary.LittleEndian.Uint32(raw[at+4:]))
		b := raw[at+8 : at+8+n]
		switch string(raw[at : at+4]) {
		case "VP8X":
			now = image.NewRGBA(image.Rect(0, 0, u24(b[4:])+1, u24(b[7:])+1))
		case "ANIM":
			loops = int(binary.LittleEndian.Uint16(b[4:]))
		case "ANMF":
			still := append([]byte("RIFF\x00\x00\x00\x00WEBP"), b[16:]...)
			binary.LittleEndian.PutUint32(still[4:], uint32(len(still)-8))
			img, err := webp.Decode(bytes.NewReader(still))
			if err != nil {
				t.Fatal(err)
			}
			p := image.Pt(u24(b)*2, u24(b[3:])*2)
			draw.Draw(now, img.Bounds().Add(p), img, image.Point{}, draw.Over)
			c := image.NewRGBA(now.Rect)
			copy(c.Pix, now.Pix)
			frames = append(frames, c)
		}
		at += 8 + n + n&1
	}
	return frames, loops
}

// person is a sitter with n photos, every one in inks of its own.
func person(t *testing.T, id, name string, n int) (*profile, [][]byte, [][]byte) {
	t.Helper()
	o := &profile{id: profileID(id)}
	o.Name, o.Age, o.For, o.Cuckoo = name, 99, "dates", 2
	var pixels, clear [][]byte
	for k := range n {
		img := image.NewRGBA(image.Rect(0, 0, 300, 420))
		for y := range 420 {
			for x := range 300 {
				img.SetRGBA(x, y, color.RGBA{uint8(x*255/300) ^ id[0]*31, uint8(y * 255 / 420), uint8(k*60) + id[1], 255})
			}
		}
		var b bytes.Buffer
		_ = png.Encode(&b, img)
		ph, err := develop(b.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		pixels, clear = append(pixels, ph.pixels), append(clear, ph.image)
	}
	return o, pixels, clear
}

// TestWhatPlaysOnceOpensOnItsEnd: somebody whose Discord doesn't play
// moving pictures sees the first frame, which must be whoever the words
// under it are about.
func TestWhatPlaysOnceOpensOnItsEnd(t *testing.T) {
	a, ap, ac := person(t, "abcdefghijklmnop", "wren", 4)
	b, bp, _ := person(t, "qrstuvwxyzabcdef", "a name as long as they go", 4)
	fresh := &card{view: view{Guess: -1}}
	one, err := sit(a, fresh, ap)
	if err != nil {
		t.Fatal(err)
	}
	two, err := sit(b, fresh, bp)
	if err != nil {
		t.Fatal(err)
	}
	mine, err := snapshot(a, ac)
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := snapshot(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, make := range map[string]func(bool) (drawing, error){
		"liked":   func(s bool) (drawing, error) { return deal(one, &leaving{two, liked}, fromDeck, 3, s) },
		"passed":  func(s bool) (drawing, error) { return deal(two, &leaving{one, passed}, fromDeck, 0, s) },
		"dealt":   func(s bool) (drawing, error) { return deal(one, nil, fromDeck, 7, s) },
		"stolen":  func(s bool) (drawing, error) { return deal(one, nil, fromBeak, 1, s) },
		"shaken":  func(s bool) (drawing, error) { return deal(one, nil, fromShake, 1, s) },
		"matched": func(s bool) (drawing, error) { return match(mine, theirs, s) },
		"dry":     leaving{one, passed}.dusted,
	} {
		t.Run(name, func(t *testing.T) {
			d, err := make(false)
			if err != nil {
				t.Fatal(err)
			}
			frames, loops := play(t, d.raw)
			if loops != 1 || len(frames) < 4 || d.ext != "webp" {
				t.Fatalf("%d frames, %d times, %s", len(frames), loops, d.ext)
			}
			if first, last := frames[0], frames[len(frames)-1]; !bytes.Equal(first.Pix, last.Pix) {
				t.Error("it opens on something other than what it ends on")
			}
			if len(d.raw) > 2<<20 {
				t.Errorf("%d bytes", len(d.raw))
			}
			still, err := make(true)
			if err != nil || still.ext != "png" {
				t.Fatalf("still: %s, %v", still.ext, err)
			}
			img, err := png.Decode(bytes.NewReader(still.raw))
			if err != nil {
				t.Fatal(err)
			}
			was := image.NewRGBA(frames[0].Rect)
			draw.Draw(was, was.Rect, img, image.Point{}, draw.Src)
			if !bytes.Equal(was.Pix, frames[0].Pix) {
				t.Error("still, it's a different picture")
			}
		})
	}

	// A right guess opens hidden and ends clear.
	won := one
	won.guess, won.cuckoo = 2, 2
	d, err := reveal(won, ac, 2, false)
	if err != nil {
		t.Fatal(err)
	}
	frames, loops := play(t, d.raw)
	if loops != 1 || len(frames) < 10 {
		t.Fatalf("%d frames, %d times", len(frames), loops)
	}
	inks := func(img *image.RGBA) int {
		seen, r := map[color.RGBA]bool{}, portrait.Add(table0)
		for y := r.Min.Y * blow; y < r.Max.Y*blow; y++ {
			for x := r.Min.X * blow; x < r.Max.X*blow; x++ {
				seen[img.RGBAAt(x, y)] = true
			}
		}
		return len(seen)
	}
	if a, z := inks(frames[0]), inks(frames[len(frames)-1]); a > 12 || z < 500 {
		t.Errorf("it opens with %d colours in the photo and ends with %d", a, z)
	}
	for _, c := range [][][]byte{ac, nil} {
		if _, err := reveal(won, c, 2, true); err != nil {
			t.Error(err)
		}
	}
	won.photos = nil
	if _, err := reveal(won, nil, 2, false); err != nil {
		t.Error("with no photos:", err)
	}
	// A picture that won't open says so and no more.
	junk := [][]byte{[]byte("junk")}
	if _, err := sit(a, fresh, junk); err == nil {
		t.Error("junk opened")
	}
	if _, err := reveal(won, junk, 2, true); err == nil {
		t.Error("junk was revealed")
	}
	if _, err := snapshot(a, junk); err == nil {
		t.Error("junk was matched")
	}
}

// TestACardKnowsNoMoreThanItsViewer: which egg is planted isn't in the
// picture until it's been called.
func TestACardKnowsNoMoreThanItsViewer(t *testing.T) {
	o, _, _ := person(t, "abcdefghijklmnop", "wren", 0)
	look := func(c *card, cuckoo int) []byte {
		o.Cuckoo = cuckoo
		s, err := sit(o, c, nil)
		if err != nil {
			t.Fatal(err)
		}
		d, err := deal(s, nil, fromHere, 3, true)
		if err != nil {
			t.Fatal(err)
		}
		return d.raw
	}
	for name, c := range map[string]*card{"unguessed": {view: view{Guess: -1}}, "wrong": {view: view{Guess: 0}}} {
		if !bytes.Equal(look(c, 1), look(c, 2)) {
			t.Errorf("%s: the picture gives the cuckoo's egg away", name)
		}
	}
	// New eggs since: the old call marks none of them.
	if !bytes.Equal(look(&card{view: view{Guess: 1, Right: true, Clutch: 5}}, 1), look(&card{view: view{Guess: -1}}, 1)) {
		t.Error("a call on the old eggs shows on the new")
	}
}

func TestNamesOnCards(t *testing.T) {
	for name, want := range map[string]string{"wren": "wren, 99", "Zoë": "Zoe, 99", "鷦鷯": "99", "wren \U0001F426": "wren, 99"} {
		o, _, _ := person(t, "abcdefghijklmnop", name, 0)
		if s, _ := sit(o, nil, nil); s.name != want {
			t.Errorf("%q is %q on a card, want %q", name, s.name, want)
		}
	}
}

// TestScenesComeRound: every room moves, goes on moving and is the same
// picture still.
func TestScenesComeRound(t *testing.T) {
	rooms := map[string]func(bool) (drawing, error){}
	for _, k := range []string{together, apart, alone, asleep} {
		rooms[k] = func(s bool) (drawing, error) { return perch(k, s) }
	}
	for _, b := range []build{{}, {named: true, answers: 2, laid: true, photos: 3, waiting: true}, {named: true, answers: 3, laid: true, photos: 4, open: true}} {
		rooms[b.key()] = b.draw
	}
	for name, room := range rooms {
		d, err := room(false)
		if err != nil {
			t.Fatal(name, err)
		}
		if frames, loops := play(t, d.raw); loops != 0 || len(frames) < loop/2 {
			t.Errorf("%s: %d frames, %d times", name, len(frames), loops)
		}
		if d, err = room(true); err != nil || d.ext != "png" {
			t.Errorf("%s still: %s, %v", name, d.ext, err)
		}
	}
}

// TestScenesAreKeptAndPeopleArent: only a picture with nobody in it stays
// in memory.
func TestScenesAreKeptAndPeopleArent(t *testing.T) {
	m := &Module{easels: make(chan struct{}, 1), prints: map[string]drawing{}}
	n := 0
	draw := func(bool) (drawing, error) { n++; return drawing{[]byte("x"), "png"}, nil }
	for range 3 {
		if _, err := m.drawn(t.Context(), picture{draw: draw}); err != nil {
			t.Fatal(err)
		}
	}
	if n != 3 || len(m.prints) != 0 {
		t.Errorf("drawn %d times, %d kept", n, len(m.prints))
	}
	for i := range keptPictures + 5 {
		for range 2 {
			_, _ = m.drawn(t.Context(), picture{key: "room " + string(rune('a'+i)), draw: draw})
		}
	}
	if n != 3+keptPictures+5 || len(m.prints) > keptPictures {
		t.Errorf("drawn %d times, %d kept", n, len(m.prints))
	}
}
