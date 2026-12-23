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

export type SquareState =
  | "unscheduled" | "creating" | "starting" | "healthy"
  | "crashloop" | "failed" | "completed" | "blocked";

export type SquareGroup = "init" | "main" | "ephemeral";
