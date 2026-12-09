package wayland

// This file owns the server lifecycle: the listening socket, client
// connections, per-client object tables, request framing/decoding and the
// request dispatcher. State mutation that affects the rendered scene is
// delegated to the compositor, which is driven by a single render loop.

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"lumen/core"
)

const maxFDsPerRecv = 16

// wlObject is one protocol object inside a client's object namespace. impl
// points at the Go object implementing it (a *surface, *shmPool, ...) or is
// nil for pure request sinks.
type wlObject struct {
	id      uint32
	iface   string
	version uint32
	impl    any
}

// xdgSurface, xdgToplevel and xdgPopup are lightweight role objects that link
// a shell protocol object back to its wl_surface.
type xdgSurface struct {
	obj      *wlObject
	surface  *surface
	geometry core.Rect
}

type xdgToplevel struct {
	obj     *wlObject
	xdg     *xdgSurface
	surface *surface
}

type xdgPopup struct {
	obj *wlObject
	xdg *xdgSurface
}

type keyboardObject struct {
	obj *wlObject
}

// subsurfaceObject is the protocol role attached to a wl_surface by
// wl_subcompositor.get_subsurface. The compositor already draws the surface;
// stacking and sync requests are accepted but do not change that ordering.
type subsurfaceObject struct{ obj *wlObject }

type pointerObject struct {
	obj     *wlObject
	cursor  *core.Buffer
	hotspot core.Point
}

type touchObject struct {
	obj *wlObject
}

// request is a fully decoded client request handed to the render loop.
type request struct {
	client *client
	id     uint32
	opcode uint16
	args   []wireValue
}

// client is one connected Wayland client.
type client struct {
	srv  *Server
	conn *net.UnixConn
	id   uint64

	objMu   sync.RWMutex
	objects map[uint32]*wlObject
	display *wlObject

	// fds received out-of-band but not yet consumed by a decoded message.
	fds []int

	writeMu sync.Mutex
	closed  atomic.Bool

	// Convenience pointers set when the corresponding globals are bound.
	compositor *wlObject
	shm        *wlObject
	wmBase     *wlObject
	seat       *wlObject
	output     *wlObject
	ddm        *wlObject
	keyboard   *wlObject
	pointer    *wlObject
	touch      *wlObject
}

func (c *client) getObject(id uint32) *wlObject {
	c.objMu.RLock()
	defer c.objMu.RUnlock()
	return c.objects[id]
}

func (c *client) setObject(id uint32, o *wlObject) {
	c.objMu.Lock()
	c.objects[id] = o
	c.objMu.Unlock()
}

func (c *client) deleteObject(id uint32) {
	c.objMu.Lock()
	delete(c.objects, id)
	c.objMu.Unlock()
}

// createObject registers a client-chosen id. Returning false signals an id
// collision, which is a protocol error. The reader goroutine pre-registers
// every object created by a request (see preCreateObject) so it can decode
// signatures immediately; handlers then adopt that placeholder by filling in
// impl. This is what makes two requests in one read work correctly.
func (c *client) createObject(id uint32, iface string, version uint32, impl any) (*wlObject, bool) {
	if id == 0 {
		return nil, false
	}
	c.objMu.Lock()
	defer c.objMu.Unlock()
	if o, exists := c.objects[id]; exists {
		if o.iface != iface || (o.impl != nil && impl != nil) {
			return nil, false
		}
		if impl != nil {
			o.impl = impl
		}
		o.version = version
		return o, true
	}
	o := &wlObject{id: id, iface: iface, version: version, impl: impl}
	c.objects[id] = o
	return o, true
}

// preCreateObject installs an interface-only placeholder for an id that the
// client just created. The render loop fills in impl when it handles the
// request.
func (c *client) preCreateObject(id uint32, iface string, version uint32) {
	if id == 0 {
		return
	}
	c.objMu.Lock()
	defer c.objMu.Unlock()
	if _, exists := c.objects[id]; exists {
		return
	}
	c.objects[id] = &wlObject{id: id, iface: iface, version: version}
}

