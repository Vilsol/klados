package view

import (
	"fmt"
	"maps"
	"slices"

	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/selection"

	"github.com/Vilsol/klados/internal/realtime"
)

// TemplateScope is a template view's namespaces, labelSelector, ownerUid and
// names (docs/PLUGIN_UI.md, 4.6.1), evaluated by the panel to constants.
type TemplateScope struct {
	// Nil keeps the query's namespaces (host.namespaces).
	Namespaces []string
	// A selector string (kubectl syntax) or a map of label to value; nil for
	// none.
	LabelSelector any
	OwnerUID      string
	Names         []string
}

// ScopeTerms turns s into structured filter terms (FilterTerm.FIELD_LABEL
// and FIELD_OWNER_UID), so a view table compiles no expression per object.
// It refuses what the terms cannot say: a selector with in over more than
// one value, or gt and lt; and names, since FIELD_NAME matches a substring.
// Those need new FilterTerm fields.
func ScopeTerms(s TemplateScope) ([]realtime.FilterTerm, error) {
	var terms []realtime.FilterTerm
	switch sel := s.LabelSelector.(type) {
	case nil:
	case map[string]string:
		for _, k := range slices.Sorted(maps.Keys(sel)) {
			terms = append(terms, realtime.FilterTerm{Field: realtime.FilterLabel, Value: k + "=" + sel[k]})
		}
	case string:
		parsed, err := labels.Parse(sel)
		if err != nil {
			return nil, fmt.Errorf("labelSelector %q: %w", sel, err)
		}
		reqs, _ := parsed.Requirements()
		for _, r := range reqs {
			key, vals := r.Key(), r.Values().List()
			switch r.Operator() {
			case selection.Equals, selection.DoubleEquals:
				terms = append(terms, realtime.FilterTerm{Field: realtime.FilterLabel, Value: key + "=" + vals[0]})
			case selection.NotEquals:
				terms = append(terms, realtime.FilterTerm{Field: realtime.FilterLabel, Value: key + "=" + vals[0], Negated: true})
			case selection.Exists:
				terms = append(terms, realtime.FilterTerm{Field: realtime.FilterLabel, Value: key})
			case selection.DoesNotExist:
				terms = append(terms, realtime.FilterTerm{Field: realtime.FilterLabel, Value: key, Negated: true})
			case selection.NotIn:
				for _, v := range vals {
					terms = append(terms, realtime.FilterTerm{Field: realtime.FilterLabel, Value: key + "=" + v, Negated: true})
				}
			case selection.In:
				if len(vals) != 1 {
					return nil, fmt.Errorf("labelSelector %q: %s in (...) with %d values has no filter term", sel, key, len(vals))
				}
				terms = append(terms, realtime.FilterTerm{Field: realtime.FilterLabel, Value: key + "=" + vals[0]})
			default:
				return nil, fmt.Errorf("labelSelector %q: %s %s has no filter term", sel, key, r.Operator())
			}
		}
	default:
		return nil, fmt.Errorf("labelSelector is a %T, not a string or a map", sel)
	}
	if s.OwnerUID != "" {
		terms = append(terms, realtime.FilterTerm{Field: realtime.FilterOwnerUID, Value: s.OwnerUID})
	}
	if len(s.Names) > 0 {
		return nil, fmt.Errorf("names has no filter term: FIELD_NAME matches a substring")
	}
	return terms, nil
}
