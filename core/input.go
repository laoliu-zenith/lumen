package core

// EventKind distinguishes the input event payloads.
type EventKind uint8

const (
	EventKey EventKind = iota
	EventPointerMotion
	EventPointerButton
	EventPointerScroll
	EventTouch
)

// KeyState is the press/release state of a key or button.
type KeyState uint8

const (
	KeyReleased KeyState = iota
	KeyPressed
)

// Modifier bitmask, compatible with the Wayland wl_keyboard modifier encoding.
const (
	ModShift   uint32 = 1 << 0
	ModCaps    uint32 = 1 << 1
	ModControl uint32 = 1 << 2
	ModAlt     uint32 = 1 << 3
	ModSuper   uint32 = 1 << 4
)

// KeyEvent carries a keyboard event. Code is the evdev keycode; Key is the
// translated XKB-style keysym; Text is the UTF-8 result of the current keymap.
type KeyEvent struct {
	Code  uint32
	Key   uint32
	State KeyState
	Text  string
	Mods  uint32
}

// PointerEvent carries pointer motion, button and scroll events.
type PointerEvent struct {
	X, Y       int
	DX, DY     int
	Button     uint32 // evdev button code (BTN_LEFT=0x110, BTN_RIGHT=0x111, ...)
	State      KeyState
	AxisX      float64
	AxisY      float64
	AxisSteps  int
}

// TouchEvent carries a single contact point.
type TouchEvent struct {
	ID    int32
	X, Y  int
	State KeyState
}

// Event is the tagged union delivered to the shell.
type Event struct {
	Kind    EventKind
	TimeNS  uint64
	Key     KeyEvent
	Pointer PointerEvent
	Touch   TouchEvent
}

// Sink consumes input events. Returning true means the event was handled.
type Sink interface {
	HandleEvent(e Event) bool
}

// Source is an input device that produces events.
type Source interface {
	Events() <-chan Event
	Name() string
	Close() error
}
