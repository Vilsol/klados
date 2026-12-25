import type {SavedPortForward} from "$api/github.com/Vilsol/klados/internal/config/models.js";
import type {ForwardSpec, ForwardStatus} from "$api/github.com/Vilsol/klados/internal/portforward/models.js";

export type {ForwardSpec, ForwardStatus};

const labels: Record<ForwardStatus, string> = {
  connecting: "Connecting",
  active: "Active",
  reconnecting: "Reconnecting",
  waiting: "Waiting for cluster",
  "target-gone": "Target gone",
  failed: "Failed",
  stopped: "Stopped",
};

export function statusLabel(status: string): string {
  return labels[status as ForwardStatus] ?? status;
}

/** The forward has ended on its own and will not retry until started again. */
export function isTerminal(status: string): boolean {
  return status === "target-gone" || status === "failed";
}

/** ok: forwarding; pending: trying, or waiting for its cluster or port; error: ended. */
export function statusTone(status: string): "ok" | "pending" | "error" {
  if (status === "active") {
    return "ok";
  }
  return isTerminal(status) ? "error" : "pending";
}

/** The port the forward reaches in the pod; a Service's targetPort can differ from remotePort. */
export function podPortOf(f: Pick<ForwardSpec, "podPort" | "remotePort">): number {
  return f.podPort || f.remotePort;
}

export function targetLabel(f: Pick<SavedPortForward, "targetKind" | "targetName" | "targetGVR">): string {
  if (f.targetKind === "selector") {
    const resource = f.targetGVR?.split(".").pop() || "workload";
    return `${resource}/${f.targetName}`;
  }
  return `pods/${f.targetName}`;
}
