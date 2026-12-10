package wayland

// This file implements core.Compositor and the single-threaded render loop.
// The loop is the only goroutine that mutates the scene: it consumes decoded
// client requests and input events, maintains the view stack, composites the
// output onto core.Renderer and finally fires frame callbacks. All other
// goroutines (socket readers) only enqueue work.

import (
	"os"
	"sync"
	"time"

	"lumen/core"
	"lumen/render"
)

// view is a mapped toplevel with the extra wire-level links the compositor
// needs to send configure/close events. It embeds core.View so a stable
// *core.View can be handed to the shell.
type view struct {
	core.View
	surface  *surface
	client   *client
	toplevel *wlObject
	lastW    int
	lastH    int
}

// windowCornerRadius is the circular corner cut applied to every client
// surface, matching the shell's rounded panels and overlays.
const windowCornerRadius = 12

// releaseEntry pairs a buffer with the client that should receive release.
type releaseEntry struct {
	client *client
	buf    *wlBuffer
}

// compositor is the single owner of the scene graph.
type compositor struct {
	srv      *Server
	renderer core.Renderer

	mu        sync.Mutex
	views     []*view // bottom first
	active    *view
	workspace int
	damage    *core.Damage
	dirty     bool
	quitting  bool

	keyboardFocus *view
	pointerFocus  *view
	pointer       core.Point
	mods          uint32

	pendingRelease []releaseEntry

	// poolMu is separate from mu so Server.Close can release pools even when
	// the render loop is holding mu.
	poolMu sync.Mutex
	pools  map[*shmPool]struct{}

	cursor *core.Buffer
}

func newCompositor(s *Server, r core.Renderer) *compositor {
	size := r.Screen()
	c := &compositor{
		srv:      s,
		renderer: r,
		damage:   core.NewDamage(core.Rect{X: 0, Y: 0, W: size.W, H: size.H}),
		// Start with the cursor in the middle of the output. At (0,0) it is
		// hidden behind the panel, which makes it look as if there is no
		// mouse at all until the first pointer event arrives.
		pointer: core.Point{X: size.W / 2, Y: size.H / 2},
		dirty:   true,
		pools:   make(map[*shmPool]struct{}),
		cursor:  makeCursor(),
	}
	return c
}

// makeCursor rasterises a conventional arrow pointer with a black outline and
// white fill. The hotspot is the tip at (0,0).
func makeCursor() *core.Buffer {
	const w, h = 16, 22
	pts := []core.Point{
		{X: 0, Y: 0}, {X: 14, Y: 9}, {X: 8, Y: 11},
		{X: 11, Y: 18}, {X: 8, Y: 19}, {X: 5, Y: 13},
		{X: 0, Y: 17},
	}
	inside := func(px, py int) bool {
		hit := false
		for i, j := 0, len(pts)-1; i < len(pts); j, i = i, i+1 {
			a, b := pts[i], pts[j]
			if (a.Y > py) != (b.Y > py) &&
				float64(px) < float64(b.X-a.X)*float64(py-a.Y)/float64(b.Y-a.Y)+float64(a.X) {
				hit = !hit
			}
		}
		return hit
	}
	grid := make([][]bool, h)
	for y := 0; y < h; y++ {
		grid[y] = make([]bool, w)
		for x := 0; x < w; x++ {
			grid[y][x] = inside(x, y)
		}
	}
	b := core.NewBuffer(w, h, core.FormatARGB8888)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if !grid[y][x] {
				continue
			}
			interior := y > 0 && y < h-1 && x > 0 && x < w-1 &&
				grid[y-1][x] && grid[y+1][x] && grid[y][x-1] && grid[y][x+1]
			if interior {
				b.SetPixel(x, y, core.White)
			} else {
				b.SetPixel(x, y, core.Black)
			}
		}
	}
	return b
}

// ---------------------------------------------------------------------------
// core.Compositor implementation
// ---------------------------------------------------------------------------

func (c *compositor) Renderer() core.Renderer { return c.renderer }

func (c *compositor) Screen() core.Size { return c.renderer.Screen() }

// Views returns visible, non-minimized views on the current workspace,
// bottom first. The returned slice is a copy.
func (c *compositor) Views() []*core.View {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]*core.View, 0, len(c.views))
	for _, v := range c.views {
		if v.Workspace == c.workspace && !v.Minimized {
			out = append(out, &v.View)
		}
	}
	return out
}

