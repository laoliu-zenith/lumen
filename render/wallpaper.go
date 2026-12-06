package render

import (
	"math"
	"sync"

	"lumen/core"
)

// Wallpaper returns a cached, code-generated abstract wallpaper at the
// requested screen size. The artwork is painted at 2x resolution and
// downsampled with area averaging, so edges and rings stay smooth on
// high-DPI displays. No image assets or external tools are involved.
func Wallpaper(size core.Size, accent core.Color) *core.Buffer {
	if size.W <= 0 || size.H <= 0 {
		return core.NewBuffer(0, 0, core.FormatARGB8888)
	}
	wallpaperCache.mu.Lock()
	defer wallpaperCache.mu.Unlock()
	if wallpaperCache.buf != nil && wallpaperCache.buf.Width == size.W &&
		wallpaperCache.buf.Height == size.H && wallpaperCache.accent == accent {
		return wallpaperCache.buf
	}

	scale := 2
	if size.W*size.H > 4_000_000 {
		scale = 1
	}
	hi := core.NewBuffer(size.W*scale, size.H*scale, core.FormatARGB8888)
	paintWallpaper(hi, accent)
	out := core.NewBuffer(size.W, size.H, core.FormatARGB8888)
	downsample(out, hi, scale)

	wallpaperCache.buf = out
	wallpaperCache.size = size
	wallpaperCache.accent = accent
	return out
}

// DrawWallpaper presents the cached wallpaper through the renderer.
func DrawWallpaper(r core.Renderer, accent core.Color) {
	if r == nil {
		return
	}
	sz := r.Screen()
	r.DrawBuffer(core.Rect{X: 0, Y: 0, W: sz.W, H: sz.H}, Wallpaper(sz, accent), 255)
}

// paintWallpaper composes the abstract artwork: a deep gradient, soft glows,
// concentric ripple rings, a diagonal light sweep and a faint dot grid.
func paintWallpaper(b *core.Buffer, accent core.Color) {
	w, h := b.Width, b.Height
	top := core.RGB(12, 16, 26)
	bottom := core.RGB(28, 37, 55)
	span := max(1, h-1)
	for y := 0; y < h; y++ {
		b.Fill(core.NewRect(0, y, w, 1), core.Mix(top, bottom, uint8(y*255/span)))
	}

	maxR := max(32, min(w, h)/2)

	// Broad soft glows establish the color field.
	for ring := 10; ring >= 1; ring-- {
		fillGlow(b, w*3/4, h/3, maxR*ring/10, accent.WithAlpha(uint8(2+(10-ring)/3)))
	}
	for ring := 6; ring >= 1; ring-- {
		fillGlow(b, w/6, h*4/5, maxR*ring/12, core.RGB(178, 148, 255).WithAlpha(2))
	}

	// Abstract ripple geometry: thin rings centered outside the viewport.
	for i := 0; i < 8; i++ {
		rad := maxR * (i + 2) / 6
		strokeRing(b, w*2/3, h*2/5, rad, 2, accent.WithAlpha(uint8(7+i%3*3)))
	}
	for i := 0; i < 6; i++ {
		rad := maxR * (i + 2) / 5
		strokeRing(b, -w/8, h*9/8, rad, 2, core.RGB(206, 218, 255).WithAlpha(5))
	}

	// A soft diagonal light sweep.
	for y := 0; y < h; y++ {
		x0 := y*2/3 - w/6
		blendSpan(b, x0, x0+w/5, y, core.White.WithAlpha(3))
	}

	// Faint dot grid adds texture without competing with the desktop.
	step := max(32, w/48)
	for gy := step; gy < h; gy += step {
		for gx := step; gx < w; gx += step {
			blendPixel(b, gx, gy, core.White.WithAlpha(12))
		}
	}
}

func fillGlow(b *core.Buffer, cx, cy, rad int, c core.Color) {
	if rad <= 0 {
		return
	}
	for dy := -rad; dy <= rad; dy++ {
		v := rad*rad - dy*dy
		if v < 0 {
			continue
		}
		dx := int(math.Sqrt(float64(v)))
		y := cy + dy
		if y < 0 || y >= b.Height {
			continue
		}
		for x := cx - dx; x <= cx+dx; x++ {
			if x < 0 || x >= b.Width {
				continue
			}
			blendPixel(b, x, y, c)
		}
	}
}

func strokeRing(b *core.Buffer, cx, cy, rad, width int, c core.Color) {
	if rad <= 0 {
		return
	}
	for dy := -rad; dy <= rad; dy++ {
		v := rad*rad - dy*dy
		if v < 0 {
			continue
		}
		dx := int(math.Sqrt(float64(v)))
		for _, px := range []int{cx - dx, cx + dx} {
			for k := 0; k < width; k++ {
				blendPixel(b, px+k, cy+dy, c)
			}
		}
	}
}

func blendSpan(b *core.Buffer, x0, x1, y int, c core.Color) {
	if y < 0 || y >= b.Height {
		return
	}
	for x := max(0, x0); x <= min(b.Width-1, x1); x++ {
		blendPixel(b, x, y, c)
	}
}

func blendPixel(b *core.Buffer, x, y int, c core.Color) {
	if x < 0 || y < 0 || x >= b.Width || y >= b.Height {
		return
	}
	b.SetPixel(x, y, core.Blend(b.Pixel(x, y), c))
}

func downsample(dst, src *core.Buffer, scale int) {
	if scale <= 1 {
		copy(dst.Data, src.Data)
		return
	}
	for y := 0; y < dst.Height; y++ {
		for x := 0; x < dst.Width; x++ {
			var r, g, bl, a uint32
			for sy := 0; sy < scale; sy++ {
				for sx := 0; sx < scale; sx++ {
					c := src.Pixel(x*scale+sx, y*scale+sy)
					r += uint32(c.R)
					g += uint32(c.G)
					bl += uint32(c.B)
					a += uint32(c.A)
				}
			}
			n := uint32(scale * scale)
			dst.SetPixel(x, y, core.RGBA(uint8(r/n), uint8(g/n), uint8(bl/n), uint8(a/n)))
		}
	}
}

var wallpaperCache struct {
	mu     sync.Mutex
	size   core.Size
	accent core.Color
	buf    *core.Buffer
}
