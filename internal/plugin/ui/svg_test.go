package ui

import (
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/testenv"
)

const svgHead = `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="50" viewBox="0 0 100 50" font-family="sans-serif">`

func inSVG(s string) string { return `<svg width="100" height="50">` + s + `</svg>` }

func TestPicture_IsWrittenAnew(t *testing.T) {
	for _, c := range [][3]string{
		{"a rectangle takes the colour of the text", `<rect x="1" y="2" width="30" height="4"/>`, `<path d="M1 2L31 2L31 6L1 6Z" fill="currentColor"/>`},
		{"colours", `<g fill="RED"><path d="M0 0h1"/><path d="M0 0h1" fill="#ABC"/><path d="M0 0h1" fill="#11223380"/><path d="M0 0h1" fill="rgb(1, 2, 300)"/><path d="M0 0h1" fill="rgba(10% 20% 0% / 50%)"/></g>`,
			`<path d="M0 0L1 0" fill="#ff0000"/><path d="M0 0L1 0" fill="#aabbcc"/><path d="M0 0L1 0" fill="#112233" fill-opacity="0.502"/><path d="M0 0L1 0" fill="#0102ff"/><path d="M0 0L1 0" fill="#1a3300" fill-opacity="0.5"/>`},
		{"a style counts more than an attribute", `<path d="M0 0h1" fill="red" style="fill: blue !important; behavior: url(x); fill-opacity:.25"/>`, `<path d="M0 0L1 0" fill="#0000ff" fill-opacity="0.25"/>`},
		{"opacities of what is around it", `<g opacity=".5"><g opacity="50%"><path d="M0 0h1" stroke="red" fill="none"/></g></g>`, `<path d="M0 0L1 0" fill="none" stroke="#ff0000" stroke-opacity="0.25" stroke-width="1"/>`},
		{"currentColor is a colour given above", `<g color="red"><path d="M0 0h1" fill="currentColor"/></g><path d="M0 0h1" fill="CurrentColor"/>`, `<path d="M0 0L1 0" fill="#ff0000"/><path d="M0 0L1 0" fill="currentColor"/>`},
		{"places and sizes are of the drawing", `<g transform="translate(10,20) scale(2)"><rect width="3" height="4" stroke="red" stroke-width="1.5" stroke-dasharray="1 2 3"/></g>`,
			`<path d="M10 20L16 20L16 28L10 28Z" fill="currentColor" stroke="#ff0000" stroke-width="3" stroke-dasharray="2 4 6 2 4 6"/>`},
		{"turned around a point", `<rect x="10" y="10" width="10" height="10" transform="rotate(90 10 10)"/>`, `<path d="M10 10L10 20L0 20L0 10Z" fill="currentColor"/>`},
		{"every step of a path", `<path d="m1 1 2 0 0 2zl5 5H9v1c1 1 2 2 3 3s1-1 2 0Q1 2 3 4t1,1.5.5,1"/>`,
			`<path d="M1 1L3 1L3 3ZM1 1L6 6L9 6L9 7C10 8 11 9 12 10C13 11 13 9 14 10C5.33 4.67 1.67 2.67 3 4C4.33 5.33 4.67 5.83 4 5.5C3.33 5.17 3.5 5.5 4.5 6.5" fill="currentColor"/>`},
		{"an arc with its flags together", `<path d="M10 10a5 5 0 0110 0"/>`, `<path d="M10 10C10 7.24 12.24 5 15 5C17.76 5 20 7.24 20 10" fill="currentColor"/>`},
		{"a circle", `<circle cx="10" cy="10" r="5"/>`, `<path d="M15 10C15 12.76 12.76 15 10 15C7.24 15 5 12.76 5 10C5 7.24 7.24 5 10 5C12.76 5 15 7.24 15 10Z" fill="currentColor"/>`},
		{"a path goes on until its error", `<path d="M0 0L5 5L6 oops"/>`, `<path d="M0 0L5 5" fill="currentColor"/>`},
		{"texts stand over shapes", `<text x="5" y="10" text-anchor="end" font-size="8">a &amp;amp; <tspan font-weight="700">b</tspan></text><rect width="1" height="1"/>`,
			`<path d="M0 0L1 0L1 1L0 1Z" fill="currentColor"/><text x="5" y="10" font-size="8" text-anchor="end" fill="currentColor">a &amp;amp; b</text>`},
		{"lines of a text", `<text x="5" y="10" font-size="10" dy=".5em">one<tspan x="5" dy="1.2em" font-family="Courier New">two</tspan> three</text>`,
			`<text x="5" y="15" font-size="10" fill="currentColor">one</text><text x="5" y="27" font-size="10" font-family="monospace" fill="currentColor">two three</text>`},
		{"a shape that crosses itself is filled the same with its outline twice", `<path d="M0 0L10 10L10 0L0 10Z" stroke="red"/>`, `<path d="M0 0L10 10L10 0L0 10ZM0 0L10 10L10 0L0 10Z" fill="currentColor"/><path d="M0 0L10 10L10 0L0 10Z" fill="none" stroke="#ff0000" stroke-width="1"/>`},
		{"and as it was by the other rule", `<path d="M0 0L10 10L10 0L0 10Z" fill-rule="evenodd"/>`, `<path d="M0 0L10 10L10 0L0 10Z" fill="currentColor" fill-rule="evenodd"/>`},
		{"twice around", `<path d="M0 0H9V9H0Z M0 0H9V9H0Z"/><path d="M0 0H9V9H0V0H9V9H0Z"/>`, `<path d="M0 0L9 0L9 9L0 9ZM0 0L9 0L9 9L0 9Z" fill="currentColor"/><path d="M0 0L9 0L9 9L0 9L0 0L9 0L9 9L0 9ZM0 0L9 0L9 9L0 9L0 0L9 0L9 9L0 9Z" fill="currentColor"/>`},
		{"what is not shown", `<g display="none"><rect width="1" height="1"/></g><g visibility="hidden"><rect width="1" height="1"/><rect width="2" height="1" visibility="visible"/></g><rect width="1" height="1" fill="none"/><rect width="1" height="1" opacity="0"/><rect width="0" height="1"/>`,
			`<path d="M0 0L2 0L2 1L0 1Z" fill="currentColor"/>`},
		{"an element of another namespace", `<rect xmlns="http://www.w3.org/1999/xhtml" width="1" height="1"/><s:rect xmlns:s="http://www.w3.org/2000/svg" width="1" height="1"/>`, `<path d="M0 0L1 0L1 1L0 1Z" fill="currentColor"/>`},
	} {
		p, err := readPicture(inSVG(c[1]))
		testza.AssertNoError(t, err, c[0])
		testza.AssertEqual(t, svgHead+c[2]+"</svg>", p.svg, c[0])
		checkPicture(t, p)
	}
}

