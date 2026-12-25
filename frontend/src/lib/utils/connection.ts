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
