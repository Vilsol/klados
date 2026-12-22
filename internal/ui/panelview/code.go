package panelview

import (
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/ui/editor/yamlsyn"
)

// Kind of a Token.
type Kind uint8

const (
	Plaintext Kind = iota
	Key
	String
	Atom // numbers, booleans, null and keywords
	Comment
)

// Token is a stretch of a line of code in one colour.
type Token struct {
	Text string
	Kind Kind
}

// Line of code.
type Line []Token

// Text of the line.
func (l Line) Text() string {
	var b strings.Builder
	for _, t := range l {
		b.WriteString(t.Text)
	}
	return b.String()
}

// maxColoured is the length from which a text has no colours: a reader does not
// look at that much, and it would hold up the window.
const maxColoured = 100_000

var kinds = map[yamlsyn.Kind]Kind{
	yamlsyn.Key: Key, yamlsyn.String: String, yamlsyn.BlockText: String,
	yamlsyn.Number: Atom, yamlsyn.Bool: Atom, yamlsyn.Null: Atom, yamlsyn.Anchor: Atom, yamlsyn.Alias: Atom, yamlsyn.Tag: Atom,
	yamlsyn.Comment: Comment,
}

// Code is a text as lines with colours. The break at its end starts no line.
func Code(text, language string) []Line {
	lines := strings.Split(strings.TrimSuffix(Clean(text), "\n"), "\n")
	out := make([]Line, len(lines))
	coloured := len(text) <= maxColoured
	var state yamlsyn.State
	var tokens []yamlsyn.Token
	for i, line := range lines {
		switch {
		case line == "":
		case coloured && (language == "yaml" || language == "json"):
			tokens, state = yamlsyn.Lex(line, state, tokens[:0])
			at := 0
			for _, t := range tokens {
				if kind := kinds[t.Kind]; kind != Plaintext {
					out[i] = add(out[i], line[at:t.Start], Plaintext)
					out[i] = add(out[i], line[t.Start:t.End], kind)
					at = t.End
				}
			}
			out[i] = add(out[i], line[at:], Plaintext)
		case coloured && (language == "toml" || language == "ini" || language == "shell"):
			out[i] = simple(line, language)
		default:
			out[i] = Line{{Text: line}}
		}
	}
	return out
}

func add(l Line, text string, kind Kind) Line {
	if text == "" {
		return l
	}
	if n := len(l); n > 0 && l[n-1].Kind == kind {
		l[n-1].Text += text
		return l
	}
	return append(l, Token{Text: text, Kind: kind})
}

var shellWords = strings.Fields("case do done elif else esac exit export fi for function if in local return set shift then until while")

// simple colours a line of TOML, INI or shell by itself.
func simple(line, language string) Line {
	var out Line
	trimmed := strings.TrimSpace(line)
	if language != "shell" {
		if strings.HasPrefix(trimmed, "[") {
			return Line{{Text: line, Kind: Key}}
		}
		if i := strings.IndexByte(line, '='); i > 0 && !strings.ContainsAny(trimmed[:1], `#;`) {
			out = add(out, line[:i], Key)
			line = line[i:]
		}
	}
	for at := 0; at < len(line); {
		c := line[at]
		end := at + 1
		kind := Plaintext
		start := at == 0 || strings.IndexByte(" \t;(", line[at-1]) >= 0
		switch {
		case c == '#' && start, c == ';' && language == "ini" && start:
			end, kind = len(line), Comment
		case c == '"' || c == '\'':
			for end < len(line) && line[end] != c {
				if line[end] == '\\' && c == '"' {
					end++
				}
				end++
			}
			end, kind = min(end+1, len(line)), String
		case c == '$' && language == "shell":
			for end < len(line) && (wordByte(line[end]) || line[end] == '{' || line[end] == '}') {
				end++
			}
			kind = Key
		case wordByte(c):
			for end < len(line) && (wordByte(line[end]) || line[end] == '.' || line[end] == '-') {
				end++
			}
			word := line[at:end]
			if start && language == "shell" && slices.Contains(shellWords, word) ||
				language != "shell" && (c >= '0' && c <= '9' || word == "true" || word == "false") {
				kind = Atom
			}
		}
		out = add(out, line[at:end], kind)
		at = end
	}
	return out
}

func wordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}
