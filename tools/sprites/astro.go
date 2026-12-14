package main

import (
	"image"
	"image/color"
	"math"
	"path/filepath"
)

// The astro board's banner: an astronaut adrift on a tether above a low
// poly planet. Original art in the spirit of the game it reports on (flat
// colour, no texture, faceted pastel worlds, a round suit with a big dark
// visor), drawn by these shapes and not traced from any of its assets.
// Computed like the rest: facets come from a fixed hash, light from the
// upper left, so every run renders the same picture.

const astroW, astroH, astroK = 160, 48, 4

var (
	astroSky   = []color.NRGBA{rgb(0x141625), rgb(0x1B1D33), rgb(0x232542), rgb(0x2C2C50)}
	astroStar  = []color.NRGBA{rgb(0x6F7499), rgb(0xD9DCF2)}
	astroWorld = []color.NRGBA{rgb(0x2F6B6A), rgb(0x3E8A7E), rgb(0x5BAA8C), rgb(0x86C79A), rgb(0xB8E0AE)}
	astroRim   = rgb(0x9FD8E0)
	astroMoon  = []color.NRGBA{rgb(0x9C5E58), rgb(0xC98470), rgb(0xE9AE8C), rgb(0xF6D2B0)}
	astroSuit  = []color.NRGBA{rgb(0xA9ADBE), rgb(0xDCDEE8), rgb(0xF4F4F8)}
	astroVisor = []color.NRGBA{rgb(0x16182A), rgb(0x2B3358)}
	astroGlint = rgb(0xB9E6F2)
	astroTrim  = rgb(0xF0A35E) // the suit's one warm stripe
	astroLine  = rgb(0x0E0F1A)
)

func astroBanner() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, astroW, astroH))
	// Sky in flat bands, darkest at the top.
	for y := range astroH {
		band := astroSky[min(len(astroSky)-1, y*len(astroSky)/astroH)]
		for x := range astroW {
			img.SetNRGBA(x, y, band)
		}
	}
	// Stars: sparse, two brightnesses, a few with a cross.
	for y := range astroH {
		for x := range astroW {
			switch h := hash(x+7, y+31) % 1000; {
			case h < 4:
				img.SetNRGBA(x, y, astroStar[1])
				if h == 0 && x > 0 && y > 0 && x < astroW-1 && y < astroH-1 {
					for _, d := range [][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
						img.SetNRGBA(x+d[0], y+d[1], astroStar[0])
					}
				}
			case h < 14:
				img.SetNRGBA(x, y, astroStar[0])
			}
		}
	}
	facets(img, 126, 76, 50, astroWorld, 6, true)
	facets(img, 92, 11, 6, astroMoon, 3, false)
	tether(img)
	astronaut(img, 36, 14)
	return img
}

// facets draws a sphere as flat-shaded cells: each pixel takes the light of
// its nearest jittered seed, so the shading steps across facets instead of
// sliding, which is what reads as low poly.
func facets(img *image.NRGBA, cx, cy, r float64, ramp []color.NRGBA, cell int, rim bool) {
	lx, ly, lz := -0.55, -0.6, 0.58 // light from the upper left, toward the viewer
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			dx, dy := float64(x)+0.5-cx, float64(y)+0.5-cy
			d := math.Hypot(dx, dy)
			if d > r {
				continue
			}
			if rim && d > r-1.2 {
				img.SetNRGBA(x, y, astroRim)
				continue
			}
			// The nearest seed of the jittered lattice around this pixel.
			gx, gy := x/cell, y/cell
			best, sx, sy := math.Inf(1), 0.0, 0.0
			for j := gy - 1; j <= gy+1; j++ {
				for i := gx - 1; i <= gx+1; i++ {
					h := hash(i+101, j+211)
					px := float64(i*cell) + float64(h%uint32(cell))
					py := float64(j*cell) + float64((h>>8)%uint32(cell))
					if e := (px-float64(x))*(px-float64(x)) + (py-float64(y))*(py-float64(y)); e < best {
						best, sx, sy = e, px, py
					}
				}
			}
			nx, ny := (sx-cx)/r, (sy-cy)/r
			nz := math.Sqrt(math.Max(0, 1-nx*nx-ny*ny))
			l := math.Max(0, nx*lx+ny*ly+nz*lz)
			img.SetNRGBA(x, y, ramp[clampi(int(l*float64(len(ramp))), 0, len(ramp)-1)])
		}
	}
}

