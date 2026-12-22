import type {PanelStore} from "$lib/realtime/panel-store.svelte";
import type {FormHost} from "./host";

/** The forms of the panel that store shows, over the realtime Session. Their submits are the panel's actions. */
export function panelForms(store: Pick<PanelStore, "setInput" | "closeInput" | "onReopened">): FormHost {
  return {
    send: ({form, rev, values}) => store.setInput(form ?? "", rev, values),
    onreopen: (resend) => store.onReopened(resend),
    closed: (form) => store.closeInput(form ?? ""),
  };
}
