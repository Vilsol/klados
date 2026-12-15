// Package vtparse is a VT500-series escape sequence parser: Paul Williams'
// DEC state machine (https://vt100.net/emu/dec_ansi_parser) with UTF-8
// decoding in the ground state, colon sub-parameters (SGR 38:2::r:g:b,
// 4:3), bounded OSC and DCS strings, and a fast path that hands runs of
// printable ASCII to the handler in one call. It allocates nothing per byte
// and keeps no state outside the Parser, so a sequence may be split across
// any number of Write calls.
package vtparse

import "unicode/utf8"

// Handler receives what the parser recognises. Slices passed to it are only
// valid during the call.
type Handler interface {
	// PrintASCII prints a run of bytes 0x20..0x7e.
	PrintASCII(b []byte)
	// Print prints one decoded non-ASCII rune (U+FFFD for invalid UTF-8).
	Print(r rune)
	// Execute runs a C0 control (BEL, BS, HT, LF, VT, FF, CR, SO, SI...).
	Execute(b byte)
	// CSI dispatches a control sequence. Params holds the parameters and the
	// private marker (? > < =); inter the intermediate bytes.
	CSI(p *Params, inter []byte, final byte)
	// ESC dispatches an escape sequence.
	ESC(inter []byte, final byte)
	// OSC dispatches an operating system command (without its terminator).
	OSC(data []byte)
	// DCS dispatches a device control string once it is terminated.
	DCS(p *Params, inter []byte, final byte, data []byte)
}

// Limits on what one sequence may hold. Excess parameters are dropped,
// excess string bytes too (the sequence still dispatches, truncated).
const (
	MaxParams    = 32
	MaxInter     = 4
	MaxOSC       = 1 << 20 // OSC 52 clipboard payloads can be large
	MaxDCS       = 1 << 16
	maxParamVal  = 65535
	paramDefault = -1
)

// Params are the numeric parameters of a CSI or DCS. A missing parameter
// is -1; Sub(i) reports that parameter i was introduced by a colon, so it
// belongs to the group of the parameter before it.
type Params struct {
	Marker byte // private marker '?', '>', '<', '=' or 0
	n      int
	v      [MaxParams]int32
	sub    uint32 // bit i: v[i] follows a colon
}

// Len is the number of parameters (at least 1 once a sequence started a
// parameter; an empty "CSI m" has Len 0).
func (p *Params) Len() int { return p.n }

// At returns parameter i, or def when it is missing or out of range. A
// zero parameter also counts as missing where the standard says so; that
// is the caller's choice (see AtNZ).
func (p *Params) At(i int, def int) int {
	if i >= p.n || p.v[i] < 0 {
		return def
	}
	return int(p.v[i])
}

// AtNZ is At with 0 treated as missing (cursor counts: CUU 0 moves 1).
func (p *Params) AtNZ(i int, def int) int {
	v := p.At(i, def)
	if v == 0 {
		return def
	}
	return v
}

// Raw returns parameter i as stored (-1 when missing).
func (p *Params) Raw(i int) int { return int(p.v[i]) }

// Sub reports whether parameter i was separated from i-1 by a colon.
func (p *Params) Sub(i int) bool { return i < p.n && p.sub&(1<<uint(i)) != 0 }

// GroupEnd returns the index after the colon group that starts at i.
func (p *Params) GroupEnd(i int) int {
	j := i + 1
	for j < p.n && p.Sub(j) {
		j++
	}
	return j
}

func (p *Params) reset() {
	p.Marker, p.n, p.sub = 0, 0, 0
}

type state uint8

const (
	sGround state = iota
	sEscape
	sEscapeInter
	sCSIEntry
	sCSIParam
	sCSIInter
	sCSIIgnore
	sDCSEntry
	sDCSParam
	sDCSInter
	sDCSPass
	sDCSIgnore
	sOSC
	sSOSString // SOS, PM, APC: consumed and ignored
)

// Parser is the state machine. The zero value is ready to use with a
// Handler set.
type Parser struct {
	H Handler

	st     state
	params Params
	inter  [MaxInter]byte
	ninter int
	// interOverflow marks a sequence with too many intermediates; it is
	// ignored at dispatch, as the DEC parser does.
	interOverflow bool
	// paramFull: parameters past MaxParams are being dropped.
	paramFull bool

	str      []byte // OSC or DCS payload
	strFinal byte   // DCS final byte
	strEsc   bool   // an ESC seen inside a string: ST if '\' follows

	// UTF-8 accumulation in the ground state.
	u8     [utf8.UTFMax]byte
	u8n    int
	u8need int
}

