// Package render implements the drawing backends used by the lumen
// compositor. It has three backends: DRM/KMS dumb framebuffers (hardware),
// a Linux framebuffer device (CPU) and a pure in-memory raster (headless).
// All three share the same blitting code in blit.go.
package render

import "lumen/core"

// New returns the best available renderer. With preferGPU set, the DRM/KMS
// backend is attempted first. If it is unavailable (no /dev/dri/card0, no
// DRM master, no connected connector, unsupported modeset) the compositor
// transparently falls back to /dev/fb0 and finally to an in-memory raster.
// The in-memory backend is guaranteed to succeed, so a non-nil error from
// New is not expected in normal operation.
func New(preferGPU bool) (core.Renderer, error) {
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
