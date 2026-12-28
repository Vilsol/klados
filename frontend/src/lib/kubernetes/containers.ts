import type {KubernetesResource} from "$lib/types";

/** A pod's containers, then its init and its ephemeral ones: those too have logs and shells. What is no container is left out. */
export function containersOf(pod: KubernetesResource): {name: string; init: boolean; ephemeral?: boolean}[] {
  const named = (list: unknown, more: {init: boolean; ephemeral?: boolean}) =>
    (Array.isArray(list) ? list : []).filter((c) => c?.name && typeof c.name === "string").map((c) => ({name: c.name as string, ...more}));
  const {containers, initContainers, ephemeralContainers} = pod?.spec ?? {};
  return [...named(containers, {init: false}), ...named(initContainers, {init: true}), ...named(ephemeralContainers, {init: false, ephemeral: true})];
}

/** The container that somebody who names none means: that of kubectl's annotation, or the first. */
export function defaultContainer(pod: KubernetesResource): string {
  const all = containersOf(pod);
  const named = pod?.metadata?.annotations?.["kubectl.kubernetes.io/default-container"];
  return (all.find((c) => c.name === named) ?? all[0])?.name ?? "";
}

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
