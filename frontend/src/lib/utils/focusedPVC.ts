import {parseDetailPath} from "$lib/paths";
import {shownSelection} from "$lib/realtime/view-selection.svelte";

const PVC_GVR = "core.v1.persistentvolumeclaims";

interface Focused {
  contextName: string;
  namespace: string;
  name: string;
}

export const focusedPVC = () => focusedObject(PVC_GVR);

/** The object of a kind that is in view: that of the detail page, or the one selected in the list. */
export function focusedObject(gvr: string): Focused | null {
  const hash = typeof location !== "undefined" ? location.hash : "";
  const detail = parseDetailPath(hash.slice(1));
  if (detail && detail.gvr === gvr) {
    return {contextName: detail.ctx, namespace: detail.namespace, name: detail.name};
  }
  const list = shownSelection();
  if (list) {
    const key = list.gvr === gvr ? list.selection.single() : undefined;
    return key?.name ? {contextName: list.context, namespace: key.namespace, name: key.name} : null;
  }
  return null;
}
