// Package core holds the small, dependency-free types and interfaces that
// every gone-desktop component builds on. Keeping this package at the bottom
// of the dependency graph lets the compositor, renderer, input stack and
// shell be developed and tested independently.
package core

// Point is a position in surface/screen coordinates.
type Point struct {
	X, Y int
}

// Add returns p+o.
func (p Point) Add(o Point) Point { return Point{p.X + o.X, p.Y + o.Y} }

// Sub returns p-o.
func (p Point) Sub(o Point) Point { return Point{p.X - o.X, p.Y - o.Y} }

// Size is a width/height pair.
type Size struct {
	W, H int
}

// IsZero reports whether the size has no area.
func (s Size) IsZero() bool { return s.W <= 0 || s.H <= 0 }

// Rect is an axis-aligned rectangle. A rectangle with W<=0 or H<=0 is empty.
type Rect struct {
	X, Y, W, H int
}

// NewRect builds a rectangle from a position and size.
func NewRect(x, y, w, h int) Rect { return Rect{X: x, Y: y, W: w, H: h} }

// FromPoints builds the smallest rectangle containing both points.
func FromPoints(a, b Point) Rect {
	x, y := a.X, a.Y
	w, h := b.X-x, b.Y-y
	if w < 0 {
		x, w = b.X, -w
	}
	if h < 0 {
		y, h = b.Y, -h
	}
	return Rect{X: x, Y: y, W: w, H: h}
}

// Right and Bottom are the exclusive edges of the rectangle.
func (r Rect) Right() int  { return r.X + r.W }
func (r Rect) Bottom() int { return r.Y + r.H }

// IsEmpty reports whether the rectangle covers no pixels.
func (r Rect) IsEmpty() bool { return r.W <= 0 || r.H <= 0 }

// Contains reports whether p is inside the rectangle (exclusive right/bottom).
func (r Rect) Contains(p Point) bool {
	return !r.IsEmpty() && p.X >= r.X && p.X < r.Right() && p.Y >= r.Y && p.Y < r.Bottom()
}

// Intersects reports whether r and o share at least one pixel.
func (r Rect) Intersects(o Rect) bool {
	if r.IsEmpty() || o.IsEmpty() {
		return false
	}
	return r.X < o.Right() && o.X < r.Right() && r.Y < o.Bottom() && o.Y < r.Bottom()
}

// Intersect returns the overlap of r and o, or an empty rectangle.
func (r Rect) Intersect(o Rect) Rect {
	if !r.Intersects(o) {
		return Rect{}
	}
	x := max(r.X, o.X)
	y := max(r.Y, o.Y)
	return Rect{X: x, Y: y, W: min(r.Right(), o.Right()) - x, H: min(r.Bottom(), o.Bottom()) - y}
}

// Union returns the smallest rectangle containing r and o.
func (r Rect) Union(o Rect) Rect {
	if r.IsEmpty() {
		return o
	}
	if o.IsEmpty() {
		return r
	}
	x := min(r.X, o.X)
	y := min(r.Y, o.Y)
	return Rect{X: x, Y: y, W: max(r.Right(), o.Right()) - x, H: max(r.Bottom(), o.Bottom()) - y}
}

// Offset returns r shifted by (dx,dy).
func (r Rect) Offset(dx, dy int) Rect { return Rect{r.X + dx, r.Y + dy, r.W, r.H} }

// Shrink returns r inset by n on every side.
func (r Rect) Shrink(n int) Rect {
	return Rect{r.X + n, r.Y + n, r.W - 2*n, r.H - 2*n}
}

// Center returns the center point of r.
func (r Rect) Center() Point { return Point{r.X + r.W/2, r.Y + r.H/2} }

// ClampTo keeps r fully inside bounds.
func (r Rect) ClampTo(bounds Rect) Rect {
	r.X = max(r.X, bounds.X)
	r.Y = max(r.Y, bounds.Y)
	if r.Right() > bounds.Right() {
		r.W = bounds.Right() - r.X
	}
	if r.Bottom() > bounds.Bottom() {
		r.H = bounds.Bottom() - r.Y
	}
	if r.W < 0 {
		r.W = 0
	}
	if r.H < 0 {
		r.H = 0
	}
	return r
}
