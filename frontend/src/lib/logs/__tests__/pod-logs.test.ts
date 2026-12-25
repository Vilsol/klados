import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";
import {PodLogs} from "../pod-logs.svelte";
import {LogsSocket, written} from "./socket";

const request = {context: "k1", gvr: "core.v1.pods", namespace: "shop", name: "web-1", container: "app"};
const texts = (logs: PodLogs) => logs.lines.map((l) => l.text);

describe("PodLogs", () => {
  let logs: PodLogs;
  beforeEach(async () => {
    vi.useFakeTimers();
    vi.stubGlobal("WebSocket", LogsSocket);
    LogsSocket.all = [];
    logs = new PodLogs(request);
    await vi.advanceTimersByTimeAsync(0);
  });
  afterEach(() => {
    logs.close();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it("asks once, shows what comes and takes a message at a time", async () => {
    const socket = LogsSocket.last;
    expect(socket.url).toMatch(/^ws:.*\/ws\/podlogs$/);
    expect(socket.sent).toEqual([{...request, keep: 50_000, count: 0, dropped: false, held: []}]);
    socket.say(written("app", "one", "two"));
    expect(texts(logs)).toEqual(["one", "two"]);
    expect(logs.lines[0].source).toEqual({pod: "web-1", container: "app", index: 0});
    expect(socket.sent).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(100);
    expect(socket.sent.slice(1)).toEqual([{type: "taken"}]);
  });

  it("goes on over a new connection, with what the server said of what is here", async () => {
    LogsSocket.last.say(written("app", "one"));
    LogsSocket.last.drop();
    expect(logs.lost).toBe(true);
    await vi.advanceTimersByTimeAsync(1000);
    expect(LogsSocket.all).toHaveLength(2);
    LogsSocket.last.drop();
    await vi.advanceTimersByTimeAsync(1900);
    expect(LogsSocket.all).toHaveLength(2);
    await vi.advanceTimersByTimeAsync(100);
    expect(LogsSocket.last.sent).toEqual([
      {...request, keep: 50_000, count: 1, first: "2026-01-01T00:00:00.000000000Z", dropped: false, held: [{pod: "web-1", container: "app", lines: 1}]},
    ]);
    // Its sources have numbers of their own.
    LogsSocket.last.say({sources: [{from: 7, held: {pod: "web-1", container: "app", lines: 2}}], puts: [{at: "end", lines: [{f: 7, x: "two"}]}], state: {}});
    expect(logs.lost).toBe(false);
    expect(texts(logs)).toEqual(["one", "two"]);
    expect(logs.lines[1].source).toBe(logs.lines[0].source);
  });

  it("asks for older lines once, until they have come", async () => {
    const socket = LogsSocket.last;
    socket.say({...written("app", "two"), state: {older: true}});
    logs.older();
    logs.older();
    expect(logs.loading).toBe(true);
    expect(socket.sent.filter((m) => m.type === "older")).toEqual([{type: "older", all: false}]);
    socket.say({puts: [{at: "start", lines: [{f: 1, x: "one"}]}], state: {loads: 1}});
    expect(logs.loading).toBe(false);
    expect(texts(logs)).toEqual(["one", "two"]);
    logs.older();
    expect(logs.loading).toBe(false);
  });

  it("does nothing any more once it is closed", async () => {
    const socket = LogsSocket.last;
    logs.close();
    expect(socket.readyState).toBe(3);
    socket.say(written("app", "late"));
    socket.drop();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(LogsSocket.all).toHaveLength(1);
    expect(logs.lines).toEqual([]);
  });

  it("goes on after a message that it cannot read", async () => {
    vi.stubGlobal("failsOnPurpose", true);
    const socket = LogsSocket.last;
    socket.say(written("app", "one"));
    socket.onmessage?.({data: "{"});
    socket.say({puts: [{at: "end", lines: null}]});
    socket.say(written("app", "two"));
    expect(texts(logs)).toEqual(["one", "two"]);
    await vi.advanceTimersByTimeAsync(100);
    expect(socket.sent.filter((m) => m.type === "taken")).toHaveLength(4);
  });
});
