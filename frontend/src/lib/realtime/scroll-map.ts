// Fixed-height virtual scrolling over totals the browser cannot lay out.
//
// Browsers cap an element's height (Firefox near 17.9M px, Chromium and
// WebKit near 33.5M px); a million 36px rows is 36M px. Above MAX_SCROLL_PX
// the scroll range is compressed: the content element is MAX_SCROLL_PX tall
// and a scrollbar position maps linearly onto the full virtual range. Rows are
// positioned relative to the real scrollTop, so they stay exactly rowHeight
// apart and scroll natively between scrollbar jumps.
//
// "Virtual" offsets are in uncompressed pixels (index × rowHeight); "actual"
// offsets are what the scroll element reports.

export const MAX_SCROLL_PX = 8_000_000;

export interface ScrollLayout {
  /** Height of the scrollable content element, in actual pixels. */
  contentHeight: number;
  /** Largest virtual scroll offset. */
  maxVirtual: number;
  /** Virtual pixels per actual pixel; 1 when the list fits. */
  scale: number;
}

export function scrollLayout(total: number, rowHeight: number, viewport: number, cap = MAX_SCROLL_PX): ScrollLayout {
  const full = Math.max(0, total) * rowHeight;
  const maxVirtual = Math.max(0, full - viewport);
  if (full <= cap) {
    return {contentHeight: full, maxVirtual, scale: 1};
  }
  const maxActual = Math.max(1, cap - viewport);
  return {contentHeight: cap, maxVirtual, scale: maxVirtual / maxActual};
}

export function toVirtual(layout: ScrollLayout, actual: number): number {
  return clamp(actual * layout.scale, 0, layout.maxVirtual);
}

export function toActual(layout: ScrollLayout, virtual: number): number {
  return clamp(virtual, 0, layout.maxVirtual) / layout.scale;
}

export interface VisibleRange {
  /** First row index at least partly visible. */
  first: number;
  /** Rows to render from first (visible plus one partial). */
  count: number;
}

export function visibleRange(total: number, rowHeight: number, viewport: number, virtualTop: number): VisibleRange {
  if (total <= 0 || rowHeight <= 0) {
    return {first: 0, count: 0};
  }
  const first = Math.min(total - 1, Math.max(0, Math.floor(virtualTop / rowHeight)));
  const count = Math.min(total - first, Math.ceil(viewport / rowHeight) + 1);
  return {first, count};
}

/** Rows rendered past the edge of the viewport the list scrolls towards, so a scroll step does not uncover unrendered area. */
export const OVERSCAN_ROWS = 8;

/**
 * The rows to render: the visible range plus overscan on the side the list
 * last scrolled towards (above when back is set, else below; the other edge
 * is not uncovered by scrolling). The overscan is capped by what the server
 * window keeps around the viewport (see ViewStore's window request), so the
 * extra rows are ones the window already holds.
 */
export function renderRange(visible: VisibleRange, total: number, viewportRows: number, maxWindowRows: number, back = false): VisibleRange {
  if (visible.count === 0) {
    return visible;
  }
  const rows = Math.min(viewportRows, maxWindowRows);
  const extra = Math.max(0, Math.min(OVERSCAN_ROWS, 2 * rows, Math.floor((maxWindowRows - rows) / 2)));
  const first = Math.max(0, visible.first - (back ? extra : 0));
  const end = Math.min(total, visible.first + visible.count + (back ? 0 : extra));
  return {first, count: end - first};
}

/** Where row index renders inside the content element, in actual pixels. */
export function rowTop(index: number, rowHeight: number, virtualTop: number, actualTop: number): number {
  return actualTop + (index * rowHeight - virtualTop);
}

function clamp(v: number, lo: number, hi: number): number {
  return Math.min(hi, Math.max(lo, v));
}
