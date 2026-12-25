import {describe, it, expect, vi, beforeEach} from "vitest";
import {render, screen, waitFor, fireEvent} from "@testing-library/svelte";
import {Events} from "@wailsio/runtime";

const {consent, mockInstallPlugin, mockListPlugins, mockSaveRegistryCredentials, mockAddInsecureRegistry, mockBrowsePluginFile} = vi.hoisted(() => ({
  consent: {
    ReviewPlugin: vi.fn(),
    AgreeToPlugin: vi.fn(),
    DeclinePlugin: vi.fn().mockResolvedValue(undefined),
    TrustPluginComponents: vi.fn().mockResolvedValue(undefined),
    DevelopPlugin: vi.fn().mockResolvedValue(undefined),
  },
  mockInstallPlugin: vi.fn(),
  mockListPlugins: vi.fn().mockResolvedValue([]),
  mockSaveRegistryCredentials: vi.fn().mockResolvedValue(undefined),
  mockAddInsecureRegistry: vi.fn().mockResolvedValue(undefined),
  mockBrowsePluginFile: vi.fn().mockResolvedValue(null),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/pluginservice.js", () => ({
  ...consent,
  InstallPlugin: mockInstallPlugin,
  ListPlugins: mockListPlugins,
  SaveRegistryCredentials: mockSaveRegistryCredentials,
  AddInsecureRegistry: mockAddInsecureRegistry,
  EnablePlugin: vi.fn().mockResolvedValue(undefined),
  DisablePlugin: vi.fn().mockResolvedValue(undefined),
  ReloadPluginManual: vi.fn().mockResolvedValue(undefined),
  UninstallPlugin: vi.fn().mockResolvedValue(undefined),
  GetPluginDescriptors: vi.fn().mockResolvedValue([]),
  GetPluginSidebarEntries: vi.fn().mockResolvedValue([]),
  GetPluginDetailTabs: vi.fn().mockResolvedValue([]),
  GetPluginCommands: vi.fn().mockResolvedValue([]),
}));

vi.mock("$lib/stores/capabilities.svelte.js", () => ({
  capabilitiesStore: {nativeDialogs: true, osWindows: true, portForwarding: true, mode: "desktop", loaded: true},
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", () => ({
  BrowsePluginFile: mockBrowsePluginFile,
  GetCapabilities: vi.fn().mockResolvedValue({nativeDialogs: true, osWindows: true, portForwarding: true, mode: "desktop"}),
}));

import PluginManagement from "../../routes/PluginManagement.svelte";

