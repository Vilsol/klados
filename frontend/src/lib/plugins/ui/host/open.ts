import {push} from "svelte-spa-router";
import {paths} from "$lib/paths";
import {getPanel} from "../blocks/context";

/** What the app's components call to open an object: the panel's own way, else the app's detail page. */
export function opener(): (context: string) => (gvr: string, namespace: string, name: string) => void {
  const panel = getPanel();
  return (context) => (gvr, namespace, name) => {
    if (panel.on.onopen) {
      panel.on.onopen({gvr, namespace, name}, new MouseEvent("click"));
    } else {
      push(paths.detail(context, gvr, namespace, name));
    }
  };
}
