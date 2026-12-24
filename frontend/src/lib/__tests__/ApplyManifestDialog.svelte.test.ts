import {describe, it, expect, vi} from "vitest";
import {render, screen, waitFor, fireEvent, within} from "@testing-library/svelte";
import {tick} from "svelte";

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  ApplyManifest: vi.fn().mockResolvedValue({
    sent: true,
    objects: [
      {object: 0, gvr: "core.v1.configmaps", kind: "ConfigMap", namespace: "default", name: "my-cm", action: "created"},
      {object: 1, gvr: "apps.v1.deployments", kind: "Deployment", namespace: "default", name: "my-app", action: "configured"},
    ],
  }),
  TryManifest: vi.fn(),
}));

vi.mock("$lib/stores/capabilities.svelte.js", () => ({
  capabilitiesStore: {nativeDialogs: true, osWindows: true, portForwarding: true, mode: "desktop", loaded: true},
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", () => ({
  BrowseManifestFile: vi.fn().mockResolvedValue("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: file-cm\n"),
  LogFrontend: vi.fn().mockResolvedValue(undefined),
  GetCapabilities: vi.fn().mockResolvedValue({nativeDialogs: true, osWindows: true, portForwarding: true, mode: "desktop"}),
}));

vi.mock("$lib/stores/notification.svelte", () => ({
  notificationStore: {push: vi.fn()},
}));

import ApplyManifestDialog from "$lib/components/ApplyManifestDialog.svelte";
import {ApplyManifest, TryManifest} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
import {notificationStore} from "$lib/stores/notification.svelte";
import {fireShortcutAction} from "$lib/stores/shortcutActions";
import {flushSync} from "svelte";
import "$lib/utils/leave-guard";
import {clusterStore, type KubeContext} from "$lib/stores/cluster.svelte";

const listed = [
  {id: "test-ctx", name: "prod", displayName: "prod · a.yaml"},
  {id: "twin-ctx", name: "prod", displayName: "prod · b.yaml"},
] as unknown as KubeContext[];
clusterStore.contexts = listed;

function pressConfirm() {
  fireShortcutAction("confirmDialog");
  flushSync();
}

const settle = () => new Promise((resolve) => setTimeout(resolve, 50));

const APPLY_REGEX = /Apply/i;

/** Whether the page would close without a question. */
const closes = () => window.dispatchEvent(new Event("beforeunload", {cancelable: true}));

