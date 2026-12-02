import {render} from "@testing-library/svelte";
import {tick} from "svelte";
import {describe, expect, it, vi} from "vitest";

vi.mock("../ResourceListPage.svelte", async () => ({default: (await import("../../lib/__tests__/stubs/ClassicListPageStub.svelte")).default}));
vi.mock("$lib/realtime/components/ViewListPage.svelte", async () => ({
  default: (await import("../../lib/__tests__/stubs/WindowedListPageStub.svelte")).default,
}));

// Node's own localStorage global shadows jsdom's and has no methods without --localstorage-file.
const data = new Map<string, string>();
vi.stubGlobal("localStorage", {
  getItem: (k: string) => data.get(k) ?? null,
  setItem: (k: string, v: string) => data.set(k, v),
  removeItem: (k: string) => data.delete(k),
});

const config = vi.hoisted(() => ({GetConfig: vi.fn(), SetNewListEngine: vi.fn()}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => config);
config.SetNewListEngine.mockResolvedValue(undefined);

const KEY = "klados:experiments:newListEngine";

const {default: Route} = await import("../ResourceListRoute.svelte");
const {experiments} = await import("$lib/stores/experiments.svelte");

async function freshExperiments(getConfig: () => Promise<unknown>) {
  config.GetConfig.mockImplementation(getConfig);
  vi.resetModules();
  return {experiments: (await import("$lib/stores/experiments.svelte")).experiments};
}

describe("ResourceListRoute", () => {
  it("paints the new engine on a first launch before the config answers, and never mounts the old one", async () => {
    let answer: (cfg: unknown) => void = () => undefined;
    config.GetConfig.mockImplementation(() => new Promise((r) => (answer = r)));

    const {container} = render(Route, {params: {ctx: "kind", gvr: "core.v1.pods"}});
    const mounted = new Set<string>();
    const note = () => {
      for (const el of container.querySelectorAll("[data-page]")) {
        mounted.add(el.getAttribute("data-page") ?? "");
      }
    };
    note();
    const observer = new MutationObserver(note);
    observer.observe(container, {childList: true, subtree: true});

    const loaded = experiments.load();
    answer({experimental: {newListEngine: true}});
    await loaded;
    await tick();
    observer.disconnect();
    note();
    expect([...mounted]).toEqual(["windowed"]);
    data.clear();
  });

  it("renders the new list engine unless it is switched off", async () => {
    const {container} = render(Route, {params: {ctx: "kind", gvr: "core.v1.pods"}});
    const page = () => container.querySelector("[data-page]")?.getAttribute("data-page");
    expect(page()).toBe("windowed");

    experiments.setNewListEngine(false);
    await tick();
    expect(page()).toBe("classic");
    expect(data.get(KEY)).toBe("0");

    experiments.setNewListEngine(true);
    await tick();
    expect(page()).toBe("windowed");
    expect(data.get(KEY)).toBe("1");
    data.clear();
  });

  it("adopts experimental.newListEngine from the server config over the mirrored value", async () => {
    data.set(KEY, "1");
    const {experiments: fresh} = await freshExperiments(() => Promise.resolve({experimental: {newListEngine: false}}));
    expect(fresh.newListEngine).toBe(true);
    await fresh.load();
    expect(fresh.newListEngine).toBe(false);
    expect(data.get(KEY)).toBe("0");
    fresh.setNewListEngine(true);
    expect(config.SetNewListEngine).toHaveBeenCalledWith(true);
    data.clear();
  });

  it("treats a config without the field as on, so a stale off mirror does not stick", async () => {
    data.set(KEY, "0");
    const {experiments: fresh} = await freshExperiments(() => Promise.resolve({theme: "dark"}));
    expect(fresh.newListEngine).toBe(false);
    await fresh.load();
    expect(fresh.newListEngine).toBe(true);
    expect(data.get(KEY)).toBe("1");
    data.clear();
  });

  it("keeps the mirrored value when the config cannot be read", async () => {
    data.set(KEY, "0");
    const {experiments: fresh} = await freshExperiments(() => Promise.reject(new Error("down")));
    await fresh.load();
    expect(fresh.newListEngine).toBe(false);
    data.clear();
  });

  it("reads the setting back on the next load, on when nothing is stored", async () => {
    data.set(KEY, "0");
    vi.resetModules();
    expect((await import("$lib/stores/experiments.svelte")).experiments.newListEngine).toBe(false);
    data.clear();
    vi.resetModules();
    expect((await import("$lib/stores/experiments.svelte")).experiments.newListEngine).toBe(true);
  });
});
