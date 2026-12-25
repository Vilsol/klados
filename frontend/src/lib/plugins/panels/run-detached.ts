import {type ComponentProps, mount, unmount} from "svelte";
import Alone from "$lib/components/Alone.svelte";
import type {Action} from "../ui/model";
import DetachedAction from "./DetachedAction.svelte";
import type {OpenPanel} from "./use-panel.svelte";

/** Runs an action of panel whose component is about to go: a menu, the palette. */
export function runDetached(panel: OpenPanel, plugin: string, action: Action): void {
  const kept = panel.keep();
  const ondone = () => {
    kept.close();
    void unmount(host);
  };
  const host = mount(Alone<ComponentProps<typeof DetachedAction>, object>, {
    target: document.body,
    props: {name: "what you asked for", component: DetachedAction, given: {panel: kept, plugin, action, ondone}, onclose: ondone},
  });
}
