import {RunAction} from "$api/github.com/Vilsol/klados/internal/services/pluginservice.js";
import type {PanelStore, PanelTarget} from "$lib/realtime/panel-store.svelte";
import type {ActionAnswer, ActionHost, ActionQuestion, QuestionFacts} from "./host";

/** RunAction's confirmation: the host's facts and the template's words in one object. */
type Confirmation = QuestionFacts & Omit<ActionQuestion, "id" | "facts">;

function question(c: Confirmation, id: string): ActionQuestion {
  const {plugin, cluster, target, danger, ...words} = c;
  return {id, facts: {plugin, cluster, target, danger}, ...words};
}

/**
 * The actions of the panel that store shows, over RunAction. The only place
 * that knows how its messages look. Its questions have no id yet: the server
 * holds what an invocation was asked, and compares.
 */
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
    run: async ({invocation, panel, action, row, input, agreed}) => {
      const answer = await RunAction({invocation, panel, action, row, input, confirmed: agreed !== undefined, typed: agreed?.typed});
      const {status, refusal, message, perform, success} = answer as unknown as ActionAnswer;
      const asked = answer.confirmation as Confirmation | null;
      return {status, refusal, message, perform, success, question: asked ? question(asked, invocation) : undefined};
    },
  };
}
