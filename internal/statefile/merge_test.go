package statefile_test

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/statefile"
)

func TestMerge(t *testing.T) {
	rules := statefile.Rules{Keys: []string{"id", "name"}, Protects: []string{"safe"}, Maps: []string{"m"}}
	for name, c := range map[string]struct{ base, first, second, want string }{
		"nothing changed":                   {`{"a":1}`, `{"a":1}`, `{"a":1}`, `{"a":1}`},
		"each its own value":                {`{"a":1,"b":1}`, `{"a":2,"b":1}`, `{"a":1,"b":2}`, `{"a":2,"b":2}`},
		"the same value":                    {`{"a":1}`, `{"a":2}`, `{"a":3}`, `{"a":2}`},
		"a new one in each":                 {`{}`, `{"a":1}`, `{"b":1}`, `{"a":1,"b":1}`},
		"below one object":                  {`{"o":{"a":1,"b":1}}`, `{"o":{"a":2,"b":1}}`, `{"o":{"a":1,"b":2}}`, `{"o":{"a":2,"b":2}}`},
		"removed by one":                    {`{"a":1,"b":1}`, `{"b":1}`, `{"a":1}`, `{}`},
		"removed by first, changed":         {`{"o":{"on":false}}`, `{}`, `{"o":{"on":true}}`, `{"o":{"on":true}}`},
		"changed, removed by second":        {`{"a":1}`, `{"a":2}`, `{}`, `{"a":2}`},
		"a list of ids, one changed":        {`[{"id":"x","on":false}]`, `[{"id":"x","on":false},{"id":"y"}]`, `[{"id":"x","on":true},{"id":"z"}]`, `[{"id":"x","on":true},{"id":"y"},{"id":"z"}]`},
		"a list of ids, one removed":        {`[{"id":"x"},{"id":"y"}]`, `[{"id":"y"}]`, `[{"id":"x"},{"id":"y"},{"id":"z"}]`, `[{"id":"y"},{"id":"z"}]`},
		"a list of strings":                 {`["a","b"]`, `["b","c"]`, `["a","b","d"]`, `["b","c","d"]`},
		"a list whose elements have no id":  {`[{"key":"x"}]`, `[{"key":"y"}]`, `[{"key":"x"},{"key":"z"}]`, `[{"key":"y"}]`},
		"a list with one id twice":          {`[]`, `[{"id":"x"},{"id":"x"}]`, `[{"id":"y"}]`, `[{"id":"x"},{"id":"x"}]`},
		"protected by second":               {`{}`, `{"safe":false}`, `{"safe":true}`, `{"safe":true}`},
		"protected by first":                {`{}`, `{"safe":true}`, `{"safe":false}`, `{"safe":true}`},
		"no longer protected by first":      {`{"safe":true}`, `{"safe":false}`, `{"safe":true}`, `{"safe":false}`},
		"a list emptied by first":           {`{"l":["a"]}`, `{}`, `{"l":["a","b"]}`, `{"l":["b"]}`},
		"a list emptied by second":          {`{"l":["a"]}`, `{"l":["a","b"]}`, `{}`, `{"l":["b"]}`},
		"an object emptied by first":        {`{"o":{"a":1}}`, `{}`, `{"o":{"a":1,"b":1}}`, `{"o":{"b":1}}`},
		"an object removed by second":       {`{"o":{"a":1}}`, `{"o":{"a":1}}`, `{}`, `{}`},
		"one below emptied by first":        {`{"o":{"m":{"a":1},"x":1}}`, `{"o":{"x":1}}`, `{"o":{"m":{"a":1,"b":1},"x":1}}`, `{"o":{"m":{"b":1},"x":1}}`},
		"one below emptied by second":       {`{"o":{"m":{"a":1},"x":1}}`, `{"o":{"m":{"a":1,"b":1},"x":1}}`, `{"o":{"x":1}}`, `{"o":{"m":{"b":1},"x":1}}`},
		"one below removed, not changed":    {`{"o":{"m":{"a":1},"x":1}}`, `{"o":{"x":1}}`, `{"o":{"m":{"a":1},"x":2}}`, `{"o":{"x":2}}`},
		"a list of names":                   {`[{"name":"x","v":1}]`, `[{"name":"x","v":1},{"name":"y"}]`, `[{"name":"x","v":2},{"name":"z"}]`, `[{"name":"x","v":2},{"name":"y"},{"name":"z"}]`},
		"a new one of a name in each":       {`[]`, `[{"name":"x","v":1}]`, `[{"name":"x","w":1}]`, `[{"name":"x","v":1}]`},
		"an object where there was a value": {`{"a":1}`, `{"a":{"b":1}}`, `{"a":2}`, `{"a":{"b":1}}`},
		"a number longer than a float":      {`{}`, `{"a":9007199254740993}`, `{}`, `{"a":9007199254740993}`},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := rules.Merge([]byte(c.base), []byte(c.first), []byte(c.second))
			testza.AssertNoError(t, err)
			testza.AssertEqual(t, c.want, string(got))
		})
	}
	_, err := rules.Merge([]byte(`{}`), []byte(`{`), []byte(`{}`))
	testza.AssertNotNil(t, err)
}
