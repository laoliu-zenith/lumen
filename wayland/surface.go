package wayland

// This file implements the compositor-side objects that ultimately back
// core.Surface: shm pools, buffers, regions and surfaces. A wl_shm_pool maps
// the client-supplied fd once; each wl_buffer is a window into that mapping;
// a wl_surface collects pending state and publishes it atomically on commit.

import (
	"errors"
	"fmt"
	"sync"
	"syscall"

	"lumen/core"
)

// shmPool is a mmap of a client-shared-memory fd.
type shmPool struct {
	obj  *wlObject
	data []byte
	fd   int // kept open for the lifetime of the mapping
}

// newSHMPool maps fd read-only. The mapping is shared, so client writes to its
// own mapping are visible to us immediately.
func newSHMPool(obj *wlObject, fd int, size int) (*shmPool, error) {
	if size <= 0 {
		return nil, errors.New("wl_shm_pool: invalid size")
	}
	data, err := syscall.Mmap(fd, 0, size, syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		return nil, fmt.Errorf("wl_shm_pool: mmap: %w", err)
	}
	return &shmPool{obj: obj, data: data, fd: fd}, nil
}

// close unmaps the pool and releases the descriptor.
func (p *shmPool) close() {
	if p == nil {
		return
	}
	if p.data != nil {
		_ = syscall.Munmap(p.data)
		p.data = nil
	}
	if p.fd >= 0 {
		_ = syscall.Close(p.fd)
		p.fd = -1
	}
}

// wlBuffer describes a rectangular region of a shm pool.
type wlBuffer struct {
	obj     *wlObject
	pool    *shmPool
	buf     *core.Buffer
	released bool
}

// newWLBuffer validates the buffer geometry against the pool and returns a
// view whose Data slice is exactly stride*height bytes long.
func newWLBuffer(obj *wlObject, pool *shmPool, offset, width, height, stride int, format uint32) (*wlBuffer, error) {
	if pool == nil || pool.data == nil {
		return nil, errors.New("wl_shm_pool: pool is gone")
	}
	if width <= 0 || height <= 0 || stride <= 0 {
		return nil, errors.New("wl_shm_pool: invalid buffer geometry")
	}
	if format != shmFormatARGB8888 && format != shmFormatXRGB8888 {
		return nil, fmt.Errorf("wl_shm_pool: unsupported format %d", format)
	}
	bpp := core.PixelFormat(format).BytesPerPixel()
	if stride < width*bpp {
		return nil, errors.New("wl_shm_pool: stride smaller than row width")
	}
	need := offset + stride*height
	if offset < 0 || need > len(pool.data) {
		return nil, errors.New("wl_shm_pool: buffer exceeds pool")
	}
	buf := &core.Buffer{
		Width:  width,
		Height: height,
		Stride: stride,
		Format: core.PixelFormat(format),
		Data:   pool.data[offset : offset+stride*height],
	}
	return &wlBuffer{obj: obj, pool: pool, buf: buf}, nil
}

// region is a set of rectangles used for input/opaque regions.
type region struct {
	obj   *wlObject
	rects []core.Rect
}

// add appends a rectangle.
func (r *region) add(x, y, w, h int) {
	if r == nil {
		return
	}
	if rc := core.NewRect(x, y, w, h); !rc.IsEmpty() {
		r.rects = append(r.rects, rc)
	}
}

// subtract removes a rectangle by clipping each stored rect into up to four
// pieces. This is a simple, correct implementation of wl_region.subtract.
func (r *region) subtract(x, y, w, h int) {
	if r == nil {
		return
	}
	cut := core.NewRect(x, y, w, h)
	if cut.IsEmpty() {
		return
	}
	var out []core.Rect
	for _, a := range r.rects {
		inter := a.Intersect(cut)
		if inter.IsEmpty() {
			out = append(out, a)
			continue
		}
		// Left and right strips keep the full height.
		if a.X < inter.X {
			out = append(out, core.NewRect(a.X, a.Y, inter.X-a.X, a.H))
		}
		if inter.Right() < a.Right() {
			out = append(out, core.NewRect(inter.Right(), a.Y, a.Right()-inter.Right(), a.H))
		}
		// Middle strip above and below the cut.
		if a.Y < inter.Y {
			out = append(out, core.NewRect(inter.X, a.Y, inter.W, inter.Y-a.Y))
		}
		if inter.Bottom() < a.Bottom() {
			out = append(out, core.NewRect(inter.X, inter.Bottom(), inter.W, a.Bottom()-inter.Bottom()))
		}
	}
	r.rects = out
}

// pendingState is the state collected between commits.
type pendingState struct {
	buffer    *wlBuffer
	dx, dy    int
	damage    []core.Rect
	input     []core.Rect
	hasInput  bool
	callbacks []uint32
	transform int32
	scale     int32
}

