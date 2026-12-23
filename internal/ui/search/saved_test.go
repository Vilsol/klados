package search

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/config"
)

// The first two are of the web app's serialize.test.ts.
func TestSaved(t *testing.T) {
	for want, f := range map[string]config.SavedFilter{
		"l:app=web l:env=prod CrashLoop": {Labels: map[string]string{"env": "prod", "app": "web"}, Search: "CrashLoop"},
		"ann:owner=team-a -ns:test":      {Annotations: map[string]string{"owner": "team-a"}, Search: "-ns:test"},
		`ann:"note=two words"`:           {Annotations: map[string]string{"note": "two words"}},
		"":                               {Name: "nothing"},
	} {
		testza.AssertEqual(t, want, Saved(f))
		for _, w := range Read(Saved(f), nil) {
			testza.AssertEqual(t, "", w.Refused, want)
			testza.AssertLen(t, w.Terms, 1, want)
		}
	}
}
