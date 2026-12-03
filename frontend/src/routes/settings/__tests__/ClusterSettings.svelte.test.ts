import {describe, it, expect, vi, beforeEach, afterEach} from "vitest";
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
const GetClusterPrefs = vi.fn(async () => JSON.parse(JSON.stringify(stored)));
const UpdateClusterSettings = vi.fn(async (_ctx: string, _patch: Record<string, unknown>) => undefined);
let globalLoading: Record<string, unknown> | undefined;

// No SetClusterPrefs: the page must not replace the whole entry.
vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
  GetClusterPrefs: (...args: unknown[]) => GetClusterPrefs(...(args as [])),
  UpdateClusterSettings: (...args: unknown[]) => UpdateClusterSettings(...(args as [string, Record<string, unknown>])),
  GetConfig: async () => ({realtime: globalLoading ? {loading: globalLoading} : undefined}),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/clusterservice.js", () => ({
  Disconnect: vi.fn(),
  GetClusterInfo: vi.fn().mockRejectedValue(new Error("not connected")),
  RemoveKubeconfigPath: vi.fn(),
}));
vi.mock("$lib/stores/cluster.svelte.js", () => ({
  clusterStore: {
    loadContexts: vi.fn(),
    kubeconfigIssues: {
      errors: [],
      shadowed: [{name: "prod", sourcePath: "/kube/b.yaml", hiddenBy: "/kube/a.yaml"}],
    },
  },
}));

import {Code, ConnectError} from "@connectrpc/connect";
import {GetClusterInfo} from "$api/github.com/Vilsol/klados/internal/services/clusterservice.js";
import {notificationStore} from "$lib/stores/notification.svelte";
import ClusterSettings from "../ClusterSettings.svelte";

const savedFilters = {"core.v1.pods": [{name: "web", query: "name:web"}]};
const columnPrefs = {"core.v1.pods": {hidden: ["IP"], order: ["Name"]}};

const PROMETHEUS_LABEL = /Prometheus URL/;

// Patches sent for another context are left out, so they fail the test.
function patches(): Record<string, unknown>[] {
  return UpdateClusterSettings.mock.calls.filter(([ctx]) => ctx === "prod").map(([, patch]) => patch);
}

async function renderLoaded() {
  const view = render(ClusterSettings, {ctxName: "prod"});
  const input = (await screen.findByDisplayValue("Prod")) as HTMLInputElement;
  await waitFor(() => expect((screen.getByRole("radio", {name: "On"}) as HTMLInputElement).checked).toBe(true));
  // Fake only the page's debounce timer; Svelte and the mocks run as usual.
  vi.useFakeTimers({toFake: ["setTimeout", "clearTimeout"]});
  return {...view, input};
}

