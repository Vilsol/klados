import {render} from "@testing-library/svelte";
import {describe, expect, it} from "vitest";
import {FakeServer} from "$lib/realtime/__tests__/fake";
import {RealtimeClient} from "$lib/realtime/client";
import WithClient from "../../collections/__tests__/WithClient.svelte";
import type {PanelModel} from "../../model";
import {print, project} from "./projection";

// The web half of the conformance suite (PLUGIN_UI.md 14.5): every model in
// testdata/ui-conformance must read as its a11y.json says. `vitest run -u`
// rewrites them; read the difference, it is what a user is told.

const models = import.meta.glob<PanelModel>("../../../../../../../testdata/ui-conformance/{models,render}/**/model.json", {import: "default"});
const NOW = Date.parse("2026-12-20T12:00:00Z");

// Never answers: a view table shows its columns and that it is busy.
const client = new RealtimeClient({transport: new FakeServer().transport});

const handlers = {
  client,
  onaction: () => undefined,
  oncopy: () => undefined,
  onopen: () => undefined,
  onexternal: () => undefined,
  onfilter: () => undefined,
  onselecttab: () => undefined,
  reveal: async () => "",
  actionHost: {shown: () => undefined, run: async () => ({status: "ok" as const})},
  onexpandrows: () => undefined,
};

describe("conformance models", () => {
  it("finds the suite", () => expect(Object.keys(models).length).toBeGreaterThan(50));

  for (const [file, load] of Object.entries(models)) {
    it(file.slice(file.indexOf("ui-conformance/") + 15, file.lastIndexOf("/")), async () => {
      const {container} = render(WithClient, {model: await load(), plugin: "example", now: NOW, ...handlers});
      const nodes = project(container.querySelector("[data-plugin-ui]") as HTMLElement);
      await expect(`${print(nodes)}\n`).toMatchFileSnapshot(file.replace("model.json", "a11y.json"));
    });
  }
});
