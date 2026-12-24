<script lang="ts">
  import {fromJson, type JsonValue} from "@bufbuild/protobuf";
  import {ViewQuerySchema} from "../../../../gen/klados/v1/realtime_pb";
  import LiveEventsPanel from "$lib/realtime/components/detail/LiveEventsPanel.svelte";
  import type {ObjectsQuery} from "$lib/realtime/view-objects.svelte";
  import BlockState from "../blocks/BlockState.svelte";
  import {getPanel} from "../blocks/context";
  import type {BlockEvents} from "../model";
  import {allowedEvents} from "./access";
  import HostFrame from "./HostFrame.svelte";
  import {opener} from "./open";

  let {block}: {block: BlockEvents} = $props();
  const panel = getPanel();
  const open = opener();
  const refused = $derived(allowedEvents(panel.place, panel.plugin));
  const context = $derived(panel.place?.context ?? "");
  const asked = $derived(JSON.stringify(block.query ?? {}));
  const query = $derived.by((): ObjectsQuery => {
    const q = fromJson(ViewQuerySchema, JSON.parse(asked) as JsonValue, {ignoreUnknownFields: true});
    return {context, gvr: "core.v1.events", namespaces: q.namespaces, terms: q.filter?.terms, sort: q.sort};
  });
  let width = $state(0);
</script>

{#if refused}
  <BlockState type="events" state="unavailable" error={refused} />
{:else}
  <HostFrame label="Events of {block.about ?? ''}" caption>
    {#key context}
      <div bind:clientWidth={width}><LiveEventsPanel
        ctxName={context}
        {query}
        limit={block.limit}
        compact={block.compact || (width > 0 && width < 560)}
        short={block.compact}
        now={panel.now}
        onopenresource={open(context)}
      /></div>
    {/key}
  </HostFrame>
{/if}