// Reset returns to the ground state, dropping any partial sequence.
func (p *Parser) Reset() {
	p.st = sGround
	p.u8n, p.u8need = 0, 0
	p.str = p.str[:0]
	p.strEsc = false
}

// InGround reports whether no sequence or UTF-8 character is pending.
func (p *Parser) InGround() bool { return p.st == sGround && p.u8n == 0 }

// Write feeds bytes; it never fails.
func (p *Parser) Write(b []byte) (int, error) {
	p.Feed(b)
	return len(b), nil
}

// Feed parses b.
func (p *Parser) Feed(b []byte) {
	h := p.H
	i := 0
	for i < len(b) {
		if p.st == sGround && p.u8n == 0 {
			// Fast path: a run of printable ASCII.
			j := i
			for j < len(b) && b[j] >= 0x20 && b[j] < 0x7f {
				j++
			}
			if j > i {
				h.PrintASCII(b[i:j])
				i = j
				continue
			}
		}
		c := b[i]
		i++
		p.byte1(c)
	}
}

func (p *Parser) byte1(c byte) {
	h := p.H
	// UTF-8 continuation in the ground state.
	if p.u8n > 0 {
		if c&0xC0 == 0x80 {
			p.u8[p.u8n] = c
			p.u8n++
			if p.u8n == p.u8need {
				r, _ := utf8.DecodeRune(p.u8[:p.u8n])
				p.u8n = 0
				h.Print(r)
			}
			return
		}
		// Truncated sequence: emit a replacement and reprocess c.
		p.u8n = 0
		h.Print(utf8.RuneError)
	}

	// "Anywhere" transitions.
	switch c {
	case 0x18, 0x1a: // CAN, SUB
		if p.st == sOSC || p.st == sDCSPass || p.st == sSOSString || p.st == sDCSIgnore {
			p.str = p.str[:0]
		}
		p.st = sGround
		if c == 0x1a {
			h.Print('�')
		}
		return
	case 0x1b:
		switch p.st {
		case sOSC, sDCSPass, sDCSIgnore, sSOSString:
			// Possibly ST (ESC \); decided on the next byte.
			if p.strEsc {
				// ESC ESC: the first terminates nothing useful; keep waiting.
				return
			}
			p.strEsc = true
			return
		}
		p.enterEscape()
		return
	}

	switch p.st {
	case sGround:
		switch {
		case c < 0x20:
			h.Execute(c)
		case c < 0x7f:
			var one [1]byte
			one[0] = c
			h.PrintASCII(one[:])
		case c == 0x7f:
			// DEL is ignored.
		default:
			p.utf8Start(c)
		}
	case sEscape:
		switch {
		case c < 0x20:
			h.Execute(c)
		case c < 0x30:
			p.collect(c)
			p.st = sEscapeInter
		case c == 'P':
			p.enterDCS()
		case c == '[':
			p.enterCSI()
		case c == ']':
			p.str = p.str[:0]
			p.strEsc = false
			p.st = sOSC
		case c == 'X' || c == '^' || c == '_':
			p.strEsc = false
			p.st = sSOSString
		case c < 0x7f:
			p.st = sGround
			h.ESC(p.inter[:p.ninter], c)
		}
	case sEscapeInter:
		switch {
		case c < 0x20:
			h.Execute(c)
		case c < 0x30:
			p.collect(c)
		case c < 0x7f:
			p.st = sGround
			if !p.interOverflow {
				h.ESC(p.inter[:p.ninter], c)
			}
		}
	case sCSIEntry, sCSIParam:
		switch {
		case c < 0x20:
			h.Execute(c)
		case c >= '0' && c <= '9':
			p.digit(c)
			p.st = sCSIParam
		case c == ';' || c == ':':
			p.sep(c == ':')
			p.st = sCSIParam
		case c >= 0x3c && c <= 0x3f:
			if p.st == sCSIEntry {
				p.params.Marker = c
				p.st = sCSIParam
			} else {
				p.st = sCSIIgnore
			}
		case c < 0x30:
			p.collect(c)
			p.st = sCSIInter
		case c < 0x7f:
			p.st = sGround
			if !p.interOverflow {
				h.CSI(&p.params, p.inter[:p.ninter], c)
			}
		}
	case sCSIInter:
		switch {
		case c < 0x20:
			h.Execute(c)
		case c < 0x30:
			p.collect(c)
		case c < 0x40:
			p.st = sCSIIgnore
		case c < 0x7f:
			p.st = sGround
			if !p.interOverflow {
				h.CSI(&p.params, p.inter[:p.ninter], c)
			}
		}
	case sCSIIgnore:
		switch {
		case c < 0x20:
			h.Execute(c)
		case c >= 0x40 && c < 0x7f:
			p.st = sGround
		}
	case sDCSEntry, sDCSParam:
		switch {
		case c < 0x20:
			// ignored
		case c >= '0' && c <= '9':
			p.digit(c)
			p.st = sDCSParam
		case c == ';' || c == ':':
			p.sep(c == ':')
			p.st = sDCSParam
		case c >= 0x3c && c <= 0x3f:
			if p.st == sDCSEntry {
				p.params.Marker = c
				p.st = sDCSParam
			} else {
				p.st = sDCSIgnore
			}
		case c < 0x30:
			p.collect(c)
			p.st = sDCSInter
		case c < 0x7f:
			p.strFinal = c
			p.str = p.str[:0]
			p.strEsc = false
			p.st = sDCSPass
		}
	case sDCSInter:
		switch {
		case c < 0x20:
		case c < 0x30:
			p.collect(c)
		case c < 0x40:
			p.st = sDCSIgnore
		case c < 0x7f:
			p.strFinal = c
			p.str = p.str[:0]
			p.strEsc = false
			p.st = sDCSPass
		}
	case sDCSPass:
		if p.strEsc {
			p.strEsc = false
			p.st = sGround
			if !p.interOverflow {
				h.DCS(&p.params, p.inter[:p.ninter], p.strFinal, p.str)
			}
			p.str = p.str[:0]
			if c != '\\' {
				p.enterEscape()
				p.byte1(c)
			}
			return
		}
		if len(p.str) < MaxDCS {
			p.str = append(p.str, c)
		}
	case sDCSIgnore, sSOSString:
		if p.strEsc {
			p.strEsc = false
			p.st = sGround
			if c != '\\' {
				p.enterEscape()
				p.byte1(c)
			}
		}
	case sOSC:
		if p.strEsc {
			p.strEsc = false
			p.st = sGround
			h.OSC(p.str)
			p.str = p.str[:0]
			if c != '\\' {
				p.enterEscape()
				p.byte1(c)
			}
			return
		}
		switch {
		case c == 0x07:
			p.st = sGround
			h.OSC(p.str)
			p.str = p.str[:0]
		case c < 0x20:
			// other C0 controls inside OSC are ignored
		default:
			if len(p.str) < MaxOSC {
				p.str = append(p.str, c)
			}
		}
	}
}

