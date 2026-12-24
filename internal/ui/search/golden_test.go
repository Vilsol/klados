package search

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
)

// golden is testdata/search/cases.json, which the web app is tested with too.
type golden struct {
	Columns []resource.Column
	Queries []struct {
		Input       string
		Times       int
		Terms, Sent []string
		Native      *struct {
			Terms   []string
			Refused string
		}
	}
	Suggest []struct {
		Text  string
		Words []string
		Ask   *struct{ Kind, Key, Prefix string }
	}
	Values []struct {
		Text   string
		Got    realtime.FacetResult
		Offers []string
		Become []string
	}
	Box []struct {
		Value  string
		Type   *string
		Choose *string
		Remove *int
		Words  []string
		Text   string
	}
	Saved []struct {
		Filter config.SavedFilter
		Query  string
	}
}

func cases(t testing.TB) (g golden) {
	t.Helper()
	data, err := os.ReadFile("../../../testdata/search/cases.json")
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, json.Unmarshal(data, &g))
	return g
}

var (
	fields = map[realtime.FilterField]string{
		realtime.FilterName: "NAME", realtime.FilterNamespace: "NAMESPACE", realtime.FilterLabel: "LABEL", realtime.FilterAnnotation: "ANNOTATION",
	}
	kinds = map[string]realtime.FacetKind{
		"LABEL_KEY": realtime.FacetLabelKey, "LABEL_VALUE": realtime.FacetLabelValue,
		"ANNOTATION_KEY": realtime.FacetAnnotationKey, "ANNOTATION_VALUE": realtime.FacetAnnotationValue, "NAMESPACE": realtime.FacetNamespace,
		"CELL": realtime.FacetCell,
	}
)

func not(negated bool) string {
	if negated {
		return "-"
	}
	return ""
}

func TestGolden_Queries(t *testing.T) {
	g := cases(t)
	columns := Columns(g.Columns)
	for _, c := range g.Queries {
		if c.Times > 0 {
			c.Input = strings.Repeat(c.Input, c.Times)
			for i := range c.Terms {
				c.Terms[i], c.Sent[i] = "text "+c.Input, "NAME "+c.Input
			}
		}
		words := Read(c.Input, columns)
		f, refused := Filter(words)
		terms, sent := []string{}, []string{}
		for _, w := range words {
			for _, term := range w.Terms {
				terms = append(terms, not(term.Negated)+term.Type+" "+term.Value)
			}
		}
		for _, term := range f.Terms {
			if term.Field == realtime.FilterCell {
				sent = append(sent, not(term.Negated)+"CELL "+term.Key+": "+strings.Join(term.Values, " | "))
				continue
			}
			sent = append(sent, not(term.Negated)+fields[term.Field]+" "+term.Value)
		}
		if c.Native == nil {
			testza.AssertEqual(t, "", refused, c.Input)
			testza.AssertEqual(t, c.Terms, terms, c.Input)
			testza.AssertEqual(t, c.Sent, sent, c.Input)
			continue
		}
		testza.AssertEqual(t, c.Native.Refused, refused, c.Input)
		if refused == "" {
			testza.AssertEqual(t, c.Native.Terms, terms, c.Input)
		} else {
			testza.AssertEqual(t, 0, len(sent), c.Input)
		}
	}
}

func values(offers []Suggestion) []string {
	out := []string{}
	for _, o := range offers {
		out = append(out, o.Value)
	}
	return out
}

func TestGolden_Suggest(t *testing.T) {
	g := cases(t)
	for _, c := range g.Suggest {
		b := Box{Columns: Columns(g.Columns)}
		b.Set(c.Text)
		ask := b.Suggest()
		if c.Ask == nil {
			testza.AssertNil(t, ask, c.Text)
			testza.AssertEqual(t, c.Words, values(b.Offers), c.Text)
			continue
		}
		testza.AssertEqual(t, &realtime.FacetRequest{Kind: kinds[c.Ask.Kind], Key: c.Ask.Key, Prefix: c.Ask.Prefix, Limit: maxOffers}, ask, c.Text)
	}
}

func TestGolden_Values(t *testing.T) {
	g := cases(t)
	for _, c := range g.Values {
		var offers []string
		become := []string{}
		for i := 0; i == 0 || i < len(offers); i++ {
			b := Box{Columns: Columns(g.Columns)}
			b.Set("web " + c.Text)
			b.Answer(b.Suggest(), c.Got)
			offers = nil
			for _, o := range b.Offers {
				text := o.Value
				if !o.Note {
					text += " " + strconv.Itoa(o.Count)
				}
				offers = append(offers, text)
			}
			note := b.Offers[i].Note
			if b.Choose(i); !note {
				become = append(become, strings.TrimPrefix(b.Query(), "web "))
			}
		}
		testza.AssertEqual(t, c.Offers, offers, c.Text)
		testza.AssertEqual(t, c.Become, become, c.Text)
	}
}

func TestGolden_Box(t *testing.T) {
	for _, c := range cases(t).Box {
		var b Box
		b.Set(c.Value)
		if c.Type != nil {
			b.Text = *c.Type
		}
		b.Settle()
		if c.Choose != nil {
			if ask := b.Suggest(); ask != nil {
				b.Answer(ask, realtime.FacetResult{Values: []realtime.FacetValue{{Value: *c.Choose, Count: 1}}})
			}
			for b.Offers[b.At].Value != *c.Choose {
				b.Move(1)
			}
			b.Choose(b.At)
		}
		if c.Remove != nil {
			b.Remove(*c.Remove)
		}
		words := []string{}
		for _, w := range b.Words {
			words = append(words, w.Label())
		}
		testza.AssertEqual(t, c.Words, words, c)
		testza.AssertEqual(t, c.Text, b.Text, c)
	}
}
