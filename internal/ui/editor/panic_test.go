package editor

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/caught"
)

func TestSession_ALinterThatPanics(t *testing.T) {
	caught.Expect(t)
	s := NewSession("a: 1\n")
	s.SetLinter(func(string) ([]Diagnostic, error) { panic("on purpose") })
	done := make(chan struct{})
	s.Lint(func() { close(done) })
	<-done
	s.PollLint()
	testza.AssertErrorIs(t, s.LintErr, caught.Err)
	testza.AssertEqual(t, "a: 1\n", s.Doc.Text().String())
}
