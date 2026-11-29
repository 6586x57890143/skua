package marquee

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand/v2"
	"testing"
)

// A face near the top of a still, busy ground at its foot: the cover
// keeps the face, at Discord's 2.5:1.
func TestCoverKeepsTheFace(t *testing.T) {
	const w, h = 400, 225
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewPCG(1, 2))
	for y := range h {
		for x := range w {
			c := color.RGBA{20, 30, 40, 255} // a flat night sky
			if y > 170 {                     // grass, all detail
				v := uint8(r.IntN(200))
				c = color.RGBA{v / 3, v, v / 4, 255}
			}
			img.Set(x, y, c)
		}
	}
	for y := 20; y < 60; y++ { // a face
		for x := 140; x < 260; x++ {
			img.Set(x, y, color.RGBA{224, 172, 140, 255})
		}
	}
	var src bytes.Buffer
	if err := jpeg.Encode(&src, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	out, err := jpeg.Decode(bytes.NewReader(cover(src.Bytes())))
	if err != nil {
		t.Fatal(err)
	}
	if b := out.Bounds(); b.Dx() != w || b.Dy() != 160 {
		t.Fatalf("cover is %v", b)
	}
	decoded, _ := jpeg.Decode(bytes.NewReader(src.Bytes()))
	top := band(decoded, 160)
	if top > 20 {
		t.Fatalf("the band starts at %d, below the face", top)
	}
	// Not a JPEG, or already wide: as it came.
	if got := cover([]byte("nope")); string(got) != "nope" {
		t.Fatal("garbage changed")
	}
	wide := image.NewRGBA(image.Rect(0, 0, 500, 100))
	var b bytes.Buffer
	_ = jpeg.Encode(&b, wide, nil)
	if got := cover(b.Bytes()); !bytes.Equal(got, b.Bytes()) {
		t.Fatal("a wide still was cropped")
	}
}
