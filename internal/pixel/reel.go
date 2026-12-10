package pixel

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"sync"

	"github.com/HugoSmits86/nativewebp"
)

// Frame is one frame of a Reel: what changed, its bounds where on the
// picture it goes, and how long it shows in milliseconds.
type Frame struct {
	Image image.Image
	Beat  int
}

// Crisp is the part r of the canvas scale times larger by whole pixels, its
// bounds where r falls on the whole canvas at that size.
func (c *Canvas) Crisp(r image.Rectangle, scale int) *image.Paletted {
	r = r.Intersect(c.Rect)
	big := image.NewPaletted(image.Rectangle{r.Min.Mul(scale), r.Max.Mul(scale)}, c.Palette)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		src := c.Pix[c.PixOffset(r.Min.X, y):][:r.Dx()]
		row := big.Pix[big.PixOffset(r.Min.X*scale, y*scale):][:r.Dx()*scale]
		for x, i := range src {
			for k := range scale {
				row[x*scale+k] = i
			}
		}
		for k := 1; k < scale; k++ {
			copy(big.Pix[big.PixOffset(r.Min.X*scale, y*scale+k):], row)
		}
	}
	return big
}

// Film is canvases of one size as a Reel's frames: the first whole, each
// after it only the box that changed, and one that changes nothing is a
// longer look at the one before. scale is even, as a frame's place is
// stored halved.
func Film(canvases []*Canvas, beats []int, scale int) []Frame {
	var out []Frame
	for i, c := range canvases {
		box := c.Rect
		if i > 0 {
			if box = changed(canvases[i-1], c); box.Empty() {
				out[len(out)-1].Beat += beats[i]
				continue
			}
		}
		out = append(out, Frame{c.Crisp(box, scale), beats[i]})
	}
	return out
}

// Reel is frames as an animated WebP played loops times, 0 for ever, and
// holding its last frame after. Unlike Animate it keeps nothing it encodes,
// so it's the one for a picture with somebody in it.
func Reel(frames []Frame, loops int) ([]byte, error) {
	if len(frames) < 2 {
		return nil, errors.New("pixel: discord breaks on a moving picture of one frame")
	}
	boxes, beats := make([]image.Rectangle, len(frames)), make([]int, len(frames))
	streams, errs := make([][]byte, len(frames)), make([]error, len(frames))
	var wg sync.WaitGroup
	for k, f := range frames {
		boxes[k], beats[k] = f.Image.Bounds(), f.Beat
		wg.Go(func() {
			var buf bytes.Buffer
			if errs[k] = nativewebp.Encode(&buf, f.Image, &nativewebp.Options{CompressionLevel: nativewebp.BestSpeed}); errs[k] == nil {
				streams[k], errs[k] = vp8l(buf.Bytes())
			}
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return mux(boxes, beats, streams, loops), nil
}

// mux is an animated WebP round VP8L streams, the first of which covers the
// picture: the container as nativewebp's EncodeAll writes it, byte for
// byte, but for streams that were encoded side by side or came from a cache.
func mux(boxes []image.Rectangle, beats []int, streams [][]byte, loops int) []byte {
	var body bytes.Buffer
	u24 := func(v int) { body.Write([]byte{byte(v), byte(v >> 8), byte(v >> 16)}) }
	u32 := func(v int) { _ = binary.Write(&body, binary.LittleEndian, uint32(v)) }
	body.WriteString("VP8X")
	u32(10)
	body.Write([]byte{1 << 1, 0, 0, 0}) // animated, opaque
	u24(boxes[0].Dx() - 1)
	u24(boxes[0].Dy() - 1)
	body.WriteString("ANIM")
	u32(6)
	u32(0) // background
	body.Write([]byte{byte(loops), byte(loops >> 8)})
	for k, box := range boxes {
		body.WriteString("ANMF")
		u32(16 + 8 + len(streams[k]))
		u24(box.Min.X / 2)
		u24(box.Min.Y / 2)
		u24(box.Dx() - 1)
		u24(box.Dy() - 1)
		u24(min(beats[k], 1<<24-1))
		body.WriteByte(0) // blend, and keep the frame under the next
		body.WriteString("VP8L")
		u32(len(streams[k]))
		body.Write(streams[k])
	}
	out := bytes.NewBuffer(make([]byte, 0, 12+body.Len()))
	out.WriteString("RIFF")
	_ = binary.Write(out, binary.LittleEndian, uint32(4+body.Len()))
	out.WriteString("WEBP")
	out.Write(body.Bytes())
	return out.Bytes()
}
