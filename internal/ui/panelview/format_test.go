package panelview

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/ui/model"
)

var noon = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func TestRelative(t *testing.T) {
	for _, c := range []struct {
		ago   time.Duration
		text  string
		words string
	}{
		{0, "0s ago", "0 seconds ago"},
		{59 * time.Second, "59s ago", "59 seconds ago"},
		{time.Minute, "1m ago", "1 minute ago"},
		{90 * time.Minute, "1h ago", "1 hour ago"},
		{50 * time.Hour, "2d ago", "2 days ago"},
		{-30 * time.Second, "0s ago", "in 30 seconds"},
		{-29 * day, "in 29d", "in 29 days"},
	} {
		at := noon.Add(-c.ago)
		text, until := Relative(at, noon, false)
		testza.AssertEqual(t, c.text, text)
		testza.AssertEqual(t, c.words, Words(at, noon))
		testza.AssertTrue(t, until.After(noon), c.text)
		before, _ := Relative(at, until.Add(-time.Nanosecond), false)
		after, _ := Relative(at, until, false)
		testza.AssertEqual(t, text, before)
		if c.ago != -30*time.Second { // it reads 0s until it is a second past
			testza.AssertNotEqual(t, text, after)
		}
	}
	table, _ := Relative(noon.Add(-3*day), noon, true)
	testza.AssertEqual(t, "3d", table)
}

func TestElapsed(t *testing.T) {
	start, end := noon.Add(-40*time.Minute), noon.Add(60*time.Minute)
	f, until := Elapsed(start, end, noon)
	testza.AssertEqual(t, 40, Percent(f))
	next, _ := Elapsed(start, end, until)
	testza.AssertEqual(t, 41, Percent(next))
	for _, c := range []struct {
		start, end time.Time
		want       int
	}{{noon, noon, 100}, {end, start, 100}, {end, end.Add(day), 0}, {start, noon, 100}} {
		f, _ := Elapsed(c.start, c.end, noon)
		testza.AssertEqual(t, c.want, Percent(f))
	}
}

func TestNumbers(t *testing.T) {
	testza.AssertEqual(t, "2h30m", Duration(9000, 2))
	testza.AssertEqual(t, "1h0m", Duration(3601, 2))
	testza.AssertEqual(t, "1d", Duration(86400, 3))
	testza.AssertEqual(t, "0s", Duration(-5, 2))
	testza.AssertEqual(t, "1,234,567.5", Number(1234567.46))
	testza.AssertEqual(t, "-3", Number(-3))
	testza.AssertEqual(t, "250m", Unit(0.25, "cpu"))
	testza.AssertEqual(t, "1.5 cores", Unit(1.5, "cpu"))
	testza.AssertEqual(t, "1.5 GiB", Unit(1.5*(1<<30), "bytes"))
	testza.AssertEqual(t, "12", Unit(12, "auto"))
}

func TestSecret(t *testing.T) {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	testza.AssertEqual(t, SecretText{Text: "hunter2", IsText: true}, Secret(b64("hunter2"), "auto"))
	testza.AssertEqual(t, SecretText{IsText: true}, Secret("", "auto"))
	testza.AssertEqual(t, SecretText{Text: "ff 00", Note: "Not text, 2 bytes. Copy gives its base64"}, Secret("/wA=", "auto"))
	testza.AssertEqual(t, SecretText{Text: "61", Note: "Not text, 1 byte. Copy gives its base64"}, Secret(b64("a"), "hex"))
	testza.AssertEqual(t, SecretText{Text: "(not base64)"}, Secret("%", "text"))

	long := Secret(b64(strings.Repeat("0123456789abcdef", 1<<16)), "auto")
	testza.AssertEqual(t, "This is the beginning of 1,048,576 bytes. Copy gives all of it", long.Note)
	testza.AssertTrue(t, len(long.Text) <= secretBytes+len("…"))
	lines := Secret(b64(strings.Repeat("a\n", 5000)), "auto")
	testza.AssertEqual(t, secretLines, strings.Count(lines.Text, "a"))
	testza.AssertNotEqual(t, "", lines.Note)
	all := strings.Repeat("a\n", secretLines)
	testza.AssertEqual(t, SecretText{Text: all, IsText: true}, Secret(b64(all), "auto"))

	for _, c := range [][3]string{{"hunter2", "auto", "hunter2"}, {"\xff\x00", "auto", b64("\xff\x00")}, {"a", "hex", b64("a")}, {"a\xff", "text", "a\uFFFD"}} {
		testza.AssertEqual(t, c[2], SecretCopy(b64(c[0]), c[1]))
	}
}