func TestPicture_ItsSize(t *testing.T) {
	for in, want := range map[string]string{
		`width="206pt" height="188pt" viewBox="0 0 206 188"`:      `width="274.67" height="250.67"`,
		`viewBox="0 0 200 100"`:                                   `width="200" height="100"`,
		`viewBox="0 0 2 1"`:                                       `width="100" height="50"`,
		`width="100%" viewBox="-1e6 0 2e6 1e6"`:                   `width="4096" height="2048"`,
		`width="50" viewBox="0 0 200 100"`:                        `width="50" height="25"`,
		`viewBox="0 0 1e300 1e300"`:                               `width="4096" height="4096"`,
		`width="0"`:                                               "!no width",
		`width="100" height="NaN"`:                                "!no width",
		`width="100" height="1e999"`:                              "!no width",
		`width="1e9" height="1"`:                                  "!1e+09 by 1 pixels",
		`width="4097" height="1"`:                                 "!4097 by 1 pixels",
		`viewBox="0 0 1e9 1"`:                                     "!4096 by 0 pixels",
		`viewBox="0 0 Infinity 1"`:                                "!no width",
		`width="10" height="10" viewBox="0 0 -5 5"`:               `width="10" height="10"`,
		`width="10" height="10" viewBox="0 0 10 10" onload="x()"`: `width="10" height="10"`,
	} {
		p, err := readPicture("<svg " + in + "/>")
		if want, wrong := strings.CutPrefix(want, "!"); wrong {
			testza.AssertNotNil(t, err, in)
			testza.AssertContains(t, fmt.Sprint(err), want, in)
			continue
		}
		testza.AssertNoError(t, err, in)
		testza.AssertContains(t, p.svg, want, in)
		checkPicture(t, p)
	}
	// The parts of a drawing that is wider than its viewBox: in the middle.
	p, err := readPicture(`<svg width="100" height="50" viewBox="10 10 10 10"/>`)
	testza.AssertNoError(t, err)
	x, y := p.at.apply(10, 10)
	testza.AssertEqual(t, []float64{25, 0}, []float64{x, y})
}

