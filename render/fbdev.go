package render

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"syscall"
	"unsafe"

	"lumen/core"
)

// fbdev backend: /dev/fb0 is queried with FBIOGET_VSCREENINFO and
// FBIOGET_FSCREENINFO, its memory is mmap'd, and each finished frame is
// converted into the framebuffer's native pixel layout and copied there.

const (
	fbioGetVscreeninfo = 0x4600
	fbioGetFscreeninfo = 0x4602
	fbDevicePath       = "/dev/fb0"

	// kdSetMode switches the virtual terminal between text/graphics mode.
	// Without KD_GRAPHICS the kernel's framebuffer console keeps repainting
	// the boot logo and cursor on top of the compositor's pixels.
	kdSetMode  = 0x4B3A
	kdText     = 0
	kdGraphics = 1
)

type fbBitfield struct {
	offset   uint32
	length   uint32
	msbRight uint32
}

// fbVarScreeninfo mirrors struct fb_var_screeninfo. The trailing pad is
// intentional: fbdev does not validate _IOC_SIZE and kernels have historically
// disagreed on the number of reserved words, so an oversized buffer is safe.
type fbVarScreeninfo struct {
	xres, yres, xresVirtual, yresVirtual, xoffset, yoffset      uint32
	bitsPerPixel, grayscale                                     uint32
	red, green, blue, transp                                    fbBitfield
	nonstd, activate, height, width, accelFlags                 uint32
	pixclock, leftMargin, rightMargin, upperMargin, lowerMargin uint32
	hsyncLen, vsyncLen, sync, vmode, rotate, colorspace         uint32
	reserved                                                    [4]uint32
	pad                                                         [24]uint32
}

type fbFixScreeninfo struct {
	id                              [16]byte
	smemStart                       uintptr
	smemLen, type_, typeAux, visual uint32
	xpanstep, ypanstep, ywrapstep   uint16
	lineLength                      uint32
	mmioStart                       uintptr
	mmioLen, accel                  uint32
	capabilities                    uint16
	reserved                        [2]uint16
	pad                             [32]byte
}

// fbRenderer draws into an internal ARGB8888 raster and blits to /dev/fb0 on
// End. An internal raster is used because fbdev pixel formats vary widely;
// converting once per frame keeps the drawing code format-independent.
type fbRenderer struct {
	baseRenderer
	f          *os.File
	mapping    []byte
	lineLength int
	bpp        int
	xoffset    int
	yoffset    int
	fields     [4]fbBitfield // red, green, blue, transparency
	direct     bool          // 32bpp BGRA: rows can be memcpy'd verbatim
	tty        *os.File      // held in graphics mode while the renderer lives
}

func (r *fbRenderer) Name() string { return "fbdev" }
func (r *fbRenderer) GPU() bool    { return false }

