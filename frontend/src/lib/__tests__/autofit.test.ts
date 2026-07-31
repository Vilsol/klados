import {describe, it, expect} from "vitest";
import {measureColumnWidth} from "$lib/components/autofit";

function cell(html: string): HTMLElement {
  const el = document.createElement("div");
  el.innerHTML = html;
  return el;
}

describe("measureColumnWidth", () => {
  it("returns the floor when there is nothing to measure", () => {
    expect(measureColumnWidth([])).toBe(60);
  });

  it("uses an explicit hint instead of the clipped scrollWidth", () => {
    // jsdom reports scrollWidth 0, which is exactly what a clipping cell does
    // in a real browser — the hint has to win.
    expect(measureColumnWidth([cell('<span data-autofit-width="120"></span>')])).toBe(120);
  });

  it("takes the widest hint across cells", () => {
    const cells = [
      cell('<span data-autofit-width="80"></span>'),
      cell('<span data-autofit-width="150"></span>'),
    ];
    expect(measureColumnWidth(cells)).toBe(150);
  });

  it("ignores a non-numeric hint and falls back to scrollWidth", () => {
    expect(measureColumnWidth([cell('<span data-autofit-width="wide"></span>')])).toBe(60);
  });
});
