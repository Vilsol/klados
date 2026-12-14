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
  return null;
}
