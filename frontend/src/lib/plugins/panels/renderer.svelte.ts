// The plugin UI renderer is a chunk of its own, loaded when the first template
// is about to be shown: a page without one costs nothing.

import {log} from "$lib/caught";

type Renderer = typeof import("./index");

class LazyRenderer {
  #module = $state.raw<Renderer | undefined>(undefined);
  /** Why the chunk did not load, as when the server was updated under the window. */
  failed = $state.raw<unknown>();
  #loading = false;

  /** The renderer, or undefined until it is there; asking loads it. */
  use(): Renderer | undefined {
    if (!this.#module && !this.#loading) {
      this.#loading = true;
      import("./index").then(
        (m) => {
          this.#module = m;
          this.failed = undefined;
        },
        (e: unknown) => {
          this.failed = e;
          void log("loading what draws templates", e);
        },
      );
    }
    return this.#module;
  }

  retry(): void {
    this.#loading = false;
    this.failed = undefined;
    this.use();
  }
}

export const renderer = new LazyRenderer();
