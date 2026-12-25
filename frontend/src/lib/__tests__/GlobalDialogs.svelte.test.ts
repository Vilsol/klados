import {describe, it, expect, vi, beforeEach} from "vitest";
import {render} from "@testing-library/svelte";
import {tick} from "svelte";

const props = vi.hoisted(() => ({create: null as Record<string, unknown> | null, apply: null as Record<string, unknown> | null}));
vi.mock("$lib/components/CreateResourceDialog.svelte", () => ({
  default: vi.fn((_a: unknown, p: Record<string, unknown>) => {
    props.create = p;
  }),
}));
vi.mock("$lib/components/ApplyManifestDialog.svelte", () => ({
  default: vi.fn((_a: unknown, p: Record<string, unknown>) => {
    props.apply = p;
  }),
}));

import GlobalDialogs from "$lib/components/GlobalDialogs.svelte";
import {clusterStore} from "$lib/stores/cluster.svelte";
import {createResourceStore} from "$lib/stores/createResource.svelte";
import {applyManifestStore} from "$lib/stores/applyManifest.svelte";

// The app's Apply Manifest and Create Resource dialogs act on the cluster
// they were opened for, whatever becomes active while they are open (review
// B1, mutants N03 and N04).
describe("GlobalDialogs", () => {
  beforeEach(() => {
    props.create = props.apply = null;
    clusterStore.activeContext = "ka";
  });

  it("hands each dialog the cluster it was opened for, not the active one", async () => {
    render(GlobalDialogs);
    applyManifestStore.openDialog({context: "kb"});
    createResourceStore.openDialog({context: "kb"});
    await tick();
    expect(props.apply?.ctxName).toBe("kb");
    expect(props.create?.ctxName).toBe("kb");

    clusterStore.activeContext = "kc";
    await tick();
    expect(props.apply?.ctxName).toBe("kb");
    expect(props.create?.ctxName).toBe("kb");
    applyManifestStore.close();
    createResourceStore.close();
    clusterStore.activeContext = null;
  });

  it("leaves an open dialog with its cluster when it is asked for again", async () => {
    render(GlobalDialogs);
    applyManifestStore.openDialog({context: "kb"});
    createResourceStore.openDialog({context: "kb", gvr: "core.v1.pods"});
    applyManifestStore.openDialog({context: "kc"});
    createResourceStore.openDialog({context: "kc"});
    await tick();
    expect([props.apply?.ctxName, props.create?.ctxName, props.create?.gvr]).toEqual(["kb", "kb", "core.v1.pods"]);
    applyManifestStore.close();
    createResourceStore.close();
    createResourceStore.openDialog({context: "kc"});
    await tick();
    expect([props.create?.ctxName, props.create?.gvr]).toEqual(["kc", undefined]);
    createResourceStore.close();
  });
});
