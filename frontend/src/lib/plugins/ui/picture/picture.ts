import type {Picture} from "../model";

/** How high a picture is drawn at most, in pixels (internal/ui/panelview/picture.go has the same). */
const HIGHEST: Record<Picture["size"], number> = {m: 240, l: 480, full: 2000};

/** How wide a picture is drawn in much room: in its own size, unless it fills the room. */
export function widest({size, width, height}: Picture): number {
  return Math.min(size === "full" ? Number.POSITIVE_INFINITY : width, (HIGHEST[size] / height) * width);
}

/** Below two thirds of its size its words cannot be read: then it scrolls. */
export const narrowest = (p: Picture): number => Math.min((p.width * 2) / 3, widest(p));

/**
 * The picture for an <img>, which runs no script and asks nobody for anything.
 * In an image currentColor is black, so the colour of the text is put in.
 */
export function source(svg: string, ink: string): string {
  return `data:image/svg+xml,${encodeURIComponent(svg.replace("<svg ", () => `<svg color="${ink}" `))}`;
}

/** The region that a key leads to from the one at a place, or the same. */
export function next(count: number, at: number, key: string): number | undefined {
  switch (key) {
    case "ArrowRight":
    case "ArrowDown":
      return Math.min(at + 1, count - 1);
    case "ArrowLeft":
    case "ArrowUp":
      return Math.max(at - 1, 0);
    case "Home":
      return 0;
    case "End":
      return count - 1;
    default:
      return undefined;
  }
}
