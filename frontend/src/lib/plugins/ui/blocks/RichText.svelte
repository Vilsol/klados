<script lang="ts">
  import type {RichBlock, RichText} from "../model";
  import CodeLines from "./CodeLines.svelte";
  import {getPlacement, headingTag} from "./context";
  import {highlight, withoutLastBreak} from "./highlight";
  import RichInlines from "./RichInlines.svelte";
  import {scrollable} from "./scrollable";

  // Rich text the host parsed. It has no k: paragraphs are matched by place.
  let {doc}: {doc: RichText} = $props();
  const placement = getPlacement();

  function levelsIn(blocks: RichBlock[], out: Set<number>): Set<number> {
    for (const b of blocks) {
      if (b.kind === "heading") {
        out.add(b.level ?? 4);
      }
      levelsIn([...(b.blocks ?? []), ...(b.items ?? []).flat()], out);
    }
    return out;
  }
  // The text's own levels, closed up and put under the heading it stands
  // below, so that the page's headings come in order.
  const levels = $derived([...levelsIn(doc.blocks, new Set())].sort((a, b) => a - b));
</script>

{#snippet blocks(list: RichBlock[])}
  {#each list as b, i (i)}
    {#if b.kind === "heading"}
      <svelte:element this={headingTag(placement.level + Math.max(0, levels.indexOf(b.level ?? 4)))} dir="auto" class="font-semibold break-words"
        ><RichInlines inlines={b.inlines} /></svelte:element
      >
    {:else if b.kind === "paragraph"}
      <p dir="auto" class="break-words"><RichInlines inlines={b.inlines} /></p>
    {:else if b.kind === "list"}
      <svelte:element this={b.ordered ? "ol" : "ul"} role="list" start={b.start} class="ps-5 flex flex-col gap-1 {b.ordered ? 'list-decimal' : 'list-disc'}">
        {#each b.items ?? [] as item, j (j)}
          <li>{@render blocks(item)}</li>
        {/each}
      </svelte:element>
    {:else if b.kind === "code"}
      <CodeLines lines={highlight(withoutLastBreak(b.text), b.language)} label="Code" />
    {:else if b.kind === "quote"}
      <blockquote class="border-s-2 border-border ps-3 text-muted flex flex-col gap-2">{@render blocks(b.blocks ?? [])}</blockquote>
    {:else if b.kind === "rule"}
      <hr class="border-border" />
    {:else if b.kind === "table"}
      <div class="overflow-x-auto rounded-sm focus-visible:outline-2 focus-visible:outline-accent" role="group" aria-label="Table" {@attach scrollable}>
        <table class="text-xs">
          <thead>
            <tr>
              {#each b.header ?? [] as cell, j (j)}
                <th scope="col" dir="auto" class="px-2 py-1.5 text-start font-medium text-muted"><RichInlines inlines={cell} /></th>
              {/each}
            </tr>
          </thead>
          <tbody>
            {#each b.rows ?? [] as row, j (j)}
              <tr class="border-t border-border">
                {#each row as cell, c (c)}
                  <td dir="auto" class="px-2 py-1.5 align-top"><RichInlines inlines={cell} /></td>
                {/each}
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  {/each}
{/snippet}

<div class="flex flex-col gap-2 text-sm min-w-0 max-w-prose">{@render blocks(doc.blocks)}</div>
