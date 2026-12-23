<script lang="ts">
  import type {RichInline} from "../model";
  import {hostPath, isWebUrl} from "../values/format";
  import ImageValue from "../values/ImageValue.svelte";
  import {getPanel} from "./context";
  import RichInlines from "./RichInlines.svelte";

  let {inlines = []}: {inlines?: RichInline[]} = $props();
  const panel = getPanel();

  const plain = (list: RichInline[]): string => list.map((i) => (i.kind === "link" ? plain(i.inlines ?? []) : (i.text ?? ""))).join("");

  /** Where a link leads, unless its text already says so. */
  function target(link: RichInline): string {
    const url = link.href ?? "";
    const place = isWebUrl(url) ? new URL(url).host : url;
    const text = (link.text ?? "") + plain(link.inlines ?? []);
    return text === url || text === hostPath(url) || text === place ? "" : ` (${place})`;
  }
  function parses(url: string | undefined): url is string {
    return url !== undefined && isWebUrl(url) && URL.canParse(url);
  }
</script>

{#each inlines as inline, i (i)}{#if inline.kind === "break"}<br />{:else if inline.kind === "code"}<code
      class="font-mono text-[0.9em] bg-surface-hover rounded px-1 break-words">{inline.text}</code
    >{:else if inline.kind === "image"}<ImageValue value={{t: "image", src: inline.src, alt: inline.text, size: "l"}} />{:else if inline.kind === "link"}{#snippet content()}{inline.text}<RichInlines
        inlines={inline.inlines}
      />{/snippet}{#if inline.safe !== false && parses(inline.href)}{@const url = inline.href}<a
        href={url}
        target="_blank"
        rel="noopener noreferrer"
        title={url}
        class="text-accent underline rounded-sm focus-visible:outline-2 focus-visible:outline-accent"
        onclick={(e) => {
          if (panel.on.onexternal) {
            e.preventDefault();
            panel.on.onexternal(url);
          }
        }}>{@render content()}</a
      ><span class="text-muted">{target(inline)}</span>{:else}{@render content()}{#if inline.href}<span class="text-muted">{` (${inline.href})`}</span
        >{/if}{/if}{:else}{#snippet text()}{#if inline.em}<em>{inline.text}</em>{:else}{inline.text}{/if}{/snippet}{#if inline.strong}<strong
        class="font-semibold">{@render text()}</strong
      >{:else}{@render text()}{/if}{/if}{/each}