func newFBDev() (*fbRenderer, error) {
	f, err := os.OpenFile(fbDevicePath, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	r := &fbRenderer{f: f}
	fail := func(err error) (*fbRenderer, error) {
		_ = f.Close()
		return nil, err
	}

	var varInfo fbVarScreeninfo
	if err := rawIoctl(f, fbioGetVscreeninfo, unsafe.Pointer(&varInfo)); err != nil {
		return fail(fmt.Errorf("fbdev: FBIOGET_VSCREENINFO: %w", err))
	}
	var fixInfo fbFixScreeninfo
	if err := rawIoctl(f, fbioGetFscreeninfo, unsafe.Pointer(&fixInfo)); err != nil {
		return fail(fmt.Errorf("fbdev: FBIOGET_FSCREENINFO: %w", err))
	}

	w, h := int(varInfo.xres), int(varInfo.yres)
	bpp := int(varInfo.bitsPerPixel)
	if w <= 0 || h <= 0 || (bpp != 16 && bpp != 24 && bpp != 32) {
		return fail(fmt.Errorf("fbdev: unsupported mode %dx%d @ %dbpp", w, h, bpp))
	}
	lineLength := int(fixInfo.lineLength)
	if lineLength <= 0 {
		lineLength = w * bpp / 8
	}
	length := int(fixInfo.smemLen)
	if length <= 0 {
		length = lineLength * int(varInfo.yresVirtual)
	}
	if length <= 0 {
		return fail(errors.New("fbdev: empty framebuffer mapping"))
	}
	mapping, err := syscall.Mmap(int(f.Fd()), 0, length,
		syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		return fail(fmt.Errorf("fbdev: mmap: %w", err))
	}

	r.mapping = mapping
	r.lineLength = lineLength
	r.bpp = bpp
	r.xoffset, r.yoffset = int(varInfo.xoffset), int(varInfo.yoffset)
	r.fields = [4]fbBitfield{varInfo.red, varInfo.green, varInfo.blue, varInfo.transp}
	r.direct = bpp == 32 &&
		varInfo.red.offset == 16 && varInfo.red.length == 8 &&
		varInfo.green.offset == 8 && varInfo.green.length == 8 &&
		varInfo.blue.offset == 0 && varInfo.blue.length == 8
	r.fb = newFramebuffer(w, h)
	// Take the console out of text mode so fbcon stops repainting its logo
	// and cursor over the compositor's frames. Absence of a VT is fine.
	tty, err := os.OpenFile("/dev/tty0", os.O_RDWR, 0)
	if err != nil {
		tty, err = os.OpenFile("/dev/console", os.O_RDWR, 0)
	}
	if err == nil {
		if ioErr := rawIoctlValue(tty, kdSetMode, uintptr(kdGraphics)); ioErr == nil {
			r.tty = tty
		} else {
			_ = tty.Close()
		}
	}
	return r, nil
}

// Begin and End are intentionally asymmetric: the whole internal raster is
// uploaded on End even when only a few rectangles were repainted. Damage is
// still useful to the compositor for deciding what to draw.
func (r *fbRenderer) Begin([]core.Rect) error { return nil }

func (r *fbRenderer) End() error {
	if r.direct {
		for y := 0; y < r.fb.height; y++ {
			doff := (y+r.yoffset)*r.lineLength + r.xoffset*4
			soff := y * r.fb.stride
			n := r.fb.width * 4
			if doff >= 0 && doff+n <= len(r.mapping) {
				copy(r.mapping[doff:doff+n], r.fb.data[soff:soff+n])
			}
		}
		return nil
	}
	bytesPerPixel := r.bpp / 8
	for y := 0; y < r.fb.height; y++ {
		doff := (y+r.yoffset)*r.lineLength + r.xoffset*bytesPerPixel
		soff := y * r.fb.stride
		for x := 0; x < r.fb.width; x++ {
			if doff < 0 || doff+bytesPerPixel > len(r.mapping) {
				break
			}
			c := colorAt(r.fb.data[soff+x*4:])
			var px uint32
			px |= packField(c.R, r.fields[0]) << r.fields[0].offset
			px |= packField(c.G, r.fields[1]) << r.fields[1].offset
			px |= packField(c.B, r.fields[2]) << r.fields[2].offset
			px |= packField(c.A, r.fields[3]) << r.fields[3].offset
			switch bytesPerPixel {
			case 4:
				binary.LittleEndian.PutUint32(r.mapping[doff:], px)
			case 3:
				r.mapping[doff], r.mapping[doff+1], r.mapping[doff+2] =
					byte(px), byte(px>>8), byte(px>>16)
			case 2:
				binary.LittleEndian.PutUint16(r.mapping[doff:], uint16(px))
			}
			doff += bytesPerPixel
		}
	}
	return nil
}

// packField scales an 8-bit component into a framebuffer bitfield.
func packField(v uint8, f fbBitfield) uint32 {
	switch {
	case f.length == 0:
		return 0
	case f.length >= 8:
		return uint32(v)
	default:
		return uint32(v) >> (8 - f.length)
	}
}

func (r *fbRenderer) Close() error {
	if r.tty != nil {
		_ = rawIoctlValue(r.tty, kdSetMode, uintptr(kdText))
		_ = r.tty.Close()
		r.tty = nil
	}
	if r.f == nil {
		return nil
	}
	if r.mapping != nil {
		_ = syscall.Munmap(r.mapping)
		r.mapping = nil
	}
	_ = r.f.Close()
	r.f = nil
	return nil
}

var _ core.Renderer = (*fbRenderer)(nil)
