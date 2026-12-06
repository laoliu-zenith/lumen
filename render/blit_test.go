package render

import (
	"testing"
	"unsafe"

	"lumen/core"
)

var (
	testRed  = core.RGB(255, 0, 0)
	testBlue = core.RGB(0, 0, 255)
)

// The DRM ioctl request number encodes the argument size. A mismatch between
// the Go struct and the kernel UAPI struct makes the kernel reject the ioctl,
// so pin both the sizes and the resulting request numbers here.
func TestDRMUAPILayout(t *testing.T) {
	sizes := []struct {
		name string
		got  uintptr
		want uintptr
	}{
		{"drm_mode_modeinfo", unsafe.Sizeof(drmModeModeinfo{}), 68},
		{"drm_mode_card_res", unsafe.Sizeof(drmModeCardRes{}), 64},
		{"drm_mode_crtc", unsafe.Sizeof(drmModeCrtc{}), 104},
		{"drm_mode_get_encoder", unsafe.Sizeof(drmModeGetEncoder{}), 20},
		{"drm_mode_get_connector", unsafe.Sizeof(drmModeGetConnector{}), 80},
		{"drm_mode_fb_cmd", unsafe.Sizeof(drmModeFbCmd{}), 28},
		{"drm_mode_crtc_page_flip", unsafe.Sizeof(drmModeCrtcPageFlip{}), 24},
		{"drm_mode_create_dumb", unsafe.Sizeof(drmModeCreateDumb{}), 32},
		{"drm_mode_map_dumb", unsafe.Sizeof(drmModeMapDumb{}), 16},
		{"drm_mode_destroy_dumb", unsafe.Sizeof(drmModeDestroyDumb{}), 4},
		{"drm_event_vblank", unsafe.Sizeof(drmEventVblank{}), 32},
	}
	for _, s := range sizes {
		if s.got != s.want {
			t.Errorf("sizeof(%s) = %d, want %d", s.name, s.got, s.want)
		}
	}

	ioctls := []struct {
		name string
		got  uintptr
		want uintptr
	}{
		{"GET_RESOURCES", ioctlGetResources, 0xC04064A0},
		{"GETCRTC", ioctlGetCRTC, 0xC06864A1},
		{"SETCRTC", ioctlSetCRTC, 0xC06864A2},
		{"GET_ENCODER", ioctlGetEncoder, 0xC01464A6},
		{"GET_CONNECTOR", ioctlGetConnector, 0xC05064A7},
		{"ADDFB", ioctlAddFB, 0xC01C64AE},
		{"RMFB", ioctlRmFB, 0xC00464AF},
		{"PAGE_FLIP", ioctlPageFlip, 0xC01864B0},
		{"CREATE_DUMB", ioctlCreateDumb, 0xC02064B2},
		{"MAP_DUMB", ioctlMapDumb, 0xC01064B3},
		{"DESTROY_DUMB", ioctlDestroyDumb, 0xC00464B4},
	}
	for _, io := range ioctls {
		if io.got != io.want {
			t.Errorf("ioctl %s = %#x, want %#x", io.name, io.got, io.want)
		}
	}

	if fbioGetVscreeninfo != 0x4600 || fbioGetFscreeninfo != 0x4602 {
		t.Fatal("unexpected fbdev ioctl numbers")
	}
}

func TestFillRectOpaqueAndClipping(t *testing.T) {
	f := newFramebuffer(4, 4)
	f.fillRect(core.Rect{X: 1, Y: 1, W: 2, H: 2}, testRed)
	if got := colorAt(f.data[1*f.stride+1*4:]); got != testRed {
		t.Errorf("(1,1) = %v, want %v", got, testRed)
	}
	if got := colorAt(f.data[2*f.stride+2*4:]); got != testRed {
		t.Errorf("(2,2) = %v, want %v", got, testRed)
	}
	if got := colorAt(f.data[0:]); got != core.Transparent {
		t.Errorf("(0,0) = %v, want transparent", got)
	}
	// A rectangle extending past the edge is clipped, not wrapped.
	f.fillRect(core.Rect{X: 3, Y: 3, W: 5, H: 5}, testBlue)
	if got := colorAt(f.data[3*f.stride+3*4:]); got != testBlue {
		t.Errorf("(3,3) = %v, want blue", got)
	}
	if got := colorAt(f.data[3*f.stride+0:]); got != core.Transparent {
		t.Errorf("(0,3) = %v, want transparent", got)
	}
}

func TestFillRectAlphaBlends(t *testing.T) {
	f := newFramebuffer(2, 2)
	f.fillRect(f.rect(), core.White)
	src := core.RGBA(255, 0, 0, 128)
	f.fillRect(core.Rect{X: 0, Y: 0, W: 1, H: 1}, src)
	want := core.Blend(core.White, src)
	if got := colorAt(f.data); got != want {
		t.Errorf("blended pixel = %v, want %v", got, want)
	}
	if got := colorAt(f.data[4:]); got != core.White {
		t.Errorf("neighbor = %v, want white", got)
	}
}

