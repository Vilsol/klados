package terminal

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// Key is a non-text key.
type Key uint8

const (
	KeyNone Key = iota
	KeyEnter
	KeyTab
	KeyBackspace
	KeyEscape
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyHome
	KeyEnd
	KeyPageUp
	KeyPageDown
	KeyInsert
	KeyDelete
	KeyF1
	KeyF2
	KeyF3
	KeyF4
	KeyF5
	KeyF6
	KeyF7
	KeyF8
	KeyF9
	KeyF10
	KeyF11
	KeyF12
)

// Mod are keyboard modifiers.
type Mod uint8

const (
	ModShift Mod = 1 << iota
	ModAlt
	ModCtrl
	ModSuper
)

// xterm's modifier parameter: 1 + shift + 2 alt + 4 ctrl + 8 meta.
func (m Mod) param() int {
	p := 1
	if m&ModShift != 0 {
		p++
	}
	if m&ModAlt != 0 {
		p += 2
	}
	if m&ModCtrl != 0 {
		p += 4
	}
	if m&ModSuper != 0 {
		p += 8
	}
	return p
}

// EncodeKey returns what xterm sends for a key in the current modes (nil
// for keys it does not send).
func (t *Terminal) EncodeKey(k Key, m Mod) []byte {
	t.mu.Lock()
	app, lnm := t.appCursor, t.lnm
	t.mu.Unlock()
	return encodeKey(k, m, app, lnm)
}

func encodeKey(k Key, m Mod, appCursor, lnm bool) []byte {
	mods := m &^ ModSuper
	csiLetter := func(c byte) []byte {
		if mods != 0 {
			return []byte("\x1b[1;" + strconv.Itoa(mods.param()) + string(c))
		}
		if appCursor {
			return []byte{0x1b, 'O', c}
		}
		return []byte{0x1b, '[', c}
	}
	tilde := func(n int) []byte {
		if mods != 0 {
			return []byte("\x1b[" + strconv.Itoa(n) + ";" + strconv.Itoa(mods.param()) + "~")
		}
		return []byte("\x1b[" + strconv.Itoa(n) + "~")
	}
	ss3 := func(c byte) []byte {
		if mods != 0 {
			return []byte("\x1b[1;" + strconv.Itoa(mods.param()) + string(c))
		}
		return []byte{0x1b, 'O', c}
	}
	alt := func(b []byte) []byte {
		if m&ModAlt != 0 {
			return append([]byte{0x1b}, b...)
		}
		return b
	}
	switch k {
	case KeyEnter:
		if lnm {
			return alt([]byte("\r\n"))
		}
		return alt([]byte{'\r'})
	case KeyTab:
		if m&ModShift != 0 {
			return []byte("\x1b[Z")
		}
		return alt([]byte{'\t'})
	case KeyBackspace:
		if m&ModCtrl != 0 {
			return alt([]byte{0x08})
		}
		return alt([]byte{0x7f})
	case KeyEscape:
		return alt([]byte{0x1b})
	case KeyUp:
		return csiLetter('A')
	case KeyDown:
		return csiLetter('B')
	case KeyRight:
		return csiLetter('C')
	case KeyLeft:
		return csiLetter('D')
	case KeyHome:
		return csiLetter('H')
	case KeyEnd:
		return csiLetter('F')
	case KeyInsert:
		return tilde(2)
	case KeyDelete:
		return tilde(3)
	case KeyPageUp:
		return tilde(5)
	case KeyPageDown:
		return tilde(6)
	case KeyF1, KeyF2, KeyF3, KeyF4:
		return ss3("PQRS"[k-KeyF1])
	case KeyF5, KeyF6, KeyF7, KeyF8, KeyF9, KeyF10, KeyF11, KeyF12:
		return tilde([]int{15, 17, 18, 19, 20, 21, 23, 24}[k-KeyF5])
	}
	return nil
}

// EncodeRune returns what a typed character sends: Ctrl turns letters and
// a few symbols into C0 controls, Alt prefixes ESC.
func EncodeRune(r rune, m Mod) []byte {
	var out []byte
	if m&ModAlt != 0 {
		out = append(out, 0x1b)
	}
	if m&ModCtrl != 0 {
		if c, ok := ctrlByte(r); ok {
			return append(out, c)
		}
	}
	return utf8.AppendRune(out, r)
}

func ctrlByte(r rune) (byte, bool) {
	switch {
	case r >= 'a' && r <= 'z':
		return byte(r-'a') + 1, true
	case r >= 'A' && r <= 'Z':
		return byte(r-'A') + 1, true
	case r == '@' || r == ' ' || r == '2':
		return 0, true
	case r == '[' || r == '3':
		return 0x1b, true
	case r == '\\' || r == '4':
		return 0x1c, true
	case r == ']' || r == '5':
		return 0x1d, true
	case r == '^' || r == '6':
		return 0x1e, true
	case r == '_' || r == '/' || r == '7':
		return 0x1f, true
	case r == '?' || r == '8':
		return 0x7f, true
	}
	return 0, false
}