// hostileSVGs are attacks, with what is said of them: "!" and an error, or what is left out.
var hostileSVGs = map[string][2]string{
	"script":               {inSVG(`<script>alert(1)</script><rect width="1" height="1" onclick="alert(1)" href="javascript:alert(1)"/>`), "<script>"},
	"script of mixed case": {inSVG(`<ScRiPt>alert(1)</ScRiPt><RECT width="1" height="1"/>`), "<RECT>,<ScRiPt>"},
	"script with a prefix": {`<x:svg xmlns:x="http://www.w3.org/2000/svg" width="9" height="9"><x:script>alert(1)</x:script></x:svg>`, "<script>"},
	"xhtml in the drawing": {`<svg xmlns="http://www.w3.org/2000/svg" xmlns:h="http://www.w3.org/1999/xhtml" width="9" height="9"><h:script src="x"/><h:g><rect width="1" height="1"/></h:g></svg>`, "<g>,<script>"},
	"foreign objects":      {inSVG(`<foreignObject width="9" height="9"><iframe xmlns="http://www.w3.org/1999/xhtml" src="https://evil"/></foreignObject>`), "<foreignObject>"},
	"references":           {inSVG(`<defs><g id="a"><script/></g></defs><use href="#a"/><use xlink:href="https://evil/x.svg#a"/><image href="https://evil/x.png"/><a href="javascript:x"><text>x</text></a>`), "<a>,<image>,<use>"},
	"css":                  {inSVG(`<style>@import url(https://evil); rect{fill:url(https://evil)}</style><rect width="1" height="1" style="fill:url('https://evil');background:url(https://evil)"/><rect width="1" height="1" fill="URL(#a)" clip-path="url(#a)" filter="url(//evil)"/>`), "<style>,clip-path,filter,url()"},
	"animation":            {inSVG(`<rect width="1" height="1"><animate attributeName="href" to="javascript:x"/><set attributeName="onclick" to="x"/></rect><animateTransform/><animateMotion/>`), "<animate>,<animateMotion>,<animateTransform>,<set>"},
	"an svg in the svg":    {inSVG(`<svg onload="x()"><script/></svg>`), "<svg>"},
	"billion laughs":       {`<!DOCTYPE svg [<!ENTITY a "ha"><!ENTITY b "&a;&a;&a;&a;&a;&a;&a;&a;"><!ENTITY c "&b;&b;&b;&b;&b;&b;&b;&b;">]><svg width="9" height="9"><text>&c;</text></svg>`, "!DOCTYPE"},
	"external entity":      {`<!DOCTYPE svg [<!ENTITY x SYSTEM "file:///etc/passwd">]><svg width="9" height="9"><text>&x;</text></svg>`, "!DOCTYPE"},
	"an unknown entity":    {inSVG(`<text>&nbsp;</text>`), "!cannot be read"},
	"doctype of a tool":    {`<?xml version="1.0"?><?xml-stylesheet href="https://evil"?><!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd"><!-- <script> -->` + inSVG(""), ""},
	"cdata":                {inSVG(`<text y="9"><![CDATA[</text><script>alert(1)</script>]]></text><![CDATA[<script>]]>`), ""},
	"text that is markup":  {inSVG(`<text y="9">&lt;script&gt;"'&#x3c;/svg&#62;</text>`), ""},
	"quotes in attributes": {inSVG(`<rect width="1" height="1" fill='red" onload="x' font-family='"&gt;&lt;script&gt;mono'/><text text-anchor='end"x' font-weight='bold"'>a</text>`), "the colour redonloadx"},
	"comments":             {inSVG(`<!-- --><rect width="1"<!-- --> height="1"/>`), "!cannot be read"},
	"utf-16":               {"\xff\xfe<\x00s\x00v\x00g\x00", "!UTF-8"},
	"utf-7":                {`<?xml version="1.0" encoding="UTF-7"?>` + inSVG(`+ADw-script+AD4-`), "!cannot be read"},
	"latin-1":              {"<?xml version='1.0' encoding='ISO-8859-1'?><svg width='9' height='9'><text>\xe9</text></svg>", "!UTF-8"},
	"a zero byte":          {inSVG("<text>a\x00b</text>"), "!cannot be read"},
	"deep":                 {strings.Repeat("<g>", 50_000), "!begins with <g>"},
	"deep in the svg":      {`<svg width="9" height="9">` + strings.Repeat("<g>", 50_000), "!nested deeper"},
	"deep and unknown":     {`<svg width="9" height="9">` + strings.Repeat("<x>", 50_000), "!nested deeper"},
	"not closed":           {`<svg width="9" height="9"><g>`, "!cannot be read"},
	"two":                  {inSVG("") + inSVG("<script/>"), "!more than one element"},
	"html":                 {`<html><svg/></html>`, "!begins with <html>"},
	"nothing":              {"", "!empty"},
	"text only":            {"hello", "!empty"},
	"large":                {inSVG(strings.Repeat(" ", MaxPicture)), "!KiB"},
	"many shapes":          {inSVG(strings.Repeat(`<path d="M0 0h1"/>`, maxSVGShapes+1)), "!more than 5000 shapes"},
	"many points":          {inSVG(`<path d="M0 0` + strings.Repeat("h1", maxSVGPoints) + `"/>`), "!50000 points"},
	"more when written":    {`<svg width="4096" height="1" viewBox="0 0 90000 1">` + `<path fill="none" stroke="red" d="M0 0` + strings.Repeat("c1 1 1 1 1 1", 20_000) + `"/></svg>`, "!KiB of shapes"},
	"many letters":         {inSVG(strings.Repeat(`<text font-size="1">`+strings.Repeat("a", 400)+`</text>`, 51)), "!20000 letters"},
	"overdrawn by letters": {inSVG(strings.Repeat(`<text font-size="200">`+strings.Repeat("W", 400)+`</text>`, 4)), "!more than 64 times"},
	"overdrawn":            {inSVG(strings.Repeat(`<rect width="900" height="900"/>`, 100)), "!more than 64 times"},
	"overdrawn by a line":  {inSVG(`<path stroke="red" stroke-width="99" d="M0 0` + strings.Repeat("h99h-99", 100) + `"/>`), "!more than 64 times"},
	"crossing itself":      {inSVG(`<path d="M0 0` + strings.Repeat("L99 0L1 49L98 49L2 0L99 48L1 1", 200) + `"/>`), "!too complex"},
	"a comb":               {inSVG(`<path d="M0 0` + strings.Repeat("l.02 49l.02-49", 2_400) + `"/>`), "!too complex"},
	"curves without end":   {`<svg width="4096" height="4096"><path fill="none" stroke="red" d="M0 0` + strings.Repeat("C4096 4096 0 4096 4096 0C0 4096 4096 4096 0 0", 1_000) + `"/></svg>`, "!points"},
	"dashes without end":   {inSVG(`<path d="M0 0H99999" stroke="red" stroke-dasharray="0.01"/>`), "stroke-dasharray"},
	"dashes of nothing":    {inSVG(`<path d="M0 0H99999" stroke="red" stroke-dasharray="1e-9"/><path d="M0 0H9" stroke="red" stroke-dasharray="0 0"/><path d="M0 0H9" stroke="red" stroke-dasharray="-1 5"/>`), "stroke-dasharray"},
	"many dashes":          {inSVG(`<path d="M0 0H9" stroke="red" stroke-dasharray="` + strings.Repeat("1 ", 10_000) + `"/>`), "stroke-dasharray"},
	"dashes of many lines": {inSVG(`<g stroke="red" stroke-dasharray="1">` + strings.Repeat(`<path d="M0 0H9999"/>`, 100) + `</g>`), "stroke-dasharray"},
	"numbers that are none": {inSVG(`<rect x="NaN" y="Infinity" width="1" height="1"/><rect width="1e400" height="1"/><rect width="1e308" height="1e308" transform="scale(1e308)"/><path d="M0 0L1e200 1e200"/><path d="M0 0" transform="scale(NaN)"/><path d="M0 0L0x10 0"/>`),
		"a shape out of range,the rest of a path with an error,transform"},
	"huge strokes":     {inSVG(`<path d="M0 0h1" stroke="red" stroke-width="1e300"/><path d="M0 0h1" stroke="red" stroke-width="-5"/>`), ""},
	"huge and no text": {inSVG(`<text font-size="1e9">a</text><text font-size="0">b</text><text x="1e99">c</text>`), "a text out of range"},
	"turned text":      {inSVG(`<text transform="rotate(5)">a</text><text transform="scale(-1 1)">a</text><text transform="scale(2 1)">b</text>`), "a turned or stretched text"},
	"a long name":      {inSVG(`<` + strings.Repeat("x", 9999) + `/>`), "<" + strings.Repeat("x", 40) + "…>"},
}

