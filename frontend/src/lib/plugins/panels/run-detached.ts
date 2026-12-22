import {mount, unmount} from "svelte";
import type {Action} from "../ui/model";
import DetachedAction from "./DetachedAction.svelte";
import type {OpenPanel} from "./use-panel.svelte";

/** Runs an action of panel whose component is about to go: a menu, the palette. */
export function runDetached(panel: OpenPanel, plugin: string, action: Action): void {
  const kept = panel.keep();
  const host = mount(DetachedAction, {
    target: document.body,
    props: {
      panel: kept,
      plugin,
      action,
      ondone: () => {
        kept.close();
        void unmount(host);
      },
    },
  });
}
