// The header's namespace list as a view on core.v1.namespaces (section 9):
// a deleted namespace leaves the list because the view says so, not because
// a DELETED event happened to arrive. A window holds at most the Session's
// window limit; above that the names come from ResolveKeys, re-read whenever
// the view sends a window.

import type {RealtimeClient} from "./client";
import {ViewObjects} from "./view-objects.svelte";

export class LiveNamespaces {
  readonly context: string;
  readonly #view: ViewObjects;
  readonly #onNames: (names: string[]) => void;
  #resolving = false;
  #again = false;
  #closed = false;

  constructor(client: RealtimeClient, context: string, onNames: (names: string[]) => void) {
    this.context = context;
    this.#onNames = onNames;
    this.#view = new ViewObjects({client, objects: false, onWindow: () => this.#update()});
    this.#view.open({context, gvr: "core.v1.namespaces", namespaces: []});
  }

  get view(): ViewObjects {
    return this.#view;
  }

  close(): void {
    this.#closed = true;
    this.#view.close();
  }

  #update(): void {
    const rows = this.#view.rows;
    if (rows.length >= this.#view.total) {
      this.#onNames(rows.map((r) => r.name).sort());
      return;
    }
    void this.#resolve();
  }

  async #resolve(): Promise<void> {
    if (this.#resolving) {
      this.#again = true;
      return;
    }
    this.#resolving = true;
    try {
      do {
        this.#again = false;
        try {
          // biome-ignore lint/performance/noAwaitInLoops: one resolve in flight; a window that arrives meanwhile asks for one more
          const keys = await this.#view.resolveKeys();
          if (!this.#closed) {
            this.#onNames(keys.map((k) => k.name).sort());
          }
        } catch {
          // a newer window retries
        }
      } while (this.#again && !this.#closed);
    } finally {
      this.#resolving = false;
    }
  }
}
