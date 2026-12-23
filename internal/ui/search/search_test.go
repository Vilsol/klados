package search

import (
	"reflect"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
)

func terms(words []Word) (out []Term) {
	for _, w := range words {
		out = append(out, w.Terms...)
	}
	return out
}

func FuzzRead(f *testing.F) {
	g := cases(f)
	columns := Columns(g.Columns)
	for _, c := range g.Queries {
		f.Add(c.Input)
	}
	f.Fuzz(func(t *testing.T, s string) {
		words := Read(s, columns)
		at := 0
		for _, w := range words {
			i := strings.Index(s[at:], w.Text)
			if w.Text == "" || i < 0 || strings.Trim(s[at:at+i], " ") != "" {
				t.Fatalf("%q: %q is not where it was typed", s, w.Text)
			}
			at += i + len(w.Text)
			if w.Refused != "" && len(w.Terms) > 0 {
				t.Fatalf("%q: %+v", s, w)
			}
		}
		// The box says the same, and still does when it is read again.
		b := Box{Columns: columns}
		b.Set(s)
		if again := Read(b.Query(), columns); !reflect.DeepEqual(terms(again), terms(words)) {
			t.Fatalf("%q reads %+v, in the box as %q %+v", s, terms(words), b.Query(), terms(again))
		}
		// So it does if it is typed, with a frame after each character.
		slow := Box{Columns: columns}
		for _, r := range s {
			slow.Text += string(r)
			slow.Settle()
		}
		if strings.ToValidUTF8(s, "") == s && slow.Query() != b.Query() {
			t.Fatalf("%q typed is %q, at once %q", s, slow.Query(), b.Query())
		}
	})
}

// FuzzChoose: whatever is offered says, once chosen, what it was offered as.
func FuzzChoose(f *testing.F) {
	g := cases(f)
	for _, c := range g.Suggest {
		f.Add(c.Text, "web")
	}
	f.Add("-column:status=", "")
	f.Add("ann:note=", `{"a": "it's"}`)
	f.Add("a -ann:note=x", `say "hi", (you)\`)
	f.Add("ns:", "")
	f.Fuzz(func(t *testing.T, s, value string) {
		b := Box{Columns: Columns(g.Columns)}
		b.Set(s)
		before := len(b.Words)
		_, word := b.typing()
		ask := b.Suggest()
		if ask == nil {
			for i, o := range b.Offers {
				c := b
				if c.Choose(i); !o.Note && !strings.HasSuffix(c.Text, o.Value) && !strings.HasSuffix(c.Text, "column:"+o.Value+"=") {
					t.Fatalf("%q and %q make %q", s, o.Value, c.Text)
				}
			}
			return
		}
		if b.Answer(ask, realtime.FacetResult{Values: []realtime.FacetValue{{Value: value}}}); len(b.Offers) == 0 {
			return
		}
		b.Choose(0)
		if ask.Kind == realtime.FacetLabelKey || ask.Kind == realtime.FacetAnnotationKey {
			if next := b.Suggest(); next == nil || next.Key != value || next.Prefix != "" {
				t.Fatalf("%q and the key %q make %q", s, value, b.Text)
			}
			return
		}
		want := Term{Value: value, Negated: strings.HasPrefix(word, "-")}
		switch ask.Kind {
		case realtime.FacetNamespace:
			want.Type = Namespace
		case realtime.FacetLabelValue:
			want.Type, want.Value = Label, ask.Key+"="+value
		case realtime.FacetCell:
			key, _, _ := strings.Cut(strings.TrimLeft(word[strings.Index(word, ":")+1:], `"'`), "=")
			want.Type, want.Value, want.cell = ByColumn, key+"="+value, ask.Key
			if value == "" {
				want.Value, want.Negated = key, !want.Negated
			}
		default:
			want.Type, want.Value = Annotation, ask.Key+"="+value
		}
		if got := terms(b.Words[before:]); b.Text != "" || !reflect.DeepEqual(got, []Term{want}) {
			t.Fatalf("%q and %q make %q %+v", s, value, b.Query(), got)
		}
	})
}

func TestBox_TypingFasterThanFrames(t *testing.T) {
	var b Box
	b.Text = "a b"
	testza.AssertEqual(t, "a b", b.Query())
	b.Settle()
	testza.AssertEqual(t, "b", b.Text)
	testza.AssertEqual(t, "a b", b.Query())

	b.Text = `x n`
	b.Suggest()
	testza.AssertEqual(t, []string{"name:", "namespace:"}, values(b.Offers))
	b.Choose(1)
	testza.AssertEqual(t, "a x namespace:", b.Query())
	testza.AssertEqual(t, 2, len(b.Words))
}

func TestBox_Quotes(t *testing.T) {
	var b Box
	b.Set(`"crash l`)
	testza.AssertEqual(t, `"crash l`, b.Text, "a space in quotes ends no word")
	b.Suggest()
	testza.AssertEqual(t, 0, len(b.Offers))

	b.Set(`ann:note=`)
	ask := b.Suggest()
	b.Answer(ask, realtime.FacetResult{Values: []realtime.FacetValue{{Value: "two words", Count: 2}, {Value: `"it's"`, Count: 1}}})
	testza.AssertEqual(t, []Suggestion{{Value: "two words", Count: 2}}, b.Offers, "no quotes fit around the other")
	b.Choose(0)
	testza.AssertEqual(t, `ann:"note=two words" `, b.Query())
	testza.AssertEqual(t, "ann:note=two words", b.Words[0].Label())
}

func TestBox_Offers(t *testing.T) {
	var b Box
	b.Suggest()
	testza.AssertEqual(t, -1, b.At, "nothing is typed, so Enter and Tab take nothing")
	b.Move(-1)
	testza.AssertEqual(t, 3, b.At)
	b.Move(1)
	testza.AssertEqual(t, 0, b.At)

	b.Text = "l:"
	first := b.Suggest()
	testza.AssertEqual(t, 0, len(b.Offers), "those before were qualifiers")
	b.Answer(first, realtime.FacetResult{Values: []realtime.FacetValue{{Value: "app", Count: 9}, {Value: "Tier", Count: 3}, {Value: "team", Count: 2}}})
	b.Text = "l:t"
	second := b.Suggest()
	testza.AssertEqual(t, []string{"Tier", "team"}, values(b.Offers), "what still fits stays until the answer")
	b.Answer(first, realtime.FacetResult{Values: []realtime.FacetValue{{Value: "late"}}})
	testza.AssertEqual(t, []string{"Tier", "team"}, values(b.Offers))
	b.Answer(second, realtime.FacetResult{Values: []realtime.FacetValue{{Value: "Tier", Count: 3}}})
	testza.AssertEqual(t, []string{"Tier"}, values(b.Offers))
	b.Text = "l:t="
	b.Suggest()
	testza.AssertEqual(t, 0, len(b.Offers), "those before were keys")
}
