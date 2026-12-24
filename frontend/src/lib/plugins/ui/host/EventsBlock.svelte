<script lang="ts">
  import LiveEventsPanel from "$lib/realtime/components/detail/LiveEventsPanel.svelte";
  import BlockState from "../blocks/BlockState.svelte";
  import {getPanel} from "../blocks/context";
  import type {BlockEvents} from "../model";
  import {useTarget} from "./access.svelte";
  import EventsOfMany from "./EventsOfMany.svelte";
  import HostObject from "./HostObject.svelte";
  import {opener} from "./open";

  let {block}: {block: BlockEvents} = $props();
  const to = useTarget(() => block);
  const panel = getPanel();
  const open = opener();
  // Seven columns do not fit a narrow panel.
  let width = $state(0);
</script>

{#if block.query}
  <EventsOfMany {block} />
{:else if to.current.target}
  {@const target = to.current.target}
  {#key to.key}
    <HostObject type="events" {target} label="Events of {target.name}" identity>
      {#snippet children(s)}
        <div bind:clientWidth={width}><LiveEventsPanel
          ctxName={target.context}
          namespace={target.namespace}
          uid={s.uid}
          types={block.types}
          limit={block.limit || undefined}
          compact={block.compact || (width > 0 && width < 560)}
          now={panel.now}
          onopenresource={open(target.context)}
        /></div>
      {/snippet}
    </HostObject>
  {/key}
{:else}
  <BlockState type="events" state="unavailable" error={to.current.refused} />
{/if}
