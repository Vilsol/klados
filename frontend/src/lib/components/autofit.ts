/**
 * Widest content width across a column's cells, floored at `floor`.
 *
 * Cells that clip their own content (the container squares) report a clipped
 * `scrollWidth`, which would shrink the column instead of fitting it. Such cells
 * publish their true width on a `data-autofit-width` descendant instead.
 */
export function measureColumnWidth(cells: Iterable<Element>, floor = 60): number {
  let max = floor;
  for (const cell of cells) {
    const el = cell as HTMLElement;
    const hint = Number(el.querySelector<HTMLElement>("[data-autofit-width]")?.dataset.autofitWidth);
    max = Math.max(max, Number.isFinite(hint) && hint > 0 ? hint : el.scrollWidth);
  }
  return max;
}
