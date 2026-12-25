package schema

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Vilsol/klados/internal/ui/editor"
)

type completionCase struct {
	Name, Kind, Take string
	Text, Gives      []string
	Offers           []string
}

const sharedCases = "../../../../testdata/yaml-completion/"

// What the web app is told of each place is in answers.json, for the tests of its editor.
func TestCompletionCases(t *testing.T) {
	data, err := os.ReadFile(sharedCases + "cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Schemas map[string]map[string]any
		Cases   []completionCase
	}
	if err := json.Unmarshal(data, &table); err != nil {
		t.Fatal(err)
	}
	answers := map[string]Answer{}
	for _, c := range table.Cases {
		t.Run(c.Name, func(t *testing.T) {
			help := &Completer{For: func(apiVersion, kind string) *Schema {
				if a, k, _ := strings.Cut(c.Kind, " "); (apiVersion == "" || apiVersion == a) && (kind == "" || kind == k) {
					return New(table.Schemas[c.Kind])
				}
				return New(table.Schemas[apiVersion+" "+kind])
			}}
			before, after, _ := strings.Cut(strings.Join(c.Text, "\n"), "§")
			answers[c.Name] = Question{Type: "complete", Text: before, Rest: after}.Of(help, nil)
			s := editor.NewSession(before + after)
			s.Doc.SetCursor(len(before), false)
			offers := []string{}
			p := editor.NewPopup(s, help.Complete(s, len(before)))
			if p != nil {
				for i, item := range p.Filtered {
					if offers = append(offers, item.Label); item.Label == c.Take {
						p.Selected = i
					}
				}
			}
			if !slices.Equal(offers, c.Offers) {
				t.Fatalf("offers %q, want %q", offers, c.Offers)
			}
			if c.Take == "" {
				return
			}
			p.Accept(s)
			text, at := s.Doc.Text().String(), s.Doc.Primary().Head
			if got, want := text[:at]+"§"+text[at:], strings.Join(c.Gives, "\n"); got != want {
				t.Errorf("%s gives\n%s\nwant\n%s", c.Take, got, want)
			}
		})
	}
	var out strings.Builder
	for i, c := range table.Cases {
		name, _ := json.Marshal(c.Name)
		answer, _ := json.Marshal(answers[c.Name])
		fmt.Fprintf(&out, "%s%s: %s", []string{"{\n  ", ",\n  "}[min(i, 1)], name, answer)
	}
	golden(t, "../"+sharedCases+"answers.json", out.String()+"\n}\n")
}
