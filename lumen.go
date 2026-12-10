// Package lumen is the public entry point of the compositor. The desktop
// module (gone-desktop) depends on this package; all compositor internals
// (protocol, rendering, input) stay behind it.
package lumen

import (
	"sync"

	"lumen/core"
	"lumen/input"
	"lumen/render"
	"lumen/wayland"
)

// Options configures a compositor instance.
type Options struct {
	// PreferGPU selects the DRM/KMS backend when available. If it fails,
	// the compositor automatically falls back to fbdev, then to an
	// in-memory framebuffer.
	PreferGPU bool
	// Socket overrides the Wayland socket name. Empty means wayland-0.
	Socket string
	// Headless skips input device grabbing (useful for tests).
	Headless bool
}

// eventHub fans a single input stream out to multiple subscribers. The
// compositor routes events to clients; the desktop shell and session need
// the same events without stealing them from the compositor.
type eventHub struct {
	in   <-chan core.Event
	mu   sync.Mutex
	subs []chan core.Event
	done chan struct{}
	once sync.Once
}

func newEventHub(in <-chan core.Event) *eventHub {
	return &eventHub{in: in, done: make(chan struct{})}
}

func (h *eventHub) run() {
	for {
		select {
		case e, ok := <-h.in:
			if !ok {
				h.closeSubs()
				return
			}
			h.mu.Lock()
			for _, ch := range h.subs {
				select {
				case ch <- e:
				default: // slow subscriber: drop rather than stall input
				}
			}
			h.mu.Unlock()
		case <-h.done:
			h.closeSubs()
			return
		}
	}
}

func (h *eventHub) closeSubs() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, ch := range h.subs {
		close(ch)
	}
	h.subs = nil
}

// subscribe registers a new buffered subscriber. Subscribers created after
// the hub has stopped are closed immediately.
func (h *eventHub) subscribe() <-chan core.Event {
	ch := make(chan core.Event, 256)
	h.mu.Lock()
	select {
	case <-h.done:
		close(ch)
	default:
		h.subs = append(h.subs, ch)
	}
	h.mu.Unlock()
	return ch
}

func (h *eventHub) stop() {
	h.once.Do(func() { close(h.done) })
}

// Compositor owns the renderer, input devices and Wayland server.
type Compositor struct {
	renderer core.Renderer
	input    *input.Manager
	server   *wayland.Server
	hub      *eventHub
}

// mergeEvents combines two input streams into one for the event hub.
func mergeEvents(a, b <-chan core.Event, done <-chan struct{}) <-chan core.Event {
	out := make(chan core.Event, 256)
	go func() {
		for a != nil || b != nil {
			select {
			case e, ok := <-a:
				if !ok {
					a = nil
					continue
				}
				out <- e
			case e, ok := <-b:
				if !ok {
					b = nil
					continue
				}
				out <- e
			case <-done:
				return
			}
		}
		close(out)
	}()
	return out
}

// New creates a compositor. It does not start serving until Start is called.
func New(opts Options) (*Compositor, error) {
	r, err := render.New(opts.PreferGPU)
	if err != nil {
		return nil, err
	}
	im, err := input.New()
	if err != nil {
		r.Close()
		return nil, err
	}
	// Absolute devices (tablets, touchscreens) report coordinates in their
	// own range; map them to the renderer's actual output, not fb0's virtual
	// size which may differ or be absent.
	sz := r.Screen()
	im.SetScreenSize(sz.W, sz.H)
	inputs := im.Events()
	done := make(chan struct{})
	// The X11 renderer is also an input source: pointer and key events from
	// the forwarded X server must reach the compositor just like evdev ones.
	if xr, ok := r.(interface{ Events() <-chan core.Event }); ok {
		inputs = mergeEvents(inputs, xr.Events(), done)
	}
	hub := newEventHub(inputs)
	hub.done = done
	go hub.run()

	srv, err := wayland.New(r, hub.subscribe(), opts.Socket)
	if err != nil {
		hub.stop()
		im.Close()
		r.Close()
		return nil, err
	}
	return &Compositor{renderer: r, input: im, server: srv, hub: hub}, nil
}

// Core returns the compositor interface the desktop shell draws against.
func (c *Compositor) Core() core.Compositor { return c.server.Compositor() }

// Server exposes the Wayland server for shell-layer wiring.
func (c *Compositor) Server() *wayland.Server { return c.server }

// Events returns a new subscriber to the merged input event stream. Each
// call yields an independent channel; closing the compositor closes it.
func (c *Compositor) Events() <-chan core.Event { return c.hub.subscribe() }

// InputDevices lists the evdev devices that were opened, for diagnostics.
func (c *Compositor) InputDevices() [][2]string { return c.input.Devices() }

// Renderer returns the active renderer.
func (c *Compositor) Renderer() core.Renderer { return c.renderer }

// Start runs the compositor event loop. It blocks until Close is called.
func (c *Compositor) Start() error { return c.server.Start() }

// Close releases all resources.
func (c *Compositor) Close() error {
	c.server.Close()
	c.hub.stop()
	c.input.Close()
	return c.renderer.Close()
}
