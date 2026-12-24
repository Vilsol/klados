import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";
import {cleanup, render} from "@testing-library/svelte";
import {tick} from "svelte";

const webgl = vi.hoisted(() => ({
  supported: true,
  loaded: [] as {opened: boolean; disposed: number; lost: () => void}[],
}));

vi.unmock("@xterm/xterm");
vi.unmock("@xterm/addon-clipboard");
vi.mock("@xterm/addon-fit", () => ({
  FitAddon: class {
    activate() {}
    dispose() {}
    fit() {}
  },
}));
vi.mock("@xterm/addon-webgl", () => ({
  WebglAddon: class {
    disposed = 0;
    opened = false;
    lost = () => {};
    onContextLoss(f: () => void) {
      this.lost = f;
    }
    activate(term: {element?: HTMLElement}) {
      if (!webgl.supported) {
        throw new Error("WebGL2 not supported");
      }
      this.opened = Boolean(term.element);
      webgl.loaded.push(this);
    }
    dispose() {
      this.disposed++;
    }
  },
}));

import {Terminal} from "@klados/ui";

class SizedResizeObserver {
  constructor(private cb: ResizeObserverCallback) {}
  observe() {
    this.cb([{contentRect: {width: 800, height: 400}} as ResizeObserverEntry], this as unknown as ResizeObserver);
  }
  disconnect() {}
  unobserve() {}
}

const props = {sessionID: "s1", streamingConfig: {port: 1, token: "", origin: "http://klados.test"}};

describe("Terminal on WebGL", () => {
  beforeEach(() => {
    webgl.supported = true;
    webgl.loaded.length = 0;
    vi.stubGlobal("ResizeObserver", SizedResizeObserver);
    vi.stubGlobal(
      "WebSocket",
      class {
        close() {}
        send() {}
      },
    );
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it("draws with it while the setting is on, in a terminal that is open too", async () => {
    const {rerender} = render(Terminal, {props});
    await tick();
    expect(webgl.loaded).toHaveLength(0);
    await rerender({useWebGL: true});
    expect(webgl.loaded).toHaveLength(1);
    expect(webgl.loaded[0].opened).toBe(true);
    await rerender({useWebGL: false});
    expect(webgl.loaded[0].disposed).toBe(1);
  });

  it("goes on without it when the context is lost", async () => {
    render(Terminal, {props: {...props, useWebGL: true}});
    await tick();
    webgl.loaded[0].lost();
    expect(webgl.loaded[0].disposed).toBe(1);
  });

  it("opens where there is none", async () => {
    webgl.supported = false;
    const {container} = render(Terminal, {props: {...props, useWebGL: true}});
    await tick();
    expect(container.querySelector(".xterm")).not.toBeNull();
    expect(webgl.loaded).toHaveLength(0);
  });
});