// EncodePaste wraps pasted text for the program: line ends become CR (as
// a terminal's Enter), and with bracketed paste the text is framed so the
// program knows it was pasted. An embedded end marker is removed, so a
// pasted text cannot end the paste early and run as typed commands.
func (t *Terminal) EncodePaste(s string) []byte {
	t.mu.Lock()
	bp := t.bracketedPaste
	t.mu.Unlock()
	s = strings.ReplaceAll(s, "\r\n", "\r")
	s = strings.ReplaceAll(s, "\n", "\r")
	if !bp {
		return []byte(s)
	}
	s = strings.ReplaceAll(s, "\x1b[201~", "")
	s = strings.ReplaceAll(s, "\x1b[200~", "")
	return []byte("\x1b[200~" + s + "\x1b[201~")
}

// EncodeFocus is the focus report for a gained or lost focus (nil unless
// the program asked for them, mode 1004).
func (t *Terminal) EncodeFocus(in bool) []byte {
	t.mu.Lock()
	on := t.focusEvent
	t.mu.Unlock()
	if !on {
		return nil
	}
	if in {
		return []byte("\x1b[I")
	}
	return []byte("\x1b[O")
}

// MouseButton is a mouse button or wheel direction.
type MouseButton uint8

const (
	MouseLeft MouseButton = iota
	MouseMiddle
	MouseRight
	MouseNoButton // motion without a button
	MouseWheelUp
	MouseWheelDown
)

// MouseAction says what happened.
type MouseAction uint8

const (
	MousePress MouseAction = iota
	MouseRelease
	MouseMotion
)

// MouseReporting reports whether a program receives mouse events (a
// widget then sends them instead of selecting, unless Shift is held).
func (t *Terminal) MouseReporting() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.mouse != MouseOff
}

// EncodeMouse returns the report for a mouse event at screen cell (col,
// row), or nil when the current mode does not report it.
func (t *Terminal) EncodeMouse(a MouseAction, b MouseButton, col, row int, m Mod) []byte {
	t.mu.Lock()
	mode, enc := t.mouse, t.mouseEnc
	t.mu.Unlock()
	return encodeMouse(mode, enc, a, b, col, row, m)
}

func encodeMouse(mode MouseMode, enc MouseEncoding, a MouseAction, b MouseButton, col, row int, m Mod) []byte {
	if mode == MouseOff {
		return nil
	}
	wheel := b == MouseWheelUp || b == MouseWheelDown
	switch mode {
	case MouseX10:
		if a != MousePress {
			return nil
		}
	case MouseClicks:
		if a == MouseMotion {
			return nil
		}
	case MouseDrag:
		if a == MouseMotion && b == MouseNoButton {
			return nil
		}
	}
	if wheel && a == MouseRelease {
		return nil
	}
	var cb int
	switch b {
	case MouseLeft:
		cb = 0
	case MouseMiddle:
		cb = 1
	case MouseRight:
		cb = 2
	case MouseNoButton:
		cb = 3
	case MouseWheelUp:
		cb = 64
	case MouseWheelDown:
		cb = 65
	}
	if a == MouseRelease && enc != MouseEncSGR {
		cb = 3
	}
	if a == MouseMotion {
		cb += 32
	}
	if mode != MouseX10 {
		if m&ModShift != 0 {
			cb += 4
		}
		if m&ModAlt != 0 {
			cb += 8
		}
		if m&ModCtrl != 0 {
			cb += 16
		}
	}
	x, y := col+1, row+1
	switch enc {
	case MouseEncSGR:
		end := "M"
		if a == MouseRelease {
			end = "m"
		}
		return []byte("\x1b[<" + strconv.Itoa(cb) + ";" + strconv.Itoa(x) + ";" + strconv.Itoa(y) + end)
	case MouseEncURXVT:
		return []byte("\x1b[" + strconv.Itoa(32+cb) + ";" + strconv.Itoa(x) + ";" + strconv.Itoa(y) + "M")
	case MouseEncUTF8:
		out := []byte("\x1b[M")
		out = utf8.AppendRune(out, rune(32+cb))
		out = utf8.AppendRune(out, rune(32+min(x, 2015)))
		return utf8.AppendRune(out, rune(32+min(y, 2015)))
	}
	if x > 223 || y > 223 {
		return nil // not encodable in X10 form
	}
	return []byte{0x1b, '[', 'M', byte(32 + cb), byte(32 + x), byte(32 + y)}
}

// WheelAsArrows reports that wheel events should become cursor keys: the
// alternate screen with alternate scroll mode (1007) and no mouse
// reporting, so wheeling scrolls in less and man.
func (t *Terminal) WheelAsArrows() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.altActive && t.altScroll && t.mouse == MouseOff
}
