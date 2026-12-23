<script lang="ts">
  import {type Snippet, untrack} from "svelte";
  import type {TemplateEntry} from "../template-entry";
  import {changesAtOnce, whyOff} from "../ui/actions/state";
  import type {PanelAt} from "./handlers";
  import {runDetached} from "./run-detached";
  import {usePanel} from "./use-panel.svelte";

  // A command template, as the palette's row draws it. One that is chosen
  // before its panel is there runs then.
  let {
    entry,
    at,
    row,
    wanted,
    onanswer,
    onabsent,
  }: {
    entry: TemplateEntry;
    at: PanelAt;
    row: Snippet<[{label: string; off?: string; busy: boolean; hint?: string}]>;
    /** The user has chosen it. */
    wanted: boolean;
    /** What came of that: it runs, or it is off and the row says why. */
    onanswer: (runs: boolean) => void;
    /** Its when is false here. */
    onabsent: () => void;
  } = $props();
  const panel = usePanel(() => ({entry, at, shown: true}));
  const {store} = panel;
  const action = $derived(store.model?.action);
  const phase = $derived(store.status.phase);
  const busy = $derived(!panel.offline && !action && ["connecting", "loading"].includes(phase));
  const off = $derived.by(() => {
    if (panel.offline) {
      return "The cluster is not connected";
    }
    if (busy) {
      return undefined;
    }
    return action && (phase === "live" || phase === "stale") ? whyOff(action) : store.status.message || "Not available now";
  });
  const absent = $derived(phase === "live" && !action);

  $effect(() => {
    if (absent && !at.name) {
      untrack(onabsent);
    }
  });
  $effect(() => {
    if (wanted && !busy) {
      const now = off ? undefined : action;
      untrack(() => {
        if (now) {
          runDetached(panel, entry.plugin, now);
        }
        onanswer(now !== undefined);
      });
    }
  });
</script>

{@render row({label: action?.label || entry.label || entry.id, off: absent ? "The plugin does not offer this for it" : off, busy, hint: action && changesAtOnce(action)})}
