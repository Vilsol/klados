import {describe, expect, it} from "vitest";
import {type DiffRow, diffRows} from "../diff";
import {highlight, type Line, lineText} from "../highlight";

const show = (l?: Line) => (l ? lineText(l) : "·");
function rows(left: string, right: string, all = false): string[] {
  return diffRows(highlight(left), highlight(right), left, right, all).map((r: DiffRow) =>
    r.kind === "gap" ? `… ${r.count}` : `${r.kind === "same" ? "=" : "!"} ${show(r.left)} | ${show(r.right)}`,
  );
}

describe("diffRows", () => {
  it("changes, additions and removals, at the ends too", () => {
    expect(rows("a\nb\nc", "a\nB\nc")).toEqual(["= a | a", "! b | B", "= c | c"]);
    expect(rows("a", "a\nb")).toEqual(["= a | a", "! · | b"]);
    expect(rows("a\nb", "b")).toEqual(["! a | ·", "= b | b"]);
    expect(rows("a\nb", "a")).toEqual(["= a | a", "! b | ·"]);
  });

  it("an empty side", () => {
    expect(rows("", "a\nb").filter((r) => r.startsWith("!")).length).toBeGreaterThan(0);
    expect(rows("a", "").length).toBeGreaterThan(0);
  });

  it("leaves out unchanged lines away from changes, unless asked for all", () => {
    const left = Array.from({length: 30}, (_, i) => `l${i}`);
    const right = left.with(15, "changed");
    const some = rows(left.join("\n"), right.join("\n"));
    expect(some[0]).toBe("… 12");
    expect(some.at(-1)).toBe("… 11");
    expect(some).toHaveLength(9);
    expect(rows(left.join("\n"), right.join("\n"), true)).toHaveLength(30);
  });

  it("loses no line, for many random texts", () => {
    let seed = 7;
    const random = (n: number) => {
      seed = (seed * 48_271) % 2_147_483_647;
      return seed % n;
    };
    const doc = () => Array.from({length: 1 + random(12)}, () => "abcd"[random(4)] ?? "").join("\n");
    for (let i = 0; i < 500; i++) {
      const [left, right] = [doc(), doc()];
      const got = diffRows(highlight(left), highlight(right), left, right, true);
      const side = (at: "left" | "right") => got.flatMap((r) => (r.kind !== "gap" && r[at] ? [lineText(r[at])] : [])).join("\n");
      expect(side("left")).toBe(left);
      expect(side("right")).toBe(right);
      expect(got.every((r) => r.kind !== "same" || lineText(r.left) === lineText(r.right))).toBe(true);
    }
  });
});

describe("highlight", () => {
  const TEXTS = {
    yaml: 'a: 1 # c\nb:\n  - "x"\n  - |\n    raw\n    text\n\n? [1, 2]\n: {x: true}\n\t bad: [',
    json: '{"a": [1, null, "x\\n"],\n "b": tru',
    toml: '[t]\na = "x" # c\nb = 1',
    ini: "[s]\na=b\n; c",
    shell: 'for i in 1; do\n echo "$i" # c\ndone',
    log: "plain",
  };
  it("keeps every character of every line", () => {
    for (const [language, text] of Object.entries(TEXTS)) {
      const lines = highlight(text, language);
      expect(lines.map(lineText).join("\n")).toBe(text);
    }
  });

  it("colours keys, strings, atoms and comments", () => {
    const classes = (text: string, language: string) => highlight(text, language).flat().map((p) => [p.text, p.class?.split(" ")[0]]);
    expect(classes('a: "x"', "yaml")).toEqual([["a", "text-accent"], [": ", undefined], ['"x"', "text-success"]]);
    expect(classes("a: 10 # c", "yaml")).toEqual([["a", "text-accent"], [": ", undefined], ["10", "text-warning"], [" ", undefined], ["# c", "text-muted"]]);
    expect(classes('{"a":true}', "json")).toEqual([["{", undefined], ['"a"', "text-accent"], [":", undefined], ["true", "text-warning"], ["}", undefined]]);
    expect(classes("x", "constructor")).toEqual([["x", undefined]]);
  });
});
