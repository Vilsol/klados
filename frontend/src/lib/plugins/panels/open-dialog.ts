import {mount, unmount} from "svelte";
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
  const dialog: Open & Record<string, unknown> = mount(PluginDialog, {
    target: document.body,
    props: {
      request,
      onclosed: () => {
        if (current === dialog) {
          current = undefined;
        }
        void unmount(dialog);
      },
    },
  });
  current = dialog;
}
