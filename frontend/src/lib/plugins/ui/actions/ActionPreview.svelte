<script lang="ts">
  import {untrack} from "svelte";
  import type {ActionPreview} from "./host";
  import type {Asking} from "./runner.svelte";
  import Spinner from "./Spinner.svelte";
  import {ERROR_TEXT} from "../inputs/styles";
  import {BUTTON, SMALL} from "./styles";

  // What the question's action would change. The question does not wait for it.
  let {asking}: {asking: Asking} = $props();
  let preview = $state.raw<Promise<ActionPreview> | undefined>(
    untrack(() => (asking.question.preview === "show" || asking.previewed ? asking.preview?.() : undefined)),
  );

  function says({outcome, why, changes = [], object}: ActionPreview): string {
    const none = changes.length === 0 && !object;
    switch (outcome) {
      case "refused":
        return `The cluster would refuse this: ${why}`;
      case "unchecked":
        return `The cluster did not check this (${why})${none ? "; klados finds nothing that changes." : ". What klados works out that changes:"}`;
      default:
        return none ? "The cluster checked this: it changes nothing." : `The cluster checked this. ${object ? "The new object:" : "What changes:"}`;
    }
  }
  const BOX = "max-h-60 overflow-auto rounded border border-border bg-bg p-2 font-mono text-xs focus-visible:outline-2 focus-visible:outline-accent";
</script>

{#if preview}
  <div class="flex flex-col gap-2 min-w-0" data-action-preview>
    {#await preview}
      <p role="status" class="flex items-center gap-1.5 text-xs text-muted"><Spinner />Asking the cluster what would change…</p>
    {:then first}
      {#each [first, ...(first.then ?? [])] as shown, step (step)}
      {#if shown.of}<p dir="auto" class="text-xs font-semibold break-words">{shown.of}</p>{/if}
      <p role="status" class="text-xs break-words {shown.outcome === 'refused' ? ERROR_TEXT : 'text-muted'}">{says(shown)}</p>
      {#if shown.object}
        <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
        <pre tabindex="0" role="group" aria-label="The new object" class={BOX}>{shown.object}{shown.cut ? "\n…" : ""}</pre>
      {:else if shown.changes?.length}
        <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
        <div tabindex="0" role="group" aria-label="Changes" class={BOX}>
          {#each shown.changes as { path, op, before, after, hidden }, i (i)}
            <p class="text-muted break-all">{path}</p>
            {#if op !== "add"}<p class="break-all"><span aria-hidden="true">−&nbsp;</span><span class="sr-only">before:&nbsp;</span>{hidden ? "(hidden)" : before}</p>{/if}
            {#if op !== "remove"}<p class="break-all"><span aria-hidden="true">+&nbsp;</span><span class="sr-only">after:&nbsp;</span>{hidden ? "(hidden)" : after}</p>{/if}
          {/each}
          {#if shown.more}<p class="text-muted">{shown.more.toLocaleString()} more {shown.more === 1 ? "change" : "changes"}</p>{/if}
        </div>
      {/if}
      {/each}
    {:catch error}
      <p role="status" class="text-xs text-muted break-words">No preview: {error instanceof Error ? error.message : error}</p>
    {/await}
  </div>
{:else if asking.preview}
  <div><button type="button" class="{BUTTON.default} {SMALL}" onclick={() => (preview = asking.preview?.())}>Show what would change</button></div>
{/if}
