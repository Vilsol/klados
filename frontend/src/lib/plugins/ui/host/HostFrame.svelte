<script lang="ts">
  import type {Snippet} from "svelte";

  // The box of a host block, and the rules of a panel (24 px targets, a focus
  // ring) for the app's component in it. A tall one has a height of its own,
  // and takes what the panel has left. The caption is klados' own word on what
  // is shown, for what is not the panel's own object or takes input.
  let {
    label,
    caption = false,
    tall = false,
    own = false,
    notice = "",
    tools,
    children,
  }: {
    label: string;
    caption?: boolean;
    tall?: boolean;
    /** Its content is a tool of the app (a log viewer, an editor) that each renderer draws its own way: a11y.json leaves it out. */
    own?: boolean;
    notice?: string;
    tools?: Snippet;
    children: Snippet;
  } = $props();
</script>

<section
  aria-label={label}
  class="host w-full min-w-0 flex flex-col {tall ? 'h-[60vh] min-h-64 grow rounded border border-border bg-bg overflow-hidden' : 'flow'}"
  data-host-block
>
  {#if caption || tall}
    <div class="shrink-0 flex flex-wrap items-center gap-x-3 py-1 text-xs {tall ? 'px-3 border-b border-border bg-surface' : 'text-muted'}">
      <span class="min-w-0 break-words" dir="auto">{label}</span>
      {@render tools?.()}
    </div>
  {/if}
  {#if notice}<p role="status" class="shrink-0 py-1 text-xs text-warning {tall ? 'px-3' : ''} break-words">{notice}</p>{/if}
  <div data-host-own={own || undefined} class={tall ? "flex-1 min-h-0" : "min-w-0"}>{@render children()}</div>
</section>

<style>
  .host :global(button) {
    min-width: 24px;
    min-height: 24px;
  }
  /* The app's panels bring the padding of a tab; here the panel has its own. */
  .flow :global(.p-4) {
    padding: 0;
  }
  /* Old data is named as such, not dimmed below what can be read. */
  .host :global(.opacity-60) {
    opacity: 1;
  }
  .host :global(:is(button, input, a, [tabindex="0"]):focus-visible) {
    outline: 2px solid var(--color-accent);
    outline-offset: -2px;
  }
</style>
