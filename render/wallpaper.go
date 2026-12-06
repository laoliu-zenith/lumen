package render

import (
	"math"
	"sync"

	"lumen/core"
)

// Wallpaper returns a cached, screen-sized background: a deep vertical
// gradient with a soft accent glow in the upper right and a faint cool glow
// in the lower left. It needs no image assets and works on every backend.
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

	b := core.NewBuffer(size.W, size.H, core.FormatARGB8888)
	top := core.RGB(13, 17, 27)
	bottom := core.RGB(27, 35, 52)
	span := max(1, size.H-1)
	for y := 0; y < size.H; y++ {
		b.Fill(core.NewRect(0, y, size.W, 1), core.Mix(top, bottom, uint8(y*255/span)))
	}

	maxR := max(24, min(size.W, size.H)/2)
	cx, cy := size.W*3/4, size.H/3
	for ring := 10; ring >= 1; ring-- {
		rad := maxR * ring / 10
		fillGlow(b, cx, cy, rad, accent.WithAlpha(uint8(2+(10-ring)/3)))
	}
	cx2, cy2 := size.W/5, size.H*4/5
	for ring := 6; ring >= 1; ring-- {
		rad := maxR * ring / 12
		fillGlow(b, cx2, cy2, rad, core.RGB(255, 255, 255).WithAlpha(1))
	}

	wallpaperCache.buf = b
	wallpaperCache.size = size
	wallpaperCache.accent = accent
	return b
}

// DrawWallpaper presents the cached wallpaper through the renderer.
func DrawWallpaper(r core.Renderer, accent core.Color) {
	if r == nil {
		return
	}
	sz := r.Screen()
	r.DrawBuffer(core.Rect{X: 0, Y: 0, W: sz.W, H: sz.H}, Wallpaper(sz, accent), 255)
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
			b.SetPixel(x, y, core.Blend(b.Pixel(x, y), c))
		}
	}
}

var wallpaperCache struct {
	mu     sync.Mutex
	size   core.Size
	accent core.Color
	buf    *core.Buffer
}
