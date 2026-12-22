<script lang="ts" module>
  import type {Line} from "./highlight";

  interface Kept {
    ids: number[];
    texts: string[];
    next: number;
  }

  /** Ids that lines before and after a change keep, so that their elements, and a selection in them, stay. */
  function keepIds(prev: Kept, texts: string[]): Kept {
    let head = 0;
    while (head < texts.length && head < prev.texts.length && texts[head] === prev.texts[head]) {
      head++;
    }
    let tail = 0;
    while (tail < Math.min(texts.length, prev.texts.length) - head && texts.at(-1 - tail) === prev.texts.at(-1 - tail)) {
      tail++;
    }
    let next = prev.next;
    const fresh = Array.from({length: texts.length - head - tail}, () => next++);
    return {ids: [...prev.ids.slice(0, head), ...fresh, ...prev.ids.slice(prev.ids.length - tail)], texts, next};
  }
</script>

<script lang="ts">
  import {lineText} from "./highlight";
  import {scrollable} from "./scrollable";

  // Lines of code, all of them in the document. More than a few thousand are
  // one piece of text: an element per line would cost more than it gives.
  let {lines, wrap = false, tall = false, plain = false, label}: {lines: Line[]; wrap?: boolean; tall?: boolean; plain?: boolean; label: string} = $props();
  const texts = $derived(lines.map(lineText));
  const single = $derived(lines.length > 5000);

  let kept: Kept = {ids: [], texts: [], next: 0};
  const ids = $derived.by(() => {
    kept = keepIds(kept, single ? [] : texts);
    return kept.ids;
  });
</script>

<div
  role="group"
  aria-label={label}
  {@attach scrollable}
  dir="ltr"
  class="w-full overflow-auto px-3 py-2 focus-visible:outline-2 focus-visible:outline-accent {plain ? '-outline-offset-2' : 'rounded border border-border bg-bg'} {tall ? 'max-h-[70vh]' : ''}"
>
  <pre class="font-mono text-xs leading-relaxed {wrap ? 'whitespace-pre-wrap break-words' : 'w-max min-w-full'}"><code
      >{#if single}{texts.join("\n")}{:else}{#each lines as line, i (ids[i])}<span class="block min-h-[1lh]"
            >{#each line as piece, j (j)}<span class={piece.class}>{piece.text}</span>{/each}{"\n"}</span
          >{/each}{/if}</code
    ></pre>
</div>