func TestPicture_Hostile(t *testing.T) {
	for name, c := range hostileSVGs {
		var p *picture
		var err error
		took := testenv.CPU(t, func() { p, err = readPicture(c[0]) })
		testza.AssertTrue(t, took < 2*time.Second, name)
		if want, wrong := strings.CutPrefix(c[1], "!"); wrong {
			testza.AssertNotNil(t, err, name)
			testza.AssertContains(t, fmt.Sprint(err), want, name)
			testza.AssertTrue(t, len(err.Error()) < 400, name)
			continue
		}
		testza.AssertNoError(t, err, name)
		testza.AssertEqual(t, c[1], strings.Join(p.left, ","), name)
		checkPicture(t, p)
	}
}

// A scale beyond all numbers does not switch the limits off for what follows.
func TestPicture_EndlessScale(t *testing.T) {
	line := `<path d="M0 0L100 0" stroke="red" stroke-dasharray="0.01 0.01"/>`
	p, err := readPicture(inSVG(`<path transform="` + strings.Repeat("scale(90000)", 60) + `" d="M0 0L0 0" stroke="red" stroke-dasharray="0 1"/>` + strings.Repeat(line, 9)))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 1, strings.Count(p.svg, "dasharray"))
	testza.AssertEqual(t, []string{"a shape out of range", "stroke-dasharray"}, p.left)
	checkPicture(t, p)
}

