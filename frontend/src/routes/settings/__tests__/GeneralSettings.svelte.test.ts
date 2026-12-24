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

let config: Record<string, unknown> = {};
const SetRealtimeLoading = vi.fn().mockResolvedValue(undefined);
const SetStartupBehavior = vi.hoisted(() => vi.fn());

vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
  GetConfig: async () => config,
  SetTheme: vi.fn(),
  SetFontSize: vi.fn(),
  SetStartupBehavior,
  SetTerminalWebGL: vi.fn(),
  SetVolumeBrowser: vi.fn(),
  SetRealtimeLoading: (...args: unknown[]) => SetRealtimeLoading(...args),
}));

const ShowLogFile = vi.hoisted(() => vi.fn());

vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", async (original) => ({
  ...(await original<object>()),
  GetCapabilities: vi.fn(() => new Promise(() => undefined)),
  ShowLogFile,
}));

import {Code, ConnectError} from "@connectrpc/connect";
import {notificationStore} from "$lib/stores/notification.svelte";
import GeneralSettings from "../GeneralSettings.svelte";
import {clusterStore, type KubeContext} from "$lib/stores/cluster.svelte";
import {capabilitiesStore} from "$lib/stores/capabilities.svelte";

describe("GeneralSettings list loading", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    config = {};
  });

  it("defaults to metadata first off and the full sweep always", async () => {
    render(GeneralSettings);
    const box = (await screen.findByRole("checkbox", {name: "Metadata first"})) as HTMLInputElement;
    expect(box.checked).toBe(false);
    expect((screen.getByRole("radio", {name: "Always"}) as HTMLInputElement).checked).toBe(true);
  });

  it("seeds the controls from realtime.loading and saves both fields on a change", async () => {
    config = {realtime: {loading: {metadataFirst: true, fullSweep: "onDemand"}}};
    render(GeneralSettings);
    await waitFor(() => expect((screen.getByRole("checkbox", {name: "Metadata first"}) as HTMLInputElement).checked).toBe(true));
    expect((screen.getByRole("radio", {name: "On demand"}) as HTMLInputElement).checked).toBe(true);

    await fireEvent.click(screen.getByRole("radio", {name: "Auto"}));
    expect(SetRealtimeLoading).toHaveBeenLastCalledWith({metadataFirst: true, fullSweep: "auto"});
    await fireEvent.click(screen.getByRole("checkbox", {name: "Metadata first"}));
    expect(SetRealtimeLoading).toHaveBeenLastCalledWith({metadataFirst: false, fullSweep: "auto"});
  });

  it("shows a failed save and puts the controls back to the stored value", async () => {
    config = {realtime: {loading: {metadataFirst: true, fullSweep: "always"}}};
    const error = vi.spyOn(notificationStore, "error");
    SetRealtimeLoading.mockRejectedValueOnce(new ConnectError("config directory is read-only", Code.Internal));
    render(GeneralSettings);
    await waitFor(() => expect((screen.getByRole("checkbox", {name: "Metadata first"}) as HTMLInputElement).checked).toBe(true));

    await fireEvent.click(screen.getByRole("radio", {name: "Auto"}));
    await waitFor(() => expect(error).toHaveBeenCalledWith("Failed to save list loading settings", "config directory is read-only"));
    await waitFor(() => expect((screen.getByRole("radio", {name: "Always"}) as HTMLInputElement).checked).toBe(true));
    expect((screen.getByRole("radio", {name: "Auto"}) as HTMLInputElement).checked).toBe(false);
    expect((screen.getByRole("checkbox", {name: "Metadata first"}) as HTMLInputElement).checked).toBe(true);
  });
});