describe("ApplyManifestDialog", () => {
  it("renders Open File and Paste from Clipboard buttons when open", async () => {
    render(ApplyManifestDialog, {props: {open: true, ctxName: "test-ctx"}});
    await tick();
    expect(screen.getByText("Open File…")).toBeTruthy();
    expect(screen.getByText("Paste from Clipboard")).toBeTruthy();
  });

  it("Apply button is disabled when editor is empty", async () => {
    render(ApplyManifestDialog, {props: {open: true, ctxName: "test-ctx"}});
    await tick();
    await waitFor(() => {
      const btn = screen.getByRole("button", {name: APPLY_REGEX});
      expect(btn).toBeTruthy();
      expect((btn as HTMLButtonElement).disabled).toBe(true);
    });
  });

  it("shows results section after Apply is clicked", async () => {
    render(ApplyManifestDialog, {props: {open: true, ctxName: "test-ctx"}});
    await tick();

    // Simulate paste from clipboard
    Object.defineProperty(navigator, "clipboard", {
      value: {readText: vi.fn().mockResolvedValue("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n")},
      writable: true,
      configurable: true,
    });
    const pasteBtn = screen.getByText("Paste from Clipboard");
    await fireEvent.click(pasteBtn);
    await tick();

    // Find and click Apply button when enabled
    await waitFor(async () => {
      const btns = screen.getAllByRole("button");
      const applyBtn = btns.find((b) => b.textContent?.includes("Apply") && !(b as HTMLButtonElement).disabled);
      if (!applyBtn) {
        throw new Error("Apply button not enabled yet");
      }
      await fireEvent.click(applyBtn);
    });

    await waitFor(() => {
      expect(screen.getByText("created")).toBeTruthy();
    });
  });

  it("shows Cancel button", async () => {
    render(ApplyManifestDialog, {props: {open: true, ctxName: "test-ctx"}});
    await tick();
    expect(screen.getByText("Cancel")).toBeTruthy();
  });

  it("applies once per Ctrl+Enter press", async () => {
    vi.mocked(ApplyManifest).mockClear();
    render(ApplyManifestDialog, {props: {open: true, ctxName: "test-ctx"}});
    await tick();

    Object.defineProperty(navigator, "clipboard", {
      value: {readText: vi.fn().mockResolvedValue("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n")},
      writable: true,
      configurable: true,
    });
    await fireEvent.click(screen.getByText("Paste from Clipboard"));
    await waitFor(() => {
      const applyBtn = screen.getAllByRole("button").find((b) => b.textContent?.trim().startsWith("Apply"));
      expect((applyBtn as HTMLButtonElement).disabled).toBe(false);
    });

    pressConfirm();
    await waitFor(() => expect(screen.getByText("created")).toBeTruthy());
    await settle();
    expect(ApplyManifest).toHaveBeenCalledTimes(1);

    pressConfirm();
    await settle();
    expect(ApplyManifest).toHaveBeenCalledTimes(2);
  });

  it("names the cluster it applies to in its title", async () => {
    render(ApplyManifestDialog, {props: {open: true, ctxName: "test-ctx"}});
    await tick();
    expect(screen.getByRole("heading", {name: /^Apply Manifest to prod · a\.yaml/})).toBeTruthy();
  });

  it("refuses to apply once its cluster left the list, by button and by Ctrl+Enter", async () => {
    vi.mocked(ApplyManifest).mockClear();
    render(ApplyManifestDialog, {props: {open: true, ctxName: "test-ctx"}});
    await tick();
    Object.defineProperty(navigator, "clipboard", {
      value: {readText: vi.fn().mockResolvedValue("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n")},
      writable: true,
      configurable: true,
    });
    await fireEvent.click(screen.getByText("Paste from Clipboard"));
    const applyButton = () => screen.getAllByRole("button").find((b) => b.textContent?.trim().startsWith("Apply")) as HTMLButtonElement;
    await waitFor(() => expect(applyButton().disabled).toBe(false));

    clusterStore.contexts = listed.filter((c) => c.id !== "test-ctx");
    flushSync();
    expect(screen.getByText("This cluster is no longer listed")).toBeTruthy();
    expect(applyButton().disabled).toBe(true);
    pressConfirm();
    await fireEvent.click(applyButton());
    await settle();
    expect(ApplyManifest).not.toHaveBeenCalled();
    clusterStore.contexts = listed;
  });

  describe("with something in it", () => {
    const button = () => screen.getAllByRole("button").find((b) => b.textContent?.trim().startsWith("Apply")) as HTMLButtonElement;
    const title = () => screen.queryByRole("heading", {name: /^Apply Manifest/});
    async function paste(text: string) {
      Object.defineProperty(navigator, "clipboard", {value: {readText: async () => text}, writable: true, configurable: true});
      await fireEvent.click(screen.getByText("Paste from Clipboard"));
      await waitFor(() => expect(button().textContent).toContain("("));
    }

    it("asks before it is closed, and not once all of it is applied", async () => {
      const ask = vi.spyOn(window, "confirm").mockReturnValue(false);
      render(ApplyManifestDialog, {props: {open: true, ctxName: "test-ctx"}});
      await paste("# of the shop\nkind: ConfigMap\n---\n# nothing\n---\nkind: Secret\n");
      expect(button().textContent).toContain("2");
      await fireEvent.click(screen.getByText("Cancel"));
      await settle();
      expect([ask.mock.calls.length, !!title(), closes()]).toEqual([1, true, false]);

      vi.mocked(ApplyManifest).mockResolvedValueOnce({sent: true, objects: [{object: 0, gvr: "v1", kind: "X", namespace: "", name: "x", action: "created"}]});
      await fireEvent.click(button());
      await screen.findByText("created");
      expect(closes()).toBe(true);
      await fireEvent.click(screen.getByText("Cancel"));
      await waitFor(() => expect(title()).toBeNull());
      expect(ask).toHaveBeenCalledOnce();
      ask.mockRestore();
    });

    it("applies nothing to a cluster that is read-only, and says so before the click", async () => {
      vi.mocked(ApplyManifest).mockClear();
      clusterStore.isReadOnly = true;
      render(ApplyManifestDialog, {props: {open: true, ctxName: "test-ctx"}});
      await paste("kind: ConfigMap");
      expect(button().disabled).toBe(true);
      expect(screen.getByText("Read-only: nothing is applied")).toBeTruthy();
      pressConfirm();
      await settle();
      expect(ApplyManifest).not.toHaveBeenCalled();
      clusterStore.isReadOnly = false;
    });

    describe("and fields that others manage", () => {
      const replicas = {field: "spec.replicas", manager: "autoscaler", from: "5", to: "2"};
      const web = {object: 1, gvr: "apps.v1.deployments", kind: "Deployment", namespace: "shop", name: "web", action: ""};
      const cm = {object: 0, gvr: "core.v1.configmaps", kind: "ConfigMap", namespace: "shop", name: "cm", action: "created"};
      const asks = {sent: false, objects: [cm, {...web, conflicts: [replicas], ticket: "t1"}]};
      const question = () => screen.findByRole("alertdialog", {name: "Take over fields that others manage?"});
      const YAML = "kind: ConfigMap\n---\nkind: Deployment\n";

      async function askedAbout(...answers: object[]) {
        vi.mocked(ApplyManifest).mockClear();
        for (const a of answers) {
          vi.mocked(ApplyManifest).mockResolvedValueOnce(a);
        }
        render(ApplyManifestDialog, {props: {open: true, ctxName: "test-ctx"}});
        await paste(YAML);
        await fireEvent.click(button());
        return question();
      }

      it("shows whose they are, with the values, and applies nothing by itself or by Ctrl+Enter", async () => {
        const q = await askedAbout(asks);
        const row = within(q).getByRole("row", {name: /spec\.replicas/});
        expect(within(row).getAllByRole("cell").map((c) => c.textContent?.trim())).toEqual(["autoscaler", "5", "2"]);
        expect(within(q).getByRole("table", {name: "Fields of Deployment shop/web that others manage"})).toBeTruthy();
        expect(document.getElementById(q.getAttribute("aria-describedby") as string)?.textContent).toContain("would change 1 field of 1 object that others manage");
        await waitFor(() => expect(document.activeElement).toBe(within(q).getByRole("button", {name: "Cancel"})));
        pressConfirm();
        await settle();
        expect(ApplyManifest).toHaveBeenCalledTimes(1);
      });

      it.each([
        ["Take them over", {object: 1, ticket: "t1"}],
        ["Leave those fields out", {object: 1, left: ["spec.replicas"]}],
      ])("%s", async (name, answer) => {
        const q = await askedAbout(asks, {sent: true, objects: [cm, {...web, action: "configured"}]});
        await fireEvent.click(within(q).getByRole("button", {name}));
        await screen.findByText("1 created, 1 configured.");
        expect(ApplyManifest).toHaveBeenLastCalledWith("test-ctx", YAML, [{object: 0}, answer]);
        const ask = vi.spyOn(window, "confirm");
        await fireEvent.click(screen.getByText("Cancel"));
        await waitFor(() => expect(title()).toBeNull());
        expect(ask).not.toHaveBeenCalled();
        ask.mockRestore();
      });

      it("goes back to the text when it is cancelled, and says that nothing was applied", async () => {
        const q = await askedAbout(asks);
        await fireEvent.keyDown(q, {key: "Escape"});
        await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
        expect(title()).toBeTruthy();
        expect(screen.getByText("Nothing was applied.")).toBeTruthy();
        expect(screen.getByText("would be created")).toBeTruthy();
        expect(ApplyManifest).toHaveBeenCalledTimes(1);
        const ask = vi.spyOn(window, "confirm").mockReturnValue(false);
        await fireEvent.click(screen.getByText("Cancel"));
        expect(ask).toHaveBeenCalledOnce();
        ask.mockRestore();
      });

      it("says what was applied when one of them was changed meanwhile, and does not send the rest again", async () => {
        const late = {sent: true, objects: [cm, {...web, conflicts: [{...replicas, from: "6"}], ticket: "t2"}]};
        let q = await askedAbout(asks, late, {sent: true, objects: [{...web, action: "configured"}]});
        await fireEvent.click(within(q).getByRole("button", {name: "Take them over"}));
        await waitFor(() => expect(ApplyManifest).toHaveBeenCalledTimes(2));
        q = await question();
        await waitFor(() => expect(q.textContent).toContain("So far: 1 created, 1 not applied."));
        await fireEvent.click(within(q).getByRole("button", {name: "Take them over"}));
        await screen.findByText("1 created, 1 configured.");
        expect(ApplyManifest).toHaveBeenLastCalledWith("test-ctx", YAML, [{object: 0, done: true}, {object: 1, ticket: "t2"}]);
      });

      it("shows no value of a Secret", async () => {
        const q = await askedAbout({sent: false, objects: [{...web, kind: "Secret", conflicts: [{field: "data.password", manager: "vault", hidden: true}], ticket: "t"}]});
        expect(within(q).getByText("They differ. The values are not shown.")).toBeTruthy();
      });

      it("says what can be done with a field that only another version of the kind has", async () => {
        const q = await askedAbout({sent: false, objects: [{...web, conflicts: [{field: "spec.targetCPUUtilizationPercentage", manager: "ops", hidden: true, unnamed: true}], ticket: "t"}]});
        const row = within(q).getByRole("row", {name: /spec\.targetCPU/});
        expect(row.textContent).toContain("it can be taken over, and not left out. To leave it as it is, cancel, and remove");
      });

      it("takes nothing over once the cluster is read-only", async () => {
        const q = await askedAbout(asks);
        clusterStore.isReadOnly = true;
        await waitFor(() => expect((within(q).getByRole("button", {name: "Take them over"}) as HTMLButtonElement).disabled).toBe(true));
        expect((within(q).getByRole("button", {name: "Leave those fields out"}) as HTMLButtonElement).disabled).toBe(true);
        expect(within(q).getByText("Read-only: nothing is applied")).toBeTruthy();
        clusterStore.isReadOnly = false;
      });

      it("only checks on a cluster that is read-only", async () => {
        vi.mocked(ApplyManifest).mockClear();
        vi.mocked(TryManifest).mockResolvedValueOnce(asks);
        clusterStore.isReadOnly = true;
        render(ApplyManifestDialog, {props: {open: true, ctxName: "test-ctx"}});
        await paste(YAML);
        await fireEvent.click(screen.getByRole("button", {name: "Check"}));
        await screen.findByText("This is what would happen. Nothing was applied.");
        expect(screen.getByText("would be created")).toBeTruthy();
        expect(screen.getByRole("table", {name: "Fields of Deployment web that others manage"})).toBeTruthy();
        expect(screen.queryByRole("alertdialog")).toBeNull();
        expect(ApplyManifest).not.toHaveBeenCalled();
        clusterStore.isReadOnly = false;
      });

      it("asks nothing once the dialog is closed", async () => {
        const ask = vi.spyOn(window, "confirm").mockReturnValue(true);
        let answer: (r: object) => void = () => {};
        vi.mocked(ApplyManifest).mockReturnValueOnce(new Promise((resolve) => (answer = resolve)));
        render(ApplyManifestDialog, {props: {open: true, ctxName: "test-ctx"}});
        await paste(YAML);
        await fireEvent.click(button());
        await fireEvent.click(screen.getByText("Cancel"));
        await waitFor(() => expect(title()).toBeNull());
        answer(asks);
        await waitFor(() => expect(notificationStore.push).toHaveBeenCalledWith("Apply to prod · a.yaml: Nothing was applied.", "info"));
        expect(screen.queryByRole("alertdialog")).toBeNull();
        ask.mockRestore();
      });
    });
  });
});
