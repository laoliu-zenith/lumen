package render

import (
	"testing"

	"lumen/core"
)

func maskInk(m *glyphMask) int {
	if m == nil {
		return 0
	}
	n := 0
	for _, a := range m.alpha {
		if a > 0 {
			n++
		}
	}
	return n
}

// TestFontCoverage verifies that the embedded cmap covers every printable
// ASCII rune (and that the space advances without painting anything).
func TestFontCoverage(t *testing.T) {
	count := 0
	for r := rune(0x20); r <= 0x7e; r++ {
		count++
		if vectorFont != nil {
			if vectorFont.glyphIndex(r) == 0 {
				t.Errorf("rune %q missing from cmap", r)
			}
			continue
		}
		// If the embedded font failed to parse, the bitmap font must cover it.
		if fontBits[byte(r)] == fontBits['?'] && r != '?' {
			t.Errorf("rune %q missing from bitmap fallback", r)
		}
	}
	if count != 95 {
		t.Fatalf("covered %d glyphs, want 95", count)
	}
	if got := maskInk(glyphMaskFor(' ', 12)); got != 0 {
		t.Errorf("space has %d ink pixels, want 0", got)
	}
	if vectorFont != nil && vectorFont.glyphIndex(0x7f) != 0 {
		t.Error("unexpected DEL coverage")
	}
}

// TestDrawTextGlyph checks that outlines actually rasterize, including a
// Latin-1 composite glyph and a symbol outside ASCII.
func TestDrawTextGlyph(t *testing.T) {
	for _, r := range []rune{'A', 'g', 'é', '✓'} {
		buf := core.NewBuffer(64, 48, core.FormatARGB8888)
		DrawText(buf, 2, 2, string(r), core.White, 2)
		ink := 0
		for y := 0; y < buf.Height; y++ {
			for x := 0; x < buf.Width; x++ {
				if buf.Pixel(x, y).A > 0 {
					ink++
				}
			}
		}
		if ink == 0 {
			t.Errorf("glyph %q rendered nothing", r)
		}
	}
}

func TestDrawTextAlphaBlends(t *testing.T) {
	buf := core.NewBuffer(64, 48, core.FormatARGB8888)
	buf.Clear(core.White)
	src := core.RGBA(255, 0, 0, 128)
	DrawText(buf, 2, 2, "H", src, 2)
	want := core.Blend(core.White, src)
	found := false
	for y := 0; y < buf.Height; y++ {
		for x := 0; x < buf.Width; x++ {
			if buf.Pixel(x, y) == want {
				found = true
			}
		}
	}
	if !found {
		t.Error("no fully covered pixel with the expected source-over blend")
	}
	// Partially covered pixels must be a mix, not the raw source color.
	for y := 0; y < buf.Height; y++ {
		for x := 0; x < buf.Width; x++ {
			if buf.Pixel(x, y) == core.White {
				continue
			}
			if got := buf.Pixel(x, y); got != want && got.A != 255 {
				t.Fatalf("(%d,%d) = %v: expected an opaque blend over white", x, y, got)
			}
		}
	}
}

func TestDrawTextOutOfBounds(t *testing.T) {
	DrawText(nil, 0, 0, "A", core.White, 1)
	buf := core.NewBuffer(4, 4, core.FormatARGB8888)
	DrawText(buf, -3, -3, "AB", core.White, 2)
	DrawText(buf, 3, 3, "AB", core.White, 2)
	DrawText(buf, 0, 0, "AB", core.White, -5) // scale <= 0 behaves as 1
	// A 1x1 destination and a far-off origin must not panic either.
	DrawText(core.NewBuffer(1, 1, core.FormatARGB8888), 100, 100, "wide", core.White, 4)
}

func TestDrawTextXRGB8888Alpha(t *testing.T) {
	bg := core.RGB(10, 20, 30)
	buf := core.NewBuffer(64, 48, core.FormatXRGB8888)
	buf.Clear(bg)
	DrawText(buf, 2, 2, "AB", core.RGBA(255, 0, 0, 128), 2)
	changed := 0
	for y := 0; y < buf.Height; y++ {
		for x := 0; x < buf.Width; x++ {
			c := buf.Pixel(x, y)
			if c.A != 255 {
				t.Fatalf("(%d,%d) alpha = %d, want 255", x, y, c.A)
			}
			if c != bg {
				changed++
			}
		}
	}
	if changed == 0 {
		t.Error("XRGB8888 text did not change any pixels")
	}
}

