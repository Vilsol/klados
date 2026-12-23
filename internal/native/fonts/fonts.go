// Package fonts has the fonts that klados brings: Inter for the interface and
// JetBrains Mono for code, those of the web app. Everything is drawn and measured
// with them, on every machine; the system's fonts are for the characters that
// they lack (CJK, emoji). Importing it is enough. make.py makes the files.
package fonts

import (
	"embed"
	"unicode"

	"github.com/go-gui-org/go-glyph"
)

// The families, for text styles.
const (
	Sans = "Inter"
	Mono = "JetBrains Mono NL" // no ligatures: "!=" stays two characters
)

//go:embed *.ttf
var files embed.FS

func init() {
	var fonts [][]byte
	// In this order: Inter stands in for a family that is not there.
	for _, family := range []string{"Inter", "JetBrainsMonoNL"} {
		for _, style := range []string{"Regular", "Bold", "Italic", "BoldItalic"} {
			data, err := files.ReadFile(family + "-" + style + ".ttf")
			if err != nil {
				panic(err)
			}
			fonts = append(fonts, data)
		}
	}
	glyph.SetAppFonts(fonts...)
}

// OnMissing has tell called for text with a character that neither these fonts
// nor the system's have, with a name for its kind. It is called while a frame is
// built, each time that go-glyph finds out.
func OnMissing(tell func(kind string)) {
	glyph.OnMissingGlyph = func(cluster string) {
		if kind := kindOf(cluster); kind != "" {
			tell(kind)
		}
	}
}

// kindOf is the script of a character, and not the character itself, which may
// be a part of a secret. It is empty for what is not one, such as the bytes of
// a binary in a log.
func kindOf(cluster string) string {
	for _, r := range cluster {
		switch {
		case unicode.Is(unicode.Co, r):
			return "icons of a Nerd Font"
		case !unicode.IsGraphic(r):
			continue
		case unicode.In(r, unicode.Common, unicode.Inherited):
			return "symbols or emoji"
		}
		for script, table := range unicode.Scripts {
			if unicode.Is(table, r) {
				return script
			}
		}
	}
	return ""
}
