/** The least time that can be zoomed to, in seconds. */
export const SHORTEST = 60;

export interface Range {
  from: number;
  to: number;
}

/** The time that some charts show, all the same, and where their cursor is. */
export class Span {
  #extents = $state.raw(new Map<string, Range>());
  #zoom = $state.raw<Range | undefined>();
  cursor = $state<number | undefined>();
  /** The charts of the span as they stand on the page: the first one has the choice of the range. */
  first = $derived([...this.#extents.keys()][0]);

  readonly all: Range = $derived.by(() => {
    const extents = [...this.#extents.values()].filter((r) => r.to >= r.from);
    const to = Math.max(...extents.map((r) => r.to));
    const from = Math.min(...extents.map((r) => r.from), to - SHORTEST);
    return extents.length > 0 ? {from, to} : {from: 0, to: 0};
  });
  readonly zoomed = $derived(this.#zoom !== undefined);
  readonly shown: Range = $derived(this.#zoom ?? this.all);

  /** What chart k has to show. */
  set(k: string, extent: Range): void {
    const was = this.#extents.get(k);
    if (was?.from !== extent.from || was.to !== extent.to) {
      this.#extents = new Map(this.#extents).set(k, extent);
    }
  }
  leave(k: string): void {
    const rest = new Map(this.#extents);
    rest.delete(k);
    this.#extents = rest;
  }

  reset(): void {
    this.#zoom = undefined;
  }

  /** Shows from one time to another, in any order, as far as there is any. */
  zoom(a: number, b: number): void {
    const {all} = this;
    let [from, to] = a < b ? [a, b] : [b, a];
    const short = SHORTEST - (to - from);
    if (short > 0) {
      [from, to] = [from - short / 2, to + short / 2];
    }
    if (to - from >= (all.to - all.from) * (1 - 1e-9)) {
      this.reset();
      return;
    }
    if (from < all.from) {
      [from, to] = [all.from, to + all.from - from];
    }
    if (to > all.to) {
      [from, to] = [from - (to - all.to), all.to];
    }
    this.#zoom = {from, to};
  }

  /** Shows so many times of what is shown, with around where it was. */
  zoomBy(factor: number, around: number): void {
    const {from, to} = this.shown;
    const at = Math.min(Math.max(around, from), to);
    this.zoom(at - (at - from) * factor, at + (to - at) * factor);
  }

  /** Goes on by a part of what is shown, back if by is less than 0. */
  pan(by: number): void {
    if (this.#zoom) {
      const {from, to} = this.#zoom;
      this.zoom(from + by * (to - from), to + by * (to - from));
    }
  }

  /** Keeps the cursor in sight. */
  follow(): void {
    const {from, to} = this.shown;
    if (this.#zoom && this.cursor !== undefined && (this.cursor < from || this.cursor > to)) {
      this.zoom(this.cursor - (to - from) / 2, this.cursor + (to - from) / 2);
    }
  }
}
