<script lang="ts">
  import type {ValueSecret} from "../model";
  import {decodeSecretValue} from "./format";
  import Icon from "./Icon.svelte";

  // Masked until revealed. The value is never in the model: reveal (from the
  // parent) fetches its base64 data, which this component keeps for at most
  // HIDE_MS and drops when it unmounts.
  const HIDE_MS = 60_000;

  let {
    value,
    reveal,
    oncopy,
  }: {
    value: ValueSecret;
    reveal?: (secret: ValueSecret) => Promise<string>;
    oncopy?: (text: string) => void;
  } = $props();

  let shown = $state<{text: string; isText: boolean; b64: string} | null>(null);
  let busy = $state(false);
  let failed = $state<string | null>(null);
  let timer: ReturnType<typeof setTimeout> | undefined;
  const key = $derived(value.key ?? "");

  $effect(() => () => clearTimeout(timer));

  async function fetchValue(): Promise<{text: string; isText: boolean; b64: string} | null> {
    if (!reveal) {
      return null;
    }
    busy = true;
    failed = null;
    try {
      const b64 = await reveal(value);
      return {...decodeSecretValue(b64, value.decode), b64};
    } catch (e) {
      failed = e instanceof Error ? e.message : String(e);
      return null;
    } finally {
      busy = false;
    }
  }

  async function toggle() {
    if (shown) {
      hide();
      return;
    }
    shown = await fetchValue();
    clearTimeout(timer);
    timer = setTimeout(hide, HIDE_MS);
  }

  function hide() {
    clearTimeout(timer);
    shown = null;
  }

  async function copy() {
    const v = shown ?? (await fetchValue());
    if (v && oncopy) {
      // Not text: copy the base64, the only text that carries the bytes exactly.
      oncopy(v.isText ? v.text : v.b64);
    }
  }
</script>

<span class="inline-flex items-center gap-1" title={value.tooltip}>
  <span class="font-mono break-all {shown && !shown.isText ? 'text-muted' : ''}">{shown ? shown.text : "••••••"}</span>
  {#if failed}
    <span class="text-xs font-semibold text-destructive" role="img" aria-label="Error" title={failed}>!</span>
  {/if}
  {#if reveal}
    <button
      type="button"
      class="inline-flex items-center justify-center min-w-6 min-h-6 rounded text-muted hover:text-fg hover:bg-surface-hover cursor-pointer focus-visible:outline-2 focus-visible:outline-accent"
      aria-label="{shown ? 'Hide' : 'Reveal'} value of {key}"
      aria-busy={busy}
      title={shown ? "Hide" : "Reveal"}
      onclick={(e) => {
        e.stopPropagation();
        toggle();
      }}><Icon name={shown ? "eye-off" : "eye"} size="xs" /></button
    >
    {#if oncopy}
      <button
        type="button"
        class="inline-flex items-center justify-center min-w-6 min-h-6 rounded text-muted hover:text-fg hover:bg-surface-hover cursor-pointer focus-visible:outline-2 focus-visible:outline-accent"
        aria-label="Copy value of {key}"
        title="Copy"
        onclick={(e) => {
          e.stopPropagation();
          copy();
        }}><Icon name="copy" size="xs" /></button
      >
    {/if}
  {/if}
</span>
