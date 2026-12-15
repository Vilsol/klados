// How bottom-panel tabs and pop-out windows name their cluster. Tabs outlive
// a cluster switch, so each names its own context, never the active one.
import {clusterStore} from "./cluster.svelte";

export const CLUSTER_GONE_TEXT = "cluster no longer listed";

/** The context left the list: the contexts are loaded and it is not among them. */
export function panelClusterGone(ctxName: string): boolean {
  return clusterStore.contextsLoaded && !clusterStore.byId(ctxName);
}

/** The cluster's display name; for a context no longer listed, the name it had (remembered). */
export function panelClusterLabel(ctxName: string, remembered = ""): string {
  if (!clusterStore.byId(ctxName) && remembered) {
    return remembered;
  }
  return clusterStore.label(ctxName);
}

/** A tab label names its cluster while several are connected or another listed context shares its name. */
export function panelNamesCluster(ctxName: string): boolean {
  if (Object.values(clusterStore.connectionStatus).filter((s) => s === "connected").length > 1) {
    return true;
  }
  const ctx = clusterStore.byId(ctxName);
  return !!ctx && clusterStore.contexts.some((c) => c.id !== ctx.id && c.name === ctx.name);
}

/** A tab's tooltip and pop-out window title: what it shows, on which cluster. */
export function panelTitle(what: string, ctxName: string, remembered = ""): string {
  const title = `${what} on ${panelClusterLabel(ctxName, remembered)}`;
  return panelClusterGone(ctxName) ? `${title} (${CLUSTER_GONE_TEXT})` : title;
}