// Active returns the focused view, if it is currently visible.
func (c *compositor) Active() *core.View {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active != nil && c.active.Workspace == c.workspace && !c.active.Minimized {
		return &c.active.View
	}
	return nil
}

// Activate focuses a view and moves it to the top of the stack.
func (c *compositor) Activate(v *core.View) {
	c.mu.Lock()
	target := c.findView(v)
	if target == nil {
		c.mu.Unlock()
		return
	}
	old := c.active
	c.active = target
	c.raise(target)
	c.workspace = target.Workspace
	c.setKeyboardFocusLocked(target)
	c.mu.Unlock()

	if old != nil {
		c.damage.Add(old.Rect())
	}
	c.damage.Add(target.Rect())
	c.dirty = true
}

// CloseView asks a client to close a view via xdg_toplevel.close.
func (c *compositor) CloseView(v *core.View) {
	c.mu.Lock()
	target := c.findView(v)
	var obj *wlObject
	var surf *surface
	if target != nil {
		obj, surf = target.toplevel, target.surface
	}
	c.mu.Unlock()
	if obj != nil && surf != nil {
		surf.client.send(obj, evToplevelClose)
	}
}

func (c *compositor) SetWorkspace(index int) {
	c.mu.Lock()
	c.workspace = index
	c.dirty = true
	var top *view
	for _, v := range c.views {
		if v.Workspace == index && !v.Minimized {
			top = v
		}
	}
	c.setKeyboardFocusLocked(top)
	c.mu.Unlock()
	c.markAllDamage()
}

func (c *compositor) Workspace() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.workspace
}

// Damage marks a screen region dirty.
func (c *compositor) Damage(r core.Rect) {
	c.mu.Lock()
	c.damage.Add(r)
	c.dirty = true
	c.mu.Unlock()
}

// Quit stops the compositor main loop. Closing the server is idempotent and
// also disconnects every client, so the loop unwinds on the next select.
func (c *compositor) Quit() { c.srv.Close() }

// markAllDamage invalidates the whole output (workspace switches, shell layer
// changes, and so on).
func (c *compositor) markAllDamage() {
	c.mu.Lock()
	c.damage.All()
	c.dirty = true
	c.mu.Unlock()
}

// ---------------------------------------------------------------------------
// Scene bookkeeping (called from the request dispatcher)
// ---------------------------------------------------------------------------

func (c *compositor) findView(v *core.View) *view {
	if v == nil {
		return nil
	}
	for _, candidate := range c.views {
		if &candidate.View == v {
			return candidate
		}
	}
	return nil
}

func (c *compositor) viewForSurface(s *surface) *view {
	for _, v := range c.views {
		if v.surface == s {
			return v
		}
	}
	return nil
}

// raise moves v to the top of the stack.
func (c *compositor) raise(v *view) {
	for i, other := range c.views {
		if other == v {
			c.views = append(c.views[:i], c.views[i+1:]...)
			break
		}
	}
	c.views = append(c.views, v)
}

// setKeyboardFocusLocked sends leave/enter events. The caller must hold mu.
func (c *compositor) setKeyboardFocusLocked(v *view) {
	if c.keyboardFocus == v {
		return
	}
	if old := c.keyboardFocus; old != nil && old.client.keyboard != nil {
		old.client.send(old.client.keyboard, evKeyboardLeave,
			uval(c.srv.nextSerial()), uval(old.surface.obj.id))
	}
	c.keyboardFocus = v
	if v != nil && v.client.keyboard != nil {
		kb := v.client.keyboard
		v.client.send(kb, evKeyboardEnter,
			uval(c.srv.nextSerial()), uval(v.surface.obj.id), aval(nil))
		v.client.send(kb, evKeyboardModifiers,
			uval(c.srv.nextSerial()), uval(c.mods), uval(0), uval(0), uval(0))
	}
}

// onToplevelCreated records the role object for a surface. Mapping happens on
// the first commit that carries a buffer.
func (c *compositor) onToplevelCreated(surf *surface, obj *wlObject) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if v := c.viewForSurface(surf); v != nil {
		v.toplevel = obj
	}
}

