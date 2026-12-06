package input

import (
	"bytes"
	"encoding/binary"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"lumen/core"
)

// Linux evdev event types and codes (linux/input-event-codes.h).
const (
	evSyn = 0x00
	evKey = 0x01
	evRel = 0x02
	evAbs = 0x03
)

const (
	relX           = 0x00
	relY           = 0x01
	relHWheel      = 0x06
	relWheel       = 0x08
	relHWheelHiRes = 0x0b
	relWheelHiRes  = 0x0c
)

const (
	absX            = 0x00
	absY            = 0x01
	absMTSlot       = 0x2f
	absMTPositionX  = 0x35
	absMTPositionY  = 0x36
	absMTTrackingID = 0x39
)

// ioctl encoding (_IOC from linux/ioctl.h). The direction, type and size
// fields are decoded into a single request word passed to syscall.Syscall.
const (
	iocNrBits    = 8
	iocTypeBits  = 8
	iocSizeBits  = 14
	iocTypeShift = iocNrBits
	iocSizeShift = iocTypeShift + iocTypeBits
	iocDirShift  = iocSizeShift + iocSizeBits
	iocWrite     = 1
	iocRead      = 2
)

func ioctlRequest(dir, typ, nr, size uintptr) uintptr {
	return dir<<iocDirShift | typ<<iocTypeShift | nr | size<<iocSizeShift
}

var (
	reqDeviceName = ioctlRequest(iocRead, 'E', 0x06, 128) // EVIOCGNAME(len)
	reqGrab       = ioctlRequest(iocWrite, 'E', 0x90, 4)  // EVIOCGRAB
)

func eviocgBits(ev uintptr, len int) uintptr {
	return ioctlRequest(iocRead, 'E', 0x20+ev, uintptr(len)) // EVIOCGBIT(ev,len)
}

func eviogcAbs(axis uintptr) uintptr {
	return ioctlRequest(iocRead, 'E', 0x40+axis, uintptr(unsafe.Sizeof(inputAbsInfo{}))) // EVIOCGABS(abs)
}

func doIoctl(fd int, req uintptr, arg unsafe.Pointer) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, uintptr(arg))
	if errno != 0 {
		return errno
	}
	return nil
}

// inputAbsInfo mirrors struct input_absinfo (six 32-bit fields).
type inputAbsInfo struct {
	Value, Minimum, Maximum, Fuzz, Flat, Resolution int32
}

// inputEventSize is sizeof(struct input_event): timeval + type(2) +
// code(2) + value(4). timeval is 16 bytes on 64-bit Linux and 8 bytes on
// 32-bit, so derive it from the platform instead of hardcoding 24.
var inputEventSize = int(unsafe.Sizeof(syscall.Timeval{})) + 8

// rawEvent is the decoded form of one struct input_event.
type rawEvent struct {
	Type   uint16
	Code   uint16
	Value  int32
	TimeNS uint64
}

// parseEvents decodes complete input_event records using native byte order
// and the platform's timeval width.
func parseEvents(buf []byte, out []rawEvent) int {
	tvSize := int(unsafe.Sizeof(syscall.Timeval{}))
	n := 0
	for len(buf) >= inputEventSize && n < len(out) {
		var sec, usec uint64
		if tvSize == 16 {
			sec = binary.NativeEndian.Uint64(buf[0:8])
			usec = binary.NativeEndian.Uint64(buf[8:16])
		} else {
			sec = uint64(binary.NativeEndian.Uint32(buf[0:4]))
			usec = uint64(binary.NativeEndian.Uint32(buf[4:8]))
		}
		out[n] = rawEvent{
			Type:   binary.NativeEndian.Uint16(buf[tvSize : tvSize+2]),
			Code:   binary.NativeEndian.Uint16(buf[tvSize+2 : tvSize+4]),
			Value:  int32(binary.NativeEndian.Uint32(buf[tvSize+4 : tvSize+8])),
			TimeNS: sec*uint64(time.Second) + usec*uint64(time.Microsecond),
		}
		buf = buf[inputEventSize:]
		n++
	}
	return n
}

// device wraps one /dev/input/event* node.
type device struct {
	manager *Manager
	path    string
	name    string
	fd      int

	bitsRel, bitsAbs []byte
	xInfo, yInfo     inputAbsInfo
	hasX, hasY       bool
	mtXInfo, mtYInfo inputAbsInfo
	hasMTX, hasMTY   bool
	hiResWheel       bool

	mtSlot int32
	slots  map[int32]*touchSlot

	closeOnce sync.Once
}

