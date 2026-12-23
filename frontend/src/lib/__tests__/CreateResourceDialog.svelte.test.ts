import {describe, it, expect, beforeEach, afterEach, vi} from "vitest";
import {render, screen, waitFor, cleanup} from "@testing-library/svelte";
import {tick} from "svelte";

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  CreateResource: vi.fn().mockResolvedValue({}),
  TryCreateResource: vi.fn(),
  GetTemplates: vi
    .fn()
    .mockResolvedValue([
      {gvr: "core.v1.pods", name: "Basic Pod", description: "A basic pod", content: "apiVersion: v1\nkind: Pod\n", source: "builtin"},
    ]),
  GetAllTemplateGVRs: vi.fn().mockResolvedValue(["core.v1.pods", "apps.v1.deployments"]),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/schemaservice.js", () => ({
  GetSchema: vi.fn().mockResolvedValue({}),
}));

vi.mock("$lib/stores/notification.svelte", () => ({
  notificationStore: {push: vi.fn()},
}));

import {Code, ConnectError} from "@connectrpc/connect";
import {TryCreateResource} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
import CreateResourceDialog from "$lib/components/CreateResourceDialog.svelte";
import {clusterStore, type KubeContext} from "$lib/stores/cluster.svelte";

const listed = [
  {id: "test-ctx", name: "prod", displayName: "prod · a.yaml"},
  {id: "twin-ctx", name: "prod", displayName: "prod · b.yaml"},
] as unknown as KubeContext[];
clusterStore.contexts = listed;

describe("CreateResourceDialog", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.runAllTimers();
    cleanup();
    vi.useRealTimers();
  });

  it("renders Resource Type and Template labels when open", async () => {
    render(CreateResourceDialog, {props: {open: true, ctxName: "test-ctx"}});
    await tick();
    await waitFor(() => {
      expect(screen.getByText("Resource Type")).toBeTruthy();
    });
  });

  it("pre-fills GVR combobox when gvr prop provided", async () => {
    render(CreateResourceDialog, {
      props: {open: true, ctxName: "test-ctx", gvr: "core.v1.pods"},
    });
    await tick();
    await waitFor(() => {
      // Combobox displays the selected value as visible text in a span overlay
      const matches = document.querySelectorAll("span");
      const found = Array.from(matches).some((el) => el.textContent === "core.v1.pods");
      expect(found).toBe(true);
    });
  });

  it("shows Template label when a GVR is selected", async () => {
    render(CreateResourceDialog, {
      props: {open: true, ctxName: "test-ctx", gvr: "core.v1.pods"},
    });
    await tick();
    await waitFor(() => {
      expect(screen.getByText("Template")).toBeTruthy();
    });
  });

  it("says of what was not tried that it can be created", async () => {
    vi.mocked(TryCreateResource).mockRejectedValue(new ConnectError("not tried: who knows", Code.FailedPrecondition));
    render(CreateResourceDialog, {props: {open: true, ctxName: "test-ctx", gvr: "core.v1.pods"}});
    await tick();
    const check = () => screen.getAllByRole("button").find((b) => b.textContent?.trim() === "Check") as HTMLButtonElement;
    await waitFor(() => expect(check().disabled).toBe(false));
    check().click();
    await waitFor(() => expect(screen.getByText("It was not tried: who knows. You can create it all the same.")).toBeTruthy());
  });

  it("names the cluster it creates in, and refuses once that cluster left the list", async () => {
    render(CreateResourceDialog, {props: {open: true, ctxName: "test-ctx", gvr: "core.v1.pods"}});
    await tick();
    expect(screen.getByRole("heading", {name: /^Create Resource in prod · a\.yaml/})).toBeTruthy();
    const create = () => screen.getAllByRole("button").find((b) => b.textContent?.trim() === "Create") as HTMLButtonElement;
    expect(create().disabled).toBe(false);
    clusterStore.contexts = listed.filter((c) => c.id !== "test-ctx");
    await tick();
    expect(screen.getByText("This cluster is no longer listed")).toBeTruthy();
    expect(create().disabled).toBe(true);
    clusterStore.contexts = listed;
  });
});
