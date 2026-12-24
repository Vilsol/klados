import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";
import {fireEvent, render, screen, within} from "@testing-library/svelte";
import {Events} from "@wailsio/runtime";

const {ListOperations, CancelOperation} = vi.hoisted(() => ({ListOperations: vi.fn(), CancelOperation: vi.fn()}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/pluginservice.js", () => ({ListOperations, CancelOperation}));

import PluginOperations from "$lib/components/PluginOperations.svelte";
import {operationsStore} from "$lib/stores/operations.svelte";
import {notificationStore} from "$lib/stores/notification.svelte";

const op = (id: string, over: object = {}) => ({
  id, plugin: "pp", title: "Pod tools", label: `Tidy ${id}`, context: "k1", cluster: "prod", status: "running", started: "", steps: 2, target: {gvr: "core.v1.nodes", name: "n1"}, ...over,
});

/** The server's list from now on, and the event that says so. */
async function server(...list: object[]) {
  ListOperations.mockResolvedValue(list);
  vi.mocked(Events.On).mock.calls.findLast((c) => c[0] === "plugin:operations")?.[1]({name: "plugin:operations", data: null});
  await vi.advanceTimersByTimeAsync(0);
}

const card = (id: string) => screen.queryByRole("article", {name: `Tidy ${id}`});
const spoken = () => document.querySelector("[aria-live=polite].sr-only")?.textContent?.replace(/\s+/g, " ").trim();

describe("PluginOperations", () => {
  beforeEach(async () => {
    vi.useFakeTimers();
    CancelOperation.mockReset().mockResolvedValue(undefined);
    ListOperations.mockReset().mockResolvedValue([op("old", {status: "error", result: "It broke."})]);
    render(PluginOperations);
    await vi.advanceTimersByTimeAsync(0);
  });
  afterEach(async () => {
    await server();
    vi.useRealTimers();
  });

  it("shows how each goes, klados' words apart from the plugin's", async () => {
    expect(screen.queryAllByRole("article")).toHaveLength(0);
    await server(op("b", {waits: "the cluster does not answer"}), op("a", {fraction: 0.4, did: "Deleted x (pods)", message: "after x"}));
    const names = screen.getAllByRole("article").map((a) => a.getAttribute("aria-label"));
    expect(names).toEqual(["Tidy a", "Tidy b"]);
    const a = within(card("a") as HTMLElement);
    expect(a.getByRole("progressbar").getAttribute("aria-valuenow")).toBe("40");
    a.getByText("Pod tools · prod · n1");
    a.getByText("Deleted x (pods).");
    expect(a.getByText("The plugin says:").parentElement?.textContent).toContain("The plugin says: after x");
    const b = within(card("b") as HTMLElement);
    expect(b.getByRole("progressbar").hasAttribute("aria-valuenow")).toBe(false);
    b.getByText("Waiting: the cluster does not answer");
  });

  it("reads out how it began and ended, not each step", async () => {
    await server(op("a"));
    expect(spoken()).toBe("Tidy a: it is running");
    await server(op("a", {steps: 3, message: "more"}));
    expect(spoken()).toBe("Tidy a: it is running");
    await server(op("a", {status: "cancelled", result: "It was cancelled; nothing was changed"}));
    expect(spoken()).toBe("Tidy a: It was cancelled; nothing was changed");
  });

  it("cancels, once", async () => {
    await server(op("a"));
    await fireEvent.click(within(card("a") as HTMLElement).getByRole("button", {name: "Cancel Tidy a"}));
    expect(CancelOperation).toHaveBeenCalledExactlyOnceWith("a");
    await server(op("a", {cancelling: true}));
    expect((screen.getByRole("button", {name: "Cancel Tidy a"}) as HTMLButtonElement).disabled).toBe(true);
    expect(card("a")?.textContent).toContain("Stopping…");
  });

  it("offers no Cancel for what cannot be stopped halfway, and names no step where there is none", async () => {
    await server(op("a", {whole: true, steps: 0}));
    const a = within(card("a") as HTMLElement);
    expect(a.queryAllByRole("button")).toHaveLength(0);
    expect(a.getByRole("progressbar").getAttribute("aria-valuetext")).toBe("in progress");
  });

  it("says when it cannot cancel", async () => {
    const error = vi.spyOn(notificationStore, "error");
    CancelOperation.mockRejectedValue(new Error("gone"));
    await operationsStore.cancel(op("a") as never);
    expect(error).toHaveBeenCalledWith("Tidy a was not cancelled: gone");
  });

  it("lets go of what went well, and keeps the rest until it is dismissed", async () => {
    await server(op("a"), op("b"));
    await server(op("a", {status: "ok", result: "Deleted x (pods)"}), op("b", {status: "uncertain", result: "No answer came to this"}));
    expect(card("a")?.textContent).toContain("Deleted x (pods)");
    await vi.advanceTimersByTimeAsync(10_000);
    expect(card("a")).toBeNull();
    await fireEvent.click(screen.getByRole("button", {name: "Dismiss Tidy b"}));
    expect(card("b")).toBeNull();
    await server(op("a", {status: "ok"}), op("b", {status: "uncertain"}));
    expect(screen.queryAllByRole("article")).toHaveLength(0);
  });

  it("tells of one that ended before the list came, when it began here", async () => {
    operationsStore.began("quick");
    await server(op("quick", {status: "error", result: "The plugin already runs 4 operations"}), op("other", {status: "error", result: "Not from here"}));
    expect(card("quick")?.textContent).toContain("The plugin already runs 4 operations");
    expect(card("other")).toBeNull();
    operationsStore.dismiss("quick");
  });

  it("asks again while one runs, when an event was lost", async () => {
    await server(op("a"));
    ListOperations.mockResolvedValue([op("a", {status: "error", result: "It broke."})]);
    await vi.advanceTimersByTimeAsync(5000);
    expect(card("a")?.textContent).toContain("It broke.");
    const asked = ListOperations.mock.calls.length;
    await vi.advanceTimersByTimeAsync(60_000);
    expect(ListOperations).toHaveBeenCalledTimes(asked);
    operationsStore.dismiss("a");
  });

  it("does not go back to an older list", async () => {
    let late: (list: object[]) => void = () => {};
    ListOperations.mockReturnValueOnce(new Promise((ok) => (late = ok)));
    vi.mocked(Events.On).mock.calls.findLast((c) => c[0] === "plugin:operations")?.[1]({});
    await server(op("a", {steps: 9}));
    late([op("a", {steps: 1})]);
    await vi.advanceTimersByTimeAsync(0);
    expect(screen.getByRole("progressbar").getAttribute("aria-valuetext")).toBe("step 9");
  });
});
