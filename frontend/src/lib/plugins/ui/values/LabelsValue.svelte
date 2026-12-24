<script lang="ts">
  import type {ValueLabels} from "../model";
  import Icon from "./Icon.svelte";
  import MoreEntries from "./MoreEntries.svelte";

  // key=value chips, each with copy. With filterLink and a gvr, a chip opens
  // the list of that kind filtered by its label (through the parent).
  let {
    value,
    oncopy,
    onfilter,
    onmore,
  }: {
    value: ValueLabels;
    oncopy?: (text: string) => void;
    onfilter?: (gvr: string, key: string, value: string) => void;
    onmore?: (k: string, next: string) => void;
  } = $props();
  const filter = $derived(value.filterLink !== false && value.gvr && onfilter ? onfilter : undefined);
</script>

<ul role="list" class="flex flex-wrap gap-1.5" title={value.tooltip}>
  {#each value.items ?? [] as item (item.key)}
    <li class="inline-flex max-w-full items-center text-xs font-mono bg-bg border border-border rounded">
      {#if filter && value.gvr}
        {@const gvr = value.gvr}
        <button
          type="button"
          class="min-w-0 break-words text-start px-2 py-0.5 min-h-6 rounded-s cursor-pointer hover:bg-surface-hover focus-visible:outline-2 focus-visible:outline-accent"
          title="List {gvr} with {item.key}={item.value}"
          onclick={(e) => {
            e.stopPropagation();
            filter(gvr, item.key, item.value);
          }}><span class="text-accent">{item.key}</span><span class="text-muted">=</span>{item.value}</button
        >
      {:else}
        <span class="min-w-0 break-words px-2 py-0.5"><span class="text-accent">{item.key}</span><span class="text-muted">=</span>{item.value}</span>
      {/if}
      {#if oncopy}
        <button
          type="button"
          class="shrink-0 inline-flex items-center justify-center min-w-6 min-h-6 rounded-e text-muted hover:text-fg hover:bg-surface-hover cursor-pointer focus-visible:outline-2 focus-visible:outline-accent"
          aria-label="Copy {item.key}={item.value}"
          title="Copy"
          onclick={(e) => {
            e.stopPropagation();
            oncopy(`${item.key}=${item.value}`);
          }}><Icon name="copy" size="xs" /></button
        >
      {/if}
    </li>
  {/each}
  {#if value.more}
    <MoreEntries {value} {onmore} />
  {/if}
</ul>
