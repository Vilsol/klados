import {beforeEach, describe, expect, it, vi} from "vitest";

const {push, setNamespaces, addTab, notify, openLink, GetResource} = vi.hoisted(() => ({
  push: vi.fn(),
  setNamespaces: vi.fn(),
  addTab: vi.fn(),
  notify: vi.fn(),
  openLink: vi.fn(),
  GetResource: vi.fn().mockResolvedValue({kind: "Pod"}),
}));
vi.mock("svelte-spa-router", () => ({push}));
vi.mock("@klados/ui", () => ({copyText: vi.fn()}));
vi.mock("$lib/stores/cluster.svelte", () => ({clusterStore: {setNamespaces}}));
vi.mock("$lib/stores/bottom-panel.svelte", () => ({bottomPanelStore: {addTab}}));
vi.mock("$lib/stores/notification.svelte", () => ({notificationStore: {push: notify, error: vi.fn()}}));
vi.mock("$lib/utils/links", () => ({openLink}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({GetResource}));

import {takeSearch} from "$lib/realtime/list-search";
import type {APIResource} from "$api/github.com/Vilsol/klados/internal/cluster/index.js";
import type {Action, Ref} from "../../ui/model";
import {descriptorRegistry} from "$lib/registry";
import {portForwardDialogStore} from "$lib/stores/portForwardDialog.svelte";
import {handlersAt} from "../handlers";

const PODS = "core.v1.pods";
const onopenresource = vi.fn();
const ontab = vi.fn();
const at = {context: "k1", gvr: "core.v1.nodes", namespace: "", name: "n1", onopenresource, ontab};
const action = (over: Partial<Action>) => ({t: "action", k: "a", id: "a", label: "A", mutates: false, ...over}) as Action;
const ondialog = vi.fn();
const run = (over: Partial<Action>, where = at) => handlersAt("tools", () => where, ondialog).onaction?.(action(over));
const web = {gvr: PODS, namespace: "shop", name: "web"};

beforeEach(() => {
  vi.clearAllMocks();
});

describe("what a template's values and actions do in the app", () => {
  it("open an object beside this one, or on its page", () => {
    run({kind: "open", ref: web});
    expect(onopenresource).toHaveBeenCalledWith(PODS, "shop", "web");
    run({kind: "open", ref: web, in: "page"});
    expect(push).toHaveBeenLastCalledWith("/c/k1/core.v1.pods/shop/web");
    handlersAt("tools", () => at, ondialog).onopen?.(web, new MouseEvent("click", {ctrlKey: true}));
    expect(push).toHaveBeenCalledTimes(2);
    run({kind: "open", ref: web}, {...at, onopenresource: undefined as never});
    expect(push).toHaveBeenCalledTimes(3);
  });

  // A cell of a list has the reference as the template wrote it.
  it("open an object of a kind without namespaces without one, also when only its kind is told", () => {
    const resource = (gvr: string, kind: string, namespaced: boolean) => ({gvr, kind, namespaced}) as APIResource;
    descriptorRegistry.updateDiscovery([resource("rbac.authorization.k8s.io.v1.clusterroles", "ClusterRole", false), resource("acme.io.v1.widgets", "Widget", true)]);
    const group = "rbac.authorization.k8s.io";
    run({kind: "open", ref: {gvr: `${group}.v1.clusterroles`, namespace: "shop", name: "view"}});
    run({kind: "open", ref: {group, kind: "ClusterRole", namespace: "shop", name: "view"}});
    run({kind: "open", ref: {apiVersion: `${group}/v1`, kind: "ClusterRole", namespace: "shop", name: "view"} as Ref});
    expect(onopenresource.mock.calls).toEqual(Array(3).fill([`${group}.v1.clusterroles`, "", "view"]));
    run({kind: "open", ref: {group: "acme.io", kind: "Widget", namespace: "shop", name: "w"}});
    expect(onopenresource).toHaveBeenLastCalledWith("acme.io.v1.widgets", "shop", "w");
    onopenresource.mockClear();
    run({kind: "open", ref: {kind: "User", name: "eve"}});
    expect(onopenresource).not.toHaveBeenCalled();
    expect(notify).toHaveBeenCalledWith("Kind User is not served by this cluster", "warning");
  });

  it("open a list with its namespaces and search, once", () => {
    run({kind: "navigate", navigate: {to: "list", gvr: PODS, namespaces: ["shop"], labelSelector: "app=web, tier!=db,env in (a,b)", search: "x"}});
    expect(setNamespaces).toHaveBeenCalledWith("k1", ["shop"]);
    expect(push).toHaveBeenLastCalledWith("/c/k1/core.v1.pods");
    expect(takeSearch("k1", PODS)).toBe("label:app=web -label:tier=db x");
    expect(takeSearch("k1", PODS)).toBe("");
    handlersAt("tools", () => at, ondialog).onfilter?.(PODS, "app", "web");
    expect(takeSearch("k1", "core.v1.nodes")).toBe("");
  });

  it("go to the app's other places", () => {
    run({kind: "navigate", navigate: {to: "events"}});
    run({kind: "navigate", navigate: {to: "overview"}});
    expect(push.mock.calls.map(([p]) => p)).toEqual(["/c/k1/events", "/c/k1"]);
    run({kind: "navigate", navigate: {to: "tab", tab: "events"}});
    expect(ontab).toHaveBeenCalledWith("events");
    run({kind: "navigate", navigate: {to: "tab", tab: "events"}}, {...at, ontab: undefined as never});
    expect(onopenresource).toHaveBeenLastCalledWith("core.v1.nodes", "", "n1");
    run({kind: "external", url: "https://example.com"});
    expect(openLink).toHaveBeenCalledWith("https://example.com");
  });

  it("open the app's own panels for the target", async () => {
    run({kind: "openPanel", panel: "logs", target: {...web, kind: "Pod"}, container: "app"});
    await vi.waitFor(() => expect(addTab).toHaveBeenCalledWith(expect.objectContaining({kind: "logs", container: "app", ctxName: "k1", name: "web", resourceKind: "Pod", obj: {kind: "Pod"}})));
    run({kind: "openPanel", panel: "logs"});
    await vi.waitFor(() => expect(addTab).toHaveBeenLastCalledWith(expect.objectContaining({kind: "aggregate-logs", name: "n1"})));
    GetResource.mockClear();
    run({kind: "openPanel", panel: "edit"});
    await vi.waitFor(() => expect(addTab).toHaveBeenLastCalledWith(expect.objectContaining({kind: "yaml", name: "n1"})));
    expect(GetResource).not.toHaveBeenCalled();
  });

  it("open a dialog of the template", () => {
    run({kind: "dialog", dialog: "d"});
    expect(ondialog).toHaveBeenCalledWith(expect.objectContaining({dialog: "d"}));
  });

  it("open a page of their own plugin, with its params", () => {
    run({kind: "navigate", navigate: {to: "page", page: "fleet", params: {zone: "a b", max: 3}}});
    expect(push).toHaveBeenCalledWith("/c/k1/p/tools/fleet?zone=a+b&max=3");
  });

  it("ask for a port-forward", () => {
    run({kind: "openPanel", panel: "portForward", port: 8080});
    expect(portForwardDialogStore.target).toEqual(expect.objectContaining({context: "k1", port: 8080}));
  });

  it("show a container of their object in the tab of its page", () => {
    const oncontainer = vi.fn(() => true);
    run({kind: "openPanel", panel: "logs", container: "app"}, {...at, oncontainer} as never);
    expect(oncontainer).toHaveBeenCalledWith("logs", "app");
    expect(GetResource).not.toHaveBeenCalled();
  });
});
