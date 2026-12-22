package term

import (
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"

	"github.com/Vilsol/klados/internal/ui/term/vtparse"
)

// emu is the Terminal seen as the parser's handler, so the handler methods
// are not part of Terminal's API.
type emu Terminal

func (e *emu) t() *Terminal { return (*Terminal)(e) }

func (e *emu) PrintASCII(b []byte) { e.t().printASCII(b) }

func (e *emu) Print(r rune) { e.t().printRune(r) }

func (e *emu) Execute(b byte) {
	t := e.t()
	switch b {
	case 0x07:
		if t.opt.OnBell != nil {
			t.opt.OnBell()
		}
	case 0x08:
		// As xterm without reverse-wrap: from the pending-wrap position BS
		// moves left of the last column.
		if t.cur.x > 0 {
			t.cur.x--
		}
		t.cur.wrapPending = false
		t.markDirty(t.cur.y)
	case 0x09:
		t.tabForward(1)
	case 0x0a, 0x0b, 0x0c:
		t.index()
		if t.lnm {
			t.cur.x = 0
		}
		t.markDirty(t.cur.y)
	case 0x0d:
		t.cur.x = 0
		t.cur.wrapPending = false
		t.markDirty(t.cur.y)
	case 0x0e:
		t.cur.gl = 1
	case 0x0f:
		t.cur.gl = 0
	default:
		return
	}
	t.lastOK = false
}

func (e *emu) ESC(inter []byte, final byte) {
	t := e.t()
	if len(inter) == 1 {
		switch inter[0] {
		case '(', ')', '*', '+':
			g := int(inter[0] - '(')
			switch final {
			case '0':
				t.cur.charsets[g] = csDECGraphics
			case 'A':
				t.cur.charsets[g] = csUK
			default:
				t.cur.charsets[g] = csASCII
			}
		case '#':
			if final == '8' { // DECALN: fill with E
				for y := 0; y < t.rows; y++ {
					l := t.line(y)
					l.clusters = nil
					for x := range l.Cells {
						l.Cells[x] = Cell{R: 'E'}
					}
					l.Wrapped = false
				}
				t.top, t.bottom = 0, t.rows-1
				t.cur.origin = false
				t.moveTo(0, 0)
				t.allDirty = true
			}
		}
		return
	}
	if len(inter) > 0 {
		return
	}
	switch final {
	case '7':
		t.saveCursor()
	case '8':
		t.restoreCursor()
	case 'D':
		t.index()
	case 'E':
		t.index()
		t.cur.x = 0
	case 'H':
		t.tabs[t.cur.x] = true
	case 'M':
		t.reverseIndex()
	case 'c':
		cols, rows := t.cols, t.rows
		lines, bytes := t.sb.maxLines, t.sb.maxBytes
		ev := t.sb.end()
		t.reset(cols, rows)
		t.sb = newScrollback(lines, bytes, cols)
		t.sb.evicted = ev
		t.sel.clear()
		t.title = ""
	case '=':
		t.appKeypad = true
	case '>':
		t.appKeypad = false
	}
	t.lastOK = false
}

