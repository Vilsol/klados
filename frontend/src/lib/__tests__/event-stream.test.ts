import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";

/** The hub of the server (internal/server/hub.go), whose answers to a new stream the test holds back. */
const hub = vi.hoisted(() => {
  class Sub {
    batches: {events: {name: string; payloadJson: Uint8Array}[]}[] = [];
    pending: {name: string; payloadJson: Uint8Array}[] = [];
    wake = () => {};
    ended = false;
    constructor(readonly topics: string[]) {}
    send(events: {name: string; payloadJson: Uint8Array}[] = []) {
      this.batches.push({events});
      this.wake();
    }
    flush() {
      this.send(this.pending.splice(0));
    }
    end() {
      this.ended = true;
      this.wake();
    }
  }
  return {
    subs: [] as Sub[],
    open: () => hub.subs.filter((s) => !s.ended),
    /** Each stream sends it when it flushes, a while later. */
    emit(name: string, data: unknown) {
      for (const s of hub.open()) {
        if (s.topics.includes(name) || s.topics.includes("*")) {
          s.pending.push({name, payloadJson: new TextEncoder().encode(JSON.stringify(data))});
        }
      }
    },
    async *subscribe({topics}: {topics: string[]}, opts?: {signal?: AbortSignal}) {
      const s = new Sub(topics);
      hub.subs.push(s);
      opts?.signal?.addEventListener("abort", () => s.end());
      while (!s.ended) {
        const next = s.batches.shift();
        if (next) {
          yield next;
        } else {
          await new Promise<void>((r) => (s.wake = r));
        }
      }
    },
  };
});
vi.mock("$lib/transport/clients", () => ({
  events: {subscribe: hub.subscribe},
  app: {},
  fromJsonBytes: (b: Uint8Array) => JSON.parse(new TextDecoder().decode(b)),
  toJsonBytes: () => new Uint8Array(),
}));

describe("Events", () => {
  let Events: typeof import("$lib/transport/wails-runtime").Events;
  const settle = () => vi.advanceTimersByTimeAsync(0);

  beforeEach(async () => {
    vi.useFakeTimers();
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue({}));
    vi.resetModules();
    hub.subs = [];
    ({Events} = await vi.importActual<typeof import("$lib/transport/wails-runtime")>("$lib/transport/wails-runtime"));
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it("opens another stream when one has gone quiet", async () => {
    Events.On("a", () => {});
    await settle();
    for (let i = 0; i < 4; i++) {
      hub.subs[0].send();
      await vi.advanceTimersByTimeAsync(15_000);
    }
    expect(hub.subs).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(31_000);
    expect(hub.subs).toHaveLength(2);
    expect(hub.open()).toEqual([hub.subs[1]]);
  });

  it("loses nothing that is said while a page starts to listen to more", async () => {
    const status = vi.fn();
    Events.On("status", status);
    await settle();
    hub.subs[0].send();
    await settle();
    hub.emit("status", "connected");
    const discovery = vi.fn();
    Events.On("discovery", discovery);
    hub.emit("discovery", ["pods"]);
    await settle();
    for (const s of hub.subs.slice(1)) {
      s.send();
    }
    await settle();
    for (const s of hub.open()) {
      s.flush();
    }
    await settle();
    expect(status).toHaveBeenCalledExactlyOnceWith({name: "status", data: "connected"});
    expect(discovery).toHaveBeenCalledExactlyOnceWith({name: "discovery", data: ["pods"]});
  });

  // The browser has six connections to the app, and each stream keeps one.
  it("keeps one stream, in whichever order the server answers", async () => {
    for (const topic of ["a", "b", "c"]) {
      Events.On(topic, () => {});
      await settle();
    }
    for (const s of hub.subs.toReversed()) {
      s.send();
      await settle();
    }
    expect(hub.open()).toHaveLength(1);
  });

  it("goes on when a listener fails", async () => {
    const failing = vi.spyOn(console, "error").mockImplementation(() => {});
    const second = vi.fn();
    Events.On("a", () => {
      throw new Error("bad");
    });
    Events.On("a", second);
    await settle();
    hub.emit("a", 1);
    hub.subs[0].flush();
    await settle();
    expect(second).toHaveBeenCalledOnce();
    expect(failing).toHaveBeenCalledOnce();
    expect(hub.open()).toHaveLength(1);
    failing.mockRestore();
  });

  it("says when it listens, and again after a stream that ended", async () => {
    const open = vi.fn();
    const missed = vi.fn();
    Events.On("events:open", open);
    Events.On("events:missed", missed);
    await settle();
    expect(open).not.toHaveBeenCalled();
    hub.subs[0].send();
    await settle();
    expect(open).toHaveBeenCalledTimes(1);
    expect(missed).not.toHaveBeenCalled();
    hub.subs[0].end();
    await vi.advanceTimersByTimeAsync(500);
    expect(hub.open()).toHaveLength(1);
    expect(open).toHaveBeenCalledTimes(1);
    // One that takes the connection, and answers nothing, as a stuck proxy does.
    vi.mocked(fetch).mockRejectedValueOnce(new Error("timeout"));
    hub.open()[0].send();
    await settle();
    expect(hub.open()).toHaveLength(0);
    await vi.advanceTimersByTimeAsync(500);
    expect(open).toHaveBeenCalledTimes(1);
    hub.open()[0].send();
    await settle();
    expect(open).toHaveBeenCalledTimes(2);
    expect(missed).toHaveBeenCalledTimes(1);
  });
});
