import {expect, it, vi} from "vitest";

const subscribe = vi.hoisted(() => vi.fn());
vi.mock("../clients", () => ({
  events: {subscribe, publish: vi.fn()},
  app: {},
  fromJsonBytes: (b: Uint8Array) => (b.length > 0 ? JSON.parse(new TextDecoder().decode(b)) : undefined),
  toJsonBytes: vi.fn(),
}));

it("one event that cannot be read, or that a listener fails at, ends neither the stream nor the others", async () => {
  const {Events} = await vi.importActual<typeof import("../wails-runtime")>("../wails-runtime");
  const failed = vi.fn((e: ErrorEvent) => e.preventDefault());
  window.addEventListener("error", failed);
  const bytes = (s: string) => new TextEncoder().encode(s);
  subscribe.mockImplementation(async function* () {
    yield {events: []};
    yield {events: [{name: "a", payloadJson: bytes("{")}, {name: "a", payloadJson: bytes("1")}]};
    yield {events: [{name: "a", payloadJson: bytes("2")}]};
    await new Promise(() => undefined);
  });
  const got: unknown[] = [];
  Events.On("a", () => {
    throw new TypeError("on purpose");
  });
  Events.On("a", (e: {data: unknown}) => got.push(e.data));
  await vi.waitFor(() => expect(got).toEqual([1, 2]));
  expect(subscribe).toHaveBeenCalledOnce();
  expect(failed).toHaveBeenCalledTimes(3);
  window.removeEventListener("error", failed);
});
