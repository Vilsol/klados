import type {Action} from "../model";
import {isWebUrl} from "../values/format";

/** What the window does by itself; everything else is the server's. */
const LOCAL = new Set<Action["kind"]>(["open", "navigate", "copy", "external", "dialog", "openPanel"]);

/** It ends in a change of what klados does, so the server says what is forwarded, not the model. */
export const isForward = (action: Pick<Action, "kind" | "panel">): boolean => action.kind === "openPanel" && action.panel === "portForward";

/**
 * Whether a click goes to the server: when the action does something there,
 * when it asks first (the server asks, not the model), and when the model
 * lacks where it leads, as with what an action reads of a view table's row, or
 * the row itself.
 */
export const needsHost = (action: Action, ofRow = false): boolean =>
  !LOCAL.has(action.kind) ||
  isForward(action) ||
  ((action.kind === "dialog" || action.kind === "openPanel") && ofRow) ||
  action.confirm !== undefined ||
  (action.kind === "open" && !action.ref) ||
  (action.kind === "navigate" && !action.navigate) ||
  (action.kind === "copy" && action.text === undefined) ||
  (action.kind === "external" && action.url === undefined);

/** Why an action cannot be run now; undefined when it can. */
export function whyOff(action: Action): string | undefined {
  if (action.kind === "external" && (action.safe === false || (action.url !== undefined && !isWebUrl(action.url)))) {
    return `Not a web address: ${action.url ?? ""}`;
  }
  if (action.disabled) {
    return action.disabledReason || "Not available now";
  }
  return action.state === "error" || action.state === "unavailable" ? action.error || "Not available now" : undefined;
}

/** klados' word on an action that changes the cluster and has no question of its own; undefined for the others. */
export function changesAtOnce(action: Action): string | undefined {
  let what = "";
  for (let step: Action | undefined = action; step; step = step.then) {
    if (!step.mutates || step.confirm || whyOff(step)) {
      return undefined;
    }
    const {target} = step;
    what += `${what && " and then "}${target?.name ? [target.gvr?.split(".").at(-1), target.name].filter(Boolean).join(" ") : "the cluster"}`;
  }
  return action.kind === "command" ? `The plugin's program may change ${what} at once` : `Changes ${what} at once`;
}
