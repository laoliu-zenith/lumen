package render

import (
	"testing"

	"lumen/core"
)

func TestFontCoverage(t *testing.T) {
	count := 0
	for ch := byte(0x20); ch <= 0x7E; ch++ {
		count++
		lit := false
		for _, row := range fontBits[ch] {
			if row != 0 {
				lit = true
				break
			}
		}
		if ch == ' ' {
			if lit {
				t.Error("space glyph should be blank")
			}
			continue
		}
		if !lit {
			t.Errorf("glyph %q has no lit pixels", ch)
		}
	}
	if count != 95 {
		t.Fatalf("covered %d glyphs, want 95", count)
	}
	// Anything outside the printable ASCII range falls back to '?'.
	if fontBits[0x7F] != fontBits['?'] {
		t.Error("unexpected fallback glyph")
	}
}

func TestDrawTextBasic(t *testing.T) {
	buf := core.NewBuffer(8, 8, core.FormatARGB8888)
	DrawText(buf, 0, 0, "A", core.White, 1)
	// 'A' row 0 is ".###." and row 3 is "#####".
	if got := buf.Pixel(1, 0); got != core.White {
		t.Errorf("(1,0) = %v, want white", got)
	}
	if got := buf.Pixel(0, 0); got != core.Transparent {
		t.Errorf("(0,0) = %v, want transparent", got)
	}
	if got := buf.Pixel(0, 3); got != core.White {
		t.Errorf("(0,3) = %v, want white", got)
	}
	if got := buf.Pixel(4, 0); got != core.Transparent {
		t.Errorf("(4,0) = %v, want transparent", got)
	}
}

func TestDrawTextScale(t *testing.T) {
	buf := core.NewBuffer(16, 16, core.FormatARGB8888)
	DrawText(buf, 0, 0, "1", core.White, 2)
	// '1' row 0 is "..#..", so font pixel (2,0) becomes a 2x2 block at (4,0).
	for _, p := range []core.Point{
		{X: 4, Y: 0}, {X: 5, Y: 0}, {X: 4, Y: 1}, {X: 5, Y: 1},
	} {
		if got := buf.Pixel(p.X, p.Y); got != core.White {
			t.Errorf("%v = %v, want white", p, got)
		}
	}
	if got := buf.Pixel(0, 0); got != core.Transparent {
		t.Errorf("(0,0) = %v, want transparent", got)
	}

	buf.Clear(core.Transparent)
	DrawText(buf, 0, 0, "A", core.White, 0) // scale <= 0 behaves as 1
	if got := buf.Pixel(1, 0); got != core.White {
		t.Errorf("scale 0: (1,0) = %v, want white", got)
	}
}

func TestDrawTextAdvance(t *testing.T) {
	buf := core.NewBuffer(16, 8, core.FormatARGB8888)
	DrawText(buf, 0, 0, "AB", core.White, 1)
	// 'B' row 3 is "####.", drawn eight pixels to the right of 'A'.
	if got := buf.Pixel(8, 3); got != core.White {
		t.Errorf("(8,3) = %v, want white", got)
	}
	if got := buf.Pixel(7, 3); got.A != 0 {
		t.Errorf("gap between glyphs at (7,3) = %v, want transparent", got)
	}
}

func TestDrawTextAlphaBlends(t *testing.T) {
	buf := core.NewBuffer(8, 8, core.FormatARGB8888)
	buf.Clear(core.White)
	src := core.RGBA(255, 0, 0, 128)
	DrawText(buf, 0, 0, "A", src, 1)
	want := core.Blend(core.White, src)
	if got := buf.Pixel(1, 0); got != want {
		t.Errorf("(1,0) = %v, want %v", got, want)
	}
}

func TestDrawTextOutOfBounds(t *testing.T) {
	DrawText(nil, 0, 0, "A", core.White, 1)
	buf := core.NewBuffer(4, 4, core.FormatXRGB8888)
	DrawText(buf, -3, -3, "AB", core.White, 2)
	DrawText(buf, 3, 3, "AB", core.White, 2)
	// XRGB8888 text must still be opaque.
	if got := buf.Pixel(buf.Width-1, buf.Height-1); got.A != 255 {
		t.Errorf("XRGB8888 alpha = %d, want 255", got.A)
	}
}
