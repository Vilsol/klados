import {SvelteSet} from "svelte/reactivity";

/** What the user chose in a chart, and which look each series has, whoever else comes and goes. */
export class ChartState {
  readonly hidden = new SvelteSet<string>();
  table = $state(false);
  #slots = new Map<string, number>();

  readonly hides = (series: string): boolean => this.hidden.has(series);

  toggle(series: string): void {
    if (!this.hidden.delete(series)) {
      this.hidden.add(series);
    }
  }

  /** The looks of these series, by their order. */
  looks(series: string[]): number[] {
    const old = this.#slots;
    this.#slots = new Map(series.flatMap((s) => (old.has(s) ? [[s, old.get(s) as number]] : [])));
    const used = new Set(this.#slots.values());
    let next = 0;
    for (const s of series) {
      if (!this.#slots.has(s)) {
        while (used.has(next)) {
          next++;
        }
        used.add(next);
        this.#slots.set(s, next);
      }
    }
    return series.map((s) => this.#slots.get(s) as number);
  }
}

const COLORS = 8;
/** Told apart by dashes too: what has no colour of its own, or is seen without. */
const DASHES = ["", "9 4", "2 3", "18 5"];

export const color = (slot: number): string => `var(--color-series-${(slot % COLORS) + 1})`;
export const dash = (slot: number): string => DASHES[(slot + Math.floor(slot / COLORS)) % DASHES.length] as string;
