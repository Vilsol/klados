<script lang="ts">
  import {getPanel} from "../blocks/context";
  import type {Action} from "../model";
  import {Icon} from "../values";
  import type {RowObject} from "./host";
  import Spinner from "./Spinner.svelte";
  import {changesAtOnce, whyOff} from "./state";
  import {BUTTON, NORMAL, SMALL} from "./styles";

  // One action as a button. Off or running, it keeps its place in the tab
  // order: the reason can be read there, and the focus is not lost. blocked is
  // a reason that is not the action's own; onrun runs it another way.
  let {
    action,
    row,
    small = false,
    size = small ? SMALL : NORMAL,
    blocked,
    onrun,
  }: {action: Action; row?: RowObject; small?: boolean; size?: string; blocked?: string; onrun?: (action: Action) => void} = $props();
  const {runner} = getPanel();
  const off = $derived(whyOff(action) ?? blocked);
  const running = $derived(runner.running(action, {row}));
</script>

<button
  type="button"
  class="{BUTTON[action.intent ?? 'default']} {size}"
  aria-disabled={off || running ? "true" : undefined}
  aria-busy={running ? "true" : undefined}
  title={off ?? changesAtOnce(action)}
  data-action={action.id}
  onclick={(e) => {
    e.stopPropagation();
    if (!off) {
      (onrun ?? ((a) => runner.run(a, {row})))(action);
    }
  }}
>
  {#if running}<Spinner />{:else if action.icon}<Icon name={action.icon} size={small ? "xs" : "s"} />{/if}<span dir="auto" class="min-w-0 break-words">{action.label}</span>
</button>
