package render

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"lumen/core"
)

// This file implements the DRM/KMS backend using only the standard library.
// The ioctl request numbers follow the kernel's _IOC encoding (see
// include/uapi/asm-generic/ioctl.h) and the structures mirror the UAPI
// definitions in include/uapi/drm/drm{,_mode}.h.

// _IOC_READ | _IOC_WRITE, shifted into the top two bits by _IOC(dir,type,nr,size).
const drmIOCReadWrite = 3 << 30

// DRM ioctl type byte is 'd'; the type field sits at bits 8..15.
const drmIOCType = 'd' << 8

// The size field must match the kernel's sizeof(struct ...) exactly: the DRM
// core rejects ioctls whose _IOC_SIZE does not match the expected structure.
const (
	ioctlGetResources = drmIOCReadWrite | drmIOCType | (unsafe.Sizeof(drmModeCardRes{}) << 16) | 0xA0
	ioctlGetCRTC      = drmIOCReadWrite | drmIOCType | (unsafe.Sizeof(drmModeCrtc{}) << 16) | 0xA1
	ioctlSetCRTC      = drmIOCReadWrite | drmIOCType | (unsafe.Sizeof(drmModeCrtc{}) << 16) | 0xA2
	ioctlGetEncoder   = drmIOCReadWrite | drmIOCType | (unsafe.Sizeof(drmModeGetEncoder{}) << 16) | 0xA6
	ioctlGetConnector = drmIOCReadWrite | drmIOCType | (unsafe.Sizeof(drmModeGetConnector{}) << 16) | 0xA7
	ioctlAddFB        = drmIOCReadWrite | drmIOCType | (unsafe.Sizeof(drmModeFbCmd{}) << 16) | 0xAE
	ioctlRmFB         = drmIOCReadWrite | drmIOCType | (unsafe.Sizeof(uint32(0)) << 16) | 0xAF
	ioctlPageFlip     = drmIOCReadWrite | drmIOCType | (unsafe.Sizeof(drmModeCrtcPageFlip{}) << 16) | 0xB0
	ioctlCreateDumb   = drmIOCReadWrite | drmIOCType | (unsafe.Sizeof(drmModeCreateDumb{}) << 16) | 0xB2
	ioctlMapDumb      = drmIOCReadWrite | drmIOCType | (unsafe.Sizeof(drmModeMapDumb{}) << 16) | 0xB3
	ioctlDestroyDumb  = drmIOCReadWrite | drmIOCType | (unsafe.Sizeof(drmModeDestroyDumb{}) << 16) | 0xB4
)

const (
	drmModeConnected     = 1      // connector_status_connected
	drmModeTypePreferred = 1 << 3 // DRM_MODE_TYPE_PREFERRED
	drmPageFlipEvent     = 1 << 0 // DRM_MODE_PAGE_FLIP_EVENT
	drmEventVBlank       = 1      // DRM_EVENT_VBLANK
	drmEventFlipDone     = 2      // DRM_EVENT_FLIP_COMPLETE
	drmCardPath          = "/dev/dri/card0"
)

// UAPI structures. Field order and widths must match the C definitions.
type drmModeModeinfo struct {
	clock                                         uint32
	hdisplay, hsyncStart, hsyncEnd, htotal, hskew uint16
	vdisplay, vsyncStart, vsyncEnd, vtotal, vscan uint16
	vrefresh                                      uint32
	flags                                         uint32
	type_                                         uint32
	name                                          [32]byte
}

type drmModeCardRes struct {
	fbIDPtr, crtcIDPtr, connectorIDPtr, encoderIDPtr     uint64
	countFbs, countCrtcs, countConnectors, countEncoders uint32
	minWidth, maxWidth, minHeight, maxHeight             uint32
}

type drmModeCrtc struct {
	setConnectorsPtr                         uint64
	countConnectors                          uint32
	crtcID, fbID, x, y, gammaSize, modeValid uint32
	mode                                     drmModeModeinfo
}

type drmModeGetEncoder struct {
	encoderID, encoderType, crtcID, possibleCrtcs, possibleClones uint32
}

type drmModeGetConnector struct {
	encodersPtr, modesPtr, propsPtr, propValuesPtr         uint64
	countModes, countProps, countEncoders                  uint32
	encoderID, connectorID, connectorType, connectorTypeID uint32
	connection, mmWidth, mmHeight, subpixel, pad           uint32
}

