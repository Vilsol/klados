import {describe, it, expect, vi, beforeEach, afterEach} from "vitest";
import {render, screen, fireEvent, waitFor} from "@testing-library/svelte";


let stored: Record<string, unknown> = {};
const GetClusterPrefs = vi.fn(async () => JSON.parse(JSON.stringify(stored)));
const UpdateClusterSettings = vi.fn(async (_ctx: string, _patch: Record<string, unknown>) => undefined);
let globalLoading: Record<string, unknown> | undefined;
let resolved: Record<string, unknown> = {readOnly: false};
const push = vi.fn();
const router = vi.hoisted(() => ({querystring: ""}));
vi.mock("svelte-spa-router", () => ({push: (...args: unknown[]) => push(...args), router}));

// No SetClusterPrefs: the page must not replace the whole entry.
vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
  GetClusterPrefs: (...args: unknown[]) => GetClusterPrefs(...(args as [])),
  UpdateClusterSettings: (...args: unknown[]) => UpdateClusterSettings(...(args as [string, Record<string, unknown>])),
  GetConfig: async () => ({realtime: globalLoading ? {loading: globalLoading} : undefined}),
  GetResolvedPrefs: async () => resolved,
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/clusterservice.js", () => ({
  Disconnect: vi.fn(),
  GetClusterInfo: vi.fn().mockRejectedValue(new Error("not connected")),
  PreviewKubeconfigRemoval: vi.fn(async () => "Klados forgets lab. The file is kept: /kube/lab.yaml"),
  RemoveKubeconfigPath: vi.fn(),
}));
vi.mock("$lib/stores/cluster.svelte.js", () => {
  const contexts = [
    {id: "kprod", name: "prod", displayName: "prod · a.yaml"},
    {id: "kprod2", name: "prod", displayName: "prod · b.yaml"},
    {id: "klab", name: "lab", displayName: "lab", sourcePath: "/kube/lab.yaml", unverified: "kubeconfig"},
  ];
  const byId = (id: string) => contexts.find((c) => c.id === id);
  return {
    clusterStore: {
      issuesOpen: false,
      connectionProblem: {},
      showIssues() {
        this.issuesOpen = true;
        push("/");
      },
      loadContexts: vi.fn(),
      byId,
      label: (id: string) => byId(id)?.displayName ?? "Unlisted cluster",
      kubeconfigIssues: {
        errors: [
          {path: "/kube/a.yaml", context: "prod", error: 'user "u" is not defined in this file'},
          {path: "/kube/b.yaml", context: "prod", error: "the twin's own error"},
        ],
      },
    },
  };
});

import {Code, ConnectError} from "@connectrpc/connect";
import {GetClusterInfo, PreviewKubeconfigRemoval, RemoveKubeconfigPath} from "$api/github.com/Vilsol/klados/internal/services/clusterservice.js";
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

const shown = {displayName: "prod", serverVersion: "", provider: ""};