// onToplevelStateChanged applies maximized/fullscreen/minimized requests.
func (c *compositor) onToplevelStateChanged(obj *wlObject, opcode uint16) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var v *view
	for _, candidate := range c.views {
		if candidate.toplevel == obj {
			v = candidate
			break
		}
	}
	if v == nil {
		return
	}
	switch opcode {
	case opToplevelSetMaximized:
		v.Maximized = true
		c.raise(v)
	case opToplevelUnsetMaximized:
		v.Maximized = false
	case opToplevelSetFullscreen:
		v.Fullscreen = true
		c.raise(v)
	case opToplevelUnsetFullscreen:
		v.Fullscreen = false
	case opToplevelSetMinimized:
		v.Minimized = true
		if c.keyboardFocus == v {
			c.setKeyboardFocusLocked(nil)
		}
	}
	c.damage.Add(v.Rect())
	c.dirty = true
}

// onToplevelDestroy removes a mapped view and focuses the next one.
func (c *compositor) onToplevelDestroy(obj *wlObject) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, v := range c.views {
		if v.toplevel == obj {
			c.damage.Add(v.Rect())
			c.views = append(c.views[:i], c.views[i+1:]...)
			if c.active == v {
				c.active = nil
			}
			if c.keyboardFocus == v {
				var top *view
				for _, other := range c.views {
					if other.Workspace == c.workspace && !other.Minimized {
						top = other
					}
				}
				c.setKeyboardFocusLocked(top)
			}
			break
		}
	}
	c.dirty = true
}

// onSurfaceDestroy removes every view backed by s.
func (c *compositor) onSurfaceDestroy(s *surface) {
	if s == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := len(c.views) - 1; i >= 0; i-- {
		if c.views[i].surface == s {
			v := c.views[i]
			c.damage.Add(v.Rect())
			c.views = append(c.views[:i], c.views[i+1:]...)
			if c.active == v {
				c.active = nil
			}
			if c.keyboardFocus == v {
				c.setKeyboardFocusLocked(nil)
			}
			if c.pointerFocus == v {
				c.pointerFocus = nil
			}
		}
	}
	c.dirty = true
}

// onSurfaceMetadataChanged invalidates the title bar area.
func (c *compositor) onSurfaceMetadataChanged(s *surface) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if v := c.viewForSurface(s); v != nil {
		c.damage.Add(v.Rect())
		c.dirty = true
	}
}

// onSurfaceCommit maps a new toplevel, sends configures when its size changes
// and invalidates the area it covers.
func (c *compositor) onSurfaceCommit(surf *surface) {
	c.mu.Lock()
	size := surf.Size()
	v := c.viewForSurface(surf)
	if v == nil {
		role := surf.getRole()
		if size.IsZero() || (role != "toplevel" && role != "popup") {
			c.mu.Unlock()
			return
		}
		v = &view{
			View: core.View{
				Surface:   surf,
				X:         40 + (len(c.views)%6)*28,
				Y:         32 + (len(c.views)%6)*28,
				Workspace: c.workspace,
			},
			surface:  surf,
			client:   surf.client,
			toplevel: surf.xdgToplevel,
		}
		c.views = append(c.views, v)
		c.active = v
		c.setKeyboardFocusLocked(v)
		// Announce the output the surface is mapped on.
		if out := surf.client.output; out != nil {
			surf.client.send(surf.obj, evSurfaceEnter, uval(out.id))
		}
	}
	if size.W != v.lastW || size.H != v.lastH {
		v.lastW, v.lastH = size.W, size.H
		c.sendConfigureLocked(v)
	}
	c.damage.Add(v.Rect())
	c.dirty = true
	c.mu.Unlock()
}

// sendConfigureLocked sends xdg_surface.configure and xdg_toplevel.configure.
// The caller must hold mu.
func (c *compositor) sendConfigureLocked(v *view) {
	cl := v.surface.client
	if v.surface.xdgSurface != nil {
		cl.send(v.surface.xdgSurface, evXDGSurfaceConfigure, uval(c.srv.nextSerial()))
	}
	if v.toplevel != nil {
		cl.send(v.toplevel, evToplevelConfigure,
			ival(int32(v.lastW)), ival(int32(v.lastH)), aval(nil))
	}
}

// onPointerCreated sends the current pointer location to a freshly created
// wl_pointer so clients can establish their initial enter/focus state.
func (c *compositor) onPointerCreated(cl *client, obj *wlObject) {
	c.mu.Lock()
	pos := c.pointer
	focus := c.pointerFocus
	c.mu.Unlock()
	if focus == nil || focus.client != cl {
		return
	}
	lx, ly := pos.X-focus.X, pos.Y-focus.Y
	cl.send(obj, evPointerEnter, uval(c.srv.nextSerial()), uval(focus.surface.obj.id),
		fval(float64(lx)), fval(float64(ly)))
	cl.send(obj, evPointerFrame)
}

