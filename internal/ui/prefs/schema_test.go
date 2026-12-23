package prefs

import (
	"errors"
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestSchema(t *testing.T) {
	const schema = `{"required":["on","unit"],"properties":{
		"n":{"type":"number","minimum":0.5,"title":"N"},"on":{"type":"boolean"},"unit":{"enum":["a",2],"default":"a"},
		"tags":{"type":"array","items":{"type":"string"}},"deep":{"type":"object"}}}`
	var sent []string
	var done func(error)
	changed := 0
	s, err := NewSchema("P", schema, `{"tags":["x","y"],"other":1}`, func(values string, fn func(error)) { sent, done = append(sent, values), fn }, func() { changed++ })
	testza.AssertNoError(t, err)
	lines := map[string]Line{}
	for _, l := range s.Lines("P") {
		lines[l.Path] = l
	}
	testza.AssertLen(t, lines, 5)
	testza.AssertEqual(t, "N", lines["n"].Title)
	testza.AssertEqual(t, "tags", lines["tags"].Title)
	testza.AssertEqual(t, "x, y", lines["tags"].Text)
	testza.AssertEqual(t, 1, lines["on"].On)
	testza.AssertEqual(t, 0, lines["unit"].On)

	s.Type(lines["n"].Setting, "0.25")
	testza.AssertLen(t, sent, 0)
	s.Type(lines["deep"].Setting, "{}")
	testza.AssertLen(t, sent, 0)
	s.Type(lines["n"].Setting, "0.75")
	testza.AssertEqual(t, `{"n":0.75,"on":false,"other":1,"tags":["x","y"],"unit":"a"}`, sent[0], "with what must be there, and what is no property")

	// One at a time, and the last one has everything.
	testza.AssertNoError(t, s.Choose(lines["on"].Setting, 0))
	testza.AssertNoError(t, s.Choose(lines["unit"].Setting, 1))
	s.Type(lines["tags"].Setting, "")
	testza.AssertLen(t, sent, 1)
	done(errors.New("no"))
	testza.AssertEqual(t, "", s.Wrong)
	testza.AssertEqual(t, `{"n":0.75,"on":true,"other":1,"unit":2}`, sent[1])
	was := changed
	done(errors.New("no"))
	testza.AssertEqual(t, "no", s.Wrong)
	testza.AssertEqual(t, was+1, changed)
	s.Type(lines["n"].Setting, "1")
	done(nil)
	testza.AssertEqual(t, "", s.Wrong)

	_, err = NewSchema("P", `[]`, `{}`, nil, nil)
	testza.AssertNotNil(t, err)
	_, err = NewSchema("P", schema, `[]`, nil, nil)
	testza.AssertNotNil(t, err)
}
