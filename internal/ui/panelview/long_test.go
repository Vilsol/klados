package panelview

import (
	"errors"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/services"
)

func TestLongText(t *testing.T) {
	var text LongText
	var answers []func(string, error)
	news := 0
	read := func(done func(string, error)) { answers = append(answers, done) }
	want := func(version string) { text.Want(version, read, func() { news++ }) }
	answer := func(s string, err error) { answers[len(answers)-1](s, err) }

	want("1")
	want("1")
	testza.AssertEqual(t, 1, len(answers), "asked once")
	testza.AssertTrue(t, text.Busy())
	answer("one", nil)
	want("1")
	testza.AssertEqual(t, []any{"one", "1", 1, 1, false}, []any{text.Text, text.Of, len(answers), news, text.Busy()})

	// Another one: the last stays until it is there.
	want("2")
	testza.AssertEqual(t, "one", text.Text)
	answer("", errors.New("the cluster is gone"))
	want("2")
	testza.AssertEqual(t, []any{"one", "the cluster is gone", 2}, []any{text.Text, text.Failure, len(answers)}, "not asked again by itself")
	testza.AssertFalse(t, text.Late)
	text.Again()
	want("2")
	answer("", &services.ActionRefusal{Code: services.RefusedRevision, Message: "what is shown is out of date"})
	testza.AssertEqual(t, []any{"what is shown is out of date", true}, []any{text.Failure, text.Late})
	text.Again()
	want("2")
	answer("two", nil)
	testza.AssertEqual(t, []any{"two", "2", "", 4}, []any{text.Text, text.Of, text.Failure, len(answers)})

	// Whoever takes it gets the version there is, and nothing if it cannot be read.
	took := ""
	take := func(version string) { text.Take(version, read, func() {}, func(s string) { took += s + "." }) }
	take("2")
	testza.AssertEqual(t, "two.", took)
	take("3")
	answer("", errors.New("no"))
	testza.AssertEqual(t, []any{"two.", "no"}, []any{took, text.Failure})
	take("3")
	answer("three", nil)
	want("4")
	answer("four", nil)
	testza.AssertEqual(t, "two.three.", took)

	var none LongText
	none.Want("1", nil, func() { news = -1 })
	testza.AssertEqual(t, []any{"this place shows only the beginning of the text", -1}, []any{none.Failure, news})
}

func TestBeginning(t *testing.T) {
	for _, c := range []struct {
		text  string
		lines int
		head  string
		all   bool
	}{
		{"", 3, "", true}, {"a\nb\n", 2, "a\nb", true}, {"a\nb\nc", 2, "a\nb", false}, {"a\nb\n\n", 2, "a\nb", false}, {"a\n\n\n", 9, "a\n\n", true},
	} {
		head, all := Beginning(c.text, c.lines)
		testza.AssertEqual(t, []any{c.head, c.all}, []any{head, all}, c.text)
	}
	long := strings.Repeat("ä", maxHead)
	head, all := Beginning("x"+long, 5)
	testza.AssertEqual(t, []any{maxHead - 1, false}, []any{len(head), all}, "cut between two letters")
	testza.AssertEqual(t, 2, Lines("a\nb\n"))
}