func TestText(t *testing.T) {
	testza.AssertEqual(t, "ab\nc", Clean("a\x00\x1bb\nc"))
	testza.AssertEqual(t, "web gpj.exe", Plain("web\n\u202egpj\u202c.exe"))
	testza.AssertEqual(t, "ab…", Head("abäc", 3))
	for _, url := range []string{"javascript:alert(1)", "file:///etc/passwd", "https://", "https://a.com\\@b.com", " https://a.com", "https://a\u202e.com", "//a.com", "https://a.com:x/"} {
		testza.AssertFalse(t, WebURL(url), url)
	}
	testza.AssertEqual(t, "evil.com", Host("https://bank.com@evil.com/x"))
	testza.AssertEqual(t, "xn--bnk-6cd.com", Host("https://b\u0430nk.com"))
	testza.AssertEqual(t, "example.com/docs/a%20b", HostPath("https://example.com/docs/a%20b"))
	testza.AssertEqual(t, "example.com", HostPath("https://example.com/"))
}

func TestPieces(t *testing.T) {
	text := func(s string) model.RichInline { return model.RichInline{Kind: model.RichInlineKindText, Text: &s} }
	link := func(href string, inlines ...model.RichInline) model.RichInline {
		return model.RichInline{Kind: model.RichInlineKindLink, Href: &href, Inlines: inlines}
	}
	testza.AssertEqual(t, "a b docs (example.com) c", TextOf(Pieces([]model.RichInline{
		text("a\nb "), link("https://example.com/x", text("docs")), text("\nc"),
	})))
	// The text cannot turn round what klados says about the target.
	got := Pieces([]model.RichInline{link("https://evil.net", text("https://bank.com\u202e"))})
	testza.AssertEqual(t, []Piece{{Text: "https://bank.com", URL: "https://evil.net"}, {Text: " (evil.net)", Note: true}}, got)
	got = Pieces([]model.RichInline{link("javascript:alert(1)", text("x"))})
	testza.AssertEqual(t, []Piece{{Text: "x"}, {Text: " (javascript:alert(1))", Note: true}}, got)
	testza.AssertEqual(t, "example.com/x", TextOf(Pieces([]model.RichInline{link("https://example.com/x", text("example.com/x"))})))
}

func TestCode(t *testing.T) {
	kindsOf := func(text, language string) string {
		var b strings.Builder
		for _, l := range Code(text, language) {
			for _, token := range l {
				b.WriteByte("pksac"[token.Kind])
			}
			b.WriteByte('/')
		}
		return b.String()
	}
	testza.AssertEqual(t, "kpc/", kindsOf("a: # b\n", "yaml"))
	testza.AssertEqual(t, "pkpap/", kindsOf(`{"a": 1}`, "json"))
	testza.AssertEqual(t, "k/kpa/c/", kindsOf("[x]\na = 5\n# y", "toml"))
	testza.AssertEqual(t, "apkps/", kindsOf(`if $B "c"`, "shell"))
	testza.AssertEqual(t, "p//p/", kindsOf("a: 1\n\nb", "text"))
	testza.AssertLen(t, Code("", "yaml"), 1)
	testza.AssertEqual(t, "a: 1", Code("a: 1", "yaml")[0].Text())
}

func TestDiff(t *testing.T) {
	say := func(rows []Row) string {
		var b strings.Builder
		for _, r := range rows {
			b.WriteString(map[RowKind]string{Same: "=", Removed: "-", Added: "+", Gap: "~", Blank: "."}[r.Kind] + r.Line.Text())
		}
		return b.String()
	}
	lines := func(s string) []Line { return Code(strings.ReplaceAll(s, " ", "\n"), "") }
	before, after, both := Diff(lines("a b c"), lines("a x y c"), false)
	testza.AssertEqual(t, "=a-b.=c", say(before))
	testza.AssertEqual(t, "=a+x+y=c", say(after))
	testza.AssertEqual(t, "=a-b+x+y=c", say(both))
	_, _, both = Diff(lines("1 2 3 4 5 6 7 8"), lines("1 2 3 4 5 6 7 9"), false)
	testza.AssertEqual(t, "~=5=6=7-8+9", say(both))
	testza.AssertEqual(t, 4, both[0].Count)
	_, _, both = Diff(lines("1 2 3 4 5 6 7 8"), lines("1 2 3 4 5 6 7 9"), true)
	testza.AssertLen(t, both, 9)
}

func TestMemory(t *testing.T) {
	s := NewSession()
	web := s.Memory(Scope{Kind: "p/tab/pods", Object: "prod/shop/web"})
	db := s.Memory(Scope{Kind: "p/tab/pods", Object: "prod/shop/db"})
	testza.AssertTrue(t, web.Open("0", true))
	web.SetOpen("0", false)
	web.SetTab("1", "tls")
	web.SetShowAll("2", true)
	web.SetCardOpen("3", false)
	testza.AssertFalse(t, db.Open("0", true))
	testza.AssertEqual(t, "", db.Tab("1"))
	testza.AssertEqual(t, "tls", web.Tab("1"))
	testza.AssertFalse(t, db.ShowAll("2"))
	testza.AssertFalse(t, web.CardOpen("3", true))
	testza.AssertTrue(t, db.CardOpen("3", true))
	testza.AssertTrue(t, s.Memory(web.scope).ShowAll("2"))
}
