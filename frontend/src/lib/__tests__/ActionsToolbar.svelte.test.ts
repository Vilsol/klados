import {afterEach, describe, it, expect, beforeEach, vi} from "vitest";
import {render, screen, fireEvent, waitFor} from "@testing-library/svelte";

const rpc = vi.hoisted(() => ({
  DeleteResource: vi.fn(),
  ScaleResource: vi.fn(),
  CordonNode: vi.fn(),
  UncordonNode: vi.fn(),
  DeleteJobCascade: vi.fn(),
  DeleteJobOrphan: vi.fn(),
  TriggerCronJob: vi.fn(),
  SuspendCronJob: vi.fn(),
  ResumeCronJob: vi.fn(),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  DeleteResource: rpc.DeleteResource,
  ForceDeleteResource: vi.fn(),
  ScaleResource: rpc.ScaleResource,
  RestartResource: vi.fn(),
  PauseRollout: vi.fn(),
  ResumeRollout: vi.fn(),
  DeleteJobCascade: rpc.DeleteJobCascade,
  DeleteJobOrphan: rpc.DeleteJobOrphan,
  TriggerCronJob: rpc.TriggerCronJob,
  SuspendCronJob: rpc.SuspendCronJob,
  ResumeCronJob: rpc.ResumeCronJob,
  GetResource: vi.fn(),
  ExpandPVC: vi.fn(),
  RollbackToRevision: vi.fn(),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/drainservice.js", () => ({
  CordonNode: rpc.CordonNode,
  UncordonNode: rpc.UncordonNode,
}));

