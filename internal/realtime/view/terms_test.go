package view_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/view"
)

func TestScopeTerms(t *testing.T) {
	label := func(v string, neg bool) realtime.FilterTerm {
		return realtime.FilterTerm{Field: realtime.FilterLabel, Value: v, Negated: neg}
	}
	terms, err := view.ScopeTerms(view.TemplateScope{LabelSelector: "app=web,tier!=db,canary,!legacy,zone notin (a,b),env in (prod)", OwnerUID: "o-1"})
	testza.AssertNoError(t, err)
	want := []realtime.FilterTerm{label("app=web", false), label("canary", false), label("env=prod", false),
		label("legacy", true), label("tier=db", true), label("zone=a", true), label("zone=b", true),
		{Field: realtime.FilterOwnerUID, Value: "o-1"}}
	key := func(a, b realtime.FilterTerm) int { return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) }
	slices.SortFunc(want, key)
	slices.SortFunc(terms, key)
	testza.AssertEqual(t, want, terms)

	terms, err = view.ScopeTerms(view.TemplateScope{LabelSelector: map[string]string{"b": "2", "a": "1"}})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []realtime.FilterTerm{label("a=1", false), label("b=2", false)}, terms)

	// The terms mean what the selector means.
	rec := &realtime.Record{Labels: map[string]string{"app": "web", "canary": "", "env": "prod", "zone": "c"}, OwnerUIDs: []string{"o-1"}}
	terms, _ = view.ScopeTerms(view.TemplateScope{LabelSelector: "app=web,tier!=db,canary,!legacy,zone notin (a,b),env in (prod)", OwnerUID: "o-1"})
	for _, term := range terms {
		testza.AssertTrue(t, term.Matches(rec), term)
	}

	// One label with one of several values.
	terms, err = view.ScopeTerms(view.TemplateScope{LabelSelector: "zone in (b,c)"})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []realtime.FilterTerm{{Field: realtime.FilterLabel, Key: "zone", Values: []string{"b", "c"}}}, terms)
	testza.AssertTrue(t, terms[0].Matches(rec))
	testza.AssertFalse(t, terms[0].Matches(&realtime.Record{Labels: map[string]string{"zone": "a"}}))
	testza.AssertFalse(t, terms[0].Matches(&realtime.Record{}))

	for _, bad := range []view.TemplateScope{
		{LabelSelector: "n>3"},
		{LabelSelector: "=="},
		{LabelSelector: 3},
		{Names: []string{"web-1"}},
	} {
		_, err := view.ScopeTerms(bad)
		testza.AssertNotNil(t, err, bad)
	}
}