func TestDrawTextScale(t *testing.T) {
	small := glyphMaskFor('m', 12)
	large := glyphMaskFor('m', 36)
	if small.width <= 0 || large.width <= 2*small.width {
		t.Errorf("scale 3 did not enlarge glyph: %d -> %d", small.width, large.width)
	}
	if small.height <= 0 || large.height <= 2*small.height {
		t.Errorf("scale 3 did not enlarge glyph height: %d -> %d", small.height, large.height)
	}
}

func TestProportionalAdvance(t *testing.T) {
	if got, want := TextWidth("i", 1), TextWidth("m", 1); got >= want {
		t.Errorf("i advance %d is not narrower than m advance %d", got, want)
	}
	if TextWidth("iiii", 1) >= TextWidth("mmmm", 1) {
		t.Error("four i's should be narrower than four m's")
	}
}

func TestTextWidthConsistency(t *testing.T) {
	if TextWidth("", 1) != 0 {
		t.Error("empty string should have zero width")
	}
	if got, want := TextWidth("AB", 2), 2*TextWidth("AB", 1); got != want {
		t.Errorf("TextWidth(AB,2) = %d, want %d", got, want)
	}
	if got, want := TextWidth("Hello", 1), TextWidth("Hel", 1)+TextWidth("lo", 1); got != want {
		t.Errorf("TextWidth is not additive: %d != %d", got, want)
	}
	if got, want := TextWidth("AB", 0), TextWidth("AB", 1); got != want {
		t.Errorf("scale 0 = %d, want %d", got, want)
	}
	// DrawText advances by exactly TextWidth, so splitting a string at any
	// rune boundary must produce identical pixels.
	buf1 := core.NewBuffer(96, 48, core.FormatARGB8888)
	buf2 := core.NewBuffer(96, 48, core.FormatARGB8888)
	DrawText(buf1, 3, 3, "Hello", core.White, 2)
	DrawText(buf2, 3, 3, "He", core.White, 2)
	DrawText(buf2, 3+TextWidth("He", 2), 3, "llo", core.White, 2)
	for y := 0; y < buf1.Height; y++ {
		for x := 0; x < buf1.Width; x++ {
			if buf1.Pixel(x, y) != buf2.Pixel(x, y) {
				t.Fatalf("split text differs at (%d,%d)", x, y)
			}
		}
	}
}

// TestBitmapFallback exercises the legacy 8x8 art directly and verifies that
// runes outside the cmap render as '?' rather than disappearing.
func TestBitmapFallback(t *testing.T) {
	m := renderBitmapGlyph('A', 12)
	if m.width != 8 || m.height != 8 || maskInk(m) == 0 {
		t.Errorf("bitmap fallback mask: %dx%d, ink %d", m.width, m.height, maskInk(m))
	}
	m2 := renderBitmapGlyph('A', 36)
	if m2.width != 24 || m2.height != 24 {
		t.Errorf("bitmap fallback at scale 3: %dx%d", m2.width, m2.height)
	}
	missing := rune(0x4e00) // not in the subset
	buf := core.NewBuffer(64, 48, core.FormatARGB8888)
	DrawText(buf, 2, 2, string(missing), core.White, 2)
	ink := 0
	for y := 0; y < buf.Height; y++ {
		for x := 0; x < buf.Width; x++ {
			if buf.Pixel(x, y).A > 0 {
				ink++
			}
		}
	}
	if ink == 0 {
		t.Error("missing rune rendered nothing")
	}
	// Unmapped runes use the bitmap '?' glyph, whose advance is 8*scale.
	if got, want := TextWidth(string(missing), 2), 16; got != want {
		t.Errorf("missing rune width %d, want %d", got, want)
	}
	if got, want := glyphMaskFor(missing, 12).alpha, renderBitmapGlyph('?', 12).alpha; len(got) != len(want) {
		t.Errorf("missing rune mask does not match bitmap '?'")
	} else {
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("missing rune mask differs from bitmap '?' at %d", i)
				break
			}
		}
	}
}
