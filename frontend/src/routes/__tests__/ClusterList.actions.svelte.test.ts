import {describe, it, expect, vi} from "vitest";
import {render, screen} from "@testing-library/svelte";

vi.mock("svelte-spa-router", () => ({push: vi.fn(), default: vi.fn()}));

vi.mock("$lib/stores/cluster.svelte", () => ({
  clusterStore: {
    contexts: [
      {id: "kconnected", name: "connected-cluster", displayName: "connected-cluster", cluster: "a", user: "admin", namespace: "default"},
      {id: "kidle", name: "idle-cluster", displayName: "idle-cluster", cluster: "b", user: "admin", namespace: "default"},
    ],
    connectionStatus: {kconnected: "connected"},
    connectionProblem: {},
    kubeconfigIssues: {errors: []},
    loadContexts: vi.fn(),
    connect: vi.fn(),
    disconnect: vi.fn(),
  },
}));

vi.mock("$lib/components/KubeconfigImportDialog.svelte", () => ({default: vi.fn()}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
  GetColumnPrefs: vi.fn().mockResolvedValue(null),
  SetColumnPrefs: vi.fn().mockResolvedValue(undefined),
  DeleteColumnPrefs: vi.fn().mockResolvedValue(undefined),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/config/models.js", () => ({
  GVRColumnPrefs: class {},
  ColumnSettings: class {},
  SortPrefs: class {},
}));

// jsdom has no layout, so render every row the virtualizer is asked for.
vi.mock("@tanstack/svelte-virtual", () => ({
  createVirtualizer: () => {
    let count = 0;
    let emit: ((v: unknown) => void) | null = null;
    const value = () => ({
      getTotalSize: () => count * 36,
      getVirtualItems: () => Array.from({length: count}, (_, i) => ({index: i, start: i * 36, size: 36})),
      setOptions: (opts: {count?: number}) => {
        if (opts.count !== undefined && opts.count !== count) {
          count = opts.count;
          emit?.(value());
        }
      },
    });
    return {
      subscribe: (fn: (v: unknown) => void) => {
        emit = fn;
        fn(value());
        return () => {
          emit = null;
        };
      },
    };
  },
}));

import ClusterList from "../ClusterList.svelte";
import {push} from "svelte-spa-router";
import {clusterStore} from "$lib/stores/cluster.svelte";
import {fireEvent} from "@testing-library/svelte";

function gridTemplate(el: HTMLElement): string {
  return el.getAttribute("style")?.match(/grid-template-columns:\s*([^;]+)/)?.[1].trim() ?? "";
}

describe("ClusterList actions column", () => {
  it("fits both buttons of a connected cluster", async () => {
    render(ClusterList);

    const cell = (await screen.findByLabelText("Disconnect connected-cluster")).parentElement as HTMLElement;
    const buttons = Array.from(cell.querySelectorAll("button"));
    expect(buttons).toHaveLength(2);
    // The width below assumes p-1 icon buttons with 13px icons, gap-1 apart.
    expect(cell.className).toContain("gap-1");
    for (const b of buttons) {
      expect(b.className.split(" ")).toContain("p-1");
      expect(b.querySelector("svg")?.getAttribute("width")).toBe("13");
    }

    const needed = buttons.length * (13 + 2 * 4) + (buttons.length - 1) * 4;
    const templates = new Set(Array.from(document.querySelectorAll<HTMLElement>(".grid.flex-1"), gridTemplate));
    expect(templates.size).toBe(1);
    const track = Number(gridTemplate(cell.parentElement as HTMLElement).match(/(\d+(?:\.\d+)?)px$/)?.[1]);
    expect(track).toBeGreaterThanOrEqual(needed);
  });

  it("opens and connects the clicked cluster by its id", async () => {
    render(ClusterList);
    await fireEvent.click(await screen.findByText("idle-cluster"));
    expect(clusterStore.connect).toHaveBeenCalledWith("kidle");
    expect(push).toHaveBeenCalledWith("/c/kidle");
    expect(push).not.toHaveBeenCalledWith("/c/idle-cluster");
  });
});
