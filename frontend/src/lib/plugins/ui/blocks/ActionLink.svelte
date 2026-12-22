<script lang="ts">
  import type {Snippet} from "svelte";
  import type {Action} from "../model";
  import {whyOff} from "../actions/state";
  import {getPanel} from "./context";

  // The onClick of a card or a stat tile: its text as a link. The parent runs
  // the action. A disabled one stays reachable and says why.
  let {action, class: cls = "", children}: {action?: Action; class?: string; children: Snippet} = $props();
  const panel = getPanel();
  const off = $derived(action && whyOff(action));
</script>

{#if action && panel.runner.can(action)}
  <button
    type="button"
    role="link"
    class="text-start rounded-sm focus-visible:outline-2 focus-visible:outline-accent {off
      ? 'text-muted cursor-not-allowed'
      : 'text-accent hover:underline cursor-pointer'} {cls}"
    aria-disabled={off ? "true" : undefined}
    title={off ?? action.url ?? action.label}
    onclick={() => panel.runner.run(action)}>{@render children()}</button
  >
{:else}
  {@render children()}
{/if}