// surface implements core.Surface. All access is serialised by mu so the
// render loop can read a stable snapshot while the shell queries metadata.
type surface struct {
	mu sync.Mutex

	id     uint64
	obj    *wlObject
	client *client

	role  string
	title string
	appID string

	pending pendingState
	current pendingState

	// xdgObject links the surface to its shell role objects.
	xdgSurface  *wlObject
	xdgToplevel *wlObject
	mapped      bool
}

// newSurface builds a surface and registers it with the server-wide id
// counter. The numeric id is only used by the shell; the wire object id lives
// in obj.id.
func newSurface(c *client, obj *wlObject, id uint64) *surface {
	return &surface{id: id, obj: obj, client: c}
}

// attach records the next buffer and its surface-relative offset. The buffer
// is double-buffered: it becomes visible only at commit time.
func (s *surface) attach(b *wlBuffer, dx, dy int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending.buffer = b
	s.pending.dx, s.pending.dy = dx, dy
}

// addDamage records a dirty surface-local rectangle.
func (s *surface) addDamage(x, y, w, h int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := core.NewRect(x, y, w, h); !r.IsEmpty() {
		s.pending.damage = append(s.pending.damage, r)
	}
}

// setInputRegion installs a copy of a region's rectangles. An empty region
// means the surface accepts no input; nil means accept everywhere.
func (s *surface) setInputRegion(r *region) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r == nil {
		s.pending.input = nil
		s.pending.hasInput = false
		return
	}
	s.pending.input = append([]core.Rect(nil), r.rects...)
	s.pending.hasInput = true
}

// addCallback records a frame callback id for the next commit.
func (s *surface) addCallback(id uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending.callbacks = append(s.pending.callbacks, id)
}

// setTransform stores buffer transform/scale for future use.
func (s *surface) setTransform(transform, scale int32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending.transform, s.pending.scale = transform, scale
}

// commit publishes pending state. It returns the buffer that was replaced
// (which may be released once the next frame has been presented) and the
// callback ids that should fire after that frame.
func (s *surface) commit() (old *wlBuffer, callbacks []uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old = s.current.buffer
	s.current = s.pending
	s.pending = pendingState{
		transform: s.current.transform,
		scale:     s.current.scale,
	}
	return old, s.current.callbacks
}

// takeCallbacks returns and clears the committed frame callbacks. Called by
// the render loop after a frame has been presented.
func (s *surface) takeCallbacks() []uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	cb := s.current.callbacks
	s.current.callbacks = nil
	return cb
}

// clearDamage marks the committed damage as consumed.
func (s *surface) clearDamage() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.current.damage = nil
}

// setRole assigns the surface role (toplevel, popup, ...). Wayland forbids
// role changes after the first assignment, which we enforce here.
func (s *surface) setRole(role string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role == "" {
		s.role = role
	}
}

// getRole returns the role without taking the lock (callers already hold it).
func (s *surface) getRole() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.role
}

// setTitle updates the title advertised through core.Surface.
func (s *surface) setTitle(t string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.title = t
}

// setAppID updates the application id advertised through core.Surface.
func (s *surface) setAppID(a string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.appID = a
}

// offset returns the currently committed attach offset.
func (s *surface) offset() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current.dx, s.current.dy
}

// currentBuffer returns the committed wlBuffer wrapper.
func (s *surface) currentBuffer() *wlBuffer {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current.buffer
}

// ---------------------------------------------------------------------------
// core.Surface implementation
// ---------------------------------------------------------------------------

// ID returns the unique shell-facing identifier.
func (s *surface) ID() uint64 { return s.id }

// Title returns the window title set via xdg_toplevel.set_title.
func (s *surface) Title() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.title
}

// AppID returns the application id set via xdg_toplevel.set_app_id.
func (s *surface) AppID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appID
}

// Size returns the committed buffer size, or a zero size if none is attached.
func (s *surface) Size() core.Size {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current.buffer == nil || s.current.buffer.buf == nil {
		return core.Size{}
	}
	return core.Size{W: s.current.buffer.buf.Width, H: s.current.buffer.buf.Height}
}

// Buffer returns the committed CPU-side buffer, or nil before the first commit.
func (s *surface) Buffer() *core.Buffer {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current.buffer == nil {
		return nil
	}
	return s.current.buffer.buf
}

// Damage returns the committed damage rectangles in surface-local coordinates.
func (s *surface) Damage() []core.Rect {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]core.Rect(nil), s.current.damage...)
}

// AcceptsInput reports whether a surface-local point is interactive. A
// surface without an input region accepts input everywhere; an empty region
// accepts nothing.
func (s *surface) AcceptsInput(x, y int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.current.hasInput {
		return true
	}
	p := core.Point{X: x, Y: y}
	for _, r := range s.current.input {
		if r.Contains(p) {
			return true
		}
	}
	return false
}

// Role returns the assigned surface role.
func (s *surface) Role() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.role
}