type drmModeFbCmd struct {
	fbID, width, height, pitch, bpp, depth, handle uint32
}

type drmModeCrtcPageFlip struct {
	crtcID, fbID, flags, reserved uint32
	userData                      uint64
}

type drmModeCreateDumb struct {
	height, width, bpp, flags uint32
	handle, pitch             uint32
	size                      uint64
}

type drmModeMapDumb struct {
	handle, pad uint32
	offset      uint64
}

type drmModeDestroyDumb struct {
	handle uint32
}

type drmEvent struct {
	typ    uint32
	length uint32
}

type drmEventVblank struct {
	base                              drmEvent
	userData                          uint64
	tvSec, tvUsec, sequence, reserved uint32
}

// rawIoctl issues an ioctl through the raw syscall interface, avoiding any
// dependency on golang.org/x/sys/unix.
func rawIoctl(fd *os.File, request uintptr, arg unsafe.Pointer) error {
	return rawIoctlValue(fd, request, uintptr(arg))
}

// rawIoctlValue passes an integer ioctl argument directly, for requests such
// as KDSETMODE whose argument is a value rather than a pointer.
func rawIoctlValue(fd *os.File, request, value uintptr) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd.Fd(), request, value)
	if errno != 0 {
		return errno
	}
	return nil
}

// drmBuffer is one scanned-out dumb buffer plus its KMS framebuffer id.
type drmBuffer struct {
	handle  uint32
	fbID    uint32
	pitch   uint32
	size    uint64
	mapping []byte
}

// drmRenderer presents through two dumb framebuffers. While one is being
// scanned out the other is drawn into; End requests a page flip and swaps
// them. The swap is serialized by draining the kernel's flip-complete event.
type drmRenderer struct {
	baseRenderer
	fd          *os.File
	crtcID      uint32
	connectorID uint32
	mode        drmModeModeinfo
	bufs        [2]*drmBuffer
	front       int // index of the buffer currently being scanned out
	back        int // index of the buffer being drawn into
	seq         uint64
	flipPending bool
}

func (d *drmRenderer) Name() string { return "drm" }
func (d *drmRenderer) GPU() bool    { return true }