// send emits an event on obj. The event signature is looked up from the
// protocol table so callers cannot accidentally scramble the wire format.
func (c *client) send(obj *wlObject, opcode uint16, vals ...wireValue) {
	if obj == nil || c.closed.Load() {
		return
	}
	sig, ok := eventSignature(obj.iface, opcode)
	if !ok {
		return
	}
	data, fds := encodeMessage(obj.id, opcode, sig, vals...)
	c.write(data, fds)
}

// write serialises all writes for this connection and passes fds through
// SCM_RIGHTS when present.
func (c *client) write(data []byte, fds []int) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.closed.Load() {
		closeFDs(fds)
		return
	}
	var err error
	if len(fds) > 0 {
		_, _, err = c.conn.WriteMsgUnix(data, syscall.UnixRights(fds...), nil)
	} else {
		_, err = c.conn.Write(data)
	}
	if err != nil {
		// Do not close under writeMu; close() does not take it.
		c.close()
	}
}

// protocolError reports a Wayland protocol violation and disconnects the
// offending client, as the protocol requires.
func (c *client) protocolError(obj *wlObject, code uint32, message string) {
	if obj == nil {
		obj = c.display
	}
	data, _ := encodeMessage(1, evDisplayError, "usu",
		uval(obj.id), uval(code), sval(message))
	c.write(data, nil)
	c.close()
}

func (c *client) close() {
	if !c.closed.CompareAndSwap(false, true) {
		return
	}
	_ = c.conn.Close()
	// The reader goroutine owns c.fds and releases it as it unwinds.
}

// Server is the Wayland compositor server. Its only exported surface is the
// API required by the lumen package; all protocol machinery stays internal.
type Server struct {
	renderer core.Renderer
	input    <-chan core.Event
	socket   string
	path     string
	ln       net.Listener

	mu       sync.Mutex
	clients  map[*client]struct{}
	serial   uint32
	nextID   uint64
	requests chan request
	done     chan struct{}

	started   atomic.Bool
	closeOnce sync.Once

	comp *compositor

	shellMu sync.RWMutex
	shell   *core.Buffer
}

// New creates a server bound to socket. socket may be a full path or a name
// such as "wayland-0"; the listener is placed under $XDG_RUNTIME_DIR (or
// /tmp) and falls back to wayland-N if the preferred name is taken.
func New(renderer core.Renderer, input <-chan core.Event, socket string) (*Server, error) {
	if renderer == nil {
		return nil, errors.New("wayland: nil renderer")
	}
	if socket == "" {
		socket = "wayland-0"
	}
	ln, path, err := listenSocket(socket)
	if err != nil {
		return nil, err
	}
	s := &Server{
		renderer: renderer,
		input:    input,
		socket:   socket,
		path:     path,
		ln:       ln,
		clients:  make(map[*client]struct{}),
		requests: make(chan request, 256),
		done:     make(chan struct{}),
		nextID:   1,
	}
	s.comp = newCompositor(s, renderer)
	return s, nil
}

// listenSocket tries the requested name first, then wayland-N in the runtime
// directory and finally the same sequence in /tmp.
func listenSocket(socket string) (net.Listener, string, error) {
	var candidates []string
	if strings.ContainsRune(socket, '/') {
		candidates = append(candidates, socket)
	} else {
		start := 0
		if _, err := fmt.Sscanf(socket, "wayland-%d", &start); err != nil {
			start = 0
		}
		if start < 0 {
			start = 0
		}
		dirs := []string{}
		if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
			dirs = append(dirs, d)
		}
		dirs = append(dirs, "/tmp")
		for _, dir := range dirs {
			for i := start; i < start+32; i++ {
				name := fmt.Sprintf("wayland-%d", i)
				if i == start {
					name = socket
				}
				candidates = append(candidates, filepath.Join(dir, name))
			}
		}
	}
	var lastErr error
	for _, path := range candidates {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			lastErr = err
			continue
		}
		// A stale socket from a previous run is safe to remove: we are about
		// to bind this exact path ourselves.
		_ = os.Remove(path)
		ln, err := net.Listen("unix", path)
		if err == nil {
			return ln, path, nil
		}
		lastErr = err
	}
	return nil, "", fmt.Errorf("wayland: cannot create socket %q: %w", socket, lastErr)
}