type touchSlot struct {
	id, x, y int32
	active   bool
}

func deviceName(fd int) string {
	buf := make([]byte, 128)
	if err := doIoctl(fd, reqDeviceName, unsafe.Pointer(&buf[0])); err != nil {
		return ""
	}
	if i := bytes.IndexByte(buf, 0); i >= 0 {
		buf = buf[:i]
	}
	return string(buf)
}

func deviceBits(fd int, ev uintptr) []byte {
	buf := make([]byte, 64) // covers up to 512 bits (all key/button codes)
	if err := doIoctl(fd, eviocgBits(ev, len(buf)), unsafe.Pointer(&buf[0])); err != nil {
		return nil
	}
	return buf
}

func hasBit(bits []byte, bit uint16) bool {
	i := int(bit) / 8
	return i < len(bits) && bits[i]&(1<<(uint(bit)%8)) != 0
}

func deviceAbsInfo(fd int, axis uintptr) (inputAbsInfo, bool) {
	var info inputAbsInfo
	if err := doIoctl(fd, eviogcAbs(axis), unsafe.Pointer(&info)); err != nil {
		return info, false
	}
	return info, true
}

// openDevice opens a node, queries its capabilities and grabs it exclusively
// on a best-effort basis (a grab may fail without root privileges).
func openDevice(path string, m *Manager) (*device, error) {
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		fd, err = syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
		if err != nil {
			return nil, err
		}
	}
	d := &device{manager: m, path: path, fd: fd, name: deviceName(fd), slots: make(map[int32]*touchSlot)}
	d.bitsRel = deviceBits(fd, evRel)
	d.bitsAbs = deviceBits(fd, evAbs)
	d.xInfo, d.hasX = deviceAbsInfo(fd, absX)
	d.yInfo, d.hasY = deviceAbsInfo(fd, absY)
	d.mtXInfo, d.hasMTX = deviceAbsInfo(fd, absMTPositionX)
	d.mtYInfo, d.hasMTY = deviceAbsInfo(fd, absMTPositionY)
	d.hiResWheel = hasBit(d.bitsRel, relWheelHiRes) || hasBit(d.bitsRel, relHWheelHiRes)

	// Non-blocking reads combined with a bounded select loop let Close stop
	// the reader without leaking a goroutine stuck in read(2).
	if err := syscall.SetNonblock(fd, true); err != nil {
		d.close()
		return nil, err
	}
	grabArg := int32(1)
	_ = doIoctl(fd, reqGrab, unsafe.Pointer(&grabArg))
	return d, nil
}

// close releases the grab and closes the descriptor exactly once.
func (d *device) close() {
	d.closeOnce.Do(func() {
		release := int32(0)
		_ = doIoctl(d.fd, reqGrab, unsafe.Pointer(&release))
		syscall.Close(d.fd)
	})
}

// run polls the device and dispatches events until the manager is closed.
func (d *device) run() {
	defer d.manager.wg.Done()
	defer d.close()

	buf := make([]byte, inputEventSize*16)
	events := make([]rawEvent, 16)
	for {
		select {
		case <-d.manager.done:
			return
		default:
		}

		var rfds syscall.FdSet
		if d.fd < 0 || d.fd >= len(rfds.Bits)*64 {
			return
		}
		rfds.Bits[d.fd/64] |= 1 << (uint(d.fd) % 64)
		tv := syscall.NsecToTimeval(int64(100 * time.Millisecond))
		n, err := syscall.Select(d.fd+1, &rfds, nil, nil, &tv)
		if err != nil {
			if err == syscall.EINTR {
				continue
			}
			return
		}
		if n == 0 {
			continue
		}

		for {
			nr, err := syscall.Read(d.fd, buf)
			if nr > 0 {
				count := parseEvents(buf[:nr], events)
				for i := 0; i < count; i++ {
					d.dispatch(events[i])
				}
			}
			if err != nil {
				if err == syscall.EINTR || err == syscall.EAGAIN {
					break
				}
				return
			}
			if nr < len(buf) {
				break
			}
		}
	}
}

