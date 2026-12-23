import type {Attachment} from "svelte/attachments";
import type {Chart} from "./chart";
import type {Span} from "./span.svelte";

export interface Controlled {
  chart: () => Chart;
  span: () => Span;
  hides: (series: string) => boolean;
  /** The time at a place on the plot, in pixels, and whether it is on it. */
  time: (px: number) => number;
  inside: (px: number) => boolean;
  drag: (range: {from: number; to: number} | undefined) => void;
  /** Tells a screen reader what the chart has at t. */
  say: (t: number) => void;
}

/** What is less is a click. */
const DRAGS = 4;

/**
 * The pointer and the keys of a plot: the cursor goes to the nearest samples, dragging zooms, twice shows all; arrows
 * (10 with Ctrl), Home and End move the cursor, + and - zoom, Shift+arrows move what is shown, 0 and Escape show all.
 */
export function controls(c: Controlled): Attachment<HTMLElement> {
  return (el) => {
    let from: number | undefined;
    const px = (e: PointerEvent | MouseEvent) => e.clientX - el.getBoundingClientRect().left;

    const point = (at: number) => {
      c.span().cursor = c.inside(at) ? c.chart().at(c.time(at), c.hides)?.t : undefined;
    };
    const onmove = (e: PointerEvent) => {
      point(px(e));
      if (from !== undefined && Math.abs(px(e) - from) >= DRAGS) {
        c.drag({from: c.time(from), to: c.time(px(e))});
      }
    };
    const ondown = (e: PointerEvent) => {
      if (e.button === 0 && e.pointerType !== "touch") {
        from = px(e);
        el.setPointerCapture?.(e.pointerId);
      }
    };
    const onup = (e: PointerEvent) => {
      if (from !== undefined && Math.abs(px(e) - from) >= DRAGS) {
        c.span().zoom(c.time(from), c.time(px(e)));
      }
      from = undefined;
      c.drag(undefined);
    };
    const oncancel = () => {
      from = undefined;
      c.drag(undefined);
    };
    const onleave = () => {
      if (from === undefined) {
        c.span().cursor = undefined;
      }
    };

    /** Moves the cursor by so many samples; it begins at the end. */
    const step = (by: number) => {
      const span = c.span();
      const {shown, all} = span;
      const times = c.chart().times(all, c.hides);
      const last = times.findLastIndex((t) => t <= shown.to);
      const now = span.cursor !== undefined && span.cursor >= shown.from && span.cursor <= shown.to ? span.cursor : undefined;
      let i = last;
      if (now !== undefined || Math.abs(by) === Number.POSITIVE_INFINITY) {
        const here = times.findIndex((t) => t >= (now ?? shown.to));
        i = Math.min(Math.max((here < 0 ? last : here) + by, 0), times.length - 1);
      }
      const t = times[i];
      if (t !== undefined) {
        span.cursor = t;
        span.follow();
        c.say(t);
      }
    };
    const onkey = (e: KeyboardEvent) => {
      if (e.altKey || e.metaKey || (e.ctrlKey && !e.key.startsWith("Arrow"))) {
        return;
      }
      const span = c.span();
      const {from: first, to: last} = span.shown;
      const around = span.cursor ?? (first + last) / 2;
      const forward = e.key === "ArrowRight" ? 1 : -1;
      switch (e.key) {
        case "ArrowLeft":
        case "ArrowRight":
          if (e.shiftKey) {
            span.pan(forward / 4);
          } else {
            step(forward * (e.ctrlKey ? 10 : 1));
          }
          break;
        case "Home":
          step(Number.NEGATIVE_INFINITY);
          break;
        case "End":
          step(Number.POSITIVE_INFINITY);
          break;
        case "Escape":
          if (!span.zoomed && span.cursor === undefined) {
            return;
          }
          if (span.zoomed) {
            span.reset();
          } else {
            span.cursor = undefined;
          }
          break;
        case "+":
        case "=":
          span.zoomBy(0.5, around);
          break;
        case "-":
        case "_":
          span.zoomBy(2, around);
          break;
        case "0":
          span.reset();
          break;
        default:
          return;
      }
      e.preventDefault();
      e.stopPropagation();
    };

    const ondouble = () => c.span().reset();
    const listeners = {
      pointermove: onmove,
      pointerdown: ondown,
      pointerup: onup,
      pointercancel: oncancel,
      pointerleave: onleave,
      dblclick: ondouble,
      keydown: onkey,
    } as Record<string, (e: never) => void>;
    el.tabIndex = 0;
    for (const [name, fn] of Object.entries(listeners)) {
      el.addEventListener(name, fn as EventListener);
    }
    return () => {
      for (const [name, fn] of Object.entries(listeners)) {
        el.removeEventListener(name, fn as EventListener);
      }
    };
  };
}