// onKeyboardCreated sends the keymap and current modifiers to a newly created
// wl_keyboard. This must happen before any enter/key events.
func (c *compositor) onKeyboardCreated(cl *client, obj *wlObject) {
	c.sendKeymap(cl, obj)
	c.mu.Lock()
	mods := c.mods
	focus := c.keyboardFocus
	c.mu.Unlock()
	cl.send(obj, evKeyboardModifiers, uval(c.srv.nextSerial()),
		uval(mods), uval(0), uval(0), uval(0))
	// wl_keyboard v4+ clients wait for repeat_info before considering the
	// keyboard ready; without it GTK reports a fatal protocol error.
	if obj.version >= 4 {
		cl.send(obj, evKeyboardRepeatInfo, uval(0), uval(0))
	}
	if focus != nil && focus.client == cl {
		cl.send(obj, evKeyboardEnter, uval(c.srv.nextSerial()),
			uval(focus.surface.obj.id), aval(nil))
	}
}

// sendKeymap publishes a minimal built-in XKB keymap through an anonymous
// temporary file. A plain fd is indistinguishable from a memfd to clients,
// and unlike SYS_MEMFD_CREATE it is available on every Linux architecture
// supported by the Go standard library. Descriptor passing is done by
// client.send via SCM_RIGHTS.
func (c *compositor) sendKeymap(cl *client, obj *wlObject) {
	const keymap = `xkb_keymap {
xkb_keycodes "lumen" { minimum=8; maximum=255; <ESC>=9; <A>=38; <SPC>=57; <RET>=28; };
xkb_types "complete" {
 type "ONE_LEVEL" { modifiers=none; level_name[Level1]="Any"; };
 type "TWO_LEVEL" { modifiers=Shift; map[Shift]=Level2; level_name[Level1]="Base"; level_name[Level2]="Shift"; };
 type "ALPHABETIC" { modifiers=Shift+Lock; map[Shift]=Level2; map[Lock]=Level2; preserve[Lock]=Lock; level_name[Level1]="Base"; level_name[Level2]="Caps"; };
};
xkb_compat "complete" { };
xkb_symbols "lumen" {
 name[Group1]="English (US)";
 key <ESC> { [ Escape ] };
 key <A> { [ a, A ] };
 key <SPC> { [ space ] };
 key <RET> { [ Return ] };
};
};
`
	f, err := os.CreateTemp("", "lumen-keymap-")
	if err != nil {
		return
	}
	defer f.Close()
	defer os.Remove(f.Name())
	data := append([]byte(keymap), 0)
	if _, err := f.Write(data); err != nil {
		return
	}
	if _, err := f.Seek(0, 0); err != nil {
		return
	}
	cl.send(obj, evKeyboardKeymap, uval(1), fdval(int(f.Fd())), uval(uint32(len(data))))
}

// queueRelease records a buffer that may be released after the next frame.
func (c *compositor) queueRelease(cl *client, b *wlBuffer) {
	if b == nil || cl == nil {
		return
	}
	c.mu.Lock()
	c.pendingRelease = append(c.pendingRelease, releaseEntry{client: cl, buf: b})
	c.mu.Unlock()
}

// registerPool tracks a pool so shutdown can unmap it even if the client
// forgets to send wl_shm_pool.destroy.
func (c *compositor) registerPool(p *shmPool) {
	if p == nil {
		return
	}
	c.poolMu.Lock()
	c.pools[p] = struct{}{}
	c.poolMu.Unlock()
}

// unregisterPool drops a pool from the tracking set and unmaps it.
func (c *compositor) unregisterPool(p *shmPool) {
	if p == nil {
		return
	}
	c.poolMu.Lock()
	delete(c.pools, p)
	c.poolMu.Unlock()
	p.close()
}

// closeAllPools releases every remaining shm mapping during shutdown.
func (c *compositor) closeAllPools() {
	c.poolMu.Lock()
	defer c.poolMu.Unlock()
	for p := range c.pools {
		p.close()
		delete(c.pools, p)
	}
}

// ---------------------------------------------------------------------------
// Render loop
// ---------------------------------------------------------------------------

