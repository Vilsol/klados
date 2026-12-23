<script lang="ts">
  import type {ValueLink} from "../model";
  import {hostPath, isWebUrl} from "./format";
  import Icon from "./Icon.svelte";

  // An external URL. Only http(s) is a link; the host marks anything else
  // unsafe and it draws as text. The desktop opens links through the host
  // (onexternal); without a handler the anchor opens a new tab itself.
  let {value, onexternal}: {value: ValueLink; onexternal?: (url: string) => void} = $props();
  const url = $derived(value.url ?? "");
  const safe = $derived(value.safe !== false && isWebUrl(url));
  /** Always where it leads: the text and the tooltip may name another site. */
  const title = $derived([value.tooltip, url].filter(Boolean).join("\n"));
  const text = $derived(value.text ?? (safe ? hostPath(url) : url));
</script>

{#if safe}
  <a
    href={url}
    target="_blank"
    rel="noopener noreferrer"
    class="inline-flex items-center gap-1 text-accent hover:underline rounded-sm focus-visible:outline-2 focus-visible:outline-accent"
    {title}
    onclick={(e) => {
      e.stopPropagation();
      if (onexternal) {
        e.preventDefault();
        onexternal(url);
      }
    }}>{text}<Icon name="external-link" size="xs" /></a
  >
{:else}
  <span {title}>{text}</span>
{/if}
