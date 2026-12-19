import {describe, it, expect, vi, beforeEach} from "vitest";
import {render, screen, waitFor} from "@testing-library/svelte";
import {Code, ConnectError} from "@connectrpc/connect";

const {IsActive, CancelDrain, warn} = vi.hoisted(() => ({
  IsActive: vi.fn(),
  CancelDrain: vi.fn(),
  warn: vi.fn(),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/drainservice.js", () => ({IsActive, CancelDrain}));
vi.mock("$lib/logger", () => ({
  getLogger: () => ({debug: vi.fn(), info: vi.fn(), warn, error: vi.fn()}),
}));

import NodeDrainTab from "$lib/components/panels/NodeDrainTab.svelte";

describe("NodeDrainTab", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("logs and hides the cancel button when the context is no longer loaded", async () => {
    IsActive.mockRejectedValue(new ConnectError('context "kgone" is not loaded', Code.NotFound));

    render(NodeDrainTab, {props: {ctxName: "kgone", name: "node-a", namespace: "", obj: {}}});

    await waitFor(() => expect(warn).toHaveBeenCalledWith("IsActive failed", expect.objectContaining({ctxName: "kgone", name: "node-a"})));
    expect(IsActive).toHaveBeenCalledWith("kgone", "node-a");
    expect(screen.queryByText("Cancel Drain")).toBeNull();
  });
});