// Start accepts clients and runs the render loop until Close is called. It
// blocks, matching lumen.Compositor.Start.
func (s *Server) Start() error {
	if !s.started.CompareAndSwap(false, true) {
		return errors.New("wayland: server already started")
	}
	select {
	case <-s.done:
		return errors.New("wayland: server is closed")
	default:
	}
	go s.acceptLoop()
	s.RenderLoop()
	return nil
}

// Close stops accepting, disconnects all clients and removes the socket. The
// renderer is owned by the caller and is deliberately left untouched.
func (s *Server) Close() error {
	var err error
	s.closeOnce.Do(func() {
		close(s.done)
		if s.ln != nil {
			err = s.ln.Close()
			_ = os.Remove(s.path)
		}
		s.mu.Lock()
		for c := range s.clients {
			c.close()
		}
		s.clients = make(map[*client]struct{})
		s.mu.Unlock()
		// Release descriptors queued by reader goroutines that never made it
		// to the render loop.
		for {
			select {
			case r := <-s.requests:
				for _, a := range r.args {
					if a.kind == argFD {
						_ = syscall.Close(a.fd)
					}
				}
			default:
				s.comp.closeAllPools()
				return
			}
		}
	})
	return err
}

// Compositor returns the shell-facing compositor interface.
func (s *Server) Compositor() core.Compositor { return s.comp }

// SetShellLayer replaces the buffer drawn on top of all client surfaces. A
// nil buffer removes the layer.
func (s *Server) SetShellLayer(buf *core.Buffer) {
	s.shellMu.Lock()
	s.shell = buf
	s.shellMu.Unlock()
	s.comp.markAllDamage()
}

// ShellLayer returns the current shell layer buffer.
func (s *Server) ShellLayer() *core.Buffer {
	s.shellMu.RLock()
	defer s.shellMu.RUnlock()
	return s.shell
}

// RenderLoop is the single-threaded event loop that processes client
// requests, input events and frames. Start calls it; it can also be driven
// directly by embedders that manage the accept loop themselves.
func (s *Server) RenderLoop() { s.comp.run() }

// nextSerial hands out monotonically increasing protocol serials.
func (s *Server) nextSerial() uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.serial++
	if s.serial == 0 {
		s.serial = 1
	}
	return s.serial
}

// nextSurfaceID hands out unique shell-facing surface ids.
func (s *Server) nextSurfaceID() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.nextID
	s.nextID++
	return id
}

// acceptLoop accepts connections and spawns one reader goroutine per client.
func (s *Server) acceptLoop() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			select {
			case <-s.done:
				return
			default:
				continue
			}
		}
		uc, ok := conn.(*net.UnixConn)
		if !ok {
			_ = conn.Close()
			continue
		}
		c := s.newClient(uc)
		s.mu.Lock()
		if s.clients != nil {
			s.clients[c] = struct{}{}
		} else {
			s.mu.Unlock()
			c.close()
			continue
		}
		s.mu.Unlock()
		go c.readLoop()
	}
}

// newClient initialises a connection with the implicit wl_display object 1.
func (s *Server) newClient(conn *net.UnixConn) *client {
	c := &client{
		srv:     s,
		conn:    conn,
		id:      s.nextSurfaceID(),
		objects: make(map[uint32]*wlObject),
	}
	c.display = &wlObject{id: 1, iface: ifaceDisplay, version: 1}
	c.objects[1] = c.display
	return c
}

