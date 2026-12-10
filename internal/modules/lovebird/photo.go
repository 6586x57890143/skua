package lovebird

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // decoded, never written

	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/pixel"
)

const (
	maxUpload = 12 << 20
	maxPixels = 25_000_000
	maxDecode = 100 << 20 // what one picture may take decoded; see weight
	longSide  = 1080
	// cells is a hidden photo's short side: enough for a pose and its
	// colours, too few for a face.
	cells = 22
	inks  = 12
)

var errPhoto = core.Tell("skua couldn't read that picture; send a jpeg, png or webp under 12 MB and 25 megapixels")

// errHeavy is a kind of file that takes several times the memory to open.
var errHeavy = core.Tell("that kind of picture takes too much to open at its size; save a copy under 5 megapixels and send that")

// cdn is the only place a photo is fetched from.
var cdn = func(u *url.URL) bool {
	return u.Scheme == "https" && u.User == nil && (u.Host == "cdn.discordapp.com" || u.Host == "media.discordapp.net")
}

var fetcher = &http.Client{
	Timeout:       20 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// fetch is an uploaded file's bytes. Its errors never carry the link, which
// opens the picture for anyone who has it.
func fetch(ctx context.Context, link string) ([]byte, error) {
	u, err := url.Parse(link)
	if err != nil || !cdn(u) {
		return nil, errPhoto
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, errPhoto
	}
	res, err := fetcher.Do(req)
	if err != nil {
		return nil, errors.New("lovebird: fetching an upload failed")
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, errors.New("lovebird: fetching an upload: " + res.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxUpload+1))
	if err != nil {
		return nil, errors.New("lovebird: an upload was cut short")
	}
	if len(raw) > maxUpload {
		return nil, errPhoto
	}
	return raw, nil
}

// develop redraws an upload from its pixels alone, so nothing else in the
// file survives: no place, no time, no camera, no thumbnail. It gives the
// photo turned the right way up and the pixel art that stands in for it.
func develop(raw []byte) (photo, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || format != "jpeg" && format != "png" && format != "webp" ||
		cfg.Width < cells || cfg.Height < cells || cfg.Width > maxPixels/cfg.Height {
		return photo{}, errPhoto
	}
	if cfg.Width*cfg.Height*weight(raw, format, cfg.ColorModel) > maxDecode {
		return photo{}, errHeavy
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return photo{}, errPhoto
	}
	turn := 1
	if format == "jpeg" {
		turn, _ = scan(raw)
	}
	// The good scaler's working space grows with its source, so a big one
	// is brought near size by the cheap scaler first.
	if b := src.Bounds(); max(b.Dx(), b.Dy()) > 2*longSide {
		src = fit(src, longSide*3/2, draw.ApproxBiLinear)
	}
	clear := upright(fit(src, longSide, draw.CatmullRom), turn)
	var img bytes.Buffer
	if err := jpeg.Encode(&img, clear, &jpeg.Options{Quality: 86}); err != nil {
		return photo{}, err
	}
	// A very long picture is cut to its middle, so its cells stay square
	// and its short side still has the few it should.
	r := clear.Bounds()
	if r.Dx() > 2*r.Dy() {
		r.Min.X += (r.Dx() - 2*r.Dy()) / 2
		r.Max.X = r.Min.X + 2*r.Dy()
	} else if r.Dy() > 2*r.Dx() {
		r.Min.Y += (r.Dy() - 2*r.Dx()) / 2
		r.Max.Y = r.Min.Y + 2*r.Dx()
	}
	w, h := cells, cells
	if r.Dx() > r.Dy() {
		w = cells * r.Dx() / r.Dy()
	} else {
		h = cells * r.Dy() / r.Dx()
	}
	small := image.NewRGBA(image.Rect(0, 0, w*8, h*8))
	draw.ApproxBiLinear.Scale(small, small.Bounds(), clear, r, draw.Src, nil)
	art := pixel.Rebuild(small, small.Bounds(), w, h, inks)
	big := image.NewRGBA(image.Rect(0, 0, w*24, h*24))
	draw.NearestNeighbor.Scale(big, big.Bounds(), art, art.Bounds(), draw.Src, nil)
	var pix bytes.Buffer
	if err := png.Encode(&pix, big); err != nil {
		return photo{}, err
	}
	return photo{image: img.Bytes(), pixels: pix.Bytes()}, nil
}

// fit is src on white with its long side at most side.
func fit(src image.Image, side int, by draw.Scaler) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if long := max(w, h); long > side {
		w, h = max(1, w*side/long), max(1, h*side/long)
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(out, out.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	by.Scale(out, out.Bounds(), src, b, draw.Over, nil)
	return out
}

// upright undoes an EXIF orientation, which is lost with the rest of the
// file's metadata and without which most phone photos lie on their side.
func upright(src *image.RGBA, o int) *image.RGBA {
	if o < 2 || o > 8 {
		return src
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	size := image.Rect(0, 0, w, h)
	if o >= 5 {
		size = image.Rect(0, 0, h, w)
	}
	out := image.NewRGBA(size)
	for y := range h {
		for x := range w {
			var tx, ty int
			switch o {
			case 2:
				tx, ty = w-1-x, y
			case 3:
				tx, ty = w-1-x, h-1-y
			case 4:
				tx, ty = x, h-1-y
			case 5:
				tx, ty = y, x
			case 6:
				tx, ty = h-1-y, x
			case 7:
				tx, ty = h-1-y, w-1-x
			case 8:
				tx, ty = y, w-1-x
			}
			out.SetRGBA(tx, ty, src.RGBAAt(x, y))
		}
	}
	return out
}

// weight is the most bytes a pixel takes while format is decoded.
func weight(raw []byte, format string, model color.Model) int {
	switch {
	case format == "jpeg":
		// A progressive one keeps every coefficient, four bytes for each of
		// up to four channels, beside the picture.
		if _, baseline := scan(raw); !baseline {
			return 20
		}
		if model == color.CMYKModel || model == color.RGBAModel {
			return 8 // decoded, then copied into its own colours
		}
	case model == color.RGBA64Model, model == color.NRGBA64Model, model == color.Gray16Model:
		return 8
	}
	return 4
}

// scan reads a JPEG's segments up to its picture: its EXIF orientation, 1
// when it has none, and whether it's plainly a baseline one. Anything the
// decoder might step over differently, like a marker with no length, isn't
// plain: it could hide a progressive picture from this.
func scan(raw []byte) (turn int, baseline bool) {
	turn = 1
	frames, progressive := 0, false
	for p := 2; p+4 <= len(raw) && raw[p] == 0xFF; {
		mark := raw[p+1]
		if mark == 0xDA {
			return turn, frames == 1 && !progressive
		}
		n := int(binary.BigEndian.Uint16(raw[p+2:]))
		if mark < 0xC0 || mark >= 0xD0 && mark <= 0xD9 || mark == 0xFF || n < 2 || p+2+n > len(raw) {
			break
		}
		seg := raw[p+4 : p+2+n]
		switch mark {
		case 0xC0, 0xC1:
			frames++
		case 0xC2:
			progressive = true
		case 0xE1:
			if bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
				turn = tiff(seg[6:])
			}
		}
		p += 2 + n
	}
	return turn, false
}

func tiff(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var order binary.ByteOrder = binary.BigEndian
	if t[0] == 'I' {
		order = binary.LittleEndian
	}
	at := uint64(order.Uint32(t[4:]))
	if at+2 > uint64(len(t)) {
		return 1
	}
	n := uint64(order.Uint16(t[at:]))
	for i := range n {
		e := at + 2 + i*12
		if e+12 > uint64(len(t)) {
			return 1
		}
		if order.Uint16(t[e:]) == 0x0112 {
			return int(order.Uint16(t[e+8:]))
		}
	}
	return 1
}