var (
	svgNumeric = `-?[0-9]{1,6}(\.[0-9]{1,3})?`
	svgAllowed = map[string]map[string]*regexp.Regexp{
		"svg": {"xmlns": regexp.MustCompile(`^http://www\.w3\.org/2000/svg$`), "width": oneOf(svgNumeric), "height": oneOf(svgNumeric), "viewBox": oneOf("0 0 " + svgNumeric + " " + svgNumeric), "font-family": oneOf("sans-serif")},
		"path": {
			"d":    oneOf(`M` + svgNumeric + ` ` + svgNumeric + `([ML]` + svgNumeric + ` ` + svgNumeric + `|C` + svgNumeric + `( ` + svgNumeric + `){5}|Z)+`),
			"fill": oneOf("none|currentColor|#[0-9a-f]{6}"), "fill-opacity": oneOf(`0\.[0-9]{1,3}`), "fill-rule": oneOf("evenodd"),
			"stroke": oneOf("currentColor|#[0-9a-f]{6}"), "stroke-opacity": oneOf(`0\.[0-9]{1,3}`), "stroke-width": oneOf(svgNumeric),
			"stroke-linecap": oneOf("round|square"), "stroke-linejoin": oneOf("round|bevel"), "stroke-dasharray": oneOf(svgNumeric + `( ` + svgNumeric + `){1,15}`), "stroke-dashoffset": oneOf(svgNumeric),
		},
		"text": {
			"x": oneOf(svgNumeric), "y": oneOf(svgNumeric), "font-size": oneOf(svgNumeric), "font-family": oneOf("monospace"), "font-weight": oneOf("bold"), "font-style": oneOf("italic"),
			"text-anchor": oneOf("middle|end"), "fill": oneOf("currentColor|#[0-9a-f]{6}"), "fill-opacity": oneOf(`0\.[0-9]{1,3}`),
		},
	}
)

