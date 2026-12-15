<script lang="ts">
  import SectionHeader from "$ui/SectionHeader.svelte";
  import Actions from "./Actions.svelte";
  import Block from "./Block.svelte";
  import {TONE_TEXT} from "./format";
  import type {VBlock} from "./model";
  import Table from "./Table.svelte";
  import Value from "./Value.svelte";

  let {block: b}: {block: VBlock} = $props();
</script>

{#if b.type === "section"}
  <section>
    {#if b.title}<SectionHeader>{b.title}</SectionHeader>{/if}
    <div class="space-y-4">
      {#each b.blocks ?? [] as child, i (i)}
        <Block block={child} />
      {/each}
    </div>
  </section>
{:else if b.type === "fields" && b.inline}
  <div class="flex flex-wrap gap-x-8 gap-y-3">
    {#each b.fields ?? [] as f, i (i)}
      <div class="flex flex-col gap-1 min-w-0">
        <span class="text-xs text-muted">{f.label}</span>
        <span class="text-sm font-medium truncate"><Value value={f.value} /></span>
      </div>
    {/each}
  </div>
{:else if b.type === "fields"}
  <dl class="grid grid-cols-[minmax(6rem,max-content)_1fr] gap-x-4 gap-y-2 text-xs">
    {#each b.fields ?? [] as f, i (i)}
      <dt class="text-muted truncate">{f.label}</dt>
      <dd class="min-w-0 break-words"><Value value={f.value} /></dd>
    {/each}
  </dl>
{:else if b.type === "table" && b.table}
  <Table table={b.table} />
{:else if b.type === "text" && b.text}
  <p class="text-sm {b.text.tone ? TONE_TEXT[b.text.tone] : ''}" title={b.text.tooltip}>{b.text.text}</p>
{:else if b.type === "actions" && b.actions}
  <Actions actions={b.actions} />
{/if}
