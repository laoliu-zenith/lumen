package render

import "lumen/core"

// framebuffer is a packed ARGB8888 raster. Its byte order is the little
// endian memory layout of a 0xAARRGGBB word: B, G, R, A. This is the same
// layout used by core.Buffer, so client buffers can be copied row-wise.
//
// Backends keep their display memory in a framebuffer and use these helpers
// for all drawing; only the presentation step differs between DRM, fbdev
// and the headless renderer.
type framebuffer struct {
	width  int
	height int
	stride int // bytes per scanline, may exceed width*4 for scanout hardware
	data   []byte
}

// newFramebuffer allocates a tightly packed, zero-filled raster.
func newFramebuffer(w, h int) *framebuffer {
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	return &framebuffer{
		width:  w,
		height: h,
		stride: w * 4,
		data:   make([]byte, w*h*4),
	}
}

func (f *framebuffer) rect() core.Rect { return core.Rect{X: 0, Y: 0, W: f.width, H: f.height} }

// fillRect composites c over the intersection of r and the framebuffer.
// Opaque fills take a row-memcpy path that is several times faster than the
// per-pixel blend used for translucent colors.
func (f *framebuffer) fillRect(r core.Rect, c core.Color) {
	r = r.Intersect(f.rect())
	if r.IsEmpty() {
		return
	}
	if c.A == 255 {
		// Pure memcpy-style work: goroutine overhead outweighs any gain.
		for y := r.Y; y < r.Bottom(); y++ {
			off := y*f.stride + r.X*4
			row := f.data[off : off+r.W*4]
			row[0], row[1], row[2], row[3] = c.B, c.G, c.R, 255
			for n := 4; n < len(row); n *= 2 {
				copy(row[n:], row[:n])
			}
		}
		return
	}
	parallelRows(r.H, 128, func(y int) {
		rowY := r.Y + y
		off := rowY*f.stride + r.X*4
		row := f.data[off : off+r.W*4]
		for i := 0; i < len(row); i += 4 {
			dst := colorAt(row[i:])
			out := core.Blend(dst, c)
			row[i], row[i+1], row[i+2], row[i+3] = out.B, out.G, out.R, out.A
		}
	})
}

// strokeRect draws the four edges of r with the requested thickness.
func (f *framebuffer) strokeRect(r core.Rect, c core.Color, width int) {
	if width <= 0 || r.IsEmpty() {
		return
	}
	if width > r.W {
		width = r.W
	}
	if width > r.H {
		width = r.H
	}
	f.fillRect(core.Rect{X: r.X, Y: r.Y, W: r.W, H: width}, c)
	f.fillRect(core.Rect{X: r.X, Y: r.Bottom() - width, W: r.W, H: width}, c)
	f.fillRect(core.Rect{X: r.X, Y: r.Y, W: width, H: r.H}, c)
	f.fillRect(core.Rect{X: r.Right() - width, Y: r.Y, W: width, H: r.H}, c)
}

// drawBuffer composites src onto the framebuffer at dst. alpha is an extra
// multiplier applied on top of the source's own alpha channel (255 = normal).
// Destination coordinates are clipped to the raster and to the source size.
func (f *framebuffer) drawBuffer(dst core.Rect, src *core.Buffer, alpha uint8) {
	if src == nil || alpha == 0 || dst.IsEmpty() {
		return
	}
	x0 := max(dst.X, 0)
	y0 := max(dst.Y, 0)
	x1 := min(dst.Right(), f.width)
	y1 := min(dst.Bottom(), f.height)
	if x1 > dst.X+src.Width {
		x1 = dst.X + src.Width
	}
	if y1 > dst.Y+src.Height {
		y1 = dst.Y + src.Height
	}
	if x0 >= x1 || y0 >= y1 {
		return
	}
	sx0, sy0 := x0-dst.X, y0-dst.Y

	// Fully opaque XRGB8888 sources with no global alpha are a pure copy.
	if alpha == 255 && src.Format == core.FormatXRGB8888 {
		n := (x1 - x0) * 4
		parallelRows(y1-y0, 128, func(y int) {
			rowY := y0 + y
			soff := (sy0+y)*src.Stride + sx0*4
			doff := rowY*f.stride + x0*4
			if soff+n > len(src.Data) || doff+n > len(f.data) {
				return
			}
			copy(f.data[doff:doff+n], src.Data[soff:soff+n])
			for x := doff + 3; x < doff+n; x += 4 {
				f.data[x] = 255
			}
		})
		return
	}

	parallelRows(y1-y0, 128, func(y int) {
		rowY := y0 + y
		sy := sy0 + y
		doff := rowY*f.stride + x0*4
		soff := sy*src.Stride + sx0*4
		for x := x0; x < x1; x++ {
			if soff+4 > len(src.Data) || doff+4 > len(f.data) {
				break
			}
			s := colorAt(src.Data[soff:])
			s.A = uint8(uint32(s.A) * uint32(alpha) / 255)
			if s.A != 0 {
				out := core.Blend(colorAt(f.data[doff:]), s)
				f.data[doff], f.data[doff+1], f.data[doff+2], f.data[doff+3] =
					out.B, out.G, out.R, out.A
			}
			soff += 4
			doff += 4
		}
	})
}