// tether is a dotted line from the astronaut's pack down to the planet.
func tether(img *image.NRGBA) {
	x0, y0, x1, y1 := 42.0, 24.0, 84.0, 44.0
	for t := 0.0; t <= 1; t += 0.006 {
		// a slack curve: the straight line, sagging in the middle
		x := x0 + (x1-x0)*t
		y := y0 + (y1-y0)*t + 9*math.Sin(math.Pi*t)
		xi, yi := int(x), int(y)
		if (xi+yi)%3 != 0 && yi < astroH {
			img.SetNRGBA(xi, yi, astroSuit[0])
		}
	}
}

// astronaut draws the floating figure with its helmet centred at hx, hy:
// a round helmet, a visor as big as a face, a pack, a stubby suit with one
// warm stripe, one arm raised.
func astronaut(img *image.NRGBA, hx, hy float64) {
	fig := image.NewNRGBA(img.Bounds())
	suit := func(x, y int) color.NRGBA {
		// banded light from the upper left
		l := (hx - float64(x) + hy - float64(y) + 14) / 20
		return astroSuit[clampi(int(l*float64(len(astroSuit))), 0, len(astroSuit)-1)]
	}
	fill(fig, func(x, y float64) bool { return inEllipse(x, y, hx+6, hy+9, 3.2, 4.5) }, solid(astroSuit[0]))      // pack
	fill(fig, poly(hx-5, hy+4, hx+5, hy+4, hx+6, hy+14, hx-6, hy+14), suit)                                       // body
	fill(fig, poly(hx-6, hy+13, hx-1, hy+13, hx-2, hy+20, hx-6, hy+20), suit)                                     // left leg
	fill(fig, poly(hx+1, hy+13, hx+6, hy+13, hx+7, hy+19, hx+3, hy+20), suit)                                     // right leg, kicked out
	fill(fig, poly(hx-5, hy+5, hx-9, hy-1, hx-11, hy+1, hx-7, hy+8), suit)                                        // raised arm
	fill(fig, poly(hx+5, hy+5, hx+9, hy+10, hx+7, hy+12, hx+4, hy+8), suit)                                       // lowered arm
	fill(fig, func(x, y float64) bool { return inEllipse(x, y, hx-10.5, hy-1.5, 1.8, 1.8) }, solid(astroSuit[2])) // glove
	fill(fig, poly(hx-5.5, hy+9, hx+5.5, hy+9, hx+5.7, hy+10.5, hx-5.7, hy+10.5), solid(astroTrim))               // stripe
	fill(fig, func(x, y float64) bool { return inEllipse(x, y, hx, hy, 6.5, 6.2) }, suit)                         // helmet
	fill(fig, func(x, y float64) bool { return inEllipse(x, y, hx+0.5, hy+0.5, 4.6, 3.9) }, solid(astroVisor[0])) // visor
	fill(fig, func(x, y float64) bool { return inEllipse(x, y, hx+1.5, hy+1.5, 2.6, 2) }, solid(astroVisor[1]))
	fill(fig, func(x, y float64) bool { return inEllipse(x, y, hx-1.8, hy-1.4, 1.1, 0.8) }, solid(astroGlint)) // glint
	outline(fig, astroLine)
	over(img, fig)
}

// outline rings every opaque shape in a layer with ink, one pixel wide,
// outside it.
func outline(layer *image.NRGBA, ink color.NRGBA) {
	b := layer.Bounds()
	src := image.NewNRGBA(b)
	copy(src.Pix, layer.Pix)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if src.NRGBAAt(x, y).A != 0 {
				continue
			}
			for _, d := range [][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
				if p := (image.Point{x + d[0], y + d[1]}); p.In(b) && src.NRGBAAt(p.X, p.Y).A != 0 {
					layer.SetNRGBA(x, y, ink)
					break
				}
			}
		}
	}
}

func writeAstro() {
	mustWrite(filepath.Join("internal", "modules", "astro", "banner.png"), scale(astroBanner(), astroK))
}
