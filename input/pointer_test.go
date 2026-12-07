package input

import "testing"

func TestSetScreenSize(t *testing.T) {
	p := newPointerState(1920, 1080)
	p.setScreenSize(800, 600)
	if p.w != 800 || p.h != 600 {
		t.Fatalf("screen = %dx%d, want 800x600", p.w, p.h)
	}
	if p.x > 799 || p.y > 599 {
		t.Fatalf("pointer out of new bounds: %d,%d", p.x, p.y)
	}

	// Absolute axes must map to the new output, not the old default.
	e := p.moveAbsX(32767, inputAbsInfo{Minimum: 0, Maximum: 32767}, 0)
	if e.Pointer.X != 799 {
		t.Fatalf("abs X = %d, want 799", e.Pointer.X)
	}
	e = p.moveAbsY(0, inputAbsInfo{Minimum: 0, Maximum: 32767}, 0)
	if e.Pointer.Y != 0 {
		t.Fatalf("abs Y = %d, want 0", e.Pointer.Y)
	}
}

func TestNormalizeAbs(t *testing.T) {
	info := inputAbsInfo{Minimum: 100, Maximum: 1100}
	if got := normalizeAbs(100, info, 1280); got != 0 {
		t.Fatalf("min = %d", got)
	}
	if got := normalizeAbs(1100, info, 1280); got != 1279 {
		t.Fatalf("max = %d", got)
	}
	if got := normalizeAbs(600, info, 1280); got != 639 && got != 640 {
		t.Fatalf("mid = %d", got)
	}
}
