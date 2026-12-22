<script lang="ts">
  import {DropdownMenu} from "bits-ui";
  import {Check, Columns3} from "lucide-svelte";
  import {BUTTON, ICON_ONLY, MENU, MENU_ITEM} from "../actions/styles";
  import type {TableColumn} from "../model";

  let {columns, shown, ontoggle}: {columns: TableColumn[]; shown: (c: TableColumn) => boolean; ontoggle: (c: TableColumn, show: boolean) => void} = $props();
  const last = $derived(columns.filter(shown).length === 1);
</script>

<DropdownMenu.Root>
  <DropdownMenu.Trigger class="{BUTTON.default} {ICON_ONLY}" aria-label="Columns" title="Columns"><Columns3 size={14} aria-hidden="true" /></DropdownMenu.Trigger>
  <DropdownMenu.Portal>
    <DropdownMenu.Content class={MENU} align="end" sideOffset={4} collisionPadding={8}>
      {#each columns as c (c.id)}
        <DropdownMenu.CheckboxItem
          class={MENU_ITEM}
          closeOnSelect={false}
          disabled={last && shown(c)}
          bind:checked={() => shown(c), (show) => ontoggle(c, show)}
        >
          {#snippet children({checked})}
            <span class="w-3.5 shrink-0 mt-0.5">{#if checked}<Check size={14} aria-hidden="true" />{/if}</span>{c.label}
          {/snippet}
        </DropdownMenu.CheckboxItem>
      {/each}
    </DropdownMenu.Content>
  </DropdownMenu.Portal>
</DropdownMenu.Root>
