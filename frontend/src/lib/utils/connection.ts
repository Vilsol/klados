import type {ConnectionProblem, ConnectionStatusType} from "$lib/stores/cluster.svelte";

/** A connection's status in a word or two, for a badge. */
export function connectionLabel(status: ConnectionStatusType, problem: ConnectionProblem | null | undefined): string {
  if (problem?.kind === "credentials") {
    return status === "connecting" ? "waiting for credentials" : "no credentials";
  }
  if (problem?.kind === "unauthorized") {
    return "login refused";
  }
  if (status === "error" && problem?.kind === "unreachable") {
    return "unreachable";
  }
  if (status === "error" && problem?.kind === "certificate") {
    return "certificate refused";
  }
  return status;
}

/**
 * What a watch says of a cluster that is known to be down, in the word that the connection has for it; undefined
 * while it is not. Without a connection the cluster is disconnected, which the watch says itself.
 */
export function outage(status: ConnectionStatusType | undefined, phase: string, shows: string): {phase: "error"; label: string; message: string} | undefined {
  if (status !== "error" || !["live", "partial", "polling", "relisting", "syncing", "error", "disconnected"].includes(phase)) {
    return undefined;
  }
  return {phase: "error", label: "Cluster unreachable", message: `The cluster is unreachable; showing the last known ${shows}`};
}
