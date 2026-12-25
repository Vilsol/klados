import {describe, it, expect, vi, beforeEach} from "vitest";
import {render, screen, fireEvent, waitFor} from "@testing-library/svelte";

const ApplyParkedState = vi.fn(async () => undefined);
const DiscardParkedState = vi.fn(async () => undefined);
const DeleteKubeconfigCopy = vi.fn(async () => undefined);
const PreviewParkedState = vi.fn(async (name: string, into?: string) => ({
  name,
  text: into ? `Settings kept for "${name}" from before context ids. Into ${into}: read-only. No longer read-only: prod · b.yaml.` : `Settings kept for "${name}" from before context ids. Deleted: read-only. No longer read-only: prod · b.yaml, prod · c.yaml.`,
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/clusterservice.js", () => ({
  ApplyParkedState: (...args: unknown[]) => ApplyParkedState(...(args as [])),
  DiscardParkedState: (...args: unknown[]) => DiscardParkedState(...(args as [])),
  DeleteKubeconfigCopy: (...args: unknown[]) => DeleteKubeconfigCopy(...(args as [])),
  PreviewParkedState: (...args: unknown[]) => PreviewParkedState(...(args as [string, string])),
  ListKubeconfigIssues: vi.fn().mockResolvedValue({errors: []}),
}));

import KubeconfigIssues from "$lib/components/KubeconfigIssues.svelte";
import {clusterStore, type ParkedContext} from "$lib/stores/cluster.svelte";
import {notificationStore} from "$lib/stores/notification.svelte";

const BUTTON = /2 kubeconfig problems/;

const held: ParkedContext = {
  name: "prod",
  held: true,
  readOnly: true,
  target: {id: "kb", displayName: "prod · b.yaml"},
  targetLoaded: true,
  doubt: ["/kube/a.yaml"],
  reason: 'A kubeconfig file listed before the first one defining "prod" did not load (/kube/a.yaml).',
  settings: {settings: ["displayName", "readOnly"], prometheusUrl: true, forwards: 2, startupCluster: true},
  session: {namespace: true, tabs: 1, connected: true},
  contexts: [{id: "kb", displayName: "prod · b.yaml"}, {id: "kc", displayName: "prod · c.yaml"}],
};

