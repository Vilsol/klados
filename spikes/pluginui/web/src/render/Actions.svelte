<script lang="ts">
  import Button from "$ui/Button.svelte";
  import {runAction} from "./actions.svelte";
  import type {VAction} from "./model";

  let {actions}: {actions: VAction[]} = $props();
  const disabled = $derived(actions.filter((a) => a.disabled && a.disabledReason));
</script>

<div>
  <div class="flex flex-wrap items-center gap-2">
    {#each actions as a (a.id)}
      <span title={a.disabled ? a.disabledReason : undefined} data-action={a.id}>
        <Button variant={a.kind === "command" ? "primary" : "outline"} disabled={a.disabled} onclick={() => runAction(a)}>{a.label}</Button>
      </span>
    {/each}
  </div>
  {#each disabled as a (a.id)}
    <p class="mt-1.5 text-xs text-muted">{a.label}: {a.disabledReason}</p>
  {/each}
</div>
