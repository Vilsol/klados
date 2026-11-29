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

/** Where row index renders inside the content element, in actual pixels. */
export function rowTop(index: number, rowHeight: number, virtualTop: number, actualTop: number): number {
  return actualTop + (index * rowHeight - virtualTop);
}

function clamp(v: number, lo: number, hi: number): number {
  return Math.min(hi, Math.max(lo, v));
}
