package marquee

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math"
)

// Discord shows an event's cover at 2.5:1 on its page and about 4.6:1 in
// the events list, each cropped from the middle of what it's given, which
// on a film still often cuts through the faces. So skua crops it herself:
// she finds the 4.6:1 strip with the most going on and centres a 2.5:1
// cover on it, so every crop Discord makes of it keeps that strip.
const (
	coverRatio = 2.5
	stripRatio = 4.6
)

// cover is a backdrop cropped for an event: the full-width band at 2.5:1
// that holds the most detail, as a JPEG. It is the backdrop as it came
// when it can't be read or is already that wide.
func cover(src []byte) []byte {
	img, err := jpeg.Decode(bytes.NewReader(src))
	if err != nil {
		return src
	}
	b := img.Bounds()
	h := int(math.Round(float64(b.Dx()) / coverRatio))
	if h <= 0 || h >= b.Dy() {
		return src
	}
	strip := int(math.Round(float64(b.Dx()) / stripRatio))
	// Headroom: a figure's detail is mostly its body, its head above it.
	y := band(img, strip) - strip/5 - (h-strip)/2
	y = max(0, min(y, b.Dy()-h))
	sub, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok {
		return src
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, sub.SubImage(image.Rect(b.Min.X, b.Min.Y+y, b.Max.X, b.Min.Y+y+h)), &jpeg.Options{Quality: 88}); err != nil {
		return src
	}
	return out.Bytes()
}

// band is the top of the h rows of img that hold the most, scored the
// way content-aware croppers do it, no model involved: detail (each
// pixel's brightness against its neighbours', and its colour) and skin,
// which weighs more, so faces win over grass and brickwork, each row weighed by where
// it sits. A dark or flat band (sky, a wall, letterbox bars) scores low on
// its own.
func band(img image.Image, h int) int {
	b := img.Bounds()
	w, rows := b.Dx(), b.Dy()
	// Each row's detail and skin, sampled every other pixel: enough for a
	// choice of where to cut, a few milliseconds on a 1280 wide still.
	detail, skin := make([]float64, rows), make([]float64, rows)
	var most float64
	for y := 1; y < rows-1; y++ {
		var sum float64
		var people int
		for x := 1; x < w-1; x += 2 {
			c, cb, cr := ycc(img.At(b.Min.X+x, b.Min.Y+y))
			n, _, _ := ycc(img.At(b.Min.X+x+1, b.Min.Y+y))
			d, _, _ := ycc(img.At(b.Min.X+x, b.Min.Y+y+1))
			// Detail, and colour: a vivid subject beats a grey background.
			sum += math.Abs(c-n) + math.Abs(c-d) + saturation*math.Hypot(cb-128, cr-128)
			// The usual skin box in YCbCr, any skin, lit or shadowed.
			if c > 40 && cb >= 77 && cb <= 127 && cr >= 137 && cr <= 173 {
				people++
			}
		}
		detail[y], skin[y] = sum, float64(people)/float64(w/2)
		most = max(most, sum)
	}
	// Each row weighs by where it sits: most at a third of the way down,
	// where a still keeps its faces, least at the foot, the ground and legs.
	score := make([]float64, rows)
	for y := range rows {
		if most > 0 {
			score[y] = detail[y] / most
		}
		score[y] += skinWeight * skin[y]
		at := float64(y) / float64(rows)
		score[y] *= 1 + placeWeight*(1-math.Abs(at-1.0/3)/(2.0/3))
	}
	best, bestAt := -1.0, (rows-h)/2
	var window float64
	for y := range h {
		window += score[y]
	}
	for top := 0; top+h <= rows; top++ {
		if top > 0 {
			window += score[top+h-1] - score[top-1]
		}
		if window > best {
			best, bestAt = window, top
		}
	}
	return bestAt
}

// saturation is how much a pixel's colour counts beside its edges.
const saturation = 0.25

// skinWeight is how much a row all skin counts against the row with the
// most detail.
const skinWeight = 4

// placeWeight is how much more a row a third of the way down counts than
// one at the foot of the still.
const placeWeight = 1.5

// ycc is a pixel's brightness and colour, 0 to 255, as JPEG keeps them.
func ycc(c color.Color) (y, cb, cr float64) {
	r, g, b, _ := c.RGBA()
	R, G, B := float64(r>>8), float64(g>>8), float64(b>>8)
	y = 0.299*R + 0.587*G + 0.114*B
	cb = 128 - 0.168736*R - 0.331264*G + 0.5*B
	cr = 128 + 0.5*R - 0.418688*G - 0.081312*B
	return y, cb, cr
}
