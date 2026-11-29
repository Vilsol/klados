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

const {default: Route} = await import("../ResourceListRoute.svelte");
const {experiments} = await import("$lib/stores/experiments.svelte");

describe("ResourceListRoute", () => {
  it("renders the classic list unless the new list engine is switched on", async () => {
    const {container} = render(Route, {params: {ctx: "kind", gvr: "core.v1.pods"}});
    const page = () => container.querySelector("[data-page]")?.getAttribute("data-page");
    expect(page()).toBe("classic");

    experiments.setNewListEngine(true);
    await tick();
    expect(page()).toBe("windowed");
    expect(data.get("klados:experiments:newListEngine")).toBe("1");

    experiments.setNewListEngine(false);
    await tick();
    expect(page()).toBe("classic");
    expect(data.has("klados:experiments:newListEngine")).toBe(false);
  });

  it("adopts experimental.newListEngine from the server config over the mirrored value", async () => {
    vi.resetModules();
    vi.doMock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
      GetConfig: vi.fn().mockResolvedValue({experimental: {newListEngine: true}}),
      SetNewListEngine: vi.fn().mockResolvedValue(undefined),
    }));
    const fresh = await import("$lib/stores/experiments.svelte");
    const config = await import("$api/github.com/Vilsol/klados/internal/services/configservice.js");
    expect(fresh.experiments.newListEngine).toBe(false);
    await fresh.experiments.load();
    expect(fresh.experiments.newListEngine).toBe(true);
    expect(data.get("klados:experiments:newListEngine")).toBe("1");
    fresh.experiments.setNewListEngine(false);
    expect(config.SetNewListEngine).toHaveBeenCalledWith(false);
    vi.doUnmock("$api/github.com/Vilsol/klados/internal/services/configservice.js");
    data.clear();
  });

  it("reads the setting back on the next load", async () => {
    data.set("klados:experiments:newListEngine", "1");
    vi.resetModules();
    const fresh = await import("$lib/stores/experiments.svelte");
    expect(fresh.experiments.newListEngine).toBe(true);
    data.clear();
  });
});
