package input

import "lumen/core"

// Evdev KEY_* codes used by the keymap. Values come from
// linux/input-event-codes.h and are stable ABI.
const (
	keyEscape     = 1
	key1          = 2
	key0          = 11
	keyMinus      = 12
	keyEqual      = 13
	keyBackspace  = 14
	keyTab        = 15
	keyQ          = 16
	keyW          = 17
	keyP          = 25
	keyLeftBrace  = 26
	keyRightBrace = 27
	keyEnter      = 28
	keyLeftCtrl   = 29
	keyA          = 30
	keyS          = 31
	keyL          = 38
	keySemicolon  = 39
	keyApostrophe = 40
	keyGrave      = 41
	keyLeftShift  = 42
	keyBackslash  = 43
	keyZ          = 44
	keyN          = 49
	keyM          = 50
	keyComma      = 51
	keyDot        = 52
	keySlash      = 53
	keyRightShift = 54
	keyKPAsterisk = 55
	keyLeftAlt    = 56
	keySpace      = 57
	keyCapsLock   = 58
	keyF1         = 59
	keyF11        = 87
	keyF12        = 88
	keyNumLock    = 69
	keyScrollLock = 70
	keyRightCtrl  = 97
	keyRightAlt   = 100
	keyHome       = 102
	keyUp         = 103
	keyPageUp     = 104
	keyLeft       = 105
	keyRight      = 106
	keyEnd        = 107
	keyDown       = 108
	keyPageDown   = 109
	keyInsert     = 110
	keyDelete     = 111
	keyLeftMeta   = 125
	keyRightMeta  = 126
)

// XKB/X11 keysyms (X11/keysymdef.h). ASCII characters stay in the Latin-1
// range; function keys and editing keys live in the 0xff00 block.
const (
	xkBackSpace  = 0xff08
	xkTab        = 0xff09
	xkReturn     = 0xff0d
	xkEscape     = 0xff1b
	xkDelete     = 0xffff
	xkHome       = 0xff50
	xkLeft       = 0xff51
	xkUp         = 0xff52
	xkRight      = 0xff53
	xkDown       = 0xff54
	xkPageUp     = 0xff55
	xkPageDown   = 0xff56
	xkEnd        = 0xff57
	xkInsert     = 0xff63
	xkNumLock    = 0xff7f
	xkShiftL     = 0xffe1
	xkShiftR     = 0xffe2
	xkCtrlL      = 0xffe3
	xkCtrlR      = 0xffe4
	xkCapsLock   = 0xffe5
	xkAltL       = 0xffe9
	xkAltR       = 0xffea
	xkSuperL     = 0xffeb
	xkSuperR     = 0xffec
	xkScrollLock = 0xff14
	xkF1         = 0xffbe
)

// Letter keys in evdev follow the QWERTY physical order, not alphabetical,
// and split into three contiguous runs.
var letterRuns = []struct {
	first uint32
	chars string
}{
	{keyQ, "qwertyuiop"},
	{keyA, "asdfghjkl"},
	{keyZ, "zxcvbnm"},
}

// keySyms maps an evdev keycode to its base (unshifted) XKB-style keysym.
// Printable keys keep their ASCII value, so clients can treat the keysym as
// a Unicode code point directly.
var keySyms = func() map[uint32]uint32 {
	m := map[uint32]uint32{
		keyEscape: xkEscape, keyBackspace: xkBackSpace, keyTab: xkTab,
		keyEnter: xkReturn, keyLeftCtrl: xkCtrlL, keyRightCtrl: xkCtrlR,
		keyLeftShift: xkShiftL, keyRightShift: xkShiftR,
		keyLeftAlt: xkAltL, keyRightAlt: xkAltR,
		keyLeftMeta: xkSuperL, keyRightMeta: xkSuperR,
		keyCapsLock: xkCapsLock, keyNumLock: xkNumLock, keyScrollLock: xkScrollLock,
		keyHome: xkHome, keyUp: xkUp, keyPageUp: xkPageUp, keyLeft: xkLeft,
		keyRight: xkRight, keyEnd: xkEnd, keyDown: xkDown, keyPageDown: xkPageDown,
		keyInsert: xkInsert, keyDelete: xkDelete,
		keyMinus: '-', keyEqual: '=', keyLeftBrace: '[', keyRightBrace: ']',
		keySemicolon: ';', keyApostrophe: '\'', keyGrave: '`', keyBackslash: '\\',
		keyComma: ',', keyDot: '.', keySlash: '/', keySpace: ' ', keyKPAsterisk: '*',
	}
	for i := uint32(0); i < 10; i++ {
		m[key1+i] = '1' + i
	}
	// KEY_F1..KEY_F10 are contiguous; F11/F12 jump to 87/88.
	for i := uint32(0); i < 10; i++ {
		m[keyF1+i] = xkF1 + i
	}
	m[keyF11] = xkF1 + 10
	m[keyF12] = xkF1 + 11
	for _, run := range letterRuns {
		for i := uint32(0); i < uint32(len(run.chars)); i++ {
			m[run.first+i] = uint32(run.chars[i])
		}
	}
	return m
}()

