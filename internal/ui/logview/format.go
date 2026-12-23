package logview

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/Vilsol/klados/internal/ui/term"
)

const (
	// coloured is how much of a line is looked at for colours, and headLen for its
	// format and level: enough for what anybody reads of it.
	coloured, headLen = 16 << 10, 400
	// Of a line that is opened so many fields are shown, with so many bytes of each
	// value, no further to the right than deepest levels.
	mostFields, longest, deepest = 1000, 4 << 10, 20
)

// The colours of the parts of a line, and those of its level.
var (
	inkKey    = term.Run{Fg: term.Indexed(12)}
	inkNumber = term.Run{Fg: term.Indexed(13)}
	inkFaint  = term.Run{Fg: faint}
	inkBad    = term.Run{Fg: term.Indexed(9), Attr: term.AttrBold}
	inkWarn   = term.Run{Fg: term.Indexed(11)}
	inkInfo   = term.Run{Fg: term.Indexed(10)}
	inkDebug  = term.Run{Fg: term.Indexed(14)}
)

// levelInks are the words for levels.
var levelInks = map[string]term.Run{
	"panic": inkBad, "fatal": inkBad, "error": inkBad, "err": inkBad, "critical": inkBad, "crit": inkBad, "alert": inkBad, "emergency": inkBad, "emerg": inkBad, "severe": inkBad,
	"warning": inkWarn, "warn": inkWarn,
	"notice": inkInfo, "info": inkInfo, "information": inkInfo,
	"debug": inkDebug, "trace": inkDebug, "verbose": inkDebug,
}

// inks are the runs of a line, from its start on.
type inks struct{ runs []term.Run }

func (k *inks) ink(from, to int, style term.Run) {
	if from >= to || style == (term.Run{}) {
		return
	}
	if n := len(k.runs); n == 0 && from > 0 {
		k.runs = append(k.runs, term.Run{})
	} else if n > 0 && int(k.runs[n-1].Off) == from {
		k.runs = k.runs[:n-1]
	}
	style.Off = uint32(from)
	k.runs = append(k.runs, style, term.Run{Off: uint32(to)})
}

// highlight finds the format of a line by looking at it, and colours its parts.
func highlight(text string) []term.Run {
	var k inks
	line := text[:min(len(text), coloured)]
	switch {
	case beginsJSON(line):
		k.json(line)
	case k.klog(line), k.access(line), k.logfmt(line, 2):
	default:
		k.level(line)
	}
	return k.runs
}

func beginsJSON(text string) bool {
	text = strings.TrimLeft(text, " ")
	if text == "" || text[0] != '{' {
		return isJSON(text)
	}
	rest := strings.TrimLeft(text[1:], " ")
	return rest != "" && (rest[0] == '"' || rest[0] == '}')
}

// isJSON says whether a line is an object or a list, all of it.
func isJSON(text string) bool {
	text = strings.TrimSpace(text)
	n := len(text)
	return n > 2 && (text[0] == '{' && text[n-1] == '}' || text[0] == '[' && text[n-1] == ']') && json.Valid([]byte(text))
}

func quoted(s string, i int) int {
	for i++; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return len(s)
}

func (k *inks) json(s string) {
	depth, key := 0, ""
	for i := 0; i < len(s); {
		from := i
		switch c := s[i]; {
		case c == '{' || c == '[' || c == '}' || c == ']' || c == ',' || c == ':':
			if i++; c == '{' || c == '[' {
				depth++
			} else if c == '}' || c == ']' {
				depth--
			}
			k.ink(from, i, inkFaint)
		case c == '"':
			i = quoted(s, i)
			next := i
			for next < len(s) && s[next] == ' ' {
				next++
			}
			word := strings.Trim(s[from:i], `"`)
			if next < len(s) && s[next] == ':' {
				k.ink(from, i, inkKey)
				key = word
			} else if depth == 1 {
				k.ink(from, i, valueInk(key, word))
			}
		case isWord(c) || c == '-':
			for i < len(s) && (isWord(s[i]|0x20) || s[i] == '-' || s[i] == '+' || s[i] == '.') {
				i++
			}
			style := inkNumber
			if own := valueInk(key, s[from:i]); depth == 1 && own != (term.Run{}) {
				style = own
			}
			k.ink(from, i, style)
		default:
			i++
		}
	}
}

