package input

import (
	"math"
	"os"
	"strconv"
	"strings"
	"sync"

	"lumen/core"
)

// Pointer acceleration parameters. Small movements are passed through
// unchanged; faster ones are amplified up to accelMaxFactor.
const (
	accelThreshold = 4.0
	accelGain      = 0.4
	accelMaxFactor = 3.0
)

// defaultScreenW/H are used when the framebuffer size cannot be discovered
// (headless or DRM-only systems). Absolute device coordinates are mapped
// onto this logical space, which the compositor renders at its own size.
const (
	defaultScreenW = 1920
	defaultScreenH = 1080
)

// pointerState holds the shared, screen-space cursor position. It is accessed
// only from device reader goroutines through the single Manager.
type pointerState struct {
	mu           sync.Mutex
	x, y         int
	w, h         int
	fracX, fracY float64
}

// setScreenSize keeps absolute pointer coordinates mapped to the renderer's
// real output. fbdev virtual size may differ from (or be absent on) the
// compositor's output, so the renderer is the authoritative source.
func (p *pointerState) setScreenSize(w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.w, p.h = w, h
	p.x, p.y = clamp(p.x, 0, w-1), clamp(p.y, 0, h-1)
}

func newPointerState(w, h int) *pointerState {
	if w <= 0 {
		w = defaultScreenW
	}
	if h <= 0 {
		h = defaultScreenH
	}
	return &pointerState{x: w / 2, y: h / 2, w: w, h: h}
}

// detectScreenSize reads the fbdev virtual resolution when available. The
// input stack deliberately has no dependency on the render backend.
func detectScreenSize() (int, int) {
	data, err := os.ReadFile("/sys/class/graphics/fb0/virtual_size")
	if err != nil {
		return defaultScreenW, defaultScreenH
	}
	parts := strings.Split(strings.TrimSpace(string(data)), ",")
	if len(parts) != 2 {
		return defaultScreenW, defaultScreenH
	}
	w, errW := strconv.Atoi(strings.TrimSpace(parts[0]))
	h, errH := strconv.Atoi(strings.TrimSpace(parts[1]))
	if errW != nil || errH != nil || w <= 0 || h <= 0 {
		return defaultScreenW, defaultScreenH
	}
	return w, h
}

func clamp(v, lo, hi int) int {
	if hi < lo {
		hi = lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// accelerate applies a smooth, bounded gain to relative motion.
func accelerate(dx, dy int) (int, int) {
	speed := math.Hypot(float64(dx), float64(dy))
	if speed <= accelThreshold {
		return dx, dy
	}
	gain := (speed - accelThreshold) / accelThreshold * accelGain
	if gain > accelMaxFactor-1 {
		gain = accelMaxFactor - 1
	}
	factor := 1 + gain
	return int(math.Round(float64(dx) * factor)), int(math.Round(float64(dy) * factor))
}

// moveRel applies acceleration, keeps sub-pixel remainders, clamps the cursor
// to the output and returns a pointer motion event.
func (p *pointerState) moveRel(dx, dy int32, timeNS uint64) core.Event {
	p.mu.Lock()
	defer p.mu.Unlock()
	ax, ay := accelerate(int(dx), int(dy))
	fx := float64(ax) + p.fracX
	fy := float64(ay) + p.fracY
	ix, iy := int(fx), int(fy)
	p.fracX, p.fracY = fx-float64(ix), fy-float64(iy)

	nx, ny := clamp(p.x+ix, 0, p.w-1), clamp(p.y+iy, 0, p.h-1)
	ddx, ddy := nx-p.x, ny-p.y
	p.x, p.y = nx, ny
	return core.Event{
		Kind:   core.EventPointerMotion,
		TimeNS: timeNS,
		Pointer: core.PointerEvent{
			X: p.x, Y: p.y, DX: ddx, DY: ddy,
		},
	}
}

// normalizeAbs maps a raw absolute axis value into [0, span-1] using the
// device's reported minimum and maximum.
func normalizeAbs(value int32, info inputAbsInfo, span int) int {
	if span <= 0 {
		return 0
	}
	if info.Maximum <= info.Minimum {
		return clamp(int(value), 0, span-1)
	}
	v := float64(value-info.Minimum) / float64(info.Maximum-info.Minimum)
	return clamp(int(math.Round(v*float64(span-1))), 0, span-1)
}

// moveAbsX/Y update a single absolute axis and return the resulting motion.
func (p *pointerState) moveAbsX(value int32, info inputAbsInfo, timeNS uint64) core.Event {
	p.mu.Lock()
	defer p.mu.Unlock()
	x := normalizeAbs(value, info, p.w)
	dx := x - p.x
	p.x = x
	return core.Event{
		Kind:   core.EventPointerMotion,
		TimeNS: timeNS,
		Pointer: core.PointerEvent{
			X: p.x, Y: p.y, DX: dx, DY: 0,
		},
	}
}

func (p *pointerState) moveAbsY(value int32, info inputAbsInfo, timeNS uint64) core.Event {
	p.mu.Lock()
	defer p.mu.Unlock()
	y := normalizeAbs(value, info, p.h)
	dy := y - p.y
	p.y = y
	return core.Event{
		Kind:   core.EventPointerMotion,
		TimeNS: timeNS,
		Pointer: core.PointerEvent{
			X: p.x, Y: p.y, DX: 0, DY: dy,
		},
	}
}

// keyState converts an evdev key/button value into a press/release state.
// Value 2 (autorepeat) is reported as pressed.
func keyState(value int32) core.KeyState {
	if value != 0 {
		return core.KeyPressed
	}
	return core.KeyReleased
}

// isPointerButton reports whether an EV_KEY code belongs to the BTN_* range.
// core.PointerEvent.Button carries evdev button codes unchanged.
func isPointerButton(code uint32) bool {
	return code >= 0x100 && code <= 0x2ff
}