// run is the main loop. It drains all pending work before each frame so a
// burst of requests or events results in a single presentation.
func (c *compositor) run() {
	// Present the initial (empty) scene immediately. Without this the loop
	// blocks on its first event and the kernel boot logo stays on screen.
	c.render()
	events := c.srv.input
	for {
		select {
		case <-c.srv.done:
			return
		case r := <-c.srv.requests:
			c.srv.handleRequest(r)
		case e, ok := <-events:
			if !ok {
				events = nil // a closed input stream must not spin
				continue
			}
			c.handleInput(e)
		}

		// Batch everything that is already available, then present once.
		for draining := true; draining; {
			select {
			case r := <-c.srv.requests:
				c.srv.handleRequest(r)
			case e, ok := <-events:
				if !ok {
					events = nil
					continue
				}
				c.handleInput(e)
			default:
				c.render()
				draining = false
			}
		}
	}
}

// render presents one frame and fires all callbacks that were committed for
// it. It is called only from run, so the scene is stable here.
func (c *compositor) render() {
	c.mu.Lock()
	if !c.dirty || c.quitting {
		c.mu.Unlock()
		return
	}
	c.dirty = false
	rects := c.damage.Rects()
	views := make([]*view, len(c.views))
	copy(views, c.views)
	pointer := c.pointer
	workspace := c.workspace
	c.mu.Unlock()

	_ = c.renderer.Begin(rects)
	c.renderer.Clear(core.RGB(13, 17, 27))
	render.DrawWallpaper(c.renderer, core.Accent)

	for _, v := range views {
		if v.Workspace != workspace || v.Minimized {
			continue
		}
		buf := v.surface.Buffer()
		if buf == nil {
			continue
		}
		c.renderer.DrawBufferRounded(v.Rect(), buf, windowCornerRadius, 255)
	}

	if layer := c.srv.ShellLayer(); layer != nil {
		size := c.renderer.Screen()
		c.renderer.DrawBuffer(core.Rect{X: 0, Y: 0, W: size.W, H: size.H}, layer, 255)
	}

	if c.cursor != nil {
		c.renderer.DrawBuffer(core.Rect{X: pointer.X, Y: pointer.Y, W: c.cursor.Width, H: c.cursor.Height}, c.cursor, 255)
	}

	_ = c.renderer.End()

	// Post-frame bookkeeping. Buffers are safe to release now that the frame
	// which used them has been presented.
	c.mu.Lock()
	c.damage.Clear()
	releases := c.pendingRelease
	c.pendingRelease = nil
	c.mu.Unlock()
	for _, rel := range releases {
		if rel.buf.obj != nil {
			rel.client.send(rel.buf.obj, evBufferRelease)
		}
	}
	for _, v := range views {
		for _, id := range v.surface.takeCallbacks() {
			if cb := v.client.getObject(id); cb != nil {
				v.client.send(cb, evCallbackDone, uval(c.srv.nextSerial()))
				v.client.deleteObject(id)
			}
		}
		v.surface.clearDamage()
	}
}

// ---------------------------------------------------------------------------
// Input routing
// ---------------------------------------------------------------------------

func (c *compositor) handleInput(e core.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch e.Kind {
	case core.EventKey:
		c.routeKey(e.Key, e.TimeNS)
	case core.EventPointerMotion:
		old := c.pointer
		c.pointer = core.Point{X: e.Pointer.X, Y: e.Pointer.Y}
		// Repaint both the old and new cursor rectangles; without this the
		// hardware cursor never moves even though pointer events arrive.
		c.damage.Add(core.Rect{X: old.X - 2, Y: old.Y - 2, W: 20, H: 26})
		c.damage.Add(core.Rect{X: e.Pointer.X - 2, Y: e.Pointer.Y - 2, W: 20, H: 26})
		c.dirty = true
		c.updatePointerFocusLocked()
		c.sendPointerMotionLocked(e.TimeNS)
	case core.EventPointerButton:
		c.routeButton(e.Pointer, e.TimeNS)
	case core.EventPointerScroll:
		c.routeScroll(e.Pointer, e.TimeNS)
	case core.EventTouch:
		c.routeTouch(e.Touch, e.TimeNS)
	}
}

// routeKey forwards a key event to the focused keyboard.
func (c *compositor) routeKey(k core.KeyEvent, timeNS uint64) {
	v := c.keyboardFocus
	if v == nil || v.client.keyboard == nil {
		return
	}
	serial := c.srv.nextSerial()
	cl := v.client
	cl.send(cl.keyboard, evKeyboardKey, uval(serial),
		uval(uint32(timeNS/uint64(time.Millisecond))), uval(k.Code),
		uval(uint32(k.State)))
	if k.Mods != c.mods {
		c.mods = k.Mods
		cl.send(cl.keyboard, evKeyboardModifiers, uval(c.srv.nextSerial()),
			uval(c.mods), uval(0), uval(0), uval(0))
	}
}

