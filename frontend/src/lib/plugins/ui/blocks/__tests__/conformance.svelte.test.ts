import {render} from "@testing-library/svelte";
import {describe, expect, it} from "vitest";
import {Panel} from "../../index";
import type {PanelModel} from "../../model";
import {print, project} from "./projection";

// The web half of the conformance suite (PLUGIN_UI.md 14.5): every model in
// testdata/ui-conformance must read as its a11y.json says. `vitest run -u`
// rewrites them; read the difference, it is what a user is told.

const models = import.meta.glob<PanelModel>("../../../../../../../testdata/ui-conformance/{models,render}/**/model.json", {import: "default"});
const NOW = Date.parse("2026-12-20T12:00:00Z");

const handlers = {
  onaction: () => undefined,
  oncopy: () => undefined,
  onopen: () => undefined,
  onexternal: () => undefined,
  onfilter: () => undefined,
  onselecttab: () => undefined,
  reveal: async () => "",
  actionHost: {run: async () => ({status: "ok" as const})},
};

describe("conformance models", () => {
  it("finds the suite", () => expect(Object.keys(models).length).toBeGreaterThan(50));

  for (const [file, load] of Object.entries(models)) {
    it(file.slice(file.indexOf("ui-conformance/") + 15, file.lastIndexOf("/")), async () => {
      const {container} = render(Panel, {model: await load(), plugin: "example", now: NOW, ...handlers});
      const nodes = project(container.querySelector("[data-plugin-ui]") as HTMLElement);
      await expect(`${print(nodes)}\n`).toMatchFileSnapshot(file.replace("model.json", "a11y.json"));
    });
  }
});
