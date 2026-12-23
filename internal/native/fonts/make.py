r"""Makes the embedded fonts from the releases of their projects, whose checksums
nixpkgs has. Both are under the SIL Open Font License without a reserved name.

    out() { nix build --inputs-from . --no-link --print-out-paths "nixpkgs#$1"; }
    PYTHONPATH=$(echo "$(out python3Packages.fonttools)"/lib/python3*/site-packages) "$(out python3)/bin/python3" \
      internal/native/fonts/make.py "$(out inter)" "$(out jetbrains-mono)"

All characters stay. Out go hinting instructions, which go-glyph does not run, and
the alternatives that a program has to ask for. Inter also loses its contextual
alternates, which draw "->" as an arrow, and gets digits of one width, so that a
number that counts does not make its row jitter.
"""

import pathlib
import sys

from fontTools import subset
from fontTools.fontBuilder import FontBuilder
from fontTools.pens.ttGlyphPen import TTGlyphPen
from fontTools.ttLib import TTCollection, TTFont

inter, jetbrains = (pathlib.Path(p) / "share/fonts/truetype" for p in sys.argv[1:])
here = pathlib.Path(__file__).parent
styles = ["Regular", "Italic", "Bold", "BoldItalic"]


def write(font, name):
    options = subset.Options()
    options.hinting = False
    options.layout_features = ["kern", "mark", "mkmk", "ccmp", "locl"]
    options.name_IDs = ["*"]
    options.notdef_outline = True
    s = subset.Subsetter(options)
    s.populate(unicodes=font.getBestCmap())
    s.subset(font)
    # The same input makes the same file.
    font["head"].modified = font["head"].created
    font.recalcTimestamp = False
    font.save(here / name)


for font in TTCollection(inter / "Inter.ttc").fonts:
    style = font["name"].getDebugName(6).removeprefix("Inter-")
    if style in styles:
        for table in font["cmap"].tables:
            for digit in range(ord("0"), ord("9") + 1):
                if digit in table.cmap:
                    # Some tables share one cmap.
                    table.cmap[digit] = table.cmap[digit].removesuffix(".tf") + ".tf"
        write(font, f"Inter-{style}.ttf")

for style in styles:
    write(TTFont(jetbrains / f"JetBrainsMonoNL-{style}.ttf"), f"JetBrainsMonoNL-{style}.ttf")

# For the tests: a font with one character, U+4E2D, which is a filled square.
square = TTGlyphPen(None)
square.moveTo((0, 0))
for point in [(0, 1000), (1000, 1000), (1000, 0)]:
    square.lineTo(point)
square.closePath()
fb = FontBuilder(1000, isTTF=True)
fb.setupGlyphOrder([".notdef", "square"])
fb.setupCharacterMap({0x4E2D: "square"})
fb.setupGlyf({".notdef": TTGlyphPen(None).glyph(), "square": square.glyph()})
fb.setupHorizontalMetrics({".notdef": (1000, 0), "square": (1000, 0)})
fb.setupHorizontalHeader(ascent=1000, descent=0)
fb.setupNameTable({"familyName": "Klados Test Square", "styleName": "Regular"})
fb.setupOS2()
fb.setupPost()
fb.font["head"].created = fb.font["head"].modified = 0
fb.font.recalcTimestamp = False
fb.save(here / "testdata/square.ttf")
