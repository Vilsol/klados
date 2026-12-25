import {describe, it, expect, vi} from "vitest";
import {render, screen, fireEvent, waitFor} from "@testing-library/svelte";
import DeleteConfirmDialog from "$lib/components/DeleteConfirmDialog.svelte";
import {bulkDeleteNeedsTyping, deleteConsequence} from "$lib/utils/delete-impact";
import {clusterStore, type KubeContext} from "$lib/stores/cluster.svelte";

const refusals = vi.hoisted(() => vi.fn());
vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", async (original) => ({...(await original<object>()), GetRefusals: refusals}));

clusterStore.contexts = [
  {id: "ka", name: "prod", displayName: "prod · a.yaml"},
  {id: "kb", name: "prod", displayName: "prod · b.yaml"},
] as unknown as KubeContext[];

function open(gvr: string, name: string, namespace = "") {
  const onconfirm = vi.fn();
  render(DeleteConfirmDialog, {props: {open: true, gvr, contextName: "kb", namespace, name, onconfirm}});
  return onconfirm;
}

const EVERYTHING = /everything in it/;
const EVERY_OBJECT = /every object of that kind/;
const PODS_DELETED = /pods are deleted/;
const DATA_DELETED = /data, are deleted/;

function formOf(el: HTMLElement): HTMLFormElement {
  const form = el.closest("form");
  if (!form) {
    throw new Error("not in a form");
  }
  return form;
}

const deleteButton = () => screen.getByRole("button", {name: "Delete"}) as HTMLButtonElement;

describe("DeleteConfirmDialog", () => {
  it("says why the cluster would not let the user do it, and does nothing", async () => {
    refusals.mockResolvedValueOnce({delete: "The cluster does not let you delete pods in namespace shop"});
    const onconfirm = open("core.v1.pods", "web-1", "shop");
    expect((await screen.findByRole("status")).textContent).toBe("The cluster does not let you delete pods in namespace shop");
    expect(refusals).toHaveBeenCalledWith("kb", "core.v1.pods", [{namespace: "shop", name: "web-1"}], ["delete"], undefined);
    expect(deleteButton().disabled).toBe(true);
    await fireEvent.submit(formOf(deleteButton()));
    expect(onconfirm).not.toHaveBeenCalled();
  });

  it("is a plain confirmation for a pod", async () => {
    const onconfirm = open("core.v1.pods", "web-1", "shop");
    const dialog = await screen.findByRole("dialog");
    expect(dialog.textContent).toContain("shop/web-1 in cluster prod · b.yaml");
    expect(screen.queryByRole("textbox")).toBeNull();
    await fireEvent.click(deleteButton());
    expect(onconfirm).toHaveBeenCalledOnce();
  });

  // As an aggregated API server can send it.
  it("spells out what a name hides", async () => {
    open("example.com.v1.things", "web\u200b\u202eyas", "shop");
    const dialog = await screen.findByRole("dialog");
    expect(dialog.textContent).toContain("Delete web\\u200b\\u202eyas");
    expect(dialog.textContent).toContain("shop/web\\u200b\\u202eyas in cluster");
  });

  for (const [gvr, name, consequence] of [
    ["core.v1.namespaces", "shop", EVERYTHING],
    ["apiextensions.k8s.io.v1.customresourcedefinitions", "certificates.cert-manager.io", EVERY_OBJECT],
    ["core.v1.nodes", "node-a", PODS_DELETED],
    ["core.v1.persistentvolumes", "pv-1", DATA_DELETED],
  ] as const) {
    it(`asks for the name to be typed before deleting ${gvr}`, async () => {
      const onconfirm = open(gvr, name);
      const dialog = await screen.findByRole("dialog");
      expect(dialog.textContent).toMatch(consequence);

      const input = screen.getByLabelText(`Type ${name} to confirm`);
      expect(deleteButton().disabled).toBe(true);
      await fireEvent.input(input, {target: {value: name.slice(0, -1)}});
      await fireEvent.submit(formOf(input));
      expect(onconfirm).not.toHaveBeenCalled();

      await fireEvent.input(input, {target: {value: name}});
      expect(deleteButton().disabled).toBe(false);
      await fireEvent.submit(formOf(input));
      expect(onconfirm).toHaveBeenCalledOnce();
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    });
  }

  it("cancels without deleting", async () => {
    const onconfirm = open("core.v1.namespaces", "shop");
    await screen.findByRole("dialog");
    await fireEvent.click(screen.getByRole("button", {name: "Cancel"}));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(onconfirm).not.toHaveBeenCalled();
  });
});

describe("delete impact", () => {
  it("is ordinary for ordinary kinds", () => {
    expect(deleteConsequence("core.v1.pods", "x")).toBeNull();
    expect(deleteConsequence("apps.v1.deployments", "x")).toBeNull();
  });

  it("asks for the count on a large or a severe bulk delete", () => {
    expect(bulkDeleteNeedsTyping("core.v1.pods", 3)).toBe(false);
    expect(bulkDeleteNeedsTyping("core.v1.pods", 11)).toBe(true);
    expect(bulkDeleteNeedsTyping("core.v1.namespaces", 1)).toBe(true);
  });
});
