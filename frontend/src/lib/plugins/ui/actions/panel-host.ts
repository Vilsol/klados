import {RunAction} from "$api/github.com/Vilsol/klados/internal/services/pluginservice.js";
import type {PanelStore, PanelTarget} from "$lib/realtime/panel-store.svelte";
import type {ActionAnswer, ActionHost} from "./host";

/** The actions of the panel that store shows, over RunAction. */
export function panelActions(store: Pick<PanelStore, "state">, target: PanelTarget): ActionHost {
  return {
    shown: () =>
      store.state && {
        pluginName: target.plugin,
        slot: target.slot,
        templateId: target.templateId,
        context: target.context,
        revision: store.state.revision,
        targetUid: store.state.targetUid,
      },
    run: (request) => RunAction(request) as Promise<ActionAnswer>,
  };
}