describe("PluginManagement — registry install", () => {
  beforeEach(() => {
    mockInstallPlugin.mockReset();
    mockListPlugins.mockResolvedValue([]);
    mockSaveRegistryCredentials.mockResolvedValue(undefined);
    mockAddInsecureRegistry.mockResolvedValue(undefined);
  });

  it("renders registry input and install button", () => {
    render(PluginManagement);

    expect(screen.getByPlaceholderText("ghcr.io/owner/plugin:v1")).toBeTruthy();
    expect(screen.getByText("Install")).toBeTruthy();
  });

  it("happy path: InstallPlugin resolves and plugins reload", async () => {
    mockInstallPlugin.mockResolvedValue({installed: {name: "plugin", version: "1.0.0"}});
    render(PluginManagement);

    const input = screen.getByPlaceholderText("ghcr.io/owner/plugin:v1");
    await fireEvent.input(input, {target: {value: "ghcr.io/owner/plugin:v1"}});

    const btn = screen.getByText("Install");
    await fireEvent.click(btn);

    await waitFor(() => expect(mockInstallPlugin).toHaveBeenCalledWith("oci://ghcr.io/owner/plugin:v1"));
    await waitFor(() => expect(mockListPlugins).toHaveBeenCalled());
  });

  it("shows the plugins of the newest answer", async () => {
    const plugin = (status: string) => [{name: "p", displayName: "P", version: "1.0.0", status}];
    let answer: (list: unknown[]) => void = () => {};
    mockListPlugins.mockReturnValueOnce(new Promise((r) => (answer = r)));
    vi.mocked(Events.On).mockClear();
    render(PluginManagement);
    mockListPlugins.mockResolvedValue(plugin("active"));
    for (const [topic, loaded] of vi.mocked(Events.On).mock.calls) {
      if (topic === "plugins:loaded") {
        (loaded as () => void)();
      }
    }
    await screen.findByText("active");
    answer(plugin("disabled"));
    await new Promise((r) => setTimeout(r));
    expect(screen.queryByText("disabled")).toBeNull();
    expect(screen.getByText("active")).toBeTruthy();
  });

  it("reads the plugins again when the connection to the server was gone", async () => {
    mockListPlugins.mockResolvedValueOnce([]);
    vi.mocked(Events.On).mockClear();
    render(PluginManagement);
    mockListPlugins.mockResolvedValue([{name: "p", displayName: "P", version: "1.0.0", status: "active"}]);
    for (const [topic, open] of vi.mocked(Events.On).mock.calls) {
      if (topic === "events:open") {
        (open as () => void)();
      }
    }
    await screen.findByText("active");
  });

  it("normalises bare ref by prepending oci://", async () => {
    mockInstallPlugin.mockResolvedValue({installed: {name: "plugin", version: "1.0.0"}});
    render(PluginManagement);

    const input = screen.getByPlaceholderText("ghcr.io/owner/plugin:v1");
    await fireEvent.input(input, {target: {value: "ghcr.io/foo/bar:v1"}});
    await fireEvent.click(screen.getByText("Install"));

    await waitFor(() => expect(mockInstallPlugin).toHaveBeenCalledWith("oci://ghcr.io/foo/bar:v1"));
  });

  it("shows auth form with pre-filled host when authentication required", async () => {
    mockInstallPlugin.mockRejectedValue(new Error("authentication required"));
    render(PluginManagement);

    const input = screen.getByPlaceholderText("ghcr.io/owner/plugin:v1");
    await fireEvent.input(input, {target: {value: "ghcr.io/owner/plugin:v1"}});
    await fireEvent.click(screen.getByText("Install"));

    await waitFor(() => expect(screen.getByText("Save & Retry")).toBeTruthy());
    expect(screen.getByText("ghcr.io")).toBeTruthy();
  });

  it("submitCredentials calls SaveRegistryCredentials then retries InstallPlugin", async () => {
    mockInstallPlugin.mockRejectedValueOnce(new Error("authentication required")).mockResolvedValueOnce({installed: {name: "plugin", version: "1.0.0"}});
    render(PluginManagement);

    const input = screen.getByPlaceholderText("ghcr.io/owner/plugin:v1");
    await fireEvent.input(input, {target: {value: "ghcr.io/owner/plugin:v1"}});
    await fireEvent.click(screen.getByText("Install"));
    await waitFor(() => expect(screen.getByText("Save & Retry")).toBeTruthy());

    const userInput = screen.getByPlaceholderText("Username");
    const passInput = screen.getByPlaceholderText("Password or token");
    await fireEvent.input(userInput, {target: {value: "myuser"}});
    await fireEvent.input(passInput, {target: {value: "mytoken"}});

    await fireEvent.click(screen.getByText("Save & Retry"));

    await waitFor(() => expect(mockSaveRegistryCredentials).toHaveBeenCalledWith("ghcr.io", "myuser", "mytoken"));
    expect(mockInstallPlugin).toHaveBeenCalledTimes(2);
    expect(mockInstallPlugin).toHaveBeenLastCalledWith("oci://ghcr.io/owner/plugin:v1");
  });

  it("calls AddInsecureRegistry when insecure checkbox is checked", async () => {
    mockInstallPlugin.mockRejectedValueOnce(new Error("authentication required")).mockResolvedValueOnce({installed: {name: "plugin", version: "1.0.0"}});
    render(PluginManagement);

    const input = screen.getByPlaceholderText("ghcr.io/owner/plugin:v1");
    await fireEvent.input(input, {target: {value: "ghcr.io/owner/plugin:v1"}});
    await fireEvent.click(screen.getByText("Install"));
    await waitFor(() => expect(screen.getByText("Save & Retry")).toBeTruthy());

    const checkbox = screen.getByRole("checkbox");
    await fireEvent.click(checkbox);
    await fireEvent.click(screen.getByText("Save & Retry"));

    await waitFor(() => expect(mockAddInsecureRegistry).toHaveBeenCalledWith("ghcr.io"));
  });

  it("shows error message when credentials are rejected on retry", async () => {
    mockInstallPlugin.mockRejectedValue(new Error("authentication required"));
    render(PluginManagement);

    const input = screen.getByPlaceholderText("ghcr.io/owner/plugin:v1");
    await fireEvent.input(input, {target: {value: "ghcr.io/owner/plugin:v1"}});
    await fireEvent.click(screen.getByText("Install"));
    await waitFor(() => expect(screen.getByText("Save & Retry")).toBeTruthy());

    await fireEvent.click(screen.getByText("Save & Retry"));

    await waitFor(() => expect(screen.getByText("Credentials rejected — verify and try again")).toBeTruthy());
    expect(screen.getByText("Save & Retry")).toBeTruthy();
  });
});

