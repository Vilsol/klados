package search

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestGolden_Saved(t *testing.T) {
	for _, c := range cases(t).Saved {
		testza.AssertEqual(t, c.Query, Saved(c.Filter))
		for _, w := range Read(c.Query, nil) {
			testza.AssertEqual(t, "", w.Refused, c.Query)
			testza.AssertLen(t, w.Terms, 1, c.Query)
		}
	}
}
