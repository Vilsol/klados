import {describe, it, expect, vi, beforeEach} from "vitest";
import {render, screen, waitFor} from "@testing-library/svelte";
import {tick} from "svelte";
import {Code, ConnectError} from "@connectrpc/connect";
import {Events} from "@wailsio/runtime";

const {GetReport, CancelDrain, warn} = vi.hoisted(() => ({
  GetReport: vi.fn(),
  CancelDrain: vi.fn(),
  warn: vi.fn(),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/drainservice.js", () => ({GetReport, CancelDrain}));
vi.mock("$lib/logger", () => ({
  getLogger: () => ({debug: vi.fn(), info: vi.fn(), warn, error: vi.fn()}),
}));

import NodeDrainTab from "$lib/components/panels/NodeDrainTab.svelte";

const running = {active: true, log: ["evicting pod default/a"], droppedLines: 0, outcome: null, message: "", podsLeft: []};
const failed = {
  ...running,
  active: false,
  log: ["evicting pod default/a", "ERROR: no"],
  outcome: "failed",
  message: "1 of 2 pods are still on the node.",
  podsLeft: [{namespace: "default", name: "a", reason: "Not evicted: no"}],
};

function changed() {
  const call = vi.mocked(Events.On).mock.calls.findLast((c) => c[0] === "drain:k1:node-a");
  call?.[1]({name: "drain:k1:node-a", data: null});
}

const open = () => render(NodeDrainTab, {props: {ctxName: "k1", name: "node-a", namespace: "", obj: {}}});

describe("NodeDrainTab", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("logs and hides the cancel button when the context is no longer loaded", async () => {
    GetReport.mockRejectedValue(new ConnectError('context "k1" is not loaded', Code.NotFound));
    open();
    await waitFor(() => expect(warn).toHaveBeenCalledWith("GetReport failed", expect.objectContaining({ctxName: "k1", name: "node-a"})));
    expect(screen.queryByText("Cancel Drain")).toBeNull();
    expect(screen.getByText(/No drain activity/)).toBeTruthy();
  });

  it("keeps the last report and the cancel button when a read fails", async () => {
    GetReport.mockResolvedValue(running);
    open();
    expect(await screen.findByText("Cancel Drain")).toBeTruthy();

    GetReport.mockRejectedValue(new ConnectError("unavailable", Code.Unavailable));
    changed();
    await waitFor(() => expect(warn).toHaveBeenCalled());
    await tick();
    expect(screen.getByText("Cancel Drain")).toBeTruthy();
    expect(screen.queryByText(/No drain activity/)).toBeNull();
  });

  it("shows a failed drain as failed, with the pods left and why", async () => {
    GetReport.mockResolvedValue(running);
    open();
    expect(await screen.findByText("Cancel Drain")).toBeTruthy();

    GetReport.mockResolvedValue(failed);
    changed();
    const badge = await screen.findByText("Failed");
    expect(badge.className).toContain("text-red-400");
    expect(screen.queryByText("Completed")).toBeNull();
    expect(screen.queryByText("Cancel Drain")).toBeNull();
    expect(screen.getByText("1 of 2 pods are still on the node.")).toBeTruthy();
    expect(screen.getByRole("list", {name: "Pods left"}).textContent).toContain("default/a Not evicted: no");
  });

  it("shows the log and the result of a drain that ended before it opened", async () => {
    GetReport.mockResolvedValue({...failed, droppedLines: 7});
    const first = open();
    await screen.findByText("Failed");
    first.unmount();
    open();
    await screen.findByText("Failed");
    expect(screen.getByText(/7 older lines are not kept/).textContent).toContain("ERROR: no");
  });

  it.each([
    ["succeeded", "Completed"],
    ["cancelled", "Cancelled"],
    ["read-only", "Stopped: read-only"],
    ["disconnected", "Stopped: disconnected"],
  ])("names the result %s", async (outcome, label) => {
    GetReport.mockResolvedValue({...failed, outcome});
    open();
    expect((await screen.findByText(label)).className).not.toContain("red");
  });

  it("reads the report again when it changed during a read", async () => {
    let answer: (r: unknown) => void = () => undefined;
    GetReport.mockReturnValueOnce(new Promise((r) => (answer = r)));
    GetReport.mockResolvedValue(failed);
    open();
    await waitFor(() => expect(GetReport).toHaveBeenCalledTimes(1));
    changed();
    changed();
    answer(running);
    await screen.findByText("Failed");
    expect(GetReport).toHaveBeenCalledTimes(2);
  });
});
