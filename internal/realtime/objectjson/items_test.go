package objectjson

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/MarvinJWendt/testza"
)

// split is Items over text, as the texts of the items and what follows them.
func split(r io.Reader) (items []string, rest string, err error) {
	it := NewItems(r)
	it.buf = it.buf[:16]
	var buf []byte
	for {
		if buf, err = it.Next(buf); err != nil || buf == nil {
			break
		}
		items = append(items, string(buf))
	}
	b, _ := io.ReadAll(it.Rest())
	return items, string(b), err
}

func TestItems(t *testing.T) {
	many := []string{`{}`, `{"a":"]}\"","b":[{"c":"\\"},[1]]}`, `{"long":"` + strings.Repeat(`x\\\"`, 100) + `"}`, `{"a":{"b":"{"}}`}
	for _, sep := range []string{",", " ,\n\t "} {
		for _, slow := range []func(io.Reader) io.Reader{func(r io.Reader) io.Reader { return r }, iotest.OneByteReader, iotest.HalfReader, iotest.DataErrReader} {
			items, rest, err := split(slow(strings.NewReader(strings.Join(many, sep) + ` ] ,"b":1}`)))
			testza.AssertNoError(t, err)
			testza.AssertEqual(t, many, items)
			testza.AssertEqual(t, ` ,"b":1}`, rest)
		}
	}
	for text, n := range map[string]int{`]`: 0, `{}]`: 1} {
		items, _, err := split(strings.NewReader(text))
		testza.AssertNoError(t, err)
		testza.AssertLen(t, items, n)
	}
	for _, text := range []string{``, `{`, `{}`, `{},`, `{"a":"`, `{"a":"]`, `{"a\"}]`} {
		_, _, err := split(strings.NewReader(text))
		testza.AssertEqual(t, io.ErrUnexpectedEOF, err, text)
	}
	for _, text := range []string{`,{}]`, `{},]`, `{} {}]`, `null]`, `1]`, `[{}]]`, `}`, `{}}`} {
		_, _, err := split(strings.NewReader(text))
		testza.AssertNotNil(t, err, text)
	}
	_, _, err := split(iotest.TimeoutReader(iotest.OneByteReader(strings.NewReader(`{}]`))))
	testza.AssertEqual(t, iotest.ErrTimeout, err)
}

// Of a list that is right, the items are what encoding/json finds.
func FuzzItems(f *testing.F) {
	for _, raw := range corpus {
		if len(raw) < 1000 {
			f.Add([]byte(`[` + raw + `,{"a":"\\\""} , ` + raw + `]`))
		}
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		var want []json.RawMessage
		if json.Unmarshal(raw, &want) != nil || bytes.TrimSpace(raw)[0] != '[' {
			return
		}
		for _, w := range want {
			if w[0] != '{' {
				return
			}
		}
		got, rest, err := split(bytes.NewReader(bytes.TrimSpace(raw)[1:]))
		if err != nil || rest != "" || len(got) != len(want) {
			t.Fatalf("%q: %d items, %q, %v", raw, len(got), rest, err)
		}
		for i := range want {
			testza.AssertEqual(t, string(want[i]), got[i])
		}
	})
}
