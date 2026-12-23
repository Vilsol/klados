package yamledit

import (
	"errors"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Vilsol/klados/internal/ui/editor/yamlsyn"
)

// Format gives the lines of a text the indentation that klados writes itself, two
// spaces for each level and also for the items of a field, and takes out other
// spaces that are too many. Nothing but spaces changes, and there are as many lines
// as before, so comments, the order and how a value is written stay. For a text
// that cannot be read, or would not be the same objects after it, it has an error.
func Format(text string) (string, error) {
	was, err := rootsOf(strings.NewReader(text))
	if err != nil {
		return "", broken(err)
	}
	f := formatter{lines: strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")}
	for f.at < len(f.lines) {
		if !f.line() {
			return "", errOdd
		}
	}
	f.comments(f.open, 0, 0)
	now := strings.Join(f.lines, "\n")
	if is, err := rootsOf(strings.NewReader(now)); err != nil || !slices.EqualFunc(was, is, sameNode) {
		return "", errOdd
	}
	return now, nil
}

var errOdd = errors.New("it is written in a way that klados cannot format")

func sameNode(a, b *yaml.Node) bool {
	return a.Kind == b.Kind && a.Value == b.Value && a.Anchor == b.Anchor && a.ShortTag() == b.ShortTag() && slices.EqualFunc(a.Content, b.Content, sameNode)
}

// level is an object or a list over several lines, and the column of its fields or
// dashes before and after.
type level struct {
	was, now int
	list     bool
}

type formatter struct {
	lines []string
	at    int
	state yamlsyn.State // at the start of the line
	open  []level
	// goes: the last value may go on in deeper lines, which move by as much as it did.
	goes bool
	by   int
	// held are the lines with comments since then. They go with the next one.
	held []int
}

func (f *formatter) set(indent int, rest string) {
	if rest != "" {
		rest = strings.Repeat(" ", max(indent, 0)) + rest
	}
	f.lines[f.at] = rest
	f.at++
}

func (f *formatter) top() level {
	if len(f.open) == 0 {
		return level{was: -2, now: -2}
	}
	return f.open[len(f.open)-1]
}

// line formats the next one, or some. It is false for what it does not know.
func (f *formatter) line() bool {
	line := f.lines[f.at]
	rest := strings.TrimLeft(line, " \t")
	was := len(line) - len(rest)
	switch {
	case f.state.Open():
		f.on(line, was)
	case rest == "":
		f.set(0, "")
	case marks(line, "---"), marks(line, "..."):
		if after := strings.TrimSpace(line[3:]); after != "" && after[0] != '#' {
			return false
		}
		f.comments(f.open, 0, 0)
		f.open, f.goes = nil, false
		f.set(0, strings.TrimRight(line, " \t"))
	case line[0] == '%':
		f.at++
	case rest[0] == '#':
		f.held = append(f.held, f.at)
		f.goes = false
		f.at++
	case f.goes && was > f.top().was:
		_, comment, _ := strings.Cut(rest, " #")
		f.goes = comment == ""
		f.set(max(was+f.by, f.top().now+1), strings.TrimRight(rest, " \t"))
	default:
		return f.entry(line, was)
	}
	return true
}

// on is a line in which a string or a flow collection goes on.
func (f *formatter) on(line string, was int) {
	least := f.top().now + 1
	if rest := line[was:]; rest != "" && (rest[0] == ']' || rest[0] == '}') {
		least--
	}
	_, f.state = yamlsyn.Lex(line, f.state, nil)
	rest := line[was:]
	if !f.state.Quoted() {
		rest = strings.TrimRight(rest, " \t")
	}
	f.set(max(was+f.by, least), rest)
}

// comments places those that were held: with the next line if they were level with
// it, which moved from was to now, or else with what they were level with before.
func (f *formatter) comments(before []level, was, now int) {
	for _, at := range f.held {
		rest := strings.TrimLeft(f.lines[at], " \t")
		is := len(f.lines[at]) - len(rest)
		to := now
		if is != was {
			to = is
			for _, l := range before {
				if l.was <= is {
					to = l.now + is - l.was
				}
			}
		}
		f.lines[at] = strings.Repeat(" ", max(to, 0)) + strings.TrimRight(rest, " \t")
	}
	f.held = nil
}

// place is the new column of a field or a dash.
func (f *formatter) place(was int, list bool) int {
	for len(f.open) > 0 && (f.top().was > was || f.top().was == was && f.top().list && !list) {
		f.open = f.open[:len(f.open)-1]
	}
	if top := f.top(); top.was != was || top.list != list {
		f.open = append(f.open, level{was, top.now + 2, list})
	}
	return f.top().now
}

// entry is a line that begins with a field, an item, or a value by itself.
func (f *formatter) entry(line string, was int) bool {
	line = strings.TrimRight(line, " \t")
	tokens, state := yamlsyn.Lex(line, 0, nil)
	is := func(i int, c byte) bool {
		return i < len(tokens) && tokens[i].Kind == yamlsyn.Punct && line[tokens[i].Start] == c
	}
	if is(0, '?') || is(0, ':') {
		return false
	}
	before := slices.Clone(f.open)
	now, dashes := -1, 0
	for ; is(dashes, '-'); dashes++ {
		if at := f.place(tokens[dashes].Start, true); now < 0 {
			now = at
		}
	}
	rest := ""
	if tokens = tokens[dashes:]; len(tokens) > 0 {
		start, key := tokens[0].Start, 0
		for key < len(tokens) && (tokens[key].Kind == yamlsyn.Anchor || tokens[key].Kind == yamlsyn.Tag) {
			key++
		}
		if key < len(tokens) && tokens[key].Kind == yamlsyn.Alias && is(key+1, ':') || key < len(tokens) && tokens[key].Kind == yamlsyn.Key {
			if at := f.place(start, false); now < 0 {
				now = at
			}
			rest = line[start:]
			if key+2 < len(tokens) && tokens[key+2].Kind != yamlsyn.Comment {
				rest = line[start:tokens[key+1].End] + " " + line[tokens[key+2].Start:]
			}
		} else {
			for len(f.open) > 0 && f.top().was > start {
				f.open = f.open[:len(f.open)-1]
			}
			if now < 0 {
				now = f.top().now + 2
			}
			rest = line[start:]
		}
	}
	f.comments(before, was, now)
	f.by = f.top().now - f.top().was
	if len(f.open) == 0 || dashes == 0 && now != f.top().now {
		f.by = now - was
	}
	f.goes = false
	if n := len(tokens); n > 0 {
		switch tokens[n-1].Kind {
		case yamlsyn.Plain, yamlsyn.Number, yamlsyn.Bool, yamlsyn.Null:
			f.goes = true
		}
	}
	f.set(now, strings.TrimRight(strings.Repeat("- ", dashes)+rest, " "))
	if f.state = state; state.Block() {
		f.state = 0
		f.block(line)
	}
	return true
}

// block formats the lines of a block scalar, whose head is the end of a line.
func (f *formatter) block(head string) {
	top := f.top()
	content, now := -1, top.now+2
	head, _, _ = strings.Cut(head[strings.LastIndexAny(head, "|>"):], " ")
	if i := strings.IndexAny(head, "123456789"); i >= 0 {
		by := int(head[i] - '0')
		content, now = max(top.was, 0)+by, max(top.now, 0)+by
	}
	for f.at < len(f.lines) {
		line := f.lines[f.at]
		rest := strings.TrimLeft(line, " ")
		was := len(line) - len(rest)
		switch {
		case rest == "" && (content < 0 || was <= content):
			f.set(0, "")
			continue
		case content < 0 && was > top.was:
			content = was
		case was < content || content < 0:
			return
		}
		f.lines[f.at] = strings.Repeat(" ", now+was-content) + rest
		f.at++
	}
}
