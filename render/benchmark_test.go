package render

import (
	"testing"

	"lumen/core"
)

func BenchmarkLargeBlend(b *testing.B) {
	f := newFramebuffer(1280, 720)
	src := core.NewBuffer(1280, 720, core.FormatARGB8888)
	for i := range src.Data {
		src.Data[i] = 0x80
	}
	r := core.Rect{X: 0, Y: 0, W: 1280, H: 720}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		f.drawBuffer(r, src, 200)
	}
}

func BenchmarkLargeFill(b *testing.B) {
	f := newFramebuffer(1280, 720)
	r := core.Rect{X: 0, Y: 0, W: 1280, H: 720}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		f.fillRect(r, core.Color{R: 10, G: 20, B: 30, A: 255})
	}
}

func BenchmarkLargeCopy(b *testing.B) {
	f := newFramebuffer(1280, 720)
	src := core.NewBuffer(1280, 720, core.FormatXRGB8888)
	r := core.Rect{X: 0, Y: 0, W: 1280, H: 720}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		f.drawBuffer(r, src, 255)
	}
}
