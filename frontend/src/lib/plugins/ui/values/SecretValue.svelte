<script lang="ts">
  import type {ValueSecret} from "../model";
  import {decodeSecretValue, type SecretText, secretStart} from "./format";
  import Icon from "./Icon.svelte";

  // Masked until revealed. The value is never in the model: reveal (from the
  // parent) fetches it at each click, and it is nowhere but in shown. That is
  // dropped when the parent takes reveal back, since nobody looks at the panel
  // then, when the Secret changes, and with this component.
  let {
    value,
    reveal,
    oncopy,
  }: {
    value: ValueSecret;
    reveal?: (secret: ValueSecret, copy: boolean) => Promise<string>;
    oncopy?: (text: string) => void | Promise<void>;
  } = $props();

  let shown = $state.raw<SecretText | null>(null);
  let busy = $state(false);
  let copied = $state(false);
  let failed = $state<string | null>(null);
  const key = $derived(value.key ?? "");
  const what = $derived(JSON.stringify([value.namespace, value.name, value.key, value.rev]));
  const start = $derived(shown && secretStart(shown));

  // Another one after each of those: an answer to what was asked before is late.
  let round = 0;
  $effect(() => {
    void what;
    void !reveal;
    return () => {
      round++;
      shown = null;
      busy = false;
      failed = null;
    };
  });

  async function read(copy: boolean, use: (b64: string) => void | Promise<void>) {
    if (!reveal || busy) {
      return;
    }
    const mine = round;
    busy = true;
    failed = null;
    try {
      const b64 = await reveal(value, copy);
      if (mine === round) {
        await use(b64);
      }
    } catch (e) {
      if (mine === round) {
        failed = e instanceof Error ? e.message : String(e);
      }
    } finally {
      if (mine === round) {
        busy = false;
      }
    }
  }

  const toggle = () =>
    shown
      ? (shown = null)
      : read(false, (b64) => {
          shown = decodeSecretValue(b64, value.decode);
        });

  const copy = () =>
    read(true, async (b64) => {
      const v = decodeSecretValue(b64, value.decode);
      // Not text: copy the base64, the only text that carries the bytes exactly.
      await oncopy?.(v.isText ? v.text : b64);
      copied = true;
      setTimeout(() => {
        copied = false;
      }, 1500);
    });

  const button =
    "shrink-0 inline-flex items-center justify-center min-w-6 min-h-6 rounded text-muted hover:text-fg hover:bg-surface-hover cursor-pointer focus-visible:outline-2 focus-visible:outline-accent";
</script>

<span class="inline-flex items-start gap-1 max-w-full" title={value.tooltip}>
  <span class="min-w-0 min-h-6 flex flex-col justify-center">
    {#if !start}
      <span class="font-mono">••••••</span>
    {:else if start.text === ""}
      <span class="text-muted italic">(empty)</span>
    {:else}
      <span dir="auto" class="font-mono whitespace-pre-wrap break-all {start.note ? 'text-muted' : ''}">{start.text}</span>
      {#if start.note}<span class="text-xs text-muted">{start.note}</span>{/if}
    {/if}
  </span>
  {#if failed}
    <span class="text-xs font-semibold text-destructive self-center" role="img" aria-label="Error" title={failed}>!</span>
  {/if}
  {#if reveal}
    <button
      type="button"
      class={button}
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
        class={button}
        aria-label={copied ? `Copied value of ${key}` : `Copy value of ${key}`}
        title={copied ? "Copied" : "Copy"}
        onclick={(e) => {
          e.stopPropagation();
          copy();
        }}><Icon name={copied ? "check" : "copy"} size="xs" /></button
      >
    {/if}
  {/if}
</span>
