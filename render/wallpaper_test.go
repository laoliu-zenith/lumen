package render

import (
	"testing"

	"lumen/core"
)

func TestWallpaper(t *testing.T) {
	sz := core.Size{W: 80, H: 60}
	b := Wallpaper(sz, core.Accent)
	if b.Width != sz.W || b.Height != sz.H {
		t.Fatalf("wallpaper size = %dx%d, want %dx%d", b.Width, b.Height, sz.W, sz.H)
	}
	if Wallpaper(sz, core.Accent) != b {
		t.Fatal("wallpaper should be cached")
	}
	if Wallpaper(core.Size{W: 81, H: 60}, core.Accent) == b {
		t.Fatal("different size must regenerate the wallpaper")
	}
	top, bottom := b.Pixel(0, 1), b.Pixel(0, sz.H-2)
	if top == bottom {
		t.Fatal("wallpaper should be a gradient, not a flat color")
	}
	if got := b.Pixel(-1, -1); got != core.Transparent {
		t.Fatalf("out-of-bounds pixel = %v", got)
	}
}
