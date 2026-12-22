// The plugin UI renderer is a chunk of its own, loaded when the first template
// is about to be shown: a page without one costs nothing.

type Renderer = typeof import("./index");

class LazyRenderer {
  #module = $state.raw<Renderer | undefined>(undefined);
  /** The chunk did not load, as when the server was updated under the window. */
  failed = $state(false);
  #loading = false;

  /** The renderer, or undefined until it is there; asking loads it. */
  use(): Renderer | undefined {
    if (!this.#module && !this.#loading) {
      this.#loading = true;
      import("./index").then(
        (m) => {
          this.#module = m;
          this.failed = false;
        },
        () => {
          this.failed = true;
        },
      );
    }
    return this.#module;
  }

  retry(): void {
    this.#loading = false;
    this.failed = false;
    this.use();
  }
}

export const renderer = new LazyRenderer();
