package input

import (
	"encoding/binary"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"lumen/core"
)

func TestKeyToKeysym(t *testing.T) {
	tests := []struct {
		code uint32
		mods uint32
		want uint32
	}{
		{keyA, 0, 'a'},
		{keyA, core.ModShift, 'A'},
		{keyQ, 0, 'q'},
		{keyW, 0, 'w'}, // evdev letters are in QWERTY order
		{keyS, 0, 's'},
		{keyN, 0, 'n'},
		{key1, 0, '1'},
		{key1, core.ModShift, '!'},
		{keySpace, 0, ' '},
		{keyF1, 0, xkF1},
		{keyF12, 0, xkF1 + 11},
		{keyEnter, 0, xkReturn},
		{keyEscape, 0, xkEscape},
		{keyUp, 0, xkUp},
		{keyLeftShift, 0, xkShiftL},
		{0x7ff, 0, 0}, // unknown code
	}
	for _, tt := range tests {
		if got := keyToKeysym(tt.code, tt.mods); got != tt.want {
			t.Errorf("keyToKeysym(%#x, %#x) = %#x, want %#x", tt.code, tt.mods, got, tt.want)
		}
	}
}

func TestKeyText(t *testing.T) {
	tests := []struct {
		code uint32
		mods uint32
		want string
	}{
		{keyA, 0, "a"},
		{keyA, core.ModShift, "A"},
		{keyA, core.ModCaps, "A"},
		{keyA, core.ModShift | core.ModCaps, "a"},
		{key1, core.ModShift, "!"},
		{key1, core.ModCaps, "1"}, // caps does not affect digits
		{keyMinus, core.ModShift, "_"},
		{keySpace, 0, " "},
		{keyEnter, 0, "\n"},
		{keyTab, 0, "\t"},
		{keyF1, 0, ""},
	}
	for _, tt := range tests {
		if got := keyText(tt.code, tt.mods); got != tt.want {
			t.Errorf("keyText(%#x, %#x) = %q, want %q", tt.code, tt.mods, got, tt.want)
		}
	}
}

func TestKeyboardStateModifiers(t *testing.T) {
	k := newKeyboardState()

	if got := k.update(keyLeftShift, core.KeyPressed); got != core.ModShift {
		t.Fatalf("shift press mods = %#x, want %#x", got, core.ModShift)
	}
	// Repeated press must not toggle caps or change other bits.
	if got := k.update(keyLeftShift, core.KeyPressed); got != core.ModShift {
		t.Fatalf("repeat mods = %#x, want %#x", got, core.ModShift)
	}
	if got := k.update(keyRightCtrl, core.KeyPressed); got != core.ModShift|core.ModControl {
		t.Fatalf("ctrl press mods = %#x", got)
	}
	if got := k.update(keyLeftShift, core.KeyReleased); got != core.ModControl {
		t.Fatalf("shift release mods = %#x, want %#x", got, core.ModControl)
	}
	// Caps Lock toggles only on a real key edge.
	if got := k.update(keyCapsLock, core.KeyPressed); got&core.ModCaps == 0 {
		t.Fatalf("caps press mods = %#x, want caps set", got)
	}
	if got := k.update(keyCapsLock, core.KeyPressed); got&core.ModCaps == 0 {
		t.Fatalf("caps repeat must not toggle, mods = %#x", got)
	}
	if got := k.update(keyCapsLock, core.KeyReleased); got&core.ModCaps == 0 {
		t.Fatalf("caps release should keep toggle, mods = %#x", got)
	}
	if got := k.update(keyCapsLock, core.KeyPressed); got&core.ModCaps != 0 {
		t.Fatalf("second caps press should clear, mods = %#x", got)
	}
	if got := k.update(keyLeftMeta, core.KeyPressed); got&core.ModSuper == 0 {
		t.Fatalf("super press mods = %#x", got)
	}
}

func TestAccelerate(t *testing.T) {
	if dx, dy := accelerate(1, 1); dx != 1 || dy != 1 {
		t.Errorf("small motion accelerated: (%d,%d)", dx, dy)
	}
	ax, ay := accelerate(50, 0)
	if ax <= 50 || ay != 0 {
		t.Errorf("fast motion not amplified: (%d,%d)", ax, ay)
	}
	ax, _ = accelerate(10000, 0)
	if ax > 3*10000 {
		t.Errorf("acceleration not capped: %d", ax)
	}
}

func TestNormalizeAbs(t *testing.T) {
	info := inputAbsInfo{Minimum: 0, Maximum: 1000}
	tests := []struct {
		value int32
		span  int
		want  int
	}{
		{0, 1920, 0},
		{500, 1920, 960},
		{1000, 1920, 1919},
		{-100, 1920, 0},
		{2000, 1920, 1919},
	}
	for _, tt := range tests {
		if got := normalizeAbs(tt.value, info, tt.span); got != tt.want {
			t.Errorf("normalizeAbs(%d, span=%d) = %d, want %d", tt.value, tt.span, got, tt.want)
		}
	}
	// A device without a usable range falls back to clamping.
	zero := inputAbsInfo{}
	if got := normalizeAbs(30, zero, 100); got != 30 {
		t.Errorf("clamp fallback = %d, want 30", got)
	}
}

// TestParseEventsPlatformLayout verifies the decoder follows the platform's
// timeval width instead of assuming the 64-bit input_event layout.
func TestParseEventsPlatformLayout(t *testing.T) {
	tvSize := int(unsafe.Sizeof(syscall.Timeval{}))
	buf := make([]byte, inputEventSize)
	if tvSize == 16 {
		binary.NativeEndian.PutUint64(buf[0:8], 1)
		binary.NativeEndian.PutUint64(buf[8:16], 500000)
	} else {
		binary.NativeEndian.PutUint32(buf[0:4], 1)
		binary.NativeEndian.PutUint32(buf[4:8], 500000)
	}
	binary.NativeEndian.PutUint16(buf[tvSize:tvSize+2], uint16(evKey))
	binary.NativeEndian.PutUint16(buf[tvSize+2:tvSize+4], uint16(keyA))
	binary.NativeEndian.PutUint32(buf[tvSize+4:tvSize+8], 1)

	out := make([]rawEvent, 1)
	if n := parseEvents(buf, out); n != 1 {
		t.Fatalf("parseEvents decoded %d events, want 1", n)
	}
	if out[0].Type != evKey || out[0].Code != keyA || out[0].Value != 1 {
		t.Fatalf("decoded event = %+v", out[0])
	}
	want := uint64(time.Second) + 500000*uint64(time.Microsecond)
	if out[0].TimeNS != want {
		t.Fatalf("TimeNS = %d, want %d", out[0].TimeNS, want)
	}
}

func TestKeyStateAndButtons(t *testing.T) {
	if keyState(0) != core.KeyReleased || keyState(1) != core.KeyPressed || keyState(2) != core.KeyPressed {
		t.Error("keyState mapping incorrect")
	}
	if !isPointerButton(0x110) || !isPointerButton(0x111) || isPointerButton(keyA) {
		t.Error("isPointerButton mapping incorrect")
	}
}
