import type {Action} from "../model";
import {isWebUrl} from "../values/format";

/** The kinds that the server runs (ActionHost); the others are onaction's. */
const HOST_KINDS = new Set<Action["kind"]>(["command", "patch", "apply", "delete", "download", "refresh", "saveSettings"]);

export const needsHost = (action: Action): boolean => HOST_KINDS.has(action.kind);

/** Why an action cannot be run now; undefined when it can. */
export function whyOff(action: Action): string | undefined {
  if (action.kind === "external" && (action.safe === false || !isWebUrl(action.url ?? ""))) {
    return `Not a web address: ${action.url ?? ""}`;
  }
  if (action.disabled) {
    return action.disabledReason || "Not available now";
  }
  return action.state === "error" || action.state === "unavailable" ? action.error || "Not available now" : undefined;
}

/** The action with key k, anywhere in a model. */
export function findAction(model: unknown, k: string): Action | undefined {
  if (typeof model !== "object" || model === null) {
    return undefined;
  }
  if ("t" in model && model.t === "action" && "k" in model && model.k === k) {
    return model as Action;
  }
  for (const part of Object.values(model)) {
    const found = findAction(part, k);
    if (found) {
      return found;
    }
  }
  return undefined;
}
