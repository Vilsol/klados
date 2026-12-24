<script lang="ts">
  import {ExternalLink} from "lucide-svelte";
  import {bottomPanelStore} from "$lib/stores/bottom-panel.svelte";
  import type {KubernetesResource} from "$lib/types";
  import BlockState from "../blocks/BlockState.svelte";
  import {getPanel} from "../blocks/context";
  import type {BlockLogs} from "../model";
  import {allowedSelector, type Target} from "./access";
  import {useTarget} from "./access.svelte";
  import HostFrame from "./HostFrame.svelte";
  import HostObject, {type Shown} from "./HostObject.svelte";

  let {block}: {block: BlockLogs} = $props();
  const panel = getPanel();
  const to = useTarget(() => block);

  const container = $derived(block.container ?? "");
  const follow = $derived(block.follow ?? true);
  const previous = $derived(block.previous ?? false);
  const timestamps = $derived(block.timestamps ?? false);
  const tail = $derived(block.tail || 500);

  // A selector names pods, not an object: the whole of it is what the block points at.
  const chosen = $derived(block.selector ? JSON.stringify([panel.place?.context, block.selector, container, follow, previous, timestamps, tail]) : "");
  const selector = $derived(chosen ? (JSON.parse(chosen)[1] as NonNullable<BlockLogs["selector"]>) : undefined);
  const refused = $derived(selector ? allowedSelector(panel.place, panel.plugin, selector.namespace) : (to.current.refused ?? ""));

  function popOut(target: Target, obj: Record<string, unknown>) {
    bottomPanelStore.addTab({
      kind: "logs",
      resourceKind: "Pod",
      resourceName: target.name,
      ctxName: target.context,
      gvr: target.gvr,
      namespace: target.namespace,
      name: target.name,
      container,
      obj,
    });
  }
</script>

{#snippet loading()}<BlockState type="logs" state="pending" />{/snippet}
{#snippet broken(e: unknown)}<BlockState type="logs" state="error" error={String(e)} />{/snippet}

{#if refused}
  <BlockState type="logs" state="unavailable" error={refused} />
{:else if selector && panel.place}
  {@const context = panel.place.context}
  {#key chosen}
    <HostFrame label="Logs of {Object.entries(selector.labels).map((l) => l.join('=')).join(', ') || 'all pods'} in {selector.namespace}" tall own>
      {#await import("$lib/components/panels/AggregateLogsPanel.svelte")}
        {@render loading()}
      {:then { default: AggregateLogsPanel }}
        <AggregateLogsPanel
          ctxName={context}
          namespace={selector.namespace}
          labels={selector.labels}
          {container}
          {follow}
          {previous}
          {tail}
          initialTimestamps={timestamps}
        />
      {:catch e}
        {@render broken(e)}
      {/await}
    </HostFrame>
  {/key}
{:else if to.current.target}
  {@const target = to.current.target}
  {#key to.key}
    {#snippet logs(s: Shown)}
      {#await import("$lib/components/panels/LogsPanel.svelte")}
        {@render loading()}
      {:then { default: LogsPanel }}
        <LogsPanel
          obj={s.obj as unknown as Record<string, KubernetesResource>}
          ctxName={target.context}
          namespace={target.namespace}
          name={target.name}
          initialContainer={container}
          {follow}
          initialPrevious={previous}
          initialTimestamps={timestamps}
          initialTail={tail}
        >
          {#snippet tools()}
            <button
              type="button"
              class="p-1 rounded text-muted hover:text-fg hover:bg-surface-hover"
              aria-label="Open in bottom panel"
              title="Open in bottom panel"
              onclick={() => popOut(target, s.obj)}><ExternalLink size={12} /></button
            >
          {/snippet}
        </LogsPanel>
      {:catch e}
        {@render broken(e)}
      {/await}
    {/snippet}
    <HostObject type="logs" {target} label="Logs of {target.name}" tall own children={logs} />
  {/key}
{/if}