describe("GeneralSettings font size", () => {
  const slider = () => screen.getByRole("slider") as HTMLInputElement;

  afterEach(() => {
    document.documentElement.style.removeProperty("font-size");
  });

  it("is what the page has while none is set", async () => {
    config = {startupBehavior: "chooser"};
    document.documentElement.style.setProperty("font-size", "18px");
    render(GeneralSettings);
    await waitFor(() => expect((screen.getByRole("radio", {name: "Show cluster chooser"}) as HTMLInputElement).checked).toBe(true));
    expect(slider().value).toBe("18");
    expect(screen.getByText("18px")).toBeTruthy();
  });

  it("is the one that is set", async () => {
    config = {fontSize: 12};
    render(GeneralSettings);
    await waitFor(() => expect(slider().value).toBe("12"));
  });
});

describe("GeneralSettings startup cluster", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    clusterStore.contexts = [
      {id: "ka", name: "prod", displayName: "prod · a.yaml"},
      {id: "kb", name: "prod", displayName: "prod · b.yaml"},
      {id: "kd", name: "dev", displayName: "dev"},
    ] as unknown as KubeContext[];
  });

  afterEach(() => {
    clusterStore.contexts = [];
  });

  it("picks a listed context and stores its id", async () => {
    config = {startupBehavior: "specific", startupCluster: "kd"};
    render(GeneralSettings);
    expect(await screen.findByText("dev")).toBeTruthy();
    await fireEvent.click(screen.getByRole("combobox"));
    const option = await screen.findByRole("option", {name: "prod · b.yaml"});
    await fireEvent.pointerDown(option);
    await fireEvent.pointerUp(option);
    expect(SetStartupBehavior).toHaveBeenLastCalledWith("specific", "kb");
  });

  it("shows a name typed before ids as its context when one has it, and never shows an id", async () => {
    config = {startupBehavior: "specific", startupCluster: "dev"};
    const {unmount} = render(GeneralSettings);
    expect(await screen.findByText("dev")).toBeTruthy();
    unmount();

    config = {startupBehavior: "specific", startupCluster: "kgone"};
    const view = render(GeneralSettings);
    expect(await screen.findByText("A cluster that is not listed now")).toBeTruthy();
    expect(view.container.textContent).not.toContain("kgone");
  });

  it("says a stored name that two listed contexts share is ambiguous", async () => {
    config = {startupBehavior: "specific", startupCluster: "prod"};
    render(GeneralSettings);
    expect(await screen.findByText("Several clusters are called “prod”: pick one")).toBeTruthy();
  });

  it("says that port-forwards connect their clusters in any case, where there are any", async () => {
    const note = /Clusters with a port-forward that you left running are connected too/;
    const {unmount} = render(GeneralSettings);
    await screen.findByText("Startup Behavior");
    expect(screen.queryByText(note)).toBeNull();
    unmount();
    capabilitiesStore.portForwarding = true;
    render(GeneralSettings);
    expect(await screen.findByText(note)).toBeTruthy();
    capabilitiesStore.portForwarding = false;
  });
});

describe("GeneralSettings log file", () => {
  const writeText = vi.fn().mockResolvedValue(undefined);

  beforeEach(() => {
    vi.clearAllMocks();
    config = {};
    Object.defineProperty(navigator, "clipboard", {value: {writeText}, configurable: true});
  });

  afterEach(() => {
    capabilitiesStore.logFile = "";
    vi.restoreAllMocks();
  });

  it("is not offered where klados writes none", () => {
    render(GeneralSettings);
    expect(screen.queryByText("Log File")).toBeNull();
  });

  it("has its path, to copy, and a button that opens its folder", async () => {
    capabilitiesStore.logFile = "/home/me/.local/state/klados/klados.log";
    const error = vi.spyOn(notificationStore, "error").mockImplementation(() => undefined as never);
    render(GeneralSettings);
    expect(screen.getByText("/home/me/.local/state/klados/klados.log")).toBeTruthy();

    await fireEvent.click(screen.getByRole("button", {name: "Copy path"}));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith("/home/me/.local/state/klados/klados.log"));

    ShowLogFile.mockRejectedValue(new ConnectError("xdg-open: not found", Code.Unknown));
    await fireEvent.click(screen.getByRole("button", {name: "Open folder"}));
    await waitFor(() => expect(error).toHaveBeenCalledWith("Could not open the folder", "xdg-open: not found"));
  });
});
