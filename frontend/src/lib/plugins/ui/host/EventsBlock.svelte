<script lang="ts">
  import LiveEventsPanel from "$lib/realtime/components/detail/LiveEventsPanel.svelte";
  import BlockState from "../blocks/BlockState.svelte";
  import {getPanel} from "../blocks/context";
  import type {BlockEvents} from "../model";
  import {useTarget} from "./access.svelte";
  import HostObject from "./HostObject.svelte";
  import {opener} from "./open";

  let {block}: {block: BlockEvents} = $props();
  const to = useTarget(() => block);
  const panel = getPanel();
  const open = opener();
</script>

{#if to.current.target}
  {@const target = to.current.target}
  {#key to.key}
    <HostObject type="events" {target} label="Events of {target.name}" identity>
      {#snippet children(s)}
        <LiveEventsPanel
          ctxName={target.context}
          namespace={target.namespace}
          uid={s.uid}
          types={block.types}
          limit={block.limit || undefined}
          compact={block.compact}
          now={panel.now}
          onopenresource={open(target.context)}
        />
      {/snippet}
    </HostObject>
  {/key}
{:else}
  <BlockState type="events" state="unavailable" error={to.current.refused} />
{/if}