func (e *emu) CSI(p *vtparse.Params, inter []byte, final byte) {
	t := e.t()
	defer func() { t.lastOK = t.lastOK && final == 'm' }()
	if len(inter) > 0 {
		switch {
		case inter[0] == ' ' && final == 'q': // DECSCUSR
			t.cursorSet = true
			switch v := p.At(0, 0); v {
			case 0, 1:
				t.cursorStyle, t.cursorBlink = CursorBlock, true
			case 2:
				t.cursorStyle, t.cursorBlink = CursorBlock, false
			case 3:
				t.cursorStyle, t.cursorBlink = CursorUnderline, true
			case 4:
				t.cursorStyle, t.cursorBlink = CursorUnderline, false
			case 5:
				t.cursorStyle, t.cursorBlink = CursorBar, true
			case 6:
				t.cursorStyle, t.cursorBlink = CursorBar, false
			}
			t.markDirty(t.cur.y)
		case inter[0] == '!' && final == 'p': // DECSTR
			t.softReset()
		case inter[0] == '$' && final == 'p': // DECRQM
			mode := p.At(0, 0)
			priv := p.Marker == '?'
			m := ""
			if priv {
				m = "?"
			}
			t.reply(fmt.Sprintf("\x1b[%s%d;%d$y", m, mode, t.modeState(priv, mode)))
		}
		return
	}
	switch p.Marker {
	case '?':
		switch final {
		case 'h', 'l':
			for i := 0; i < p.Len(); i++ {
				t.setMode(true, p.At(i, 0), final == 'h')
			}
		case 'J':
			t.eraseDisplay(p.At(0, 0))
		case 'K':
			t.eraseLine(p.At(0, 0))
		case 'n':
			if p.At(0, 0) == 6 {
				y := t.cur.y
				if t.cur.origin {
					y -= t.top
				}
				t.reply(fmt.Sprintf("\x1b[?%d;%dR", y+1, t.cur.x+1))
			}
		}
		return
	case '>':
		switch final {
		case 'c': // secondary device attributes
			t.reply("\x1b[>0;276;0c")
		case 'q': // XTVERSION
			t.reply("\x1bP>|klados-terminal(0.1)\x1b\\")
		}
		return
	case '=':
		if final == 'c' {
			t.reply("\x1bP!|00000000\x1b\\")
		}
		return
	case '<':
		return
	}

	switch final {
	case '@':
		t.insertCells(t.cur.x, p.AtNZ(0, 1))
		t.cur.wrapPending = false
	case 'A':
		t.moveRel(0, -p.AtNZ(0, 1))
	case 'B', 'e':
		t.moveRel(0, p.AtNZ(0, 1))
	case 'C', 'a':
		t.moveRel(p.AtNZ(0, 1), 0)
	case 'D':
		t.moveRel(-p.AtNZ(0, 1), 0)
	case 'E':
		t.moveRel(0, p.AtNZ(0, 1))
		t.cur.x = 0
	case 'F':
		t.moveRel(0, -p.AtNZ(0, 1))
		t.cur.x = 0
	case 'G', '`':
		t.markDirty(t.cur.y)
		t.cur.x = min(max(p.AtNZ(0, 1)-1, 0), t.cols-1)
		t.cur.wrapPending = false
	case 'H', 'f':
		t.moveTo(p.AtNZ(1, 1)-1, p.AtNZ(0, 1)-1)
	case 'I':
		t.tabForward(p.AtNZ(0, 1))
	case 'J':
		t.eraseDisplay(p.At(0, 0))
	case 'K':
		t.eraseLine(p.At(0, 0))
	case 'L':
		t.insertLines(p.AtNZ(0, 1))
	case 'M':
		t.deleteLines(p.AtNZ(0, 1))
	case 'P':
		t.deleteCells(p.AtNZ(0, 1))
		t.cur.wrapPending = false
	case 'S':
		t.scrollUp(p.AtNZ(0, 1))
	case 'T':
		if p.Len() <= 1 {
			t.scrollDown(p.AtNZ(0, 1))
		}
	case 'X':
		t.eraseChars(p.AtNZ(0, 1))
		t.cur.wrapPending = false
	case 'Z':
		t.tabBack(p.AtNZ(0, 1))
	case 'b':
		t.repeat(p.AtNZ(0, 1))
	case 'c':
		if p.At(0, 0) == 0 {
			t.reply("\x1b[?62;22c")
		}
	case 'd':
		y := p.AtNZ(0, 1) - 1
		if t.cur.origin {
			y += t.top
		}
		t.markDirty(t.cur.y)
		t.cur.y = y
		t.cur.wrapPending = false
		t.clampCursor()
		t.markDirty(t.cur.y)
	case 'g':
		switch p.At(0, 0) {
		case 0:
			t.tabs[t.cur.x] = false
		case 3:
			clear(t.tabs)
		}
	case 'h', 'l':
		for i := 0; i < p.Len(); i++ {
			t.setMode(false, p.At(i, 0), final == 'h')
		}
	case 'm':
		t.cur.pen.ApplySGR(p)
		return
	case 'n':
		switch p.At(0, 0) {
		case 5:
			t.reply("\x1b[0n")
		case 6:
			y := t.cur.y
			if t.cur.origin {
				y -= t.top
			}
			t.reply(fmt.Sprintf("\x1b[%d;%dR", y+1, t.cur.x+1))
		}
	case 'r':
		top, bot := p.AtNZ(0, 1)-1, p.AtNZ(1, t.rows)-1
		bot = min(bot, t.rows-1)
		if top < bot {
			t.top, t.bottom = top, bot
			t.moveTo(0, 0)
		}
	case 's':
		t.saveCursor()
	case 'u':
		t.restoreCursor()
	case 't':
		switch p.At(0, 0) {
		case 18:
			t.reply(fmt.Sprintf("\x1b[8;%d;%dt", t.rows, t.cols))
		}
	}
}

