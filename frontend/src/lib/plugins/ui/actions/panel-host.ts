import {RunAction} from "$api/github.com/Vilsol/klados/internal/services/pluginservice.js";
import type {PanelStore, PanelTarget} from "$lib/realtime/panel-store.svelte";
import type {ActionAnswer, ActionHost, ActionQuestion, QuestionFacts} from "./host";

/** RunAction's question (ActionConfirmation in internal/services/pluginaction.go). */
interface Confirmation extends Omit<QuestionFacts, "effect" | "count"> {
  id: string;
  effect: {text: string; count?: number};
  pluginTexts: Omit<ActionQuestion, "id" | "facts">;
}

function question({id, plugin, cluster, target, danger, effect, pluginTexts}: Confirmation): ActionQuestion {
  return {id, facts: {plugin, cluster, target, danger, effect: effect.text, count: effect.count}, ...pluginTexts};
}

/**
 * The actions of the panel that store shows, over RunAction. The only place
 * that knows how its messages look.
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
      const answer = await RunAction({invocation, panel, action, row, input, confirms: agreed?.question, typed: agreed?.typed});
      const {status, refusal, message, fieldErrors, perform, success} = answer as unknown as ActionAnswer;
      const asked = answer.confirmation as Confirmation | null;
      return {status, refusal, message, fieldErrors, perform, success, question: asked ? question(asked) : undefined};
    },
  };
}
