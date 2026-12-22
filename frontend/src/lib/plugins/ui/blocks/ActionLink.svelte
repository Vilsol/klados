<script lang="ts">
  import type {Snippet} from "svelte";
  import type {Action} from "../model";
  import {isWebUrl} from "../values/format";
  import {getPanel} from "./context";

  // The onClick of a card or a stat tile: its text as a link. The parent runs
  // the action. A disabled one stays reachable and says why.
  let {action, class: cls = "", children}: {action?: Action; class?: string; children: Snippet} = $props();
  const panel = getPanel();
  const unsafe = $derived(action?.kind === "external" && (action.safe === false || !isWebUrl(action.url ?? "")));
  const off = $derived(action?.disabled || unsafe);
  const title = $derived.by(() => {
    if (unsafe) {
      return `Not a web address: ${action?.url ?? ""}`;
    }
    return off ? action?.disabledReason : (action?.url ?? action?.label);
  });
</script>

{#if action && panel.on.onaction}
  <button
    type="button"
    role="link"
    class="text-start rounded-sm focus-visible:outline-2 focus-visible:outline-accent {off
      ? 'text-muted cursor-not-allowed'
      : 'text-accent hover:underline cursor-pointer'} {cls}"
    aria-disabled={off ? "true" : undefined}
    {title}
    onclick={() => {
      if (!off) {
        panel.on.onaction?.(action);
      }
    }}>{@render children()}</button
  >
{:else}
  {@render children()}
{/if}