describe("ClusterSettings", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    globalLoading = undefined;
    resolved = {readOnly: false};
    stored = {displayName: "Prod", savedFilters, columnPrefs, realtime: {loading: {metadataFirst: true}}};
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("says when settings kept for the name make it read-only, and offers no switch that would do nothing", async () => {
    resolved = {readOnly: true, heldReadOnly: true};
    stored = {displayName: "Prod", readOnly: false};
    render(ClusterSettings, {ctxName: "kprod"});
    const note = await screen.findByTestId("held-read-only");
    expect(note.textContent).toContain('settings kept for "prod" from before context ids say so');
    const override = screen.getAllByRole("checkbox", {name: "Override global default"})[0] as HTMLInputElement;
    const own = screen.getByRole("checkbox", {name: "Enable read-only mode for this cluster"}) as HTMLInputElement;
    expect(override.disabled).toBe(true);
    expect(own.disabled).toBe(true);
    await fireEvent.click(screen.getByRole("button", {name: "Open kubeconfig problems"}));
    const {clusterStore} = await import("$lib/stores/cluster.svelte.js");
    expect(clusterStore.issuesOpen).toBe(true);
    expect(push).toHaveBeenCalledWith("/");
  });

  it("shows the own read-only switch when nothing else decides it", async () => {
    render(ClusterSettings, {ctxName: "kprod"});
    await screen.findByDisplayValue("Prod");
    await waitFor(() => expect(screen.queryByTestId("held-read-only")).toBeNull());
    expect((screen.getAllByRole("checkbox", {name: "Override global default"})[0] as HTMLInputElement).disabled).toBe(false);
  });

  it("names the cluster by its display name and shows its file's errors", async () => {
    vi.mocked(GetClusterInfo).mockResolvedValueOnce({
      context: {id: "kprod", name: "prod", cluster: "c", user: "u", namespace: "default", status: 0, sourcePath: "/kube/a.yaml", isDefault: false, ...shown},
      serverUrl: "https://prod.invalid",
      metricsServer: "unknown",
      prometheusUrl: "",
      prometheusSource: "",
    });
    render(ClusterSettings, {ctxName: "kprod"});
    expect(await screen.findByText('user "u" is not defined in this file')).toBeTruthy();
    expect(screen.getByRole("heading", {name: "Cluster: prod · a.yaml"})).toBeTruthy();
    expect(document.body.textContent).not.toContain("kprod");
    expect(screen.queryByText("the twin's own error")).toBeNull();
    expect(GetClusterInfo).toHaveBeenCalledWith("kprod");
  });

  it("shows a twin only the errors of its own file", async () => {
    vi.mocked(GetClusterInfo).mockResolvedValueOnce({
      context: {id: "kprod2", name: "prod", cluster: "c", user: "u", namespace: "default", status: 0, sourcePath: "/kube/b.yaml", isDefault: false, ...shown},
      serverUrl: "https://prod.invalid",
      metricsServer: "unknown",
      prometheusUrl: "",
      prometheusSource: "",
    });
    render(ClusterSettings, {ctxName: "kprod2"});
    expect(await screen.findByText("the twin's own error")).toBeTruthy();
    expect(screen.queryByText('user "u" is not defined in this file')).toBeNull();
  });

  it("marks the page loaded only once the context's settings arrived", async () => {
    let answer: (v: unknown) => void = () => {};
    GetClusterPrefs.mockImplementationOnce(() => new Promise((r) => (answer = r)));
    const {container} = render(ClusterSettings, {ctxName: "kprod"});
    const root = () => container.querySelector("[data-settings-loaded]") as HTMLElement;
    expect(root().dataset.settingsLoaded).toBe("false");
    answer({displayName: "Prod"});
    await waitFor(() => expect(root().dataset.settingsLoaded).toBe("true"));
  });

  it("shows a failed load of a context that left the list instead of a blank page", async () => {
    GetClusterPrefs.mockRejectedValueOnce(new ConnectError('context "kgone" is not loaded', Code.NotFound));
    const error = vi.spyOn(notificationStore, "error");
    render(ClusterSettings, {ctxName: "kgone"});
    await waitFor(() => expect(error).toHaveBeenCalledWith("Failed to load cluster settings", "This cluster is no longer in your kubeconfig files"));
    expect(screen.getByRole("heading", {name: "Cluster: Unlisted cluster"})).toBeTruthy();
  });

  describe("Forget cluster", () => {
    const open = async (id: string) => {
      vi.mocked(GetClusterInfo).mockResolvedValueOnce({
        context: {id, name: "lab", cluster: "c", user: "u", namespace: "default", status: 0, sourcePath: "/kube/lab.yaml", isDefault: false, ...shown},
        serverUrl: "https://lab.invalid",
        metricsServer: "unknown",
        prometheusUrl: "",
        prometheusSource: "",
      });
      render(ClusterSettings, {ctxName: id});
      await fireEvent.click(await screen.findByRole("button", {name: "Forget cluster"}));
      await screen.findByText("Klados forgets lab. The file is kept: /kube/lab.yaml");
      expect(PreviewKubeconfigRemoval).toHaveBeenCalledWith("/kube/lab.yaml");
      expect(RemoveKubeconfigPath).not.toHaveBeenCalled();
      await fireEvent.click(screen.getByRole("button", {name: "Forget"}));
      await waitFor(() => expect(RemoveKubeconfigPath).toHaveBeenCalledWith("/kube/lab.yaml"));
    };

    it("says what becomes of the file, and leaves the page of a cluster that is gone", async () => {
      const error = vi.spyOn(notificationStore, "error");
      await open("kgone");
      await waitFor(() => expect(push).toHaveBeenCalledWith("/"));
      expect(error).not.toHaveBeenCalled();
    });

    it("tells of a copy that could not be deleted, and leaves the page all the same", async () => {
      const error = vi.spyOn(notificationStore, "error");
      vi.mocked(RemoveKubeconfigPath).mockRejectedValueOnce(new ConnectError("The kubeconfig is forgotten, but: remove /kube/lab.yaml: permission denied", Code.Unknown));
      await open("kgone");
      await waitFor(() => expect(push).toHaveBeenCalledWith("/"));
      expect(error).toHaveBeenCalledWith("Forget cluster", "The kubeconfig is forgotten, but: remove /kube/lab.yaml: permission denied");
    });

    it("stays on the page of a cluster that was not forgotten, and says why", async () => {
      const error = vi.spyOn(notificationStore, "error");
      vi.mocked(RemoveKubeconfigPath).mockRejectedValueOnce(new ConnectError("config.json cannot be written", Code.Unknown));
      await open("klab");
      await waitFor(() => expect(error).toHaveBeenCalledWith("Forget cluster", "config.json cannot be written"));
      const {clusterStore} = await import("$lib/stores/cluster.svelte.js");
      await waitFor(() => expect(clusterStore.loadContexts).toHaveBeenCalled());
      expect(push).not.toHaveBeenCalled();
    });
  });

  it("shows a user taken from another kubeconfig file", async () => {
    vi.mocked(GetClusterInfo).mockResolvedValueOnce({
      context: {
        ...shown, id: "kprod", name: "prod", cluster: "c", user: "u", namespace: "default", status: 0,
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

  it.each([["tls", 1], ["", 0]])("begins at TLS verification when it is asked for (%s)", async (query, times) => {
    const into = vi.fn();
    Element.prototype.scrollIntoView = into;
    router.querystring = query;
    await renderLoaded();
    expect(into).toHaveBeenCalledTimes(times);
    if (times) {
      expect(into.mock.contexts[0]).toBe(screen.getByTestId("tls-verification"));
    }
    router.querystring = "";
  });

  it("skips TLS verification for this cluster alone, and says what that means", async () => {
    await renderLoaded();
    const box = screen.getByRole("checkbox", {name: "Skip TLS verification for this cluster"}) as HTMLInputElement;
    expect(box.checked).toBe(false);
    expect(screen.getByTestId("tls-verification").textContent).toContain("whoever is between klados and this cluster can read and change everything");
    await fireEvent.click(box);
    await vi.waitFor(() => expect(patches()).toEqual([{insecureSkipTLSVerify: true}]));
    await fireEvent.click(box);
    await vi.waitFor(() => expect(patches().at(-1)).toEqual({insecureSkipTLSVerify: false}));
  });

  it("says where it comes from when the kubeconfig skips it, and offers no switch", async () => {
    render(ClusterSettings, {ctxName: "klab"});
    const box = (await screen.findByRole("checkbox", {name: "Skip TLS verification for this cluster"})) as HTMLInputElement;
    expect(box.checked).toBe(true);
    expect(box.disabled).toBe(true);
    expect(screen.getByTestId("tls-verification").textContent).toContain("insecure-skip-tls-verify in /kube/lab.yaml");
    expect(document.querySelector("[data-unverified]")?.textContent).toBe("unverified");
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