// valueInk is the colour of a value that is a level or a time, by its key.
func valueInk(key, value string) term.Run {
	switch strings.ToLower(key) {
	case "level", "lvl", "severity", "log.level", "loglevel", "log_level", "levelname", "@level", "l":
		if n, err := strconv.Atoi(value); err == nil && n >= 10 && n < 100 { // as pino writes them
			return [...]term.Run{inkDebug, inkDebug, inkInfo, inkWarn, inkBad, inkBad}[min(n/10, 6)-1]
		}
		return levelInks[strings.ToLower(value)]
	case "time", "ts", "timestamp", "@timestamp", "t", "datetime":
		return inkFaint
	}
	return term.Run{}
}

func isKey(c byte) bool {
	return isWord(c) || isWord(c|0x20) || c == '.' || c == '-' || c == '/' || c == '@'
}

// logfmt colours the pairs of a line, if it has as many at least.
func (k *inks) logfmt(s string, least int) bool {
	type pair struct{ key, eq, end int }
	var pairs []pair
	for i := 0; i < len(s); {
		key := i
		for i < len(s) && isKey(s[i]) {
			i++
		}
		if i == key || i == len(s) || s[i] != '=' {
			for i < len(s) && s[i] != ' ' {
				i++
			}
		} else {
			p := pair{key: key, eq: i}
			if i++; i < len(s) && s[i] == '"' {
				i = quoted(s, i)
			}
			for i < len(s) && s[i] != ' ' {
				i++
			}
			p.end = i
			pairs = append(pairs, p)
		}
		for i < len(s) && s[i] == ' ' {
			i++
		}
	}
	if len(pairs) < least {
		return false
	}
	for _, p := range pairs {
		k.ink(p.key, p.eq, inkKey)
		k.ink(p.eq, p.eq+1, inkFaint)
		value := s[p.eq+1 : p.end]
		style := valueInk(s[p.key:p.eq], strings.Trim(value, `"`))
		if _, err := strconv.ParseFloat(value, 64); err == nil && style == (term.Run{}) {
			style = inkNumber
		}
		k.ink(p.eq+1, p.end, style)
	}
	return true
}

// klog colours a line like "I1222 08:15:30.123456    1 main.go:42] text key=value".
func (k *inks) klog(s string) bool {
	head, _, ok := strings.Cut(s[:min(len(s), headLen)], "] ")
	if !ok || len(head) < 16 || strings.IndexByte("IWEF", head[0]) < 0 || !digits(head[1:5]) || head[5] != ' ' || head[8] != ':' || head[11] != ':' {
		return false
	}
	k.ink(0, 1, map[byte]term.Run{'I': inkInfo, 'W': inkWarn, 'E': inkBad, 'F': inkBad}[s[0]])
	k.ink(1, len(head)+1, inkFaint)
	rest := inks{}
	rest.logfmt(s[len(head)+2:], 1)
	for _, r := range rest.runs {
		if r.Off += uint32(len(head) + 2); len(k.runs) > 0 && k.runs[len(k.runs)-1].Off == r.Off {
			k.runs = k.runs[:len(k.runs)-1]
		}
		k.runs = append(k.runs, r)
	}
	return true
}

func digits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// access colours a line of an access log: the common and the combined format, and
// that of Envoy, which begins with the time.
func (k *inks) access(s string) bool {
	from := strings.IndexByte(s[:min(len(s), headLen)], '[')
	if from < 0 || from > 0 && strings.Count(s[:from], " ") != 3 {
		return false
	}
	to := strings.IndexByte(s[from:], ']')
	if to += from + 1; to <= from || to+2 >= len(s) || s[to] != ' ' || s[to+1] != '"' {
		return false
	}
	ask := to + 1
	end := quoted(s, ask)
	if end+4 > len(s) || s[end] != ' ' || !digits(s[end+1:end+4]) || end+4 < len(s) && s[end+4] != ' ' {
		return false
	}
	if host := strings.IndexByte(s, ' '); from > 0 {
		k.ink(0, host, inkKey)
	}
	k.ink(from, to, inkFaint)
	if method := strings.IndexByte(s[ask:end], ' '); method > 0 {
		k.ink(ask+1, ask+method, inkNumber)
	}
	status := map[byte]term.Run{'3': inkDebug, '4': inkWarn, '5': inkBad}
	style, ok := status[s[end+1]]
	if !ok {
		style = inkInfo
	}
	k.ink(end+1, end+4, style)
	return true
}

