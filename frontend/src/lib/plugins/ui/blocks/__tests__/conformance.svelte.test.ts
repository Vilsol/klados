import {render, waitFor} from "@testing-library/svelte";
import {describe, expect, it, vi} from "vitest";
import {FakeServer} from "$lib/realtime/__tests__/fake";
import {RealtimeClient} from "$lib/realtime/client";
import {clusterStore} from "$lib/stores/cluster.svelte";
import {type ClusterFixture, FixtureCluster, installClusters} from "../../host/__tests__/cluster";
import Fixture from "../../host/__tests__/Fixture.svelte";
import {warm} from "../../host/__tests__/warm";
import type {PanelModel} from "../../model";
import {play} from "./keys";
import {print, project} from "./projection";

// The web half of the conformance suite (PLUGIN_UI.md 14.5): every model in
// testdata/ui-conformance must read as its a11y.json says. `vitest run -u`
// rewrites them; read the difference, it is what a user is told.

const models = import.meta.glob<PanelModel>("../../../../../../../testdata/ui-conformance/{models,render}/**/model.json", {import: "default"});
const clusters = import.meta.glob<ClusterFixture>("../../../../../../../testdata/ui-conformance/{models,render}/**/cluster.json", {import: "default"});
const goldens = import.meta.glob<string>("../../../../../../../testdata/ui-conformance/{models,render}/**/a11y.json", {query: "?raw", import: "default"});
const scripts = import.meta.glob<string>("../../../../../../../testdata/ui-conformance/{models,render}/**/keys.txt", {query: "?raw", import: "default"});
const served = new Map<string, FixtureCluster>();
installClusters(served);
// As detailtest.Served in the native half: every cluster here serves every kind.
vi.spyOn(clusterStore, "resolveOwnerGVR").mockImplementation((v, kind) => `${v.includes("/") ? v.replace("/", ".") : `core.${v}`}.${kind.toLowerCase()}s`);
const NOW = Date.parse("2026-12-20T12:00:00Z");

// Never answers: a view table shows its columns and that it is busy.
const client = new RealtimeClient({transport: new FakeServer().transport});

const handlers = {
  onaction: () => undefined,
  oncopy: () => undefined,
  onopen: () => undefined,
  onexternal: () => undefined,
  onfilter: () => undefined,
  onselecttab: () => undefined,
  reveal: async () => "",
  actionHost: {shown: () => undefined, run: async () => ({status: "ok" as const})},
  onexpandrows: () => undefined,
  onpage: () => undefined,
};

// Loaded here, where no test or hook has to be done in time.
await warm();

describe("conformance models", () => {
  it("finds the suite", () => expect(Object.keys(models).length).toBeGreaterThan(50));

  for (const [file, load] of Object.entries(models)) {
    it(file.slice(file.indexOf("ui-conformance/") + 15, file.lastIndexOf("/")), async () => {
      const fixture = await clusters[file.replace("model.json", "cluster.json")]?.();
      const cluster = fixture && new FixtureCluster(fixture);
      if (cluster) {
        served.set(fixture.place?.context ?? "", cluster);
      }
      const {container} = render(Fixture, {client: cluster?.client ?? client, place: fixture?.place, model: await load(), plugin: "example", now: NOW, ...handlers});
      const read = () => `${print(project(container.querySelector("[data-plugin-ui]") as HTMLElement))}\n`;
      if (cluster) {
        // What the cluster says arrives in its time.
        const golden = await goldens[file.replace("model.json", "a11y.json")]?.();
        await waitFor(() => expect(read()).toBe(golden), {timeout: golden ? 10_000 : 2000}).catch(() => undefined);
      }
      const seen = read();
      const script = await scripts[file.replace("model.json", "keys.txt")]?.();
      if (script) {
        await play(script, container);
      }
      cluster?.close();
      await expect(seen).toMatchFileSnapshot(file.replace("model.json", "a11y.json"));
    }, 30_000);
  }
});
