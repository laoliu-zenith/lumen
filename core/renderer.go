package core

// Renderer is the abstraction both rendering backends implement. The GPU
// backend writes into a DRM dumb framebuffer; the CPU backend writes into a
// linear framebuffer (or an in-memory image for headless testing).
type Renderer interface {
	// Name identifies the backend, e.g. "drm" or "fbdev".
	Name() string
	// GPU reports whether this backend is hardware-assisted (kernel modesetting).
	GPU() bool
	// Screen returns the framebuffer dimensions.
	Screen() Size

	// Begin starts a frame. damage is the list of regions that changed;
	// an empty list means the whole frame may be redrawn.
	Begin(damage []Rect) error
	// Clear fills the frame with c.
	Clear(c Color)
	// FillRect paints a solid rectangle.
	FillRect(r Rect, c Color)
	// StrokeRect draws a hollow rectangle.
	StrokeRect(r Rect, c Color, width int)
	// DrawBuffer composites src onto the frame at dst with an alpha multiplier.
	DrawBuffer(dst Rect, src *Buffer, alpha uint8)
	// DrawBufferRounded is DrawBuffer with circular corners clipped out of
	// dst. Compositors use it for client windows so they match the shell.
	DrawBufferRounded(dst Rect, src *Buffer, radius int, alpha uint8)
	// End presents the frame.
	End() error
	// Close releases framebuffer resources.
	Close() error
}
