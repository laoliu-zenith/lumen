package render

import "lumen/core"

// memoryRenderer keeps its framebuffer entirely in the heap. It is the last
// fallback in New and the backend used by headless compositors and tests.
// Drawing is synchronous: Begin, End and Close are no-ops.
type memoryRenderer struct {
	baseRenderer
}

// defaultMemorySize is a conventional virtual output size. It is deliberately
// modest so a headless compositor does not allocate an unbounded surface.
const defaultMemorySize = 1280

func newMemory() *memoryRenderer {
	return newMemorySize(defaultMemorySize, defaultMemorySize*9/16)
}

// newMemorySize creates an in-memory renderer with an explicit output size.
// It is used by tests that need a small, predictable raster.
func newMemorySize(w, h int) *memoryRenderer {
	return &memoryRenderer{baseRenderer{fb: newFramebuffer(w, h)}}
}

func (m *memoryRenderer) Name() string            { return "memory" }
func (m *memoryRenderer) GPU() bool               { return false }
func (m *memoryRenderer) Begin([]core.Rect) error { return nil }
func (m *memoryRenderer) End() error              { return nil }
func (m *memoryRenderer) Close() error            { return nil }

var _ core.Renderer = (*memoryRenderer)(nil)
