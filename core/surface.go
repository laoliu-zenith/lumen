package core

// Surface is the compositor-side view of a client buffer (an xdg_surface,
// in Wayland terms). Implementations live in the wayland package.
type Surface interface {
	// ID is a unique identifier for the surface.
	ID() uint64
	// Title and AppID drive window lists and the panel.
	Title() string
	AppID() string
	// Size is the buffer size in pixels.
	Size() Size
	// Buffer returns the most recently attached buffer, possibly nil.
	Buffer() *Buffer
	// Damage is the region of the buffer changed since last frame.
	Damage() []Rect
	// AcceptsInput reports whether (x,y), in surface-local coordinates,
	// belongs to an interactive part of the surface.
	AcceptsInput(x, y int) bool
	// Role identifies the surface role: "toplevel", "popup", "panel", etc.
	Role() string
}

// View places a Surface on an output.
type View struct {
	Surface   Surface
	X, Y      int
	Workspace int
	Minimized bool
	Maximized bool
	Fullscreen bool
}

// Rect returns the view's on-screen rectangle.
func (v *View) Rect() Rect {
	if v == nil || v.Surface == nil {
		return Rect{}
	}
	s := v.Surface.Size()
	return Rect{v.X, v.Y, s.W, s.H}
}

// Compositor is the small interface the shell needs from the compositor.
// Keeping it here avoids a shell -> wayland dependency.
type Compositor interface {
	// Renderer returns the active output renderer.
	Renderer() Renderer
	// Screen returns the output size.
	Screen() Size
	// Views returns the current stack, bottom first.
	Views() []*View
	// Active returns the focused view, if any.
	Active() *View
	// Activate focuses a view.
	Activate(v *View)
	// CloseView asks a view to close.
	CloseView(v *View)
	// SetWorkspace switches the visible workspace.
	SetWorkspace(index int)
	// Workspace returns the visible workspace index.
	Workspace() int
	// Damage marks a screen region dirty.
	Damage(r Rect)
	// Quit stops the compositor main loop.
	Quit()
}
