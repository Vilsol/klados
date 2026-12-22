<script lang="ts" module>
  import type {BlockSteps} from "../model";

  type State = NonNullable<BlockSteps["steps"]>[number]["state"];
  // Each state has a shape and a word: the colour is not its only sign.
  const MARK: Record<State, {icon: string; word: string; class: string}> = {
    done: {icon: "circle-check", word: "Done", class: "text-success"},
    current: {icon: "circle-dot", word: "In progress", class: "text-accent"},
    pending: {icon: "circle", word: "Not started", class: "text-muted"},
    failed: {icon: "circle-x", word: "Failed", class: "text-destructive"},
    skipped: {icon: "minus", word: "Skipped", class: "text-muted"},
  };
</script>

<script lang="ts">
  import {Icon} from "../values";

  // Side by side where each step has room, else under each other.
  let {block}: {block: BlockSteps} = $props();
  const steps = $derived(block.steps ?? []);
  const across = $derived(block.orientation !== "vertical" && steps.length <= 8);
  // The step the run stands at: the current one, or the one that failed.
  const at = $derived(Math.max(steps.findIndex((s) => s.state === "current"), steps.findIndex((s) => s.state === "failed")));
</script>

{#if steps.length > 0}
  <ol class="flex flex-col min-w-0 w-full {across ? '@[640px]/panel:flex-row' : ''}">
    {#each steps as step, i (i)}
      {@const mark = MARK[step.state] ?? MARK.pending}
      <li
        aria-current={i === at ? "step" : undefined}
        class="relative flex gap-2 min-w-0 pb-3 last:pb-0 {across ? '@[640px]/panel:flex-col @[640px]/panel:gap-1 @[640px]/panel:flex-1 @[640px]/panel:pb-0 @[640px]/panel:pe-3' : ''}"
      >
        {#if i < steps.length - 1}
          <span
            aria-hidden="true"
            class="absolute bg-border start-2 top-6 bottom-1 w-px {across
              ? '@[640px]/panel:start-6 @[640px]/panel:end-2 @[640px]/panel:top-2.5 @[640px]/panel:bottom-auto @[640px]/panel:w-auto @[640px]/panel:h-px'
              : ''}"
          ></span>
        {/if}
        <Icon name={mark.icon} label={mark.word} size="m" class="mt-0.5 {mark.class}" />
        <div class="min-w-0">
          <p dir="auto" class="text-sm break-words {i === at ? 'font-semibold' : ''} {step.state === 'pending' || step.state === 'skipped' ? 'text-muted' : ''}">
            {step.label}
          </p>
          {#if step.detail}<p dir="auto" class="text-xs text-muted break-words">{step.detail}</p>{/if}
        </div>
      </li>
    {/each}
  </ol>
{:else}
  <p class="text-xs text-muted">No steps</p>
{/if}
