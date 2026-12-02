import {clusterStore} from "$lib/stores/cluster.svelte";
import {selectionStore} from "$lib/stores/selection.svelte";
import {parseDetailPath} from "$lib/paths";
import {shownSelection} from "$lib/realtime/view-selection.svelte";

const PVC_GVR = "core.v1.persistentvolumeclaims";

export function focusedPVC(): {contextName: string; namespace: string; name: string} | null {
  const hash = typeof location !== "undefined" ? location.hash : "";
  const detail = parseDetailPath(hash.slice(1));
  if (detail && detail.gvr === PVC_GVR) {
    return {contextName: detail.ctx, namespace: detail.namespace, name: detail.name};
  }
  const list = shownSelection();
  if (list) {
    const key = list.gvr === PVC_GVR ? list.selection.single() : undefined;
    return key?.name ? {contextName: list.context, namespace: key.namespace, name: key.name} : null;
  }
  if (selectionStore.selectedGVR === PVC_GVR && selectionStore.count === 1) {
    const item = selectionStore.items()[0];
    const ns = (item?.metadata as {namespace?: string} | undefined)?.namespace ?? "";
    const nm = (item?.metadata as {name?: string} | undefined)?.name ?? "";
    const ctx = clusterStore.activeContext ?? "";
    if (ctx && nm) {
      return {contextName: ctx, namespace: ns, name: nm};
    }
  }
  return null;
}