describe("KubeconfigIssues", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    clusterStore.issuesOpen = false;
  });

  it("renders nothing without problems", () => {
    const {container} = render(KubeconfigIssues, {issues: {errors: []}});
    expect(container.textContent?.trim()).toBe("");
  });

  it("lists unreadable files and context errors", async () => {
    render(KubeconfigIssues, {
      issues: {
        errors: [
          {path: "/kube/bad.yaml", error: "/kube/bad.yaml: not a valid kubeconfig"},
          {path: "/kube/c.yaml", context: "dev", error: 'user "admin" is not defined in this file'},
        ],
      },
    });

    await fireEvent.click(screen.getByRole("button", {name: BUTTON}));

    expect(screen.getByText("/kube/bad.yaml")).toBeTruthy();
    expect(screen.getByText('Context "dev": user "admin" is not defined in this file')).toBeTruthy();
  });

  it("lists what is kept under a name by kind and count, why, and that it guards", async () => {
    render(KubeconfigIssues, {issues: {errors: [{path: "/kube/a.yaml", error: "file not found"}], parked: [held]}});
    await fireEvent.click(screen.getByRole("button", {name: BUTTON}));
    const section = screen.getByRole("region", {name: "Settings kept for prod"});
    expect(section.textContent).toContain("every context named prod is read-only");
    expect(section.textContent).toContain(held.reason);
    expect(section.textContent).toContain("Kept: read-only, a cluster setting, a Prometheus URL, 2 saved port-forwards, a namespace, an open tab, the startup cluster, a connection.");
    expect(section.textContent).not.toContain("http");
  });

  it("preselects the context the settings were kept for, says what applying does, and applies to the context picked on confirmation", async () => {
    const reload = vi.spyOn(clusterStore, "loadKubeconfigIssues").mockResolvedValue();
    render(KubeconfigIssues, {issues: {errors: [{path: "/kube/a.yaml", error: "file not found"}], parked: [held]}});
    await fireEvent.click(screen.getByRole("button", {name: BUTTON}));
    expect((screen.getByRole("combobox") as HTMLSelectElement).value).toBe("kb");
    await fireEvent.change(screen.getByRole("combobox"), {target: {value: "kc"}});
    await fireEvent.click(screen.getByRole("button", {name: "Apply…"}));
    const confirm = await screen.findByRole("alertdialog", {name: "Confirm for prod"});
    expect(PreviewParkedState).toHaveBeenCalledWith("prod", "kc");
    expect(confirm.textContent).toContain("Into kc: read-only. No longer read-only: prod · b.yaml.");
    expect(ApplyParkedState).not.toHaveBeenCalled();
    await fireEvent.click(screen.getByRole("button", {name: "Apply"}));
    await waitFor(() => expect(ApplyParkedState).toHaveBeenCalledWith("prod", "kc"));
    await waitFor(() => expect(reload).toHaveBeenCalled());
    reload.mockRestore();
  });

  it("says what discarding does, which clusters stop being read-only included, and discards only on confirmation", async () => {
    const reload = vi.spyOn(clusterStore, "loadKubeconfigIssues").mockResolvedValue();
    render(KubeconfigIssues, {issues: {errors: [{path: "/kube/a.yaml", error: "file not found"}], parked: [held]}});
    await fireEvent.click(screen.getByRole("button", {name: BUTTON}));
    await fireEvent.click(screen.getByRole("button", {name: "Discard…"}));
    const confirm = await screen.findByRole("alertdialog", {name: "Confirm for prod"});
    expect(confirm.textContent).toContain("No longer read-only: prod · b.yaml, prod · c.yaml.");
    await fireEvent.click(screen.getByRole("button", {name: "Cancel"}));
    expect(DiscardParkedState).not.toHaveBeenCalled();
    await fireEvent.click(screen.getByRole("button", {name: "Discard…"}));
    await fireEvent.click(await screen.findByRole("button", {name: "Discard for good"}));
    await waitFor(() => expect(DiscardParkedState).toHaveBeenCalledWith("prod"));
    await waitFor(() => expect(reload).toHaveBeenCalled());
    reload.mockRestore();
  });

  it("lists kept settings applied by themselves", async () => {
    render(KubeconfigIssues, {issues: {errors: [], merged: [{name: "prod", text: "Settings kept for \"prod\" from before context ids. Into prod · b.yaml: read-only."}]}});
    await fireEvent.click(screen.getByRole("button", {name: "Kept settings applied"}));
    expect(screen.getByText(/Into prod · b.yaml: read-only./)).toBeTruthy();
  });

  it("lists copies that klados left behind, and deletes one when the user says so twice", async () => {
    const reload = vi.spyOn(clusterStore, "loadKubeconfigIssues").mockResolvedValue();
    render(KubeconfigIssues, {issues: {errors: [], left: [{path: "/imports/0123abcd.yaml", contexts: ["old", "older"]}, {path: "/imports/ffffffff.yaml"}]}});
    await fireEvent.click(screen.getByRole("button", {name: "Unused kubeconfig copies"}));
    const section = screen.getByRole("region", {name: "Copy /imports/0123abcd.yaml"});
    expect(section.textContent).toContain("Contexts: old, older");
    await fireEvent.click(section.querySelector("button") as HTMLButtonElement);
    await screen.findByRole("alertdialog", {name: "Confirm for /imports/0123abcd.yaml"});
    expect(DeleteKubeconfigCopy).not.toHaveBeenCalled();
    await fireEvent.click(screen.getByRole("button", {name: "Delete for good"}));
    await waitFor(() => expect(DeleteKubeconfigCopy).toHaveBeenCalledWith("/imports/0123abcd.yaml"));
    await waitFor(() => expect(reload).toHaveBeenCalled());
    expect(DeleteKubeconfigCopy).toHaveBeenCalledTimes(1);
    reload.mockRestore();
  });

  it("stays open when the button that was clicked is replaced, and closes with a click beside it", async () => {
    render(KubeconfigIssues, {issues: {errors: [], left: [{path: "/imports/0123abcd.yaml"}]}});
    await fireEvent.click(screen.getByRole("button", {name: "Unused kubeconfig copies"}));
    const button = screen.getByRole("button", {name: "Delete…"});
    // The browser draws what a click changed before the click is at the window.
    button.addEventListener("click", () => button.remove());
    await fireEvent.click(button);
    expect(clusterStore.issuesOpen).toBe(true);
    await fireEvent.click(document.body);
    expect(clusterStore.issuesOpen).toBe(false);
  });

  it("offers only Discard when no loaded context has the name, and says when an action fails", async () => {
    DiscardParkedState.mockRejectedValueOnce(new Error("disk full"));
    const error = vi.spyOn(notificationStore, "error");
    const gone = {...held, name: "gone", held: false, readOnly: false, reason: 'No loaded kubeconfig file defines "gone".', contexts: []};
    render(KubeconfigIssues, {issues: {errors: [], parked: [gone, held]}});
    await fireEvent.click(screen.getByRole("button", {name: BUTTON}));
    const section = screen.getByRole("region", {name: "Settings kept for gone"});
    expect(section.querySelector("select")).toBeNull();
    expect(section.textContent).not.toContain("is read-only");
    const discard = [...section.querySelectorAll("button")].find((b) => b.textContent?.trim() === "Discard…") as HTMLButtonElement;
    await fireEvent.click(discard);
    await fireEvent.click(await screen.findByRole("button", {name: "Discard for good"}));
    await waitFor(() => expect(error).toHaveBeenCalledWith("Failed to discard the settings kept for gone", "disk full"));
    error.mockRestore();
  });
});
