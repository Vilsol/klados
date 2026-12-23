package logview

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/ui/term"
)

// parts are the coloured ones of a line, each with the name of its colour.
func parts(text string) (out []string) {
	names := map[term.Run]string{inkKey: "key", inkNumber: "number", inkBad: "bad", inkWarn: "warn", inkInfo: "info", inkDebug: "debug"}
	runs := highlight(text)
	for i, r := range runs {
		style := r
		if style.Off = 0; names[style] == "" {
			continue
		}
		out = append(out, names[style]+" "+text[r.Off:runs[i+1].Off])
	}
	return out
}

func TestFormats(t *testing.T) {
	for _, c := range []struct {
		text string
		want []string
	}{
		{`{"level":"warn","msg":"level: error","id":7,"ok":true,"deep":{"level":"error"}}`, []string{
			`key "level"`, `warn "warn"`, `key "msg"`, `key "id"`, "number 7", `key "ok"`, "number true", `key "deep"`, `key "level"`,
		}},
		{`{"level":50,"time":1700000000}`, []string{`key "level"`, "bad 50", `key "time"`}},
		{`{"level":"info","msg":"cut o`, []string{`key "level"`, `info "info"`, `key "msg"`}},
		{`level=error msg="a = b" took=12 http.path=/x`, []string{"key level", "bad error", "key msg", "key took", "number 12", "key http.path"}},
		{`I1222 08:15:30.123456       1 main.go:42] "Synced" pod="a/b" count=3`, []string{"info I", "key pod", "key count", "number 3"}},
		{`E1222 08:15:30.123456 1 a.go:1] error=x`, []string{"bad E", "key error"}},
		{`10.0.0.7 - joe [22/Dec/2026:08:15:30 +0000] "GET /a?b=1&c=2 HTTP/1.1" 503 12 "-" "curl \"8\""`, []string{"key 10.0.0.7", "number GET", "bad 503"}},
		{`::1 - - [22/Dec/2026:08:15:30 +0000] "-" 400 0`, []string{"key ::1", "warn 400"}},
		{`[2026-12-22T08:15:30.000Z] "POST /v1 HTTP/2" 200 - via_upstream`, []string{"number POST", "info 200"}},
		{"INFO start error", []string{"info INFO"}},
		{"[warn] x", []string{"warn warn"}},
		{"terror informed x debugging", nil},
		{"E1203 err=nil", []string{"bad err"}},
		{"GET /a?b=1&c=2", nil},
		{"", nil},
		{"[", nil},
		{"{", nil},
	} {
		testza.AssertEqual(t, c.want, parts(c.text), c.text)
	}
}

func TestOpenAJSONLine(t *testing.T) {
	r := newRig(t, DefaultLimits, 60, 10)
	r.add(numbered(0, 20)...)
	r.add(`{"level":"error","n":1.50,"s":"1","nothing":null,"list":["a",{"b":[]}],"err":"at x\n\tat \u001b[31my\u202e"}`)
	n := r.Here()
	can, open := r.Opens(n)
	testza.AssertTrue(t, can && !open && r.Follow())
	r.Open(n, true)
	want := []string{
		`  level: error`, `  n: 1.50`, `  s: "1"`, `  nothing: null`, `  list:`, `    - a`, `    -`, `      b: []`, `  err: at x`, `       \u0009at \u001b[31my\u202e`,
	}
	got := r.shown()
	testza.AssertFalse(t, r.Follow(), "it is to be read")
	testza.AssertTrue(t, strings.HasPrefix(got[0], `{"level"`), "as much of it is in view as there is room for")
	testza.AssertEqual(t, want[:9], got[1:])
	r.ScrollRows(1)
	testza.AssertEqual(t, want, r.shown())
	testza.AssertTrue(t, r.Follow(), "this is the end")

	// The line is copied as it was written, what is selected of its fields as
	// it is shown.
	r.Select(Pos{Line: n}, Pos{Line: n}, WholeLines)
	testza.AssertTrue(t, strings.HasPrefix(r.SelectedText(), `{"level":"error"`) && !strings.Contains(r.SelectedText(), "\n"))
	r.Select(r.PosAt(&r.Rows()[0], 2), r.PosAt(&r.Rows()[1], 8), Cells)
	testza.AssertEqual(t, "level: error\n  n: 1.50", r.SelectedText())

	// Wrapped it is the same, below the time.
	r.SetWrap(true)
	r.SetSize(30, 40)
	r.Unselect()
	r.ToEnd()
	testza.AssertTrue(t, slices.Contains(r.shown(), "      b: []"), r.shown())

	r.Open(n, false)
	testza.AssertFalse(t, slices.Contains(r.shown(), "      b: []"))
	r.Open(n-1, true)
	testza.AssertFalse(t, r.Opened(), "no JSON")
	r.Open(n, true)
	r.SetFormats(false)
	testza.AssertFalse(t, slices.Contains(r.shown(), "      b: []"), "one switch turns all of it off")
	can, _ = r.Opens(n)
	testza.AssertFalse(t, can)
}

