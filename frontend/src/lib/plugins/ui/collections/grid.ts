/**
 * Where a key moves the focus from a cell of a grid: the rows are root's
 * [data-row] with their gridcells inside. Undefined for a key that does not
 * move.
 */
export function cellAfter(root: HTMLElement, cell: HTMLElement, key: string, ctrl: boolean): HTMLElement | undefined {
  const rows = [...root.querySelectorAll<HTMLElement>("[data-row]")];
  const cellsOf = (row: HTMLElement | undefined) => (row ? [...row.querySelectorAll<HTMLElement>(":scope > [role=gridcell]")] : []);
  const r = rows.findIndex((row) => row.contains(cell));
  const cells = cellsOf(rows[r]);
  const c = cells.indexOf(cell);
  const rtl = getComputedStyle(root).direction === "rtl";
  const to = (row: number, col: number) => {
    const at = cellsOf(rows[Math.min(rows.length - 1, Math.max(0, row))]);
    return at[Math.min(at.length - 1, Math.max(0, col))];
  };
  switch (key) {
    case "ArrowDown":
      return to(r + 1, c);
    case "ArrowUp":
      return to(r - 1, c);
    case "ArrowRight":
      return to(r, c + (rtl ? -1 : 1));
    case "ArrowLeft":
      return to(r, c + (rtl ? 1 : -1));
    case "PageDown":
      return to(r + 10, c);
    case "PageUp":
      return to(r - 10, c);
    case "Home":
      return to(ctrl ? 0 : r, 0);
    case "End":
      return to(ctrl ? rows.length - 1 : r, cells.length - 1);
    default:
      return undefined;
  }
}
