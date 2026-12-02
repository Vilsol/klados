// Keys for the list's row elements. A row keeps its element while it stays
// rendered, wherever it moves (anchored scrolling under churn, a deferred
// sort), so its hover and selection styles do not jump to another element;
// a row that scrolls in takes over the element of one that scrolled out
// instead of building a new one.

export interface PlacedRow {
  readonly index: number;
  readonly slot: number;
}

export class RowSlots {
  #slots = new Map<string, number>();
  #placed = new Map<number, PlacedRow>();

  /** A slot per key, unique within the call. keys are row uids, or anything stable for a skeleton. */
  assign(keys: readonly string[]): number[] {
    const next = new Map<string, number>();
    const taken = new Set<number>();
    const out = keys.map((key) => {
      const slot = this.#slots.get(key);
      if (slot === undefined || next.has(key)) {
        return -1;
      }
      next.set(key, slot);
      taken.add(slot);
      return slot;
    });
    let free = 0;
    for (let i = 0; i < out.length; i++) {
      if (out[i] !== -1) {
        continue;
      }
      while (taken.has(free)) {
        free++;
      }
      taken.add(free);
      out[i] = free;
      if (!next.has(keys[i] ?? "")) {
        next.set(keys[i] ?? "", free);
      }
    }
    this.#slots = next;
    return out;
  }

  /**
   * The rows at indices with their slots. An unchanged row is the same object
   * as last time, so a keyed each block does not touch its element.
   */
  place(indices: readonly number[], keyOf: (index: number) => string): PlacedRow[] {
    const slots = this.assign(indices.map(keyOf));
    const placed = new Map<number, PlacedRow>();
    const out = indices.map((index, i) => {
      const slot = slots[i] ?? -1;
      const old = this.#placed.get(slot);
      const row = old?.index === index ? old : {index, slot};
      placed.set(slot, row);
      return row;
    });
    this.#placed = placed;
    return out;
  }
}
