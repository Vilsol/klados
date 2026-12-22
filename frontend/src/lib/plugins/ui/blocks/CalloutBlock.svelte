<script lang="ts" module>
  import type {Tone} from "../model";

  const BOX: Record<Tone | "", string> = {
    "": "bg-surface border-border",
    neutral: "bg-surface border-border",
    ok: "bg-success/10 border-success/40",
    warn: "bg-warning/10 border-warning/40",
    error: "bg-destructive/10 border-destructive/40",
    info: "bg-accent/10 border-accent/40",
  };
  // The tone in a shape and a word, so that the colour is not its only sign.
  const SIGN: Record<Tone | "", {icon: string; word: string} | undefined> = {
    "": undefined,
    neutral: undefined,
    ok: {icon: "circle-check", word: "Success"},
    warn: {icon: "triangle-alert", word: "Warning"},
    error: {icon: "circle-x", word: "Error"},
    info: {icon: "info", word: "Information"},
  };
</script>

<script lang="ts">
  import type {BlockCallout} from "../model";
  import {Icon, TONE_TEXT} from "../values";
  import BlockView from "./Block.svelte";
  import {actionsBlock} from "./registry";
  import RichText from "./RichText.svelte";

  let {block}: {block: BlockCallout} = $props();
  const id = $props.id();
  const tone = $derived(block.tone ?? "");
  const sign = $derived(SIGN[tone]);
  const icon = $derived(block.icon ?? sign?.icon);
  const actions = $derived(actionsBlock(block.k, block.actions));
</script>

<div
  role={block.live ? "status" : "note"}
  aria-labelledby={block.title ? `${id}-title` : undefined}
  class="flex gap-2 rounded-lg border px-3 py-2 text-sm min-w-0 {BOX[tone]}"
>
  {#if icon}<Icon name={icon} label={sign?.word} size="m" class="mt-0.5 {TONE_TEXT[tone]}" />{/if}
  <div class="min-w-0 flex-1 flex flex-col gap-1">
    {#if block.title}<p id="{id}-title" dir="auto" class="font-medium break-words {TONE_TEXT[tone]}">{block.title}</p>{/if}
    {#if block.bodyRich}
      <RichText doc={block.bodyRich} />
    {:else if block.body}
      <p dir="auto" class="whitespace-pre-line break-words">{block.body}</p>
    {/if}
    {#if actions}<BlockView block={actions} />{/if}
  </div>
</div>