describe("PluginManagement — failed plugins", () => {
  const abi =
    "plugin ABI mismatch: built for an older plugin ABI (version 1), which this klados cannot run, so the plugin is switched off. Rebuild it with the current klados plugin SDK (ABI 2) and reinstall it, or install a release of it built for ABI 2; then reload it here";

  it("says up front that a plugin is switched off and shows its message", async () => {
    mockListPlugins.mockResolvedValue([
      {name: "node-annotator", version: "0.1.0", displayName: "Node Annotator", status: "errored", error: abi},
      {name: "broken", version: "", displayName: "", status: "errored", error: "invalid manifest.json: at /extensions/listColumns/0: missing property 'gvr'"},
      {name: "hello-plugin", version: "0.1.0", displayName: "Hello", status: "active"},
    ]);
    render(PluginManagement);

    await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("2 plugins are switched off"));
    expect(screen.getByText(abi)).toBeTruthy();
    expect(screen.getByText(/missing property 'gvr'/)).toBeTruthy();
    expect(screen.queryByText("v")).toBeNull();
  });

  it("shows no alert when every plugin loaded", async () => {
    mockListPlugins.mockResolvedValue([{name: "hello-plugin", version: "0.1.0", displayName: "Hello", status: "active"}]);
    render(PluginManagement);
    await waitFor(() => expect(screen.getByText("Hello")).toBeTruthy());
    expect(screen.queryByRole("alert")).toBeNull();
  });
});

