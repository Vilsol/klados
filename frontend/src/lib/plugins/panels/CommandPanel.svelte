<script lang="ts">
  import {type Snippet, untrack} from "svelte";
  import type {TemplateEntry} from "../template-entry";
  import {whyOff} from "../ui/actions/state";
  import type {PanelAt} from "./handlers";
  import {runDetached} from "./run-detached";
  import {usePanel} from "./use-panel.svelte";

  // A command template, as the palette's row draws it. One that is shown for
  // the object the user just picked runs as soon as it can.
  let {
    entry,
    at,
    row,
    onrun,
    onabsent,
  }: {
    entry: TemplateEntry;
    at: PanelAt;
    row: Snippet<[{label: string; off?: string; busy: boolean}]>;
    onrun: () => void;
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

  export function run(): void {
    if (action && !off) {
      runDetached(panel, entry.plugin, action);
      onrun();
    }
  }
  $effect(() => {
    if (absent && !at.name) {
      untrack(onabsent);
    }
  });
  let ran = false;
  $effect(() => {
    if (at.name && action && !off && !ran) {
      ran = true;
      untrack(run);
    }
  });
</script>

{@render row({label: action?.label || entry.label || entry.id, off: absent ? "The plugin does not offer this for it" : off, busy})}