func oneOf(s string) *regexp.Regexp { return regexp.MustCompile("^(" + s + ")$") }

// checkPicture holds what was written to the few words that there are, and to
// staying as it is when it is read again.
func checkPicture(t testing.TB, p *picture) {
	t.Helper()
	d := xml.NewDecoder(strings.NewReader(p.svg))
	depth := 0
	for {
		tok, err := d.RawToken()
		if err == io.EOF {
			break
		}
		testza.AssertNoError(t, err)
		switch tok := tok.(type) {
		case xml.StartElement:
			attrs := svgAllowed[tok.Name.Local]
			if attrs == nil || tok.Name.Space != "" || (tok.Name.Local == "svg") != (depth == 0) || depth > 1 {
				t.Fatalf("element %v at depth %d in %.300s", tok.Name, depth, p.svg)
			}
			depth++
			var names []string
			for _, a := range tok.Attr {
				if re := attrs[a.Name.Local]; re == nil || a.Name.Space != "" || !re.MatchString(a.Value) || slices.Contains(names, a.Name.Local) {
					t.Fatalf("attribute %v=%.100q in %.300s", a.Name, a.Value, p.svg)
				}
				names = append(names, a.Name.Local)
			}
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth != 2 {
				t.Fatalf("text %.100q outside a text", tok)
			}
		default:
			t.Fatalf("a %T", tok)
		}
	}
	again, err := readPicture(p.svg)
	testza.AssertNoError(t, err)
	if again.svg != p.svg || len(again.left) > 0 {
		t.Fatalf("read again it is another:\n%.600s\n%.600s\nleft: %v", p.svg, again.svg, again.left)
	}
}

func FuzzPicture(f *testing.F) {
	for _, c := range hostileSVGs {
		if len(c[0]) < 2_000 {
			f.Add(c[0])
		}
	}
	f.Add(`<svg width="100pt" viewBox="1 2 30 40"><g transform="skewX(10) matrix(1 2 3 4 5 6)" stroke="#12345678" stroke-dasharray="3 1.234 5" stroke-dashoffset="-3"><path d="M1 2a3 4 5 0110 0T5 5s1 2 3 4zm1 1" stroke-linecap="round"/><ellipse rx="3" ry="4"/><rect rx="1" width="5" height="6" fill-rule="evenodd"/><polygon points="1,2 3,4 5,6"/></g><text x="1 2" y="3" dominant-baseline="middle" font-style="italic">a<tspan x="5" dy="1em">b</tspan></text></svg>`)
	f.Fuzz(func(t *testing.T, src string) {
		p, err := readPicture(src)
		if err != nil {
			return
		}
		checkPicture(t, p)
	})
}

