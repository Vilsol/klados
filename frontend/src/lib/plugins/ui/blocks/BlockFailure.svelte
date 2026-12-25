<script lang="ts">
  import {copyText} from "@klados/ui/clipboard";
  import {confirmDiscardEdits, keepTyped, trackUnsavedEdits, type Typed} from "@klados/ui/edits";
  import {onMount, untrack} from "svelte";
  import {BUTTONS} from "../inputs/styles";
  import type {Block} from "../model";
  import BlockState from "./BlockState.svelte";

  // A component threw. The block's next model gets a fresh try, with what was typed: but
  // only once, as it may be that what it broke with.
  let {block, error, typed, again}: {block: Block; error: unknown; typed: Typed[]; again: (untaken: () => Typed[]) => void} = $props();
  const failed = untrack(() => block);
  const stuck = $derived(typed.some((t) => t.again || !t.of));
  let element = $state<HTMLElement>();
  let copied = $state(-1);
  let given = false;

  onMount(() => {
    const offs = typed.map((t) => trackUnsavedEdits(element as HTMLElement, () => !given, () => t));
    return () => offs.forEach((off) => void off());
  });
  $effect(() => {
    if (block !== failed && !stuck) {
      untrack(anew);
    }
  });

  function anew() {
    given = true;
    again(keepTyped(typed.filter((t) => t.of && !t.again)));
  }

  function copy(i: number) {
    copyText(typed[i].text).then(
      () => (copied = i),
      () => (copied = -1),
    );
  }
</script>

<BlockState type={block.t} state="error" error={error instanceof Error ? error.message : String(error)} />
{#if typed.length > 0}
  <div bind:this={element} class="flex flex-wrap gap-2 mt-2">
    {#each typed as t, i (i)}
      <button type="button" class={BUTTONS.default} onclick={() => copy(i)}>{copied === i ? "Copied" : typed.length > 1 ? `Copy your ${t.name}` : "Copy what you typed"}</button>
    {/each}
    {#if stuck}<button type="button" class={BUTTONS.default} onclick={() => confirmDiscardEdits(element) && anew()}>Open it again</button>{/if}
  </div>
{/if}
