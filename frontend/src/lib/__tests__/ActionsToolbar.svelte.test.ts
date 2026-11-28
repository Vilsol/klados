import {describe, it, expect, beforeEach, vi} from "vitest";
import {render, screen, fireEvent, waitFor} from "@testing-library/svelte";

const rpc = vi.hoisted(() => ({
  StartDrain: vi.fn(),
  CordonNode: vi.fn(),
  UncordonNode: vi.fn(),
  DeleteJobCascade: vi.fn(),
  DeleteJobOrphan: vi.fn(),
  TriggerCronJob: vi.fn(),
  SuspendCronJob: vi.fn(),
  ResumeCronJob: vi.fn(),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  DeleteResource: vi.fn(),
  ForceDeleteResource: vi.fn(),
  ScaleResource: vi.fn(),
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
  StartDrain: rpc.StartDrain,
  CordonNode: rpc.CordonNode,
  UncordonNode: rpc.UncordonNode,
}));

vi.mock("$lib/stores/cluster.svelte", () => ({
  clusterStore: {canMutate: () => true},
}));

vi.mock("$lib/stores/notification.svelte", () => ({
  notificationStore: {push: vi.fn()},
}));

vi.mock("svelte-spa-router", () => ({push: vi.fn()}));

import ActionsToolbar from "$lib/components/panels/ActionsToolbar.svelte";

function renderToolbar(gvr: string, namespace: string, actions: {name: string; label: string}[]) {
  return render(ActionsToolbar, {
    props: {obj: {metadata: {name: "target", namespace}}, ctxName: "ctx", gvr, namespace, name: "target", actions, onrefresh: vi.fn()},
  });
}

const cases = [
  {action: "drain", label: "Drain", gvr: "core.v1.nodes", namespace: "", fn: "StartDrain", args: ["ctx", "target"]},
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

  it("drain confirmation warns about eviction and emptyDir data loss", async () => {
    renderToolbar("core.v1.nodes", "", [{name: "drain", label: "Drain"}]);

    await fireEvent.click(screen.getByRole("button", {name: "Drain"}));
    const dialog = await screen.findByRole("dialog");

    expect(dialog.textContent).toMatch(/evict/i);
    expect(dialog.textContent).toMatch(/emptyDir data .*deleted/i);
  });

  it("suspend confirmation warns that scheduled runs are skipped", async () => {
    renderToolbar("batch.v1.cronjobs", "ns", [{name: "suspend", label: "Suspend"}]);

    await fireEvent.click(screen.getByRole("button", {name: "Suspend"}));
    const dialog = await screen.findByRole("dialog");

    expect(dialog.textContent).toMatch(/scheduled runs .*skipped/i);
  });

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
