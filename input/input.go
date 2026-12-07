// Package input discovers Linux evdev devices (keyboards, mice, touchpads,
// touchscreens) and merges their raw events into the dependency-free
// core.Event stream consumed by the compositor.
//
// Only the Go standard library is used: device discovery happens through
// /dev/input/event*, capabilities and grabs are queried with ioctl(2) via
// syscall, and no cgo or third-party packages are required.
package input

import (
	"path/filepath"
	"sync"

	"lumen/core"
)

// eventBufferSize is the capacity of the merged event channel. A buffered
// channel keeps slow consumers from stalling device readers under bursts.
const eventBufferSize = 256

// Manager owns every discovered evdev device and implements core.Source.
// It is safe for concurrent use by multiple goroutines.
type Manager struct {
	devices   []*device
	events    chan core.Event
	done      chan struct{}
	closeOnce sync.Once
	wg        sync.WaitGroup

	pointer  *pointerState
	keyboard *keyboardState
}

// Compile-time guarantee that Manager satisfies the shared source interface.
var _ core.Source = (*Manager)(nil)

// New opens all readable /dev/input/event* nodes and starts one reader
// goroutine per device. A missing or empty /dev/input directory is not an
// error: the returned Manager simply produces no events (headless mode).
func New() (*Manager, error) {
	m := &Manager{
		events:   make(chan core.Event, eventBufferSize),
		done:     make(chan struct{}),
		pointer:  newPointerState(detectScreenSize()),
		keyboard: newKeyboardState(),
	}

	paths, err := filepath.Glob("/dev/input/event*")
	if err != nil {
		return nil, err
	}
	for _, path := range paths {
		d, err := openDevice(path, m)
		if err != nil {
			continue
		}
		m.devices = append(m.devices, d)
		m.wg.Add(1)
		go d.run()
	}
	return m, nil
}

// Events returns the merged stream of events from all input devices.
func (m *Manager) Events() <-chan core.Event { return m.events }

// SetScreenSize maps absolute pointer axes to the renderer's output instead
// of the fbdev virtual size discovered at startup.
func (m *Manager) SetScreenSize(w, h int) { m.pointer.setScreenSize(w, h) }

// Devices lists the evdev nodes that were opened, useful for diagnosing
// missing mice on virtual machines. The first name is the device name, the
// second is its /dev/input path.
func (m *Manager) Devices() [][2]string {
	out := make([][2]string, 0, len(m.devices))
	for _, d := range m.devices {
		out = append(out, [2]string{d.name, d.path})
	}
	return out
}

// Name identifies this input source.
func (m *Manager) Name() string { return "evdev" }

// Close stops the device readers and releases every opened device node.
// It is idempotent; after Close returns, the Events channel is closed.
func (m *Manager) Close() error {
	m.closeOnce.Do(func() {
		close(m.done)
		for _, d := range m.devices {
			d.close()
		}
		m.wg.Wait()
		close(m.events)
	})
	return nil
}

// emit sends an event unless the manager has been closed. It never blocks a
// device reader indefinitely when the consumer has gone away.
func (m *Manager) emit(e core.Event) {
	select {
	case m.events <- e:
	case <-m.done:
	}
}
