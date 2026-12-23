import type {KubernetesResource} from "$lib/types";

/**
 * Resolve the container to stream logs for. `selected` is "" when the user
 * picked "All" — the backend fans out over every container in that case, so
 * it must survive; only a selection that no longer exists on the pod gets
 * snapped back to the first container.
 */
export function resolveLogContainer(selected: string, containers: KubernetesResource[]): string {
  if (selected === "" || containers.some((c) => c.name === selected)) {
    return selected;
  }
  return containers[0]?.name ?? "";
}

export interface PodDiagnosis {
  show: boolean;
  reason?: string;
  message?: string;
  unhealthy: number;
  total: number;
}

function isContainerUnhealthy(cs: KubernetesResource): boolean {
  const w = cs.state?.waiting;
  if (w?.reason && w.reason !== "ContainerCreating" && w.reason !== "PodInitializing") return true;
  const t = cs.state?.terminated;
  if (t && (t.exitCode ?? 0) !== 0) return true;
  return false;
}

export function podDiagnosis(obj: KubernetesResource | undefined): PodDiagnosis {
  const status = obj?.status ?? {};
  const statuses: KubernetesResource[] = status.containerStatuses ?? [];
  const initStatuses: KubernetesResource[] = status.initContainerStatuses ?? [];
  let unhealthy = 0;
  for (const cs of statuses) if (isContainerUnhealthy(cs)) unhealthy++;
  let initFailed = false;
  for (const cs of initStatuses) {
    if (cs.started && cs.ready) continue; // native sidecar
    if (isContainerUnhealthy(cs)) initFailed = true;
  }
  const reason: string | undefined = status.reason;
  const show = Boolean(reason) || unhealthy > 0 || initFailed;
  return {show, reason, message: status.message, unhealthy, total: statuses.length};
}

export type SquareState =
  | "unscheduled" | "creating" | "starting" | "healthy"
  | "crashloop" | "failed" | "completed" | "blocked";

export type SquareGroup = "init" | "main" | "ephemeral";