func (p *Parser) utf8Start(c byte) {
	var need int
	switch {
	case c&0xE0 == 0xC0 && c >= 0xC2:
		need = 2
	case c&0xF0 == 0xE0:
		need = 3
	case c&0xF8 == 0xF0 && c <= 0xF4:
		need = 4
	default:
		p.H.Print(utf8.RuneError)
		return
	}
	p.u8[0] = c
	p.u8n = 1
	p.u8need = need
}

func (p *Parser) enterEscape() {
	p.st = sEscape
	p.ninter = 0
	p.interOverflow = false
}

func (p *Parser) enterCSI() {
	p.st = sCSIEntry
	p.ninter = 0
	p.interOverflow, p.paramFull = false, false
	p.params.reset()
}

func (p *Parser) enterDCS() {
	p.st = sDCSEntry
	p.ninter = 0
	p.interOverflow, p.paramFull = false, false
	p.params.reset()
}

func (p *Parser) collect(c byte) {
	if p.ninter < MaxInter {
		p.inter[p.ninter] = c
		p.ninter++
	} else {
		p.interOverflow = true
	}
}

// digit adds a digit to the current parameter, opening it if needed.
func (p *Parser) digit(c byte) {
	pp := &p.params
	if pp.n == 0 {
		pp.n = 1
		pp.v[0] = paramDefault
	}
	if p.paramFull {
		return
	}
	i := pp.n - 1
	v := pp.v[i]
	if v < 0 {
		v = 0
	}
	v = v*10 + int32(c-'0')
	if v > maxParamVal {
		v = maxParamVal
	}
	pp.v[i] = v
}

// sep closes the current parameter and opens the next.
func (p *Parser) sep(colon bool) {
	pp := &p.params
	if pp.n == 0 {
		pp.n = 1
		pp.v[0] = paramDefault
	}
	if pp.n >= MaxParams {
		p.paramFull = true
		return
	}
	pp.v[pp.n] = paramDefault
	if colon {
		pp.sub |= 1 << uint(pp.n)
	}
	pp.n++
}
