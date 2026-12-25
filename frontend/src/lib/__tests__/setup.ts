import {configure} from "@testing-library/svelte";
import {afterAll, vi} from "vitest";

// Of a wait that something hangs in; the default, a second, is over at once on
// a busy machine.
const patience = 20_000;
configure({asyncUtilTimeout: patience});
const {waitFor} = vi;
vi.waitFor = (callback, options) => waitFor(callback, typeof options === "number" ? options : {timeout: patience, ...options});

// bits-ui resets body styles on a 24ms timer after the last dialog unmounts;
// let it fire before jsdom is torn down, or it throws "document is not defined". What a
// test began to import and did not wait for ends before that, too, or fails the run.
afterAll(async () => {
  await vi.dynamicImportSettled();
  await new Promise((resolve) => setTimeout(resolve, 50));
});

// xterm uses HTMLCanvasElement which jsdom doesn't support
vi.mock("@xterm/xterm", () => ({
  Terminal: vi.fn().mockImplementation(() => ({
    open: vi.fn(),
    write: vi.fn(),
    clear: vi.fn(),
    dispose: vi.fn(),
    loadAddon: vi.fn(),
    onData: vi.fn(),
    onResize: vi.fn(),
    onTitleChange: vi.fn(),
    attachCustomKeyEventHandler: vi.fn(),
    textarea: null,
    cols: 80,
    rows: 24,
  })),
}));
vi.mock("@xterm/addon-webgl", () => ({WebglAddon: vi.fn()}));
vi.mock("@xterm/addon-fit", () => ({FitAddon: vi.fn().mockImplementation(() => ({fit: vi.fn(), activate: vi.fn()}))}));
vi.mock("@xterm/addon-clipboard", () => ({ClipboardAddon: vi.fn()}));
vi.mock("@xterm/addon-search", () => ({SearchAddon: vi.fn()}));
vi.mock("@xterm/addon-web-links", () => ({WebLinksAddon: vi.fn()}));

// What svelte says when a $derived has no component any more, and from then on an old value (utils/apart.svelte.ts).
const {warn} = console;
console.warn = (...args) => {
  if (String(args[0]).includes("derived_inert")) {
    reportError(new Error("a $derived was read after the end of what it was made in"));
  }
  warn(...args);
};

// jsdom doesn't provide matchMedia
Object.defineProperty(window, "matchMedia", {
  writable: true,
  value: vi.fn().mockImplementation((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addListener: vi.fn(),
    removeListener: vi.fn(),
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    dispatchEvent: vi.fn(),
  })),
});

// jsdom doesn't provide reportError. Here it fails the test, as vitest listens for those.
globalThis.reportError ??= (error) => {
  window.dispatchEvent(new ErrorEvent("error", {error, message: String(error), cancelable: true}));
};

// jsdom doesn't provide ResizeObserver
if (!globalThis.ResizeObserver) {
  globalThis.ResizeObserver = class ResizeObserver {
    observe() {
      /* empty */
    }
    unobserve() {
      /* empty */
    }
    disconnect() {
      /* empty */
    }
  } as unknown as typeof ResizeObserver;
}

vi.mock("@wailsio/runtime", () => ({
  Events: {
    On: vi.fn().mockReturnValue(vi.fn()),
    Off: vi.fn(),
    Emit: vi.fn(),
  },
  Call: {
    ByID: vi.fn().mockResolvedValue(undefined),
  },
  System: {
    IsMac: vi.fn().mockReturnValue(false),
    IsLinux: vi.fn().mockReturnValue(false),
    IsWindows: vi.fn().mockReturnValue(false),
  },
  CancellablePromise: Promise,
}));

// A test asks no server: jsdom's page is at localhost:3000, where one may listen.
globalThis.fetch = (input) => Promise.reject(new TypeError(`a test asked for ${input instanceof Request ? input.url : input}`));

// jsdom lays out no text, which CodeMirror measures once it has the keyboard.
Range.prototype.getClientRects ??= () => [] as unknown as DOMRectList;
Range.prototype.getBoundingClientRect ??= () => new DOMRect();
