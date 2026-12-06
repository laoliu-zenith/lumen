package core

// PixelFormat describes how a Buffer stores its pixels.
type PixelFormat uint32

const (
	// FormatARGB8888 packs a pixel as 0xAARRGGBB in native-endian words.
	FormatARGB8888 PixelFormat = iota
	// FormatXRGB8888 is ARGB8888 with the high byte ignored.
	FormatXRGB8888
)

// BytesPerPixel returns the number of bytes one pixel occupies.
func (f PixelFormat) BytesPerPixel() int {
	switch f {
	case FormatARGB8888, FormatXRGB8888:
		return 4
	default:
		return 4
	}
}

// Buffer is a CPU-side RGBA image. It is the common currency between the
// Wayland shm pool, the shell's ui widgets and the renderer backends.
type Buffer struct {
	Width, Height int
	Stride        int // bytes per row
	Format        PixelFormat
	Data          []byte
}

// NewBuffer allocates a zeroed buffer of the requested size.
func NewBuffer(w, h int, format PixelFormat) *Buffer {
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	return &Buffer{
		Width:  w,
		Height: h,
		Stride: w * format.BytesPerPixel(),
		Format: format,
		Data:   make([]byte, w*h*format.BytesPerPixel()),
	}
}

// Rect returns the buffer bounds.
func (b *Buffer) Rect() Rect { return Rect{0, 0, b.Width, b.Height} }

// SetPixel writes c at (x,y), ignoring out-of-bounds coordinates.
func (b *Buffer) SetPixel(x, y int, c Color) {
	if x < 0 || y < 0 || x >= b.Width || y >= b.Height {
		return
	}
	if b.Format == FormatXRGB8888 {
		c.A = 255
	}
	b.Data[y*b.Stride+x*4+0] = c.B
	b.Data[y*b.Stride+x*4+1] = c.G
	b.Data[y*b.Stride+x*4+2] = c.R
	b.Data[y*b.Stride+x*4+3] = c.A
}

// Pixel reads the color at (x,y). Out-of-bounds reads return transparent.
func (b *Buffer) Pixel(x, y int) Color {
	if x < 0 || y < 0 || x >= b.Width || y >= b.Height {
		return Transparent
	}
	i := y*b.Stride + x*4
	return Color{R: b.Data[i+2], G: b.Data[i+1], B: b.Data[i+0], A: b.Data[i+3]}
}

// Clear fills the whole buffer with c.
func (b *Buffer) Clear(c Color) { b.Fill(b.Rect(), c) }

// Fill paints the intersection of r and the buffer with c.
func (b *Buffer) Fill(r Rect, c Color) {
	r = r.Intersect(b.Rect())
	if r.IsEmpty() {
		return
	}
	if b.Format == FormatXRGB8888 {
		c.A = 255
	}
	for y := r.Y; y < r.Bottom(); y++ {
		row := y*b.Stride
		for x := r.X; x < r.Right(); x++ {
			i := row + x*4
			b.Data[i+0] = c.B
			b.Data[i+1] = c.G
			b.Data[i+2] = c.R
			b.Data[i+3] = c.A
		}
	}
}

// Stroke draws a hollow rectangle of the given thickness.
func (b *Buffer) Stroke(r Rect, c Color, width int) {
	if width <= 0 {
		return
	}
	b.Fill(Rect{r.X, r.Y, r.W, width}, c)
	b.Fill(Rect{r.X, r.Bottom() - width, r.W, width}, c)
	b.Fill(Rect{r.X, r.Y, width, r.H}, c)
	b.Fill(Rect{r.Right() - width, r.Y, width, r.H}, c)
}

// Blend composites src on top of b at (dx,dy), honoring src's alpha channel.
func (b *Buffer) Blend(dst Point, src *Buffer) {
	if src == nil {
		return
	}
	for y := 0; y < src.Height; y++ {
		for x := 0; x < src.Width; x++ {
			p := src.Pixel(x, y)
			if p.A == 0 {
				continue
			}
			i := (dst.Y+y)*b.Stride + (dst.X+x)*4
			if i < 0 || i+3 >= len(b.Data) || dst.X+x >= b.Width || dst.Y+y >= b.Height || dst.X+x < 0 || dst.Y+y < 0 {
				continue
			}
			dstColor := Color{R: b.Data[i+2], G: b.Data[i+1], B: b.Data[i+0], A: b.Data[i+3]}
			out := Blend(dstColor, p)
			b.Data[i+0] = out.B
			b.Data[i+1] = out.G
			b.Data[i+2] = out.R
			b.Data[i+3] = out.A
		}
	}
}

// Copy replaces pixels with src's, ignoring alpha (useful for opaque windows).
func (b *Buffer) Copy(dst Point, src *Buffer) {
	if src == nil {
		return
	}
	for y := 0; y < src.Height; y++ {
		for x := 0; x < src.Width; x++ {
			p := src.Pixel(x, y)
			if dst.X+x >= 0 && dst.Y+y >= 0 && dst.X+x < b.Width && dst.Y+y < b.Height {
				b.SetPixel(dst.X+x, dst.Y+y, p)
			}
		}
	}
}