const access = vi.hoisted(() => ({mutate: true, refusals: vi.fn()}));
vi.mock("$lib/stores/cluster.svelte", () => ({
  clusterStore: {canMutate: () => access.mutate, label: () => "kind"},
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", () => ({GetRefusals: access.refusals}));

vi.mock("$lib/stores/notification.svelte", () => ({
  notificationStore: {push: vi.fn()},
}));

vi.mock("svelte-spa-router", () => ({push: vi.fn()}));

import {Events} from "@wailsio/runtime";
import {push} from "svelte-spa-router";
import {GetResource} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
import {notificationStore} from "$lib/stores/notification.svelte";
import ActionsToolbar from "$lib/components/panels/ActionsToolbar.svelte";
import LiveDetailHarness, {fakeLiveDetail} from "./stubs/LiveDetailHarness.svelte";

function toolbar(props: Record<string, unknown>, disabled: string[] = []) {
  return {component: ActionsToolbar, live: fakeLiveDetail(disabled), childProps: props};
}

function renderToolbar(gvr: string, namespace: string, actions: {name: string; label: string; disabledWhen?: string}[], disabled: string[] = []) {
  return render(LiveDetailHarness, {
    props: toolbar({obj: {metadata: {name: "target", namespace}}, ctxName: "ctx", gvr, namespace, name: "target", actions}, disabled),
  });
}

describe("ActionsToolbar availability", () => {
  it("disables an action when the server evaluated its disabledWhen as true", () => {
    renderToolbar("apps.v1.deployments", "ns", [
      {name: "pause", label: "Pause", disabledWhen: "spec.paused == true"},
      {name: "resume", label: "Resume", disabledWhen: "spec.paused != true"},
    ], ["resume"]);
    expect((screen.getByRole("button", {name: "Pause"}) as HTMLButtonElement).disabled).toBe(false);
    expect((screen.getByRole("button", {name: "Resume"}) as HTMLButtonElement).disabled).toBe(true);
  });
});

describe("ActionsToolbar and the rights of the user", () => {
  const actions = [{name: "scale", label: "Scale"}, {name: "restart", label: "Restart"}, {name: "delete", label: "Delete"}];
  const button = (name: string) => screen.getByRole("button", {name}) as HTMLButtonElement;
  const settled = () => new Promise((r) => setTimeout(r, 0));

  beforeEach(() => access.refusals.mockReset());
  afterEach(() => {
    access.mutate = true;
    vi.mocked(Events.On).mockReset().mockReturnValue(() => {});
  });

  it("turns off what the cluster does not let the user do, in the same button", async () => {
    let answer: (r: Record<string, string>) => void = () => {};
    access.refusals.mockReturnValueOnce(new Promise((r) => { answer = r; }));
    renderToolbar("apps.v1.deployments", "ns", actions);
    const before = ["Scale", "Restart", "Delete"].map(button);
    expect(before.map((b) => b.disabled)).toEqual([false, false, false]);
    expect(access.refusals).toHaveBeenCalledExactlyOnceWith("ctx", "apps.v1.deployments", [{namespace: "ns", name: "target"}], ["scale", "restart", "delete", "browse-volume"], undefined);
    answer({delete: "The cluster does not let you delete deployments in namespace ns"});
    await settled();
    expect(["Scale", "Restart", "Delete"].map(button)).toEqual(before);
    expect(before.map((b) => b.disabled)).toEqual([false, false, true]);
  });

  it("asks again when the rights may have changed, and leaves all on when the question fails", async () => {
    let told: () => void = () => {};
    vi.mocked(Events.On).mockImplementation((topic, fn) => {
      if (topic === "cluster:ctx:permissions") {
        told = fn as () => void;
      }
      return () => {};
    });
    access.refusals.mockResolvedValueOnce({delete: "no"});
    renderToolbar("apps.v1.deployments", "ns", actions);
    await settled();
    expect(button("Delete").disabled).toBe(true);
    access.refusals.mockRejectedValueOnce(new Error("unreachable"));
    told();
    await settled();
    expect(button("Delete").disabled).toBe(false);
  });

  it("does not ask on a read-only cluster", async () => {
    access.mutate = false;
    renderToolbar("apps.v1.deployments", "ns", actions);
    await settled();
    expect(button("Delete").disabled).toBe(true);
    expect(access.refusals).not.toHaveBeenCalled();
  });
});

const cases = [
  {action: "cordon", label: "Cordon", gvr: "core.v1.nodes", namespace: "", fn: "CordonNode", args: ["ctx", "target"]},
  {action: "delete-cascade", label: "Delete (Cascade)", gvr: "batch.v1.jobs", namespace: "ns", fn: "DeleteJobCascade", args: ["ctx", "ns", "target"]},
  {action: "delete-orphan", label: "Delete (Orphan Pods)", gvr: "batch.v1.jobs", namespace: "ns", fn: "DeleteJobOrphan", args: ["ctx", "ns", "target"]},
  {action: "trigger", label: "Trigger Now", gvr: "batch.v1.cronjobs", namespace: "ns", fn: "TriggerCronJob", args: ["ctx", "ns", "target"]},
  {action: "suspend", label: "Suspend", gvr: "batch.v1.cronjobs", namespace: "ns", fn: "SuspendCronJob", args: ["ctx", "ns", "target"]},
] as const;

describe("ActionsToolbar confirmations", () => {
  beforeEach(() => {
    for (const fn of Object.values(rpc)) {
      fn.mockReset();
      fn.mockResolvedValue(undefined);
    }
  });

  for (const c of cases) {
    it(`${c.action} asks for confirmation before calling ${c.fn}`, async () => {
      renderToolbar(c.gvr, c.namespace, [{name: c.action, label: c.label}]);

      await fireEvent.click(screen.getByRole("button", {name: c.label}));
      const dialog = await screen.findByRole("dialog");
      expect(rpc[c.fn]).not.toHaveBeenCalled();

      await fireEvent.click(Array.from(dialog.querySelectorAll("button")).at(-1) as HTMLButtonElement);
      await waitFor(() => expect(rpc[c.fn]).toHaveBeenCalledTimes(1));
      expect(rpc[c.fn]).toHaveBeenCalledWith(...c.args);
    });

    it(`${c.action} does nothing when the confirmation is cancelled`, async () => {
      renderToolbar(c.gvr, c.namespace, [{name: c.action, label: c.label}]);

      await fireEvent.click(screen.getByRole("button", {name: c.label}));
      await screen.findByRole("dialog");
      await fireEvent.click(screen.getByRole("button", {name: "Cancel"}));

      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
      expect(rpc[c.fn]).not.toHaveBeenCalled();
    });
  }

  it("drain leads to its tab, which says what it deletes", async () => {
    const ontab = vi.fn();
    render(LiveDetailHarness, {
      props: toolbar({obj: {metadata: {name: "target"}}, ctxName: "ctx", gvr: "core.v1.nodes", namespace: "", name: "target", actions: [{name: "drain", label: "Drain"}], ontab}),
    });
    await fireEvent.click(screen.getByRole("button", {name: "Drain"}));
    expect(ontab).toHaveBeenCalledWith("@klados", "drain");
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("suspend confirmation warns that scheduled runs are skipped", async () => {
    renderToolbar("batch.v1.cronjobs", "ns", [{name: "suspend", label: "Suspend"}]);

    await fireEvent.click(screen.getByRole("button", {name: "Suspend"}));
    const dialog = await screen.findByRole("dialog");

    expect(dialog.textContent).toMatch(/scheduled runs .*skipped/i);
  });

  for (const [allowed, sc] of [[true, {allowVolumeExpansion: true}], [false, {allowVolumeExpansion: false}], [false, {}]] as const) {
    it(`a claim whose class says ${JSON.stringify(sc)} can ${allowed ? "" : "not "}be expanded`, async () => {
      vi.mocked(GetResource).mockResolvedValue(sc);
      render(LiveDetailHarness, {
        props: toolbar({obj: {spec: {storageClassName: "fast"}}, ctxName: "ctx", gvr: "core.v1.persistentvolumeclaims", namespace: "ns", name: "target", actions: [{name: "expand", label: "Expand"}]}),
      });
      await fireEvent.click(screen.getByRole("button", {name: "Expand"}));
      const dialog = await screen.findByRole("dialog");
      await waitFor(() => expect(dialog.textContent).not.toContain("Checking"));
      expect(dialog.textContent?.includes("does not allow volume expansion")).toBe(!allowed);
    });
  }

  it("cronjob resume runs without confirmation", async () => {
    renderToolbar("batch.v1.cronjobs", "ns", [{name: "resume", label: "Resume"}]);

    await fireEvent.click(screen.getByRole("button", {name: "Resume"}));
    await waitFor(() => expect(rpc.ResumeCronJob).toHaveBeenCalledTimes(1));
  });

  it("uncordon runs without confirmation", async () => {
    renderToolbar("core.v1.nodes", "", [{name: "uncordon", label: "Uncordon"}]);

    await fireEvent.click(screen.getByRole("button", {name: "Uncordon"}));
    await waitFor(() => expect(rpc.UncordonNode).toHaveBeenCalledTimes(1));
  });
});

const CHANGED = /changed to/i;
const CHANGED_TO_3 = /changed to 3/i;

describe("ActionsToolbar scale dialog", () => {
  const deployment = (replicas: number) => ({metadata: {name: "web", namespace: "ns"}, spec: {replicas}});
  const props = (replicas: number) => ({
    obj: deployment(replicas), ctxName: "ctx", gvr: "apps.v1.deployments", namespace: "ns", name: "web",
    actions: [{name: "scale", label: "Scale"}],
  });

  beforeEach(() => {
    rpc.ScaleResource.mockReset();
    rpc.ScaleResource.mockResolvedValue(undefined);
  });

  it("keeps what the user typed when the object updates, and says the cluster changed", async () => {
    const {rerender} = render(LiveDetailHarness, {props: toolbar(props(2))});
    await fireEvent.click(screen.getByRole("button", {name: "Scale"}));
    const input = (await screen.findByLabelText("Replicas")) as HTMLInputElement;
    expect(input.value).toBe("2");

    await fireEvent.input(input, {target: {value: "5"}});
    await rerender(toolbar(props(2)));
    expect(input.value).toBe("5");
    expect(screen.queryByText(CHANGED)).toBeNull();

    await rerender(toolbar(props(3)));
    expect(input.value).toBe("5");
    expect(screen.getByRole("status").textContent).toMatch(CHANGED_TO_3);

    const confirm = Array.from(screen.getByRole("dialog").querySelectorAll("button")).find((b) => b.textContent?.trim() === "Scale");
    if (!confirm) {
      throw new Error("no Scale button in the dialog");
    }
    await fireEvent.click(confirm);
    await waitFor(() => expect(rpc.ScaleResource).toHaveBeenCalledWith("ctx", "apps.v1.deployments", "ns", "web", 5));
  });

  it.each(["", "-1", "1.5"])("scales to no such number: %j", async (value) => {
    render(LiveDetailHarness, {props: toolbar(props(2))});
    await fireEvent.click(screen.getByRole("button", {name: "Scale"}));
    await fireEvent.input(await screen.findByLabelText("Replicas"), {target: {value}});
    const confirm = Array.from(screen.getByRole("dialog").querySelectorAll("button")).find((b) => b.textContent?.trim() === "Scale");
    expect((confirm as HTMLButtonElement).disabled).toBe(true);
  });

  it("takes the current value each time it opens", async () => {
    const {rerender} = render(LiveDetailHarness, {props: toolbar(props(2))});
    await fireEvent.click(screen.getByRole("button", {name: "Scale"}));
    await fireEvent.input(await screen.findByLabelText("Replicas"), {target: {value: "7"}});
    await fireEvent.click(screen.getByRole("button", {name: "Cancel"}));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    await rerender(toolbar(props(4)));
    await fireEvent.click(screen.getByRole("button", {name: "Scale"}));
    expect(((await screen.findByLabelText("Replicas")) as HTMLInputElement).value).toBe("4");
    expect(screen.queryByRole("status")).toBeNull();
  });
});

describe("ActionsToolbar delete", () => {
  beforeEach(() => {
    rpc.DeleteResource.mockReset();
    rpc.DeleteResource.mockResolvedValue(undefined);
  });

  it("asks for a namespace's name to be typed and says what goes with it", async () => {
    renderToolbar("core.v1.namespaces", "", [{name: "delete", label: "Delete"}]);
    await fireEvent.click(screen.getByRole("button", {name: "Delete"}));
    const dialog = await screen.findByRole("dialog");
    expect(dialog.textContent).toContain("everything in it");
    const confirm = Array.from(dialog.querySelectorAll("button")).find((b) => b.textContent?.trim() === "Delete");
    if (!confirm) {
      throw new Error("no Delete button in the dialog");
    }
    expect(confirm.disabled).toBe(true);

    await fireEvent.input(screen.getByLabelText("Type target to confirm"), {target: {value: "target"}});
    await fireEvent.click(confirm);
    await waitFor(() => expect(rpc.DeleteResource).toHaveBeenCalledWith("ctx", "core.v1.namespaces", "", "target"));
  });

  it.each([[false, 1], [true, 0]])("goes to the list after a delete, unless the user is elsewhere by then (%s)", async (left, pushes) => {
    let deleted = () => {};
    rpc.DeleteResource.mockReturnValue(new Promise<void>((r) => (deleted = r)));
    vi.mocked(push).mockClear();
    vi.mocked(notificationStore.push).mockClear();
    const {unmount} = renderToolbar("core.v1.pods", "ns", [{name: "delete", label: "Delete"}]);
    await fireEvent.click(screen.getByRole("button", {name: "Delete"}));
    const dialog = await screen.findByRole("dialog");
    await fireEvent.click(Array.from(dialog.querySelectorAll("button")).find((b) => b.textContent?.trim() === "Delete") as HTMLButtonElement);
    await waitFor(() => expect(rpc.DeleteResource).toHaveBeenCalled());
    if (left) {
      unmount();
    }
    deleted();
    await waitFor(() => expect(notificationStore.push).toHaveBeenCalled());
    expect(push).toHaveBeenCalledTimes(pushes);
  });

  it("keeps a plain confirmation for a pod", async () => {
    renderToolbar("core.v1.pods", "ns", [{name: "delete", label: "Delete"}]);
    await fireEvent.click(screen.getByRole("button", {name: "Delete"}));
    const dialog = await screen.findByRole("dialog");
    expect(screen.queryByRole("textbox")).toBeNull();
    const confirm = Array.from(dialog.querySelectorAll("button")).find((b) => b.textContent?.trim() === "Delete");
    if (!confirm) {
      throw new Error("no Delete button in the dialog");
    }
    await fireEvent.click(confirm);
    await waitFor(() => expect(rpc.DeleteResource).toHaveBeenCalledWith("ctx", "core.v1.pods", "ns", "target"));
  });
});