// level colours the first word for a level near the start of a line that has no
// format: "ERROR", "[warn]".
func (k *inks) level(text string) {
	head := lowerASCII(text[:min(len(text), 160)])
	for i := 0; i < len(head); i++ {
		if !isWord(head[i]) {
			continue
		}
		from := i
		for i < len(head) && isWord(head[i]) {
			i++
		}
		if style, ok := levelInks[head[from:i]]; ok {
			k.ink(from, i, style)
			return
		}
	}
}

func isWord(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' }

// fields are those of a line that is JSON, a row for each.
type fields struct {
	rows []term.StyledLine
	deep int
}

// fieldsOf reads them without going down into the stack, however deep they lie,
// and no more than are shown.
func fieldsOf(text string) []term.StyledLine {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var (
		out  fields
		in   []bool // of what is open, whether it is an object
		key  string
		keys bool // a key is next
		left string
	)
	begin := func() string {
		if len(in) == 0 {
			return ""
		} else if in[len(in)-1] {
			return key + ": "
		}
		return "- "
	}
	for len(out.rows) < mostFields {
		t, err := dec.Token()
		if err != nil {
			return out.rows
		}
		switch t := t.(type) {
		case json.Delim:
			if t == '}' || t == ']' {
				in = in[:len(in)-1]
				break
			}
			if name := begin(); name != "" {
				if left = ""; !dec.More() {
					left = string(t) + map[json.Delim]string{'{': "}", '[': "]"}[t]
				}
				out.add(len(in)-1, name, left, inkFaint)
			}
			in = append(in, t == '{')
		case string:
			if keys {
				key, keys = visible(t), false
				continue
			}
			style := valueInk(key, t)
			if len(in) != 1 {
				style = term.Run{}
			}
			for i, part := range strings.Split(short(t), "\n") {
				name := begin()
				if i == 0 && looksOther(t) {
					part = strconv.Quote(part)
				} else if part = visible(part); i > 0 {
					name = strings.Repeat(" ", len(name))
				}
				out.add(len(in)-1, name, part, style)
			}
		default:
			value, style := fmt.Sprint(t), valueInk(key, fmt.Sprint(t))
			if t == nil {
				value = "null"
			}
			if style == (term.Run{}) || len(in) != 1 {
				style = inkNumber
			}
			out.add(len(in)-1, begin(), short(value), style)
		}
		keys = len(in) > 0 && in[len(in)-1]
	}
	out.rows = append(out.rows[:mostFields], term.StyledLine{Text: "… there is more: copy the line to have all of it", Runs: noteStyle})
	return out.rows
}

func (f *fields) add(deep int, name, value string, style term.Run) {
	begin := strings.Repeat("  ", min(deep, deepest)+1)
	var k inks
	k.ink(len(begin), len(begin)+len(name), inkKey)
	k.ink(len(begin)+len(name), len(begin)+len(name)+len(value), style)
	f.rows = append(f.rows, term.StyledLine{Text: begin + name + value, Runs: k.runs})
}

// looksOther says whether a string would be taken for another value without its
// quotes.
func looksOther(s string) bool {
	return s == "" || s == "null" || s == "true" || s == "false" || json.Valid([]byte(s)) && (s[0] == '-' || digits(s[:1]))
}

func short(s string) string {
	if len(s) <= longest {
		return s
	}
	return strings.ToValidUTF8(s[:longest], "") + fmt.Sprintf("… (%d bytes more)", len(s)-longest)
}

// visible is a text whose control characters, but for tabs, and what turns its
// direction are written as JSON writes them.
func visible(s string) string {
	s = strings.ReplaceAll(s, "\t", "    ")
	hidden := func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }
	if strings.IndexFunc(s, hidden) < 0 {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if hidden(r) {
			fmt.Fprintf(&b, `\u%04x`, r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
