package statefile_test

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/statefile"
)

func TestMerge(t *testing.T) {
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
		"a list whose elements have no id":  {`[{"name":"x"}]`, `[{"name":"y"}]`, `[{"name":"x"},{"name":"z"}]`, `[{"name":"y"}]`},
		"a list with one id twice":          {`[]`, `[{"id":"x"},{"id":"x"}]`, `[{"id":"y"}]`, `[{"id":"x"},{"id":"x"}]`},
		"an object where there was a value": {`{"a":1}`, `{"a":{"b":1}}`, `{"a":2}`, `{"a":{"b":1}}`},
		"a number longer than a float":      {`{}`, `{"a":9007199254740993}`, `{}`, `{"a":9007199254740993}`},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := statefile.Merge([]byte(c.base), []byte(c.first), []byte(c.second))
			testza.AssertNoError(t, err)
			testza.AssertEqual(t, c.want, string(got))
		})
	}
	_, err := statefile.Merge([]byte(`{}`), []byte(`{`), []byte(`{}`))
	testza.AssertNotNil(t, err)
}
