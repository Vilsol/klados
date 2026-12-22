import {getPanel} from "../blocks/context";
import {allowed, type Allowed} from "./access";

/**
 * The block's target under the panel's rules. It changes only when the block
 * points at something else: other changes of a model must not reach what runs
 * on the target.
 */
export function useTarget(block: () => Parameters<typeof allowed>[2]): {readonly current: Allowed; readonly key: string} {
  const panel = getPanel();
  const key = $derived(JSON.stringify(allowed(panel.place, panel.plugin, block())));
  const current = $derived(JSON.parse(key) as Allowed);
  return {
    get current() {
      return current;
    },
    get key() {
      return key;
    },
  };
}