// newDRM opens the first render node and looks for a connected connector with
// a usable CRTC. Any failure returns an error so New can fall back.
func newDRM() (*drmRenderer, error) {
	f, err := os.OpenFile(drmCardPath, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	d := &drmRenderer{fd: f}
	fail := func(err error) (*drmRenderer, error) {
		_ = d.Close()
		return nil, err
	}

	var res drmModeCardRes
	if err := rawIoctl(f, ioctlGetResources, unsafe.Pointer(&res)); err != nil {
		return fail(fmt.Errorf("drm: GET_RESOURCES: %w", err))
	}
	if res.countConnectors == 0 || res.countCrtcs == 0 {
		return fail(errors.New("drm: no connectors or CRTCs"))
	}

	ids := make([]uint32, res.countConnectors)
	res.connectorIDPtr = uint64(uintptr(unsafe.Pointer(&ids[0])))
	if err := rawIoctl(f, ioctlGetResources, unsafe.Pointer(&res)); err != nil {
		return fail(fmt.Errorf("drm: GET_RESOURCES (ids): %w", err))
	}
	runtime.KeepAlive(ids)

	var crtcID, connectorID uint32
	var mode drmModeModeinfo
	for _, id := range ids[:min(int(res.countConnectors), len(ids))] {
		conn := drmModeGetConnector{connectorID: id}
		if err := rawIoctl(f, ioctlGetConnector, unsafe.Pointer(&conn)); err != nil {
			continue
		}
		if conn.connection != drmModeConnected || conn.encoderID == 0 {
			continue
		}

		// A second call fetches the mode list. The first call gave us the count.
		var modes []drmModeModeinfo
		if conn.countModes > 0 {
			modes = make([]drmModeModeinfo, conn.countModes)
			conn.modesPtr = uint64(uintptr(unsafe.Pointer(&modes[0])))
			if err := rawIoctl(f, ioctlGetConnector, unsafe.Pointer(&conn)); err != nil {
				modes = nil
			}
			runtime.KeepAlive(modes)
		}
		m := pickMode(modes)

		enc := drmModeGetEncoder{encoderID: conn.encoderID}
		if err := rawIoctl(f, ioctlGetEncoder, unsafe.Pointer(&enc)); err != nil || enc.crtcID == 0 {
			continue
		}
		if m.hdisplay == 0 {
			cur := drmModeCrtc{crtcID: enc.crtcID}
			if err := rawIoctl(f, ioctlGetCRTC, unsafe.Pointer(&cur)); err == nil && cur.modeValid != 0 {
				m = cur.mode
			}
		}
		if m.hdisplay == 0 || m.vdisplay == 0 {
			continue
		}
		crtcID, connectorID, mode = enc.crtcID, id, m
		break
	}
	if crtcID == 0 {
		return fail(errors.New("drm: no connected connector with a usable CRTC"))
	}

	d.crtcID, d.connectorID, d.mode = crtcID, connectorID, mode
	w, h := int(mode.hdisplay), int(mode.vdisplay)

	for i := range d.bufs {
		b, err := d.createBuffer(w, h)
		if err != nil {
			return fail(fmt.Errorf("drm: buffer %d: %w", i, err))
		}
		d.bufs[i] = b
	}
	d.front, d.back = 0, 1
	d.fb.width, d.fb.height = w, h
	d.fb.stride = int(d.bufs[0].pitch)
	// Initialize both buffers so the first flip never shows uninitialized RAM.
	for _, i := range []int{0, 1} {
		d.fb.data = d.bufs[i].mapping
		d.Clear(core.Black)
	}

	crtc := d.crtcArgs(d.bufs[d.front].fbID)
	if err := rawIoctl(f, ioctlSetCRTC, unsafe.Pointer(&crtc)); err != nil {
		return fail(fmt.Errorf("drm: SETCRTC: %w", err))
	}
	d.fb.data = d.bufs[d.back].mapping
	return d, nil
}

// pickMode prefers the EDID-flagged preferred mode, then the largest mode.
func pickMode(modes []drmModeModeinfo) drmModeModeinfo {
	var best drmModeModeinfo
	bestArea := 0
	for _, m := range modes {
		if m.hdisplay == 0 || m.vdisplay == 0 {
			continue
		}
		area := int(m.hdisplay) * int(m.vdisplay)
		if m.type_&drmModeTypePreferred != 0 {
			return m
		}
		if area > bestArea {
			best, bestArea = m, area
		}
	}
	return best
}

// crtcArgs builds the SETCRTC argument for a given framebuffer.
func (d *drmRenderer) crtcArgs(fbID uint32) drmModeCrtc {
	return drmModeCrtc{
		setConnectorsPtr: uint64(uintptr(unsafe.Pointer(&d.connectorID))),
		countConnectors:  1,
		crtcID:           d.crtcID,
		fbID:             fbID,
		mode:             d.mode,
		modeValid:        1,
	}
}

// createBuffer allocates a dumb buffer, maps it and registers it as a KMS
// framebuffer with an ARGB8888 (32bpp / 24 depth) layout.
func (d *drmRenderer) createBuffer(w, h int) (_ *drmBuffer, retErr error) {
	create := drmModeCreateDumb{height: uint32(h), width: uint32(w), bpp: 32}
	if err := rawIoctl(d.fd, ioctlCreateDumb, unsafe.Pointer(&create)); err != nil {
		return nil, fmt.Errorf("CREATE_DUMB: %w", err)
	}
	handle := create.handle
	defer func() {
		if retErr != nil {
			destroy := drmModeDestroyDumb{handle: handle}
			_ = rawIoctl(d.fd, ioctlDestroyDumb, unsafe.Pointer(&destroy))
		}
	}()

	mp := drmModeMapDumb{handle: handle}
	if err := rawIoctl(d.fd, ioctlMapDumb, unsafe.Pointer(&mp)); err != nil {
		return nil, fmt.Errorf("MAP_DUMB: %w", err)
	}
	mapping, err := syscall.Mmap(int(d.fd.Fd()), int64(mp.offset), int(create.size),
		syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		return nil, fmt.Errorf("mmap dumb: %w", err)
	}
	defer func() {
		if retErr != nil {
			_ = syscall.Munmap(mapping)
		}
	}()

	fb := drmModeFbCmd{
		width: uint32(w), height: uint32(h), pitch: create.pitch,
		bpp: 32, depth: 24, handle: handle,
	}
	if err := rawIoctl(d.fd, ioctlAddFB, unsafe.Pointer(&fb)); err != nil {
		return nil, fmt.Errorf("ADDFB: %w", err)
	}
	return &drmBuffer{
		handle: handle, fbID: fb.fbID, pitch: create.pitch,
		size: create.size, mapping: mapping,
	}, nil
}

// destroyBuffer releases the KMS framebuffer, the mapping and the GEM object.
func (d *drmRenderer) destroyBuffer(b *drmBuffer) {
	if b == nil {
		return
	}
	fbID := b.fbID
	_ = rawIoctl(d.fd, ioctlRmFB, unsafe.Pointer(&fbID))
	_ = syscall.Munmap(b.mapping)
	destroy := drmModeDestroyDumb{handle: b.handle}
	_ = rawIoctl(d.fd, ioctlDestroyDumb, unsafe.Pointer(&destroy))
}

// Begin makes sure the previous flip has completed, then points drawing at
// the buffer that is not currently being scanned out.
func (d *drmRenderer) Begin([]core.Rect) error {
	d.waitFlip()
	d.fb.data = d.bufs[d.back].mapping
	return nil
}

// End requests a page flip to the freshly drawn buffer and swaps roles. If
// flips are unsupported (or busy) it falls back to a synchronous SETCRTC.
func (d *drmRenderer) End() error {
	d.seq++
	flip := drmModeCrtcPageFlip{
		crtcID: d.crtcID, fbID: d.bufs[d.back].fbID,
		flags: drmPageFlipEvent, userData: d.seq,
	}
	if err := rawIoctl(d.fd, ioctlPageFlip, unsafe.Pointer(&flip)); err != nil {
		crtc := d.crtcArgs(d.bufs[d.back].fbID)
		if err2 := rawIoctl(d.fd, ioctlSetCRTC, unsafe.Pointer(&crtc)); err2 != nil {
			return err
		}
		d.front, d.back = d.back, d.front
		d.flipPending = false
		return nil
	}
	d.front, d.back = d.back, d.front
	d.flipPending = true
	return nil
}

// waitFlip drains pending DRM events until our flip is acknowledged. The
// short timeout keeps a compositor from stalling forever on a driver that
// does not deliver events; in that case the next flip simply retries.
func (d *drmRenderer) waitFlip() {
	if !d.flipPending || d.fd == nil {
		return
	}
	fd := int(d.fd.Fd())
	deadline := time.Now().Add(100 * time.Millisecond)
	for time.Now().Before(deadline) {
		var rfds syscall.FdSet
		rfds.Bits[fd/64] |= 1 << uint(fd%64)
		tv := syscall.NsecToTimeval(time.Until(deadline).Nanoseconds())
		n, err := syscall.Select(fd+1, &rfds, nil, nil, &tv)
		if err != nil || n <= 0 {
			return
		}
		var buf [64]byte
		nr, err := syscall.Read(fd, buf[:])
		if err != nil || nr < int(unsafe.Sizeof(drmEventVblank{})) {
			return
		}
		for off := 0; off+8 <= nr; {
			length := int(binary.LittleEndian.Uint32(buf[off+4:]))
			if length < 8 || off+length > nr {
				break
			}
			typ := binary.LittleEndian.Uint32(buf[off:])
			if (typ == drmEventVBlank || typ == drmEventFlipDone) && length >= 32 &&
				binary.LittleEndian.Uint64(buf[off+8:]) == d.seq {
				d.flipPending = false
				return
			}
			off += length
		}
	}
}

// Close disables the CRTC and releases both buffer sets.
func (d *drmRenderer) Close() error {
	if d.fd == nil {
		return nil
	}
	d.waitFlip()
	off := drmModeCrtc{crtcID: d.crtcID}
	_ = rawIoctl(d.fd, ioctlSetCRTC, unsafe.Pointer(&off))
	for i := range d.bufs {
		d.destroyBuffer(d.bufs[i])
		d.bufs[i] = nil
	}
	_ = d.fd.Close()
	d.fd = nil
	return nil
}

var _ core.Renderer = (*drmRenderer)(nil)
