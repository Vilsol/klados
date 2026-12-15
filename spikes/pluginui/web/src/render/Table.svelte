<script lang="ts">
  import SectionHeader from "$ui/SectionHeader.svelte";
  import type {VTable} from "./model";
  import Value from "./Value.svelte";

  let {table: t}: {table: VTable} = $props();
  const align = (a?: string) => (a === "end" ? "text-right" : "text-left");
</script>

<div>
  {#if t.title}<SectionHeader>{t.title}</SectionHeader>{/if}
  <div class="overflow-x-auto rounded border border-border">
    <table class="w-full text-sm border-collapse">
      <thead>
        <tr class="bg-surface text-xs font-semibold uppercase tracking-wider text-muted border-b border-border">
          {#each t.columns as c, i (i)}
            <th class="px-3 py-1.5 font-semibold whitespace-nowrap {align(c.align)}">{c.label}</th>
          {/each}
        </tr>
      </thead>
      <tbody>
        {#each t.rows as row (row.key)}
          <tr class="border-b border-border/40 last:border-b-0 hover:bg-surface-hover">
            {#each row.cells as cell, i (i)}
              <td class="px-3 py-1.5 align-top {align(t.columns[i]?.align)}"><Value value={cell} /></td>
            {/each}
          </tr>
        {:else}
          <tr>
            <td colspan={t.columns.length} class="px-3 py-6 text-center text-sm text-muted">{t.empty || "No rows"}</td>
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
  {#if t.truncated}
    <p class="mt-1.5 text-xs text-muted">Showing {t.rows.length} of {t.total}</p>
  {/if}
  {#if t.footer}
    <p class="mt-1.5 text-xs text-muted">{t.footer}</p>
  {/if}
</div>