var (
	svgWords = []string{"0", "1", "-3.7", "12", "45", "99.995", ".005", "1e3", "-1e5", "1e9", "1e-9", "1e308", "-0", "50%", "2em", "7pt", "NaN", "0x1", "none", "red", "#1234", "#abcdef", "currentColor", "inherit",
		"rgb(1 2 3/.4)", "url(#a)", "middle", "end", "central", "hanging", "bold", "italic", "monospace", "evenodd", "round", "hidden", "visible", "1 2", "3 1.234 5", "0 0", "1e-3 1e-3", "translate(3.333 4)", "scale(-2 .5)", "scale(3)", "rotate(30 5 5)", "skewX(40)",
		"matrix(1e-3 0 0 1e-3 1e5 0)", "matrix(1 2 3 4 5 6)", "scale(1e200)", "1,2 3,4 5", "fill:red;opacity:.5", "\"<&'>"}
	svgElements = []string{"g", "path", "rect", "circle", "ellipse", "line", "polyline", "polygon", "text", "tspan", "svg", "script", "defs", "x:g"}
	svgNames    = []string{"d", "fill", "stroke", "stroke-width", "stroke-dasharray", "stroke-dashoffset", "opacity", "fill-opacity", "transform", "x", "y", "width", "height", "rx", "ry", "cx", "cy", "r", "x1", "y2", "points", "font-size", "dy", "dx",
		"text-anchor", "dominant-baseline", "font-family", "font-weight", "font-style", "fill-rule", "stroke-linecap", "stroke-linejoin", "color", "visibility", "style", "onclick", "x:fill"}
)

// svgOf is a document that parses, made of choices.
func svgOf(b []byte) string {
	c := newChoices(b)
	word := func() string { return svgWords[c.next()%len(svgWords)] }
	value := func(name string) string {
		if name != "d" {
			return word()
		}
		d := ""
		for range 1 + c.next()%6 {
			d += string("MLHVCSQTAZmlhvcsqtaz"[c.next()%20])
			for range c.next() % 9 {
				d += word() + " "
			}
		}
		return d
	}
	var s strings.Builder
	attrs := func(names []string) {
		seen := map[string]bool{}
		for range c.next() % 6 {
			if name := names[c.next()%len(names)]; !seen[name] {
				seen[name] = true
				s.WriteString(" " + name + `="`)
				_ = xml.EscapeText(&s, []byte(value(name)))
				s.WriteString(`"`)
			}
		}
	}
	s.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:x="x" width="` + []string{"100", "33.337pt", "4096", "1"}[c.next()%4] + `" viewBox="` + []string{"0 0 100 50", "-7 3 11 13", "0 0 1e5 1e5", "0 0 1e-3 2e-3"}[c.next()%4] + `"`)
	attrs(svgNames[:8])
	s.WriteString(">")
	var open []string
	for len(c.b) > 0 {
		switch n := c.next(); {
		case n%4 == 0 && len(open) > 0:
			s.WriteString("</" + open[len(open)-1] + ">")
			open = open[:len(open)-1]
		case n%4 == 1:
			_ = xml.EscapeText(&s, []byte(word()+" "))
		default:
			open = append(open, svgElements[c.next()%len(svgElements)])
			s.WriteString("<" + open[len(open)-1])
			attrs(svgNames)
			s.WriteString(">")
		}
	}
	for _, name := range slices.Backward(open) {
		s.WriteString("</" + name + ">")
	}
	return s.String() + "</svg>"
}

func FuzzPictureChoices(f *testing.F) {
	f.Add([]byte("\x00\x00\x00"))
	f.Add([]byte("\x01\x01\x02\x01\x13\x02\x14\x02\x01\x03\x00\x04\x00\x02\x01\x02\x01\x0a\x02\x03\x04\x05\x06\x07"))
	// Just under what is too complex, until its outline was written twice.
	f.Add([]byte("\x17\x17\x17\x17\x17\x17\x17\xfa\x00\x17\xfa91%1201Y1%1611"))
	f.Fuzz(func(t *testing.T, b []byte) {
		src := svgOf(b)
		p, err := readPicture(src)
		if err != nil {
			if strings.Contains(err.Error(), "cannot be read") {
				t.Fatalf("%v: %s", err, src)
			}
			return
		}
		checkPicture(t, p)
	})
}
