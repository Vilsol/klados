<script lang="ts">
  import {X} from "lucide-svelte";
  import ActionBar from "../actions/ActionBar.svelte";
  import type {BulkRow} from "../actions/host";
  import {BUTTON, SMALL} from "../actions/styles";
  import {getPanel} from "../blocks/context";
  import type {Action} from "../model";

  // What can be done with the selected rows.
  let {
    actions,
    count,
    rows,
    onclear,
  }: {actions: Action[]; count: number; rows: () => BulkRow[] | Promise<BulkRow[]>; onclear: () => void} = $props();
  const {runner} = getPanel();
  const MAX = 100;
</script>

<div class="flex items-center gap-2 flex-wrap rounded border border-border bg-surface-hover/40 px-2 py-1 text-xs" data-bulk-bar>
  <span role="status">{count.toLocaleString()} selected</span>
  <button type="button" class="{BUTTON.default} {SMALL}" onclick={onclear}><X size={12} aria-hidden="true" />Clear</button>
  <ActionBar
    {actions}
    small
    blocked={count > MAX ? `At most ${MAX} rows at a time` : undefined}
    onrun={async (action) => runner.run(action, {rows: await rows()})}
  />
</div>
