import {describe, it, expect, vi, beforeEach} from "vitest";
import {render, screen, fireEvent, waitFor} from "@testing-library/svelte";

vi.mock("codemirror-json-schema", () => ({
  stateExtensions: () => [],
  handleRefresh: () => [],
}));
vi.mock("codemirror-json-schema/yaml", () => ({
  yamlSchemaLinter: () => [],
  yamlSchemaHover: () => [],
  yamlSchema: () => [],
}));
vi.mock("codemirror-yaml-completion", () => ({
  yamlSchemaCompletion: () => [],
}));

let stored: Record<string, unknown> = {};
const SetClusterPrefs = vi.fn(async (_ctx: string, prefs: Record<string, unknown>) => {
  stored = JSON.parse(JSON.stringify(prefs));
});
const GetClusterPrefs = vi.fn(async () => JSON.parse(JSON.stringify(stored)));
let globalLoading: Record<string, unknown> | undefined;

vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
  GetClusterPrefs: (...args: unknown[]) => GetClusterPrefs(...(args as [])),
  SetClusterPrefs: (...args: unknown[]) => SetClusterPrefs(...(args as [string, Record<string, unknown>])),
  GetConfig: async () => ({realtime: globalLoading ? {loading: globalLoading} : undefined}),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/clusterservice.js", () => ({
  Disconnect: vi.fn(),
  GetClusterInfo: vi.fn().mockRejectedValue(new Error("not connected")),
  RemoveKubeconfigPath: vi.fn(),
}));
vi.mock("$lib/stores/cluster.svelte.js", () => ({clusterStore: {loadContexts: vi.fn()}}));

import {Code, ConnectError} from "@connectrpc/connect";
import {notificationStore} from "$lib/stores/notification.svelte";
import ClusterSettings from "../ClusterSettings.svelte";

const savedFilters = {"core.v1.pods": [{name: "web", query: "name:web"}]};
const columnPrefs = {"core.v1.pods": {hidden: ["IP"], order: ["Name"]}};

function lastSaved(): Record<string, unknown> {
  const call = SetClusterPrefs.mock.calls.at(-1);
  expect(call).toBeDefined();
  return call?.[1] ?? {};
}

describe("ClusterSettings", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    globalLoading = undefined;
    stored = {displayName: "Prod", savedFilters, columnPrefs, realtime: {loading: {metadataFirst: true}}};
  });

  it("keeps the cluster's saved filters, column preferences and loading override when another field is saved", async () => {
    render(ClusterSettings, {ctxName: "prod"});
    const input = (await screen.findByDisplayValue("Prod")) as HTMLInputElement;
    await fireEvent.input(input, {target: {value: "Production"}});
    await waitFor(() => expect(SetClusterPrefs).toHaveBeenCalled());
    const saved = lastSaved();
    expect(saved.displayName).toBe("Production");
    expect(saved.savedFilters).toEqual(savedFilters);
    expect(saved.columnPrefs).toEqual(columnPrefs);
    expect(saved.realtime).toEqual({loading: {metadataFirst: true}});
  });

  it("keeps saved filters added elsewhere after the page loaded", async () => {
    render(ClusterSettings, {ctxName: "prod"});
    const input = (await screen.findByDisplayValue("Prod")) as HTMLInputElement;
    stored = {...stored, savedFilters: {...savedFilters, "apps.v1.deployments": [{name: "api", query: "name:api"}]}};
    await fireEvent.input(input, {target: {value: "P"}});
    await waitFor(() => expect(SetClusterPrefs).toHaveBeenCalled());
    expect(Object.keys(lastSaved().savedFilters as object)).toEqual(["core.v1.pods", "apps.v1.deployments"]);
  });

  it("shows a failed save and puts the controls back to the stored value", async () => {
    const error = vi.spyOn(notificationStore, "error");
    SetClusterPrefs.mockRejectedValueOnce(new ConnectError("config directory is read-only", Code.Internal));
    render(ClusterSettings, {ctxName: "prod"});
    const on = (await screen.findByRole("radio", {name: "On"})) as HTMLInputElement;
    await waitFor(() => expect(on.checked).toBe(true));

    await fireEvent.click(screen.getByRole("radio", {name: "Off"}));
    await waitFor(() => expect(error).toHaveBeenCalledWith("Failed to save cluster settings", "config directory is read-only"));
    await waitFor(() => expect((screen.getByRole("radio", {name: "On"}) as HTMLInputElement).checked).toBe(true));
    expect((screen.getByRole("radio", {name: "Off"}) as HTMLInputElement).checked).toBe(false);
    expect(stored.realtime).toEqual({loading: {metadataFirst: true}});
  });

  it("shows inherit as the first choice and sends the per-cluster loading override", async () => {
    stored = {savedFilters};
    globalLoading = {metadataFirst: true, fullSweep: "onDemand"};
    render(ClusterSettings, {ctxName: "prod"});
    const inheritFirst = (await screen.findByRole("radio", {name: "Inherit (On)"})) as HTMLInputElement;
    expect(inheritFirst.checked).toBe(true);
    const group = screen.getByRole("radiogroup", {name: "Metadata first"});
    expect((group.querySelector("input") as HTMLInputElement).value).toBe("inherit");

    await fireEvent.click(screen.getByRole("radio", {name: "Off"}));
    await waitFor(() => expect(SetClusterPrefs).toHaveBeenCalled());
    expect(lastSaved().realtime).toEqual({loading: {metadataFirst: false}});
    expect(lastSaved().savedFilters).toEqual(savedFilters);

    await fireEvent.click(screen.getByRole("radio", {name: "Auto"}));
    await waitFor(() => expect((lastSaved().realtime as {loading: {fullSweep?: string}}).loading.fullSweep).toBe("auto"));
    expect(lastSaved().realtime).toEqual({loading: {metadataFirst: false, fullSweep: "auto"}});

    await fireEvent.click(screen.getByRole("radio", {name: "Inherit (On demand)"}));
    await fireEvent.click(screen.getByRole("radio", {name: "Inherit (On)"}));
    await waitFor(() => expect(lastSaved().realtime).toBeUndefined());
  });
});
