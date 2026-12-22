<script lang="ts">
  import {getPanel} from "../blocks/context";
  import type {Action} from "../model";
  import ActionButton from "./ActionButton.svelte";
  import ActionMenu from "./ActionMenu.svelte";
  import {keepFocusNear} from "./focus.svelte";
  import type {RowObject} from "./host";

  // Actions in a row: the first few as buttons, a primary one before the
  // others, the rest in a menu.
  let {
    actions,
    row,
    inline = 3,
    small = false,
    align = "start",
    more = "More actions",
    blocked,
    onrun,
  }: {
    actions: Action[];
    row?: RowObject;
    inline?: number;
    small?: boolean;
    align?: "start" | "end";
    more?: string;
    /** Why none of them can run now. */
    blocked?: string;
    /** Runs them another way than for row. */
    onrun?: (action: Action) => void;
  } = $props();
  const {runner} = getPanel();
  const shown = $derived.by(() => {
    const drawn = actions.filter((a) => runner.can(a));
    return [...drawn.filter((a) => a.intent === "primary"), ...drawn.filter((a) => a.intent !== "primary")];
  });
  let bar = $state<HTMLElement>();
  keepFocusNear(
    () => bar,
    () => shown,
  );
</script>

{#if shown.length > 0}
  <div bind:this={bar} class="flex items-center gap-2 min-w-0 {small ? '' : 'flex-wrap'} {align === 'end' ? 'justify-end' : ''}">
    {#each shown.slice(0, inline) as action (action.k)}
      <ActionButton {action} {row} {small} {blocked} {onrun} />
    {/each}
    {#if shown.length > inline}
      <ActionMenu actions={shown.slice(inline)} {row} {small} {blocked} {onrun} name={more} />
    {/if}
  </div>
{/if}
