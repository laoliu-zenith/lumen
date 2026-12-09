// Package render implements the drawing backends used by the lumen
// compositor. It has four backends: an X11 window (for X forwarding and
// nested sessions), DRM/KMS dumb framebuffers (hardware), a Linux framebuffer
// device (CPU) and a pure in-memory raster (headless). All share the same
// blitting code in blit.go.
package render

import (
	"fmt"
	"os"

	"lumen/core"
)

// New returns the best available renderer. When DISPLAY is set the X11
// window backend is preferred: in an X-forwarded session /dev/fb0 is usually
// unreadable and the X server holds DRM master, so neither lower backend can
// present anything. Without DISPLAY, preferGPU selects DRM/KMS first; if it
// is unavailable the compositor falls back to /dev/fb0 and finally to an
// in-memory raster. The in-memory backend always succeeds, so a non-nil
// error from New is not expected in normal operation.
func New(preferGPU bool) (core.Renderer, error) {
	if os.Getenv("DISPLAY") != "" {
		if r, err := newX11(); err == nil {
			return r, nil
		} else {
			fmt.Fprintf(os.Stderr, "gone-desktop: x11 backend unavailable: %v\n", err)
		}
	}
	if preferGPU {
		if r, err := newDRM(); err == nil {
			return r, nil
		}
	}
	if r, err := newFBDev(); err == nil {
		return r, nil
	}
	return newMemory(), nil
}
