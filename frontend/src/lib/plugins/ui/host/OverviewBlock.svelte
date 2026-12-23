<script lang="ts">
  import OwnerChain from "$lib/components/panels/OwnerChain.svelte";
  import {loadPluginComponent} from "$lib/plugins/loader.js";
  import {renderer} from "$lib/plugins/panels/renderer.svelte";
  import PluginMark from "$lib/plugins/PluginMark.svelte";
  import {slotRegistry} from "$lib/plugins/slots.svelte.js";
  import {placed, type TemplateEntry} from "$lib/plugins/template-entry";
  import {streamingStore} from "$lib/stores/streaming.svelte.js";
  import BlockValue from "../blocks/BlockValue.svelte";
  import type {BlockOverview} from "../model";
  import {useTarget} from "./access.svelte";
  import HostObject from "./HostObject.svelte";
  import {opener} from "./open";

  // The model has the fields of the descriptors. Those that plugins draw with a
  // template or a component come here among them.
  let {block}: {block: BlockOverview} = $props();
  type Item = NonNullable<BlockOverview["items"]>[number];

  const to = useTarget(() => block);
  const open = opener();
  const target = $derived(to.current.target);
  const gvr = $derived(target?.gvr ?? "");
  const fields = $derived(
    placed<{item?: Item; template?: TemplateEntry}>(
      (block.items ?? []).map((item) => ({item})),
      slotRegistry.getTemplates("overviewField", gvr).map((template) => ({order: template.order, entry: {template}})),
    ),
  );
  const components = $derived(slotRegistry.getOverviewFields(gvr));
  const pluginURL = $derived(streamingStore.config ? streamingStore.pluginsBaseUrl() : null);
</script>

<div class="@container w-full">
  {#if block.owner}
    <OwnerChain contextName={target?.context ?? ""} first={block.owner} onopenresource={open(target?.context ?? "")} />
  {/if}
  <dl class="grid grid-cols-1 @sm:grid-cols-2 @2xl:grid-cols-3 gap-x-6 gap-y-3 text-xs">
    {#each fields as { item, template } (template?.key ?? `${item?.plugin ?? ""} ${item?.label}`)}
      {#if template && target}
        {@const r = renderer.use()}
        {#if r}
          <r.FieldPanel entry={template} at={{context: target.context, gvr: target.gvr, namespace: target.namespace, name: target.name, onopenresource: open(target.context)}} />
        {/if}
      {:else if item}
        <div class="min-w-0" data-copy-scope>
          <dt dir="auto" class="text-xs text-muted break-words mb-0.5" title={item.plugin ? `From the plugin ${item.plugin}` : undefined}>{item.label}{#if item.plugin}{" "}<PluginMark plugin={item.plugin} />{/if}</dt>
          <dd dir="auto" class="min-w-0 break-words leading-5 min-h-5"><BlockValue value={item.value} name={item.label} /></dd>
        </div>
      {/if}
    {/each}
  </dl>
  {#if target && pluginURL && components.length > 0}
    <HostObject type="overview" {target} label="Fields of plugins of {target.name}">
      {#snippet children(s)}
        {#each components as field (field.id)}
          {#await loadPluginComponent(field.pluginName, field.component, pluginURL) then Cmp}
            {#if Cmp}<Cmp resource={s.obj} />{/if}
          {/await}
        {/each}
      {/snippet}
    </HostObject>
  {/if}
</div>
