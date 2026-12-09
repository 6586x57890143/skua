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
	maxPixels = 25_000_000 // 100 MB decoded, one at a time
	longSide  = 1080
	// cells is a hidden photo's short side: enough for a pose and its
	// colours, too few for a face.
	cells = 22
	inks  = 12
)

var errPhoto = core.Tell("skua couldn't read that picture; send a jpeg, png or webp under 12 MB and 25 megapixels")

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
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return photo{}, errPhoto
	}
	turn := 1
	if format == "jpeg" {
		turn = orientation(raw)
	}
	clear := upright(fit(src, longSide), turn)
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
func fit(src image.Image, side int) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if long := max(w, h); long > side {
		w, h = max(1, w*side/long), max(1, h*side/long)
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(out, out.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(out, out.Bounds(), src, b, draw.Over, nil)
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

// orientation is a JPEG's EXIF orientation, 1 when it has none or it can't
// be read.
func orientation(raw []byte) int {
	for p := 2; p+4 <= len(raw) && raw[p] == 0xFF && raw[p+1] != 0xDA; {
		n := int(binary.BigEndian.Uint16(raw[p+2:]))
		if n < 2 || p+2+n > len(raw) {
			return 1
		}
		seg := raw[p+4 : p+2+n]
		if raw[p+1] == 0xE1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return tiff(seg[6:])
		}
		p += 2 + n
	}
	return 1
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
