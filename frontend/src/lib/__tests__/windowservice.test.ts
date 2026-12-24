import {afterEach, beforeEach, expect, it, vi} from "vitest";
import {Code, ConnectError} from "@connectrpc/connect";

vi.mock("$lib/transport/clients", () => ({
  window: {
    openPanelWindow: () => Promise.reject(new ConnectError("no windows here", Code.Unimplemented)),
    closePanelWindow: () => Promise.reject(new ConnectError("no windows here", Code.Unimplemented)),
  },
}));

import {Events} from "@wailsio/runtime";
import {ClosePanelWindow, OpenPanelWindow} from "$api/github.com/Vilsol/klados/internal/services/windowservice.js";

beforeEach(() => {
  vi.useFakeTimers();
  vi.mocked(Events.Emit).mockClear();
});
afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const popup = () => ({closed: false, document: {title: ""}, close: vi.fn()});

it("says that a browser's pop-out was closed, once", async () => {
  const win = popup();
  vi.spyOn(globalThis, "open").mockReturnValue(win as unknown as Window);
  await OpenPanelWindow("p1", "Logs");
  vi.advanceTimersByTime(3000);
  expect(Events.Emit).not.toHaveBeenCalled();
  win.closed = true;
  vi.advanceTimersByTime(5000);
  expect(vi.mocked(Events.Emit).mock.calls).toEqual([["panel:closed", "p1"]]);
});

it("says nothing of a window that it closed itself", async () => {
  const win = popup();
  vi.spyOn(globalThis, "open").mockReturnValue(win as unknown as Window);
  await OpenPanelWindow("p2", "Logs");
  await ClosePanelWindow("p2");
  win.closed = true;
  vi.advanceTimersByTime(5000);
  expect(Events.Emit).not.toHaveBeenCalled();
});

it("fails when the browser blocks the window", async () => {
  vi.spyOn(globalThis, "open").mockReturnValue(null);
  await expect(OpenPanelWindow("p3", "Logs")).rejects.toThrow(/blocked/);
});