// updatePointerFocusLocked finds the topmost surface under the pointer that
// accepts input and sends enter/leave events on focus changes.
func (c *compositor) updatePointerFocusLocked() {
	var next *view
	for i := len(c.views) - 1; i >= 0; i-- {
		v := c.views[i]
		if v.Workspace != c.workspace || v.Minimized || v.surface.Buffer() == nil {
			continue
		}
		r := v.Rect()
		if !r.Contains(c.pointer) {
			continue
		}
		local := c.pointer.Sub(core.Point{X: v.X, Y: v.Y})
		if v.surface.AcceptsInput(local.X, local.Y) {
			next = v
			break
		}
	}
	if next == c.pointerFocus {
		return
	}
	if old := c.pointerFocus; old != nil && old.client.pointer != nil {
		old.client.send(old.client.pointer, evPointerLeave,
			uval(c.srv.nextSerial()), uval(old.surface.obj.id))
	}
	c.pointerFocus = next
	if next != nil && next.client.pointer != nil {
		lx, ly := c.pointer.X-next.X, c.pointer.Y-next.Y
		cl := next.client
		cl.send(cl.pointer, evPointerEnter, uval(c.srv.nextSerial()),
			uval(next.surface.obj.id), fval(float64(lx)), fval(float64(ly)))
		cl.send(cl.pointer, evPointerFrame)
	}
}

// sendPointerMotionLocked sends a motion event to the current pointer focus.
func (c *compositor) sendPointerMotionLocked(timeNS uint64) {
	v := c.pointerFocus
	if v == nil || v.client.pointer == nil {
		return
	}
	lx, ly := c.pointer.X-v.X, c.pointer.Y-v.Y
	cl := v.client
	cl.send(cl.pointer, evPointerMotion, uval(uint32(timeNS/uint64(time.Millisecond))),
		fval(float64(lx)), fval(float64(ly)))
	cl.send(cl.pointer, evPointerFrame)
}

func (c *compositor) routeButton(p core.PointerEvent, timeNS uint64) {
	v := c.pointerFocus
	if v == nil || v.client.pointer == nil {
		return
	}
	cl := v.client
	cl.send(cl.pointer, evPointerButton, uval(c.srv.nextSerial()),
		uval(uint32(timeNS/uint64(time.Millisecond))), uval(p.Button), uval(uint32(p.State)))
	cl.send(cl.pointer, evPointerFrame)
}

func (c *compositor) routeScroll(p core.PointerEvent, timeNS uint64) {
	v := c.pointerFocus
	if v == nil || v.client.pointer == nil {
		return
	}
	cl := v.client
	ms := uint32(timeNS / uint64(time.Millisecond))
	if p.AxisY != 0 {
		value := p.AxisY
		if p.AxisSteps != 0 {
			value = float64(p.AxisSteps)
		}
		if cl.pointer.version >= 5 {
			cl.send(cl.pointer, evPointerAxisSource, uval(0)) // wheel
		}
		cl.send(cl.pointer, evPointerAxis, uval(ms), uval(axisVertical), fval(value))
	}
	if p.AxisX != 0 {
		cl.send(cl.pointer, evPointerAxis, uval(ms), uval(axisHorizontal), fval(p.AxisX))
	}
	cl.send(cl.pointer, evPointerFrame)
}

func (c *compositor) routeTouch(t core.TouchEvent, timeNS uint64) {
	// Touch events are delivered to whichever client created a wl_touch on
	// the seat; the view stack itself does not implement touch grab logic.
	c.srv.mu.Lock()
	clients := make([]*client, 0, len(c.srv.clients))
	for cl := range c.srv.clients {
		clients = append(clients, cl)
	}
	c.srv.mu.Unlock()
	for _, cl := range clients {
		if cl.touch == nil {
			continue
		}
		_ = timeNS
		switch t.State {
		case core.KeyPressed:
			cl.send(cl.touch, evTouchDown, uval(c.srv.nextSerial()), uval(0),
				uval(uint32(t.ID)), fval(float64(t.X)), fval(float64(t.Y)))
		case core.KeyReleased:
			cl.send(cl.touch, evTouchUp, uval(c.srv.nextSerial()), uval(uint32(t.ID)))
		}
		cl.send(cl.touch, evTouchFrame)
	}
}
