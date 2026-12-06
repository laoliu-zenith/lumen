package core

import "testing"

func TestRectIntersect(t *testing.T) {
	a := NewRect(0, 0, 10, 10)
	b := NewRect(5, 5, 10, 10)
	got := a.Intersect(b)
	want := NewRect(5, 5, 5, 5)
	if got != want {
		t.Fatalf("Intersect = %+v, want %+v", got, want)
	}
	if !a.Intersects(b) || !b.Intersects(a) {
		t.Fatal("rectangles should intersect")
	}
	if a.Intersect(NewRect(20, 20, 1, 1)) != (Rect{}) {
		t.Fatal("disjoint rectangles should not intersect")
	}
}

func TestRectUnionAndClamp(t *testing.T) {
	a := NewRect(0, 0, 5, 5)
	b := NewRect(10, 10, 5, 5)
	if got := a.Union(b); got != (Rect{0, 0, 15, 15}) {
		t.Fatalf("Union = %+v", got)
	}
	if got := NewRect(-5, -5, 20, 20).ClampTo(NewRect(0, 0, 10, 10)); got != (Rect{0, 0, 10, 10}) {
		t.Fatalf("ClampTo = %+v", got)
	}
}

func TestBlend(t *testing.T) {
	dst := RGB(0, 0, 0)
	got := Blend(dst, RGBA(255, 255, 255, 128))
	if got.R != 128 || got.G != 128 || got.B != 128 {
		t.Fatalf("Blend = %+v, want ~128 grey", got)
	}
	if Blend(dst, Transparent) != dst {
		t.Fatal("transparent src must not change dst")
	}
	if Blend(dst, White) != White {
		t.Fatal("opaque src must replace dst")
	}
}

func TestBufferFillAndPixel(t *testing.T) {
	b := NewBuffer(4, 3, FormatARGB8888)
	if len(b.Data) != 4*3*4 || b.Stride != 16 {
		t.Fatalf("bad allocation: len=%d stride=%d", len(b.Data), b.Stride)
	}
	b.Fill(NewRect(1, 1, 2, 1), Red)
	if b.Pixel(0, 0) != Transparent || b.Pixel(1, 1) != Red || b.Pixel(2, 1) != Red || b.Pixel(3, 1) != Transparent {
		t.Fatalf("Fill produced unexpected pixels: %+v %+v", b.Pixel(0, 0), b.Pixel(3, 1))
	}
	b.SetPixel(-1, -1, Red) // must not panic
}

var Red = RGB(255, 0, 0)

func TestDamageMerge(t *testing.T) {
	d := NewDamage(NewRect(0, 0, 100, 100))
	d.Add(NewRect(0, 0, 10, 10))
	d.Add(NewRect(10, 0, 10, 10)) // touches -> should merge
	if len(d.Rects()) != 1 {
		t.Fatalf("touching rects should merge, got %d rects: %+v", len(d.Rects()), d.Rects())
	}
	d.Add(NewRect(50, 50, 10, 10))
	if len(d.Rects()) != 2 {
		t.Fatalf("want 2 rects, got %d", len(d.Rects()))
	}
	d.All()
	if len(d.Rects()) != 1 || d.Rects()[0] != (Rect{0, 0, 100, 100}) {
		t.Fatalf("All = %+v", d.Rects())
	}
}
