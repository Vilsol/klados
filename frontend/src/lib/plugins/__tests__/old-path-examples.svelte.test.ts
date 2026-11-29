import {render, waitFor} from "@testing-library/svelte";
import {describe, expect, it, vi} from "vitest";
import {parse} from "yaml";
import {evalExpr} from "$lib/registry/index";
import LegacyPluginCell from "$lib/plugins/LegacyPluginCell.svelte";
import type {RegisteredListColumn} from "$lib/plugins/slots.svelte.js";
import nodeJSON from "./fixtures/node-annotator-old-path.json?raw";
import helloManifest from "../../../../../examples/hello-plugin/manifest.json?raw";
import certificateYAML from "../../../../../examples/plugin-cert-manager/descriptors/certificate.yaml?raw";
import nodesYAML from "../../../../../examples/plugin-node-annotator/descriptors/nodes.yaml?raw";
import nodeAnnotatorManifest from "../../../../../examples/plugin-node-annotator/manifest.json?raw";

// The example plugins on the old list path (the new list engine off), from
// their real manifests, descriptors and components. The node is what the
// old list RPC sends after the rebuilt node-annotator enriched it; the Go
// test TestExampleNodeAnnotatorOnTheOldListPath produces this fixture.

const node = JSON.parse(nodeJSON) as Record<string, unknown>;

vi.mock("$lib/plugins/slots.svelte.js", () => ({
  slotRegistry: {pluginContext: vi.fn(() => ({cluster: {name: "kind-a", version: ""}, namespace: ""}))},
}));

vi.mock("$lib/plugins/loader.js", () => ({
  loadPluginComponent: vi.fn(async (_plugin: string, path: string) =>
    path === "ui/NodeTaintCell.js" ? (await import("../../../../../examples/plugin-node-annotator/ui/src/NodeTaintCell.svelte")).default : null,
  ),
}));

type Column = {name: string; expr: string};

describe("example plugins on the old list path", () => {
  it("node-annotator's descriptor columns read plugins.nodeAnnotator", () => {
    const desc = parse(nodesYAML) as {columns: Column[]};
    const cells = Object.fromEntries(desc.columns.map((c) => [c.name, evalExpr(c.expr, node)]));
    expect(cells.Name).toBe("worker-1");
    expect(cells.Status).toBe("Ready");
    expect(cells.Age).toBe("2026-11-01T00:00:00Z");
  });

  it("full CEL expressions see the plugins variable too", () => {
    expect(evalExpr("plugins.nodeAnnotator.taintCount > 1 ? 'many' : 'few'", node)).toBe("many");
  });

  it("node-annotator's list column renders its component with value and inputs", async () => {
    const manifest = JSON.parse(nodeAnnotatorManifest);
    const lc = manifest.extensions.listColumns[0];
    const entry: RegisteredListColumn = {
      pluginName: manifest.name,
      gvr: lc.gvr,
      id: lc.id,
      columnId: `${manifest.name}/${lc.id}`,
      label: lc.label,
      component: lc.component,
      expr: lc.expr,
      inputs: lc.inputs ?? {},
      needsObject: lc.needsObject ?? false,
    };
    const {container} = render(LegacyPluginCell, {props: {entry, item: node, gvr: "core.v1.nodes", context: "kind-a"}});
    await waitFor(() => expect(container.textContent).toContain("2 taints"));
    expect(container.querySelector("span[title]")?.getAttribute("title")).toBe("Ready");
  });

  it("cert-manager's descriptors evaluate on a certificate", () => {
    const cert = {
      metadata: {name: "web-tls", namespace: "prod", creationTimestamp: "2026-11-01T00:00:00Z"},
      spec: {secretName: "web-tls", issuerRef: {name: "letsencrypt", kind: "ClusterIssuer"}, dnsNames: ["example.com"]},
      status: {conditions: [{type: "Ready", status: "True"}], notAfter: "2027-01-01T00:00:00Z"},
    };
    const desc = parse(certificateYAML) as {columns: Column[]};
    const cells = desc.columns.map((c) => evalExpr(c.expr, cert));
    expect(cells.filter((v) => v !== "").length).toBeGreaterThan(desc.columns.length / 2);
  });

  it("hello-plugin declares only a detail tab and no Wasm", () => {
    const manifest = JSON.parse(helloManifest);
    expect(Object.keys(manifest.extensions)).toEqual(["detailTabs"]);
  });
});