// keyChars holds the (unshifted, shifted) character pair for printable keys.
var keyChars = func() map[uint32][2]rune {
	m := map[uint32][2]rune{
		keyMinus: {'-', '_'}, keyEqual: {'=', '+'}, keyLeftBrace: {'[', '{'},
		keyRightBrace: {']', '}'}, keySemicolon: {';', ':'},
		keyApostrophe: {'\'', '"'}, keyGrave: {'`', '~'}, keyBackslash: {'\\', '|'},
		keyComma: {',', '<'}, keyDot: {'.', '>'}, keySlash: {'/', '?'},
		keySpace: {' ', ' '},
	}
	digits := "1234567890"
	shifted := "!@#$%^&*()"
	for i := uint32(0); i < 10; i++ {
		m[key1+i] = [2]rune{rune(digits[i]), rune(shifted[i])}
	}
	for _, run := range letterRuns {
		for i := uint32(0); i < uint32(len(run.chars)); i++ {
			lo := rune(run.chars[i])
			m[run.first+i] = [2]rune{lo, lo - 32}
		}
	}
	return m
}()

func isLetterCode(code uint32) bool {
	for _, run := range letterRuns {
		if code >= run.first && code < run.first+uint32(len(run.chars)) {
			return true
		}
	}
	return false
}

// keyToKeysym translates an evdev keycode and the current modifier mask into
// an XKB-style keysym. Unknown codes return 0.
func keyToKeysym(code uint32, mods uint32) uint32 {
	base, ok := keySyms[code]
	if !ok {
		return 0
	}
	// For printable keys the keysym follows the effective character.
	if ch, ok := keyChar(code, mods); ok && ch >= 0x20 && ch <= 0x7e {
		return uint32(ch)
	}
	return base
}

// keyChar returns the UTF-8 character produced by a key under mods.
// Caps Lock only affects letters; Shift selects the shifted symbol.
func keyChar(code uint32, mods uint32) (rune, bool) {
	pair, ok := keyChars[code]
	if !ok {
		return 0, false
	}
	index := 0
	if mods&core.ModShift != 0 {
		index = 1
	}
	if mods&core.ModCaps != 0 && isLetterCode(code) {
		index ^= 1
	}
	return pair[index], true
}

// keyText is the UTF-8 text result for a key press. Control keys that map to
// a printable character (Enter, Tab) are included for shell consumers.
func keyText(code uint32, mods uint32) string {
	if ch, ok := keyChar(code, mods); ok {
		return string(ch)
	}
	switch code {
	case keyEnter:
		return "\n"
	case keyTab:
		return "\t"
	}
	return ""
}

// keyboardState tracks the modifier bitmask shared by all keyboard devices.
type keyboardState struct {
	mods uint32
	down map[uint32]bool
}

func newKeyboardState() *keyboardState {
	return &keyboardState{down: make(map[uint32]bool)}
}

// update applies a key transition and returns the new modifier mask. Repeated
// press events (evdev value 2) do not re-toggle Caps Lock because only real
// key edges are processed.
func (k *keyboardState) update(code uint32, state core.KeyState) uint32 {
	pressed := state == core.KeyPressed
	if k.down[code] == pressed {
		return k.mods // repeated event, no state change
	}
	k.down[code] = pressed

	var bit uint32
	switch code {
	case keyLeftShift, keyRightShift:
		bit = core.ModShift
	case keyLeftCtrl, keyRightCtrl:
		bit = core.ModControl
	case keyLeftAlt, keyRightAlt:
		bit = core.ModAlt
	case keyLeftMeta, keyRightMeta:
		bit = core.ModSuper
	case keyCapsLock:
		if pressed {
			k.mods ^= core.ModCaps
		}
		return k.mods
	}
	if bit != 0 {
		if pressed {
			k.mods |= bit
		} else {
			k.mods &^= bit
		}
	}
	return k.mods
}