func TestWalkFromLineToLine(t *testing.T) {
	r := newRig(t, DefaultLimits, 60, 5)
	r.add(numbered(0, 20)...)
	r.Walk(-1)
	testza.AssertEqual(t, "line 19", r.SelectedText())
	for range 7 {
		r.Walk(-1)
	}
	testza.AssertEqual(t, "line 12", r.SelectedText())
	testza.AssertTrue(t, slices.Contains(r.shown(), "line 12"))
	r.Walk(100)
	testza.AssertEqual(t, "line 19", r.SelectedText())
}

// Lines that somebody wrote to do harm cost no more than others.
func TestHostileLines(t *testing.T) {
	const mega = 1 << 20
	deep := strings.Repeat(`{"a":[`, mega/14) + strings.Repeat("]}", mega/14)
	for name, text := range map[string]string{
		"nested":            deep,
		"nested beyond any": strings.Repeat("[", mega/2) + strings.Repeat("]", mega/2),
		"one value":         `{"a":"` + strings.Repeat("x", mega) + `"}`,
		"many fields":       `{"a":[1` + strings.Repeat(",1", mega/2) + "]}",
		"many lines":        `{"a":"` + strings.Repeat(`\n`, mega/2) + `"}`,
		"open quotes":       strings.Repeat(`a="`, mega/3),
		"pairs":             strings.Repeat("a=1 ", mega/4),
		"brackets":          "a b c [" + strings.Repeat(`"`, mega),
		"controls":          `{"a":"` + strings.Repeat(`\u001b[2J`, 1000) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			testza.AssertTrue(t, len(highlight(text)) <= coloured)
			rows := fieldsOf(text)
			testza.AssertTrue(t, len(rows) <= mostFields+1, len(rows))
			for _, row := range rows {
				testza.AssertTrue(t, len(row.Text) < 8*longest, len(row.Text))
				testza.AssertFalse(t, strings.ContainsAny(row.Text, "\x1b\n\t"))
			}
			r := newRig(t, DefaultLimits, 80, 20)
			r.add(text)
			r.Open(r.Here(), true)
			testza.AssertTrue(t, len(r.shown()) > 0)
		})
	}
}

func FuzzFormats(f *testing.F) {
	for _, s := range []string{`{"level":10,"a":[{}]}`, `I1222 08:15:30.1 1 a.go:1] a=b`, `h i u [t] "GET / x" 200 1`, `a="b\"c" level=warn`, `[{"a":"b"}]`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		last := -1
		for _, r := range highlight(text) {
			if int(r.Off) <= last || int(r.Off) > len(text) {
				t.Fatalf("a run at %d after one at %d of %d", r.Off, last, len(text))
			}
			last = int(r.Off)
		}
		if isJSON(text) {
			fieldsOf(text)
		}
	})
}

// BenchmarkOpenPage is what a page of lines of every format costs the first time.
func BenchmarkFormats(b *testing.B) {
	for name, line := range map[string]string{
		"json": `{"level":"info","ts":"2026-12-22T08:15:30Z","msg":"request done","id":7,"path":"/api/v1/items/7","took_ms":12}`, "logfmt": `level=info msg="request" method=GET path=/api/v1/items/7 status=200 took=12ms`,
		"plain": "a line without any format that goes on for about as long as the others do, 12ms",
	} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				highlight(line)
				isJSON(line)
			}
		})
	}
}

func ExampleView_Hide() {
	v := NewView(NewStore(DefaultLimits), nil, nil)
	web, db := v.AddOrigin(Origin{Label: "A web | "}), v.AddOrigin(Origin{Label: "B db  | "})
	for i := range 4 {
		v.S.Append(Line{From: []int{web, db}[i%2], Text: fmt.Append(nil, "line ", i)})
	}
	v.Hide(map[int]bool{db: true})
	v.SelectAll()
	fmt.Println(v.SelectedText())
	// Output:
	// A web | line 0
	// A web | line 2
}
