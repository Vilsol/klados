import css from "@klados/ui/theme.css?raw";
import {describe, expect, it} from "vitest";
import {BUTTONS, ERROR_TEXT} from "../styles";

// PLUGIN_UI.md 11.1 for the colours the inputs mix from the theme's tokens,
// and for the tokens they use as text, on every ground they are drawn on.

type Rgb = [number, number, number];
const hex = (h: string) => [1, 3, 5].map((i) => Number.parseInt(h.slice(i, i + 2), 16)) as Rgb;
const mix = (a: Rgb, b: Rgb, part: number) => a.map((c, i) => c * part + (b[i] as number) * (1 - part)) as Rgb;
const tokens = (block: string): Record<string, Rgb> =>
  Object.fromEntries([...block.matchAll(/--color-([a-z-]+):\s*(#[0-9a-f]{6})/g)].map((m) => [m[1], hex(m[2] as string)]));
const themes = {
  light: tokens(css.slice(css.indexOf("@theme"), css.indexOf(".dark"))),
  dark: tokens(css.slice(css.indexOf(".dark"), css.indexOf("@media"))),
};

function luminance(c: Rgb): number {
  const [r, g, b] = c.map((v) => (v / 255 <= 0.03928 ? v / 255 / 12.92 : ((v / 255 + 0.055) / 1.055) ** 2.4)) as Rgb;
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}
function contrast(a: Rgb, b: Rgb): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [number, number];
  return (hi + 0.05) / (lo + 0.05);
}

/** The color-mix(in srgb, var(--color-x) N%, y) of a class. */
function mixed(cls: string, t: Record<string, Rgb>): Rgb {
  const m = /color-mix\(in_srgb,var\(--color-([a-z-]+)\)_(\d+)%,(?:var\(--color-([a-z-]+)\)|black)\)/.exec(cls);
  if (!m) {
    throw new Error(`no color-mix in ${cls}`);
  }
  return mix(t[m[1] as string] as Rgb, m[3] ? (t[m[3]] as Rgb) : [0, 0, 0], Number(m[2]) / 100);
}

describe.each(Object.entries(themes))("%s theme", (_, t) => {
  const c = (name: string) => t[name] as Rgb;
  it("error text on the page, on a dialog and in the error box", () => {
    const error = mixed(ERROR_TEXT, t);
    for (const ground of [c("bg"), c("surface"), mix(c("destructive"), c("bg"), 0.1), mix(c("destructive"), c("surface"), 0.1)]) {
      expect(contrast(error, ground)).toBeGreaterThanOrEqual(4.5);
    }
  });
  it("filled buttons", () => {
    expect(contrast(c("accent-fg"), mixed(BUTTONS.primary, t))).toBeGreaterThanOrEqual(4.5);
    expect(contrast(c("accent-fg"), mixed(BUTTONS.danger, t))).toBeGreaterThanOrEqual(4.5);
  });
  it("labels, help and placeholders", () => {
    for (const ground of [c("bg"), c("surface")]) {
      expect(contrast(c("fg"), ground)).toBeGreaterThanOrEqual(4.5);
      expect(contrast(c("muted"), ground)).toBeGreaterThanOrEqual(4.5);
    }
    expect(contrast(c("fg"), c("surface-hover"))).toBeGreaterThanOrEqual(4.5);
    expect(contrast(c("fg"), mix(c("accent"), c("bg"), 0.2))).toBeGreaterThanOrEqual(4.5);
  });
  it("the read-only callout", () => {
    expect(contrast(c("warning"), mix(c("warning"), c("bg"), 0.2))).toBeGreaterThanOrEqual(4.5);
    expect(contrast(c("warning"), mix(c("warning"), c("surface"), 0.2))).toBeGreaterThanOrEqual(4.5);
  });
});
