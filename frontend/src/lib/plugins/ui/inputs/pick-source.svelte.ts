import type {PickItem, PickSource} from "./host";

/**
 * A list that is here as a whole. items is read reactively: options that
 * change while the menu is open change under the user's search. first is put on
 * top while nothing is searched, as it was when the menu opened, so that
 * ticking an item does not move it.
 */
export class StaticSource implements PickSource {
  #query = $state("");
  readonly #items: () => PickItem[];
  readonly #first: ReadonlySet<string>;
  readonly #status: () => string | undefined;
  readonly #rows = $derived.by(() => {
    const q = this.#query.trim().toLowerCase();
    const items = this.#items();
    if (q !== "") {
      return items.filter((i) => `${i.label}\n${i.key}\n${i.description ?? ""}`.toLowerCase().includes(q));
    }
    return this.#first.size === 0
      ? items
      : [...items.filter((i) => this.#first.has(i.key)), ...items.filter((i) => !this.#first.has(i.key))];
  });

  constructor(items: () => PickItem[], first: Iterable<string> = [], status: () => string | undefined = () => undefined) {
    this.#items = items;
    this.#first = new Set(first);
    this.#status = status;
  }

  get total(): number {
    return this.#rows.length;
  }
  get status(): string | undefined {
    return this.#status() ?? (this.total > 0 ? undefined : this.#query.trim() === "" ? "Nothing to choose from." : "No match.");
  }
  at(index: number): PickItem | undefined {
    return this.#rows[index];
  }
  search(text: string): void {
    this.#query = text;
  }
}