func TestStrokeRect(t *testing.T) {
	f := newFramebuffer(10, 10)
	f.strokeRect(core.Rect{X: 2, Y: 2, W: 6, H: 6}, core.Accent, 1)
	if got := colorAt(f.data[2*f.stride+2*4:]); got != core.Accent {
		t.Errorf("top-left = %v, want accent", got)
	}
	if got := colorAt(f.data[4*f.stride+7*4:]); got != core.Accent {
		t.Errorf("right edge = %v, want accent", got)
	}
	if got := colorAt(f.data[5*f.stride+5*4:]); got != core.Transparent {
		t.Errorf("interior = %v, want transparent", got)
	}
}

func TestDrawBufferOpaqueAndAlpha(t *testing.T) {
	src := core.NewBuffer(2, 2, core.FormatARGB8888)
	src.Fill(src.Rect(), testRed)

	f := newFramebuffer(4, 4)
	f.fillRect(f.rect(), core.White)
	f.drawBuffer(core.Rect{X: 1, Y: 1, W: 2, H: 2}, src, 255)
	if got := colorAt(f.data[1*f.stride+1*4:]); got != testRed {
		t.Errorf("(1,1) = %v, want red", got)
	}
	if got := colorAt(f.data[3*f.stride+3*4:]); got != core.White {
		t.Errorf("(3,3) = %v, want white", got)
	}

	f2 := newFramebuffer(2, 2)
	f2.fillRect(f2.rect(), core.White)
	f2.drawBuffer(f2.rect(), src, 128)
	want := core.Blend(core.White, core.RGBA(255, 0, 0, 128))
	if got := colorAt(f2.data); got != want {
		t.Errorf("alpha-scaled pixel = %v, want %v", got, want)
	}
}

func TestDrawBufferClippingAndNil(t *testing.T) {
	src := core.NewBuffer(6, 6, core.FormatARGB8888)
	src.Fill(src.Rect(), core.Success)
	f := newFramebuffer(3, 3)
	f.drawBuffer(core.Rect{X: -2, Y: -2, W: 6, H: 6}, src, 255)
	for y := 0; y < f.height; y++ {
		for x := 0; x < f.width; x++ {
			if got := colorAt(f.data[y*f.stride+x*4:]); got != core.Success {
				t.Fatalf("(%d,%d) = %v, want success", x, y, got)
			}
		}
	}
	f.drawBuffer(f.rect(), nil, 255) // must be a no-op
	f.drawBuffer(f.rect(), src, 0)   // must be a no-op
}

func TestDrawBufferFormatsAgree(t *testing.T) {
	argb := core.NewBuffer(2, 2, core.FormatARGB8888)
	argb.Fill(argb.Rect(), core.RGB(10, 20, 30))
	xrgb := core.NewBuffer(2, 2, core.FormatXRGB8888)
	xrgb.Fill(xrgb.Rect(), core.RGB(10, 20, 30))

	a := newFramebuffer(2, 2)
	a.drawBuffer(a.rect(), argb, 255)
	b := newFramebuffer(2, 2)
	b.drawBuffer(b.rect(), xrgb, 255)
	for i := range a.data {
		if a.data[i] != b.data[i] {
			t.Fatalf("byte %d differs: ARGB=%d XRGB=%d", i, a.data[i], b.data[i])
		}
	}
}

func TestDrawBufferRounded(t *testing.T) {
	fb := newFramebuffer(24, 24)
	bg := core.RGB(0, 0, 0)
	fb.fillRect(fb.rect(), bg)
	src := core.NewBuffer(24, 24, core.FormatARGB8888)
	src.Fill(src.Rect(), testRed)
	fb.drawBufferRounded(core.NewRect(0, 0, 24, 24), src, 8, 255)

	at := func(x, y int) core.Color {
		return colorAt(fb.data[y*fb.stride+x*4:])
	}
	if got := at(0, 0); got != bg {
		t.Errorf("corner = %v, want background %v", got, bg)
	}
	if got := at(12, 12); got != testRed {
		t.Errorf("center = %v, want %v", got, testRed)
	}
	if got := at(12, 2); got != testRed {
		t.Errorf("top edge = %v, want %v", got, testRed)
	}
	// A radius of zero must behave like a plain DrawBuffer.
	fb.fillRect(fb.rect(), bg)
	fb.drawBufferRounded(core.NewRect(0, 0, 24, 24), src, 0, 255)
	if got := at(0, 0); got != testRed {
		t.Errorf("zero radius corner = %v, want %v", got, testRed)
	}
}

func TestMemoryRenderer(t *testing.T) {
	var r core.Renderer = newMemorySize(8, 6)
	if r.Name() != "memory" || r.GPU() {
		t.Fatalf("unexpected identity: %q gpu=%v", r.Name(), r.GPU())
	}
	if s := r.Screen(); s != (core.Size{W: 8, H: 6}) {
		t.Fatalf("Screen() = %v", s)
	}
	if err := r.Begin(nil); err != nil {
		t.Fatal(err)
	}
	r.Clear(core.Black)
	r.FillRect(core.Rect{W: 8, H: 2}, core.Accent)
	r.StrokeRect(core.Rect{X: 1, Y: 3, W: 6, H: 2}, core.White, 1)
	if err := r.End(); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil { // idempotent
		t.Fatal(err)
	}
}
