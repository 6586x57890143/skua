package pixel

import (
	"image"
	"testing"
)

func TestReel(t *testing.T) {
	a := New(20, 10)
	b := a.Copy()
	b.Fill(image.Rect(3, 4, 6, 7), Gold)
	film := Film([]*Canvas{a, a, b, b}, []int{10, 20, 30, 40}, 2)
	if len(film) != 2 || film[0].Beat != 30 || film[1].Beat != 70 || film[1].Image.Bounds() != image.Rect(6, 8, 12, 14) {
		t.Fatalf("%+v", film)
	}
	before := Encoded.Load()
	raw, err := Reel(film, 1)
	if err != nil || string(raw[8:12]) != "WEBP" {
		t.Fatalf("%v", err)
	}
	if Encoded.Load() != before {
		t.Error("it went through the cache")
	}
	if _, err := Reel(film[:1], 1); err == nil {
		t.Error("one frame was let through, which discord breaks on")
	}
	if _, err := Reel([]Frame{{image.NewRGBA(image.Rectangle{}), 1}, film[0]}, 1); err == nil {
		t.Error("an empty frame was let through")
	}
}