describe("ClusterSettings", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    globalLoading = undefined;
    stored = {displayName: "Prod", savedFilters, columnPrefs, realtime: {loading: {metadataFirst: true}}};
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("says when a context of the same name in another kubeconfig is hidden", async () => {
    vi.mocked(GetClusterInfo).mockResolvedValueOnce({
      context: {name: "prod", cluster: "c", user: "u", namespace: "default", status: 0, sourcePath: "/kube/a.yaml", isDefault: false},
      serverUrl: "https://prod.invalid",
      metricsServer: "unknown",
      prometheusUrl: "",
      prometheusSource: "",
    });
    render(ClusterSettings, {ctxName: "prod"});
    expect(await screen.findByText("A context with the same name in /kube/b.yaml is hidden by this file.")).toBeTruthy();
  });

  it("shows a user taken from another kubeconfig file", async () => {
    vi.mocked(GetClusterInfo).mockResolvedValueOnce({
      context: {
        name: "prod", cluster: "c", user: "u", namespace: "default", status: 0,
        sourcePath: "/kube/contexts.yaml", isDefault: true, userSourcePath: "/kube/users.yaml",
      },
      serverUrl: "https://prod.invalid",
      metricsServer: "unknown",
      prometheusUrl: "",
      prometheusSource: "",
    });
    render(ClusterSettings, {ctxName: "prod"});
    expect(await screen.findByText('User "u" from /kube/users.yaml')).toBeTruthy();
  });

  it("debounces typing and sends only the changed field", async () => {
    const {input} = await renderLoaded();
    await fireEvent.input(input, {target: {value: "Prod-"}});
    await vi.advanceTimersByTimeAsync(300);
    await fireEvent.input(input, {target: {value: "Prod-e"}});
    await vi.advanceTimersByTimeAsync(300);
    await fireEvent.input(input, {target: {value: "Prod-eu"}});
    await vi.advanceTimersByTimeAsync(300);
    expect(UpdateClusterSettings).not.toHaveBeenCalled();

    await vi.advanceTimersByTimeAsync(500);
    await vi.waitFor(() => expect(patches()).toEqual([{displayName: "Prod-eu"}]));
    expect(GetClusterPrefs).toHaveBeenCalledTimes(1);
  });

  it("sends nothing when typing ends where it started", async () => {
    const {input} = await renderLoaded();
    await fireEvent.input(input, {target: {value: "Pro"}});
    await fireEvent.input(input, {target: {value: "Prod"}});
    await vi.advanceTimersByTimeAsync(1000);
    await fireEvent.blur(input);
    await vi.advanceTimersByTimeAsync(0);
    expect(UpdateClusterSettings).not.toHaveBeenCalled();
  });

  it("saves a pending name on blur, once", async () => {
    const {input} = await renderLoaded();
    await fireEvent.input(input, {target: {value: "Production"}});
    await fireEvent.blur(input);
    await vi.waitFor(() => expect(patches()).toEqual([{displayName: "Production"}]));
    await vi.advanceTimersByTimeAsync(1000);
    expect(UpdateClusterSettings).toHaveBeenCalledTimes(1);
  });

  it("saves a pending name when leaving the page", async () => {
    const {input, unmount} = await renderLoaded();
    await fireEvent.input(input, {target: {value: ""}});
    unmount();
    await vi.waitFor(() => expect(patches()).toEqual([{displayName: ""}]));
  });

  it("debounces the Prometheus URL and saves it on blur", async () => {
    await renderLoaded();
    const url = screen.getByLabelText(PROMETHEUS_LABEL) as HTMLInputElement;
    await fireEvent.input(url, {target: {value: "http://prom"}});
    expect(UpdateClusterSettings).not.toHaveBeenCalled();
    await fireEvent.blur(url);
    await vi.waitFor(() => expect(patches()).toEqual([{prometheusUrl: "http://prom"}]));
  });

  it("shows inherit as the first choice and sends only the loading field it changes", async () => {
    stored = {displayName: "Prod", savedFilters};
    globalLoading = {metadataFirst: true, fullSweep: "onDemand"};
    render(ClusterSettings, {ctxName: "prod"});
    const inheritFirst = (await screen.findByRole("radio", {name: "Inherit (On)"})) as HTMLInputElement;
    expect(inheritFirst.checked).toBe(true);
    const group = screen.getByRole("radiogroup", {name: "Metadata first"});
    expect((group.querySelector("input") as HTMLInputElement).value).toBe("inherit");
    await screen.findByDisplayValue("Prod");

    await fireEvent.click(screen.getByRole("radio", {name: "Off"}));
    await waitFor(() => expect(patches()).toEqual([{metadataFirst: false}]));
    await fireEvent.click(screen.getByRole("radio", {name: "Auto"}));
    await waitFor(() => expect(patches().at(-1)).toEqual({fullSweep: "auto"}));
    await fireEvent.click(screen.getByRole("radio", {name: "Inherit (On demand)"}));
    await waitFor(() => expect(patches().at(-1)).toEqual({fullSweep: null}));
    await fireEvent.click(screen.getByRole("radio", {name: "Inherit (On)"}));
    await waitFor(() => expect(patches().at(-1)).toEqual({metadataFirst: null}));
    expect(patches()).toHaveLength(4);
    expect(GetClusterPrefs).toHaveBeenCalledTimes(1);
  });

  it("sends a pending name with a choice made before the debounce ends", async () => {
    const {input} = await renderLoaded();
    await fireEvent.input(input, {target: {value: "Production"}});
    await fireEvent.click(screen.getByRole("radio", {name: "Off"}));
    await vi.waitFor(() => expect(patches()).toEqual([{displayName: "Production", metadataFirst: false}]));
    await vi.advanceTimersByTimeAsync(1000);
    expect(UpdateClusterSettings).toHaveBeenCalledTimes(1);
  });

  it("shows a failed save and puts the controls back to the stored value", async () => {
    const error = vi.spyOn(notificationStore, "error");
    UpdateClusterSettings.mockRejectedValueOnce(new ConnectError("config directory is read-only", Code.Internal));
    await renderLoaded();

    await fireEvent.click(screen.getByRole("radio", {name: "Off"}));
    await vi.waitFor(() => expect(error).toHaveBeenCalledWith("Failed to save cluster settings", "config directory is read-only"));
    await vi.waitFor(() => expect((screen.getByRole("radio", {name: "On"}) as HTMLInputElement).checked).toBe(true));
    expect((screen.getByRole("radio", {name: "Off"}) as HTMLInputElement).checked).toBe(false);

    // The failed change is not sent again with the next one.
    await fireEvent.click(screen.getByRole("radio", {name: "Auto"}));
    await vi.waitFor(() => expect(patches().at(-1)).toEqual({fullSweep: "auto"}));
  });

  it("puts a name that failed to save back to the stored one", async () => {
    const error = vi.spyOn(notificationStore, "error");
    UpdateClusterSettings.mockRejectedValueOnce(new ConnectError("disk full", Code.Internal));
    const {input} = await renderLoaded();

    await fireEvent.input(input, {target: {value: "Production"}});
    await fireEvent.blur(input);
    await vi.waitFor(() => expect(error).toHaveBeenCalledWith("Failed to save cluster settings", "disk full"));
    await vi.waitFor(() => expect(input.value).toBe("Prod"));
  });
});
