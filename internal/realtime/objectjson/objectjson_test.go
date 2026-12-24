package objectjson

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	utiljson "k8s.io/apimachinery/pkg/util/json"

	"github.com/Vilsol/klados/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// same checks raw against the packages that this one stands for.
func same(t *testing.T, d *Decoder, e *Encoder, raw []byte) {
	t.Helper()
	var want map[string]any
	wantErr := utiljson.Unmarshal(raw, &want)
	got, err := d.Object(raw)
	fields := false
	if meta, ok := want["metadata"].(map[string]any); ok {
		_, fields = meta["managedFields"]
		delete(meta, "managedFields")
	}
	if (err == nil) != (wantErr == nil) && !(strings.Contains(string(raw), "managedFields") && err == nil) {
		t.Fatalf("%q: error %v, not %v", raw, err, wantErr)
	}
	if err != nil || wantErr != nil {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%q (managedFields %v):\n got %#v\nwant %#v", raw, fields, got, want)
	}
	wantRaw, err := json.Marshal(want)
	testza.AssertNoError(t, err)
	gotRaw, err := e.Append([]byte("before"), got)
	testza.AssertNoError(t, err)
	if string(gotRaw) != "before"+string(wantRaw) {
		t.Fatalf("%q is written as\n%s\nnot\n%s", raw, gotRaw, wantRaw)
	}
}

var corpus = []string{
	`{}`, ` { "a" : [ ] , "b" : { } , "c" : null } `, `null`, ``, ` `, `[]`, `1`, `{`, `{"a"`, `{"a":`, `{"a":1`, `{"a":1,`, `{"a":1,}`, `{"a":[1,]}`, `{"a":[1 2]}`, `{"a" 1}`, `{a:1}`, `{} {}`, `{}x`,
	`{"a":0,"b":-0,"c":-0.0,"d":1e3,"e":1.0,"f":1E+2,"g":-1.5e-3,"h":9223372036854775807,"i":9223372036854775808,"j":-9223372036854775808,"k":123456789012345678901234567890,"l":1e999}`,
	`{"a":01}`, `{"a":-}`, `{"a":1.}`, `{"a":.5}`, `{"a":1e}`, `{"a":+1}`, `{"a":1e21,"b":1e-7,"c":0.000001,"d":100000000000000000000.0}`,
	`{"a":tru}`, `{"a":true,"b":false,"c":nul}`, `{"a":truex}`,
	`{"a":"\u00e9\n\t\"\\\/ \ud83d\ude00 \ud83d x","é":"ā","b":"<b>&'` + "\u2028\u2029\x7f" + `"}`, "{\"a\":\"\xff\xfe\"}", "{\"a\":\"\x01\"}", `{"a":"\x"}`, `{"a":"\u12"}`, `{"a":"`, `{"a":"\`, "{\"a\":\x00}", "{\"a\":1}\x00",
	`{"a":1,"a":{"b":2},"a":{"c":3}}`,
	`{"metadata":{"name":"a","managedFields":[{"a":"]}\"","b":[1,{"c":null}]}],"uid":"u"},"managedFields":[1],"spec":{"metadata":{"managedFields":[2]}}}`,
	`{"metadata":{"managedFields":null}}`, `{"metadata":{"managedFields":"x","name":1}}`, `{"metadata":{"managedFields":}}`, `{"metadata":{"managedFields":[}`, `{"metadata":{"managedFields":[`, "{\"metadata\":{\"managedFields\":[\x01", `{"metadata":{"managedFields"`, `{"metadata":[{"managedFields":1}]}`,
	`{"data":{"password":"aHVudGVyMg==","n":{"m":["x"]}},"stringData":{"a":"b"}}`,
	strings.Repeat(`{"a":[`, 5001), strings.Repeat(`{"a":`, 9999) + `1` + strings.Repeat(`}`, 9999), strings.Repeat(`{"a":`, 10001) + `1` + strings.Repeat(`}`, 10001),
}

func TestLikeTheOthers(t *testing.T) {
	var d Decoder
	var e Encoder
	for _, raw := range append(corpus, corpus...) {
		same(t, &d, &e, []byte(raw))
	}
	same(t, &d, &e, pod(t))
}

func FuzzLikeTheOthers(f *testing.F) {
	for _, raw := range corpus {
		if len(raw) < 1000 { // the deep ones are slow
			f.Add([]byte(raw))
		}
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		var d Decoder
		var e Encoder
		same(t, &d, &e, raw)
		same(t, &d, &e, raw)
	})
}

// A frame of a watch loses the managedFields of its object and no others.
func TestEvent(t *testing.T) {
	var d Decoder
	got, err := d.Event([]byte(`{"type":"ADDED","metadata":{"managedFields":1},"object":{"metadata":{"name":"a","managedFields":[{}]}}}`))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, map[string]any{"type": "ADDED", "metadata": map[string]any{"managedFields": int64(1)}, "object": map[string]any{"metadata": map[string]any{"name": "a"}}}, got)
}

// What a Secret holds is not in the Decoder once the object is gone.
func TestSecretValuesAreNotKept(t *testing.T) {
	var d Decoder
	for _, raw := range []string{`{"data":{"password":"hunter2","deep":{"er":["hunter2"]}}}`, `{"stringData":{"password":"hunter2"}}`} {
		_, err := d.Object([]byte(raw))
		testza.AssertNoError(t, err)
		_, err = d.Event([]byte(`{"type":"ADDED","object":` + raw + `}`))
		testza.AssertNoError(t, err)
	}
	for _, s := range append(d.seen[:], d.items[:cap(d.items)]...) {
		testza.AssertNotEqual(t, "hunter2", s)
	}
}

func pod(tb testing.TB) []byte {
	raw, err := os.ReadFile("../source/testdata/pod.json")
	testza.AssertNoError(tb, err)
	return raw
}

// The bounds are what this package is for: a pod of 8 KB is read with a third
// of the allocations of util/json, and written with none.
func TestAllocations(t *testing.T) {
	raw := pod(t)
	var d Decoder
	var e Encoder
	var buf []byte
	theirs := testing.AllocsPerRun(200, func() {
		var m map[string]any
		_ = utiljson.Unmarshal(raw, &m)
	})
	ours := testing.AllocsPerRun(200, func() { _, _ = d.Object(raw) })
	if ours*3 > theirs {
		t.Errorf("%v allocations, and %v of util/json", ours, theirs)
	}
	m, err := d.Object(raw)
	testza.AssertNoError(t, err)
	if n := testing.AllocsPerRun(200, func() { buf, _ = e.Append(buf[:0], m) }); n > 0 {
		t.Errorf("%v allocations to write a pod", n)
	}
}

func BenchmarkDecode(b *testing.B) {
	raw := pod(b)
	b.Run("objectjson", func(b *testing.B) {
		b.ReportAllocs()
		var d Decoder
		for range b.N {
			_, _ = d.Object(raw)
		}
	})
	b.Run("apimachinery", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			var m map[string]any
			_ = utiljson.Unmarshal(raw, &m)
		}
	})
}

func BenchmarkEncode(b *testing.B) {
	m, err := new(Decoder).Object(pod(b))
	testza.AssertNoError(b, err)
	b.Run("objectjson", func(b *testing.B) {
		b.ReportAllocs()
		var e Encoder
		var buf []byte
		for range b.N {
			buf, _ = e.Append(buf[:0], m)
		}
	})
	b.Run("encoding", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			_, _ = json.Marshal(m)
		}
	})
}
