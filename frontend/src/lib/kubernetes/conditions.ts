export interface Condition {
  type: string;
  status: "True" | "False" | "Unknown" | string;
  reason?: string;
  message?: string;
  lastTransitionTime?: string;
}

const POSITIVE_TYPES = new Set([
  "Ready",
  "Available",
  "Initialized",
  "ContainersReady",
  "PodScheduled",
  "Succeeded",
  "Complete",
  "Synced",
  "Established",
  "NamesAccepted",
]);

const NEGATIVE_TYPES = new Set([
  "Degraded",
  "MemoryPressure",
  "DiskPressure",
  "PIDPressure",
  "NetworkUnavailable",
  "Failed",
  "ReplicaFailure",
  "Stalled",
]);

export function getConditions(obj: unknown): Condition[] {
  if (!obj || typeof obj !== "object") return [];
  const status = (obj as any).status;
  const arr = status?.conditions;
  if (!Array.isArray(arr)) return [];
  const out: Condition[] = [];
  for (const c of arr) {
    if (!c || typeof c !== "object") continue;
    if (typeof c.type !== "string" || typeof c.status !== "string") continue;
    out.push({
      type: c.type,
      status: c.status,
      reason: c.reason,
      message: c.message,
      lastTransitionTime: c.lastTransitionTime,
    });
  }
  return out;
}

export interface Warning {
  type: string;
  reason: string;
  message: string;
}

export function findWarnings(conditions: Condition[]): Warning[] {
  const warns: Warning[] = [];
  for (const c of conditions) {
    if (POSITIVE_TYPES.has(c.type) && c.status === "False") {
      warns.push({ type: c.type, reason: c.reason ?? "", message: c.message ?? "" });
    } else if (NEGATIVE_TYPES.has(c.type) && c.status === "True") {
      warns.push({ type: c.type, reason: c.reason ?? "", message: c.message ?? "" });
    }
  }
  return warns;
}
