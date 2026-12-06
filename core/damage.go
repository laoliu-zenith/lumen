package core

// Damage tracks the region of the output that needs repainting. Rectangles
// are clipped to bounds and merged when they overlap or touch, so a stream
// of small invalidations stays cheap to process.
type Damage struct {
	rects  []Rect
	bounds Rect
}

// NewDamage creates a damage tracker clipped to bounds.
func NewDamage(bounds Rect) *Damage { return &Damage{bounds: bounds} }

// Add records a dirty rectangle.
func (d *Damage) Add(r Rect) {
	if d == nil {
		return
	}
	r = r.Intersect(d.bounds)
	if r.IsEmpty() {
		return
	}
	for i := 0; i < len(d.rects); {
		if d.rects[i].Intersects(r) || touches(d.rects[i], r) {
			r = r.Union(d.rects[i])
			d.rects = append(d.rects[:i], d.rects[i+1:]...)
			i = 0
			continue
		}
		i++
	}
	d.rects = append(d.rects, r)
}

// touches reports whether two rectangles share an edge (but do not overlap).
func touches(a, b Rect) bool {
	return (a.Right() == b.X || b.Right() == a.X) && a.Y < b.Bottom() && b.Y < a.Bottom() ||
		(a.Bottom() == b.Y || b.Bottom() == a.Y) && a.X < b.Right() && b.X < a.Right()
}

// Rects returns the current dirty rectangles.
func (d *Damage) Rects() []Rect {
	if d == nil {
		return nil
	}
	return d.rects
}

// Empty reports whether nothing is dirty.
func (d *Damage) Empty() bool { return d == nil || len(d.rects) == 0 }

// Clear resets the tracker.
func (d *Damage) Clear() { d.rects = d.rects[:0] }

// All marks the entire output dirty.
func (d *Damage) All() {
	d.Clear()
	if !d.bounds.IsEmpty() {
		d.rects = append(d.rects, d.bounds)
	}
}

// Bounds is the clipping rectangle.
func (d *Damage) Bounds() Rect { return d.bounds }

// SetBounds updates the clipping rectangle and drops stale rects.
func (d *Damage) SetBounds(b Rect) {
	d.bounds = b
	var kept []Rect
	for _, r := range d.rects {
		if nr := r.Intersect(b); !nr.IsEmpty() {
			kept = append(kept, nr)
		}
	}
	d.rects = kept
}
