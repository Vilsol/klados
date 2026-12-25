import {type ActionConfirmation, PanelText, PreviewAction, RevealSecret, RunAction, UndoAction} from "$api/github.com/Vilsol/klados/internal/services/pluginservice.js";
import {operationsStore} from "$lib/stores/operations.svelte";
import {Code, rpcCode} from "$lib/transport/errors";
import {serverMessage} from "$lib/utils/errors";
import type {PanelStore, PanelTarget} from "$lib/realtime/panel-store.svelte";
import type {ValueSecret} from "../model";
import type {ActionAnswer, ActionHost, ActionPerform, ActionQuestion, ActionRequest} from "./host";

function question({id, plugin, cluster, target, danger, effect, preview, then, objects, leftOut, pluginTexts}: ActionConfirmation): ActionQuestion {
  const steps = then?.map(({target: of, effect: does}) => ({target: of, kind: does.kind, effect: does.text, creates: does.creates}));
  return {
    id,
    facts: {plugin, cluster, target, danger, kind: effect.kind, effect: effect.text, count: effect.count, creates: effect.creates, then: steps, objects, leftOut},
    ...pluginTexts,
    preview,
  };
}

const click = ({invocation, panel, action, row, rows, after, input, agreed}: ActionRequest) => ({
  invocation,
  panel,
  action,
  row,
  rows,
  after,
  input,
  confirms: agreed?.question,
  typed: agreed?.typed,
});
const undo = ({invocation, undoes = "", agreed}: ActionRequest) => ({invocation, undoes, confirms: agreed?.question});

/**
 * The actions of the panel that store shows, over RunAction. The only place
 * that knows how its messages look. What runs is of the object with uid, when
 * given, whatever object the panel is about by then.
 */
export function panelActions(store: Pick<PanelStore, "state">, target: PanelTarget, uid?: string): ActionHost {
  const shown = () =>
    store.state && {
      pluginName: target.plugin,
      slot: target.slot,
      templateId: target.templateId,
      context: target.context,
      revision: store.state.revision,
      targetUid: uid ?? store.state.targetUid,
    };
  const secret = async ({namespace, name, key}: ValueSecret, copy: boolean): Promise<string> => {
    const panel = shown();
    if (!panel) {
      throw new Error("there is no connection to klados now");
    }
    try {
      return await RevealSecret(panel, {namespace, name, key, copy});
    } catch (e) {
      if (rpcCode(e) === Code.NotFound && shown()?.revision !== panel.revision) {
        return secret({t: "secret", namespace, name, key}, copy); // of the state that came meanwhile
      }
      throw new Error(serverMessage(e));
    }
  };
  return {
    shown,
    secret,
    text: async (k) => {
      const panel = shown();
      if (!panel) {
        throw new Error("there is no connection to klados now");
      }
      return await PanelText(panel, k).catch((e: unknown) => {
        throw new Error(serverMessage(e));
      });
    },
    run: async (request) => {
      const answer = await (request.undoes ? UndoAction(undo(request)) : RunAction(click(request)));
      if (answer.operation) {
        operationsStore.began(answer.operation);
      }
      const {status, refusal, message, fieldErrors, confirmation, undoSeconds} = answer;
      return {
        status,
        refusal,
        message,
        fieldErrors,
        perform: answer.perform as ActionPerform | null,
        success: answer.success as ActionAnswer["success"],
        undoSeconds,
        question: confirmation ? question(confirmation) : undefined,
      };
    },
    preview: async (request) => {
      const {preview, message} = await PreviewAction(request.undoes ? undo(request) : click(request));
      if (!preview) {
        throw new Error(message || "There is no preview");
      }
      return preview;
    },
  };
}