// readLoop frames incoming messages, decodes arguments and hands each request
// to the render loop. Multiple messages may arrive in a single recv; fds are
// kept in a queue so they can be matched to their 'h' arguments in order.
func (c *client) readLoop() {
	defer func() {
		c.close()
		c.srv.mu.Lock()
		delete(c.srv.clients, c)
		c.srv.mu.Unlock()
	}()

	buf := make([]byte, 0, 64*1024)
	tmp := make([]byte, 64*1024)
	oob := make([]byte, syscall.CmsgSpace(maxFDsPerRecv*4))

	for {
		n, oobn, _, _, err := c.conn.ReadMsgUnix(tmp, oob)
		if err != nil {
			return
		}
		if oobn > 0 {
			fds, err := parseRights(oob[:oobn])
			if err == nil {
				c.fds = append(c.fds, fds...)
			} else {
				closeFDs(fds)
			}
		}
		buf = append(buf, tmp[:n]...)

		for len(buf) >= headerSize {
			hdr, err := parseHeader(buf)
			if err != nil {
				c.protocolError(c.display, protoErrInvalidArgument, err.Error())
				return
			}
			if int(hdr.length) > len(buf) {
				break // wait for the rest of this message
			}
			msg := buf[:hdr.length]
			buf = buf[hdr.length:]

			obj := c.getObject(hdr.objectID)
			if obj == nil {
				closeFDs(c.fds)
				c.fds = nil
				c.protocolError(c.display, protoErrInvalidObject,
					fmt.Sprintf("unknown object %d", hdr.objectID))
				return
			}
			sig, ok := opSignature(obj.iface, hdr.opcode)
			if !ok {
				closeFDs(c.fds)
				c.fds = nil
				c.protocolError(obj, protoErrInvalidMethod,
					fmt.Sprintf("no %s opcode %d", obj.iface, hdr.opcode))
				return
			}
			allFDs := c.fds
			r := &wireReader{data: msg[headerSize:], fds: allFDs}
			vals, err := r.decode(sig)
			c.fds = r.fds
			if err != nil {
				closeFDs(allFDs)
				c.fds = nil
				c.protocolError(obj, protoErrInvalidArgument, err.Error())
				return
			}
			// Register the new_id object now so a following request in the
			// same read can be decoded with the correct interface signature.
			if obj.iface == ifaceRegistry && hdr.opcode == opRegistryBind && len(vals) >= 4 {
				// The interface of a bound global is only known from the
				// registry name. Pre-register it so requests that follow bind
				// in the same socket read can still be decoded.
				if g := globalByName(vals[0].u); g != nil {
					c.preCreateObject(vals[3].u, g.iface, vals[2].u)
				}
			} else if created, ok := createdBy(obj.iface, hdr.opcode); ok && created.arg < len(vals) {
				c.preCreateObject(vals[created.arg].u, created.iface, obj.version)
			}
			select {
			case c.srv.requests <- request{client: c, id: hdr.objectID, opcode: hdr.opcode, args: vals}:
			case <-c.srv.done:
				for _, v := range vals {
					if v.kind == argFD {
						_ = syscall.Close(v.fd)
					}
				}
				closeFDs(c.fds)
				c.fds = nil
				return
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Request dispatch
// ---------------------------------------------------------------------------

// handleRequest looks up the target object and routes the request to the
// handler for its interface.
func (s *Server) handleRequest(r request) {
	obj := r.client.getObject(r.id)
	if obj == nil {
		return // the object was destroyed while the request was in flight
	}
	switch obj.iface {
	case ifaceDisplay:
		s.handleDisplay(r, obj)
	case ifaceRegistry:
		s.handleRegistry(r, obj)
	case ifaceCompositor:
		s.handleCompositor(r, obj)
	case ifaceRegion:
		s.handleRegion(r, obj)
	case ifaceSurface:
		s.handleSurface(r, obj)
	case ifaceSHM:
		s.handleSHM(r, obj)
	case ifaceSHMPool:
		s.handleSHMPool(r, obj)
	case ifaceBuffer:
		s.handleBuffer(r, obj)
	case ifaceXDGWMBase:
		s.handleWMBase(r, obj)
	case ifaceXDGPositioner:
		s.handlePositioner(r, obj)
	case ifaceXDGSurface:
		s.handleXDGSurface(r, obj)
	case ifaceXDGToplevel:
		s.handleXDGToplevel(r, obj)
	case ifaceXDGPopup:
		s.handlePopup(r, obj)
	case ifaceSeat:
		s.handleSeat(r, obj)
	case ifacePointer:
		s.handlePointer(r, obj)
	case ifaceSubcompositor:
		s.handleSubcompositor(r, obj)
	case ifaceSubsurface:
		s.handleSubsurface(r, obj)
	case ifaceKeyboard, ifaceTouch, ifaceOutput:
		s.handleRelease(r, obj)
	case ifaceDataDeviceManager:
		s.handleDDM(r, obj)
	case ifaceDataSource, ifaceDataDevice:
		// Drag-and-drop and clipboard contents are outside the compositor's
		// core responsibilities; accept the requests without side effects.
	default:
		// Unknown interfaces are unreachable because objects are created only
		// by the handlers below.
	}
}

func (s *Server) handleDisplay(r request, obj *wlObject) {
	switch r.opcode {
	case opDisplaySync:
		cb, ok := r.client.createObject(r.args[0].u, ifaceCallback, 1, nil)
		if !ok {
			r.client.protocolError(obj, protoErrInvalidObject, "duplicate callback id")
			return
		}
		r.client.send(cb, evCallbackDone, uval(s.nextSerial()))
	case opDisplayGetRegistry:
		reg, ok := r.client.createObject(r.args[0].u, ifaceRegistry, 1, nil)
		if !ok {
			r.client.protocolError(obj, protoErrInvalidObject, "duplicate registry id")
			return
		}
		for _, g := range globals {
			r.client.send(reg, evRegistryGlobal, uval(g.name), sval(g.iface), uval(g.version))
		}
	}
}

func (s *Server) handleRegistry(r request, obj *wlObject) {
	if r.opcode != opRegistryBind {
		return
	}
	name, ifaceName := r.args[0].u, r.args[1].s
	version, id := r.args[2].u, r.args[3].u
	g := globalByName(name)
	if g == nil || g.iface != ifaceName {
		r.client.protocolError(obj, protoErrInvalidArgument, "unknown global")
		return
	}
	if version > g.version {
		version = g.version
	}
	bound, ok := r.client.createObject(id, g.iface, version, nil)
	if !ok {
		r.client.protocolError(obj, protoErrInvalidObject, "duplicate object id")
		return
	}
	switch g.iface {
	case ifaceCompositor:
		r.client.compositor = bound
	case ifaceSHM:
		r.client.shm = bound
		// wl_shm.format events must precede any pool creation.
		r.client.send(bound, evSHMFormat, uval(shmFormatARGB8888))
		r.client.send(bound, evSHMFormat, uval(shmFormatXRGB8888))
	case ifaceXDGWMBase:
		r.client.wmBase = bound
		r.client.send(bound, evWMBasePing, uval(s.nextSerial()))
	case ifaceSeat:
		r.client.seat = bound
		r.client.send(bound, evSeatCapabilities,
			uval(seatCapPointer|seatCapKeyboard|seatCapTouch))
		r.client.send(bound, evSeatName, sval("lumen"))
	case ifaceOutput:
		r.client.output = bound
		s.sendOutputGeometry(r.client, bound)
	case ifaceDataDeviceManager:
		r.client.ddm = bound
	}
}

func (s *Server) handleCompositor(r request, obj *wlObject) {
	switch r.opcode {
	case opCompositorCreateSurface:
		surf := newSurface(r.client, nil, s.nextSurfaceID())
		created, ok := r.client.createObject(r.args[0].u, ifaceSurface, obj.version, surf)
		if !ok {
			r.client.protocolError(obj, protoErrInvalidObject, "duplicate surface id")
			return
		}
		surf.obj = created
	case opCompositorCreateRegion:
		created, ok := r.client.createObject(r.args[0].u, ifaceRegion, 1, &region{})
		if !ok {
			r.client.protocolError(obj, protoErrInvalidObject, "duplicate region id")
			return
		}
		created.impl.(*region).obj = created
	}
}

func (s *Server) handleRegion(r request, obj *wlObject) {
	reg, _ := obj.impl.(*region)
	if reg == nil {
		return
	}
	switch r.opcode {
	case opRegionDestroy:
		r.client.deleteObject(obj.id)
	case opRegionAdd:
		reg.add(int(int32(r.args[0].u)), int(int32(r.args[1].u)),
			int(int32(r.args[2].u)), int(int32(r.args[3].u)))
	case opRegionSubtract:
		reg.subtract(int(int32(r.args[0].u)), int(int32(r.args[1].u)),
			int(int32(r.args[2].u)), int(int32(r.args[3].u)))
	}
}

func (s *Server) handleSurface(r request, obj *wlObject) {
	surf, _ := obj.impl.(*surface)
	if surf == nil {
		return
	}
	switch r.opcode {
	case opSurfaceDestroy:
		r.client.deleteObject(obj.id)
		s.comp.onSurfaceDestroy(surf)
	case opSurfaceAttach:
		var b *wlBuffer
		if id := r.args[0].u; id != 0 {
			bo := r.client.getObject(id)
			if bo == nil || bo.iface != ifaceBuffer {
				r.client.protocolError(obj, protoErrInvalidArgument, "attach to non-buffer")
				return
			}
			b, _ = bo.impl.(*wlBuffer)
		}
		surf.attach(b, int(int32(r.args[1].u)), int(int32(r.args[2].u)))
	case opSurfaceDamage, opSurfaceDamageBuffer:
		surf.addDamage(int(int32(r.args[0].u)), int(int32(r.args[1].u)),
			int(int32(r.args[2].u)), int(int32(r.args[3].u)))
	case opSurfaceFrame:
		cb, ok := r.client.createObject(r.args[0].u, ifaceCallback, 1, nil)
		if !ok {
			r.client.protocolError(obj, protoErrInvalidObject, "duplicate callback id")
			return
		}
		surf.addCallback(cb.id)
	case opSurfaceSetInputRegion:
		id := r.args[0].u
		if id == 0 {
			surf.setInputRegion(nil)
			break
		}
		var reg *region
		if ro := r.client.getObject(id); ro != nil {
			reg, _ = ro.impl.(*region)
		}
		surf.setInputRegion(reg)
	case opSurfaceSetOpaqueRegion:
		// Opacity is handled by the renderer through each pixel's alpha; an
		// opaque region is therefore only a performance hint we can ignore.
	case opSurfaceCommit:
		old, _ := surf.commit()
		cur := surf.currentBuffer()
		if old != nil && old != cur {
			s.comp.queueRelease(r.client, old)
		}
		s.comp.onSurfaceCommit(surf)
	case opSurfaceSetBufferTransform, opSurfaceSetBufferScale:
		// Transform and scale are rendering hints; the CPU backend draws
		// buffers in their native orientation and scale.
	}
}

func (s *Server) handleSHM(r request, obj *wlObject) {
	if r.opcode != opSHMCreatePool {
		return
	}
	fd := r.args[1].fd
	size := int(int32(r.args[2].u))
	pool, err := newSHMPool(nil, fd, size)
	if err != nil {
		closeFDs([]int{fd})
		r.client.protocolError(obj, protoErrInvalidArgument, err.Error())
		return
	}
	created, ok := r.client.createObject(r.args[0].u, ifaceSHMPool, obj.version, pool)
	if !ok {
		pool.close()
		r.client.protocolError(obj, protoErrInvalidObject, "duplicate pool id")
		return
	}
	pool.obj = created
	s.comp.registerPool(pool)
}

func (s *Server) handleSHMPool(r request, obj *wlObject) {
	pool, _ := obj.impl.(*shmPool)
	if pool == nil {
		return
	}
	switch r.opcode {
	case opSHMPoolDestroy:
		s.comp.unregisterPool(pool)
		r.client.deleteObject(obj.id)
	case opSHMPoolCreateBuffer:
		b, err := newWLBuffer(nil, pool,
			int(int32(r.args[1].u)), int(int32(r.args[2].u)),
			int(int32(r.args[3].u)), int(int32(r.args[4].u)), r.args[5].u)
		if err != nil {
			r.client.protocolError(obj, protoErrInvalidArgument, err.Error())
			return
		}
		created, ok := r.client.createObject(r.args[0].u, ifaceBuffer, 1, b)
		if !ok {
			r.client.protocolError(obj, protoErrInvalidObject, "duplicate buffer id")
			return
		}
		b.obj = created
	case opSHMPoolResize:
		// A pool mapping is fixed at creation time; clients that grow a pool
		// simply create a new one in practice.
	}
}

func (s *Server) handleBuffer(r request, obj *wlObject) {
	if r.opcode != opBufferDestroy {
		return
	}
	r.client.deleteObject(obj.id)
}

func (s *Server) handleWMBase(r request, obj *wlObject) {
	switch r.opcode {
	case opWMBaseDestroy:
		r.client.deleteObject(obj.id)
	case opWMBaseCreatePositioner:
		r.client.createObject(r.args[0].u, ifaceXDGPositioner, obj.version, nil)
	case opWMBaseGetXDGSurface:
		so := r.client.getObject(r.args[1].u)
		surf, _ := so.impl.(*surface)
		if surf == nil {
			r.client.protocolError(obj, protoErrInvalidArgument, "get_xdg_surface on non-surface")
			return
		}
		xdg := &xdgSurface{surface: surf}
		created, ok := r.client.createObject(r.args[0].u, ifaceXDGSurface, obj.version, xdg)
		if !ok {
			r.client.protocolError(obj, protoErrInvalidObject, "duplicate xdg_surface id")
			return
		}
		xdg.obj = created
		surf.xdgSurface = created
	case opWMBasePong:
		// Keep-alive reply to xdg_wm_base.ping; nothing to do.
	}
}

func (s *Server) handlePositioner(r request, obj *wlObject) {
	if r.opcode == opPositionerDestroy {
		r.client.deleteObject(obj.id)
	}
	// All other positioner requests only influence popup placement, which is
	// not yet supported by the view stack.
}

func (s *Server) handleXDGSurface(r request, obj *wlObject) {
	xdg, _ := obj.impl.(*xdgSurface)
	if xdg == nil {
		return
	}
	switch r.opcode {
	case opXDGSurfaceDestroy:
		if xdg.obj != nil {
			r.client.deleteObject(xdg.obj.id)
		}
		s.comp.onSurfaceDestroy(xdg.surface)
	case opXDGSurfaceGetToplevel:
		top := &xdgToplevel{xdg: xdg, surface: xdg.surface}
		created, ok := r.client.createObject(r.args[0].u, ifaceXDGToplevel, obj.version, top)
		if !ok {
			r.client.protocolError(obj, protoErrInvalidObject, "duplicate toplevel id")
			return
		}
		top.obj = created
		xdg.surface.setRole("toplevel")
		xdg.surface.xdgToplevel = created
		s.comp.onToplevelCreated(xdg.surface, created)
	case opXDGSurfaceGetPopup:
		pop := &xdgPopup{xdg: xdg}
		created, ok := r.client.createObject(r.args[0].u, ifaceXDGPopup, obj.version, pop)
		if !ok {
			r.client.protocolError(obj, protoErrInvalidObject, "duplicate popup id")
			return
		}
		pop.obj = created
		xdg.surface.setRole("popup")
	case opXDGSurfaceSetWindowGeometry:
		xdg.geometry = core.NewRect(int(int32(r.args[0].u)), int(int32(r.args[1].u)),
			int(int32(r.args[2].u)), int(int32(r.args[3].u)))
	case opXDGSurfaceAckConfigure:
		// Clients ack the configure serial we sent when the surface was
		// created; there is no further handshake work on our side.
	}
}

func (s *Server) handleXDGToplevel(r request, obj *wlObject) {
	top, _ := obj.impl.(*xdgToplevel)
	if top == nil {
		return
	}
	switch r.opcode {
	case opToplevelDestroy:
		r.client.deleteObject(obj.id)
		s.comp.onToplevelDestroy(obj)
	case opToplevelSetTitle:
		top.surface.setTitle(r.args[0].s)
		s.comp.onSurfaceMetadataChanged(top.surface)
	case opToplevelSetAppID:
		top.surface.setAppID(r.args[0].s)
		s.comp.onSurfaceMetadataChanged(top.surface)
	case opToplevelSetMaximized, opToplevelUnsetMaximized,
		opToplevelSetFullscreen, opToplevelUnsetFullscreen,
		opToplevelSetMinimized:
		s.comp.onToplevelStateChanged(obj, r.opcode)
	}
}

func (s *Server) handlePopup(r request, obj *wlObject) {
	if r.opcode == opPopupDestroy {
		r.client.deleteObject(obj.id)
	}
}

func (s *Server) handleSeat(r request, obj *wlObject) {
	var iface string
	var impl any
	switch r.opcode {
	case opSeatGetPointer:
		iface, impl = ifacePointer, &pointerObject{}
	case opSeatGetKeyboard:
		iface, impl = ifaceKeyboard, &keyboardObject{}
	case opSeatGetTouch:
		iface, impl = ifaceTouch, &touchObject{}
	case opSeatRelease:
		r.client.deleteObject(obj.id)
		return
	default:
		return
	}
	created, ok := r.client.createObject(r.args[0].u, iface, obj.version, impl)
	if !ok {
		r.client.protocolError(obj, protoErrInvalidObject, "duplicate device id")
		return
	}
	switch iface {
	case ifacePointer:
		r.client.pointer = created
		impl.(*pointerObject).obj = created
		s.comp.onPointerCreated(r.client, created)
	case ifaceKeyboard:
		r.client.keyboard = created
		impl.(*keyboardObject).obj = created
		s.comp.onKeyboardCreated(r.client, created)
	case ifaceTouch:
		r.client.touch = created
		impl.(*touchObject).obj = created
	}
}

func (s *Server) handlePointer(r request, obj *wlObject) {
	po, _ := obj.impl.(*pointerObject)
	if po == nil {
		return
	}
	switch r.opcode {
	case opPointerSetCursor:
		id := r.args[1].u
		if id == 0 {
			po.cursor = nil
			return
		}
		so := r.client.getObject(id)
		surf, _ := so.impl.(*surface)
		if surf != nil {
			po.cursor = surf.Buffer()
			po.hotspot = core.Point{X: int(int32(r.args[2].u)), Y: int(int32(r.args[3].u))}
		}
	case opPointerRelease:
		r.client.deleteObject(obj.id)
		if r.client.pointer == obj {
			r.client.pointer = nil
		}
	}
}

func (s *Server) handleRelease(r request, obj *wlObject) {
	if r.opcode == 0 {
		r.client.deleteObject(obj.id)
	}
}

func (s *Server) handleSubcompositor(r request, obj *wlObject) {
	switch r.opcode {
	case opSubDestroy:
		r.client.deleteObject(obj.id)
	case opSubGetSubsurface:
		created, ok := r.client.createObject(r.args[0].u, ifaceSubsurface, obj.version, &subsurfaceObject{})
		if !ok {
			r.client.protocolError(obj, protoErrInvalidObject, "duplicate subsurface id")
			return
		}
		created.impl.(*subsurfaceObject).obj = created
	default:
	}
}

func (s *Server) handleSubsurface(r request, obj *wlObject) {
	switch r.opcode {
	case opSubsurfaceDestroy:
		r.client.deleteObject(obj.id)
	default:
		// set_position / place_above / place_below / set_sync / set_desync
		// are accepted without changing the current simple stacking order.
	}
}

func (s *Server) handleDDM(r request, obj *wlObject) {
	switch r.opcode {
	case opDDMCreateDataSource:
		r.client.createObject(r.args[0].u, ifaceDataSource, obj.version, nil)
	case opDDMGetDataDevice:
		r.client.createObject(r.args[0].u, ifaceDataDevice, obj.version, nil)
	}
}

// sendOutputGeometry publishes the single virtual output to a client.
func (s *Server) sendOutputGeometry(c *client, obj *wlObject) {
	size := s.renderer.Screen()
	c.send(obj, evOutputGeometry,
		ival(0), ival(0),
		ival(304), ival(190), // ~10" at 30 px/cm
		ival(0), sval("lumen"), sval("virtual"), ival(0))
	c.send(obj, evOutputMode, uval(1),
		ival(int32(size.W)), ival(int32(size.H)), ival(60000))
	c.send(obj, evOutputScale, ival(1))
	// Name and description are v4/v5 events; the global is advertised as v3
	// so they are intentionally omitted to keep strict clients happy.
	c.send(obj, evOutputDone)
}