// dispatch maps a raw evdev event onto the core event kinds.
func (d *device) dispatch(e rawEvent) {
	switch e.Type {
	case evKey:
		d.handleKey(e)
	case evRel:
		d.handleRel(e)
	case evAbs:
		d.handleAbs(e)
	}
}

func (d *device) handleKey(e rawEvent) {
	state := keyState(e.Value)
	if isPointerButton(uint32(e.Code)) {
		d.manager.emit(core.Event{
			Kind:   core.EventPointerButton,
			TimeNS: e.TimeNS,
			Pointer: core.PointerEvent{
				Button: uint32(e.Code), State: state,
			},
		})
		return
	}
	mods := d.manager.keyboard.update(uint32(e.Code), state)
	key := keyToKeysym(uint32(e.Code), mods)
	text := ""
	if state == core.KeyPressed {
		text = keyText(uint32(e.Code), mods)
	}
	d.manager.emit(core.Event{
		Kind:   core.EventKey,
		TimeNS: e.TimeNS,
		Key: core.KeyEvent{
			Code: uint32(e.Code), Key: key, State: state, Text: text, Mods: mods,
		},
	})
}

func (d *device) handleRel(e rawEvent) {
	switch e.Code {
	case relX, relY:
		var dx, dy int32
		if e.Code == relX {
			dx = e.Value
		} else {
			dy = e.Value
		}
		d.manager.emit(d.manager.pointer.moveRel(dx, dy, e.TimeNS))

	case relWheel, relHWheel, relWheelHiRes, relHWheelHiRes:
		// Skip legacy wheel events when the device reports high-resolution
		// ones, otherwise a single physical notch scrolls twice.
		if d.hiResWheel && (e.Code == relWheel || e.Code == relHWheel) {
			return
		}
		steps := int(e.Value)
		if e.Code == relWheelHiRes || e.Code == relHWheelHiRes {
			steps = int(e.Value / 120) // 120 hi-res units per notch
		}
		if steps == 0 {
			return
		}
		p := core.PointerEvent{AxisSteps: steps}
		if e.Code == relHWheel || e.Code == relHWheelHiRes {
			p.AxisX = float64(steps)
		} else {
			p.AxisY = float64(steps)
		}
		d.manager.emit(core.Event{Kind: core.EventPointerScroll, TimeNS: e.TimeNS, Pointer: p})
	}
}

func (d *device) slot(slot int32) *touchSlot {
	s := d.slots[slot]
	if s == nil {
		s = &touchSlot{}
		d.slots[slot] = s
	}
	return s
}

func (d *device) emitTouch(slot int32, state core.KeyState, timeNS uint64) {
	s := d.slot(slot)
	x := normalizeAbs(s.x, d.mtXInfo, d.manager.pointer.w)
	y := normalizeAbs(s.y, d.mtYInfo, d.manager.pointer.h)
	d.manager.emit(core.Event{
		Kind:   core.EventTouch,
		TimeNS: timeNS,
		Touch: core.TouchEvent{
			ID: s.id, X: x, Y: y, State: state,
		},
	})
}

func (d *device) handleAbs(e rawEvent) {
	switch e.Code {
	case absX:
		if d.hasX {
			d.manager.emit(d.manager.pointer.moveAbsX(e.Value, d.xInfo, e.TimeNS))
		}
	case absY:
		if d.hasY {
			d.manager.emit(d.manager.pointer.moveAbsY(e.Value, d.yInfo, e.TimeNS))
		}
	case absMTSlot:
		d.mtSlot = e.Value
	case absMTTrackingID:
		s := d.slot(d.mtSlot)
		if e.Value < 0 {
			if s.active {
				d.emitTouch(d.mtSlot, core.KeyReleased, e.TimeNS)
			}
			delete(d.slots, d.mtSlot)
		} else {
			s.id = e.Value
			s.active = true
			d.emitTouch(d.mtSlot, core.KeyPressed, e.TimeNS)
		}
	case absMTPositionX:
		s := d.slot(d.mtSlot)
		s.x = e.Value
		if s.active {
			d.emitTouch(d.mtSlot, core.KeyPressed, e.TimeNS)
		}
	case absMTPositionY:
		s := d.slot(d.mtSlot)
		s.y = e.Value
		if s.active {
			d.emitTouch(d.mtSlot, core.KeyPressed, e.TimeNS)
		}
	}
}
