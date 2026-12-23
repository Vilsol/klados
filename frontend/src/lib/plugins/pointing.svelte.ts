/** How long a pointer that rests may still be about to click. */
const AIM_MS = 3000;

/**
 * Whether the pointer is on the rows of a list and moved a moment ago: what moves the rows now has a click
 * meet another one.
 */
export class Pointing {
  aimed = $state(false);
  #rest: ReturnType<typeof setTimeout> | undefined;

  /** Attach it to what has the rows. */
  readonly over = (rows: HTMLElement): (() => void) => {
    const moved = () => this.moved();
    const left = () => this.left();
    rows.addEventListener("pointermove", moved);
    rows.addEventListener("pointerleave", left);
    return () => {
      rows.removeEventListener("pointermove", moved);
      rows.removeEventListener("pointerleave", left);
      this.left();
    };
  };

  moved(): void {
    this.aimed = true;
    clearTimeout(this.#rest);
    this.#rest = setTimeout(() => this.left(), AIM_MS);
  }

  left(): void {
    clearTimeout(this.#rest);
    this.aimed = false;
  }
}
