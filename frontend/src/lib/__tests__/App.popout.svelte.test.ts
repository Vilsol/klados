import {describe, it, expect, vi, beforeEach, afterEach} from "vitest";
import {render, cleanup} from "@testing-library/svelte";
import {Code, ConnectError} from "@connectrpc/connect";
import {Events} from "@wailsio/runtime";
import {tick} from "svelte";

// A pop-out window shows one panel: it never restores the main window's
// session (GetSession) and never records its own over it (SaveUIState).

const api = vi.hoisted(() => ({
  GetSession: vi.fn(),
  SaveUIState: vi.fn(),
  LogFrontend: vi.fn().mockResolvedValue(undefined),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  ...api,
  GetCapabilities: vi.fn().mockResolvedValue({}),
}));
vi.mock("../../routes/routes", () => ({routes: {}}));
vi.mock("$lib/components/PanelWindow.svelte", async () => import("./stubs/EmptyStub.svelte"));
vi.mock("$lib/components/Layout.svelte", async () => import("./stubs/EmptyStub.svelte"));
vi.mock("$lib/components/ContextGate.svelte", async () => import("./stubs/EmptyStub.svelte"));
vi.mock("$lib/components/CommandPalette.svelte", async () => import("./stubs/EmptyStub.svelte"));
vi.mock("$lib/components/GlobalDialogs.svelte", async () => import("./stubs/EmptyStub.svelte"));
vi.mock("$lib/components/ShortcutHelpDialog.svelte", async () => import("./stubs/EmptyStub.svelte"));
vi.mock("$lib/components/OrphanCleanupToast.svelte", async () => import("./stubs/EmptyStub.svelte"));

import App from "../../App.svelte";
import {clusterStore} from "$lib/stores/cluster.svelte";
import {sessionStore} from "$lib/stores/session.svelte";
import {preferencesStore} from "$lib/stores/preferences.svelte";
import {descriptorRegistry} from "$lib/registry/index";
import {onShortcutAction} from "$lib/stores/shortcutActions";

const settle = async () => {
  for (let i = 0; i < 5; i++) {
    await tick();
    await Promise.resolve();
  }
};

describe("App session restore and save", () => {
  beforeEach(() => {
    api.GetSession.mockReset().mockResolvedValue({});
    api.SaveUIState.mockReset().mockResolvedValue(undefined);
    api.LogFrontend.mockReset().mockResolvedValue(undefined);
    vi.spyOn(clusterStore, "loadContexts").mockResolvedValue(undefined);
    vi.spyOn(preferencesStore, "load").mockResolvedValue(undefined);
    vi.spyOn(preferencesStore, "subscribe").mockImplementation(() => {});
    vi.spyOn(preferencesStore, "destroy").mockImplementation(() => {});
    vi.spyOn(descriptorRegistry, "load").mockResolvedValue(undefined);
    (clusterStore as unknown as {popout: boolean}).popout = false;
  });

  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    window.history.replaceState(null, "", "/");
    (clusterStore as unknown as {popout: boolean}).popout = false;
  });

  async function mountAndChangeSession(search: string) {
    window.history.replaceState(null, "", `/${search}`);
    render(App);
    await settle();
    sessionStore.toggleSidebar();
    await settle();
    // SaveUIState is debounced by 150ms.
    await new Promise((resolve) => setTimeout(resolve, 300));
  }

  it("a pop-out neither restores nor saves the session", async () => {
    await mountAndChangeSession("?panel=p1");
    expect(api.GetSession).not.toHaveBeenCalled();
    expect(api.SaveUIState).not.toHaveBeenCalled();
  });

  it("saves nothing over a session that could not be read", async () => {
    api.GetSession.mockRejectedValue(new Error("no answer"));
    await mountAndChangeSession("");
    expect(api.SaveUIState).not.toHaveBeenCalled();
  });

  it("has the keyboard before anything is loaded, and keeps what a key did", async () => {
    const press = (key: string) => window.dispatchEvent(new KeyboardEvent("keydown", {key, ctrlKey: true, cancelable: true, bubbles: true}));
    for (const saved of [false, true]) {
      let answer: (s: unknown) => void = () => {};
      api.GetSession.mockReturnValue(new Promise((resolve) => (answer = resolve)));
      sessionStore.restore(false);
      const {unmount} = render(App);
      await settle();
      expect(press("b")).toBe(false);
      expect(sessionStore.sidebarCollapsed).toBe(true);
      answer({sidebarCollapsed: saved});
      await settle();
      expect(sessionStore.sidebarCollapsed).toBe(!saved);
      unmount();
      expect(press("b"), "an app that is gone has no keys").toBe(true);
    }
  });

  it("focuses the search of the first list if it was asked for while the page was loading", async () => {
    const press = () => window.dispatchEvent(new KeyboardEvent("keydown", {key: "/", cancelable: true, bubbles: true}));
    for (const asked of [true, false]) {
      let answer: (s: unknown) => void = () => {};
      api.GetSession.mockReturnValue(new Promise((resolve) => (answer = resolve)));
      const {unmount} = render(App);
      await settle();
      if (asked) {
        press();
      }
      const search = vi.fn();
      const off = onShortcutAction("focusSearch", search);
      expect(search).not.toHaveBeenCalled();
      answer({});
      await settle();
      await vi.waitFor(() => expect(descriptorRegistry.load).toHaveBeenCalled());
      await settle();
      expect(search).toHaveBeenCalledTimes(asked ? 1 : 0);
      off();
      unmount();
      vi.mocked(descriptorRegistry.load).mockClear();
    }
  });

  it("the main window has the rest when the list of the clusters did not load, and says what failed in klados", async () => {
    vi.stubGlobal("failsOnPurpose", true);
    vi.mocked(clusterStore.loadContexts).mockRejectedValue(new ConnectError("not yet", Code.Unavailable));
    const {unmount} = render(App);
    await vi.waitFor(() => expect(descriptorRegistry.load).toHaveBeenCalled());
    const listener = vi.mocked(Events.On).mock.calls.findLast(([topic]) => topic === "app:failed")?.[1];
    listener?.({data: "checking what plugins show"});
    listener?.({data: "checking what plugins show"});
    await settle();
    expect(document.querySelectorAll("[aria-live=polite] > *")).toHaveLength(1);
    expect(document.body.textContent).toContain("Klados failed at checking what plugins show");
    unmount();
  });

  it("the main window restores and saves it", async () => {
    await mountAndChangeSession("");
    expect(api.GetSession).toHaveBeenCalled();
    expect(api.SaveUIState).toHaveBeenCalled();
  });
});
