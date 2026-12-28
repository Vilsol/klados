import {Events} from "@wailsio/runtime";
import {GetRefusals} from "$api/github.com/Vilsol/klados/internal/services/appservice.js";
import {clusterStore} from "$lib/stores/cluster.svelte";
import {Order} from "$lib/utils/order";

export interface RightsQuery {
  context: string;
  gvr: string;
  /** Without a name it is any object of the namespace. */
  objects: {namespace: string; name: string}[];
  /** services.AppService.Refusal has their names. */
  actions: string[];
  /** They are about to be done to all of the objects: also why not to some of them, and to which. */
  some?: boolean;
}

/** What each action of realtime/bulk.ts takes: of how Bulk scales services.AppService.Refusal has another name. */
export const BULK_RIGHTS = {delete: "delete", label: "label", annotate: "annotate", scale: "bulk-scale"};

/** Any object, or a new one, of the namespaces that are selected. */
export function inSelected(context: string): RightsQuery["objects"] {
  const selected = clusterStore.getSelectedNamespaces(context);
  return (selected.length > 0 ? selected : [""]).map((namespace) => ({namespace, name: ""}));
}

/** Of more objects nobody asks. */
const MANY = 1000;
/** What is refused is asked about again after this long, as somebody may have allowed it: longer than klados keeps an answer. */
const AGAIN = 65_000;

/**
 * Why the cluster does not let the user do something to what a component shows
 * (RBAC), for its buttons. Nothing is refused until the cluster said so, and
 * what it cannot say stays allowed. Read-only is another reason, which comes
 * first. Ask for what the user opened, not for every row.
 */
export class Rights {
  #refusals = $state.raw<Record<string, string>>({});
  #answered = $state(false);

  /** To be made while a component is. query is what it shows, null for nothing. */
  constructor(query: () => RightsQuery | null) {
    // The same question twice is one.
    const asked = $derived.by(() => {
      const q = query();
      return q && q.objects.length > 0 && q.objects.length <= MANY ? JSON.stringify(q) : "";
    });
    let place = "";
    $effect(() => {
      const q: RightsQuery | null = asked ? JSON.parse(asked) : null;
      // From object to object of a namespace what was known stays until the
      // answer is there: it is nearly always the same.
      const at = q ? [q.context, q.gvr, ...new Set(q.objects.map((o) => o.namespace))].join("/") : "";
      if (at !== place) {
        place = at;
        this.#refusals = {};
        this.#answered = false;
      }
      if (!q) {
        return;
      }
      const order = new Order();
      let gone = false;
      let later: ReturnType<typeof setTimeout> | undefined;
      const ask = async () => {
        const isNext = order.ask();
        let refusals: Record<string, string> = {};
        try {
          refusals = (await GetRefusals(q.context, q.gvr, q.objects, q.actions, q.some)) ?? {};
        } catch {
          // Not known.
        }
        if (!gone && isNext()) {
          this.#refusals = refusals;
          this.#answered = true;
          clearTimeout(later);
          if (Object.keys(refusals).length > 0) {
            later = setTimeout(() => void ask(), AGAIN);
          }
        }
      };
      void ask();
      const off = Events.On(`cluster:${q.context}:permissions`, () => void ask());
      return () => {
        gone = true;
        clearTimeout(later);
        off();
      };
    });
  }

  /** Whether the cluster was asked, whatever it said: for what is done as soon as it may be. */
  get answered(): boolean {
    return this.#answered;
  }

  /** Why the user may not do it, undefined if they may or it is not known. */
  why(action: string): string | undefined {
    return this.#refusals[action];
  }
}