describe("PluginManagement — consent", () => {
  const question = {
    id: "q1",
    kind: "upgrade",
    name: "cm",
    displayName: "Cert UI",
    version: "2.0.0",
    from: "1.0.0",
    reasons: ["It asks for more than you agreed to."],
    scope: "On every cluster:",
    grants: [
      {text: "Reads secrets, with the passwords and keys in them", level: "danger", keys: ["core.v1.secrets:get"], new: true},
      {text: "Reads pods", level: "read", keys: ["core.v1.pods:get", "core.v1.pods:list"], unused: ["core.v1.pods:list"]},
    ],
    components: {count: 1, trusted: false, text: "It can do all that you can do in klados."},
  };

  beforeEach(() => {
    vi.clearAllMocks();
    mockListPlugins.mockResolvedValue([{name: "cm", version: "1.0.0", displayName: "Cert UI", status: "active", confirmed: false}]);
    mockInstallPlugin.mockResolvedValue({question});
  });

  async function install() {
    render(PluginManagement);
    await fireEvent.input(screen.getByPlaceholderText("ghcr.io/owner/plugin:v1"), {target: {value: "ghcr.io/o/cm:v2"}});
    await fireEvent.click(screen.getByText("Install"));
    return screen.findByRole("dialog", {name: "Upgrade the plugin cm from 1.0.0 to 2.0.0?"});
  }

  it("asks with klados' words, the focus on Cancel and the JavaScript off", async () => {
    const dialog = await install();
    expect(dialog.textContent).toContain("It asks for more than you agreed to.");
    expect(dialog.querySelector('[data-grant="danger"]')?.textContent).toContain("Reads secrets, with the passwords and keys in them");
    expect(dialog.querySelector('[data-grant="danger"]')?.textContent).toContain("New");
    expect(dialog.querySelector('[data-grant="read"]')?.textContent).not.toContain("New");
    expect(dialog.textContent).toContain("Nothing in the plugin uses list.");
    expect((screen.getByRole("checkbox", {name: /Trust its JavaScript/}) as HTMLInputElement).checked).toBe(false);
    await waitFor(() => expect(document.activeElement?.textContent?.trim()).toBe("Cancel"));

    await fireEvent.click(screen.getByRole("button", {name: "Cancel"}));
    await waitFor(() => expect(consent.DeclinePlugin).toHaveBeenCalledWith("q1"));
    expect(consent.AgreeToPlugin).not.toHaveBeenCalled();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  /** A yes, once klados takes one. */
  async function agree(name: string) {
    const yes = await screen.findByRole("button", {name});
    await waitFor(() => expect(yes.getAttribute("aria-disabled")).toBeNull());
    await fireEvent.click(yes);
  }

  it("takes no yes that nobody can have read, nor one from a held key", async () => {
    consent.AgreeToPlugin.mockResolvedValue({installed: {name: "cm", version: "2.0.0", from: "1.0.0"}});
    await install();
    const yes = screen.getByRole("button", {name: "Agree and upgrade"});
    await fireEvent.click(yes);
    expect(consent.AgreeToPlugin).not.toHaveBeenCalled();
    await waitFor(() => expect(yes.getAttribute("aria-disabled")).toBeNull());
    expect(await fireEvent.keyDown(yes, {key: "Enter", repeat: true})).toBe(false);
    expect(await fireEvent.keyDown(yes, {key: "Enter"})).toBe(true);
    await fireEvent.click(yes);
    expect(consent.AgreeToPlugin).toHaveBeenCalledTimes(1);
  });

  it("agrees, and asks again when klados does", async () => {
    consent.AgreeToPlugin.mockResolvedValueOnce({question: {...question, id: "q2", kind: "downgrade", from: "3.0.0"}});
    consent.AgreeToPlugin.mockResolvedValueOnce({installed: {name: "cm", version: "2.0.0", from: "3.0.0"}});
    await install();
    await agree("Agree and upgrade");
    expect(consent.AgreeToPlugin).toHaveBeenLastCalledWith("q1", false);
    await screen.findByRole("dialog", {name: "Replace the plugin cm 3.0.0 with 2.0.0?"});
    await fireEvent.click(screen.getByRole("checkbox", {name: /Trust its JavaScript/}));
    await fireEvent.click(screen.getByRole("button", {name: "Agree and replace"}));
    expect(consent.AgreeToPlugin).toHaveBeenCalledTimes(1); // it is another question
    await agree("Agree and replace");
    expect(consent.AgreeToPlugin).toHaveBeenLastCalledWith("q2", true);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("says what a plugin takes of klados' own", async () => {
    const line = "Leaves out for Certificate (cert-manager.io): the tab Conditions";
    mockListPlugins.mockResolvedValue([{name: "cm", version: "1.0.0", displayName: "Cert UI", status: "active", confirmed: true, leavesOut: [line]}]);
    render(PluginManagement);
    expect(await screen.findByText(line)).toBeTruthy();
  });

  it("offers to confirm what is there from before, and what waits", async () => {
    consent.ReviewPlugin.mockResolvedValue({question: {...question, kind: "review", from: undefined}});
    mockListPlugins.mockResolvedValue([
      {name: "cm", version: "1.0.0", displayName: "Cert UI", status: "active", confirmed: false, components: 1, componentsRun: true},
      {name: "new", version: "1.0.0", displayName: "New", status: "asks", confirmed: false, error: "Nobody has agreed yet to what it may do."},
      {name: "ok", version: "1.0.0", displayName: "Ok", status: "active", confirmed: true, components: 2, componentsRun: false},
    ]);
    render(PluginManagement);
    expect((await screen.findByRole("alert")).textContent).toContain("1 plugin is off until you agree");
    expect(screen.getAllByText("Not confirmed").length).toBe(1);
    expect(screen.getByText(/runs with full access to klados/)).toBeTruthy();
    expect(screen.getByText(/Its JavaScript is off\./)).toBeTruthy();
    const buttons = screen.getAllByRole("button", {name: "Look and agree…"});
    expect(buttons.length).toBe(2);
    await fireEvent.click(buttons[1]);
    expect(consent.ReviewPlugin).toHaveBeenCalledWith("new");
    await screen.findByRole("dialog", {name: "May the plugin cm 2.0.0 do this?"});
  });
});
