import {mount, unmount} from "svelte";
import Alone from "$lib/components/Alone.svelte";
import type {RealtimeClient} from "$lib/realtime/client";
import type {TemplateEntry} from "../template-entry";
import type {PanelAt} from "./handlers";

/** A dialog of a template, as an action of one of its panels opens it. */
export interface DialogRequest {
  entry: TemplateEntry;
  /** The dialog's id in the template, and its params. */
  id: string;
  params?: Record<string, unknown>;
  /** Where the panel stands, and the object it showed: nothing runs on another one of the name. */
  at: PanelAt;
  uid?: string;
  client: RealtimeClient;
  /** The action's, for as long as the dialog has no title. */
  label: string;
}

interface Open {
  leave: () => Promise<boolean>;
}

let current: Open | undefined;

/**
 * Opens it over the page, in place of the one that is open, unless the user
 * keeps that. It belongs to no component, so what was typed outlives the
 * panel, the menu and the plugin it came from.
 */
export async function openDialog(request: DialogRequest): Promise<void> {
  const before = current;
  if (before && (!(await before.leave()) || (current !== undefined && current !== before))) {
    return;
  }
  const {default: PluginDialog} = await import("./PluginDialog.svelte");
  const onclosed = () => {
    if (current === dialog) {
      current = undefined;
    }
    void unmount(host);
  };
  const host = mount(Alone<{request: DialogRequest; onclosed: () => void}, Open>, {
    target: document.body,
    props: {name: "this dialog", component: PluginDialog, given: {request, onclosed}, onclose: onclosed},
  });
  const dialog: Open = {
    leave: async () => {
      const open = host.inside();
      if (!open) {
        onclosed();
      }
      return open?.leave() ?? true;
    },
  };
  current = dialog;
}