func (e *emu) OSC(data []byte) {
	t := e.t()
	s := string(data)
	code, rest, _ := strings.Cut(s, ";")
	switch code {
	case "0", "2":
		rest = strings.Clone(rest[:min(len(rest), maxTitle)])
		t.title = rest
		if t.opt.OnTitle != nil {
			t.opt.OnTitle(rest)
		}
	case "1":
	case "7":
		t.cwd = strings.Clone(rest[:min(len(rest), maxLink)])
	case "8":
		params, uri, ok := strings.Cut(rest, ";")
		if !ok || uri == "" || len(rest) > maxLink {
			t.cur.pen.Link = 0
			return
		}
		id := ""
		for _, kv := range strings.Split(params, ":") {
			if v, ok := strings.CutPrefix(kv, "id="); ok {
				id = v
			}
		}
		t.cur.pen.Link = t.links.intern(id, uri)
	case "52":
		_, payload, ok := strings.Cut(rest, ";")
		if !ok || payload == "?" || t.opt.OnClipboard == nil {
			return
		}
		b, err := base64.StdEncoding.DecodeString(payload)
		if err == nil {
			t.opt.OnClipboard(string(b))
		}
	case "4":
		parts := strings.Split(rest, ";")
		for i := 0; i+1 < len(parts); i += 2 {
			n, err := strconv.Atoi(parts[i])
			if err != nil || n < 0 || n > 255 {
				continue
			}
			if parts[i+1] == "?" {
				t.reply(fmt.Sprintf("\x1b]4;%d;%s\x1b\\", n, xcolor(t.palette[n])))
			} else if c, ok := parseXColor(parts[i+1]); ok {
				t.palette[n] = c
				t.allDirty = true
			}
		}
	case "104":
		t.palette = t.theme
		t.allDirty = true
	case "10", "11", "12":
		if rest != "?" {
			return
		}
		c := map[string]uint32{"10": t.opt.DefaultFg, "11": t.opt.DefaultBg, "12": t.opt.CursorColor}[code]
		t.reply(fmt.Sprintf("\x1b]%s;%s\x1b\\", code, xcolor(c)))
	}
}

func (e *emu) DCS(p *vtparse.Params, inter []byte, final byte, data []byte) {
	t := e.t()
	switch {
	case len(inter) == 1 && inter[0] == '$' && final == 'q': // DECRQSS
		switch string(data) {
		case "r":
			t.reply(fmt.Sprintf("\x1bP1$r%d;%dr\x1b\\", t.top+1, t.bottom+1))
		case " q":
			v := map[CursorStyle]int{CursorBlock: 2, CursorUnderline: 4, CursorBar: 6}[t.cursorStyle]
			if t.cursorBlink {
				v--
			}
			t.reply(fmt.Sprintf("\x1bP1$r%d q\x1b\\", v))
		case "m":
			t.reply("\x1bP1$r0m\x1b\\")
		default:
			t.reply("\x1bP0$r\x1b\\")
		}
	case len(inter) == 1 && inter[0] == '+' && final == 'q': // XTGETTCAP
		t.reply("\x1bP0+r\x1b\\")
	}
}

func xcolor(c uint32) string {
	r, g, b := c>>16&0xff, c>>8&0xff, c&0xff
	return fmt.Sprintf("rgb:%02x%02x/%02x%02x/%02x%02x", r, r, g, g, b, b)
}

func parseXColor(s string) (uint32, bool) {
	if v, ok := strings.CutPrefix(s, "#"); ok && len(v) == 6 {
		n, err := strconv.ParseUint(v, 16, 32)
		return uint32(n), err == nil
	}
	if v, ok := strings.CutPrefix(s, "rgb:"); ok {
		parts := strings.Split(v, "/")
		if len(parts) != 3 {
			return 0, false
		}
		var c uint32
		for _, part := range parts {
			n, err := strconv.ParseUint(part, 16, 32)
			if err != nil || len(part) == 0 || len(part) > 4 {
				return 0, false
			}
			// scale to 8 bits
			n = n * 255 / (1<<(4*uint(len(part))) - 1)
			c = c<<8 | uint32(n)
		}
		return c, true
	}
	return 0, false
}

// maxLink and maxTitle are the most bytes of a hyperlink with its parameters, and
// of a title: what a browser opens, and what VTE keeps.
const (
	maxLink  = 2083
	maxTitle = 1024
)

// linkTable interns OSC 8 hyperlinks. Ids are 16 bits; when they run out
// the table starts over, and older cells may then point at a newer link
// (documented limit).
type linkTable struct {
	ids  map[string]uint16
	uris []string
}

func (lt *linkTable) intern(id, uri string) uint16 {
	key := id + "\x00" + uri
	if v, ok := lt.ids[key]; ok {
		return v
	}
	if lt.ids == nil || len(lt.uris) >= 65535 {
		lt.ids = map[string]uint16{}
		lt.uris = []string{""}
	}
	lt.uris = append(lt.uris, uri)
	v := uint16(len(lt.uris) - 1)
	lt.ids[key] = v
	return v
}

// LinkURI returns a hyperlink's target (caller holds the lock).
func (t *Terminal) LinkURI(id uint16) string {
	if int(id) < len(t.links.uris) {
		return t.links.uris[id]
	}
	return ""
}
