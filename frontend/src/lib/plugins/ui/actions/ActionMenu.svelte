<script lang="ts">
  import {DropdownMenu} from "bits-ui";
  import {Ellipsis} from "lucide-svelte";
  import {getPanel} from "../blocks/context";
  import type {Action} from "../model";
  import {Icon} from "../values";
  import type {RowObject} from "./host";
  import Spinner from "./Spinner.svelte";
  import {whyOff} from "./state";
  import {BUTTON, ICON_ONLY, MENU, MENU_ITEM, NORMAL} from "./styles";

  // The actions that have no button of their own. An action that is off can
  // still be reached, as its reason has to be readable.
  let {
    actions,
    row,
    small = false,
    name,
    blocked,
    onrun,
  }: {actions: Action[]; row?: RowObject; small?: boolean; name: string; blocked?: string; onrun?: (action: Action) => void} = $props();
  const {runner} = getPanel();
  const id = $props.id();
  const busy = $derived(actions.some((a) => runner.running(a, {row})));
</script>

<DropdownMenu.Root>
  <DropdownMenu.Trigger>
    {#snippet child({props})}
      <button
        {...props}
        type="button"
        class="{BUTTON.default} {small ? ICON_ONLY : NORMAL}"
        aria-label={name}
        aria-busy={busy ? "true" : undefined}
        onclick={(e) => e.stopPropagation()}
      >
        {#if busy}<Spinner />{:else}<Ellipsis size={14} aria-hidden="true" />{/if}{#if !small}More{/if}
      </button>
    {/snippet}
  </DropdownMenu.Trigger>
  <DropdownMenu.Portal>
    <DropdownMenu.Content class={MENU} align="end" sideOffset={4} collisionPadding={8}>
      {#each actions as action (action.k)}
        {@const off = whyOff(action) ?? blocked}
        {@const running = runner.running(action, {row})}
        <DropdownMenu.Item
          textValue={action.label}
          onSelect={(e) => {
            if (off || running) {
              e.preventDefault();
            } else {
              (onrun ?? ((a) => runner.run(a, {row})))(action);
            }
          }}
        >
          {#snippet child({props})}
            <div
              {...props}
              class="{MENU_ITEM} {action.intent === 'danger' && !off ? 'text-destructive' : ''}"
              aria-label={action.label}
              aria-disabled={off || running ? "true" : undefined}
              aria-busy={running ? "true" : undefined}
              aria-describedby={off ? `${id}-${action.k}` : undefined}
            >
              {#if running}<span class="mt-1"><Spinner /></span>{:else if action.icon}<Icon name={action.icon} size="s" class="mt-0.5" />{/if}
              <span class="min-w-0">
                <span dir="auto" class="block break-words">{action.label}</span>
                {#if off}<span id="{id}-{action.k}" dir="auto" class="block text-xs text-muted break-words">{off}</span>{/if}
              </span>
            </div>
          {/snippet}
        </DropdownMenu.Item>
      {/each}
    </DropdownMenu.Content>
  </DropdownMenu.Portal>
</DropdownMenu.Root>
