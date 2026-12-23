package ui

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/language"

	"github.com/Vilsol/klados/internal/celenv"
)

const (
	// StringsDir has the messages of a plugin (11.3), a file for each language.
	StringsDir = "strings"
	// fallbackLocale is the language klados itself is in: what a plugin does not
	// say in the user's, it says in this.
	fallbackLocale = "en"
	maxMessage     = 4 << 10
)

// reMessageKey is what a key looks like, in $t: too.
var reMessageKey = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

// messages are those of a plugin by locale, each with what it lacks from its
// language and from English.
type messages map[string]map[string]string

// of returns the messages of a locale: its own, or its language's, or English.
func (m messages) of(locale string) map[string]string {
	for _, l := range localeChain(locale) {
		if t, ok := m[l]; ok {
			return t
		}
	}
	return nil
}

func localeChain(locale string) []string {
	out := []string{fallbackLocale}
	if tag, err := language.Parse(locale); err == nil {
		base, _ := tag.Base()
		out = slices.Compact([]string{tag.String(), base.String(), fallbackLocale})
	}
	return out
}

// loadStrings reads strings/<locale>.json.
func (p *pluginLoad) loadStrings() {
	entries, err := fs.ReadDir(p.root, StringsDir)
	if err != nil || p.in.App != nil {
		return
	}
	own, files := messages{}, map[string]string{}
	for _, e := range entries {
		file := path.Join(StringsDir, e.Name())
		name, ok := strings.CutSuffix(e.Name(), ".json")
		tag, err := language.Parse(name)
		if !ok || err != nil {
			p.add(Problem{File: file, Message: "is ignored: it is not named by a language", Fix: "name it strings/<language>.json, as strings/en.json or strings/pt-BR.json", Severity: SeverityWarning, Pass: 1})
			continue
		}
		if other, twice := files[tag.String()]; twice {
			p.add(Problem{File: file, Message: "is ignored: it is of the same language as " + other, Fix: "keep one of them", Severity: SeverityWarning, Pass: 1})
			continue
		}
		if t := p.readStrings(file); t != nil {
			own[tag.String()], files[tag.String()] = t, file
		}
	}
	p.strings = messages{}
	for l := range own {
		t := map[string]string{}
		for _, from := range slices.Backward(localeChain(l)) {
			for k, v := range own[from] {
				t[k] = v
			}
		}
		p.strings[l] = t
	}
	p.compareStrings(own, files)
}

func (p *pluginLoad) readStrings(file string) map[string]string {
	src, prob := p.read(file)
	if prob != nil {
		p.add(*prob)
		return nil
	}
	root, perr := parseYAML(src)
	if perr != nil {
		p.add(Problem{File: file, Line: perr.line, Column: perr.col, Message: perr.msg, Fix: perr.fix, Severity: SeverityError, Pass: 1})
		return nil
	}
	if root.kind != mapNode {
		p.add(Problem{File: file, Line: root.line, Column: root.col, Message: "the messages of a language are one map, from key to text", Fix: `write {"title": "Title"}`, Severity: SeverityError, Pass: 2})
		return nil
	}
	t := make(map[string]string, len(root.keys))
	for i, k := range root.keys {
		text, ok := root.vals[i].str()
		msg, fix := "", ""
		switch {
		case !reMessageKey.MatchString(k.raw):
			msg, fix = quoteWord(cutString(k.raw, 128))+" is no key of a message", "write letters, digits, dots, - and _, at most 128"
		case !ok:
			msg, fix = k.raw+" is not a text", "write the message in quotes; groups are part of the key, as pods.title"
		case len(text) > maxMessage:
			msg, fix = fmt.Sprintf("%s has %d bytes; a message has at most %d", k.raw, len(text), maxMessage), "split it"
		default:
			t[k.raw] = text
			continue
		}
		p.add(Problem{File: file, Line: k.line, Column: k.col, Path: pointer([]string{k.raw}), Message: msg, Fix: fix, Severity: SeverityError, Pass: 2})
	}
	return t
}

// compareStrings says what one language has and another lacks. English is what
// all of them are held to, as it stands in for them.
func (p *pluginLoad) compareStrings(own messages, files map[string]string) {
	en, ok := own[fallbackLocale]
	if !ok {
		if len(own) > 0 {
			p.add(Problem{File: StringsDir, Message: "there is no strings/en.json, so whoever has another language than those here reads the keys", Fix: "add it: English stands in for every language and message that is missing", Severity: SeverityWarning, Pass: 4})
		}
		return
	}
	for _, l := range sortedKeys(files) {
		if l == fallbackLocale {
			continue
		}
		var missing, unknown []string
		for _, k := range sortedKeys(en) {
			if !own.translated(l, k) {
				missing = append(missing, k)
			}
		}
		for _, k := range sortedKeys(own[l]) {
			text, ok := en[k]
			if !ok {
				unknown = append(unknown, k)
				continue
			}
			for _, place := range celenv.Places(own[l][k]) {
				if !slices.Contains(celenv.Places(text), place) {
					p.add(Problem{File: files[l], Path: pointer([]string{k}), Message: fmt.Sprintf("%s has {%s}, which it has not in English", k, place), Fix: orHint(didYouMean(place, celenv.Places(text)), "the names in braces are those that the template gives"), Severity: SeverityWarning, Pass: 4})
				}
			}
		}
		if len(missing) > 0 {
			p.add(Problem{File: files[l], Message: fmt.Sprintf("%d of the English messages %s missing here, and read in English: %s", len(missing), isAre(len(missing)), listed(missing)), Fix: "translate them", Severity: SeverityWarning, Pass: 4})
		}
		if len(unknown) > 0 {
			p.add(Problem{File: files[l], Message: fmt.Sprintf("%d of the messages %s not in strings/en.json: %s", len(unknown), isAre(len(unknown)), listed(unknown)), Fix: "add them there, where every other language falls back to, or remove them here", Severity: SeverityWarning, Pass: 4})
		}
	}
}

// translated reports that a language has a message of its own; one of English needs
// none.
func (m messages) translated(locale, key string) bool {
	return strings.HasPrefix(locale, fallbackLocale+"-") || slices.ContainsFunc(localeChain(locale), func(from string) bool {
		_, ok := m[from][key]
		return ok && from != fallbackLocale
	})
}

func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

// listed names the first few.
func listed(names []string) string {
	const maxListed = 8
	if len(names) > maxListed {
		return strings.Join(names[:maxListed], ", ") + fmt.Sprintf(" and %d more", len(names)-maxListed)
	}
	return strings.Join(names, ", ")
}

// messageKeys checks the messages that an expression asks for.
func (w *tw) messageKeys(n *node, path []string, src string, keys []string, offset int) {
	for _, key := range keys {
		if _, ok := w.p.strings[fallbackLocale][key]; ok || len(w.p.strings) > 0 && w.p.strings[fallbackLocale] == nil {
			continue
		}
		msg := fmt.Sprintf("there is no message %s in strings/en.json, so users read the key", quoteWord(key))
		fix := orHint(didYouMean(key, sortedKeys(w.p.strings[fallbackLocale])), fmt.Sprintf("add %q: \"…\" to it", key))
		off := -1
		if i := strings.Index(src, key); i >= 0 && offset >= 0 {
			off = offset + i
		}
		w.problem(n, off, path, 4, SeverityWarning, msg, fix)
	}
}
