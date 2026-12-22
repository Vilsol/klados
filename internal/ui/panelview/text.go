package panelview

import (
	"net/url"
	"strings"
	"unicode"

	"golang.org/x/net/idna"
)

// Clean is a text of a model for drawing: line breaks and tabs stay, and other
// control characters go, which would be boxes or move what follows.
func Clean(s string) string {
	return drop(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' })
}

// Plain is a text of a model for a line that also has klados' own words: on one
// line, and without the characters that turn the direction of what follows.
func Plain(s string) string {
	s = drop(s, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\t' || unicode.Is(unicode.Bidi_Control, r)
	})
	if strings.ContainsAny(s, "\n\t") {
		s = strings.Join(strings.Fields(s), " ")
	}
	return s
}

func drop(s string, bad func(rune) bool) string {
	if strings.IndexFunc(s, bad) < 0 {
		return s
	}
	return strings.Map(func(r rune) rune {
		if bad(r) {
			return -1
		}
		return r
	}, s)
}

// Head is the start of s if that is longer than n bytes, with a … at the end.
func Head(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xc0 == 0x80 {
		n--
	}
	return s[:n] + "…"
}

// webURL is raw if a click may open it: http or https, with a host and nothing
// that two readers of URLs take for different ones.
func webURL(raw string) *url.URL {
	if strings.ContainsFunc(raw, func(r rune) bool {
		return r <= ' ' || r == '\\' || unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
	}) {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return nil
	}
	return u
}

// WebURL says whether a click may open raw.
func WebURL(raw string) bool { return webURL(raw) != nil }

// Host is where a URL leads: letters that only look like those of another name
// are spelled out (xn--…).
func Host(raw string) string {
	u := webURL(raw)
	if u == nil {
		return Plain(raw)
	}
	return host(u)
}

func host(u *url.URL) string {
	if ascii, err := idna.ToASCII(u.Host); err == nil {
		return ascii
	}
	return u.Host
}

// HostPath is the text of a link without one.
func HostPath(raw string) string {
	u := webURL(raw)
	if u == nil {
		return Plain(raw)
	}
	path := u.EscapedPath()
	if path == "/" {
		path = ""
	}
	return host(u) + path
}
