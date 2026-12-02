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

let config: Record<string, unknown> = {};
const SetRealtimeLoading = vi.fn().mockResolvedValue(undefined);

vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
  GetConfig: async () => config,
  SetTheme: vi.fn(),
  SetFontSize: vi.fn(),
  SetStartupBehavior: vi.fn(),
  SetTerminalWebGL: vi.fn(),
  SetVolumeBrowser: vi.fn(),
  SetNewListEngine: vi.fn().mockResolvedValue(undefined),
  SetRealtimeLoading: (...args: unknown[]) => SetRealtimeLoading(...args),
}));

import {Code, ConnectError} from "@connectrpc/connect";
import {notificationStore} from "$lib/stores/notification.svelte";
import GeneralSettings from "../GeneralSettings.svelte";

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

describe("GeneralSettings list engine", () => {
  it("is on by default and reads as the way back to the old engine", async () => {
    const {SetNewListEngine} = await import("$api/github.com/Vilsol/klados/internal/services/configservice.js");
    const {experiments} = await import("$lib/stores/experiments.svelte");
    render(GeneralSettings);
    const box = screen.getByRole("checkbox", {name: "New list engine"}) as HTMLInputElement;
    expect(box.checked).toBe(true);
    expect(screen.getByText("Turn off to use the old engine while it still exists.", {exact: false})).toBeTruthy();

    await fireEvent.click(box);
    expect(SetNewListEngine).toHaveBeenCalledWith(false);
    expect(experiments.newListEngine).toBe(false);

    await fireEvent.click(box);
    expect(SetNewListEngine).toHaveBeenLastCalledWith(true);
    expect(experiments.newListEngine).toBe(true);
  });
});
