export type ForwardStatus = "connecting" | "active" | "reconnecting" | "waiting" | "target-gone" | "failed" | "stopped";

export interface ForwardSpec {
  id: string;
  contextName: string;
  namespace: string;
  targetKind: string;
  targetName: string;
  targetGVR?: string;
  localPort: number;
  remotePort: number;
  enabled: boolean;
  status: ForwardStatus;
  podName?: string;
  podPort?: number;
  error?: string;
}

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

export function targetLabel(f: Pick<ForwardSpec, "targetKind" | "targetName" | "targetGVR">): string {
  if (f.targetKind === "selector") {
    const resource = f.targetGVR?.split(".").pop() || "workload";
    return `${resource}/${f.targetName}`;
  }
  return `pods/${f.targetName}`;
}
