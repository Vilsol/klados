<script lang="ts">
  import {Icon} from "../values";
  import {formatUnit} from "../values/format";
  import type {BlockCode} from "../model";
  import CodeLines from "./CodeLines.svelte";
  import {getPanel} from "./context";
  import {beginning, highlight, lineCount, withoutLastBreak} from "./highlight";

  // The model has the beginning of a long text (size). The whole is asked for
  // when somebody wants it, or sees it and the model has none of it.
  let {block}: {block: BlockCode} = $props();
  const panel = getPanel();
  const max = $derived(block.maxLines ?? 30);
  const wanted = $derived(block.size === undefined ? undefined : `${block.size} ${block.sum}`);
  let got = $state.raw<{version: string; text: string}>();
  let failure = $state("");
  let busy = $state(false);

  const open = $derived(panel.memory.showAll(block.k));
  // While all of it is shown the last text stays until the new one is there.
  const whole = $derived(
    wanted === undefined ? withoutLastBreak(block.text) : got && (got.version === wanted || open || !block.text) ? withoutLastBreak(got.text) : undefined,
  );
  const head = $derived(beginning(whole ?? block.text ?? "", max));
  const long = $derived(wanted !== undefined || head.length < (whole?.length ?? 0));
  const all = $derived(long && open);
  const lines = $derived(highlight(all && whole !== undefined ? whole : withoutLastBreak(head), block.language));
  const count = $derived(block.lines ?? lineCount(whole ?? ""));
  const size = $derived(formatUnit(block.size ?? whole?.length ?? 0, "bytes"));
  const extent = $derived(count > max ? `${count} lines` : size);
  const language = $derived(block.language === "text" ? "plain" : block.language);

  /** The text as it is now, whole. */
  async function read(): Promise<string> {
    const version = wanted;
    if (version === undefined || got?.version === version) {
      return got && version ? got.text : (block.text ?? "");
    }
    const text = panel.on.actionHost?.text;
    if (!text) {
      throw new Error("this place shows only the beginning of the text");
    }
    busy = true;
    try {
      const it = {version, text: await text(block.k)};
      if (version === wanted) {
        got = it;
        failure = "";
      }
      return it.text;
    } finally {
      busy = false;
    }
  }

  async function show(): Promise<void> {
    try {
      await read();
    } catch (e) {
      failure = e instanceof Error ? e.message : String(e);
    }
  }

  let seen = $state(false);
  $effect(() => {
    if (wanted !== undefined && got?.version !== wanted && (all || (seen && !block.text))) {
      void show();
    }
  });

  function whenSeen(node: Element) {
    const watch = new IntersectionObserver((entries) => {
      seen = entries.some((e) => e.isIntersecting);
    });
    watch.observe(node);
    return () => watch.disconnect();
  }

  async function copy(): Promise<void> {
    try {
      await panel.on.oncopy?.(await read());
      copied = true;
      setTimeout(() => {
        copied = false;
      }, 1500);
    } catch (e) {
      failure = `It could not be copied: ${e instanceof Error ? e.message : e}`;
    }
  }
  let copied = $state(false);
</script>

{#snippet copyButton()}
  {#if panel.on.oncopy}
    <button
      type="button"
      class="inline-flex items-center justify-center min-w-6 min-h-6 rounded text-muted hover:text-fg hover:bg-surface cursor-pointer focus-visible:outline-2 focus-visible:outline-accent"
      aria-label={copied ? "Copied" : `Copy ${block.title || "the whole text"}`}
      title={copied ? "Copied" : "Copy"}
      onclick={copy}><Icon name={copied ? "check" : "copy"} size="xs" /></button
    >
  {/if}
{/snippet}

<div class="w-full flex flex-col items-start min-w-0 {block.title ? 'bg-surface border border-border rounded-lg overflow-hidden' : 'gap-1'}">
  {#if block.title}
    <div class="w-full flex items-center gap-2 ps-3 pe-1 py-0.5 border-b border-border bg-surface-hover">
      <span dir="auto" class="min-w-0 flex-1 [overflow-wrap:anywhere] text-xs font-medium font-mono">{block.title}</span>
      {#if wanted !== undefined}<span class="shrink-0 text-xs text-muted">{size}</span>{/if}
      {#if language}<span class="shrink-0 text-xs text-muted">{language}</span>{/if}
      {@render copyButton()}
    </div>
  {/if}
  {#if wanted !== undefined && !block.text && whole === undefined}
    <!-- As high as it will be, so that nothing moves when it comes. -->
    <div {@attach whenSeen} class="w-full px-3 py-2 text-xs leading-relaxed text-muted" style:min-height="calc({Math.min(count, max)}lh + 1rem)">
      {failure || "Loading…"}
    </div>
  {:else}
    <CodeLines {lines} wrap={block.wrap} tall={all} plain={Boolean(block.title)} label={block.title || (block.language && block.language !== "text" ? `Code (${block.language})` : "Code")} />
  {/if}
  {#if long}
    <div class="flex items-center gap-1 {block.title ? 'px-2' : ''}">
      <button
        type="button"
        class="text-xs text-accent min-h-6 px-1 cursor-pointer hover:underline rounded-sm focus-visible:outline-2 focus-visible:outline-accent"
        aria-busy={busy || undefined}
        onclick={() => {
          failure = "";
          panel.memory.setShowAll(block.k, !all);
        }}>{all ? `Show the first ${count > max ? `${max} lines` : "part"}` : `Show all ${extent}`}</button
      >
      {#if !block.title && wanted !== undefined}{@render copyButton()}{/if}
    </div>
  {/if}
  {#if failure}<p role="status" class="text-xs text-warning break-words {block.title ? 'px-3 pb-1' : ''}">{failure}</p>{/if}
  {#if block.truncated && wanted === undefined}<p class="text-xs text-muted {block.title ? 'px-3 pb-1' : ''}">The text is longer than shown here.</p>{/if}
</div>
