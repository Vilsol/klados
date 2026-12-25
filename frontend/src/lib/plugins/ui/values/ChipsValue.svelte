<script lang="ts">
  import type {Action, Ref, ValueChips} from "../model";
  import HealthDot from "./HealthDot.svelte";
  import Icon from "./Icon.svelte";
  import MoreEntries from "./MoreEntries.svelte";
  import {TONE_BADGE, TONE_FILL} from "./tones";

  // A list of short items. square draws the pod list's container marks, named
  // by their tooltips. A chip with a ref opens it through the parent, one with
  // an action runs it.
  let {
    value,
    onopen,
    onmore,
    onaction,
  }: {value: ValueChips; onopen?: (ref: Ref, event: MouseEvent) => void; onmore?: (k: string, next: string) => void; onaction?: (action: Action) => void} = $props();
</script>

<ul role="list" class="inline-flex flex-wrap items-center gap-1 align-middle max-w-full" title={value.tooltip}>
  {#each value.items ?? [] as chip, i (i)}
    {#if value.variant === "square"}
      <li
        class="inline-block w-2.5 h-2.5 rounded-sm {TONE_FILL[chip.tone ?? '']}"
        title={chip.tooltip ?? chip.text}
        aria-label={chip.tooltip ?? chip.text}
      ></li>
    {:else}
      <li class="inline-flex items-center min-w-0 max-w-full">
        <HealthDot health={chip.ref?.health} />{#if chip.ref && chip.ref.served !== false && onopen}
          {@const ref = chip.ref}
          <button
            type="button"
            role="link"
            class="min-w-0 break-words text-start px-1.5 py-0.5 text-xs rounded border cursor-pointer hover:underline focus-visible:outline-2 focus-visible:outline-accent {TONE_BADGE[chip.tone ?? '']}"
            title={chip.tooltip ?? ref.kind}
            onclick={(e) => {
              e.stopPropagation();
              onopen(ref, e);
            }}>{chip.text}</button
          >
        {:else if chip.onClick && onaction}
          {@const action = chip.onClick}
          <button
            type="button"
            class="inline-flex items-center gap-1 min-w-0 min-h-6 text-start px-1.5 py-0.5 text-xs rounded border focus-visible:outline-2 focus-visible:outline-accent {action.disabled ? 'cursor-not-allowed' : 'cursor-pointer hover:border-accent hover:bg-accent/10'} {chip.tone || action.disabled ? TONE_BADGE[chip.tone ?? ''] : 'border-accent/50 text-accent'}"
            aria-disabled={action.disabled ? "true" : undefined}
            title={action.disabled ? action.disabledReason : (chip.tooltip ?? action.label)}
            onclick={(e) => {
              e.stopPropagation();
              if (!action.disabled) {
                onaction(action);
              }
            }}><span class="min-w-0 break-words">{chip.text}</span>{#if action.icon}<Icon name={action.icon} size="xs" />{/if}</button
          >
        {:else}
          <span class="min-w-0 break-words px-1.5 py-0.5 text-xs rounded border {TONE_BADGE[chip.tone ?? '']}" title={chip.tooltip}>{chip.text}</span>
        {/if}
      </li>
    {/if}
  {/each}
  {#if value.more}
    <MoreEntries {value} {onmore} />
  {/if}
</ul>
