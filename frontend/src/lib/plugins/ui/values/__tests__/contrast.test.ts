import css from "@klados/ui/theme.css?raw";
import {describe, expect, it} from "vitest";

// PLUGIN_UI.md 11.1: each tone's text meets WCAG AA (4.5:1) on its badge's
// 20% tint and on the page, in both themes. Checked for the tokens the values
// add (success, warning); the older ones are the list's and are reported in
// the spec's renderer notes.

function tokens(block: string): Record<string, string> {
  return Object.fromEntries([...block.matchAll(/--color-([a-z-]+):\s*(#[0-9a-f]{6})/g)].map((m) => [m[1], m[2]]));
}

const light = tokens(css.slice(css.indexOf("@theme"), css.indexOf(".dark")));
const dark = tokens(css.slice(css.indexOf(".dark"), css.indexOf("@media")));

const rgb = (hex: string) => [1, 3, 5].map((i) => Number.parseInt(hex.slice(i, i + 2), 16));
const mix = (fg: number[], bg: number[], a: number) => fg.map((c, i) => c * a + (bg[i] as number) * (1 - a));
function luminance(c: number[]): number {
  const [r, g, b] = c.map((v) => {
    const s = v / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  }) as [number, number, number];
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}
function contrast(a: number[], b: number[]): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [number, number];
  return (hi + 0.05) / (lo + 0.05);
}

// Inside a panel (.plugin-ui) the older tokens are raised too, and every tone
// also stands on a section's surface.
const panelLight = {...light, ...tokens(css.slice(css.indexOf("\n.plugin-ui {"), css.indexOf("\n.dark .plugin-ui")))};
const panelDark = {...dark, ...tokens(css.slice(css.indexOf("\n.dark .plugin-ui"), css.indexOf(":root:not(.light) .plugin-ui")))};

describe("contrast inside a panel", () => {
  for (const [theme, t] of [["light", panelLight], ["dark", panelDark]] as const) {
    for (const tone of ["accent", "destructive", "muted", "success", "warning"]) {
      it(`${tone} in the ${theme} theme`, () => {
        const fg = rgb(t[tone] as string);
        for (const at of ["bg", "surface"]) {
          const bg = rgb(t[at] as string);
          expect(contrast(fg, mix(fg, bg, 0.2))).toBeGreaterThanOrEqual(4.5);
          expect(contrast(fg, bg)).toBeGreaterThanOrEqual(4.5);
        }
      });
    }
    for (const fill of ["accent", "destructive"]) {
      it(`text on ${fill} in the ${theme} theme`, () => {
        expect(contrast(rgb(t["accent-fg"] as string), rgb(t[fill] as string))).toBeGreaterThanOrEqual(4.5);
      });
    }
  }

  it("the system's dark theme has the same values as the chosen one", () => {
    const system = tokens(css.slice(css.indexOf(":root:not(.light) .plugin-ui")));
    expect({...dark, ...system}).toEqual(panelDark);
  });
});

describe("tone contrast", () => {
  for (const [theme, t] of [["light", light], ["dark", dark]] as const) {
    for (const tone of ["success", "warning"]) {
      it(`${tone} in the ${theme} theme`, () => {
        const fg = rgb(t[tone] as string);
        const bg = rgb(t.bg as string);
        expect(contrast(fg, mix(fg, bg, 0.2))).toBeGreaterThanOrEqual(4.5);
        expect(contrast(fg, bg)).toBeGreaterThanOrEqual(4.5);
      });
    }
  }
});
