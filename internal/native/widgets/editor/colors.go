package editor

import (
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/ui/editor/yamlsyn"
)

// syntax is what the colours of the text are in a theme. Those of tokens have
// a contrast of 4.5:1 or more on the background (TestContrast).
type syntax struct {
	key, str, number, atom, comment, punct, meta, block gui.Color
	// Drawn under the text.
	selection, selectionIdle, match, matchCurrent, caretRow gui.Color
}

// dark is CodeMirror's One Dark, as the web app has it. That is made for a dark
// background and pale on a light one, where the web app has it too; light has
// the same hues.
var (
	dark = syntax{
		key: gui.Hex(0xe06c75), str: gui.Hex(0x98c379), number: gui.Hex(0xd19a66), atom: gui.Hex(0xd19a66),
		comment: gui.Hex(0x8b96a8), punct: gui.Hex(0xabb2bf), meta: gui.Hex(0x56b6c2), block: gui.Hex(0xc8d3df),
		selection: gui.RGBA(59, 130, 246, 90), selectionIdle: gui.RGBA(59, 130, 246, 55),
		match: gui.RGBA(250, 204, 21, 60), matchCurrent: gui.RGBA(250, 204, 21, 120),
		caretRow: gui.RGBA(51, 65, 85, 90),
	}
	light = syntax{
		key: gui.Hex(0xb02a37), str: gui.Hex(0x2f7032), number: gui.Hex(0x8f5300), atom: gui.Hex(0x8f5300),
		comment: gui.Hex(0x5f6b7b), punct: gui.Hex(0x475569), meta: gui.Hex(0x0e6f8a), block: gui.Hex(0x334155),
		selection: gui.RGBA(59, 130, 246, 70), selectionIdle: gui.RGBA(59, 130, 246, 40),
		match: gui.RGBA(250, 204, 21, 90), matchCurrent: gui.RGBA(250, 190, 10, 170),
		caretRow: gui.RGBA(226, 232, 240, 130),
	}
)

// guides are the colours of the levels of indentation, as the web app has them.
var guides = [...]gui.Color{
	gui.RGB(45, 212, 191), gui.RGB(96, 165, 250), gui.RGB(167, 139, 250),
	gui.RGB(244, 114, 182), gui.RGB(251, 146, 60), gui.RGB(250, 204, 21),
}

func (e *Editor) color(k yamlsyn.Kind) gui.Color {
	switch c := e.syntax; k {
	case yamlsyn.Key:
		return c.key
	case yamlsyn.String:
		return c.str
	case yamlsyn.Number:
		return c.number
	case yamlsyn.Bool, yamlsyn.Null:
		return c.atom
	case yamlsyn.Comment:
		return c.comment
	case yamlsyn.Punct:
		return c.punct
	case yamlsyn.Anchor, yamlsyn.Alias, yamlsyn.Tag, yamlsyn.DocMarker, yamlsyn.Directive:
		return c.meta
	case yamlsyn.BlockText:
		return c.block
	}
	return e.c.Fg
}