// drawBufferRounded composites src like drawBuffer but skips pixels outside
// a circular-corner clip. It is used for client windows so they match the
// rounded shell surfaces.
func (f *framebuffer) drawBufferRounded(dst core.Rect, src *core.Buffer, radius int, alpha uint8) {
	if radius <= 0 {
		f.drawBuffer(dst, src, alpha)
		return
	}
	if src == nil || alpha == 0 || dst.IsEmpty() {
		return
	}
	radius = min(radius, min(dst.W, dst.H)/2)

	x0 := max(dst.X, 0)
	y0 := max(dst.Y, 0)
	x1 := min(dst.Right(), f.width)
	y1 := min(dst.Bottom(), f.height)
	if x1 > dst.X+src.Width {
		x1 = dst.X + src.Width
	}
	if y1 > dst.Y+src.Height {
		y1 = dst.Y + src.Height
	}
	if x0 >= x1 || y0 >= y1 {
		return
	}
	sx0, sy0 := x0-dst.X, y0-dst.Y

	parallelRows(y1-y0, 128, func(y int) {
		rowY := y0 + y
		sy := sy0 + y
		doff := rowY*f.stride + x0*4
		soff := sy*src.Stride + sx0*4
		for x := x0; x < x1; x++ {
			if soff+4 > len(src.Data) || doff+4 > len(f.data) {
				break
			}
			if !insideRounded(x-dst.X, rowY-dst.Y, dst.W, dst.H, radius) {
				soff += 4
				doff += 4
				continue
			}
			s := colorAt(src.Data[soff:])
			s.A = uint8(uint32(s.A) * uint32(alpha) / 255)
			if s.A != 0 {
				out := core.Blend(colorAt(f.data[doff:]), s)
				f.data[doff], f.data[doff+1], f.data[doff+2], f.data[doff+3] =
					out.B, out.G, out.R, out.A
			}
			soff += 4
			doff += 4
		}
	})
}

// insideRounded reports whether pixel (x,y) of a w-by-h rectangle survives a
// circular corner cut of radius r.
func insideRounded(x, y, w, h, r int) bool {
	if x < 0 || y < 0 || x >= w || y >= h || r <= 0 {
		return false
	}
	if x >= r && x < w-r || y >= r && y < h-r {
		return true
	}
	var dx, dy int
	switch {
	case x < r && y < r:
		dx, dy = r-1-x, r-1-y
	case x >= w-r && y < r:
		dx, dy = x-(w-r), r-1-y
	case x < r && y >= h-r:
		dx, dy = r-1-x, y-(h-r)
	default:
		dx, dy = x-(w-r), y-(h-r)
	}
	return dx*dx+dy*dy <= r*r
}

// colorAt decodes an ARGB8888 pixel from the start of p.
func colorAt(p []byte) core.Color {
	return core.Color{R: p[2], G: p[1], B: p[0], A: p[3]}
}

// baseRenderer implements the drawing half of core.Renderer. Backends embed
// it and only supply Begin, End, Close, Name and GPU.
type baseRenderer struct {
	fb *framebuffer
}

func (b *baseRenderer) Screen() core.Size {
	return core.Size{W: b.fb.width, H: b.fb.height}
}

func (b *baseRenderer) Clear(c core.Color) { b.fb.fillRect(b.fb.rect(), c) }

func (b *baseRenderer) FillRect(r core.Rect, c core.Color) { b.fb.fillRect(r, c) }

func (b *baseRenderer) StrokeRect(r core.Rect, c core.Color, width int) {
	b.fb.strokeRect(r, c, width)
}

func (b *baseRenderer) DrawBuffer(dst core.Rect, src *core.Buffer, alpha uint8) {
	b.fb.drawBuffer(dst, src, alpha)
}

func (b *baseRenderer) DrawBufferRounded(dst core.Rect, src *core.Buffer, radius int, alpha uint8) {
	b.fb.drawBufferRounded(dst, src, radius, alpha)
}

// Compile-time check that baseRenderer really covers the drawing API.
var _ interface {
	Screen() core.Size
	Clear(core.Color)
	FillRect(core.Rect, core.Color)
	StrokeRect(core.Rect, core.Color, int)
	DrawBuffer(core.Rect, *core.Buffer, uint8)
	DrawBufferRounded(core.Rect, *core.Buffer, int, uint8)
} = (*baseRenderer)(nil)
