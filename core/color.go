package core

// Color is a straightforward 8-bit RGBA color. Alpha is premultiplied at
// blend time, not stored, which keeps the shell's drawing code simple.
type Color struct {
	R, G, B, A uint8
}

// RGB returns an opaque color.
func RGB(r, g, b uint8) Color { return Color{R: r, G: g, B: b, A: 255} }

// RGBA returns a color with an explicit alpha channel.
func RGBA(r, g, b, a uint8) Color { return Color{R: r, G: g, B: b, A: a} }

// Common colors used throughout the shell.
var (
	Transparent = Color{}
	Black       = RGB(0, 0, 0)
	White       = RGB(255, 255, 255)
	Grey        = RGB(128, 128, 128)
	Accent      = RGB(88, 166, 255)
	Success     = RGB(86, 204, 142)
	Warning     = RGB(245, 183, 77)
	Danger      = RGB(236, 95, 103)
	PanelBG     = RGBA(24, 26, 32, 230)
	SurfaceBG   = RGB(30, 33, 41)
	Text        = RGB(232, 234, 237)
	TextMuted   = RGB(154, 160, 170)
)

// WithAlpha returns c with its alpha replaced by a.
func (c Color) WithAlpha(a uint8) Color { c.A = a; return c }

// Opaque reports whether c fully hides what is behind it.
func (c Color) Opaque() bool { return c.A == 255 }

// Blend composites src over dst using the standard source-over rule.
func Blend(dst, src Color) Color {
	if src.A == 255 {
		return src
	}
	if src.A == 0 {
		return dst
	}
	sa := uint32(src.A)
	da := uint32(255-src.A) * uint32(dst.A) / 255
	outA := sa + da
	if outA == 0 {
		return Transparent
	}
	mix := func(d, s uint8) uint8 {
		v := (uint32(s)*sa + uint32(d)*da) / outA
		return uint8(v)
	}
	return Color{R: mix(dst.R, src.R), G: mix(dst.G, src.G), B: mix(dst.B, src.B), A: uint8(outA)}
}

// Mix linearly interpolates between a and b by t in [0,255].
func Mix(a, b Color, t uint8) Color {
	it := uint16(255 - t)
	return Color{
		R: uint8((uint16(a.R)*it + uint16(b.R)*uint16(t)) / 255),
		G: uint8((uint16(a.G)*it + uint16(b.G)*uint16(t)) / 255),
		B: uint8((uint16(a.B)*it + uint16(b.B)*uint16(t)) / 255),
		A: uint8((uint16(a.A)*it + uint16(b.A)*uint16(t)) / 255),
	}
}
