<script lang="ts">
  import type {DiffRow} from "./diff";
  import type {Line} from "./highlight";
  import {scrollable} from "./scrollable";

  let {rows, side, labels, id}: {rows: DiffRow[]; side: "left" | "right" | "both"; labels: string[]; id: string} = $props();

  type Shown = {kind: "same" | "del" | "ins"; line: Line} | {kind: "gap"; count: number} | {kind: "blank"};

  function sideOf(list: DiffRow[], at: "left" | "right"): Shown[] {
    return list.map((r) => {
      if (r.kind === "gap") {
        return r;
      }
      const line = r[at];
      if (!line) {
        return {kind: "blank"};
      }
      const changed = at === "left" ? "del" : "ins";
      return {kind: r.kind === "same" ? "same" : changed, line};
    });
  }

  /** Runs of changed rows as all their old lines, then all their new ones. */
  function unified(list: DiffRow[]): Shown[] {
    const out: Shown[] = [];
    let added: Shown[] = [];
    for (const r of list) {
      if (r.kind === "change") {
        if (r.left) {
          out.push({kind: "del", line: r.left});
        }
        if (r.right) {
          added.push({kind: "ins", line: r.right});
        }
        continue;
      }
      out.push(...added, r.kind === "gap" ? r : {kind: "same", line: r.left});
      added = [];
    }
    return [...out, ...added];
  }

  const shown = $derived(side === "both" ? unified(rows) : sideOf(rows, side));
</script>

{#snippet code(line: Line)}{#each line as piece, j (j)}<span class={piece.class}>{piece.text}</span>{/each}{"\n"}{/snippet}

<div class="min-w-0">
  <p {id} class="flex flex-wrap gap-x-4 mb-1 text-xs text-muted">
    {#each labels as label, i (i)}<span dir="auto" class="break-words"
        ><span aria-hidden="true" class="font-mono me-1">{side === "right" || i === 1 ? "+" : "−"}</span>{label}</span
      >{" "}{/each}
  </p>
  <div
    role="group"
    aria-labelledby={id}
    {@attach scrollable}
    dir="ltr"
    class="overflow-x-auto rounded border border-border bg-bg py-2 focus-visible:outline-2 focus-visible:outline-accent"
  >
    <pre class="font-mono text-xs leading-relaxed w-max min-w-full"><code
        >{#each shown as row, i (i)}{#if row.kind === "gap"}<span class="block px-3 bg-surface text-muted select-none"
              >{row.count} unchanged {row.count === 1 ? "line" : "lines"}{"\n"}</span
            >{:else if row.kind === "blank"}<span class="block min-h-[1lh] bg-surface" aria-hidden="true"></span
            >{:else if row.kind === "del"}<del class="block no-underline ps-6 pe-3 relative bg-destructive/15 before:content-['−'] before:absolute before:start-2 before:text-destructive"
              >{@render code(row.line)}</del
            >{:else if row.kind === "ins"}<ins class="block no-underline ps-6 pe-3 relative bg-success/15 before:content-['+'] before:absolute before:start-2 before:text-success"
              >{@render code(row.line)}</ins
            >{:else}<span class="block ps-6 pe-3">{@render code(row.line)}</span>{/if}{/each}</code
      ></pre>
  </div>
</div>
